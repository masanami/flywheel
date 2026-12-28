package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/gitx"
	"github.com/masanami/flywheel/next/internal/method"
	"github.com/masanami/flywheel/next/internal/store"
)

// Latest は、並行して進めた成果を順に統合した、開発中の最新の版。正本は DB の版の並びで、控えの refs/flywheel/latest/<番号> は
// そのコミットを消さないための印。版を加えることと、実行に結び付けることは、同じトランザクションで行う。
// 途中で落ちても、記録が無ければ何も統合されておらず、記録があればもう一度統合することはない。

const (
	stageIntegrate = "integrate" // Latest への統合と軽量検査
	stageEvaluate  = "evaluate"  // 統合した版の受入評価
)

const (
	metaTip      = "tip"      // 元の枝について最後に把握した先頭（domain.Tip）
	metaRefs     = "refs"     // 最後に確かめた参照資料の版（domain.RefsSeen）
	metaIncoming = "incoming" // まだ取り込んでいない、外から加わった変更（domain.Incoming）
)

const maxConflicts = 5 // Latest との競合の解消を、人に確かめずに頼む回数

func readMeta[T any](t *store.Tx, key string) (*T, error) {
	raw, err := t.Meta(key)
	if err != nil || raw == "" || raw == "null" {
		return nil, err
	}
	v := new(T)
	return v, json.Unmarshal([]byte(raw), v)
}

func writeMeta(t *store.Tx, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return t.SetMeta(key, string(b))
}

// topVersion は Latest の先頭。まだ無ければ nil。
func topVersion(t *store.Tx) (*domain.Version, error) {
	all, err := store.List[domain.Version](t)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	return &all[len(all)-1], nil
}

func (e *Engine) newest() (v *domain.Version, err error) {
	err = e.Store.Read(func(t *store.Tx) error { v, err = topVersion(t); return err })
	return v, err
}

func latestPin(n int) string { return fmt.Sprintf("latest/%d", n) }

// ---- 履歴を変えて公開された成果 ----

// stands は、まだ反映済みと分かっていない成果を、元の枝の先頭 head と照合する。履歴が変わっていても、内容の対応で見分ける。
// 決められないものは「要確認」とし、開始版にも出荷候補にも使わない。
func (e *Engine) stands(ctx context.Context, head string) error {
	var issues []domain.Issue
	if err := e.Store.Read(func(t *store.Tx) (err error) { issues, err = store.List[domain.Issue](t); return }); err != nil {
		return err
	}
	for _, i := range issues {
		if i.Status != domain.Done || i.Revision == "" || i.Merged || i.Version > 0 || i.Stand.Current(head) {
			continue
		}
		r, err := e.Git.Reflected(ctx, mirror, head, i.Revision)
		if err != nil {
			return err
		}
		s := domain.Stand{State: r.State, Head: head, Commit: r.Commit, Basis: r.Basis, By: "flywheel"}
		if len(r.Files) > 0 {
			s.Basis += "。変わったファイル: " + clip(strings.Join(r.Files, "、"), 1000)
		}
		if err := e.Store.Write(func(t *store.Tx) error {
			now, err := store.Get[domain.Issue](t, i.ID)
			if err != nil || now.Status != domain.Done || now.Merged || now.Revision != i.Revision || now.Stand != nil && now.Stand.By == "user" {
				return err
			}
			was := now.Stand
			s.At = t.Now()
			now.Stand, now.Merged = &s, s.Reflected()
			if err := store.Update(t, now); err != nil {
				return err
			}
			switch {
			case now.Merged:
				return t.Emit(domain.Event{Kind: "issue.merged", RequestID: now.RequestID, IssueID: now.ID, Text: now.Title})
			case s.State == domain.StandUnsure && (was == nil || was.State != s.State):
				return t.Emit(domain.Event{Kind: "issue.unsure", RequestID: now.RequestID, IssueID: now.ID, Text: now.Title})
			}
			return nil
		}); err != nil {
			return err
		}
	}
	return nil
}

// unsure は、反映済みか決められない成果のために、処理を保留すること。
type unsure struct{ issue domain.Issue }

func (u unsure) Error() string {
	return "「" + u.issue.Title + "」の成果が、元の枝に反映済みか決められません。" + u.issue.Stand.Basis + "。課題の画面で、反映済みか未反映かを選ぶと続きます"
}

// clashed は、成果を合わせられないこと。
type clashed struct {
	issue domain.Issue
	files []string
}

func (c clashed) Error() string {
	return "「" + c.issue.Title + "」の成果を合わせられません。競合したファイル: " + strings.Join(c.files, "、")
}

// combine は、head に items の成果を順に合わせる。反映済みのものは、もう一度適用しない。
// 履歴を変えて反映された成果の上に作られた成果は、反映された分を共通の版とみなして、新しい変更だけを加える。
func (e *Engine) combine(ctx context.Context, head string, ids []string, message string) (string, error) {
	if err := e.stands(ctx, head); err != nil {
		return "", err
	}
	var all []domain.Issue
	if err := e.Store.Read(func(t *store.Tx) (err error) { all, err = store.List[domain.Issue](t); return }); err != nil {
		return "", err
	}
	cur := head
	for _, id := range ids {
		n := slices.IndexFunc(all, func(i domain.Issue) bool { return i.ID == id })
		if n < 0 || all[n].Revision == "" {
			return "", fmt.Errorf("課題 %s の成果がありません", id)
		}
		i := all[n]
		if i.Merged || i.Version > 0 {
			continue
		}
		if i.Stand != nil && i.Stand.State == domain.StandUnsure {
			return "", unsure{i}
		}
		base, err := e.ancestor(ctx, all, head, i.Revision)
		if err != nil {
			return "", err
		}
		next, c, err := e.join(ctx, base, cur, i.Revision, message)
		if err != nil {
			return "", err
		}
		if c != nil {
			return "", clashed{i, c.Files}
		}
		cur = next
	}
	return cur, nil
}

// join は 2 つの版を合わせる。base が空なら、履歴から共通の版を決める。
func (e *Engine) join(ctx context.Context, base, ours, theirs, message string) (string, *gitx.Conflict, error) {
	if base == "" {
		if related, err := e.Git.Related(ctx, mirror, ours, theirs); err != nil {
			return "", nil, err
		} else if !related { // 枝の履歴が作り直された。利用者が合わせると決めたときだけ、ここに来る
			return e.Git.Join(ctx, mirror, "", ours, theirs, message)
		}
		return e.Git.Merge(ctx, mirror, ours, []string{theirs}, message)
	}
	return e.Git.Join(ctx, mirror, base, ours, theirs, message)
}

// ancestor は、revision が土台にした成果のうち、履歴を変えて head に反映された最も新しいもの。無ければ空。
func (e *Engine) ancestor(ctx context.Context, all []domain.Issue, head, revision string) (string, error) {
	best := ""
	for _, i := range all {
		if i.Stand == nil || i.Stand.State != domain.StandContent || i.Revision == "" || i.Revision == revision {
			continue
		}
		if in, err := e.Git.Contains(ctx, mirror, revision, i.Revision); err != nil {
			return "", err
		} else if !in {
			continue
		}
		if best != "" {
			if older, err := e.Git.Contains(ctx, mirror, best, i.Revision); err != nil {
				return "", err
			} else if older {
				continue
			}
		}
		best = i.Revision
	}
	if best == "" {
		return "", nil
	}
	// 土台が履歴にもあるなら、Git が決める共通の版の方が新しい。
	if in, err := e.Git.Contains(ctx, mirror, head, best); err != nil || in {
		return "", err
	}
	return best, nil
}

// ---- 元の枝の取り込み ----

// follow は、Latest を始め、元の枝に外から加わった変更を取り込む実行を用意する。
func (e *Engine) follow(ctx context.Context) error {
	var s domain.Settings
	var versions []domain.Version
	var issues []domain.Issue
	var runs []domain.Run
	var tip *domain.Tip
	var in *domain.Incoming
	if err := e.Store.Read(func(t *store.Tx) (err error) {
		if s, err = t.Settings(); err != nil || s.Integration != domain.FlowLatest {
			return err
		}
		if versions, err = store.List[domain.Version](t); err != nil {
			return err
		}
		if issues, err = store.List[domain.Issue](t); err != nil {
			return err
		}
		if runs, err = store.List[domain.Run](t); err != nil {
			return err
		}
		if tip, err = readMeta[domain.Tip](t, metaTip); err != nil {
			return err
		}
		in, err = readMeta[domain.Incoming](t, metaIncoming)
		return err
	}); err != nil || s.Integration != domain.FlowLatest || s.Paused {
		return err
	}
	head, err := e.head(ctx, s)
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		return e.begin(ctx, head)
	}
	if err := e.pins(ctx, versions); err != nil {
		return err
	}
	if slices.ContainsFunc(runs, func(r domain.Run) bool { return r.Kind == domain.KindUpstream && r.Active() }) {
		return nil
	}
	if err := e.stands(ctx, head); err != nil {
		return err
	}
	// 以前の進め方で完了した成果を先に引き継ぐ。
	for _, i := range legacy(issues) {
		if i.Stand == nil || !i.Stand.Current(head) {
			return nil // いまの先頭と照合したものから、次の確認で決める
		}
		if i.Stand.State != domain.StandAbsent {
			continue // 要確認か、合わせられないもの。利用者が決めるまで待つ
		}
		base, err := e.ancestor(ctx, issues, head, i.Revision)
		if err != nil {
			return err
		}
		return e.takeIn(domain.Run{IssueID: i.ID, Source: i.Revision, Ancestor: base}, i.Title)
	}
	return e.watch(ctx, versions, tip, in, head)
}

// legacy は、以前の進め方で完了し、まだ Latest にも元の枝にも入っていない課題を、終わった順に返す。
func legacy(issues []domain.Issue) []domain.Issue {
	out := slices.DeleteFunc(slices.Clone(issues), func(i domain.Issue) bool {
		return i.Status != domain.Done || i.Merged || i.Version > 0 || i.Revision == ""
	})
	slices.SortStableFunc(out, func(a, b domain.Issue) int { return cmp.Compare(a.EndedAt, b.EndedAt) })
	return out
}

// begin は、元の枝の先頭を最初の版にする。
func (e *Engine) begin(ctx context.Context, head string) error {
	if err := e.Git.Pin(ctx, mirror, head, latestPin(1)); err != nil {
		return err
	}
	err := e.Store.Write(func(t *store.Tx) error {
		if err := store.Insert(t, &domain.Version{N: 1, Revision: head, Kind: domain.VersionStart, Source: head, Title: "元の枝の先頭から始めました", At: t.Now()}); err != nil {
			return err
		}
		if err := writeMeta(t, metaTip, domain.Tip{Revision: head, From: 1, Same: 1, At: t.Now()}); err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "latest.started", Text: "Latest を " + short(head) + " から始めました"})
	})
	if errors.Is(err, store.ErrExists) {
		return nil
	}
	return err
}

// pins は、最近の版の印が控えにあることを確かめる。記録の後、印を付ける前に落ちたときに直す。
func (e *Engine) pins(ctx context.Context, versions []domain.Version) error {
	for _, v := range versions[max(0, len(versions)-5):] {
		have, err := e.Git.Pinned(ctx, mirror, latestPin(v.N))
		if err != nil {
			return err
		}
		if have != v.Revision {
			if err := e.Git.Pin(ctx, mirror, v.Revision, latestPin(v.N)); err != nil {
				return err
			}
		}
	}
	return nil
}

// watch は、元の枝の先頭 head が、把握している先頭から進んでいれば取り込む。
// Flywheel が反映したコミットは把握済みなので、取り込み直さない。履歴が書き換わり対応を確かめられなければ保留する。
func (e *Engine) watch(ctx context.Context, versions []domain.Version, tip *domain.Tip, in *domain.Incoming, head string) error {
	last := versions[len(versions)-1]
	if tip == nil {
		return errors.New("元の枝の把握している先頭の記録がありません")
	}
	if head == tip.Revision {
		return e.setIncoming(nil)
	}
	if in != nil && in.Revision == head && in.State != domain.IncomingChecking && !in.Clear {
		return nil // 利用者が決めるか、枝がまた進むまで待つ
	}
	// 作った版がそのまま公開されたか。
	for _, v := range slices.Backward(versions) {
		if v.N < tip.From {
			break
		}
		if same, err := e.Git.SameTree(ctx, mirror, v.Revision, head); err != nil {
			return err
		} else if same {
			return e.setTip(ctx, head, v.N, "元の枝の内容は、Flywheel の版 "+fmt.Sprint(v.N)+" と同じです")
		}
	}
	base, clear := "", in != nil && in.Revision == head && in.Clear
	forward, err := e.Git.Contains(ctx, mirror, head, tip.Revision)
	if err != nil {
		return err
	}
	switch {
	case clear: // 履歴から決まる共通の版で合わせる
	case forward:
		base = tip.Revision
	default:
		// 把握していた先頭が履歴から消えた。内容がすべて残っていると確かめられたときだけ続ける。
		r, err := e.Git.Reflected(ctx, mirror, head, tip.Revision)
		if err != nil {
			return err
		}
		if r.State != gitx.StandHistory && r.State != gitx.StandContent {
			return e.setIncoming(&domain.Incoming{Revision: head, State: domain.IncomingUnsure,
				Reason: "元の枝の履歴が書き換わり、前に把握していた版 " + short(tip.Revision) + " の内容がそのまま残っているか確かめられません。" + r.Basis})
		}
		base = tip.Revision
	}
	// Latest の途中の版が、そのまま履歴に入って公開されていれば、そこからの変更だけを見る。
	for _, v := range slices.Backward(versions) {
		if v.N <= tip.From || clear {
			break
		}
		if in, err := e.Git.Contains(ctx, mirror, head, v.Revision); err != nil {
			return err
		} else if in {
			base = v.Revision
			break
		}
	}
	joined, c, err := e.join(ctx, base, last.Revision, head, "元の枝の変更を取り込む")
	if err != nil {
		return err
	}
	if c != nil {
		return e.setIncoming(&domain.Incoming{Revision: head, State: domain.IncomingConflict, Files: c.Files, Reason: "元の枝に加わった変更が、Latest の変更と競合しています"})
	}
	if same, err := e.Git.SameTree(ctx, mirror, joined, last.Revision); err != nil {
		return err
	} else if same {
		// 枝が Latest のすべてを含むとは限らないので、課題を反映済みにはしない。
		return e.Store.Write(func(t *store.Tx) error {
			return errors.Join(moveTip(t, head, last.N, tip.Same), t.Emit(domain.Event{Kind: "upstream.known", Text: "元の枝の変更は、すべて Latest に入っています"}))
		})
	}
	return e.takeIn(domain.Run{Source: head, Ancestor: base}, "元の枝に加わった変更")
}

// takeIn は、取り込む実行を 1 つだけ始める。
func (e *Engine) takeIn(run domain.Run, title string) error {
	err := e.Store.Write(func(t *store.Tx) error {
		run.Kind, run.Status, run.Stage, run.Flow, run.StartedAt, run.Queued = domain.KindUpstream, domain.Running, stageIntegrate, domain.FlowLatest, t.Now(), 0
		run.Refs, run.Submissions, run.Choices, run.Unconfirmed = []domain.Ref{}, []domain.Submission{}, []domain.Choice{}, []string{}
		if run.IssueID != "" {
			i, err := store.Get[domain.Issue](t, run.IssueID)
			if err != nil {
				return err
			}
			run.RequestID = i.RequestID
		} else if err := writeMeta(t, metaIncoming, domain.Incoming{Revision: run.Source, State: domain.IncomingChecking, Reason: "Latest に取り込んで検査しています", At: t.Now()}); err != nil {
			return err
		}
		run.Summary = title
		return store.Insert(t, &run)
	})
	if errors.Is(err, store.ErrExists) {
		return nil
	}
	return err
}

func (e *Engine) setIncoming(in *domain.Incoming) error {
	return e.Store.Write(func(t *store.Tx) error {
		was, err := readMeta[domain.Incoming](t, metaIncoming)
		if err != nil || was == nil && in == nil || was != nil && in != nil && was.Revision == in.Revision && was.State == in.State && was.Reason == in.Reason {
			return err
		}
		if in == nil {
			return writeMeta(t, metaIncoming, nil)
		}
		in.At = t.Now()
		if err := writeMeta(t, metaIncoming, in); err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "incoming." + in.State, Text: in.Reason})
	})
}

// setTip は、元の枝の先頭 head の内容を、版 from がすべて含むことを記録し、公開された課題に印を付ける。
func (e *Engine) setTip(_ context.Context, head string, from int, why string) error {
	return e.Store.Write(func(t *store.Tx) error {
		if err := moveTip(t, head, from, from); err != nil {
			return err
		}
		if err := published(t, from, head, why); err != nil {
			return err
		}
		return t.Emit(domain.Event{Kind: "upstream.known", Text: why})
	})
}

// moveTip は、把握している元の枝の先頭を進める。from は枝の内容をすべて含む最初の版、same は枝へ届けるものが残っていない版。
func moveTip(t *store.Tx, head string, from, same int) error {
	return errors.Join(writeMeta(t, metaTip, domain.Tip{Revision: head, From: from, Same: same, At: t.Now()}), writeMeta(t, metaIncoming, nil))
}

// published は、元の枝の先頭 commit が版 n の内容をすべて含むと分かったとき、版 n までに入った課題を反映済みにする。
func published(t *store.Tx, n int, commit, basis string) error {
	issues, err := store.List[domain.Issue](t)
	if err != nil {
		return err
	}
	for _, i := range issues {
		if i.Status != domain.Done || i.Merged || i.Version == 0 || i.Version > n {
			continue
		}
		i.Merged, i.Stand = true, &domain.Stand{State: domain.StandContent, Head: commit, Commit: commit, Basis: basis, By: "flywheel", At: t.Now()}
		if err := store.Update(t, &i); err != nil {
			return err
		}
		if err := t.Emit(domain.Event{Kind: "issue.merged", RequestID: i.RequestID, IssueID: i.ID, Text: i.Title}); err != nil {
			return err
		}
	}
	return nil
}

// upstream は、元の枝の変更か以前の成果を、軽量検査に通して Latest に加える。
func (e *Engine) upstream(ctx context.Context, v *view) error {
	if held, err := e.hold(v); held || err != nil {
		return err
	}
	if v.run.MethodVersion == "" { // 検査だけの実行だが、どの設定で動いたかを残す
		m, err := method.Load(e.path("methods"), v.settings.Method)
		if err != nil {
			return e.waiting(v, "", domain.Wait{Kind: domain.WaitSetup, Text: err.Error()})
		}
		return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
			v.run.Method, v.run.MethodVersion = m.Name, m.Version
			return true, recordMethod(t, *m)
		})
	}
	return e.integrate(ctx, v)
}

// abandon は、取り込めなかった理由を残して実行を終える。Latest は変わらない。
func (e *Engine) abandon(v *view, state, why string, files []string) error {
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		r.Status, r.Reason, r.Wait, r.EndedAt = domain.Failed, why, "", t.Now()
		if r.IssueID != "" {
			i := v.issue
			s := domain.Stand{Head: "", Basis: why, By: "flywheel", At: t.Now()}
			if i.Stand != nil {
				s.Head = i.Stand.Head
			}
			s.State = domain.StandConflict
			i.Stand = &s
			if err := store.Update(t, &i); err != nil {
				return false, err
			}
		} else if err := writeMeta(t, metaIncoming, domain.Incoming{Revision: r.Source, State: state, Reason: why, Files: files, At: t.Now()}); err != nil {
			return false, err
		}
		return true, t.Emit(domain.Event{Kind: "incoming." + state, RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: why})
	})
}

// ---- 統合 ----

// needsLight は、軽量検査が決まるまで統合を待つこと。検査していない変更は Latest に入れない。
var needsLight = domain.Wait{Kind: domain.WaitSetup, Text: "Latest に入れる前の軽量検査が設定されていません。設定で検査のコマンドを決めると、同じ提出版のまま続きます"}

// integrate は、提出版を Latest の先頭に合わせて軽量検査を掛け、合格した版だけを Latest に加える。
// 検査の間に先頭が進んでいれば、新しい先頭に合わせ直して検査からやり直す。
func (e *Engine) integrate(ctx context.Context, v *view) error {
	r := v.run
	if r.Stage != stageIntegrate {
		return e.state(r.ID, domain.Running, stageIntegrate)
	}
	source := r.Source
	if r.Kind == domain.KindDevelop {
		source = r.Submissions[len(r.Submissions)-1].Revision
		if next, wait, err := e.inTurn(r.ID); err != nil {
			return err
		} else if !next && v.settings.Light() == "" { // 先頭の仕事と同じものを待っている
			return e.waiting(v, "", needsLight)
		} else if !next {
			return e.waiting(v, "", domain.Wait{Kind: domain.WaitOther, Text: wait})
		}
	}
	top, err := e.newest()
	if err != nil {
		return err
	}
	if top == nil {
		return e.waiting(v, "", domain.Wait{Kind: domain.WaitOther, Text: "Latest の用意を待っています"})
	}
	if r.Trial == nil || r.Trial.N != top.N || r.Trial.Source != source {
		return e.tryJoin(ctx, v, *top, source)
	}
	light, network := v.settings.Light(), v.settings.CheckNetwork
	if r.Trial.Revision == top.Revision { // 変更が無ければ、その版の結果をそのまま使う
		return e.advanceLatest(ctx, v, "", "")
	}
	if light == "" { // 仮統合は残し、設定されたら同じ提出版の検査から続ける
		return e.waiting(v, "", needsLight)
	}
	key := domain.LightKey(light, network)
	ev := domain.LightOf(v.evidence, r, r.Trial.Revision, key)
	switch {
	case ev == nil || ev.Verdict == domain.Unknown && v.again(domain.RoleLight, *ev) < maxTries:
		_, err := e.ensure(ctx, v, e.lightJob(v, light, key, network))
		return err
	case ev.Verdict == domain.Pass:
		return e.advanceLatest(ctx, v, light, ev.ID)
	case ev.Verdict == domain.Unknown:
		why := "軽量検査を最後まで動かせませんでした。製品の不合格ではありません。" + ev.Summary + "\n" + ev.Detail
		if r.Kind == domain.KindUpstream {
			return e.abandon(v, domain.IncomingFailed, clip(why, 3000), nil)
		}
		return e.stuck(v, domain.RoleLight, "Latest に入れる前の軽量検査を動かせません", why+"\n設定の軽量検査のコマンドか環境を直してから、もう一度任せると、提出版はそのままで検査だけをやり直します。", nil)
	}
	why := fmt.Sprintf("Latest の版 %d に合わせた版 %s が、軽量検査に合格しませんでした。Latest は変わっていません。\nコマンド: %s\n%s", top.N, short(r.Trial.Revision), light, ev.Detail)
	if r.Kind == domain.KindUpstream {
		return e.abandon(v, domain.IncomingFailed, clip(why, 6000), nil)
	}
	return e.fix(ctx, v, why)
}

// inTurn は、この実行が統合してよい番か。提出した順に進め、止まっている仕事は飛ばす。
func (e *Engine) inTurn(id string) (ok bool, wait string, err error) {
	err = e.Store.Read(func(t *store.Tx) error {
		runs, err := store.List[domain.Run](t)
		if err != nil {
			return err
		}
		s, err := t.Settings()
		if err != nil {
			return err
		}
		requests, err := store.List[domain.Request](t)
		if err != nil {
			return err
		}
		stopped := map[string]bool{}
		for _, q := range requests {
			stopped[q.ID] = domain.PausedBy(s, q) != "" || q.Status == domain.Declined
		}
		all, err := store.List[domain.Decision](t)
		if err != nil {
			return err
		}
		asked := map[string]bool{}
		for _, d := range all {
			if d.Status == domain.Open {
				asked[d.RunID] = true
			}
		}
		next := domain.NextInQueue(runs, func(r domain.Run) bool { return stopped[r.RequestID] || asked[r.ID] })
		if ok = next == id || next == ""; !ok {
			wait = "先に提出した仕事を Latest に統合しています"
		}
		return nil
	})
	return ok, wait, err
}

// again は、証拠 ev を最新として、人が再試行を認めた後に続けて判定できなかった回数。
func (v *view) again(role string, ev domain.Evidence) (n int) {
	try := map[string]int{}
	for _, a := range v.attempts {
		try[a.ID] = a.Try
	}
	for _, x := range slices.Backward(v.evidence) {
		if x.Kind != ev.Kind {
			continue
		}
		if x.Verdict != domain.Unknown || x.Revision != ev.Revision || x.Suite != ev.Suite || try[x.AttemptID] <= v.run.Floor[role] {
			break
		}
		n++
	}
	return n
}

// tryJoin は、提出版を top に合わせた仮統合を作る。Latest には触れない。
func (e *Engine) tryJoin(ctx context.Context, v *view, top domain.Version, source string) error {
	r := v.run
	title := cmp.Or(v.issue.Title, r.Summary)
	revision, c, err := e.join(ctx, r.Ancestor, top.Revision, source, title)
	if err != nil {
		return err
	}
	if c != nil {
		why := fmt.Sprintf("Latest の版 %d と競合しました。競合したファイル: %s", top.N, strings.Join(c.Files, "、"))
		if r.Kind == domain.KindUpstream {
			return e.abandon(v, domain.IncomingConflict, why, c.Files)
		}
		return e.resolve(ctx, v, top, c.Files)
	}
	if err := e.Git.Pin(ctx, mirror, revision, "trial/"+r.ID); err != nil {
		return err
	}
	return e.update(r.ID, func(_ *store.Tx, v *view) (bool, error) {
		if v.run.Kind == domain.KindDevelop && (v.run.Submitted <= v.run.Round || v.run.Submissions[len(v.run.Submissions)-1].Revision != source) {
			return false, nil
		}
		v.run.Trial = &domain.Trial{N: top.N, Parent: top.Revision, Source: source, Revision: revision}
		return true, nil
	})
}

func (e *Engine) lightJob(v *view, command, key string, network bool) job {
	r := v.run
	revision := r.Trial.Revision
	round := count(v.evidence, domain.EvidenceLight)
	for _, a := range v.attempts { // 止めた検査は証拠を残さない。別の版の検査と番号を分ける
		if a.Role == domain.RoleLight && (a.Revision != revision || a.Suite != key) {
			round = max(round, a.Round+1)
		}
	}
	return job{role: domain.RoleLight, round: round, revision: revision, suite: key, slot: "check",
		prepare: func(ctx context.Context, a *domain.Attempt) error {
			return e.checkout(ctx, r.ID, a.ID, 0, revision, "")
		},
		commands: func(s domain.Settings, a *domain.Attempt) (attempt.Spec, error) {
			if network && !s.CheckNetwork {
				return attempt.Spec{}, refusal("検査に外部への通信を許す設定が、起動の前に変わりました。")
			}
			c := e.checkCommand(network, r.ID, a.ID, 0, "", []string{"/bin/sh", "-c", command}, r.Refs, "軽量検査: "+command)
			return attempt.Spec{Commands: []attempt.Command{c}, Env: e.checkEnv(r.ID), TimeoutS: 15 * 60}, nil
		}}
}

// advanceLatest は、検査した仮統合を Latest の次の版にする。先頭が変わっていれば何もせず、次の確認で合わせ直す。
func (e *Engine) advanceLatest(ctx context.Context, v *view, light, evidence string) error {
	trial := *v.run.Trial
	files, lines, err := e.Git.Churn(ctx, mirror, trial.Parent, trial.Revision)
	if err != nil {
		return err
	}
	// 競合の解消を任された課題は、元の枝の変更ごと入っているかを確かめてから記録する。
	upstream := ""
	if v.run.Kind == domain.KindUpstream && v.run.IssueID == "" {
		upstream = v.run.Source
	} else if v.issue.Incoming != "" {
		if in, err := e.Git.Contains(ctx, mirror, trial.Revision, v.issue.Incoming); err != nil {
			return err
		} else if in {
			upstream = v.issue.Incoming
		}
	}
	same := false // 取り込んだ結果、枝へ新しく届けるものが残らないか
	if upstream != "" {
		if same, err = e.Git.SameTree(ctx, mirror, trial.Revision, upstream); err != nil {
			return err
		}
	}
	if trial.Revision != trial.Parent {
		if err := e.Git.Pin(ctx, mirror, trial.Revision, latestPin(trial.N+1)); err != nil {
			return err
		}
	}
	err = e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if r.Trial == nil || *r.Trial != trial || r.Kind == domain.KindDevelop && (r.Submitted <= r.Round || r.Landed()) {
			return false, nil
		}
		if s := v.settings; s.Light() != light && trial.Revision != trial.Parent { // 検査の設定が変わった。いまの設定で検査し直す
			return false, nil
		}
		top, err := topVersion(t)
		if err != nil {
			return false, err
		}
		if top.N != trial.N || top.Revision != trial.Parent {
			return false, nil
		}
		n := trial.N
		if trial.Revision != trial.Parent {
			n++
			x := domain.Version{N: n, Revision: trial.Revision, Parent: trial.Parent, Kind: domain.VersionIssue, IssueID: r.IssueID, RunID: r.ID, Source: trial.Source,
				Title: cmp.Or(v.issue.Title, r.Summary), Check: light, Evidence: evidence, TookMs: t.Now() - cmp.Or(r.Queued, r.StartedAt), Files: files, Lines: lines, At: t.Now()}
			if r.Kind == domain.KindUpstream {
				x.Kind = domain.VersionUpstream
				if r.IssueID != "" {
					x.Kind = domain.VersionLegacy
				}
			}
			if err := store.Insert(t, &x); err != nil {
				return false, err
			}
			if err := t.Emit(domain.Event{Kind: "latest.integrated", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: fmt.Sprintf("Latest の版 %d: %s", n, x.Title)}); err != nil {
				return false, err
			}
		}
		if upstream != "" {
			tip, err := readMeta[domain.Tip](t, metaTip)
			if err != nil || tip == nil {
				return false, errors.Join(err, errors.New("元の枝の把握している先頭の記録がありません"))
			}
			at := tip.Same
			if same {
				at = n
			}
			if err := moveTip(t, upstream, n, at); err != nil {
				return false, err
			}
		}
		r.Trial, r.Queued = nil, 0
		if r.Kind == domain.KindUpstream {
			r.Status, r.Stage, r.Wait, r.Revision, r.EndedAt = domain.Done, domain.Done, "", trial.Revision, t.Now()
			if r.IssueID != "" { // 以前の規則で完了した課題は、受入の合格を引き継ぐ
				i := v.issue
				i.Version = n
				return true, store.Update(t, &i)
			}
			return true, nil
		}
		r.Integrated = &domain.Integrated{Version: n, Revision: trial.Revision, Source: trial.Source, Round: r.Submitted, At: t.Now()}
		r.Revision, r.Clash = trial.Revision, nil
		return true, nil
	})
	if errors.Is(err, store.ErrExists) {
		return nil // 同時に別の版が入った
	}
	return err
}

// ---- 担当への差し戻し ----

// offer は、修正の土台になる Latest の版を、止まっている開発担当の作業場所に渡す。作業中のファイルは変えない。
func (e *Engine) offer(ctx context.Context, v *view) (*domain.Version, error) {
	top, err := e.newest()
	if err != nil || top == nil {
		return nil, err
	}
	if err := e.Git.Offer(ctx, mirror, top.Revision, e.work(v.run.ID, "develop"), "latest"); err != nil {
		return nil, err
	}
	return top, e.update(v.run.ID, func(_ *store.Tx, v *view) (bool, error) {
		v.run.Offered = top.Revision
		return true, nil
	})
}

func latestNote(top *domain.Version) string {
	return fmt.Sprintf("\n\nいまの Latest（版 %d、%s）を、作業場所の枝 flywheel/latest に置きました。直す前に `git merge flywheel/latest` で合わせ、ほかの課題の成果を消さずに直してください。", top.N, short(top.Revision))
}

// fix は、統合した版か仮統合の不合格を、いまの Latest の上で直してもらう。
func (e *Engine) fix(ctx context.Context, v *view, evidence string) error {
	top, err := e.offer(ctx, v)
	if err != nil {
		return err
	}
	if top != nil {
		evidence += latestNote(top)
	}
	return e.rework(v, evidence)
}

// resolve は、Latest との競合の解消を担当に頼む。提出版は下書きとして残り、直した版はもう一度検査する。
func (e *Engine) resolve(ctx context.Context, v *view, top domain.Version, files []string) error {
	now, err := e.offer(ctx, v)
	if err != nil {
		return err
	}
	note := fmt.Sprintf("提出版 %s は、Latest の版 %d と競合したため、まだ統合していません。提出版は残っています。\n競合したファイル: %s\n両方の変更の意図を保って解消し、受入条件を確かめてから、もう一度提出してください。%s",
		short(v.run.Revision), top.N, strings.Join(files, "、"), latestNote(now))
	round := v.run.Round
	return e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		r := &v.run
		if r.Round != round || r.Submitted <= r.Round {
			return false, nil
		}
		r.Conflicts++
		r.Round, r.Queued, r.Trial, r.Feedback = nextRound(v), 0, nil, note
		if err := t.Emit(domain.Event{Kind: "run.conflict", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: fmt.Sprintf("Latest の版 %d と競合したため、担当が解消します", top.N)}); err != nil {
			return false, err
		}
		if r.Conflicts-r.Floor["conflict"] > maxConflicts {
			return true, askStuck(t, v, domain.RoleDevelop, fmt.Sprintf("Latest との競合を %d 回解消しても、統合できません", r.Conflicts-1), note, nil)
		}
		return true, nil
	})
}

// nextRound は、まだ使っていない開発担当への依頼の番号。
func nextRound(v *view) int {
	n := v.run.Round + 1
	for _, a := range v.attempts {
		if a.Role == domain.RoleDevelop {
			n = max(n, a.Round+1)
		}
	}
	return n
}

// ---- 競合の見込み ----

// forecast は、作業中の変更が、進んだ Latest と競合しそうかを調べて知らせる。作業中のファイルには書き込まない。
func (e *Engine) forecast(ctx context.Context, id string) error {
	v, err := e.load(id)
	if err != nil {
		return err
	}
	r := v.run
	top, err := e.newest()
	if err != nil || top == nil || r.Base == "" || !r.Active() || r.Submitted > r.Round || r.Clash != nil && r.Clash.Version >= top.N || r.Base == top.Revision {
		return err
	}
	if !slices.ContainsFunc(v.live(), func(a domain.Attempt) bool { return a.Role == domain.RoleDevelop }) {
		return nil
	}
	base := cmp.Or(r.Offered, r.Base)
	if base == top.Revision {
		return nil
	}
	// 担当がまだ Latest を合わせていないかもしれないので、合わせた記録ではなく開始版からの差分で見る。
	files, err := e.Git.Forecast(ctx, mirror, r.Base, e.work(r.ID, "develop"), top.Revision)
	if err != nil {
		return nil // 書きかけのファイルが動いたなど。次の版か次の確認で調べ直す
	}
	c := domain.Clash{Version: top.N, Files: files}
	if len(files) > 0 {
		if err := e.Store.Read(func(t *store.Tx) error {
			all, err := store.List[domain.Version](t)
			for _, x := range all {
				if x.N > 1 && x.At > r.StartedAt && x.IssueID != r.IssueID {
					c.Titles = append(c.Titles, x.Title)
				}
			}
			return err
		}); err != nil {
			return err
		}
		if err := e.notice(r.ID, c); err != nil {
			return err
		}
	}
	return e.update(r.ID, func(t *store.Tx, v *view) (bool, error) {
		c.At = t.Now()
		v.run.Clash = &c
		if len(files) == 0 {
			return true, nil
		}
		return true, t.Emit(domain.Event{Kind: "run.clash", RequestID: r.RequestID, IssueID: r.IssueID, RunID: r.ID, Text: "Latest と競合しそうです: " + strings.Join(files, "、")})
	})
}

// due は、短い間に同じ確認を繰り返さないための間隔。
func (e *Engine) due(key string, every time.Duration) bool {
	now := time.Now()
	if last, ok := e.checked.Load(key); ok && now.Sub(last.(time.Time)) < every {
		return false
	}
	e.checked.Store(key, now)
	return true
}
