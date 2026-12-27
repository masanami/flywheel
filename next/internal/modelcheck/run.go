package modelcheck

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// Full は、時間のかかる広い探索を頼まれたか。通常の試験では、範囲を小さくして数秒に収める。
func Full() bool { return os.Getenv("MODEL_FULL") != "" }

// Run は、1 つのモデルについて行う検査。
type Run[S comparable] struct {
	Model[S]
	Start func(t *testing.T) System[S] // 操作列ごとに、専用の空の場所で始める。無ければ、実装とは比べない
	Goals map[string]func(S) bool      // 着けなければならない状態
	Key   func(S, Step[S]) string      // 実装と比べる遷移の選び方（Each か ByClass）。無ければ、Goals までの操作列だけを比べる
	// Rules は、着いた状態で製品の業務規則がモデルと違うときの誤り。操作列を指定した再現でも、通った状態のすべてで確かめる。
	Rules func(S) error
	// Longest は、実装に続けて行わせる操作の数の目安。
	Longest int
}

// Test は、全部の状態と遷移で性質と業務規則を確かめ、Key で選んだ遷移と Goals までの操作列を実装と比べる。
// MODEL_OPS に操作列があれば、その操作列だけで同じことを確かめる。
func (r Run[S]) Test(t *testing.T) *Graph[S] {
	t.Helper()
	if ops := os.Getenv("MODEL_OPS"); ops != "" {
		if err := r.follow(strings.Fields(ops)); err != nil {
			t.Error(err)
		}
		if r.Start != nil {
			if err := r.Replay(r.Start(t), strings.Fields(ops)); err != nil {
				t.Error(err)
			}
		}
		if !t.Failed() {
			t.Log("この操作列で、性質と業務規則は守られ、実装はモデルどおりに動く")
		}
		return nil
	}
	began := time.Now()
	g, err := r.Explore()
	var broken *Violation
	if errors.As(err, &broken) {
		t.Fatalf("%v\n%s", err, Command(testName(t), broken.Trace))
	} else if err != nil {
		t.Fatal(err)
	}
	explored := time.Since(began)
	var walks [][]string
	for _, name := range slices.Sorted(maps.Keys(r.Goals)) {
		ops := g.Reach(r.Goals[name])
		if ops == nil {
			t.Errorf("「%s」に着けない", name)
			continue
		}
		t.Logf("到達: %s: %s", name, strings.Join(ops, " "))
		walks = append(walks, ops)
	}
	if r.Start == nil {
		walks = nil
	} else if r.Key != nil {
		walks = append(walks, g.Cover(r.Longest, r.Key)...)
	}
	total, passed := 0, map[string]bool{}
	for _, ops := range walks {
		at := r.Init
		for _, op := range ops {
			s := r.step(at, op)
			passed[Each(at, *s)], at = true, s.Next
		}
		total += len(ops)
	}
	t.Logf("モデル: %d 状態、%d 遷移、最も遠い状態まで %d 操作（%v）。実装との照合: %d 本 %d 操作で、%d / %d 遷移", len(g.states), g.Edges(), g.Depth, explored.Round(time.Millisecond), len(walks), total, len(passed), g.Edges())
	t.Run("実装", func(t *testing.T) {
		const workers = 8
		for n := range workers {
			t.Run(fmt.Sprint(n), func(t *testing.T) {
				t.Parallel()
				for i := n; i < len(walks) && !t.Failed(); i += workers {
					if err := r.Replay(r.Start(t), walks[i]); err != nil {
						t.Fatal(r.explain(t, g, err))
					}
				}
			})
		}
	})
	if r.Rules != nil {
		for i, s := range g.states { // 近い状態から調べるので、最初に見つかるものが最短の操作列になる
			if err := r.Rules(s); err != nil {
				t.Fatalf("%v\n%s", &Mismatch{g.path(i), err}, Command(testName(t), g.path(i)))
			}
		}
		t.Logf("業務規則との照合: %d 状態", len(g.states))
	}
	return g
}

// Mismatch は、着いた状態で業務規則がモデルと違うこと。
type Mismatch struct {
	Trace []string
	Err   error
}

func (m *Mismatch) Error() string {
	return fmt.Sprintf("業務規則がモデルと違います\n%v\n操作列: %s", m.Err, strings.Join(m.Trace, " "))
}

// follow は、操作列が通る遷移と状態だけで、性質と業務規則を確かめる。
func (r Run[S]) follow(ops []string) error {
	at := r.Init
	for n := 0; ; n++ {
		if r.Rules != nil {
			if err := r.Rules(at); err != nil {
				return &Mismatch{ops[:n], err}
			}
		}
		if n == len(ops) {
			return nil
		}
		s := r.step(at, ops[n])
		if s == nil {
			return fmt.Errorf("操作 %q は、ここまでの操作列の後では選べません: %s", ops[n], strings.Join(ops[:n], " "))
		}
		if broken := r.Check(at, *s); broken != "" {
			return &Violation{broken, ops[:n+1], fmt.Sprintf("%+v", s.Next)}
		}
		at = s.Next
	}
}

// Command は、反例を next/ で再現するコマンド。見つけたときと同じ範囲を指定する。
func Command(test string, ops []string) string {
	full := ""
	if Full() {
		full = "MODEL_FULL=1 "
	}
	dir, _ := os.Getwd() // go test は、試験のあるパッケージで動く
	return fmt.Sprintf("再現: %sMODEL_OPS='%s' go test ./internal/%s -run '^%s$' -v", full, strings.Join(ops, " "), filepath.Base(dir), test)
}

// testName は、再現に使う試験の名前。誤った規則の反例も、正しいモデルの試験で実装に行わせる。
func testName(t *testing.T) string {
	name, _, _ := strings.Cut(t.Name(), "/")
	return strings.TrimSuffix(name, "CatchesWrongRules")
}

func (m Model[S]) step(at S, op string) *Step[S] {
	for _, s := range m.Next(at) {
		if s.Op == op {
			return &s
		}
	}
	return nil
}

// explain は、違いの出た状態までの最短の操作列でも同じ違いが出れば、短い方を示す。
func (r Run[S]) explain(t *testing.T, g *Graph[S], err error) string {
	var d *Diff
	if errors.As(err, &d) {
		at, last := r.Init, len(d.Trace)-1
		for _, op := range d.Trace[:last] {
			at = r.step(at, op).Next
		}
		short := append(g.Reach(func(s S) bool { return s == at }), d.Trace[last])
		if e := r.Replay(r.Start(t), short); len(short) < len(d.Trace) && errors.As(e, &d) {
			err = e
		}
		return fmt.Sprintf("%v\n%s", err, Command(testName(t), d.Trace))
	}
	return err.Error()
}

// Wrong は、誤った規則を持つモデルと、破れるはずの性質。
type Wrong[S comparable] struct {
	Model[S]
	Breaks string
	Slow   bool // 実装との照合に時間がかかる。広い探索を頼まれたときだけ照合する
}

// Catches は、誤った規則を持つモデルから反例が見つかり、実装はその反例の操作列で、誤ったモデルではなく正しいモデルのとおりに動くことを確かめる。
func (r Run[S]) Catches(t *testing.T, wrong map[string]Wrong[S]) {
	t.Helper()
	for name, w := range wrong {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var v *Violation
			if _, err := w.Explore(); !errors.As(err, &v) || v.Property != w.Breaks {
				t.Fatalf("「%s」の破れに気づかない: %v", w.Breaks, err)
			}
			t.Logf("反例: %s", strings.Join(v.Trace, " "))
			// 2 つのモデルの答えが初めて分かれる操作まで進める。そこまで正しいモデルと一致すれば、誤ったモデルとは違う。
			at, bad, split := r.Init, w.Init, 0
			for n, op := range v.Trace {
				good, wrong := r.step(at, op), w.step(bad, op)
				if good == nil {
					break
				}
				if at, bad = good.Next, wrong.Next; good.Reply != wrong.Reply || at != bad {
					split = n + 1
					break
				}
			}
			if split == 0 {
				t.Fatal("反例の途中で、正しいモデルとの違いが現れない")
			}
			if w.Slow && !Full() {
				t.Log("実装との照合は MODEL_FULL=1 で行う")
			} else if err := r.Replay(r.Start(t), v.Trace[:split]); err != nil {
				t.Errorf("%v\n%s", err, Command(testName(t), v.Trace[:split]))
			}
		})
	}
}

// Mutant は、実装のファイルに入れる誤り。
type Mutant struct {
	File, From, To string // File は、試験のあるパッケージからの相対パス
	Test           string // 気づくはずの試験
	Breaks         string // 破れるはずの性質。空なら、モデルとの違いだけが出る
	Full           bool   // 広い範囲でだけ気づく誤り
}

// CatchMutants は、実装に誤りを 1 つずつ入れて、Test が操作列を示して失敗し、示した再現のコマンドでも同じ性質の破れが出ることを確かめる。
// 元のファイルは変えず、go test -overlay で差し替えた写しを別のプロセスで試す。時間がかかるので MODEL_MUTANTS=1 のときだけ動く。
func CatchMutants(t *testing.T, mutants map[string]Mutant) {
	t.Helper()
	if os.Getenv("MODEL_MUTANTS") == "" {
		t.Skip("MODEL_MUTANTS=1 で動く")
	}
	slots := make(chan struct{}, 3) // それぞれが実装を並行して動かすので、同時に試す数を抑える
	for name, m := range mutants {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			slots <- struct{}{}
			defer func() { <-slots }()
			source, err := filepath.Abs(m.File)
			if err != nil {
				t.Fatal(err)
			}
			code, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			if n := strings.Count(string(code), m.From); n != 1 {
				t.Fatalf("%s に、誤りを入れる場所が %d 個ある。書き換えに合わせて直す: %s", m.File, n, m.From)
			}
			dir := t.TempDir()
			changed, overlay := filepath.Join(dir, "changed.go"), filepath.Join(dir, "overlay.json")
			plan, err := json.Marshal(map[string]any{"Replace": map[string]string{source: changed}})
			if err = errors.Join(err, os.WriteFile(changed, []byte(strings.Replace(string(code), m.From, m.To, 1)), 0o600), os.WriteFile(overlay, plan, 0o600)); err != nil {
				t.Fatal(err)
			}
			run := func(test string, env ...string) (string, bool) {
				cmd := exec.Command("go", "test", "-count=1", "-timeout=5m", "-overlay", overlay, "-run", test, ".")
				cmd.Env = append(append(os.Environ(), "MODEL_MUTANTS=", "MODEL_FULL=", "MODEL_OPS="), env...)
				out, err := cmd.CombinedOutput()
				return string(out), err != nil && strings.Contains(string(out), "性質: "+m.Breaks+"\n")
			}
			full := map[bool]string{false: "MODEL_FULL=", true: "MODEL_FULL=1"}[m.Full]
			out, caught := run("^"+m.Test+"$", full)
			shown := regexp.MustCompile(`性質: ` + regexp.QuoteMeta(m.Breaks) + `\n(?s:.*?)再現: (?:(MODEL_FULL=1) )?MODEL_OPS='([^']+)' go test \S+ -run '([^']+)' -v`).FindStringSubmatch(out)
			if !caught || shown == nil {
				t.Fatalf("気づかなかった:\n%s", out)
			}
			// 表示したコマンドにある指定だけで、もう一度試す。
			if out, caught = run(shown[3], cmp.Or(shown[1], "MODEL_FULL="), "MODEL_OPS="+shown[2]); !caught {
				t.Fatalf("表示したコマンドで再現できない: %s\n%s", shown[0], out)
			}
			t.Logf("性質: %s\n操作列: %s", m.Breaks, shown[2])
		})
	}
}
