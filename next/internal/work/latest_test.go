package work

import (
	"errors"
	"testing"

	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/store"
)

func (d *desk) fails(a Action, status int) {
	d.Helper()
	_, err := d.w.Do(a)
	var e *Error
	if !errors.As(err, &e) || e.Status != status {
		d.Errorf("%s %s = %v、期待 %d", a.Action, a.Answer, err, status)
	}
}

func (d *desk) settings() (s domain.Settings) {
	d.Helper()
	if err := d.Read(func(t *store.Tx) (err error) { s, err = t.Settings(); return }); err != nil {
		d.Fatal(err)
	}
	return s
}

// 反映の許可は、進め方・回帰テスト・反映先がそろうまで出せず、そのときのリポジトリと枝だけを記す。切り替えだけでは許可しない。
func TestReflectIsAllowedExplicitly(t *testing.T) {
	d := newDesk(t)
	d.fails(Action{Action: "reflect", Answer: "allow"}, 409)
	d.do(Action{Action: "start-latest"})
	if d.settings().Reflect != nil || !d.do(Action{Action: "start-latest"}).Already {
		t.Error("切り替えだけで許可したか、重ねて切り替えた")
	}
	d.fails(Action{Action: "reflect", Answer: "allow"}, 409) // 回帰テストが無い
	d.write(func(t *store.Tx) error {
		s, err := t.Settings()
		s.FullCheck = "make test"
		return errors.Join(err, t.SetSettings(s))
	})
	d.fails(Action{Action: "reflect", Answer: "allow"}, 409) // 反映先が分からない
	d.w.Repo = "/repo"
	d.fails(Action{Action: "reflect", Answer: "maybe"}, 400)
	d.do(Action{Action: "reflect", Answer: "allow"})
	if r := d.settings().Reflect; r == nil || r.Repo != "/repo" || r.Branch != "main" {
		t.Errorf("許可 = %+v", r)
	}
	d.do(Action{Action: "reflect", Answer: "stop"})
	if d.settings().Reflect != nil {
		t.Error("やめられない")
	}
}

// 設定の保存では、反映の許可も進め方も変えられない。許可した後に枝を変えたら、その許可は新しい枝には効かない。
func TestSettingsCannotGrantReflection(t *testing.T) {
	d := newDesk(t)
	s := d.settings()
	s.Integration, s.Reflect = domain.FlowLatest, &domain.Reflect{Repo: "/other", Branch: "main"}
	_, _ = d.w.Do(Action{Action: "settings", Settings: &s})
	if now := d.settings(); now.Reflect != nil || now.Integration != "" {
		t.Errorf("設定の保存で許可した: %+v", now)
	}
}

// 重大な問題を止めないと決めるには理由が要り、直す課題は一度だけ加わる。
func TestFlawAnswers(t *testing.T) {
	d := newDesk(t)
	r, _ := d.request("仕事", 0)
	var f domain.Flaw
	d.write(func(t *store.Tx) error {
		i := domain.Issue{RequestID: r.ID, Title: "元の課題", Status: domain.Done, Version: 2, Size: "S"}
		if err := store.Insert(t, &i); err != nil {
			return err
		}
		f = domain.Flaw{IssueID: i.ID, Grave: true, Since: 2, Seen: 2, Status: domain.FlawOpen, Finding: domain.Finding{Title: "消える", Condition: "二重に保存"}}
		return store.Insert(t, &f)
	})
	d.fails(Action{Action: "flaw", ID: f.ID, Answer: "dismiss"}, 400)
	got := d.do(Action{Action: "flaw", ID: f.ID, Answer: "fix", Note: "早めに"})
	if again := d.do(Action{Action: "flaw", ID: f.ID, Answer: "fix"}); got.IssueID == "" || !again.Already || again.IssueID != got.IssueID {
		t.Errorf("直す課題 = %+v %+v", got, again)
	}
	d.do(Action{Action: "flaw", ID: f.ID, Answer: "dismiss", Note: "使わない機能"})
	if err := d.Read(func(t *store.Tx) error {
		x, err := store.Get[domain.Flaw](t, f.ID)
		if err == nil && (x.Status != domain.FlawDismissed || x.Note != "使わない機能") {
			d.Errorf("記録 = %+v", x)
		}
		fix, err2 := store.Get[domain.Issue](t, got.IssueID)
		if err2 == nil && fix.Fixes != f.ID {
			d.Errorf("直す課題 = %+v", fix)
		}
		return errors.Join(err, err2)
	}); err != nil {
		t.Fatal(err)
	}
	d.fails(Action{Action: "flaw", ID: f.ID, Answer: "fix"}, 409)
}
