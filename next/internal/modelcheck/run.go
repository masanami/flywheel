package modelcheck

import (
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
	Start func(t *testing.T) System[S] // 操作列ごとに、専用の空の場所で始める
	Goals map[string]func(S) bool      // 着けなければならない状態
	Key   func(S, Step[S]) string      // 実装と比べる遷移の選び方（Each か ByClass）。無ければ、Goals までの操作列だけを比べる
	// Longest は、実装に続けて行わせる操作の数の目安。
	Longest int
}

// Test は、全部の状態と遷移で性質を確かめ、Key で選んだ遷移と Goals までの操作列を実装と比べる。
// MODEL_OPS に操作列があれば、それだけを実装と比べる。
func (r Run[S]) Test(t *testing.T) *Graph[S] {
	t.Helper()
	if ops := os.Getenv("MODEL_OPS"); ops != "" {
		if err := r.Replay(r.Start(t), strings.Fields(ops)); err != nil {
			t.Fatal(err)
		}
		t.Log("実装は、この操作列でモデルどおりに動く")
		return nil
	}
	began := time.Now()
	g, err := r.Explore()
	if err != nil {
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
	if r.Key != nil {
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
	return g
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
		test, _, _ := strings.Cut(t.Name(), "/")
		dir, _ := os.Getwd() // go test は、試験のあるパッケージで動く
		return fmt.Sprintf("%v\n再現: MODEL_OPS='%s' go test ./internal/%s -run '^%s$' -v", err, strings.Join(d.Trace, " "), filepath.Base(dir), test)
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
				t.Error(err)
			}
		})
	}
}

// Mutant は、実装のファイルに入れる誤り。
type Mutant struct {
	File, From, To string // File は、試験のあるパッケージからの相対パス
	Test           string // 気づくはずの試験
	Breaks         string // 破れるはずの性質。空なら、モデルとの違いだけが出る
}

// CatchMutants は、実装に誤りを 1 つずつ入れて、Test が操作列を示して失敗することを確かめる。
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
			cmd := exec.Command("go", "test", "-count=1", "-timeout=5m", "-overlay", overlay, "-run", "^"+m.Test+"$", ".")
			cmd.Env = append(os.Environ(), "MODEL_MUTANTS=", "MODEL_OPS=")
			out, err := cmd.CombinedOutput()
			ops := regexp.MustCompile(`再現: MODEL_OPS='([^']+)'`).FindSubmatch(out)
			if err == nil || ops == nil || !strings.Contains(string(out), "性質: "+m.Breaks+"\n") {
				t.Fatalf("気づかなかった（%v）:\n%s", err, out)
			}
			t.Logf("性質: %s\n操作列: %s", m.Breaks, ops[1])
		})
	}
}
