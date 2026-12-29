package work

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

// 並行する要求と条件が両立しないときの、利用者の判断。止めるのは、計画した側の、矛盾に関わる課題だけ。
// 相手の要求は、合意済みの内容のまま進む。相手の条件や委譲は、ここでは変えない。

// Conflict は、計画した要求と相手の要求の、両立しない条件。
type Conflict struct {
	Ours, Theirs string // それぞれの条件
	Why          string // 同時に満たせない理由
	Decide       string // 利用者が決める点
	Adjust       []domain.Option
	Recommend    int // Adjust の番号。範囲の外なら推奨は無い
	Reason       string
	Holds        []string // 答えが出るまで止める課題の題名
}

// AskConflict は、どの要求同士のどの条件が両立しないかと、決める点を示して尋ねる。
func AskConflict(t *store.Tx, r, other domain.Request, c Conflict) (*domain.Decision, error) {
	var why strings.Builder
	fmt.Fprintf(&why, "この要求「%s」の条件: %s\n並行している「%s」の条件: %s\n両立しない理由: %s\n決める点: %s", r.Title, c.Ours, other.Title, c.Theirs, c.Why, c.Decide)
	open, err := OpenDecisions(t, other.ID)
	if err != nil {
		return nil, err
	}
	for _, d := range open {
		if d.Kind == domain.AskConflict && d.Other == r.ID { // 同時に計画したときは、双方の計画が同じ矛盾を見つけうる
			fmt.Fprintf(&why, "\n「%s」の側の計画からも、この 2 つの要求について尋ねています: %s", other.Title, d.ID)
		}
	}
	d := domain.Decision{Kind: domain.AskConflict, RequestID: r.ID, Other: other.ID, Delegation: r.Delegation.Version,
		Question:    fmt.Sprintf("「%s」と、並行している「%s」の条件は同時に満たせません。どう進めますか？", r.Title, other.Title),
		Why:         why.String(),
		Reason:      cmp.Or(c.Reason, "どちらの条件も利用者が決めたものなので、SV は選びません。"),
		Alternative: fmt.Sprintf("「%s」の側を改めたいときは、その仕事を見送るか、条件を改めて依頼し直してください。成果がまだ無いうちに見送れば、この確認は要らなくなります。", other.Title),
		Impact:      fmt.Sprintf("答えるまで止まるのは、この要求の「%s」と、それに続く課題だけです。ほかの課題と「%s」は、合意済みの内容のまま進みます。", strings.Join(c.Holds, "」「"), other.Title)}
	for n, o := range c.Adjust {
		o.ID = fmt.Sprintf("%s%d", domain.AnswerAdjust, n)
		if n == c.Recommend {
			d.Recommend = o.ID
		}
		d.Options = append(d.Options, o)
	}
	d.Options = append(d.Options,
		domain.Option{ID: domain.AnswerRevise, Label: "この要求の条件を書いて改める", Effect: "補足に書いた条件を、止めている課題の受入条件に加えて始めます。元の条件と食い違うときは、書いた条件を優先します。"},
		domain.Option{ID: domain.AnswerKeep, Label: "この要求の条件のまま進める", Effect: fmt.Sprintf("止めている課題を、いまの条件で始めます。「%s」は変わらず進むので、両立しない部分は、後から入った方の動きになります。", other.Title)},
		domain.Option{ID: "reject", Label: "止めている課題を見送る", Effect: "止めている課題を取り下げます。この要求のほかの課題は残ります。"})
	return Ask(t, d)
}

// held は、判断 id を待っている、まだ始めていない課題。
func held(t *store.Tx, id string) ([]domain.Issue, error) {
	all, err := store.List[domain.Issue](t)
	return slices.DeleteFunc(all, func(i domain.Issue) bool { return i.Status != domain.Todo || !slices.Contains(i.Conflicts, id) }), err
}

// answerConflict は、利用者の決定を、尋ねた要求の止めていた課題に伝えて進められるようにする。同じ判断を待つ相手の側の課題は、内容を変えずに進める。
func (w *Service) answerConflict(t *store.Tx, d *domain.Decision) error {
	issues, err := held(t, d.ID)
	if err != nil {
		return err
	}
	for _, x := range issues {
		i, err := store.Get[domain.Issue](t, x.ID) // 前の課題の取り下げで、別の矛盾の判断が取り消されていることがある
		if err != nil {
			return err
		}
		if d.Answer == "reject" && i.RequestID == d.RequestID {
			err = Withdraw(t, *i, "並行する要求と両立しないため、見送りました")
		} else {
			domain.ApplyRuling(i, *d)
			err = store.Update(t, i)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func unhold(t *store.Tx, id string) error {
	issues, err := held(t, id)
	if err != nil {
		return err
	}
	for _, i := range issues {
		i.Conflicts = slices.DeleteFunc(i.Conflicts, func(x string) bool { return x == id })
		if err := store.Update(t, &i); err != nil {
			return err
		}
	}
	return nil
}

// settledByWithdrawal は、課題 i の取り下げで、止めている課題が尋ねた側に無くなった矛盾の判断を取り消す。
func settledByWithdrawal(t *store.Tx, i domain.Issue) error {
	for _, id := range i.Conflicts {
		d, err := store.Get[domain.Decision](t, id)
		if err != nil {
			return err
		}
		left, err := held(t, id)
		if err != nil {
			return err
		}
		if d.Status == domain.Open && !slices.ContainsFunc(left, func(x domain.Issue) bool { return x.RequestID == d.RequestID }) {
			if err := Void(t, *d, "矛盾に関わる課題がすべて取り下げられました"); err != nil {
				return err
			}
		}
	}
	return nil
}

// dropConflicts は、見送った要求 r を相手とする矛盾の判断を取り消す。r の成果がすでにあれば、矛盾は残っているので取り消さない。
func dropConflicts(t *store.Tx, r domain.Request) error {
	issues, err := store.Under[domain.Issue](t, r.ID)
	if err != nil || slices.ContainsFunc(issues, func(i domain.Issue) bool { return i.Status == domain.Done }) {
		return err
	}
	all, err := store.List[domain.Decision](t)
	if err != nil {
		return err
	}
	for _, d := range all {
		if d.Status == domain.Open && d.Kind == domain.AskConflict && d.Other == r.ID {
			if err := Void(t, d, "相手の要求を、成果の無いまま見送りました"); err != nil {
				return err
			}
		}
	}
	return nil
}
