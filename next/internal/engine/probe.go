package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// 必須の検証に加える検証を、SV が課題ごとに選び、選んだものを提出版で動かす。
// 選択と作成は開発と並行して進め、選ばなかった課題を待たせない。合格しなかった結果は、レビューの指摘と同じ判断に渡す。

const maxKits = 3 // 追加検証を作り直す回数の上限（最初の 1 回を含む）。超えたら、実施できないものとして判断に渡す

// ---- 選択 ----

// pickJob は、同じ役割の終わった試行と作業場所を分けるだけで、読むのは開始版だけ。
func (e *Engine) pickJob(v *view) job {
	r := v.run
	round := count(v.evidence, domain.EvidencePick)
	dir := e.work(r.ID, fmt.Sprintf("pick-%d", round))
	return job{role: domain.RolePick, round: round, revision: r.Base, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, r.Base, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			refs := e.refDirs(r.Refs)
			return aiCall{prompt: pickPrompt(v, lastError(v, domain.RolePick, round), refs), workDir: dir, readDirs: refPaths(refs), access: "read",
				task: map[string]any{"role": domain.RolePick, "title": v.issue.Title, "body": v.issue.Body}}, nil
		}}
}

// lastError は、同じ依頼への前の答えを使えなかった理由。
func lastError(v *view, role string, round int) (why string) {
	for _, x := range v.attempts {
		if x.Role == role && x.Round == round && x.ErrorKind == "schema" {
			why = x.Error
		}
	}
	return why
}

type pickOut struct {
	Reason string         `json:"reason"`
	Probes []domain.Probe `json:"probes"`
}

// pickEvidence は、SV の選択を証拠にする。根拠の欠けた選択は使わない。
func pickEvidence(v *view, a domain.Attempt) (*domain.Evidence, error) {
	var out pickOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return nil, err
	}
	if err := domain.CheckProbes(out.Reason, out.Probes); err != nil {
		return nil, err
	}
	ev := &domain.Evidence{RunID: v.run.ID, AttemptID: a.ID, Kind: domain.EvidencePick, Revision: a.Revision, RefsKey: domain.RefsKey(v.run.Refs), Delegation: a.Delegation,
		Model: a.ModelActual, SessionID: a.SessionID, Verdict: domain.Plain, Summary: out.Reason}
	for i, p := range out.Probes {
		p.ID, p.Blocked = fmt.Sprintf("V%d", i+1), ""
		if len(p.Command) == 0 {
			p.Proof = "" // 作る担当が決める
		}
		ev.Verdict, ev.Probes = domain.Chosen, append(ev.Probes, p)
	}
	return ev, nil
}

// ---- 作成 ----

// unmade は、これから作る追加検証。対象の版にあるものと、もう固定したものは除く。
func unmade(r domain.Run, pick domain.Evidence) []domain.Probe {
	return slices.DeleteFunc(slices.Clone(pick.Probes), func(p domain.Probe) bool { _, _, ok := r.Resolve(pick, p); return ok })
}

// arrange は、追加検証の選択と作成を、開発の進み方に関わらず進める。
func (e *Engine) arrange(ctx context.Context, v *view) error {
	if v.method.Verify == "" {
		return nil
	}
	pick := domain.Find(v.evidence, v.run, domain.EvidencePick)
	if pick == nil {
		_, err := e.ensure(ctx, v, e.pickJob(v))
		return err
	}
	if len(unmade(v.run, *pick)) == 0 {
		return nil
	}
	a, err := e.ensure(ctx, v, e.kitJob(v, *pick))
	if err != nil || a == nil {
		return err
	}
	return e.takeKit(v, *pick, *a)
}

func (e *Engine) kitJob(v *view, pick domain.Evidence) job {
	r := v.run
	round := r.KitRound
	for _, x := range v.attempts { // 範囲が変わって選び直したら、前の選択のために作ったものを使わない
		if x.Role == domain.RoleKit && x.About != pick.ID {
			round = max(round, x.Round+1)
		}
	}
	dir := e.work(r.ID, fmt.Sprintf("kit-%d", round))
	return job{role: domain.RoleKit, round: round, revision: r.Base, about: pick.ID, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			if err := e.Git.Checkout(ctx, mirror, r.Base, filepath.Join(dir, "repo"), "", true); err != nil {
				return err
			}
			tests := filepath.Join(dir, "tests")
			if _, err := os.Stat(tests); err == nil {
				return nil
			}
			if err := os.MkdirAll(tests, 0o755); err != nil || r.Kit == nil || r.Kit.About != pick.ID {
				return err
			}
			return copyWritable(e.suiteDir(r.Kit.Hash), tests)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			refs := e.refDirs(r.Refs)
			full, follow := kitPrompt(v, unmade(r, pick), refs)
			return aiCall{prompt: full, followUp: follow, workDir: dir, readDirs: refPaths(refs), access: "write",
				task: map[string]any{"role": domain.RoleKit, "title": v.issue.Title, "body": v.issue.Body, "probes": unmade(r, pick)}}, nil
		}}
}

type kitOut struct {
	Summary string         `json:"summary"`
	Items   []domain.Probe `json:"items"`
}

// takeKit は、作られた追加検証の内容とコマンドを固定する。足りないところは作り直しを頼み、上限で「実施できない」とする。
func (e *Engine) takeKit(v *view, pick domain.Evidence, a domain.Attempt) error {
	var out kitOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return err
	}
	extra, err := json.Marshal(out.Items)
	if err != nil {
		return err
	}
	from, missing := e.work(v.run.ID, fmt.Sprintf("kit-%d", a.Round), "tests"), "tests/ にファイルがありません"
	hash, files, err := hashTree(from, string(extra))
	if d, serr := os.Lstat(from); err != nil || serr != nil || !d.IsDir() { // 担当が消したか、読めない。何も無いものとして、報告は受け取る
		missing = "tests/ が無いか、読めません"
		if from, err = os.MkdirTemp(e.work(v.run.ID), "kit-none-"); err != nil {
			return err
		}
		defer func() { _ = os.Remove(from) }()
		if hash, files, err = hashTree(from, string(extra)); err != nil {
			return err
		}
	}
	kit, bad := &domain.Kit{About: pick.ID, Round: a.Round, Hash: hash}, ""
	for _, p := range unmade(v.run, pick) {
		x := domain.Probe{ID: p.ID, Suite: hash, Blocked: "作る担当の結果に含まれていません"}
		if i := slices.IndexFunc(out.Items, func(x domain.Probe) bool { return x.ID == p.ID }); i >= 0 {
			x = domain.Probe{ID: p.ID, Command: out.Items[i].Command, Proof: out.Items[i].Proof, Suite: hash, Blocked: strings.TrimSpace(out.Items[i].Blocked)}
			if x.Blocked != "" { // 作れないという報告は、作り直しを頼まずに受け取る
				x.Command, x.Proof = nil, ""
				kit.Items = append(kit.Items, x)
				continue
			}
			if err := domain.CheckCommand(x); err != nil {
				x.Blocked = err.Error()
			} else if files == 0 {
				x.Blocked = missing
			}
		}
		if x.Blocked != "" {
			bad += p.ID + ": " + x.Blocked + "\n"
		}
		kit.Items = append(kit.Items, x)
	}
	if bad != "" && kits(v, pick) < maxKits {
		return e.redoKit(v, a.Round, nil, bad)
	}
	if err := freeze(from, e.suiteDir(hash)); err != nil {
		return err
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if r.Kit != nil && r.Kit.Round >= a.Round || r.KitRound > a.Round {
			return false, nil
		}
		if r.Kit != nil && r.Kit.About == kit.About { // 作り直していないものは、前の写しと結果をそのまま使う
			kit.Items = append(slices.Clone(r.Kit.Items), kit.Items...)
		}
		r.Kit, r.KitRound, r.KitNote = kit, a.Round, ""
		return true, t.Emit(domain.Event{Kind: "run.probes_fixed", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: "追加検証を固定しました: " + firstLine(out.Summary)})
	})
}

// kits は、この選択のために作られた回数。
func kits(v *view, pick domain.Evidence) (n int) {
	for _, x := range v.attempts {
		if x.Role == domain.RoleKit && x.About == pick.ID && x.Status == domain.AttemptOK {
			n++
		}
	}
	return n
}

// redoKit は、作り直しを頼む。drop は、固定した中から外して作り直すもの。
func (e *Engine) redoKit(v *view, round int, drop []string, note string) error {
	return e.update(v.run.ID, func(_ *store.Tx, v *view) (bool, error) {
		if v.run.KitRound > round {
			return false, nil
		}
		v.run.KitRound, v.run.KitNote = round+1, clip(note, 8000)
		if len(drop) > 0 {
			kit := *v.run.Kit
			kit.Items = slices.DeleteFunc(slices.Clone(kit.Items), func(x domain.Probe) bool { return slices.Contains(drop, x.ID) })
			v.run.Kit = &kit
		}
		return true, nil
	})
}

// ---- 実行 ----

// probe は、選んだ追加検証を提出版で 1 つずつ動かす。全部の結果が揃えば true。
func (e *Engine) probe(ctx context.Context, v *view) (bool, error) {
	if v.method.Verify == "" {
		return true, nil
	}
	pick := domain.Find(v.evidence, v.run, domain.EvidencePick)
	if pick != nil && len(pick.Probes) == 0 {
		return true, nil
	}
	next := func() error { return nil } // 選択と作成が揃うまでは、arrange が進めている
	if pick != nil && len(unmade(v.run, *pick)) == 0 {
		if next = e.nextProbe(ctx, v, *pick); next == nil {
			return true, nil
		}
	}
	if v.run.Stage != stageProbe { // 残りがあるときだけ段を変える。揃った後のレビューや判断の段を戻さない
		return false, e.state(v.run.ID, domain.Running, stageProbe)
	}
	return false, next()
}

// nextProbe は、まだ終わっていない追加検証の次の一手。全部の結果が揃っていれば nil。
// 作り直すのは、動かなかったものだけ。結果の出たものまで入れ替えると、出た反例が判断に渡らなくなる。
func (e *Engine) nextProbe(ctx context.Context, v *view, pick domain.Evidence) func() error {
	var drop []string
	var note strings.Builder
	for _, p := range pick.Probes {
		ev := domain.ProbeResult(v.evidence, v.run, pick, p.ID)
		p, suite, _ := v.run.Resolve(pick, p)
		switch {
		case ev == nil && p.Blocked != "":
			return func() error { return e.blockedProbe(v, pick, p, suite) }
		case ev == nil:
			return func() error {
				_, err := e.ensure(ctx, v, e.probeJob(v, pick, p, suite))
				return err
			}
		case ev.Verdict == domain.Unknown && suite != "" && p.Blocked == "" && !domain.ProbeFailed(v.evidence, pick, p.ID):
			drop = append(drop, p.ID)
			fmt.Fprintf(&note, "%s: 提出版で動かせませんでした。%s\n%s\n", p.ID, ev.Summary, clip(ev.Detail, 2500))
		}
	}
	if len(drop) > 0 && kits(v, pick) < maxKits && !v.trial() { // 試行では、固定したものをそのまま使う
		return func() error { return e.redoKit(v, v.run.Kit.Round, drop, note.String()) }
	}
	return nil
}

// blockedProbe は、作れなかった追加検証を、実施できなかった結果として残す。
func (e *Engine) blockedProbe(v *view, pick domain.Evidence, p domain.Probe, suite string) error {
	return e.update(v.run.ID, func(t *store.Tx, now *view) (bool, error) {
		r := now.run
		if r.Revision != v.run.Revision || r.Delegation != v.run.Delegation || domain.ProbeResult(now.evidence, r, pick, p.ID) != nil {
			return false, nil
		}
		ev := domain.Evidence{RunID: r.ID, Kind: domain.EvidenceProbe, Revision: r.Revision, Suite: suite, RefsKey: domain.RefsKey(r.Refs), Delegation: r.Delegation, About: pick.ID, Probes: []domain.Probe{p},
			Verdict: domain.Unknown, Summary: "追加検証を用意できませんでした", Detail: p.Blocked, At: t.Now()}
		return false, store.Insert(t, &ev)
	})
}

func (e *Engine) probeJob(v *view, pick domain.Evidence, p domain.Probe, suite string) job {
	r := v.run
	round := 0
	for _, x := range v.attempts { // 止めた試行は続きから、別の版や別の検証は新しい番号で動かす
		if x.Role != domain.RoleProbe {
			continue
		}
		if x.Revision == r.Revision && x.About == pick.ID && x.Suite == suite && x.Probe == p.ID {
			round = max(round, x.Round)
		} else {
			round = max(round, x.Round+1)
		}
	}
	return job{role: domain.RoleProbe, round: round, revision: r.Revision, suite: suite, about: pick.ID, probe: p.ID, slot: "check",
		prepare: func(ctx context.Context, a *domain.Attempt) error {
			return e.checkout(ctx, r.ID, a.ID, 0, r.Revision, suite)
		},
		commands: func(s domain.Settings, a *domain.Attempt) (attempt.Spec, error) {
			c := e.checkCommand(s.CheckNetwork, r.ID, a.ID, 0, suite, p.Command, r.Refs, "追加検証")
			return attempt.Spec{Commands: []attempt.Command{c}, Env: e.checkEnv(r.ID), TimeoutS: p.Minutes * 60}, nil
		}}
}

// probeEvidence は、検査の終わり方に、どの選択の何を動かしたかを加える。確かめた印が出力に無ければ、終了コードが 0 でも合格にしない。
func (e *Engine) probeEvidence(v *view, a domain.Attempt, ev *domain.Evidence) error {
	var p domain.Probe
	ev.About, ev.Probes = a.About, []domain.Probe{{ID: a.Probe}}
	for _, x := range v.evidence {
		for _, chosen := range x.Probes {
			if got, suite, ok := v.run.Resolve(x, chosen); x.ID == a.About && chosen.ID == a.Probe && ok && suite == a.Suite {
				p, ev.Probes = got, []domain.Probe{got}
			}
		}
	}
	if p.ID == "" { // どの選択の結果か言えないものは、合格にしない
		ev.Verdict, ev.Summary = domain.Unknown, "動かした追加検証と、選択の記録が一致しません"
		return nil
	}
	if ev.Verdict == domain.Fail { // 道具によっては、ビルドの失敗や探索の打ち切りも 1 で終わる
		ev.Summary = "不合格でした（終了コード 1）。性質の破れか、検査自体の失敗かは、出力で確かめてください"
	}
	if ev.Verdict != domain.Pass {
		return nil
	}
	for _, name := range []string{"0.out", "0.err"} {
		found, err := contains(filepath.Join(e.path("attempts", a.ID), name), p.Proof)
		if err != nil {
			return err
		}
		if found {
			return nil
		}
	}
	ev.Verdict, ev.Summary = domain.Unknown, "正常に終わりましたが、実際に確かめたことを示す出力がありません"
	ev.Detail = fmt.Sprintf("出力に無いもの: %q\n%s", p.Proof, ev.Detail)
	return nil
}

// contains は、大きな出力も少しずつ読んで、文字列があるかを調べる。
func contains(path, want string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	buf, kept := make([]byte, 1<<20+len(want)), 0
	for {
		n, err := f.Read(buf[kept:])
		if bytes.Contains(buf[:kept+n], []byte(want)) {
			return true, nil
		}
		if errors.Is(err, io.EOF) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		end := kept + n
		kept = min(end, len(want)-1)
		copy(buf, buf[end-kept:end])
	}
}

// ---- 判断と記録に渡す ----

// probeResults は、いまの提出版での追加検証の結果。
func (v *view) probeResults() (out []domain.Evidence) {
	pick := domain.Find(v.evidence, v.run, domain.EvidencePick)
	if v.method.Verify == "" || pick == nil {
		return nil
	}
	for _, p := range pick.Probes {
		if e := domain.ProbeResult(v.evidence, v.run, *pick, p.ID); e != nil {
			out = append(out, *e)
		}
	}
	return out
}

// carried は、解消を確かめていない前の指摘のうち、レビュー担当が確かめるもの。追加検証を動かした結果で分かるものは含めない。
func (v *view) carried() []domain.Finding {
	all := domain.Carried(v.evidence)
	known, _ := domain.ProbeChecks(all, v.probeResults())
	return slices.DeleteFunc(all, func(f domain.Finding) bool { _, ok := known[f.ID]; return ok })
}

// suiteDirs は、レビュー担当と SV が読む、固定した検証の場所。受入テストと、結果を渡す追加検証の写し。
func (e *Engine) suiteDirs(v *view) []string {
	var out []string
	if v.run.Suite != nil {
		out = append(out, e.suiteDir(v.run.Suite.Hash))
	}
	for _, x := range v.probeResults() {
		if d := e.suiteDir(x.Suite); x.Suite != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// probeRecord は、選択と結果を、レビュー担当と SV に伝える文章。
// place は、固定した写しの場所を返す。
func probeRecord(v *view, place func(string) string) string {
	pick := domain.Find(v.evidence, v.run, domain.EvidencePick)
	if v.method.Verify == "" || pick == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "SV の選択の理由: %s\n", pick.Summary)
	if len(pick.Probes) == 0 {
		b.WriteString("追加検証は選んでいません。\n")
	}
	for _, e := range v.probeResults() {
		b.WriteString("\n" + describeProbe(e.Probes[0]))
		if e.Suite != "" {
			fmt.Fprintf(&b, "  - 検証の場所（新しく作って固定した写し。コマンドの FLYWHEEL_TESTS はここを指す）: %s\n", place(e.Suite))
		}
		fmt.Fprintf(&b, "  - 結果（版 %s）: %s。%s\n```\n%s\n```\n", short(e.Revision), verdictName(e.Verdict), e.Summary, clip(e.Detail, 3000))
	}
	return b.String()
}

func describeProbe(p domain.Probe) string {
	var b strings.Builder
	fmt.Fprintf(&b, "- %s %s: %s\n", p.ID, domain.ProbeName(p.Kind), p.Aim)
	for _, x := range [][2]string{{"選んだ理由", p.Why}, {"通常想定する条件", p.Normal}, {"耐性試験の仮定（起きると確かめたものではない）", cmp.Or(strings.TrimSpace(p.Assumed), "なし")},
		{"合格しても未確認の範囲", p.Uncovered}, {"通常想定する条件で破れたときに想定した害", touches(p.Touches)}, {"コマンド", strings.Join(p.Command, " ")}} {
		if x[1] != "" {
			fmt.Fprintf(&b, "  - %s: %s\n", x[0], x[1])
		}
	}
	return b.String()
}

func touches(ts []string) string {
	confirmed, _ := domain.Finding{Touches: ts}.Harms()
	return confirmed
}

func verdictName(verdict string) string {
	return cmp.Or(map[string]string{domain.Pass: "合格", domain.Fail: "不合格（性質の破れか検査自体の失敗かは、出力で確かめる）", domain.Unknown: "実施できていない（合格ではない）", domain.Plain: "追加検証なし", domain.Chosen: "追加検証を選択"}[verdict], verdict)
}

// unproven は、合格していない追加検証。完了しても、未確認のこととして残す。
func (v *view) unproven() (out []string) {
	for _, e := range v.probeResults() {
		if e.Verdict != domain.Pass {
			why := e.Probes[0].Blocked
			if why == "" { // 何が足りずに終わったかは、要約ではなく、出力や断った理由にある
				why = strings.TrimSpace(e.Summary + "\n" + e.Detail)
			}
			text := "追加検証「" + e.Probes[0].Aim + "」は合格していません（" + verdictName(e.Verdict) + "）。破れていた場合の影響: " + e.Probes[0].Impact + "\n合格していない理由: " + why
			out = append(out, strings.ReplaceAll(text, "\n", "\n    ")) // 理由は省かない。2 行目からは、一覧の次の項目に見えないように下げる
		}
	}
	return out
}
