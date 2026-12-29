package e2e

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/view"
)

// ベンチマーク、方法の選択、改善の変更案の試験。どれも画面と同じ操作を、別のプロセスの実物へ送る。

func (s state) bench(id string) view.Bench {
	for _, b := range s.Benches {
		if b.ID == id {
			return b
		}
	}
	return view.Bench{}
}

func (b trials) of(outcome string) (out []view.Trial) {
	for _, t := range b.Runs {
		if t.Outcome == outcome {
			out = append(out, t)
		}
	}
	return out
}

type trials struct{ view.Bench }

// methods は、いまの開発方法の版。
func (a *app) methods() map[string]domain.Method {
	a.t.Helper()
	code, b := a.call("GET", "/api/setup", nil, nil)
	if code != 200 {
		a.t.Fatalf("setup → %d %s", code, b)
	}
	var v struct{ Methods []domain.Method }
	must(a.t, json.Unmarshal(b, &v))
	out := map[string]domain.Method{}
	for _, m := range v.Methods {
		out[m.Name] = m
	}
	return out
}

func (a *app) pair() []string {
	m := a.methods()
	return []string{m["demo"].Version, m["demo-quick"].Version}
}

// solved は、完了した課題を 1 つ用意する。
func (a *app) solved(marks string) result {
	a.t.Helper()
	r := a.do(fix(h{"body": "10 以上を許可し、9 は拒否する。" + marks, "acceptance": "9 を拒否し、10 と 11 を許可する。"}))
	a.done(r.IssueID)
	a.until("要求の照合", func(s state) bool {
		return !slices.ContainsFunc(s.Activities, func(r view.Run) bool { return r.Run.Active() }) && !s.request(r.RequestID).Assess
	})
	return r
}

// usual は、ベンチマークの前後で変わってはいけない、実際の仕事の記録。
func usual(s state) string {
	b, _ := json.MarshalIndent(h{"requests": s.Requests, "issues": s.Issues, "runs": s.Runs, "activities": s.Activities, "decisions": s.Decisions, "candidates": s.Candidates, "home": s.Home, "improve": s.Improve, "messages": s.Messages, "proposals": s.Proposals}, "", " ")
	return string(b)
}

func (a *app) ended(id string) trials {
	a.t.Helper()
	s := a.until(id+" の終わり", func(s state) bool {
		return s.bench(id).Status == domain.BenchDone || s.bench(id).Status == domain.BenchStopped
	})
	return trials{s.bench(id)}
}

// 受入条件 1〜5: 確認してから始め、固定した内容と版で動き、成否が混ざる結果を比べられ、実際の仕事の記録は変わらない。
func TestBench(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.solved("[[方法で差]]")
	c := a.do(h{"action": "candidate"})
	a.judged(c.ID)
	vs := a.pair()
	order := h{"issueId": r.IssueID, "versions": vs, "each": 2}
	for _, bad := range []h{{"issueId": r.IssueID, "versions": vs[:1], "each": 2}, {"issueId": r.IssueID, "versions": []string{vs[0], vs[0]}, "each": 2}, {"issueId": r.IssueID, "versions": vs, "each": 0}, {"issueId": r.IssueID, "versions": vs, "each": 11}} {
		a.refused(h{"action": "bench", "bench": bad}, 400)
	}
	made := a.do(h{"action": "bench", "key": "same", "bench": order})
	if again := a.do(h{"action": "bench", "key": "same", "bench": order}); again.ID != made.ID || !again.Already || len(a.state().Benches) != 1 {
		t.Fatalf("送り直し = %+v %+v", again, a.state().Benches)
	}
	time.Sleep(1500 * time.Millisecond)
	b := trials{a.state().bench(made.ID)}
	if b.Status != domain.BenchReady || b.Total != 4 || len(b.of("left")) != 4 || b.Usage.Calls != 0 || len(b.Notes) == 0 {
		t.Fatalf("開始の前 = %+v", b)
	}

	// 固定した後に、元の枝・方法の指示文・業務知識が変わる。
	must(t, os.WriteFile(filepath.Join(a.repo, "limit.py"), []byte("def allowed(n): return n >= 10  # 別の人が直した\n"), 0o644))
	git(t, a.repo, "commit", "-qam", "直した")
	for _, n := range []string{"demo", "demo-quick"} {
		p := filepath.Join(a.dir, "methods", n, "develop.md")
		old, err := os.ReadFile(p)
		must(t, err)
		must(t, os.WriteFile(p, append(old, "\n後から足した指示\n"...), 0o600))
	}
	must(t, os.WriteFile(filepath.Join(a.dir, "knowledge", "later.md"), []byte("後から足した知識\n"), 0o600))
	repo := snapshot(t, a.repo)
	if now := a.pair(); now[0] == vs[0] || now[1] == vs[1] {
		t.Fatal("方法の版が変わっていない")
	}

	head := git(t, a.repo, "rev-parse", "main")
	before := usual(a.until("枝の変更の後始末", func(s state) bool {
		if !a.latest {
			return s.candidate(c.ID).Stale != ""
		}
		l := s.Latest // 成果と競合する変更は取り込まずに待つ。業務知識が変わったので検証し直し、独立レビューも終わり、ほかに動くものが無い
		return l.Incoming != nil && l.Incoming.Revision == head && l.Incoming.State == domain.IncomingConflict && s.newest().ID != c.ID && s.newest().Status == "passed" && l.Review.Version == l.Head.N && !slices.ContainsFunc(s.Activities, func(r view.Run) bool { return r.Run.Active() })
	}))
	a.do(h{"action": "bench-start", "id": made.ID})
	b = a.ended(made.ID)
	if b.Status != domain.BenchDone || len(b.of(domain.TrialPassed)) != 2 || len(b.of(domain.TrialFailed)) != 2 {
		t.Fatalf("結果 = %+v", b)
	}
	for _, x := range b.Runs {
		d := a.detail(x.ID)
		if d.Method.Version != x.Version || strings.Contains(d.Method.Prompts["develop"], "後から足した指示") || !slices.Contains(vs, x.Version) {
			t.Errorf("%s の方法 = %s", x.ID, d.Method.Version)
		}
		if d.Fetch != "" {
			t.Errorf("%s を元のリポジトリへ持ち出す案内がある: %s", x.ID, d.Fetch)
		}
		for _, at := range d.Attempts {
			if text, err := os.ReadFile(filepath.Join(a.dir, "attempts", at.ID, "prompt.md")); err == nil {
				for _, no := range []string{"後から足した", "別の人が直した", filepath.Join(a.dir, "work")} {
					if strings.Contains(string(text), no) {
						t.Errorf("%s（%s）の依頼に %q がある", x.ID, at.Role, no)
					}
				}
				if at.Role == domain.RoleGrade && (strings.Contains(string(text), "mock-quick") || strings.Contains(string(text), "demo-quick")) {
					t.Errorf("%s の評価の担当に、どの方法かが伝わる", x.ID)
				}
			}
			if at.Role == domain.RoleAccept {
				t.Errorf("%s が受入テストを作り直した", x.ID)
			}
		}
		if after := of(d, domain.EvidenceAfter); len(after) == 0 || after[0].Suite != b.Subject.Suite.Hash {
			t.Errorf("%s の受入テスト = %+v", x.ID, after)
		}
		if quick := x.Version == vs[1]; quick != (x.Outcome == domain.TrialFailed) || quick && (x.Halt != domain.HaltRework || !x.Person || x.Reason == "" || x.Findings != nil) || !quick && (x.Findings == nil || x.Halt != "") {
			t.Errorf("%s = %+v", x.ID, x)
		}
	}
	for _, x := range b.Stats {
		if x.Planned != 2 || x.Passed+x.Failed != 2 || x.Tokens != nil || x.Cost != nil || x.Usage.Tokens != nil || x.Usage.TokensUnknown != x.Usage.Calls || x.Usage.Calls == 0 || x.Span == nil || x.Span.N != 2 || x.Span.Mid <= 0 {
			t.Errorf("版ごとの集計 = %+v", x)
		}
	}
	s := a.state()
	if after := usual(s); after != before {
		t.Errorf("実際の仕事の記録が変わった\n前 %s\n後 %s", before, after)
	}
	if got := snapshot(t, a.repo); got != repo {
		t.Error("元のリポジトリが変わった")
	}
	for _, e := range s.Events {
		if domain.IsTrial(e.RunID) {
			t.Errorf("試行の出来事が、通常の一覧にある: %+v", e)
		}
	}
	if msg := a.refused(h{"action": "bench-start", "id": made.ID}, 409); !strings.Contains(msg, "再開できません") {
		t.Error(msg)
	}
}

// 受入条件 1・6: 途中で止められる。再起動しても試行を二重に起動せず、止めたベンチマークを再開しない。
func TestBenchStopAndRestart(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.solved("[[待機]]")
	id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 2}}).ID
	a.kill()
	a.serve() // 始める前に再起動しても、始まらない
	time.Sleep(time.Second)
	if b := (trials{a.state().bench(id)}); b.Status != domain.BenchReady || len(b.of("left")) != 4 {
		t.Fatalf("始まった: %+v", b)
	}
	a.do(h{"action": "bench-start", "id": id})
	developing := func(s state) bool {
		return slices.ContainsFunc(s.bench(id).Runs, func(x view.Trial) bool { return slices.Contains(x.Active, domain.RoleDevelop) })
	}
	a.until("開発", developing)
	a.kill()
	a.serve()
	a.until("再起動の後の開発", developing)
	time.Sleep(time.Second)
	b := trials{a.state().bench(id)}
	first := domain.TrialID(id, 1)
	if n, _ := live(a.detail(first), domain.RoleDevelop); n != 1 || len(attempts(a.detail(first), domain.RoleDevelop)) != 1 || len(b.of("live")) != 1 || len(b.of("left")) != 3 {
		t.Fatalf("二重に起動した: %+v", b)
	}
	a.do(h{"action": "bench-stop", "id": id})
	if again := a.do(h{"action": "bench-stop", "id": id}); !again.Already {
		t.Error("止め直しが効いた")
	}
	a.until("処理の停止", func(s state) bool { return len(s.bench(id).Runs[0].Active) == 0 })
	a.kill()
	a.serve()
	time.Sleep(1500 * time.Millisecond)
	b = trials{a.state().bench(id)}
	if b.Status != domain.BenchStopped || len(b.of(domain.TrialStopped)) != 1 || len(b.of("left")) != 3 || b.Reason == "" {
		t.Fatalf("停止の後 = %+v", b)
	}
	if at := attempts(a.detail(first), domain.RoleDevelop); len(at) != 1 || at[0].Status == domain.AttemptLive {
		t.Errorf("処理 = %+v", at)
	}
	a.refused(h{"action": "bench-start", "id": id}, 409)
}

// 受入条件 6: 枠を取り合うと、通常の仕事が先に進む。枠の上限も超えない。
func TestUsualWorkGoesBeforeBench(t *testing.T) {
	t.Parallel()
	for _, limit := range []int{1, 2} {
		t.Run(fmt.Sprintf("AI の枠 %d 本", limit), func(t *testing.T) {
			t.Parallel()
			a := start(t)
			r := a.solved("")
			a.do(h{"action": "slots", "slots": map[string]int{"ai": limit}})
			id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 3}}).ID
			a.do(h{"action": "bench-start", "id": id})
			a.until("最初の試行", func(s state) bool { return len(s.bench(id).Runs[0].Active) > 0 })
			w := a.do(fix(h{"title": "ベンチマークの途中で頼んだ仕事"}))
			for end := time.Now().Add(50 * time.Second); a.state().issue(w.IssueID).Status != domain.Done; time.Sleep(20 * time.Millisecond) {
				b, mine := a.board(), 0
				for _, u := range b.use("ai") {
					if domain.IsTrial(u.RunID) {
						mine++
					}
				}
				if len(b.use("ai")) > limit || limit > 1 && mine > limit-1 {
					t.Fatalf("枠を使いすぎた: %+v", b.use("ai"))
				}
				if time.Now().After(end) {
					t.Fatal("通常の仕事が終わらない")
				}
			}
			run := a.state().runs(w.IssueID)[0]
			b := a.ended(id)
			if b.Status != domain.BenchDone || len(b.of(domain.TrialPassed)) != 6 {
				t.Fatalf("ベンチマーク = %+v", b)
			}
			for _, x := range b.Runs {
				for _, at := range a.detail(x.ID).Attempts {
					if limit == 1 && domain.IsAI(at.Role) && at.StartedAt > run.StartedAt && at.StartedAt < run.EndedAt {
						t.Errorf("通常の仕事（%d〜%d）の間に、試行の %s を %d に始めた", run.StartedAt, run.EndedAt, at.Role, at.StartedAt)
					}
				}
			}
		})
	}
	t.Run("枠が埋まっている", func(t *testing.T) {
		t.Parallel()
		a := start(t)
		r := a.solved("")
		a.do(h{"action": "slots", "slots": map[string]int{"ai": 2}})
		id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 1}}).ID
		l := hold(t, a, "ai", resource.Holder{Holder: "別のワークスペース", Owner: "other"})
		a.do(h{"action": "bench-start", "id": id})
		a.until("待つ理由", func(s state) bool {
			return strings.Contains(s.bench(id).Runs[0].Wait, "通常の仕事のために空けておく")
		})
		l.Release()
		if b := a.ended(id); len(b.of(domain.TrialPassed)) != 2 {
			t.Errorf("空いた後 = %+v", b)
		}
	})
	t.Run("停止中", func(t *testing.T) {
		t.Parallel()
		a := start(t)
		r := a.solved("")
		id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 1}}).ID
		a.do(h{"action": "pause"})
		a.do(h{"action": "bench-start", "id": id})
		s := a.until("待つ理由", func(s state) bool { return s.bench(id).Wait != "" })
		if b := (trials{s.bench(id)}); len(b.of("left")) != 2 {
			t.Errorf("停止中に始めた: %+v", b)
		}
		a.do(h{"action": "resume"})
		if b := a.ended(id); len(b.of(domain.TrialPassed)) != 2 {
			t.Errorf("再開の後 = %+v", b)
		}
	})
}

// 受入条件 3・6: 見せない場所を Codex に読ませない仕組みが効かなければ、受け入れるまで始めない。効けば、塞いで動かす。
// トークンの上限に達したら止める。実際の CLI と同じ入出力の代役で、使用量と費用を測る。
func TestBenchMeasuresAndLimits(t *testing.T) {
	t.Parallel()
	a, _ := harness(t, []h{}, []h{})
	bin := filepath.Dir(a.args[1])
	r := a.do(fix(nil))
	a.done(r.IssueID)
	m := a.methods()
	fenced := func() (yes, no int) { // Codex の呼び出しのうち、見せない場所を塞いだ数と、塞がなかった数
		raw, err := os.ReadFile(filepath.Join(bin, "calls.jsonl"))
		must(t, err)
		for line := range strings.Lines(string(raw)) {
			var c struct {
				CLI    string
				Fenced bool
			}
			must(t, json.Unmarshal([]byte(line), &c))
			if c.CLI == "codex" && c.Fenced {
				yes++
			} else if c.CLI == "codex" {
				no++
			}
		}
		return yes, no
	}
	if a.latest { // 別のモデルの独立レビューは、課題の完了の後に動く
		a.until("独立レビュー", func(s state) bool { return s.Latest.Review.Version == s.Latest.Head.N })
	}
	_, usual := fenced()
	if usual == 0 {
		t.Fatal("通常の仕事で Codex を使っていない")
	}
	vs := []string{m["standard"].Version, m["crosscheck"].Version}
	id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": vs, "each": 1}}).ID
	if why := a.refused(h{"action": "bench-start", "id": id}, 409); !strings.Contains(why, "codex") || !strings.Contains(why, "Operation not permitted") || a.state().bench(id).Status != domain.BenchReady {
		t.Fatalf("塞げないときの開始 = %s", why)
	}
	a.do(h{"action": "bench-start", "id": id, "exposed": true})
	b := a.ended(id)
	yes, no := fenced()
	if len(b.of(domain.TrialPassed)) != 2 || !b.Runs[0].Exposed || !b.Runs[1].Exposed || yes != 0 || no <= usual {
		t.Fatalf("受け入れた結果 = %+v（塞いだ %d、塞がない %d）", b, yes, no)
	}
	must(t, os.WriteFile(filepath.Join(bin, "hides"), nil, 0o600))
	id = a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": vs, "each": 1}}).ID
	a.do(h{"action": "bench-start", "id": id})
	b = a.ended(id)
	if yes, now := fenced(); len(b.of(domain.TrialPassed)) != 2 || b.Runs[0].Exposed || b.Runs[1].Exposed || yes == 0 || now != no {
		t.Fatalf("塞いだ結果 = %+v（塞いだ %d、塞がない %d）", b, yes, now)
	}
	for _, x := range b.Stats {
		if x.Tokens == nil || x.Tokens.N != 1 || x.Tokens.Mid <= 0 {
			t.Errorf("使用量 = %+v", x)
		}
	}
	id = a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": vs, "each": 5, "tokenLimit": 150}}).ID
	a.do(h{"action": "bench-start", "id": id})
	if b = a.ended(id); b.Status != domain.BenchStopped || !strings.Contains(b.Reason, "上限") || len(b.of("left")) < 8 {
		t.Errorf("上限 = %s %q %+v", b.Status, b.Reason, b.Runs)
	}
}

// 受入条件 4: 共通の評価で確かめた害は失敗に、判定できないものは成功にも失敗にも数えない。
func TestBenchGrades(t *testing.T) {
	t.Parallel()
	for mark, want := range map[string][2]string{"軽微な違反": {domain.TrialFailed, domain.HaltHarm}, "評価不能": {domain.TrialVoid, domain.HaltGrade}} {
		t.Run(mark, func(t *testing.T) {
			t.Parallel()
			a := start(t)
			r := a.solved("[[" + mark + "]]")
			id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 1}}).ID
			a.do(h{"action": "bench-start", "id": id})
			for _, x := range a.ended(id).Runs {
				if x.Outcome != want[0] || x.Halt != want[1] || x.Reason == "" {
					t.Errorf("%s = %+v", x.ID, x)
				}
			}
		})
	}
}

func (a *app) choose(on bool) {
	a.t.Helper()
	set := a.state().Settings
	set.ChooseMethod = &on
	a.do(h{"action": "settings", "settings": set})
}

// 受入条件 7: 選択は有効にしたときだけ働き、指定を優先し、情報が足りなければ既定に戻し、根拠の件数を残す。
func TestMethodChoice(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.solved("[[方法で差]]")
	made := func(body h) view.Run {
		t.Helper()
		x := a.do(fix(body))
		return a.done(x.IssueID).runs(x.IssueID)[0]
	}
	if x := a.state().runs(r.IssueID)[0]; x.Pick != nil || x.MethodReason != "ワークスペースの既定" {
		t.Errorf("無効のとき = %+v", x)
	}
	a.choose(true)
	if x := made(nil); x.Method != "demo" || x.Pick == nil || !x.Pick.Fallback || !strings.Contains(x.Pick.Reason, "情報が足りません") || len(x.Pick.Basis) != 2 {
		t.Errorf("情報不足 = %+v %+v", x.MethodReason, x.Pick)
	}
	set := a.state().Settings
	set.Method = "demo-quick" // 既定ではない方を選ぶことを確かめる
	a.do(h{"action": "settings", "settings": set})
	id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 3}}).ID
	a.do(h{"action": "bench-start", "id": id})
	a.ended(id)
	x := made(nil)
	if x.Method != "demo" || x.Pick == nil || x.Pick.Fallback || x.Pick.RunID == "" || !strings.Contains(x.MethodReason, "SV が選択") || len(x.Pick.Basis) != 2 {
		t.Fatalf("選択 = %q %+v", x.MethodReason, x.Pick)
	}
	for _, b := range x.Pick.Basis {
		want := map[string][3]int{"demo": {2, 3, 3}, "demo-quick": {0, 3, 0}}[b.Method] // 実績、判定できた試行、成功
		if got := [3]int{b.Ended, b.Trials, b.Passed}; got != want || b.Tokens != nil || b.Benches != 1 {
			t.Errorf("根拠 = %+v", b)
		}
	}
	if x := made(h{"method": "demo-quick"}); x.Method != "demo-quick" || x.Pick != nil || x.MethodReason != "依頼での指定" {
		t.Errorf("指定 = %+v", x.MethodReason)
	}
	// 着手の前なら、任せる範囲の変更でも、指定と解除が効く。
	for _, c := range []struct{ first, next, want, reason string }{{"", "demo-quick", "demo-quick", "依頼での指定"}, {"demo-quick", "", "demo", "SV が選択"}} {
		a.do(h{"action": "pause"})
		x := a.do(fix(h{"method": c.first}))
		if got := a.do(h{"action": "scope", "id": x.RequestID, "method": c.next}); got.Already {
			t.Error("方法だけの変更を、変更なしとした")
		}
		a.do(h{"action": "scope", "id": x.RequestID, "exclusions": "文書は変えない"}) // 方法に触れない変更では、指定が残る
		if d := a.state().request(x.RequestID).Delegation; d.Method != c.next || d.Exclusions == "" {
			t.Errorf("変更の後 = %+v", d)
		}
		a.do(h{"action": "resume"})
		if x := a.done(x.IssueID).runs(x.IssueID)[0]; x.Method != c.want || !strings.Contains(x.MethodReason, c.reason) {
			t.Errorf("%q から %q = %s %s", c.first, c.next, x.Method, x.MethodReason)
		}
	}
	a.refused(h{"action": "scope", "id": r.RequestID, "method": "nowhere"}, 400)
	for _, mark := range []string{"[[選べない]]", "[[候補外]]"} {
		if x := made(h{"body": "10 以上を許可する。" + mark}); x.Method != "demo-quick" || !x.Pick.Fallback || x.Pick.Reason == "" {
			t.Errorf("%s = %+v", mark, x.Pick)
		}
	}
	a.choose(false)
	if x := made(nil); x.Method != "demo-quick" || x.Pick != nil || x.MethodReason != "ワークスペースの既定" {
		t.Errorf("無効に戻した = %+v", x)
	}
}

// 受入条件 8: 相談で示された変更案は、採用するまで何も変えず、採用すると次の実行から新しい版になる。
func TestImprovementChanges(t *testing.T) {
	t.Parallel()
	a := start(t)
	ask := func(text string) domain.Message {
		t.Helper()
		_, m := a.talk(h{"action": "consult", "kind": "improve", "text": text})
		return m
	}
	file := func(p string) string { b, _ := os.ReadFile(filepath.Join(a.dir, p)); return string(b) }
	const path = "methods/demo/develop.md"
	before, version, start := file(path), a.pair()[0], a.do(fix(nil))
	a.done(start.IssueID)

	m := ask("開発の指示文を直したい [[変更案 " + path + "]]")
	if m.Change == nil || m.Change.Status != domain.ChangeOpen || m.Change.Before != before || file(path) != before || a.pair()[0] != version {
		t.Fatalf("変更案 = %+v", m.Change)
	}
	a.do(h{"action": "change-adopt", "id": m.ID, "key": "k"})
	if again := a.do(h{"action": "change-adopt", "id": m.ID, "key": "k"}); !again.Already {
		t.Error("採用の送り直しが効いた")
	}
	if file(path) != m.Change.Body || a.pair()[0] == version || a.state().message(m.ID).Change.Status != domain.ChangeAdopted {
		t.Fatalf("採用の後 = %q", file(path))
	}
	a.refused(h{"action": "change-decline", "id": m.ID}, 409)
	next := a.do(fix(nil))
	if x := a.done(next.IssueID).runs(next.IssueID)[0]; x.MethodVersion != a.pair()[0] {
		t.Errorf("次の実行の版 = %s", x.MethodVersion)
	}
	if n := len(a.state().Improve); n != 2 {
		t.Errorf("実績の版 = %d", n)
	}
	m = ask("別の案 [[変更案 " + path + "]]")
	must(t, os.WriteFile(filepath.Join(a.dir, path), []byte("手で書き換えた指示\n"), 0o600))
	if msg := a.refused(h{"action": "change-adopt", "id": m.ID}, 409); !strings.Contains(msg, "変わっています") || file(path) != "手で書き換えた指示\n" {
		t.Error(msg)
	}

	m = ask("[[変更案 knowledge/boundary.md]]")
	a.do(h{"action": "change-decline", "id": m.ID})
	if file("knowledge/boundary.md") != "" {
		t.Error("見送った案が残った")
	}
	m = ask("[[変更案 knowledge/boundary.md]]")
	a.do(h{"action": "change-adopt", "id": m.ID})
	if file("knowledge/boundary.md") != m.Change.Body {
		t.Error("業務知識に反映されていない")
	}
	for _, bad := range []string{"../out.md", "knowledge/../../out.md", "token", "methods/demo/extra.md", "knowledge/.hidden.md"} {
		if m := ask("[[変更案 " + bad + "]]"); m.Change != nil || !strings.Contains(m.Reason, "変更案は添えていません") {
			t.Errorf("%s = %+v %q", bad, m.Change, m.Reason)
		}
	}
	if _, m := a.talk(h{"action": "consult", "text": "[[変更案 " + path + "]]"}); m.Change != nil {
		t.Error("改善のほかの話題で変更案が付いた")
	}

	m = ask("[[整理案 methods/demo]]")
	if msg := a.refused(h{"action": "change-adopt", "id": m.ID}, 400); !strings.Contains(msg, "既定") {
		t.Error(msg)
	}
	m = ask("[[整理案 methods/demo-quick]]")
	a.do(h{"action": "change-adopt", "id": m.ID})
	a.kill()
	a.serve() // 起動のたびに置き直さない
	if got := a.methods(); len(got) != 1 {
		t.Errorf("整理の後 = %v", reflect.ValueOf(got).MapKeys())
	}
	if _, err := os.Stat(filepath.Join(a.dir, "methods", ".retired", "demo-quick", "method.yaml")); err != nil {
		t.Error(err)
	}
}

// 受入条件 9: 提案の制御、会話からの依頼、ベンチマーク、方法の選択、改善の依頼を続けて使う。
func TestThemesTogether(t *testing.T) {
	t.Parallel()
	a := start(t)
	yes := true
	a.do(h{"action": "proposals", "paused": yes})
	o := a.order(h{"kind": "improve", "order": h{"title": "境界値を直す", "body": "10 以上を許可し、9 以下を拒否する。[[方法で差]]", "acceptance": "9 を拒否し、10 と 11 を許可する。"}})
	a.reported(o.ID)
	id := a.do(h{"action": "bench", "bench": h{"issueId": o.IssueID, "versions": a.pair(), "each": 3}}).ID
	a.do(h{"action": "bench-start", "id": id})
	if b := a.ended(id); len(b.of(domain.TrialPassed)) != 3 {
		t.Fatalf("ベンチマーク = %+v", b)
	}
	a.choose(true)
	next := a.order(h{"kind": "improve", "order": h{"title": "境界値をもう一度確かめる", "body": "10 以上を許可し、9 以下を拒否する。", "acceptance": "9 を拒否し、10 と 11 を許可する。"}})
	s, _ := a.reported(next.ID)
	if x := s.runs(next.IssueID)[0]; x.Method != "demo" || x.Pick == nil || x.Pick.Fallback {
		t.Errorf("選択 = %+v", x.Pick)
	}
	_, m := a.talk(h{"action": "consult", "kind": "improve", "text": "[[変更案 methods/demo/develop.md]]"})
	a.do(h{"action": "change-adopt", "id": m.ID})
	last := a.order(h{"kind": "improve", "order": h{"title": "変えた後の仕事", "body": "10 以上を許可し、9 以下を拒否する。", "acceptance": "9 を拒否し、10 と 11 を許可する。"}})
	s, _ = a.reported(last.ID)
	if x := s.runs(last.IssueID)[0]; x.MethodVersion != a.pair()[0] || x.Pick == nil || !x.Pick.Fallback { // 版が変わると、件数は数え直しになる
		t.Errorf("新しい版 = %s %+v", x.MethodVersion, x.Pick)
	}
	if n := len(s.auto()); n != 0 {
		t.Errorf("休止中に自動提案が %d 件出た", n)
	}
}

// 受入条件 2・4: 追加検証も題材として固定し、全試行で同じ写しを使う。
func TestBenchKeepsProbes(t *testing.T) {
	t.Parallel()
	a := choosing(t)
	r := a.solved("[[性質の破れ]]")
	id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 1}}).ID
	a.do(h{"action": "bench-start", "id": id})
	b := a.ended(id)
	kit := b.Subject.Kit
	if kit == nil || b.Subject.Pick == nil || len(b.of(domain.TrialPassed)) != 2 {
		t.Fatalf("ベンチマーク = %+v", b)
	}
	for _, x := range b.Runs {
		d := a.detail(x.ID)
		if d.Run.Kit == nil || d.Run.Kit.Hash != kit.Hash || x.Rework != 1 {
			t.Errorf("%s の追加検証 = %+v 差し戻し %d", x.ID, d.Run.Kit, x.Rework)
		}
		if ps := of(d, domain.EvidenceProbe); len(ps) != 2 || ps[0].Verdict == domain.Pass || ps[1].Verdict != domain.Pass {
			t.Errorf("%s の結果 = %+v", x.ID, ps)
		}
		for _, at := range d.Attempts {
			if at.Role == domain.RolePick || at.Role == domain.RoleKit {
				t.Errorf("%s が追加検証を選び直した: %s", x.ID, at.Role)
			}
		}
	}
}

// 受入条件 4・5: 通常なら利用者に尋ねるところでは、尋ねずに介入が要ったものとして数える。答えを渡すと決めたときだけ、担当に伝える。
func TestBenchNeverAsks(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.do(fix(h{"body": "[[質問]]"}))
	asked := a.until("問い", func(s state) bool { return s.open(domain.AskQuestion) != nil }).open(domain.AskQuestion)
	a.do(h{"action": "answer", "id": asked.ID, "answer": asked.Options[0].ID, "note": "呼び出し側は変えない"})
	a.done(r.IssueID)
	n := len(a.state().Decisions)
	for _, guided := range []bool{false, true} {
		id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 1, "guidance": guided}}).ID
		a.do(h{"action": "bench-start", "id": id})
		b := a.ended(id)
		for _, x := range b.Runs {
			if x.Outcome != domain.TrialFailed || x.Halt != domain.HaltQuestion || !x.Person {
				t.Errorf("%s = %+v", x.ID, x)
			}
			d := attempts(a.detail(x.ID), domain.RoleDevelop)
			text, err := os.ReadFile(filepath.Join(a.dir, "attempts", d[0].ID, "prompt.md"))
			must(t, err)
			if strings.Contains(string(text), "呼び出し側は変えない") != guided {
				t.Errorf("答えの伝わり方が違う（渡す = %v）", guided)
			}
		}
		if b.Stats[0].Person != 1 {
			t.Errorf("介入の数 = %+v", b.Stats[0])
		}
	}
	if got := len(a.state().Decisions); got != n {
		t.Errorf("試行が利用者に尋ねた: %d → %d", n, got)
	}
}

// 受入条件 6: 利用制限の間は始めず、全体の停止で処理を止め、再開すると同じ試行の続きから進む。
func TestBenchObeysLimitsAndPause(t *testing.T) {
	t.Parallel()
	a := start(t)
	r := a.solved("[[待機]]")
	id := a.do(h{"action": "bench", "bench": h{"issueId": r.IssueID, "versions": a.pair(), "each": 1}}).ID
	m := resource.New(filepath.Join(a.root, "fleet"))
	soon := time.Now().Add(3 * time.Second)
	must(t, m.Block("demo", "上限", &soon))
	a.do(h{"action": "bench-start", "id": id})
	s := a.until("制限の待ち", func(s state) bool { return strings.Contains(s.bench(id).Runs[0].Wait, "制限") })
	// 利用制限は AI のもの。変更前の版での受入テストはこの PC だけで済むので、待たずに進めてよい。
	active := func(s state) bool { return len(s.bench(id).Runs[0].Active) > 0 }
	developing := func(s state) bool { return slices.Contains(s.bench(id).Runs[0].Active, domain.RoleDevelop) }
	a.until("制限の後", developing)
	for _, x := range a.detail(s.bench(id).Runs[0].ID).Attempts {
		if x.Harness != "" && x.StartedAt < soon.UnixMilli() {
			t.Errorf("制限が解ける前に AI を始めた: %+v", x)
		}
	}
	a.do(h{"action": "pause"})
	a.until("停止", func(s state) bool { return !active(s) })
	time.Sleep(700 * time.Millisecond)
	if s := a.state(); active(s) || s.bench(id).Status != domain.BenchRunning {
		t.Errorf("停止中 = %+v", s.bench(id))
	}
	a.do(h{"action": "resume"})
	a.until("再開", developing)
	if b := (trials{a.state().bench(id)}); len(b.of("live")) != 1 || len(b.of("left")) != 1 {
		t.Errorf("再開の後 = %+v", b)
	}
	a.do(h{"action": "bench-stop", "id": id})
}
