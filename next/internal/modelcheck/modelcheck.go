// Package modelcheck は、小さな状態モデルで操作の順序を全部たどり、同じ操作列を実装に行わせて比べる。
// 試験だけが使う。モデルは普通の Go の関数で書き、製品の状態や判断はここに置かない。
package modelcheck

import (
	"fmt"
	"slices"
	"strings"
)

// Step は、ある状態で起こせる操作と、その結果。
type Step[S comparable] struct {
	Op    string // 空白を含まない名前。状態と名前が決まれば、結果は 1 つ
	Reply string // 実装に同じ操作をしたときに見える結果
	Class string // 遷移の種類。全部は照合できないときに、種類ごとに選ぶ
	Next  S
}

// Model は、有限の範囲に収めた状態と操作。
type Model[S comparable] struct {
	Init S
	Next func(S) []Step[S]
	// Check は、遷移が破った性質の名前。守っていれば空。Next の判断を使わずに書く。
	Check func(from S, by Step[S]) string
	Max   int // 状態の数の上限。達したら、探索は失敗とする
}

// Violation は、性質を破る最短の操作列。
type Violation struct {
	Property string
	Trace    []string
	State    string
}

func (v *Violation) Error() string {
	return fmt.Sprintf("性質: %s\n操作列: %s\n破れた状態: %s", v.Property, strings.Join(v.Trace, " "), v.State)
}

// Cut は、上限に達して全部を調べられなかったこと。合格ではない。
type Cut struct{ Max int }

func (c *Cut) Error() string {
	return fmt.Sprintf("探索を %d 状態で打ち切りました。残りは未確認で、合格とはみなせません", c.Max)
}

type edge[S comparable] struct {
	Step[S]
	to int
}

// Graph は、到達した状態と遷移の全部。
type Graph[S comparable] struct {
	Depth  int // 最も遠い状態までの操作の数
	states []S
	out    [][]edge[S]
	parent []int
	via    []string
}

// Explore は幅優先で全部の状態と遷移をたどり、遷移ごとに性質を確かめる。
// 性質が破れれば *Violation、上限に達すれば *Cut を返す。どちらも、途中までの結果を合格として返さない。
func (m Model[S]) Explore() (*Graph[S], error) {
	g := &Graph[S]{states: []S{m.Init}, parent: []int{-1}, via: []string{""}}
	index, depth := map[S]int{m.Init: 0}, []int{0}
	for i := 0; i < len(g.states); i++ {
		from, seen, out := g.states[i], map[string]bool{}, []edge[S](nil)
		for _, s := range m.Next(from) {
			if seen[s.Op] || s.Op == "" || strings.ContainsAny(s.Op, " \n") {
				return nil, fmt.Errorf("モデルの誤り: 操作 %q の名前が重なるか、使えません（%s の後）", s.Op, strings.Join(g.path(i), " "))
			}
			seen[s.Op] = true
			if broken := m.Check(from, s); broken != "" {
				return nil, &Violation{broken, append(g.path(i), s.Op), fmt.Sprintf("%+v", s.Next)}
			}
			to, known := index[s.Next]
			if !known {
				if to = len(g.states); to >= m.Max {
					return nil, &Cut{m.Max}
				}
				index[s.Next] = to
				g.states, g.parent, g.via = append(g.states, s.Next), append(g.parent, i), append(g.via, s.Op)
				depth = append(depth, depth[i]+1)
				g.Depth = max(g.Depth, depth[to])
			}
			out = append(out, edge[S]{s, to})
		}
		g.out = append(g.out, out)
	}
	return g, nil
}

func (g *Graph[S]) path(i int) []string {
	out := []string{}
	for ; g.parent[i] >= 0; i = g.parent[i] {
		out = append(out, g.via[i])
	}
	slices.Reverse(out)
	return out
}

func (g *Graph[S]) States() []S { return g.states }

// Edges は遷移の数。
func (g *Graph[S]) Edges() (n int) {
	for _, es := range g.out {
		n += len(es)
	}
	return n
}

// Reach は、ok を満たす状態までの最短の操作列。無ければ nil。
func (g *Graph[S]) Reach(ok func(S) bool) []string {
	if i := slices.IndexFunc(g.states, ok); i >= 0 {
		return g.path(i)
	}
	return nil
}

// Stranded は、どの操作を続けても goal に着けない状態。
func (g *Graph[S]) Stranded(goal func(S) bool) (out []S) {
	back, live, queue := make([][]int, len(g.states)), make([]bool, len(g.states)), []int(nil)
	for i, es := range g.out {
		for _, e := range es {
			back[e.to] = append(back[e.to], i)
		}
		if goal(g.states[i]) {
			live[i], queue = true, append(queue, i)
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		for _, i := range back[queue[0]] {
			if !live[i] {
				live[i], queue = true, append(queue, i)
			}
		}
	}
	for i, ok := range live {
		if !ok {
			out = append(out, g.states[i])
		}
	}
	return out
}

// Each は遷移を 1 つずつ区別する。Cover に渡すと、全部の遷移を通る。
func Each[S comparable](from S, s Step[S]) string { return fmt.Sprint(from, s.Op) }

// ByClass は遷移を種類で区別する。
func ByClass[S comparable](_ S, s Step[S]) string { return s.Op + "/" + s.Class + "/" + s.Reply }

// Cover は、key で区別した遷移をどれも 1 度は通る操作列。1 本は、できるだけ longest 操作までにする。
func (g *Graph[S]) Cover(longest int, key func(S, Step[S]) string) (walks [][]string) {
	names, keys, left := map[string]int{}, make([][]int, len(g.out)), map[int]bool{}
	for i, es := range g.out {
		for _, e := range es {
			k := key(g.states[i], e.Step)
			if _, ok := names[k]; !ok {
				names[k] = len(names)
			}
			keys[i] = append(keys[i], names[k])
			left[names[k]] = true
		}
	}
	at, walk := 0, []string{}
	for len(left) > 0 {
		hops := g.nearest(at, keys, left)
		if len(walk) > 0 && (hops == nil || len(walk)+len(hops) > longest) {
			walks, walk, at = append(walks, walk), []string{}, 0
			continue
		}
		for _, h := range hops {
			delete(left, keys[at][h])
			walk = append(walk, g.out[at][h].Op)
			at = g.out[at][h].to
		}
	}
	return append(walks, walk)
}

// nearest は、まだ通っていない遷移までの最短の道。各状態で何番目の遷移を選ぶかを返す。
func (g *Graph[S]) nearest(at int, keys [][]int, left map[int]bool) []int {
	type hop struct{ from, edge int }
	came, queue := map[int]hop{at: {-1, -1}}, []int{at}
	for ; len(queue) > 0; queue = queue[1:] {
		i := queue[0]
		for n, e := range g.out[i] {
			if left[keys[i][n]] {
				hops := []int{n}
				for h := came[i]; h.from >= 0; h = came[h.from] {
					hops = append(hops, h.edge)
				}
				slices.Reverse(hops)
				return hops
			}
			if _, seen := came[e.to]; !seen {
				came[e.to] = hop{i, n}
				queue = append(queue, e.to)
			}
		}
	}
	return nil
}

// System は、モデルと比べる実装。
type System[S comparable] interface {
	// Do は操作を行い、見える結果を返す。
	Do(op string) (reply string, err error)
	// See は、want の項目のうち実装から読めるものを、読んだ値に置き換えて返す。
	See(want S) (S, error)
}

// Diff は、実装がモデルと違う動きをした最初の操作。
type Diff struct {
	Trace      []string // 最後が、違いの出た操作
	Property   string   // 実装の動きが破った性質。空なら、性質は守っているがモデルとは違う
	Reply, Got string
	Want, Saw  string
	Err        error // 操作か読み取りが誤りで終わったとき
}

func (d *Diff) Error() string {
	if d.Err != nil {
		return fmt.Sprintf("実装がモデルと違います\n性質: %s\n操作列: %s\n誤り: %v", d.Property, strings.Join(d.Trace, " "), d.Err)
	}
	return fmt.Sprintf("実装がモデルと違います\n性質: %s\n操作列: %s\n応答: モデル %q、実装 %q\nモデル: %s\n実装:   %s",
		d.Property, strings.Join(d.Trace, " "), d.Reply, d.Got, d.Want, d.Saw)
}

// Replay は、操作列をモデルと実装の両方で進め、1 操作ごとに応答と状態を比べる。違えば *Diff を返す。
func (m Model[S]) Replay(sys System[S], ops []string) error {
	at := m.Init
	for n, op := range ops {
		steps := m.Next(at)
		i := slices.IndexFunc(steps, func(s Step[S]) bool { return s.Op == op })
		if i < 0 {
			return fmt.Errorf("操作 %q は、ここまでの操作列の後では選べません: %s", op, strings.Join(ops[:n], " "))
		}
		want := steps[i]
		reply, err := sys.Do(op)
		if err != nil {
			return &Diff{Trace: slices.Clone(ops[:n+1]), Err: err}
		}
		saw, err := sys.See(want.Next)
		if err != nil {
			return &Diff{Trace: slices.Clone(ops[:n+1]), Err: err}
		}
		if reply != want.Reply || saw != want.Next {
			got := want
			got.Reply, got.Next = reply, saw
			return &Diff{Trace: slices.Clone(ops[:n+1]), Property: m.Check(at, got), Reply: want.Reply, Got: reply, Want: fmt.Sprintf("%+v", want.Next), Saw: fmt.Sprintf("%+v", saw)}
		}
		at = want.Next
	}
	return nil
}
