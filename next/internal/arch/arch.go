// Package arch は依存の方向の軽い検査。import だけを読み、直接と間接の両方をたどる。
package arch

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Rule は、From から Deny のどれにも届いてはいけないという決まり。
type Rule struct {
	From string
	Deny []string
	Why  string
}

// Check は root 以下（モジュール名 module）を調べ、違反を経路と一緒に返す。
// 検査の対象が見つからないことも違反にする。名前を変えただけで検査が空になるのを防ぐ。
func Check(root, module string, rules []Rule) ([]string, error) {
	graph, err := imports(root, module)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for p, to := range graph {
		known[p] = true
		for _, d := range to {
			known[d] = true
		}
	}
	var out []string
	for _, r := range rules {
		if _, ok := graph[r.From]; !ok {
			out = append(out, fmt.Sprintf("検査の対象 %s がありません", r.From))
			continue
		}
		for _, d := range r.Deny {
			if strings.HasPrefix(d, "internal/") && !known[d] {
				out = append(out, fmt.Sprintf("禁止先 %s がありません", d))
			}
			if path := reach(graph, r.From, d); path != nil {
				out = append(out, fmt.Sprintf("%s: %s", strings.Join(path, " → "), r.Why))
			}
		}
	}
	return out, nil
}

// reach は from から target までの最短の経路。無ければ nil。
func reach(graph map[string][]string, from, target string) []string {
	seen := map[string]bool{from: true}
	queue := [][]string{{from}}
	for len(queue) > 0 {
		path := queue[0]
		queue = queue[1:]
		for _, next := range graph[path[len(path)-1]] {
			if seen[next] {
				continue
			}
			seen[next] = true
			p := append(slices.Clone(path), next)
			if next == target {
				return p
			}
			queue = append(queue, p)
		}
	}
	return nil
}

func imports(root, module string) (map[string][]string, error) {
	graph := map[string][]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "testdata") {
			return fs.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(p))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(rel)
		if graph[pkg] == nil {
			graph[pkg] = []string{}
		}
		for _, i := range f.Imports {
			name, err := strconv.Unquote(i.Path.Value)
			if err != nil {
				return err
			}
			name = strings.TrimPrefix(name, module+"/")
			if !slices.Contains(graph[pkg], name) {
				graph[pkg] = append(graph[pkg], name)
			}
		}
		return nil
	})
	return graph, err
}
