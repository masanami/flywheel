package engine

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/masanami/flywheel/next/internal/attempt"
	"github.com/masanami/flywheel/next/internal/domain"
	"github.com/masanami/flywheel/next/internal/isolate"
	"github.com/masanami/flywheel/next/internal/resource"
	"github.com/masanami/flywheel/next/internal/store"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// bench は、検査の直前まで進んだ記録を持つ engine。検査の見張りは何もしない代役で、コマンドは動かさない。
type bench struct {
	*Engine
	t    *testing.T
	run  string
	make func(*view) job
}

func newBench(t *testing.T, release bool, s domain.Settings) *bench {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "flywheel.db"), true)
	check(t, err)
	t.Cleanup(func() { _ = db.Close() })
	b := &bench{t: t, Engine: &Engine{Store: db, Machine: resource.New(filepath.Join(dir, "fleet")), Dir: dir, Exe: "/usr/bin/true", Log: slog.New(slog.DiscardHandler)}}
	b.set(s)
	check(t, db.Write(func(tx *store.Tx) error {
		if release {
			c := domain.Candidate{Base: "base", Revision: "rev", Status: "checking", Check: domain.CandidateCheck{Command: "true", Network: s.CheckNetwork}}
			c.Key = target{head: c.Base, check: c.Check}.key()
			if err := store.Insert(tx, &c); err != nil {
				return err
			}
			run := domain.Run{Kind: domain.KindRelease, CandidateID: c.ID, Status: domain.Running, Base: "base", Revision: "rev"}
			err := store.Insert(tx, &run)
			b.run, b.make = run.ID, func(v *view) job { return b.fullJob(v, c, nil) }
			return err
		}
		q := domain.Request{Status: domain.Adopted, Delegation: &domain.Delegation{Version: 1}}
		if err := store.Insert(tx, &q); err != nil {
			return err
		}
		i := domain.Issue{RequestID: q.ID, Status: domain.Running}
		if err := store.Insert(tx, &i); err != nil {
			return err
		}
		run := domain.Run{Kind: domain.KindDevelop, RequestID: q.ID, IssueID: i.ID, Status: domain.Running, Delegation: 1, Base: "base", Revision: "rev",
			Suite: &domain.Suite{Hash: "suite", Command: []string{"true"}}}
		if err := store.Insert(tx, &run); err != nil {
			return err
		}
		i.RunID = run.ID
		b.run, b.make = run.ID, func(v *view) job { return b.checkJob(v, domain.RoleAfter) }
		return store.Update(tx, &i)
	}))
	return b
}

func (b *bench) set(s domain.Settings) {
	b.t.Helper()
	check(b.t, b.Store.Write(func(t *store.Tx) error { return t.SetSettings(s) }))
}

func (b *bench) view() *view {
	b.t.Helper()
	v, err := b.load(b.run)
	check(b.t, err)
	return v
}

// launchAfter は、設定を読み込んだ後に変えてから検査を起動する。during なら、変えるのは準備の途中。
// 起動した内容を返す。起動しなければ nil。
func (b *bench) launchAfter(s domain.Settings, during bool) (domain.Attempt, *attempt.Spec) {
	b.t.Helper()
	v := b.view()
	j := b.make(v)
	prepared := false
	j.prepare = func(context.Context, *domain.Attempt) error {
		prepared = true
		if during {
			b.set(s)
		}
		return nil
	}
	if !during {
		b.set(s)
	}
	check(b.t, b.launch(context.Background(), v, j))
	if !prepared {
		b.t.Fatal("準備まで進んでいない")
	}
	as := b.view().attempts
	if len(as) != 1 {
		b.t.Fatalf("試行 = %+v", as)
	}
	raw, err := os.ReadFile(b.path("attempts", as[0].ID, "spec.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return as[0], nil
	}
	check(b.t, err)
	spec := &attempt.Spec{}
	check(b.t, json.Unmarshal(raw, spec))
	return as[0], spec
}

func eachTiming(t *testing.T, fn func(t *testing.T, during bool)) {
	for name, during := range map[string]bool{"起動の記録の前": false, "準備の途中": true} {
		t.Run(name, func(t *testing.T) { fn(t, during) })
	}
}

// 通信を許して作った候補は、設定を読んだ後に許可が取り消されたら始めない。通信なしに変えて合格にもしない。
func TestCandidateNetworkRevokedBeforeStart(t *testing.T) {
	eachTiming(t, func(t *testing.T, during bool) {
		b := newBench(t, true, domain.Settings{CheckNetwork: true, AllowUnconfined: true})
		if _, spec := b.launchAfter(domain.Settings{AllowUnconfined: true}, during); spec != nil {
			t.Fatalf("取り消した許可で起動した: %q", spec.Commands)
		}
		ev := b.view().evidence
		if len(ev) != 1 || ev[0].Verdict != domain.Unknown || !strings.Contains(ev[0].Detail, "通信") {
			t.Fatalf("証拠 = %+v", ev)
		}
		check(t, b.step(context.Background(), b.run))
		id := b.view().run.CandidateID
		check(t, b.Store.Read(func(tx *store.Tx) error {
			c, err := store.Get[domain.Candidate](tx, id)
			if err == nil && c.Status != "failed" {
				t.Errorf("候補 = %+v", c)
			}
			return err
		}))
	})
}

// 通信なしで作った候補は、後で通信を許しても、通信なしのまま検査する。
func TestCandidateNetworkIsNotWidened(t *testing.T) {
	eachTiming(t, func(t *testing.T, during bool) {
		b := newBench(t, true, domain.Settings{AllowUnconfined: true})
		a, spec := b.launchAfter(domain.Settings{CheckNetwork: true, AllowUnconfined: true}, during)
		if spec == nil {
			t.Fatalf("起動しない: %+v", a)
		}
		want := b.checkCommand(false, b.run, a.ID, 0, "", []string{"/bin/sh", "-c", "true"}, nil, "設定した検査: true")
		if len(spec.Commands) != 1 || !reflect.DeepEqual(spec.Commands[0], want) {
			t.Errorf("起動 = %q\n期待 %q", spec.Commands, want)
		}
	})
}

// 通常の受入テストは、起動の直前の設定で通信を制限する。
func TestCheckNetworkRevokedBeforeStart(t *testing.T) {
	eachTiming(t, func(t *testing.T, during bool) {
		b := newBench(t, false, domain.Settings{CheckNetwork: true, AllowUnconfined: true})
		a, spec := b.launchAfter(domain.Settings{AllowUnconfined: true}, during)
		if spec == nil {
			t.Fatalf("起動しない: %+v", a)
		}
		command := func(network bool) attempt.Command {
			return b.checkCommand(network, b.run, a.ID, 0, "suite", []string{"true"}, nil, "受入テスト")
		}
		if len(spec.Commands) != 1 || !reflect.DeepEqual(spec.Commands[0], command(false)) {
			t.Errorf("起動 = %q\n期待 %q", spec.Commands, command(false))
		}
		if isolate.CanConfine() && reflect.DeepEqual(command(true), command(false)) {
			t.Error("通信の可否が起動の内容に現れない")
		}
	})
}

// 制限を掛けられない環境での実行の許可と、停止も、起動の直前に照合する。合否は残さず、次の確認で待つ。
func TestCheckHeldBeforeStart(t *testing.T) {
	canConfine = func() bool { return false }
	t.Cleanup(func() { canConfine = isolate.CanConfine })
	for kind, release := range map[string]bool{"候補": true, "受入テスト": false} {
		for name, c := range map[string]struct {
			now  domain.Settings
			wait string
		}{
			"制限なしの許可の取り消し": {domain.Settings{}, "制限できない"},
			"停止":           {domain.Settings{AllowUnconfined: true, Paused: true}, "停止中"},
		} {
			t.Run(kind+" "+name, func(t *testing.T) {
				b := newBench(t, release, domain.Settings{AllowUnconfined: true})
				a, spec := b.launchAfter(c.now, true)
				if spec != nil || a.Status != domain.AttemptCancelled {
					t.Fatalf("始めた: %+v", a)
				}
				v := b.view()
				if _, err := b.ensure(context.Background(), v, b.make(v)); err != nil {
					t.Fatal(err)
				}
				if v = b.view(); len(v.evidence) != 0 || len(v.attempts) != 1 || v.run.Status != domain.Waiting || !strings.Contains(v.run.Wait, c.wait) {
					t.Errorf("次の確認の後 = %+v 証拠 %+v", v.run, v.evidence)
				}
			})
		}
	}
}
