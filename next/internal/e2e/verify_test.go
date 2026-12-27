package e2e

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
)

// choosing は、SV が追加検証を選ぶようにした試験用の代役。保存先の開発方法を変えるので、次に始める実行から効く。
func choosing(t *testing.T) *app {
	t.Helper()
	a := start(t)
	a.do(h{"action": "method", "id": "demo", "verify": "sv"})
	return a
}

func only[T any](t *testing.T, what string, list []T) T {
	t.Helper()
	if len(list) != 1 {
		t.Fatalf("%s が %d 件: %+v", what, len(list), list)
	}
	return list[0]
}

func attempts(d detail, role string) (out []domain.Attempt) {
	for _, a := range d.Attempts {
		if a.Role == role {
			out = append(out, a)
		}
	}
	return
}

// 軽微な変更では、理由を残して追加検証なしで完了する。選択は開発と並行し、判断も段も増えない。
func TestLightChangeSkipsProbes(t *testing.T) {
	t.Parallel()
	a := choosing(t)
	r := a.do(fix(h{"body": "[[待機]]"}))
	s := a.done(r.IssueID)
	run := s.runs(r.IssueID)[0]
	d := a.detail(run.ID)
	pick := only(t, "選択", of(d, domain.EvidencePick))
	if pick.Verdict != domain.Plain || !strings.Contains(pick.Summary, "境界の前後の例で確かめられます") || pick.Revision != run.Base || len(pick.Probes) != 0 {
		t.Errorf("選択 = %+v", pick)
	}
	if len(attempts(d, domain.RoleKit))+len(attempts(d, domain.RoleProbe)) != 0 || len(d.Attempts) != 6 || len(s.Decisions) != 0 || len(run.Unconfirmed) != 0 {
		t.Errorf("余分な処理か判断がある: 試行 %d 件 判断 %+v 未確認 %q", len(d.Attempts), s.Decisions, run.Unconfirmed)
	}
	if p, dev := attempts(d, domain.RolePick)[0], attempts(d, domain.RoleDevelop)[0]; p.EndedAt >= dev.EndedAt {
		t.Errorf("開発の終わりを待って選んだ: %+v", p)
	}
	for _, k := range []string{domain.EvidenceBefore, domain.EvidenceAfter, domain.EvidenceReview} { // 必須の検証は変わらない
		only(t, k, of(d, k))
	}
	a.until("達成", func(s state) bool { return s.request(r.RequestID).Status == domain.Achieved })
}

// 入力の組み合わせが重要な課題では、作った性質テストを提出版で動かす。受入テストが見落とした破れは、反例と一緒に開発へ戻る。
func TestPropertyRoute(t *testing.T) {
	t.Parallel()
	a := choosing(t)
	good, bad := a.do(fix(h{"body": "[[性質テスト]]"})), a.do(fix(h{"body": "[[性質の破れ]]"}))

	run := a.done(good.IssueID).runs(good.IssueID)[0]
	d := a.detail(run.ID)
	pick, got := only(t, "選択", of(d, domain.EvidencePick)), only(t, "結果", of(d, domain.EvidenceProbe))
	if p := only(t, "動かした内容", got.Probes); got.Verdict != domain.Pass || got.Revision != run.Revision || got.About != pick.ID || got.Suite == "" || got.Suite == run.Suite.Hash ||
		p.Kind != domain.ProbeProperty || p.Normal == "" || p.Uncovered == "" || p.Why == "" || len(p.Command) == 0 || !strings.Contains(got.Detail, "2401 個") || run.Rework != 0 || len(run.Unconfirmed) != 0 {
		t.Errorf("合格 = %+v 実行 = %+v", got, run)
	}
	if kit := only(t, "作成", attempts(d, domain.RoleKit)); kit.SessionID == attempts(d, domain.RoleAccept)[0].SessionID || kit.SessionID == attempts(d, domain.RoleDevelop)[0].SessionID {
		t.Errorf("ほかの担当の会話で作った: %+v", kit)
	}

	run = a.done(bad.IssueID).runs(bad.IssueID)[0]
	d = a.detail(run.ID)
	after, probes, rev, j := of(d, domain.EvidenceAfter), of(d, domain.EvidenceProbe), of(d, domain.EvidenceReview), of(d, domain.EvidenceJudge)
	if run.Rework != 1 || len(after) != 2 || after[0].Verdict != domain.Pass || len(probes) != 2 || len(rev) != 2 || len(j) != 1 {
		t.Fatalf("実行 = %+v 証拠 = %+v", run, d.Evidence)
	}
	f := only(t, "指摘", rev[0].Findings)
	if probes[0].Verdict != domain.Fail || !strings.Contains(probes[0].Detail, "allowed(50)") || probes[1].Verdict != domain.Pass || probes[1].Revision != run.Revision || probes[0].Revision == run.Revision ||
		rev[0].Verdict != domain.Found || f.Probe == "" || !slices.Equal(f.Touches, []string{"acceptance"}) || !strings.Contains(f.Condition, "耐性試験の仮定") || j[0].Calls[0].Outcome != domain.ActNow {
		t.Errorf("破れ = %+v 指摘 = %+v 判断 = %+v", probes, f, j)
	}
	if c := only(t, "再確認", rev[1].Checks); c.State != domain.StateResolved || c.ID != f.ID || len(rev[1].Findings) != 0 {
		t.Errorf("直した版の確認 = %+v", rev[1])
	}
	prompt, err := os.ReadFile(filepath.Join(a.dir, "attempts", attempts(d, domain.RoleDevelop)[1].ID, "prompt.md"))
	must(t, err)
	if !strings.Contains(string(prompt), "allowed(50)") || !strings.Contains(string(prompt), "今回直す理由") {
		t.Errorf("開発に反例が伝わっていない:\n%s", prompt)
	}
}

// 作れない追加検証は合格にしない。破れると害のある性質なら、SV だけでは先送りできず、利用者の判断と未確認の記録が残る。
func TestBlockedProbeIsNotPass(t *testing.T) {
	t.Parallel()
	a := choosing(t)
	r := a.do(fix(h{"body": "[[実施不能]]"}))
	s := a.until("判断", func(s state) bool { return s.open(domain.AskFinding) != nil })
	q := s.open(domain.AskFinding)
	if !strings.Contains(q.Why, "追加検証を実施できず") || !strings.Contains(q.Why, "環境がありません") || s.issue(r.IssueID).Status == domain.Done {
		t.Fatalf("判断 = %+v", q)
	}
	a.do(h{"action": "answer", "id": q.ID, "answer": "later"})
	run := a.done(r.IssueID).runs(r.IssueID)[0]
	d := a.detail(run.ID)
	if got := only(t, "結果", of(d, domain.EvidenceProbe)); got.Verdict != domain.Unknown || got.Revision != run.Revision {
		t.Errorf("結果 = %+v", got)
	}
	if !strings.Contains(only(t, "未確認", run.Unconfirmed), "合格していません") || len(a.state().kept()) != 1 {
		t.Errorf("未確認 = %q 候補 = %+v", run.Unconfirmed, a.state().kept())
	}
}

// 選び方を変えても、始まっている実行は元の版のまま終わる。次の実行から選ぶようになる。範囲を変えたら、選び直す。
func TestChoosingStartsWithNextRun(t *testing.T) {
	t.Parallel()
	a := start(t)
	old := a.do(fix(h{"body": "[[待機]]"}))
	a.until("開発の開始", func(s state) bool { x := s.runs(old.IssueID); return len(x) == 1 && len(x[0].Active) > 0 })
	a.do(h{"action": "method", "id": "demo", "verify": "sv"})
	a.refused(h{"action": "method", "id": "demo", "verify": "skip-review"}, 400)
	next := a.do(fix(h{"body": "[[性質テスト]] [[待機]]"}))
	s := a.until("作成の終わり", func(s state) bool { x := s.runs(next.IssueID); return len(x) == 1 && x[0].Kit != nil })
	a.do(h{"action": "scope", "id": next.RequestID, "exclusions": "文書"})
	if v := s.runs(next.IssueID)[0].MethodVersion; v == s.runs(old.IssueID)[0].MethodVersion {
		t.Errorf("選び方が違うのに同じ版 %s", v)
	}
	if d := a.detail(a.done(old.IssueID).runs(old.IssueID)[0].ID); len(of(d, domain.EvidencePick))+len(attempts(d, domain.RolePick)) != 0 {
		t.Errorf("前に始めた実行で選んだ: %+v", d.Evidence)
	}
	run := a.done(next.IssueID).runs(next.IssueID)[0]
	d := a.detail(run.ID)
	picks, got := of(d, domain.EvidencePick), only(t, "結果", of(d, domain.EvidenceProbe))
	if len(picks) != 2 || picks[1].Delegation != 2 || got.About != picks[1].ID || got.Delegation != 2 || run.Kit.About != picks[1].ID {
		t.Errorf("選択 = %+v 結果 = %+v", picks, got)
	}
}

// ---- 先行課題の検証を、模擬の SV が選んで使う ----

func write(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	must(t, err)
	must(t, os.WriteFile(path, b, 0o600))
}

// scripted は、SV の選択、追加検証の作成、開発の変更の台本を持つ代役。
func scripted(t *testing.T, judges any, scripts map[string]any) (*app, func(string) []stubCall) {
	t.Helper()
	a, calls := harness(t, []h{}, judges)
	bin := filepath.Dir(a.args[1])
	for name, v := range scripts {
		write(t, filepath.Join(bin, name), v)
	}
	return a, calls
}

func probe(kind string, more h) h {
	p := h{"kind": kind, "aim": "守る性質", "why": "例だけでは見落とす", "normal": "通常の条件", "assumed": "仮定", "uncovered": "残る範囲", "impact": "利用者への影響", "touches": []string{}, "minutes": 5, "command": []string{}, "proof": ""}
	for k, v := range more {
		p[k] = v
	}
	return p
}

// snapshotNext は、刷新版のいまのソースを試験用リポジトリに写す。先行課題の検証を、本物の対象に対して動かすため。
func snapshotNext(t *testing.T, repo string) {
	t.Helper()
	for _, top := range []string{"go.mod", "go.sum", "cmd", "internal"} {
		must(t, filepath.WalkDir(filepath.Join("../..", top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel("../..", p)
			if err != nil {
				return err
			}
			if d.IsDir() {
				return os.MkdirAll(filepath.Join(repo, rel), 0o755)
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(repo, rel), b, 0o644)
		}))
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "刷新版の写し")
}

// 通知の順番が重要な課題には先行課題の性質テストを、実行枠と完了判定の課題には先行課題のモデル検査を選び、提出版で動かす。
// 最初の提出に入れた誤りは受入テストを通るが、選んだ検証が操作列を示して見つけ、直した版で合格する。
func TestEarlierVerificationRoutes(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		pick           h
		file, from, to string
		shows          string // 反例として伝わるもの
	}{
		"通知の順番": {probe(domain.ProbeProperty, h{"aim": "いまの発言の完了だけで終わる", "normal": "1〜4 回の発言の知らせが、一度ずつ起きた順に届く", "assumed": "再送、遅れ、番号の使い回し。実機で起きると確かめたものではない",
			"command": []string{"go", "test", "-count=1", "./internal/harness", "-run", "^TestCodexSequences$", "-v"}, "proof": "--- PASS: TestCodexSequences/耐性"}),
			"internal/harness/talk.go", "if !t.active || p.Turn.ID != t.turn {", "if !t.active /* 誤り */ {", "CODEX_SEQ="},
		"実行枠": {probe(domain.ProbeModel, h{"aim": "上限を超えて枠を渡さない",
			"command": []string{"go", "test", "-count=1", "./internal/resource", "-run", "^TestSlotModel$", "-v"}, "proof": "--- PASS: TestSlotModel "}),
			"internal/resource/resource.go", "if len(held) < limit {", "if true /* 誤り */ {", "MODEL_OPS="},
		"完了判定": {probe(domain.ProbeModel, h{"aim": "必須の証拠が揃った版だけを完了にする", "touches": []string{"acceptance"},
			"command": []string{"go", "test", "-count=1", "./internal/engine", "-run", "^TestFinishModel$", "-v"}, "proof": "--- PASS: TestFinishModel "}),
			"internal/domain/rules.go", "if e := Find(f.Evidence, r, EvidenceAfter); e == nil || e.Verdict != Pass {", "if false /* 誤り */ {", "MODEL_OPS="},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			touches := c.pick["touches"].([]string)
			a, calls := scripted(t, [][]h{{call("F1", "now", touches...)}}, map[string]any{
				"picks.json": []h{{"reason": name + "が結果を変えるため", "probes": []h{c.pick}}},
				"edits.json": [][]h{{{"file": c.file, "from": c.from, "to": c.to}}, {{"file": c.file, "from": c.to, "to": c.from}}}})
			snapshotNext(t, a.repo)
			r := a.do(fix(nil))
			s := a.state()
			for end := time.Now().Add(8 * time.Minute); s.issue(r.IssueID).Status != domain.Done && len(s.Decisions) == 0 && time.Now().Before(end); s = a.state() {
				time.Sleep(200 * time.Millisecond)
			}
			run := s.runs(r.IssueID)[0]
			d := a.detail(run.ID)
			got, rev := of(d, domain.EvidenceProbe), of(d, domain.EvidenceReview)
			if s.issue(r.IssueID).Status != domain.Done || len(got) != 2 || got[0].Verdict != domain.Fail || got[1].Verdict != domain.Pass || got[1].Revision != run.Revision || got[0].Revision == run.Revision {
				t.Fatalf("実行 = %+v\n結果 = %+v\n判断 = %+v", run, got, s.Decisions)
			}
			if after := of(d, domain.EvidenceAfter); after[0].Verdict != domain.Pass {
				t.Errorf("受入テストで見つかる誤りだった: %+v", after)
			}
			if len(attempts(d, domain.RoleKit)) != 0 || !slices.Equal(got[1].Probes[0].Command, c.pick["command"].([]string)) {
				t.Errorf("既存の検証を使っていない: %+v", got[1].Probes)
			}
			if p := calls("develop")[1].Prompt; !strings.Contains(p, c.shows) {
				t.Errorf("再現の方法が開発に伝わっていない:\n%.6000s", p)
			}
			if len(rev) != 2 || only(t, "再確認", rev[1].Checks).State != domain.StateResolved || !strings.Contains(calls("review")[1].Prompt, "追加検証（必須の受入テストとは別に") {
				t.Errorf("レビュー = %+v", rev)
			}
		})
	}
}

// 動かなかった、何も確かめずに終わった、版の無い検証は合格にしない。作った側の問題は作り直し、直らなければ判断に渡す。
func TestProbeMustProveItRan(t *testing.T) {
	t.Parallel()
	item := func(blocked string, proof string, argv ...string) h {
		return h{"id": "V1", "command": append([]string{}, argv...), "proof": proof, "blocked": blocked}
	}
	kit := func(body string) h {
		return h{"files": h{"p.sh": body}, "items": []h{item("", "確かめた数", "sh", "-c", `exec sh "$FLYWHEEL_TESTS/p.sh"`)}}
	}
	picks := func(more h) []h {
		return []h{{"reason": "組み合わせが多いため", "probes": []h{probe(domain.ProbeProperty, more)}}}
	}
	t.Run("作り直して合格する", func(t *testing.T) {
		t.Parallel()
		a, calls := scripted(t, []h{}, map[string]any{"picks.json": picks(nil), "kits.json": []h{kit("echo 0 件"), kit("echo 確かめた数 5")}})
		r := a.do(fix(nil))
		run := a.done(r.IssueID).runs(r.IssueID)[0]
		got := of(a.detail(run.ID), domain.EvidenceProbe)
		if len(got) != 2 || got[0].Verdict != domain.Unknown || got[1].Verdict != domain.Pass || got[0].Suite == got[1].Suite || got[0].Revision != got[1].Revision || run.Rework != 0 || len(run.Unconfirmed) != 0 {
			t.Errorf("結果 = %+v", got)
		}
		if p := calls("kit"); len(p) != 2 || !strings.Contains(p[1].Prompt, "確かめたことを示す出力がありません") {
			t.Errorf("作り直しの依頼 = %+v", p)
		}
	})
	t.Run("直らなければ判断に渡し、未確認を残す", func(t *testing.T) {
		t.Parallel()
		a, calls := scripted(t, [][]h{{call("F1", "later")}}, map[string]any{"picks.json": picks(nil), "kits.json": []h{kit("exit 3"), kit("exit 3"), kit("exit 3")}})
		r := a.do(fix(nil))
		s := a.done(r.IssueID)
		run := s.runs(r.IssueID)[0]
		if len(calls("kit")) != 3 || len(run.Unconfirmed) != 1 || len(s.kept()) != 1 || !strings.Contains(calls("judge")[0].Prompt, "実施できていない（合格ではない）") {
			t.Errorf("作成 %d 回 未確認 %q 候補 %+v", len(calls("kit")), run.Unconfirmed, s.kept())
		}
	})
	t.Run("根拠の無い選択は使わず、聞き直す", func(t *testing.T) {
		t.Parallel()
		bad := picks(h{"normal": " "})[0]
		a, calls := scripted(t, []h{}, map[string]any{"picks.json": []h{bad}})
		r := a.do(fix(nil))
		run := a.done(r.IssueID).runs(r.IssueID)[0]
		if p := calls("pick"); len(p) != 2 || !strings.Contains(p[1].Prompt, "通常想定する条件がありません") || only(t, "選択", of(a.detail(run.ID), domain.EvidencePick)).Verdict != domain.Plain {
			t.Errorf("選択の依頼 = %d 回", len(p))
		}
	})
	t.Run("破れ続けたら、上限で止まる", func(t *testing.T) {
		t.Parallel()
		now := []h{call("F1", "now", "loss")}
		a, _ := scripted(t, [][]h{now, now, now, now}, map[string]any{"picks.json": picks(h{"touches": []string{"loss"}, "command": []string{"sh", "-c", "echo 反例; exit 1"}, "proof": "合格"})})
		r := a.do(fix(nil))
		s := a.until("上限", func(s state) bool { return s.open(domain.AskStuck) != nil })
		q, run := s.open(domain.AskStuck), s.runs(r.IssueID)[0]
		if run.Rework != 4 || s.issue(r.IssueID).Status == domain.Done || slices.ContainsFunc(q.Options, func(o domain.Option) bool { return o.ID == domain.AnswerAccept }) || !strings.Contains(q.Why, "データの消失") {
			t.Errorf("判断 = %+v 差し戻し %d", q, run.Rework)
		}
	})
}
