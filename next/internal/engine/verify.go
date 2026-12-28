package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/store"
)

// ---- 受入テストの作成 ----

func (e *Engine) acceptJob(v *view) job {
	r := v.run
	dir := e.work(r.ID, fmt.Sprintf("accept-%d", r.SuiteRound))
	repo, tests := filepath.Join(dir, "repo"), filepath.Join(dir, "tests")
	return job{role: domain.RoleAccept, round: r.SuiteRound, revision: r.Base, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			// 開発担当の作業場所や途中経過は渡さない。
			if err := e.Git.Checkout(ctx, mirror, r.Base, repo, "", true); err != nil {
				return err
			}
			if _, err := os.Stat(tests); err == nil {
				return nil
			}
			if err := os.MkdirAll(tests, 0o755); err != nil || r.Suite == nil {
				return err
			}
			return copyWritable(e.suiteDir(r.Suite.Hash), tests)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			full, follow := acceptPrompt(v, e.refDirs(r.Refs))
			if r.Latest() {
				full = criteriaPrompt(v, e.refDirs(r.Refs))
			}
			return aiCall{prompt: full, followUp: follow, workDir: dir, readDirs: refPaths(e.refDirs(r.Refs)), access: "write",
				task: map[string]any{"role": domain.RoleAccept, "title": v.issue.Title, "body": v.issue.Body, "flow": r.Flow, "redo": len(r.Criteria) > 0}}, nil
		}}
}

func copyWritable(from, to string) error {
	if err := copyTree(from, to); err != nil {
		return err
	}
	return chmodTree(to, 0o200, true)
}

func chmodTree(dir string, bits fs.FileMode, set bool) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink != 0 {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode().Perm()
		if set {
			mode |= bits
		} else {
			mode &^= bits
		}
		return os.Chmod(p, mode)
	})
}

func (e *Engine) suiteDir(hash string) string { return e.path("suites", hash) }

type acceptOut struct {
	Outcome string   `json:"outcome"`
	Command []string `json:"command"`
	Cases   []string `json:"cases"`
	Expect  string   `json:"expect"`
	Summary string   `json:"summary"`
	Blocked string   `json:"blocked"`
}

// takeSuite は、受入テストの内容とコマンドを固定する。以後の検査は、すべてこの写しで行う。
func (e *Engine) takeSuite(v *view, a domain.Attempt) error {
	var out acceptOut
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return err
	}
	if out.Outcome == "blocked" {
		return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
			if v.run.SuiteRound != a.Round {
				return false, nil
			}
			v.run.SuiteRound++
			why := cmp.Or(out.Blocked, out.Summary)
			v.run.SuiteNote = "前回は、次の理由で作れないという報告でした。補足があれば踏まえて続けてください。\n" + why
			return true, askStuck(t, v, domain.RoleAccept, "受入テストの担当が、このままでは確かめ方を作れないと報告しました", why, nil)
		})
	}
	from := e.work(v.run.ID, fmt.Sprintf("accept-%d", a.Round), "tests")
	hash, files, err := hashTree(from, strings.Join(out.Command, "\x00"))
	if err != nil {
		return err
	}
	if files == 0 || len(out.Command) == 0 || out.Command[0] == "" {
		return e.redoSuite(v, "tests/ にファイルがないか、command が空です。独立した受入テストを置いてください。")
	}
	if err := freeze(from, e.suiteDir(hash)); err != nil {
		return err
	}
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if r.SuiteRound != a.Round || (r.Suite != nil && r.Suite.Round >= a.Round) {
			return false, nil
		}
		r.Suite = &domain.Suite{Round: a.Round, Hash: hash, Command: out.Command, Cases: out.Cases, Expect: out.Expect, Summary: out.Summary}
		r.SuiteNote = ""
		return true, t.Emit(domain.Event{Kind: "run.tests_fixed", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: "受入テストを固定しました: " + firstLine(out.Summary)})
	})
}

// freeze は from の写しを to に作り、書けなくする。すでにあれば何もしない。
func freeze(from, to string) error {
	if _, err := os.Stat(to); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(to), ".making-")
	if err != nil {
		return err
	}
	if err := copyTree(from, tmp); err != nil {
		return err
	}
	if err := chmodTree(tmp, 0o222, false); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o700); err != nil { // 名前を変える間だけ書けるようにする
		return err
	}
	if err := os.Rename(tmp, to); err != nil {
		if _, serr := os.Stat(to); serr == nil {
			return removeTree(tmp) // 同じ内容を別の処理が先に固定した
		}
		return err
	}
	return os.Chmod(to, 0o500)
}

// hashTree は、普通のファイルの名前・内容・実行の可否から値を作る。
func hashTree(dir, extra string) (hash string, files int, err error) {
	h := sha256.New()
	fmt.Fprintf(h, "%d %s\n", len(extra), extra)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files++
		fmt.Fprintf(h, "%q %t %d\n", filepath.ToSlash(rel), info.Mode()&0o100 != 0, len(b))
		h.Write(b)
		return nil
	})
	return hex.EncodeToString(h.Sum(nil))[:16], files, err
}

// ---- 受入テストの実行 ----

// checkJob は、固定した受入テストを、開始版（before）か提出版（after）の新しい写しで動かす。
func (e *Engine) checkJob(v *view, role string) job {
	r := v.run
	revision := r.Revision
	if role == domain.RoleBefore {
		revision = r.Base
	}
	return job{role: role, round: count(v.evidence, role), revision: revision, suite: r.Suite.Hash, slot: "check",
		prepare: func(ctx context.Context, a *domain.Attempt) error {
			return e.checkout(ctx, r.ID, a.ID, 0, revision, r.Suite.Hash)
		},
		commands: func(s domain.Settings, a *domain.Attempt) (attempt.Spec, error) {
			c := e.checkCommand(s.CheckNetwork, r.ID, a.ID, 0, r.Suite.Hash, r.Suite.Command, r.Refs, "受入テスト")
			return attempt.Spec{Commands: []attempt.Command{c}, Env: e.checkEnv(r.ID), TimeoutS: 20 * 60}, nil
		}}
}

func count(evidence []domain.Evidence, kind string) int {
	n := 0
	for _, e := range evidence {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

func (e *Engine) checkDir(runID, attemptID string, n int) string {
	return e.work(runID, fmt.Sprintf("check-%s-%d", attemptID, n))
}

// checkout は、検査ごとに使い捨ての写しを作り、overlay を重ねる。
func (e *Engine) checkout(ctx context.Context, runID, attemptID string, n int, revision, suite string) error {
	dir := e.checkDir(runID, attemptID, n)
	if err := e.Git.Checkout(ctx, mirror, revision, dir, "", false); err != nil || suite == "" {
		return err
	}
	return layOverlay(filepath.Join(e.suiteDir(suite), "overlay"), dir)
}

// refusal は、検査を始めずに断った理由。やり直しても変わらないので、試行の失敗ではなく判定不能の証拠にする。
type refusal string

func (r refusal) Error() string { return string(r) }

const statusRefused = "refused"

// layOverlay は、受入テストのファイルを対象の写しに加える。加えるのは新しいファイルだけ。
// 既存のものの置き換え、リンクの先や Git の管理領域への書き込みになるなら断る。対象の中身を変えると、その版を検査したことにならない。
func layOverlay(from, to string) error {
	if st, err := os.Lstat(from); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	} else if !st.IsDir() {
		return refusal("tests/overlay がディレクトリではありません。")
	}
	root, err := os.OpenRoot(to)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// 上のディレクトリから順に確かめるので、途中にリンクがあれば、その下へ書く前に断る。
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == from {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		if strings.EqualFold(d.Name(), ".git") {
			return refusal(fmt.Sprintf("tests/overlay の %s は、Git の管理領域に当たるため置けません。", rel))
		}
		have, err := root.Lstat(rel)
		switch {
		case err == nil && d.IsDir() && have.IsDir():
			return nil
		case err == nil:
			return refusal(fmt.Sprintf("tests/overlay の %s は、対象の版にすでにあるファイルかリンクと重なります。既存のものは置き換えられないので、対象に無い名前で置いてください。", rel))
		case !errors.Is(err, fs.ErrNotExist):
			return err
		case d.IsDir():
			return root.Mkdir(rel, 0o755)
		case !d.Type().IsRegular():
			return refusal(fmt.Sprintf("tests/overlay の %s は、普通のファイルではありません。", rel))
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()|0o600)
		if err != nil {
			return err
		}
		_, err = f.Write(b)
		return errors.Join(err, f.Close())
	})
}

func (e *Engine) checkEnv(runID string) []string {
	return isolate.Env(map[string]string{"PYTHONDONTWRITEBYTECODE": "1"}, e.cache(runID, "check"), isolate.CanConfine())
}

// checkCommand は、対象の写しとキャッシュだけに書ける形でコマンドを包む。
func (e *Engine) checkCommand(network bool, runID, attemptID string, n int, suite string, argv []string, refs []domain.Ref, label string) attempt.Command {
	dir := e.checkDir(runID, attemptID, n)
	argv = append([]string{"/usr/bin/env", "FLYWHEEL_TARGET=" + dir, "FLYWHEEL_TESTS=" + e.suiteDir(suite), "FLYWHEEL_REFS=" + strings.Join(refPaths(e.refDirs(refs)), string(os.PathListSeparator))}, argv...)
	return attempt.Command{Label: label, Dir: dir, Argv: isolate.Confine(argv, isolate.Limits{
		Protected: []string{e.Dir, e.Repo.Source}, Writable: []string{dir, e.cache(runID, "check")},
		Hidden: e.checkHidden(runID, suite, refs), Network: network})}
}

// checkHidden は、検査に読ませない場所。試行の検査では試行の AI が書いたコードが動くので、AI の担当と同じ場所を塞ぐ。
func (e *Engine) checkHidden(runID, suite string, refs []domain.Ref) []string {
	hidden := isolate.SecretPaths(e.Dir)
	if domain.IsTrial(runID) {
		hidden = slices.Concat(hidden, isolate.PastTalks(), e.unseen(runID, refs, []string{e.suiteDir(suite)}))
	}
	return hidden
}

// checkResult は検査の終わり方を証拠にする。終了コードは 0 が合格、1 が不合格、それ以外は判定不能。
func checkResult(v *view, a domain.Attempt, res attempt.Result) (string, *domain.Evidence) {
	ev := &domain.Evidence{RunID: v.run.ID, AttemptID: a.ID, Kind: a.Role, Revision: a.Revision, Suite: a.Suite, RefsKey: domain.RefsKey(v.run.Refs), Delegation: a.Delegation, Unconfined: a.Unconfined}
	var b strings.Builder
	for _, c := range res.Commands {
		if len(res.Commands) > 1 {
			fmt.Fprintf(&b, "■ %s（終了コード %d）\n", c.Label, c.ExitCode)
		}
		b.WriteString(c.Tail + "\n")
		if a.Role == domain.RoleFull {
			ev.Exits = append(ev.Exits, c.ExitCode)
		}
	}
	ev.Detail = clip(strings.TrimSpace(b.String()), 12_000)
	switch res.Status {
	case "exited":
		code := res.ExitCode
		if (a.Role == domain.RoleFull || a.Role == domain.RoleLight) && code != 126 && code != 127 && code != 0 {
			code = 1 // 設定した検査の終了コードは、道具ごとに違う。0 以外は不合格とみなす
		}
		switch code {
		case 0:
			ev.Verdict, ev.Summary = domain.Pass, "合格しました"
		case 1:
			ev.Verdict, ev.Summary = domain.Fail, "条件を満たしませんでした"
		default:
			ev.Verdict, ev.Summary = domain.Unknown, fmt.Sprintf("検査自体が動きませんでした（終了コード %d）", res.ExitCode)
		}
	case "timeout":
		ev.Verdict, ev.Summary = domain.Unknown, "制限時間内に終わりませんでした"
	case statusRefused:
		ev.Verdict, ev.Summary, ev.Detail = domain.Unknown, "検査を始められませんでした", res.Error
	case "cancelled":
		return domain.AttemptCancelled, nil
	default:
		return domain.AttemptFailed, nil
	}
	return domain.AttemptOK, ev
}

// ---- 独立レビュー ----

func (e *Engine) reviewJob(v *view) job {
	r := v.run
	round := count(v.evidence, domain.EvidenceReview)
	for _, x := range v.attempts { // 止めたレビューは証拠を残さない。証拠の数だけで決めると、次の提出版が前の版の作業場所を使う
		if x.Role == domain.RoleReview && (x.Revision != r.Revision || x.Status == domain.AttemptOK) {
			round = max(round, x.Round+1)
		} else if x.Role == domain.RoleReview {
			round = max(round, x.Round)
		}
	}
	dir := e.work(r.ID, fmt.Sprintf("review-%d", round))
	return job{role: domain.RoleReview, round: round, revision: r.Revision, slot: "ai",
		prepare: func(ctx context.Context, _ *domain.Attempt) error {
			return e.Git.Checkout(ctx, mirror, r.Revision, dir, "", true)
		},
		ai: func(*domain.Attempt) (aiCall, error) {
			m, err := e.reviewMaterial(v, dir+"-diff")
			if err != nil {
				return aiCall{}, err
			}
			refs := e.refDirs(r.Refs)
			return aiCall{prompt: reviewPrompt(v, *m, e.suiteDir, refs), workDir: dir, readDirs: append(slices.Concat(refPaths(refs), e.suiteDirs(v)), dir+"-diff"), access: "read",
				task: map[string]any{"role": domain.RoleReview, "title": v.issue.Title, "body": v.issue.Body, "previous": m.carried, "judge": v.method.Judge}}, nil
		}}
}

type reviewOut struct {
	Verdict     string                  `json:"verdict"`
	Summary     string                  `json:"summary"`
	Findings    []domain.Finding        `json:"findings"`
	Previous    map[string]domain.Check `json:"previous"` // Finding.ID ごと
	Unconfirmed []string                `json:"unconfirmed"`
}

// reviewEvidence は、レビューの報告を証拠にする。
func reviewEvidence(v *view, a domain.Attempt) *domain.Evidence {
	var out reviewOut
	ev := &domain.Evidence{RunID: v.run.ID, AttemptID: a.ID, Kind: domain.EvidenceReview, Revision: a.Revision, RefsKey: domain.RefsKey(v.run.Refs),
		Delegation: a.Delegation, Model: a.ModelActual, SessionID: a.SessionID, Verdict: domain.Unknown, Summary: "結果を読めませんでした"}
	if json.Unmarshal(a.Output, &out) != nil {
		return ev
	}
	if v.method.Judge != "" || v.run.Kind == domain.KindReview {
		return foundEvidence(v, ev, out)
	}
	ev.Verdict, ev.Summary, ev.Findings = out.Verdict, out.Summary, out.Findings
	if domain.HasCritical(out.Findings) {
		ev.Verdict = domain.Fail // 重大な指摘を残したまま合格にはしない
	}
	var b strings.Builder
	for _, f := range out.Findings {
		fmt.Fprintf(&b, "- [%s] %s（%s）\n  %s\n", map[string]string{"critical": "重大", "minor": "軽微"}[f.Severity], f.Title, f.Where, f.Detail)
	}
	ev.Detail = b.String()
	return ev
}
