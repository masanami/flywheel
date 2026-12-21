package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

// pull-request 種類の action: sync・push・land（docs/harness-runtime-design.md §5.6.2）。どれも決定的な Go の段で、LLM を呼ばない。
//
// 一時的な失敗（gh・git fetch・git push が通らない）の決まり: 手元と PR の中身を変えていないなら、理由を添えて遷移先
// （レビュー待ち）へ戻せる結果（unavailable・blocked）で返し、変えた後なら失敗で終える。手元を巻き戻す処理は足さない。

// skipCIMarker は、push で走るワークフローを GitHub に止めさせるコミットのメッセージの印（flywheel#2010）。
const skipCIMarker = "[skip ci]"

// retryDelay は、通らなかった gh・git fetch・git push を試し直す前の待ち。
var retryDelay = time.Second

const retryTimes = 3

// prCtx は 1 つの action の実行に要るもの（外部コマンドの起動口と、unit・段・解決した with）。
type prCtx struct {
	e       *Engine
	ctx     context.Context
	u       *runstate.Unit
	step    *workflow.Step
	tools   *stepTools
	with    map[string]json.RawMessage
	dir     string
	runID   string
	attempt int
	// fetchedBase は、land が fetch した宛先の先頭（fetch できていなければ空）。統合ブランチ宛ての記録に使う。
	fetchedBase string
	// forbidDefaultBase は land の with.forbid_default_base。真なら、既定ブランチ宛ての PR を入れない。
	forbidDefaultBase bool
}

func (c *prCtx) git(args ...string) ([]string, toolResult) {
	argv := append([]string{c.e.gitBin()}, args...)
	return argv, c.tools.run(c.dir, argv...)
}

func (c *prCtx) gh(args ...string) ([]string, toolResult) {
	argv := append([]string{c.e.ghBin()}, args...)
	return argv, c.tools.run(c.dir, argv...)
}

func cancelled(r toolResult) bool { return r.how == cancelledByRequest }

// pause は試し直しの前に待つ。取り消しの要求（ctx）が来たら false を返す。
func (c *prCtx) pause() bool { return c.pauseFor(retryDelay) }

func (c *prCtx) pauseFor(d time.Duration) bool {
	if d <= 0 {
		return c.ctx.Err() == nil
	}
	select {
	case <-time.After(d):
		return true
	case <-c.ctx.Done():
		return false
	}
}

// try は f を最大 retryTimes 回、通る（ok）まで試す。最後の結果を返す。取り消されたら（cancelled）そこで止める。
func (c *prCtx) try(f func() toolResult) toolResult {
	var r toolResult
	for i := 0; i < retryTimes; i++ {
		if i > 0 && !c.pause() {
			return toolResult{how: cancelledByRequest, code: -1}
		}
		if r = f(); r.ok() || cancelled(r) {
			return r
		}
	}
	return r
}

func (c *prCtx) str(name string) string {
	s, _ := jsonString(c.with[name])
	return s
}

// skipCI は with.skip_ci（"true" | "false"。書かなければ偽）。真偽の文字列でなければ、偽とは読まずに誤りにする
// （[skip ci] を付ける・外す指定を黙って落とさない）。
func (c *prCtx) skipCI() (bool, *result) {
	switch v := c.str("skip_ci"); v {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		r := stepError("with.skip_ci must be true or false, got %q", v)
		return false, &r
	}
}

func (c *prCtx) number(name string) int {
	n, _ := jsonInt(c.with[name])
	return int(n)
}

// branch は作業ブランチ（払い出した作業ツリーの記録か、いまチェックアウトしているブランチ）。
func (c *prCtx) branch() (string, *result) {
	if ws := c.u.Workspace; ws != nil && c.u.ActiveWorkspace() != "" && ws.Branch != "" {
		return ws.Branch, nil
	}
	argv, r := c.git("rev-parse", "--abbrev-ref", "HEAD")
	if !r.ok() {
		res := toolFailure(r, argv)
		return "", &res
	}
	b := strings.TrimSpace(string(r.stdout))
	if b == "" || b == "HEAD" {
		res := stepError("the working tree %s is not on a branch", c.dir)
		return "", &res
	}
	return b, nil
}

// revParse は rev の全部の桁の SHA（無ければ空）。
func (c *prCtx) revParse(rev string) (string, toolResult) {
	_, r := c.git("rev-parse", "--verify", "-q", rev+"^{commit}")
	if !r.ok() {
		return "", r
	}
	return strings.TrimSpace(string(r.stdout)), r
}

func (c *prCtx) done(out any) result { return builtinOutput(c.step, out) }

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

// --- sync -------------------------------------------------------------------

type syncOutput struct {
	Outcome    string `json:"outcome"`
	Detail     string `json:"detail"`
	HeadSHA    string `json:"head_sha"`
	HeadBefore string `json:"head_before"`
	BaseSHA    string `json:"base_sha"`
}

// sync は宛先の最新を、マージのコミットで作業ブランチへ取り込む（push はしない。rebase・強制 push をしない）。
// 順序は設計 §5.6.2 の sync の 1〜7。ただし 6 は、衝突を直した後の再入（reentry）では current ではなく synced を返す（写した後に変えた点。
// 直したマージのコミットは PR の中身を変えているので、定義が push の前に品質ゲートを通せるようにする。internal/flow/README.md の「取り込みの後の品質ゲート」）。
func (c *prCtx) sync() result {
	base := c.str("base")
	skipCI, bad := c.skipCI()
	if bad != nil {
		return *bad
	}
	expect := c.str("expect_head")
	out := syncOutput{}
	reentry := false
	integHead := "" // 取り込みで fetch した宛先の先頭（統合ブランチ宛てのとき記録する）
	fin := func(outcome, detail string) result {
		if reentry && outcome == "unavailable" {
			// 衝突を直した後の取り込みのコミット（push していない）が手元にある。レビュー待ちへ戻すと、次の取り込みが
			// expect_head と合わず失敗するので、手元を変えた後の一時的な失敗として、ここで失敗で終える。
			return stepError("could not reach origin after the conflict was resolved locally: %s", detail)
		}
		out.Outcome, out.Detail = outcome, detail
		res := c.done(out)
		res.extra = append(res.extra, c.integrationEvent(base, integHead)...)
		return res
	}
	baseRef := "refs/remotes/origin/" + base

	// 1・2: 作業ツリーの状態。
	argv, r := c.git("rev-parse", "-q", "--verify", "MERGE_HEAD")
	if cancelled(r) {
		return result{cancelled: true}
	}
	inMerge := r.ok()
	if !inMerge && (r.startErr != nil || r.how != exited || r.code != 1) {
		return toolFailure(r, argv)
	}
	if !inMerge {
		argv, r = c.git("status", "--porcelain", "--untracked-files=no")
		if !r.ok() {
			return toolFailure(r, argv)
		}
		if strings.TrimSpace(string(r.stdout)) != "" {
			return stepError("the working tree %s has uncommitted changes; commit them before the sync", c.dir)
		}
	}
	head, hr := c.revParse("HEAD")
	if head == "" {
		return toolFailure(hr, []string{"git", "rev-parse", "HEAD"})
	}
	out.HeadSHA, out.HeadBefore = head, head
	if inMerge {
		return fin("unresolved", "マージの途中のまま戻った（衝突を直す段がマージを終えなかった）。")
	}

	// 3: 衝突を直す段の後の再入。HEAD が、先頭 head_before と宛先の先頭 base_sha をちょうど親に持つマージのコミットであること。
	if src := c.conflictSourceStep(); src != "" {
		var prev syncOutput
		_ = json.Unmarshal(c.u.Outputs[src], &prev)
		argv, r = c.git("rev-list", "--parents", "-n", "1", "HEAD")
		if !r.ok() {
			return toolFailure(r, argv)
		}
		f := strings.Fields(string(r.stdout))
		if len(f) != 3 || prev.HeadBefore == "" || f[1] != prev.HeadBefore || f[2] != prev.BaseSHA {
			return fin("not_merge_only", fmt.Sprintf("衝突を直した後の HEAD %s は、先頭 %s と宛先の先頭 %s をちょうど親に持つマージのコミットではない（取り込みのコミットの外に変更を足した）。", head, prev.HeadBefore, prev.BaseSHA))
		}
		reentry = true
		out.HeadBefore, out.BaseSHA = prev.HeadBefore, prev.BaseSHA
	}

	// 4: 取り込み元（宛先の最新）と、origin にある作業ブランチを取る。手元の中身は、遅れているときの早送りのほかは変えない。
	r = c.try(func() toolResult {
		_, r := c.git("fetch", "origin", "+refs/heads/"+base+":"+baseRef)
		return r
	})
	if cancelled(r) {
		return result{cancelled: true}
	}
	if !r.ok() {
		return fin("unavailable", "宛先 "+base+" を取得できなかった（手元は変えていない）: "+firstLine(r.describe([]string{"git", "fetch", "origin", base})))
	}
	if sha, _ := c.revParse(baseRef); sha != "" {
		integHead = sha
	}
	branch, bres := c.branch()
	if bres != nil {
		return *bres
	}
	if res := c.fastForwardFromOrigin(branch, fin); res != nil {
		return *res
	}
	if head, hr = c.revParse("HEAD"); head == "" {
		return toolFailure(hr, []string{"git", "rev-parse", "HEAD"})
	}
	out.HeadSHA = head
	baseSHA, br := c.revParse(baseRef)
	if baseSHA == "" {
		return toolFailure(br, []string{"git", "rev-parse", baseRef})
	}
	if !reentry {
		out.BaseSHA = baseSHA
		out.HeadBefore = head
	}

	// 5: 最初に入ったときだけ、手元の HEAD が渡された先頭と同じことを確かめる（push していない手元のコミットを一緒に出さない）。
	if expect != "" && !reentry && head != expect {
		return fin("head_moved", fmt.Sprintf("手元の HEAD %s が、一致を確かめた PR の先頭 %s と違う（push していない手元のコミットを、取り込みと一緒には出さない）。", head, expect))
	}

	// 6: すでに宛先の先頭を含んでいる。
	_, r = c.git("merge-base", "--is-ancestor", baseRef, "HEAD")
	switch {
	case cancelled(r):
		return result{cancelled: true}
	case r.ok():
		if reentry {
			// 衝突を直したマージのコミットで、PR の中身は取り込み前の先頭 head_before から変わっている。current（何も変えていない）
			// ではなく synced で返す（定義は、synced のときだけ、push の前に品質ゲートを通す）。
			return fin("synced", fmt.Sprintf("宛先 %s の先頭 %s を、衝突を直したマージのコミットで取り込んだ（先頭 %s → %s）。", base, baseSHA, out.HeadBefore, head))
		}
		return fin("current", fmt.Sprintf("HEAD %s は、宛先 %s の先頭 %s をすでに含んでいる。", head, base, baseSHA))
	case r.startErr != nil || r.how != exited || r.code != 1:
		return toolFailure(r, []string{"git", "merge-base", "--is-ancestor", baseRef, "HEAD"})
	}

	// 7: マージのコミットで取り込む。衝突したら、マージの途中のまま返す。
	out.HeadBefore, out.BaseSHA = head, baseSHA
	mergeArgs := []string{"merge", "--no-ff", "--no-edit", "-m", "Merge remote-tracking branch 'origin/" + base + "'"}
	if skipCI {
		mergeArgs = append(mergeArgs, "-m", skipCIMarker) // 題名は変えず、本文に印の行を足す。衝突したときは git が残すマージのメッセージに入り、解いた後の git commit --no-edit が引き継ぐ
	}
	argv, r = c.git(append(mergeArgs, baseSHA)...) // 確かめた SHA を渡す（短い名前 origin/<base> は、同名のタグ・ブランチに解決されうる）
	if cancelled(r) {
		return result{cancelled: true}
	}
	if r.ok() {
		out.HeadSHA, _ = c.revParse("HEAD")
		return fin("synced", fmt.Sprintf("宛先 %s の先頭 %s を、マージのコミットで取り込んだ（先頭 %s → %s）。", base, baseSHA, head, out.HeadSHA))
	}
	if _, mr := c.git("rev-parse", "-q", "--verify", "MERGE_HEAD"); mr.ok() {
		return fin("conflict", fmt.Sprintf("宛先 %s の先頭 %s を取り込む途中で衝突した（先頭 %s。マージの途中のまま）。", base, baseSHA, head))
	}
	return toolFailure(r, argv)
}

// conflictSourceStep は、このステップが衝突を直すステップから直に戻ったときの、衝突を出した取り込みのステップの ID を返す
// （再入でなければ空）。衝突を出したのは、このステップ自身（sync の再実行）か、衝突を直すステップの前に衝突を返した別の
// 取り込みのステップ（land-sync → land-sync-resolve → land-sync-resolved のように、確かめを別ステップに分けた定義）。
// 後者のとき、衝突を出したステップの出力（head_before・base_sha）が確かめの材料になる。
func (c *prCtx) conflictSourceStep() string {
	resolver, ok := c.conflictResolverStep()
	if !ok || !c.enteredFromConflictResolver() {
		return ""
	}
	// 直前は resolver（enteredFromConflictResolver で確認済み）。その前のステップが衝突を返していたものを探す。
	passedResolver := false
	for i := len(c.u.Rounds) - 1; i >= 0; i-- {
		steps := c.u.Rounds[i].Steps
		for j := len(steps) - 1; j >= 0; j-- {
			e := steps[j]
			if !passedResolver {
				if e.Step == resolver {
					passedResolver = true
				}
				continue
			}
			if e.Step == resolver {
				continue // 衝突を直すステップのやり直しの前の試行
			}
			if e.Outcome == "conflict" && c.isSyncStep(e.Step) {
				return e.Step
			}
			return ""
		}
	}
	return ""
}

// isSyncStep は、ID のステップが pull-request 種類の sync の action かを返す。取り込み以外のステップ（command 等）が返した
// conflict は、マージの衝突ではないので、head_before・base_sha の出どころにしない。
func (c *prCtx) isSyncStep(id string) bool {
	if c.e == nil || c.e.WF == nil {
		return false
	}
	s := c.e.WF.Step(id)
	return s != nil && s.Kind == "pull-request" && s.Action == workflow.PRActionSync
}

func (c *prCtx) conflictResolverStep() (string, bool) {
	on := c.step.OnFor("conflict")
	if on == nil || (on.Kind != workflow.TGoto && on.Kind != workflow.TStep) || on.Target == "" {
		return "", false
	}
	return on.Target, true
}

// enteredFromConflictResolver は、このステップへ入る直前に実行したステップが、このステップの conflict の遷移の行き先
// （衝突を直すステップ）だったかを返す。前回の結果が conflict でも、直前が別のステップ（衝突の確かめを別ステップに分けた定義で、
// 品質ゲート落ち → 直す → コミットを経て戻ったとき等）なら、再入ではなく通常の取り込みとして扱う。
// 直前は実行の記録（ラウンドの Steps）から読む。このステップ自身の実行（実行中のものと、やり直しの前の試行）は飛ばし、ラウンドをまたいで遡る。
func (c *prCtx) enteredFromConflictResolver() bool {
	target, ok := c.conflictResolverStep()
	if !ok {
		return false
	}
	for i := len(c.u.Rounds) - 1; i >= 0; i-- {
		steps := c.u.Rounds[i].Steps
		for j := len(steps) - 1; j >= 0; j-- {
			if steps[j].Step == c.step.ID {
				continue
			}
			return steps[j].Step == target
		}
	}
	return false
}

// fastForwardFromOrigin は、origin に作業ブランチがあれば取り、手元が origin より遅れているだけなら早送りする。枝分かれしていれば
// diverged、取れなければ unavailable を返す（返した値があれば、そこで終える）。
func (c *prCtx) fastForwardFromOrigin(branch string, fin func(outcome, detail string) result) *result {
	remote := "refs/remotes/origin/" + branch
	argv, r := c.git("ls-remote", "--exit-code", "--heads", "origin", "refs/heads/"+branch)
	if cancelled(r) {
		res := result{cancelled: true}
		return &res
	}
	switch {
	case r.ok():
	case r.startErr == nil && r.how == exited && r.code == 2:
		return nil // origin にまだ無い（PR を出す前）
	default:
		res := fin("unavailable", "origin の作業ブランチ "+branch+" を確かめられなかった（手元は変えていない）: "+firstLine(r.describe(argv)))
		return &res
	}
	r = c.try(func() toolResult {
		_, r := c.git("fetch", "origin", "+refs/heads/"+branch+":"+remote)
		return r
	})
	if cancelled(r) {
		res := result{cancelled: true}
		return &res
	}
	if !r.ok() {
		res := fin("unavailable", "origin の作業ブランチ "+branch+" を取得できなかった（手元は変えていない）: "+firstLine(r.describe([]string{"git", "fetch", "origin", branch})))
		return &res
	}
	local, lr := c.revParse("HEAD")
	theirs, tr := c.revParse(remote)
	if local == "" || theirs == "" {
		failed := tr
		if local == "" {
			failed = lr
		}
		res := toolFailure(failed, []string{"git", "rev-parse"})
		return &res
	}
	if local == theirs {
		return nil
	}
	// 手元が origin の祖先（遅れているだけ）なら早送りする。origin が手元の祖先（進んでいる）なら何もしない。
	_, r = c.git("merge-base", "--is-ancestor", "HEAD", remote)
	switch {
	case cancelled(r):
		res := result{cancelled: true}
		return &res
	case r.ok():
		argv, r = c.git("merge", "--ff-only", remote)
		if !r.ok() {
			res := toolFailure(r, argv)
			return &res
		}
		return nil
	case r.startErr != nil || r.how != exited || r.code != 1:
		res := toolFailure(r, []string{"git", "merge-base", "--is-ancestor", "HEAD", remote})
		return &res
	}
	_, r = c.git("merge-base", "--is-ancestor", remote, "HEAD")
	switch {
	case cancelled(r):
		res := result{cancelled: true}
		return &res
	case r.ok():
		return nil
	case r.startErr != nil || r.how != exited || r.code != 1:
		res := toolFailure(r, []string{"git", "merge-base", "--is-ancestor", remote, "HEAD"})
		return &res
	}
	res := fin("diverged", fmt.Sprintf("手元の作業ブランチ %s（%s）と origin（%s）が枝分かれしている。", branch, local, theirs))
	return &res
}

// --- push -------------------------------------------------------------------

type pushOutput struct {
	Outcome  string `json:"outcome"`
	Detail   string `json:"detail"`
	PRNumber int    `json:"pr_number"`
	PRURL    string `json:"pr_url"`
	Branch   string `json:"branch"`
	HeadSHA  string `json:"head_sha"`
}

// push は作業ブランチを、強制せずに push し、PR の先頭を記録する。既定ブランチと PR の宛先そのものへは push しない。
func (c *prCtx) push() result {
	base, pr := c.str("base"), c.number("pr")
	branch, bres := c.branch()
	if bres != nil {
		return *bres
	}
	if res := c.refuseProtected(branch, base); res != nil {
		return *res
	}
	prev := ""
	if sha, _ := c.revParse("refs/remotes/origin/" + branch); sha != "" {
		prev = sha
	} else if ws := c.u.Workspace; ws != nil {
		prev = ws.HeadSHA
	}
	baseSHA, _ := c.revParse("refs/remotes/origin/" + base)
	head, hr := c.revParse("HEAD")
	if head == "" {
		return toolFailure(hr, []string{"git", "rev-parse", "HEAD"})
	}
	out := pushOutput{PRNumber: pr, Branch: branch, HeadSHA: head}
	if ws := c.u.Workspace; ws != nil {
		out.PRURL = ws.PRURL
	}

	// 参照ごとの状態の行が出れば、届いている（拒否の '!' も含む。試し直しても同じ）。出なければ、届いていないので試し直す。
	var flag byte
	var argv []string
	var r toolResult
	for i := 0; i < retryTimes && flag == 0; i++ {
		if i > 0 && !c.pause() {
			return result{cancelled: true}
		}
		argv, r = c.git("push", "--porcelain", "origin", "HEAD:refs/heads/"+branch)
		if cancelled(r) {
			return result{cancelled: true}
		}
		flag = pushStatus(string(r.stdout))
	}
	if cancelled(r) {
		return result{cancelled: true}
	}
	switch flag {
	case '!':
		out.Outcome, out.Detail = "rejected", fmt.Sprintf("origin が push を拒否した（取り込みの間に、外から push された）: %s", firstLine(r.stderr))
	case 0:
		out.Outcome, out.Detail = "unavailable", "origin へ届かなかった（"+fmt.Sprint(retryTimes)+" 回試した）: "+firstLine(r.describe(argv))
	case '=':
		out.Outcome = "unchanged"
		out.Detail = fmt.Sprintf("PR の先頭は %s のまま（宛先 %s の先頭 %s を、すでに含んでいる）。宛先へは入れていない。", head, base, baseSHA)
	default:
		out.Outcome = "pushed"
		out.Detail = fmt.Sprintf("宛先 %s の先頭 %s を取り込み、PR の先頭は %s から %s になった。宛先へは入れていない。", base, baseSHA, prev, head)
	}
	res := c.done(out)
	if out.Outcome == "pushed" || out.Outcome == "unchanged" {
		res.extra = append(res.extra, c.prEvent(pr, out.PRURL, branch, head, "", true))
	}
	return res
}

// pushStatus は git push --porcelain の、参照ごとの状態の行（"<flag>\t<from>:<to>\t<summary>"）の flag。無ければ 0。
// flag: ' ' 早送り・'+' 強制・'*' 新しい参照・'=' 変更なし・'!' 拒否。
func pushStatus(stdout string) byte {
	for _, line := range strings.Split(stdout, "\n") {
		if len(line) >= 2 && line[1] == '\t' && strings.ContainsRune(" +*=!-", rune(line[0])) {
			return line[0]
		}
	}
	return 0
}

// refuseProtected は、作業ブランチが PR の宛先そのもの・リポジトリの既定ブランチなら、push を断る（publish と同じ検査）。
func (c *prCtx) refuseProtected(branch, base string) *result {
	if branch == base {
		res := stepError("the working branch %q is the PR base itself; refusing to push to the base", branch)
		return &res
	}
	argv, r := c.gh("repo", "view", "--json", "defaultBranchRef", "-q", ".defaultBranchRef.name")
	if !r.ok() {
		res := toolFailure(r, argv)
		return &res
	}
	if def := strings.TrimSpace(string(r.stdout)); def == "" || branch == def {
		res := stepError("the working branch %q is the repository's default branch (%q); refusing to push to it", branch, def)
		return &res
	}
	return nil
}

// integrationEvent は、宛先 base が、この unit が記録した統合ブランチ（Workspace.IntegrationBranch）と同じときだけ、その先頭 head の
// 記録（action: integration）を返す。統合先を使わない実行・既定ブランチ宛ての実行には何も返さない。
func (c *prCtx) integrationEvent(base, head string) []runstate.Event {
	ws := c.u.Workspace
	if ws == nil || ws.IntegrationBranch == "" || ws.IntegrationBranch != base || head == "" {
		return nil
	}
	return []runstate.Event{{Type: runstate.EvWorkspace, Workspace: &runstate.WorkspaceEvent{
		Unit: c.u.Key, Action: runstate.WorkspaceIntegration, Branch: base, HeadSHA: head,
	}}}
}

// prEvent は pr の記録（PR のいまの先頭・入れた後のコミット）。ラウンドごとの先頭の記録は publish だけが書く。
func (c *prCtx) prEvent(pr int, url, branch, head, merge string, headOnly bool) runstate.Event {
	return runstate.Event{Type: runstate.EvWorkspace, Workspace: &runstate.WorkspaceEvent{
		Unit: c.u.Key, Action: runstate.WorkspacePR, Branch: branch, PRNumber: pr, PRURL: url,
		HeadSHA: head, MergeCommit: merge, HeadOnly: headOnly,
	}}
}

// --- land -------------------------------------------------------------------

type landOutput struct {
	Outcome     string `json:"outcome"`
	Detail      string `json:"detail"`
	HeadSHA     string `json:"head_sha"`
	MergeCommit string `json:"merge_commit"`
}

type prView struct {
	Title       string `json:"title"`
	State       string `json:"state"`
	HeadRefOid  string `json:"headRefOid"`
	BaseRefName string `json:"baseRefName"`
	IsDraft     bool   `json:"isDraft"`
	// HeadRefName は PR のブランチ名、IsCrossRepository は別のリポジトリ（fork）からの PR か。
	HeadRefName       string `json:"headRefName"`
	IsCrossRepository bool   `json:"isCrossRepository"`
	MergeCommit       *struct {
		Oid string `json:"oid"`
	} `json:"mergeCommit"`
}

func (v prView) mergeOid() string {
	if v.MergeCommit == nil {
		return ""
	}
	return v.MergeCommit.Oid
}

// landMergeWait は、入れる命令が通った後に PR が MERGED になるのを待つ上限（マージの待ち行列・リポジトリの側の自動マージ）、
// landMergePoll はその間に PR を読み直す間隔。
var (
	landMergeWait = 10 * time.Second
	landMergePoll = time.Second
)

// land は、先頭の一致と宛先の最新を含むことを確かめ、満たすときだけ PR を宛先へ入れる。確かめと入れる操作は 1 つの段の中にある
// （確かめずに入れる形を、遷移の付け替えで作れないようにする。§6.2 の規則 7）。設計 §5.6.2 の land の表の 1〜10。
// with.forbid_default_base が真なら、既定ブランチ宛ての PR は入れない（internal/flow/README.md「規則 7 の例外」）。
func (c *prCtx) land() result {
	pr, base, approved := c.number("pr"), c.str("base"), c.str("approved_ref")
	if pr <= 0 {
		return stepError("with.pr must be a PR number")
	}
	if raw, ok := c.with[workflow.WithForbidDefaultBase]; ok {
		// 真偽値でなければ、偽とは読まずにここで失敗にする（既定ブランチ宛てを拒む指定を黙って落とさない）。
		switch string(raw) {
		case "true":
			c.forbidDefaultBase = true
		case "false":
		default:
			return stepError("with.%s must be true or false, got %s", workflow.WithForbidDefaultBase, raw)
		}
	}
	skipCI, bad := c.skipCI()
	if bad != nil {
		return *bad
	}
	var head, merge string
	// pendingNote は、入れる前に未完了だったチェックの名前の注記（無ければ空）。未完了は入れることを止めない（待つかは、「入れてよい」を返す core が
	// 決め終えている）ので、その後のどの結果の詳細にも残す。
	var pendingNote string
	finish := func(outcome, detail string) result {
		detail += pendingNote
		out := landOutput{Outcome: outcome, Detail: detail, HeadSHA: head, MergeCommit: merge}
		res := c.done(out)
		if head != "" || merge != "" {
			res.extra = append(res.extra, c.prEvent(pr, "", "", head, merge, true))
		}
		// 統合ブランチの先頭: 入れた（landed）なら入れた後のコミット（読み直した origin の先頭にしない）、そうでなく宛先を fetch したなら
		// fetch した先頭。
		if outcome == "landed" {
			res.extra = append(res.extra, c.integrationEvent(base, merge)...)
		} else {
			res.extra = append(res.extra, c.integrationEvent(base, c.fetchedBase)...)
		}
		return res
	}

	// 1〜7'（読み直しのために関数にする）。nil なら、どれにも当たらなかった。
	var view prView
	checks := func() (*landOutput, *result) {
		o, res := c.landChecks(pr, base, approved, &view)
		if view.HeadRefOid != "" {
			head = view.HeadRefOid
		}
		if o != nil && o.Outcome == "landed" {
			merge = o.MergeCommit
		}
		return o, res
	}
	o, res := checks()
	if res != nil {
		return *res
	}
	if o != nil && o.Outcome != "landed" {
		return finish(o.Outcome, o.Detail)
	}

	// フローが検査した head を渡した場合だけ、検査と承認の一致も要求する。
	// 外部で入った PR も、未検査なら landed として扱わず統合ブランチを残す。
	if verified := c.str("verified_ref"); verified != "" && verified != approved {
		return stepError("the approved head %s differs from the verified head %s; restart reflect to verify it", approved, verified)
	}
	if o != nil {
		return finish(o.Outcome, o.Detail)
	}

	// 8: 下書き・チェック。
	if view.IsDraft {
		return finish("blocked", fmt.Sprintf("PR #%d は下書きなので入れない。", pr))
	}
	why, pending, res := c.checksNotPassing(pr, base)
	if res != nil {
		return *res
	}
	if len(pending) > 0 && why == "" { // 止める理由があるときは、理由に未完了の名前も書いてある
		pendingNote = fmt.Sprintf("（入れる前に未完了だったチェック: %s）", strings.Join(pending, "、"))
	}
	if why != "" {
		return finish("blocked", why)
	}

	// 9: 入れる。squash に固定し、先頭が通した中身と一致するときだけ GitHub が受ける（--match-head-commit）。
	// 出来るコミットの題名は、PR のコミットの数に関わらず「PR の題名 (#番号)」にする（GitHub の既定は、コミットが 1 つだけの PR ではそのコミットの
	// 文面）。--auto・--admin・--delete-branch は付けない。
	mergeArgs := []string{"pr", "merge", fmt.Sprint(pr), "--squash", "--match-head-commit", approved}
	title := strings.TrimSpace(view.Title)
	if skipCI {
		// 宛先への squash には印を付けない（宛先の CI は運用に任せる）。GitHub の既定の本文は PR のコミットのメッセージを並べうるので、
		// 本文を明示して渡し、題名と本文に [skip ci] を含めない（PR の題名に書いてあっても外す）。
		title = strings.TrimSpace(strings.ReplaceAll(title, skipCIMarker, ""))
		mergeArgs = append(mergeArgs, "--body", fmt.Sprintf("PR #%d を squash で入れた。", pr))
	}
	if title != "" {
		mergeArgs = append(mergeArgs, "--subject", fmt.Sprintf("%s (#%d)", title, pr))
	}
	argv, r := c.gh(mergeArgs...)
	if cancelled(r) {
		return result{cancelled: true}
	}
	if r.ok() {
		deadline := time.Now().Add(landMergeWait)
		var last string
		for {
			var v prView
			if _, vr := c.readPR(pr, &v, 1); cancelled(vr) {
				return result{cancelled: true}
			} else if vr.ok() {
				view = v
				head = v.HeadRefOid
				last = fmt.Sprintf("状態 %s・宛先 %s・先頭 %s", v.State, v.BaseRefName, v.HeadRefOid)
				if v.State == "MERGED" && v.BaseRefName == base && v.HeadRefOid == approved {
					merge = v.mergeOid()
					return finish("landed", fmt.Sprintf("PR #%d を宛先 %s へ入れた（入れた後のコミット %s）。", pr, base, merge))
				}
			}
			if time.Now().After(deadline) {
				break
			}
			if !c.pauseFor(landMergePoll) {
				return result{cancelled: true}
			}
		}
		return finish("not_confirmed", fmt.Sprintf("入れる命令は通ったが、読み直した PR が「入った・宛先 %s・先頭 %s」になっていない（%s）。入ったかどうかは上流で確かめる。", base, approved, last))
	}

	// 10: 通らなかった。確かめ直して、当たればその結果。どれにも当たらなければ blocked。
	if o, res := checks(); res != nil {
		return *res
	} else if o != nil {
		return finish(o.Outcome, o.Detail)
	}
	return finish("blocked", "PR を入れられなかった: "+firstLine(r.describe(argv)))
}

// readPR は gh pr view を最大 tries 回試して、PR を読む。
func (c *prCtx) readPR(pr int, v *prView, tries int) ([]string, toolResult) {
	var argv []string
	var r toolResult
	for i := 0; i < tries; i++ {
		if i > 0 && !c.pause() {
			return argv, toolResult{how: cancelledByRequest, code: -1}
		}
		argv, r = c.gh("pr", "view", fmt.Sprint(pr), "--json", "title,state,headRefOid,baseRefName,mergeCommit,isDraft,headRefName,isCrossRepository")
		if cancelled(r) {
			return argv, r
		}
		if r.ok() {
			var nv prView
			if err := json.Unmarshal(r.stdout, &nv); err != nil {
				r = toolResult{code: 1, how: exited, stderr: "gh pr view output is not JSON: " + err.Error()}
				continue
			}
			*v = nv
			return argv, r
		}
	}
	return argv, r
}

// landChecks は land の表の 1〜7' を上から順に確かめ、最初に当たったものを返す（どれにも当たらなければ nil）。
// 取り消されたら 2 つ目の値を返す。view には読めた PR を入れる。
func (c *prCtx) landChecks(pr int, base, approved string, view *prView) (*landOutput, *result) {
	c.fetchedBase = "" // この確かめで宛先を fetch したときだけ、その先頭を統合ブランチの記録に使う
	// 1: PR を読む。
	var v prView
	argv, r := c.readPR(pr, &v, retryTimes)
	if cancelled(r) {
		res := result{cancelled: true}
		return nil, &res
	}
	if !r.ok() {
		*view = prView{}
		return &landOutput{Outcome: "blocked", Detail: fmt.Sprintf("PR #%d を読めない（%d 回試した）: %s", pr, retryTimes, firstLine(r.describe(argv)))}, nil
	}
	*view = v
	// 既定ブランチ宛てを拒む指定。見るのは PR のいまの宛先で、すでに入った PR も landed にしない。
	if c.forbidDefaultBase {
		switch def := c.e.defaultBranch(c.u, c.dir); def {
		case "":
			return &landOutput{Outcome: "blocked", Detail: fmt.Sprintf("既定ブランチが分からない（resolve の出力にも origin の HEAD にも無い）ので、PR #%d の宛先 %s が既定ブランチでないことを確かめられない。入れていない。", pr, v.BaseRefName)}, nil
		case v.BaseRefName:
			return &landOutput{Outcome: "blocked", Detail: fmt.Sprintf("PR #%d は既定ブランチ宛て（%s）なので、このステップは入れない。", pr, def)}, nil
		}
	}
	// 2: 宛先が違う。入った後の PR も含める（付け替えて別のブランチへ入った PR を landed にしない）。
	if v.BaseRefName != base {
		return &landOutput{Outcome: "base_changed", Detail: fmt.Sprintf("PR #%d の宛先が %s で、この run の宛先 %s と違う。", pr, v.BaseRefName, base)}, nil
	}
	switch {
	case v.State == "MERGED" && approved != "" && v.HeadRefOid == approved: // 3
		return &landOutput{Outcome: "landed", MergeCommit: v.mergeOid(), Detail: fmt.Sprintf("PR #%d はすでに宛先 %s へ入っている（入った後のコミット %s）。", pr, base, v.mergeOid())}, nil
	case v.State == "MERGED": // 4
		return &landOutput{Outcome: "merged_other", Detail: fmt.Sprintf("PR #%d はすでに入っているが、入った先頭 %s が通した中身 %s と違う。", pr, v.HeadRefOid, approved)}, nil
	case v.State == "CLOSED": // 5
		return &landOutput{Outcome: "closed", Detail: fmt.Sprintf("PR #%d は入らずに閉じている。", pr)}, nil
	}
	// 6: 通した中身と一致しない。
	if approved == "" || v.HeadRefOid != approved {
		return &landOutput{Outcome: "mismatch", Detail: fmt.Sprintf("PR の先頭 %s が、通した中身 %q と違う。入れていない。", v.HeadRefOid, approved)}, nil
	}
	// 7: 宛先の最新を含んでいるか。PR の先頭も fetch する（外から push された先頭は手元に無いことがある。無いまま祖先を判定すると、
	// コマンドの失敗を「含んでいない」と読み違える）。behind にするのは終了コード 1 のときだけ。
	baseRef := "refs/remotes/origin/" + base
	r = c.try(func() toolResult {
		_, r := c.git("fetch", "origin", "+refs/heads/"+base+":"+baseRef)
		return r
	})
	if cancelled(r) {
		res := result{cancelled: true}
		return nil, &res
	}
	if r.ok() {
		if sha, _ := c.revParse(baseRef); sha != "" {
			c.fetchedBase = sha
		}
	}
	if !r.ok() {
		return &landOutput{Outcome: "blocked", Detail: "宛先 " + base + " を取得できなかった: " + firstLine(r.describe([]string{"git", "fetch", "origin", base}))}, nil
	}
	// PR の先頭の取得。同じリポジトリの PR はブランチから取る（GitHub が refs/pull/<番号>/head を作らないことがある）。
	// 別のリポジトリからの PR は、origin の同名の別ブランチを取り違えないよう、ブランチを試さない。取れなければ refs/pull を使う。
	// どちらから取っても、取ったコミットを GitHub が返した先頭と照合する。
	type source struct{ ref, label string }
	var sources []source
	if !v.IsCrossRepository && v.HeadRefName != "" {
		sources = append(sources, source{"refs/heads/" + v.HeadRefName, "ブランチ " + v.HeadRefName})
	}
	sources = append(sources, source{fmt.Sprintf("refs/pull/%d/head", pr), fmt.Sprintf("refs/pull/%d/head", pr)})
	var failures []string
	fetched, from := "", ""
	for _, src := range sources {
		ref := src.ref
		r = c.try(func() toolResult {
			_, r := c.git("fetch", "origin", ref)
			return r
		})
		if cancelled(r) {
			res := result{cancelled: true}
			return nil, &res
		}
		if !r.ok() {
			failures = append(failures, fmt.Sprintf("%s: %s", src.label, firstLine(r.describe([]string{"git", "fetch", "origin", ref}))))
			continue
		}
		sha, rr := c.revParse("FETCH_HEAD")
		if cancelled(rr) {
			res := result{cancelled: true}
			return nil, &res
		}
		if sha == "" {
			return &landOutput{Outcome: "blocked", Detail: fmt.Sprintf("PR #%d の先頭（%s）を取得したが、取ったコミットを読めない: %s", pr, src.label, firstLine(rr.describe([]string{"git", "rev-parse", "FETCH_HEAD"})))}, nil
		}
		fetched, from = sha, src.label
		break
	}
	if fetched == "" {
		return &landOutput{Outcome: "blocked", Detail: fmt.Sprintf("PR #%d の先頭を取得できなかった（%s）", pr, strings.Join(failures, " / "))}, nil
	}
	if fetched != v.HeadRefOid {
		return &landOutput{Outcome: "mismatch", Detail: fmt.Sprintf("PR #%d の先頭を %s から取ったコミット %s が、GitHub が返した先頭 %s と違う。入れていない。", pr, from, fetched, v.HeadRefOid)}, nil
	}
	baseSHA, _ := c.revParse(baseRef)
	_, r = c.git("merge-base", "--is-ancestor", baseRef, v.HeadRefOid)
	switch {
	case cancelled(r):
		res := result{cancelled: true}
		return nil, &res
	case r.ok():
		return nil, nil
	case r.startErr == nil && r.how == exited && r.code == 1:
		return &landOutput{Outcome: "behind", Detail: fmt.Sprintf("PR の先頭 %s は、宛先 %s の先頭 %s を含んでいない。", v.HeadRefOid, base, baseSHA)}, nil
	}
	return &landOutput{Outcome: "blocked", Detail: "宛先を含むかどうかを判定できなかった: " + firstLine(r.describe([]string{"git", "merge-base", "--is-ancestor"}))}, nil
}

type prCheck struct {
	Name   string `json:"name"`
	Bucket string `json:"bucket"`
}

// checksNotPassing は、チェックが通っていない（失敗・取り消し、または読めない）理由を返す（止める理由が無ければ空）。
// 未完了のチェックだけでは止めない。待つかどうかは「入れてよい」を返す側（core）が決め終えているので、未完了だったチェックの名前を 2 つ目の値で返し、
// 呼び出し元が結果の詳細に残す。失敗や取り消しと未完了が混ざるときは止め、理由に両方の名前を書く。
// チェックが 0 件の PR は通す。宛先の CI の運用の宣言が after-merge なら見ない。成否は終了コードでなく、標準出力が JSON の配列か
// で決める（gh は未完了・失敗のチェックがあると 0 でない終了コードを返し、0 件のときは標準出力を空にして標準エラーに
// "no checks reported" を出す。plugin/scripts/lib/common.sh の fetch_pr_checks と同じ読み方）。
func (c *prCtx) checksNotPassing(pr int, base string) (why string, pending []string, res *result) {
	if c.afterMergeCI(base) {
		return "", nil, nil
	}
	argv, r := c.gh("pr", "checks", fmt.Sprint(pr), "--json", "name,state,bucket")
	if cancelled(r) {
		res := result{cancelled: true}
		return "", nil, &res
	}
	var list []prCheck
	out := strings.TrimSpace(string(r.stdout))
	switch {
	case r.startErr == nil && r.how == exited && out != "" && json.Unmarshal([]byte(out), &list) == nil && strings.HasPrefix(out, "["):
	case r.startErr == nil && r.how == exited && out == "" && strings.Contains(strings.ToLower(r.stderr), "no checks reported"):
		return "", nil, nil
	default:
		return fmt.Sprintf("PR #%d のチェックを読めない: %s", pr, firstLine(r.describe(argv))), nil, nil
	}
	var bad []string
	for _, ch := range list {
		switch ch.Bucket {
		case "fail", "cancel":
			bad = append(bad, fmt.Sprintf("%s（%s）", ch.Name, ch.Bucket))
		case "pending":
			pending = append(pending, ch.Name)
		}
	}
	if len(bad) > 0 {
		why = fmt.Sprintf("PR #%d のチェックが通っていない（失敗か取り消し）: %s", pr, strings.Join(bad, "、"))
		if len(pending) > 0 {
			why += fmt.Sprintf("。未完了のチェック: %s", strings.Join(pending, "、"))
		}
		return why, pending, nil
	}
	return "", pending, nil
}

// afterMergeCI は、宛先の CI の運用の宣言（.claude-harness/ci.json）が after-merge か。読めなければ（読み手の失敗を含む）
// CI を見る側（false）に倒す。
func (c *prCtx) afterMergeCI(base string) bool {
	script := filepath.Join(c.e.ScriptsDir, "ci-trigger.sh")
	if c.e.ScriptsDir == "" {
		return false
	}
	if fi, err := os.Stat(script); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	r := c.tools.run(c.dir, "bash", script, "--base", base)
	if !r.ok() {
		return false
	}
	var d struct {
		Trigger string `json:"trigger"`
	}
	return json.Unmarshal(r.stdout, &d) == nil && d.Trigger == "after-merge"
}
