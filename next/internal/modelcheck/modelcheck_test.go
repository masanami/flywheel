package modelcheck

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// counter は 0 から top までを行き来する題材。wrap なら、top の次に 0 へ戻る誤りを持つ。
func counter(top int, wrap bool) Model[int] {
	return Model[int]{Max: 100, Next: func(n int) []Step[int] {
		var out []Step[int]
		if n < top {
			out = append(out, Step[int]{Op: "up", Next: n + 1})
		} else if wrap {
			out = append(out, Step[int]{Op: "up", Next: 0})
		}
		if n > 0 {
			out = append(out, Step[int]{Op: "down", Next: n - 1})
		}
		return out
	}, Check: func(from int, by Step[int]) string {
		if by.Op == "up" && by.Next <= from {
			return "増える"
		}
		return ""
	}}
}

func TestExplore(t *testing.T) {
	g, err := counter(3, false).Explore()
	if err != nil || len(g.States()) != 4 || g.Edges() != 6 || g.Depth != 3 {
		t.Fatalf("%+v %v", g, err)
	}
	if got := g.Reach(func(n int) bool { return n == 2 }); !slices.Equal(got, []string{"up", "up"}) {
		t.Errorf("最短の操作列 = %q", got)
	}
	if g.Reach(func(n int) bool { return n == 9 }) != nil {
		t.Error("無い状態に着いた")
	}
	if got := g.Stranded(func(n int) bool { return n == 0 }); got != nil {
		t.Errorf("行き止まり = %v", got)
	}

	// 破れは最短の操作列で示し、打ち切りは合格にしない。
	var v *Violation
	if _, err := counter(3, true).Explore(); !errors.As(err, &v) || strings.Join(v.Trace, " ") != "up up up up" || v.Property != "増える" {
		t.Errorf("反例 = %v", err)
	}
	m := counter(200, false)
	var cut *Cut
	if g, err := m.Explore(); g != nil || !errors.As(err, &cut) {
		t.Errorf("打ち切り = %v %v", g, err)
	}
	m = counter(3, false)
	next := m.Next
	m.Next = func(n int) []Step[int] { return append(next(n), Step[int]{Op: "up", Next: 0}) }
	if _, err := m.Explore(); err == nil || errors.As(err, &v) && v.Property != "" && strings.Contains(err.Error(), "モデルの誤り") {
		t.Errorf("結果が 1 つに決まらない操作を通した: %v", err)
	}
}

func TestStrandedFindsDeadEnd(t *testing.T) {
	m := counter(3, false)
	next := m.Next
	m.Next = func(n int) []Step[int] {
		if n == 3 {
			return nil
		}
		return next(n)
	}
	g, err := m.Explore()
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Stranded(func(n int) bool { return n == 0 }); !slices.Equal(got, []int{3}) {
		t.Errorf("行き止まり = %v", got)
	}
}

func TestCover(t *testing.T) {
	m := counter(3, false)
	g, err := m.Explore()
	if err != nil {
		t.Fatal(err)
	}
	for _, longest := range []int{2, 100} {
		seen := map[string]bool{}
		for _, w := range g.Cover(longest, Each) {
			at := 0
			for _, op := range w {
				s := m.Next(at)[slices.IndexFunc(m.Next(at), func(s Step[int]) bool { return s.Op == op })]
				seen[Each(at, s)] = true
				at = s.Next
			}
		}
		if len(seen) != g.Edges() {
			t.Errorf("長さ %d: %d / %d 遷移", longest, len(seen), g.Edges())
		}
	}
	if w := g.Cover(100, ByClass); len(w) != 1 || len(w[0]) != 2 {
		t.Errorf("種類ごと = %q", w)
	}
}

// real は、limit を超えて増える誤りを持てる実装。
type real struct{ n, stop int }

func (r *real) Do(op string) (string, error) {
	if op == "down" {
		r.n--
	} else if r.n != r.stop {
		r.n++
	}
	return "", nil
}

func (r *real) See(int) (int, error) { return r.n, nil }

func TestReplay(t *testing.T) {
	m := counter(3, false)
	up := []string{"up", "up", "down", "up"}
	if err := m.Replay(&real{stop: 9}, up); err != nil {
		t.Error(err)
	}
	var d *Diff
	if err := m.Replay(&real{stop: 1}, up); !errors.As(err, &d) || len(d.Trace) != 2 || d.Property != "増える" {
		t.Errorf("違い = %v", err)
	}
	if err := m.Replay(&real{stop: 9}, []string{"down"}); err == nil || errors.As(err, &d) && len(d.Trace) == 1 {
		t.Errorf("選べない操作 = %v", err)
	}
}

// 操作列を指定した再現でも、業務規則と性質を、通った状態のすべてで確かめる。
func TestReplayedSequenceChecksRules(t *testing.T) {
	r := Run[int]{Model: counter(3, true), Rules: func(n int) error {
		if n == 2 {
			return errors.New("2 を認めた")
		}
		return nil
	}}
	var m *Mismatch
	if err := r.follow([]string{"up", "up", "up"}); !errors.As(err, &m) || len(m.Trace) != 2 {
		t.Errorf("途中の状態の誤り = %v", err)
	}
	if err := r.follow([]string{"up", "down"}); err != nil {
		t.Error(err)
	}
	r.Rules = nil
	var v *Violation
	if err := r.follow([]string{"up", "up", "up", "up"}); !errors.As(err, &v) || len(v.Trace) != 4 {
		t.Errorf("性質の破れ = %v", err)
	}
	if err := r.follow([]string{"down"}); err == nil {
		t.Error("選べない操作を通した")
	}
}

// 広い探索で見つけた反例のコマンドは、同じ範囲を指定する。
func TestCommandKeepsRange(t *testing.T) {
	for full, want := range map[string]string{
		"":  "再現: MODEL_OPS='a b' go test ./internal/modelcheck -run '^TestX$' -v",
		"1": "再現: MODEL_FULL=1 MODEL_OPS='a b' go test ./internal/modelcheck -run '^TestX$' -v",
	} {
		t.Setenv("MODEL_FULL", full)
		if got := Command("TestX", []string{"a", "b"}); got != want {
			t.Errorf("%s", got)
		}
	}
}
