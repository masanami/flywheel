package engine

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

// 課題の開発方法を、実績と比較結果から SV が選ぶ。設定で有効にし、課題にも依頼にも指定が無いときだけ働く。
// 情報の足りなさは AI に任せず規則で決め、選べないときは既定に戻す。

const choosing = "SV が、実績と比較結果から開発方法を選んでいます"

// methodFor は、課題に使う開発方法と、そう決まる理由。auto なら、指定が無く SV が選んでよい。
func methodFor(f domain.StartFacts) (name, reason string, auto bool) {
	if f.Issue.Method != "" {
		return f.Issue.Method, "この課題での切り替え", false
	}
	if d := f.Request.Delegation; d != nil && d.Method != "" {
		return d.Method, "依頼での指定", false
	}
	return f.Settings.Method, "ワークスペースの既定", f.Settings.Chooses()
}

// pickMethod は、課題に使う方法の選択を返す。SV が選んでいる間は nil。
func (e *Engine) pickMethod(id string) (pick *domain.MethodPick, err error) {
	all, err := e.methods()
	if err != nil {
		return nil, err
	}
	methods := slices.DeleteFunc(all, func(m domain.Method) bool { return e.usable([]domain.Method{m}, m.Review) != nil })
	version := func(name string) string {
		for _, m := range all {
			if m.Name == name {
				return m.Version
			}
		}
		return ""
	}
	err = e.Store.Write(func(t *store.Tx) error {
		pick = nil
		f, err := startFacts(t, id)
		if err != nil || !domain.CanStart(*f).OK {
			return err
		}
		if _, _, auto := methodFor(*f); !auto {
			return nil
		}
		i := &f.Issue
		if p := i.Pick; p != nil {
			got := *p
			if p.Fallback {
				got.Method, got.Version = f.Settings.Method, version(f.Settings.Method)
			}
			if p.Fallback || p.Version == version(p.Method) { // 選んだ後に設定か指示文が変わっていたら、選び直す
				pick = &got
				return nil
			}
		}
		runs, err := store.List[domain.Run](t)
		if err != nil {
			return err
		}
		attempts := map[string][]domain.Attempt{}
		for _, r := range runs {
			if r.Kind == domain.KindChoose && r.IssueID == id && r.Active() {
				return nil
			}
			if r.Kind == domain.KindDevelop || r.Kind == domain.KindTrial {
				if attempts[r.ID], err = store.Under[domain.Attempt](t, r.ID); err != nil {
					return err
				}
			}
		}
		basis := domain.Basis(methods, runs, attempts)
		options, why := domain.Choosable(basis, f.Settings.Method)
		if why == "" {
			var spent []domain.Attempt
			for _, r := range runs {
				if r.RequestID == f.Request.ID && r.Kind != domain.KindConsult {
					as, err := store.Under[domain.Attempt](t, r.ID)
					if err != nil {
						return err
					}
					spent = append(spent, as...)
				}
			}
			why, _ = domain.MayAdvise(f.Settings, f.Request, spent)
		}
		if why != "" {
			i.Pick = &domain.MethodPick{Method: f.Settings.Method, Version: version(f.Settings.Method), Reason: why, Fallback: true, Basis: basis, At: t.Now()}
			pick = i.Pick
			return store.Update(t, i)
		}
		run := &domain.Run{Kind: domain.KindChoose, RequestID: i.RequestID, IssueID: id, Status: domain.Running, Stage: domain.RoleAdvise, Delegation: f.Request.Delegation.Version,
			Pick: &domain.MethodPick{Basis: options}, StartedAt: t.Now()}
		if err := store.Insert(t, run); errors.Is(err, store.ErrExists) {
			return nil
		} else if err != nil {
			return err
		}
		i.Pick, i.Wait, i.WaitKind = nil, choosing, domain.WaitOther
		return errors.Join(store.Update(t, i), t.Emit(domain.Event{Kind: "choose.started", Actor: "sv", RequestID: i.RequestID, IssueID: id, RunID: run.ID, Text: i.Title}))
	})
	return pick, err
}

// pickReason は、選択を実行の「方法の理由」に示す文章。
func pickReason(p domain.MethodPick) string {
	if p.Fallback {
		return "ワークスペースの既定（SV は選んでいません。" + p.Reason + "）"
	}
	return "SV が選択: " + p.Reason
}

// dropChoose は、選ぶ必要が無くなった選択をやめる。
func (e *Engine) dropChoose(v *view) (dropped bool, err error) {
	err = e.update(v.run.ID, func(t *store.Tx, v *view) (bool, error) {
		why := ""
		f := domain.StartFacts{Settings: v.settings, Request: v.req, Issue: v.issue}
		_, _, auto := methodFor(f)
		switch {
		case v.issue.Status != domain.Todo || v.req.Delegation == nil || v.req.Status != domain.Adopted:
			why = "課題の状態が変わったため、開発方法を選ぶのをやめました"
		case !auto:
			why = "開発方法が指定されたか、SV による選択が無効になったため、選ぶのをやめました"
		case len(v.live()) == 0 && !slices.ContainsFunc(v.attempts, func(a domain.Attempt) bool { return a.Status == domain.AttemptOK }):
			free := v.req
			free.Paused = false
			s := v.settings
			s.Paused = false
			if limit, _ := domain.MayAdvise(s, free, v.spent); limit != "" { // 停止中なら待つ。上限なら、既定に戻す
				why = limit
				if err := settlePick(t, v, "", limit); err != nil {
					return false, err
				}
			}
		}
		if why == "" {
			return false, nil
		}
		dropped = true
		v.run.SetWaits(nil)
		v.run.Status, v.run.Reason, v.run.EndedAt = domain.Cancelled, why, t.Now()
		return true, nil
	})
	return dropped, err
}

// settlePick は、選択の結果を課題に残す。name が空か候補に無ければ、既定に戻す。
func settlePick(t *store.Tx, v *view, name, reason string) error {
	var basis []domain.PickBasis
	if v.run.Pick != nil {
		basis = v.run.Pick.Basis
	}
	p := domain.MethodPick{Reason: strings.TrimSpace(reason), Fallback: true, Basis: basis, RunID: v.run.ID, At: t.Now()}
	if i := slices.IndexFunc(basis, func(b domain.PickBasis) bool { return b.Method == name }); i >= 0 {
		p.Method, p.Version, p.Fallback = name, basis[i].Version, false
	} else if name != "" {
		p.Reason = "SV の答え「" + clip(name, 80) + "」が候補にありません。" + p.Reason
	}
	v.run.Pick = &p
	if v.issue.Status != domain.Todo {
		return nil
	}
	v.issue.Pick, v.issue.Wait, v.issue.WaitKind = &p, "", ""
	return store.Update(t, &v.issue)
}

func applyChoice(t *store.Tx, v *view, a domain.Attempt) (string, error) {
	var out struct {
		Method string `json:"method"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(a.Output, &out); err != nil {
		return "", err
	}
	if err := settlePick(t, v, strings.TrimSpace(out.Method), out.Reason); err != nil {
		return "", err
	}
	if p := v.run.Pick; !p.Fallback {
		return "開発方法 " + p.Method + " を選びました。" + p.Reason, nil
	}
	return "既定の開発方法を使います。" + v.run.Pick.Reason, nil
}

// basisText は、候補ごとの実績と比較結果。件数を必ず添え、測れていないものを 0 としない。
func basisText(bs []domain.PickBasis) string {
	var b strings.Builder
	for _, x := range bs {
		fmt.Fprintf(&b, "- %s「%s」（版 %s、開発 %s）: %s\n", x.Method, x.Title, x.Version, x.Develop, cmp.Or(x.Purpose, "目的の説明なし"))
		fmt.Fprintf(&b, "  - 実績: 終わった %d 件のうち完了 %d 件、差し戻しなしの完了 %d 件\n", x.Ended, x.Done, x.FirstPass)
		fmt.Fprintf(&b, "  - ベンチマーク: 判定できた試行 %d 件（ベンチマーク %d 件）のうち成功 %d 件、利用者の判断が必要になったもの %d 件\n", x.Trials, x.Benches, x.Passed, x.Person)
		tokens := "計測できた記録がありません"
		if x.Tokens != nil {
			tokens = fmt.Sprintf("1 件あたり平均 %d トークン（計測できた %d 件）", *x.Tokens, x.Measured)
		}
		fmt.Fprintf(&b, "  - 差し戻しの合計 %d 回、使用量 %s\n", x.Rework, tokens)
	}
	return b.String()
}
