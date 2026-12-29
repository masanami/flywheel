package work

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// Latest への統合、反映済みかの確認、出荷を止める問題、ローカルの枝への反映の許可についての、利用者の操作。

// startLatest は、これから始める課題を Latest に統合する進め方へ切り替える。動いている実行は、始めたときの規則で終わる。
// 切り替えても、ローカルの枝への反映は許可されない。
func (w *Service) startLatest(t *store.Tx, _ Action) (Result, error) {
	s, err := t.Settings()
	if err != nil {
		return Result{}, err
	}
	if s.Integration == domain.FlowLatest {
		return Result{Already: true}, nil
	}
	s.Integration = domain.FlowLatest
	s.Revision++
	if err := t.SetSettings(s); err != nil {
		return Result{}, err
	}
	return Result{}, t.Emit(domain.Event{Kind: "settings.changed", Actor: "user", Text: "これから始める課題を、Latest に統合してから受入を評価する進め方にしました"})
}

// reflect は、検証済みの版をローカルの枝へ自動で反映する許可を、いまのリポジトリと枝にだけ与えるか、取り消す。
func (w *Service) reflect(t *store.Tx, a Action) (Result, error) {
	s, err := t.Settings()
	if err != nil {
		return Result{}, err
	}
	switch a.Answer {
	case "stop":
		if s.Reflect == nil {
			return Result{Already: true}, nil
		}
		s.Reflect = nil
	case "allow":
		switch {
		case s.Integration != domain.FlowLatest:
			return Result{}, conflict("自動反映は、Latest に統合する進め方でだけ使えます")
		case strings.TrimSpace(s.FullCheck) == "":
			return Result{}, conflict("自動反映を許可する前に、製品の回帰テストを出荷の検査に設定してください")
		case w.Repo == "":
			return Result{}, conflict("反映先のリポジトリを確かめられません")
		case s.Reflect != nil && s.Reflect.Repo == w.Repo && s.Reflect.Branch == s.Branch:
			return Result{Already: true}, nil
		}
		s.Reflect = &domain.Reflect{Repo: w.Repo, Branch: s.Branch, At: t.Now()}
	default:
		return Result{}, invalid("自動反映の指定 %q は使えません", a.Answer)
	}
	s.Revision++
	if err := t.SetSettings(s); err != nil {
		return Result{}, err
	}
	text := "ローカルの枝への自動反映をやめました"
	if s.Reflect != nil {
		text = fmt.Sprintf("検証済みの版を %s の枝 %s へ自動で反映することを許可しました", s.Reflect.Repo, s.Reflect.Branch)
	}
	return Result{}, t.Emit(domain.Event{Kind: "settings.reflect", Actor: "user", Text: text})
}

// stand は、元の枝に反映済みか決められなかった成果について、利用者が確かめた結果を残す。元の提出版と証拠は変えない。
func (w *Service) stand(t *store.Tx, a Action) (Result, error) {
	i, err := store.Get[domain.Issue](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	out := Result{ID: i.ID, IssueID: i.ID, RequestID: i.RequestID}
	if i.Status != domain.Done || i.Merged || i.Version > 0 || i.Stand == nil || i.Stand.State != domain.StandUnsure && i.Stand.State != domain.StandConflict {
		return Result{}, conflict("この課題には、反映済みかを決める必要がありません")
	}
	basis := "利用者が確かめました。" + strings.TrimSpace(a.Note) + "\n確かめる前の記録: " + i.Stand.Basis
	switch a.Answer {
	case "reflected":
		i.Merged, i.Stand = true, &domain.Stand{State: domain.StandContent, Head: i.Stand.Head, Commit: i.Stand.Commit, Basis: basis, By: "user", At: t.Now()}
	case "absent":
		i.Stand = &domain.Stand{State: domain.StandAbsent, Head: i.Stand.Head, Basis: basis, By: "user", At: t.Now()}
	default:
		return Result{}, invalid("回答 %q は使えません", a.Answer)
	}
	if err := store.Update(t, i); err != nil {
		return Result{}, err
	}
	return out, t.Emit(domain.Event{Kind: "issue.stand", Actor: "user", RequestID: i.RequestID, IssueID: i.ID, Text: i.Title + ": " + map[string]string{"reflected": "元の枝に反映済み", "absent": "未反映"}[a.Answer]})
}

// fixFlaw は、見送ったか、範囲外だった問題を直す課題を、利用者の指示で加える。
func fixFlaw(t *store.Tx, x *domain.Flaw, note string) (Result, error) {
	if x.Status != domain.FlawOpen {
		return Result{}, conflict("この問題は、すでに片付いています")
	}
	if x.FixID != "" {
		i, err := store.Get[domain.Issue](t, x.FixID)
		if err != nil {
			return Result{}, err
		}
		if i.Status != domain.Withdrawn {
			return Result{ID: i.ID, IssueID: i.ID, RequestID: i.RequestID, Already: true}, nil
		}
	}
	if x.IssueID == "" {
		return Result{}, conflict("元の課題が分からないため、直す内容を新しい依頼として書いてください")
	}
	owner, err := store.Get[domain.Issue](t, x.IssueID)
	if err != nil {
		return Result{}, err
	}
	r, err := store.Get[domain.Request](t, owner.RequestID)
	if err != nil {
		return Result{}, err
	}
	if r.Delegation == nil {
		return Result{}, conflict("任されていない仕事です")
	}
	if r.Status != domain.Adopted {
		r.Status, r.EndedAt = domain.Adopted, 0
		if err := store.Update(t, r); err != nil {
			return Result{}, err
		}
	}
	body := fmt.Sprintf("Latest の版 %d で見つかった問題を直してください。\n%s\n場所: %s\n発生条件: %s\n影響: %s\n根拠: %s", x.Seen, x.Finding.Title, x.Finding.Where, x.Finding.Condition, x.Finding.Impact, x.Finding.Basis)
	if note = strings.TrimSpace(note); note != "" {
		body += "\n利用者の補足: " + note
	}
	i, err := AddIssue(t, r, domain.Issue{Title: x.Finding.Title + " を直す", Body: body, Acceptance: "次の条件でも問題が起きない: " + x.Finding.Condition, Size: cmp.Or(x.Size, "S"), Origin: "user", Approved: r.Delegation.Version, Fixes: x.ID})
	if err != nil {
		return Result{}, err
	}
	x.FixID, x.Action = i.ID, domain.SortFix
	return Result{ID: i.ID, IssueID: i.ID, RequestID: r.ID}, store.Update(t, x)
}

// flaw は、出荷を止めている問題について、止めないと利用者が決めたことを残す。問題の記録と、直す課題は残る。
func (w *Service) flaw(t *store.Tx, a Action) (Result, error) {
	x, err := store.Get[domain.Flaw](t, a.ID)
	if err != nil {
		return Result{}, err
	}
	if a.Answer == "fix" {
		return fixFlaw(t, x, a.Note)
	}
	if a.Answer != "dismiss" {
		return Result{}, invalid("回答 %q は使えません", a.Answer)
	}
	if x.Status == domain.FlawDismissed {
		return Result{ID: x.ID, Already: true}, nil
	}
	if strings.TrimSpace(a.Note) == "" {
		return Result{}, invalid("出荷を止めないと決めた理由を書いてください")
	}
	x.Status, x.Note, x.ClosedAt = domain.FlawDismissed, strings.TrimSpace(a.Note), t.Now()
	if err := store.Update(t, x); err != nil {
		return Result{}, err
	}
	return Result{ID: x.ID, IssueID: x.IssueID}, t.Emit(domain.Event{Kind: "flaw.dismissed", Actor: "user", IssueID: x.IssueID, RunID: x.RunID, Text: x.Finding.Title})
}

// incoming は、取り込みを保留している元の枝の変更の扱いを決める。
//   - merge: 履歴の対応が分からなくても、いまの枝の内容を Latest に合わせる。どちらの変更も消さない。
//   - retry: 検査か環境を直したので、もう一度取り込む。
//   - resolve: 競合の解消を、課題として任せる。
func (w *Service) incoming(t *store.Tx, a Action) (Result, error) {
	raw, err := t.Meta("incoming")
	if err != nil {
		return Result{}, err
	}
	var in *domain.Incoming
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &in); err != nil {
			return Result{}, err
		}
	}
	if in == nil || in.State == domain.IncomingChecking {
		return Result{}, conflict("取り込みを保留している変更はありません")
	}
	save := func() error {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		return t.SetMeta("incoming", string(b))
	}
	out := Result{}
	switch a.Answer {
	case "merge":
		if in.State != domain.IncomingUnsure {
			return Result{}, conflict("いまの変更は、履歴の対応を確かめる必要がありません")
		}
		in.Clear = true
		return out, errors.Join(save(), t.Emit(domain.Event{Kind: "incoming.cleared", Actor: "user", Text: "書き換わった元の枝の内容を、Latest に合わせると決めました"}))
	case "retry":
		return out, errors.Join(t.SetMeta("incoming", ""), t.Emit(domain.Event{Kind: "incoming.retry", Actor: "user", Text: "元の枝の変更の取り込みを、もう一度行います"}))
	case "resolve":
	default:
		return Result{}, invalid("回答 %q は使えません", a.Answer)
	}
	if in.State == domain.IncomingUnsure {
		return Result{}, conflict("先に、いまの枝の内容を合わせてよいかを決めてください")
	}
	if in.IssueID != "" {
		i, err := store.Get[domain.Issue](t, in.IssueID)
		if err != nil {
			return Result{}, err
		}
		if i.Status == domain.Todo || i.Status == domain.Running {
			return Result{ID: i.ID, IssueID: i.ID, RequestID: i.RequestID, Already: true}, nil
		}
	}
	r := &domain.Request{Title: "元の枝に加わった変更を Latest に取り込む", Status: domain.Adopted, Priority: 1, Conditions: []domain.Condition{}, CreatedAt: t.Now(),
		Body:       "元の枝に外から加わった変更 " + in.Revision[:min(10, len(in.Revision))] + " を、Latest の変更と両立させて取り込んでください。\n" + in.Reason + "\n対象のファイル: " + strings.Join(in.Files, "、"),
		Acceptance: "元の枝の変更と、Latest にある変更の両方の振る舞いが保たれている。どちらかを消して解消していない。",
		Delegation: &domain.Delegation{Version: 1, Scope: domain.ScopeIssue, Protected: []string{}, At: t.Now()}}
	if err := store.Insert(t, r); err != nil {
		return Result{}, err
	}
	i, err := AddIssue(t, r, domain.Issue{Title: r.Title, Body: r.Body, Acceptance: r.Acceptance, Origin: "user", Approved: 1, Incoming: in.Revision})
	if err != nil {
		return Result{}, err
	}
	in.IssueID = i.ID
	return Result{ID: r.ID, RequestID: r.ID, IssueID: i.ID}, errors.Join(save(), t.Emit(domain.Event{Kind: "request.delegated", Actor: "user", RequestID: r.ID, IssueID: i.ID, Text: r.Title}))
}

func (w *Service) restore(t *store.Tx, a Action) (Result, error) {
	i, err := Restore(t, a.ID, "user")
	if err != nil {
		return Result{}, err
	}
	return Result{ID: i.ID, IssueID: i.ID, RequestID: i.RequestID}, nil
}

// Restore は、課題の変更だけを Latest から取り除き、元の振る舞いへ戻す課題を加える。
// 元の課題は達成済みにせず、戻した後で、新しい Latest の上でやり直す。取り下げた課題は、戻すだけにする。
func Restore(t *store.Tx, id, by string) (*domain.Issue, error) {
	i, err := store.Get[domain.Issue](t, id)
	if err != nil {
		return nil, err
	}
	versions, err := store.List[domain.Version](t)
	if err != nil {
		return nil, err
	}
	var list []string
	last := 0
	for _, v := range versions {
		if v.IssueID == i.ID {
			last = v.N
			list = append(list, fmt.Sprintf("- 版 %d: 直前の版 %s から %s への変更", v.N, v.Parent, v.Revision))
		}
	}
	if last == 0 {
		return nil, conflict("この課題の変更は、Latest に入っていません")
	}
	all, err := store.List[domain.Issue](t)
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		if x.Restores == i.ID && (x.Status == domain.Todo || x.Status == domain.Running || x.Status == domain.Done && x.Version > last) {
			return nil, conflict("元の振る舞いへ戻す課題 %s が、すでにあります", x.ID)
		}
	}
	r, err := store.Get[domain.Request](t, i.RequestID)
	if err != nil {
		return nil, err
	}
	if r.Delegation == nil {
		return nil, conflict("任されていない仕事です")
	}
	if r.Status != domain.Adopted { // 達成か見送りの後でも、変更を戻すところまでは進める
		r.Status, r.EndedAt = domain.Adopted, 0
		if err := store.Update(t, r); err != nil {
			return nil, err
		}
	}
	x := domain.Issue{Title: "「" + i.Title + "」の変更を元の振る舞いへ戻す", Size: "S", Origin: by, Restores: i.ID, Auto: by == "sv",
		Body:       "課題 " + i.ID + "「" + i.Title + "」が Latest に加えた変更だけを取り除いてください。履歴は書き換えず、新しいコミットで戻します。後から入った、ほかの課題の変更は残します。\n" + strings.Join(list, "\n") + "\n\n元の課題の内容:\n" + i.Body,
		Acceptance: "「" + i.Title + "」の変更の前の振る舞いに戻っている。後から入った、ほかの課題の成果が保たれている。"}
	if by == "user" {
		x.Approved = r.Delegation.Version
	}
	made, err := AddIssue(t, r, x)
	if err != nil {
		return nil, err
	}
	if i.Status != domain.Withdrawn {
		if i.RunID != "" {
			run, err := store.Get[domain.Run](t, i.RunID)
			if err != nil {
				return nil, err
			}
			if n := len(run.Submissions); n > 0 {
				i.Previous = run.Submissions[n-1].Revision
			}
			if i.Setback, err = setback(t, *i, *run); err != nil {
				return nil, err
			}
		}
		if err := errors.Join(endRun(t, i.RunID, domain.Superseded, "変更を元へ戻してから、やり直します"), voidFor(t, *i, "変更を元へ戻してから、やり直します")); err != nil {
			return nil, err
		}
		i.Status, i.Wait, i.WaitKind, i.EndedAt, i.Version, i.Revision, i.Merged, i.Stand, i.Accepted = domain.Todo, "", "", 0, 0, "", false, nil, nil
		if !slices.Contains(i.DependsOn, made.ID) {
			i.DependsOn = append(i.DependsOn, made.ID)
		}
		if !domain.AskAdded(*r, *i) {
			i.Approved = r.Delegation.Version // 着手は済んでいる
		}
		if err := store.Update(t, i); err != nil {
			return nil, err
		}
	}
	return made, t.Emit(domain.Event{Kind: "issue.restore", Actor: by, RequestID: r.ID, IssueID: i.ID, Text: i.Title})
}

// setback は、課題の変更を取り除くことになった、分かっている問題。
func setback(t *store.Tx, i domain.Issue, run domain.Run) (string, error) {
	var parts []string
	open, err := OpenDecisions(t, i.RequestID)
	if err != nil {
		return "", err
	}
	for _, d := range open {
		if d.RunID == run.ID && d.Kind == domain.AskStuck {
			parts = append(parts, d.Why)
		}
	}
	if len(parts) == 0 && run.Feedback != "" {
		parts = append(parts, run.Feedback)
	}
	flaws, err := store.List[domain.Flaw](t)
	if err != nil {
		return "", err
	}
	for _, x := range flaws {
		if x.IssueID == i.ID && x.Status == domain.FlawOpen && x.Action == domain.SortFix {
			parts = append(parts, fmt.Sprintf("%s\n発生条件: %s\n影響: %s\n根拠: %s", x.Finding.Title, x.Finding.Condition, x.Finding.Impact, x.Finding.Basis))
		}
	}
	text := []rune(strings.Join(parts, "\n\n"))
	return string(text[:min(len(text), 6000)]), nil
}
