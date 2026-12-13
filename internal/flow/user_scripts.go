package flow

// 利用者のスクリプト（ワークスペースの定義の kind: command のステップの run が指す、利用者が置いたスクリプト）。
//
// 置き場は指示文と同じ規則で、置き方で分ける。
//   - ファイルの形: 共有の <ws>/.flywheel/flows/scripts/<名前>.sh
//   - フォルダーの形: そのフォルダーの <名前>/scripts/<名前>.sh だけ（共有の置き場へは落ちない）
//
// run の名前は、システムのスクリプト・プラグインのスクリプト・その定義の置き場のスクリプトのうち、ちょうど 1 つに当たること。
// 定義が指すスクリプトと、そこから "$(dirname "$0")/<相対パス>.sh" の書き方で辿るスクリプトだけを、実行の写しの scripts/ へ
// 置き場からの相対パスのまま写す（指していないものは写さない）。システムの定義は、ワークスペースのスクリプトを見ない
// （写しを作らない）。実行には柵を掛けない（スクリプトの中の gh・git を包まない・中身の語を調べない）。

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// workspaceScriptsDir は、ワークスペースの定義が指す利用者のスクリプトの置き場の名前（共有の置き場と、フォルダーの形のフォルダーの中）。
const workspaceScriptsDir = "scripts"

// userScriptsProblems は、利用者のスクリプトの置き場 dir がシンボリックリンクか通常のディレクトリでない、またはその中に
// シンボリックリンクか通常のファイル・ディレクトリでないものがあれば、その誤りを返す（置き場の外を読まない。無ければ誤りではない）。
func userScriptsProblems(dir string) workflow.Problems {
	if ps := dirProblems(dir); len(ps) > 0 {
		return ps
	}
	if _, err := os.Lstat(dir); err != nil {
		return nil
	}
	var ps workflow.Problems
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			ps = append(ps, workflow.Problem{File: p, Msg: fmt.Sprintf("読めない: %v", err)})
			return nil
		}
		switch {
		case p == dir || e.IsDir() && e.Type()&fs.ModeSymlink == 0:
		case e.Type()&fs.ModeSymlink != 0:
			ps = append(ps, workflow.Problem{File: p, Msg: msgSymlink})
		case !e.Type().IsRegular():
			ps = append(ps, workflow.Problem{File: p, Msg: "通常のファイルでない"})
		}
		return nil
	})
	return ps
}

// isRegularFile は p が（シンボリックリンクをたどって）通常のファイルか。ScriptPath と同じ見方。
func isRegularFile(p string) bool {
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// collectUserScripts は、定義 parsed の kind: command のステップの run が指す利用者のスクリプトと、そこから
// "$(dirname "$0")/<相対パス>.sh" の書き方で辿る置き場のスクリプトを、置き場 base から集める（写しの scripts/ の下の相対パス → 中身。
// キーは "scripts/<置き場からの相対パス>"）。名前の重なり（システム・プラグインのスクリプトと同じ名前・同じ相対パス）と、
// どこにも無い名前は誤りにする。builtinDir はシステムの定義のディレクトリ（その scripts/ がシステムのスクリプト）、
// pluginScriptsDir はプラグインのスクリプトの置き場。
func collectUserScripts(parsed *workflow.Workflow, base, layout, builtinDir, pluginScriptsDir string) (map[string][]byte, workflow.Problems) {
	found := map[string][]byte{}
	var problems workflow.Problems
	reported := map[string]bool{}
	problem := func(s *workflow.Step, key, format string, args ...any) {
		if reported[key] {
			return
		}
		reported[key] = true
		problems = append(problems, workflow.Problem{File: parsed.Path, Line: s.Line, Msg: fmt.Sprintf("steps.%s: ", s.ID) + fmt.Sprintf(format, args...)})
	}
	systemScript := func(rel string) string {
		return filepath.Join(builtinDir, workspaceScriptsDir, filepath.FromSlash(rel))
	}

	// take は置き場の rel（スラッシュ区切り）のスクリプトを集め、そこから辿るスクリプトも集める。置き場に無ければ何もしない。
	var take func(rel string, s *workflow.Step)
	take = func(rel string, s *workflow.Step) {
		key := workspaceScriptsDir + "/" + rel
		if _, done := found[key]; done {
			return
		}
		data, ok, p := readWorkspaceFile(base, filepath.FromSlash(rel))
		if p != nil {
			if !reported[p.File] {
				reported[p.File] = true
				problems = append(problems, *p)
			}
			return
		}
		if !ok {
			return
		}
		if sys := systemScript(rel); isRegularFile(sys) {
			problem(s, key, "利用者のスクリプト %s は、システムのスクリプト %s と同じ相対パス（%s）。どちらが走るかが分からないので使えない。利用者のスクリプトを別の名前で置き、そこから辿る書き方を直す",
				filepath.Join(base, filepath.FromSlash(rel)), sys, key)
			return
		}
		found[key] = data
		// 辿る先は、版のハッシュ（definitionFiles）と同じ基準で解決する（siblingScriptRefs）。scripts/ の外を指す書き方は、
		// 実行の時に写しの外を読むので、検査の誤りにする（置き場の外は読まない）。
		for _, target := range siblingScriptRefs(key, data) {
			next, inside := strings.CutPrefix(target, workspaceScriptsDir+"/")
			if !inside {
				problem(s, "outside:"+key+":"+target, "利用者のスクリプト %s が \"$(dirname \"$0\")/…\" で指す %s は scripts/ の外。置き場の scripts/ の下のスクリプトだけを辿れる",
					filepath.Join(base, filepath.FromSlash(rel)), target)
				continue
			}
			take(next, s)
		}
	}

	for _, s := range parsed.Steps {
		if s.Kind != "command" || s.Run == "" {
			continue
		}
		rel := s.Run + ".sh"
		user := filepath.Join(base, rel)
		system, plugin := systemScript(rel), ""
		if pluginScriptsDir != "" {
			plugin = filepath.Join(pluginScriptsDir, rel)
		}
		inUser := isRegularFile(user)
		switch {
		case inUser && isRegularFile(plugin):
			problem(s, workspaceScriptsDir+"/"+rel, "run %q は、利用者のスクリプト %s とプラグインのスクリプト %s の両方にある。どちらが走るかが分からないので使えない。利用者のスクリプトを別の名前で置き、定義の run を書き換える",
				s.Run, user, plugin)
			continue
		case !inUser && !isRegularFile(system) && !isRegularFile(plugin):
			where := "共有の置き場（.flywheel/flows/scripts/）"
			if layout == layoutFolder {
				where = "フォルダーの scripts/（フォルダーの形の定義は、共有の .flywheel/flows/scripts/ を使わない）"
			}
			problem(s, "missing:"+s.Run, "run %q が指すスクリプトが無い（%s・システムのスクリプト・プラグインのスクリプトのどこにも無い。置き場は %s）",
				s.Run, user, where)
			continue
		}
		take(rel, s)
	}
	return found, problems
}
