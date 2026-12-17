package core

// このファイルは、ベンチマークで回すフローの定義の確かめと、始めた時点の定義の写しを持つ
// （docs/features/benchmark.md「回すフロー」）。
//
// 定義の探し方・検査・ハッシュは `flywheel flow check`（flow start と同じ探し方）の結果をそのまま使い、core は定義を読まない。
// 写しは評価の場所の .flywheel/ の下に、ワークスペースと同じ形で置く。回す側は評価の場所を --workspace にしてフローを始めるので、
// 後でワークスペースの定義を書き換えても、回る定義は変わらない。

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// BenchmarkFlowChecker はフローの定義の確かめ（`flow check --json <名前>`）を起動する口（ContractClient の CheckFlow と同じ）。
type BenchmarkFlowChecker interface {
	CheckFlow(ctx context.Context, in ContractLaunchInput) (FlowCheckOutput, error)
}

// benchmarkDirName は評価の場所を置くディレクトリ（.flywheel/ の下）。
const benchmarkDirName = "benchmark"

// benchmarkFlowInputs は、タスクを実装するフローが宣言している入力。すべて宣言している定義だけを選べる。
var benchmarkFlowInputs = []string{"task_file", "task_id", "worktree"}

// benchmarkFlowName はフローの名前の形（定義のファイル名になるので、パスの区切りを許さない）。
var benchmarkFlowName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func validateBenchmarkFlowNames(flows []string) error {
	if len(flows) == 0 {
		return fmt.Errorf("%w: choose at least 1 flow", ErrValidation)
	}
	seen := map[string]bool{}
	for _, name := range flows {
		if !benchmarkFlowName.MatchString(name) {
			return fmt.Errorf("%w: %q is not a flow name", ErrValidation, name)
		}
		if seen[name] {
			return fmt.Errorf("%w: the flow %q is chosen twice", ErrValidation, name)
		}
		seen[name] = true
	}
	return nil
}

// BenchmarkWorkspace は実行 id の評価の場所（.flywheel/benchmark/<識別>）の絶対パスを返す。
func (s *Store) BenchmarkWorkspace(id string) (string, error) {
	n, ok := parseBenchmarkRunID(id)
	if !ok {
		return "", fmt.Errorf("%w: benchmark run %q", ErrNotFound, id)
	}
	return s.benchmarkPlace(n), nil
}

func (s *Store) benchmarkPlace(runID int64) string {
	return filepath.Join(s.workspace, flywheelDirName, benchmarkDirName, formatBenchmarkRunID(runID))
}

// benchmarkSnapshot は、実行の行を作る前の定義の写し。
type benchmarkSnapshot struct {
	dir         string // 写しを置いた一時の場所（移した後は空）
	definitions map[string]FlowCheckDefinition
}

// discard は移していない写しを消す。
func (b *benchmarkSnapshot) discard() {
	if b.dir != "" {
		_ = os.RemoveAll(b.dir)
	}
}

// moveTo は写しを評価の場所 dst へ移す。dst は新しい実行の場所なので、既にあるものは行の無い残り物で、
// 消さずに名前を変えて退ける。
func (b *benchmarkSnapshot) moveTo(dst string, now time.Time) error {
	if _, err := os.Lstat(dst); err == nil {
		if err := os.Rename(dst, fmt.Sprintf("%s.stale-%d", dst, now.UnixNano())); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(b.dir, dst); err != nil {
		return err
	}
	b.dir = ""
	return nil
}

// snapshotBenchmarkFlows は flows の定義をワークスペースで確かめ、一時の場所へ写して、写しの定義をもう 1 度確かめる。
// 返す定義（出どころとハッシュ）は写しのもの。1 つでも選べなければ、写しを残さずに ErrValidation。
func (s *Store) snapshotBenchmarkFlows(ctx context.Context, checker BenchmarkFlowChecker, flows []string) (*benchmarkSnapshot, error) {
	if checker == nil {
		return nil, fmt.Errorf("%w: the flow check is not available", ErrValidation)
	}
	checked := map[string]FlowCheckDefinition{}
	var rejected []string
	for _, name := range flows {
		v := s.checkFlowDefinitionIn(ctx, checker, s.workspace, 0, name, "")
		switch {
		case v.Unavailable:
			rejected = append(rejected, fmt.Sprintf("the flow %q could not be checked: %s", name, v.Error))
		case !v.OK:
			lines := []string{fmt.Sprintf("the definition of the flow %q does not pass the check", name)}
			for _, p := range v.Definition.Problems {
				lines = append(lines, "  "+formatFlowCheckProblem(p))
			}
			rejected = append(rejected, strings.Join(lines, "\n"))
		default:
			if missing := missingBenchmarkInputs(v.Definition.Inputs); len(missing) > 0 {
				rejected = append(rejected, fmt.Sprintf("the flow %q is not a flow that implements a task: it does not declare the inputs %s",
					name, strings.Join(missing, ", ")))
				continue
			}
			checked[name] = *v.Definition
		}
	}
	if len(rejected) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrValidation, strings.Join(rejected, "\n"))
	}

	if err := ignoreBenchmarkDir(s.workspace); err != nil {
		return nil, err
	}
	parent := filepath.Join(s.workspace, flywheelDirName, benchmarkDirName)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, fmt.Errorf("%w: create %s: %w", ErrStoreError, parent, err)
	}
	dir, err := os.MkdirTemp(parent, ".new-")
	if err != nil {
		return nil, fmt.Errorf("%w: create a directory in %s: %w", ErrStoreError, parent, err)
	}
	snapshot := &benchmarkSnapshot{dir: dir, definitions: map[string]FlowCheckDefinition{}}
	if err := s.copyBenchmarkDefinitions(dir, flows, checked); err != nil {
		snapshot.discard()
		if errors.Is(err, ErrValidation) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: copy the flow definitions: %w", ErrStoreError, err)
	}
	for _, name := range flows {
		before := checked[name]
		v := s.checkFlowDefinitionIn(ctx, checker, dir, 0, name, "")
		if !v.OK || v.Definition.Source != before.Source || v.Definition.SHA256 != before.SHA256 {
			snapshot.discard()
			detail := v.Error
			if detail == "" {
				detail = "its source or hash differs from the checked one"
			}
			return nil, fmt.Errorf("%w: the copy of the flow %q does not match the checked definition (it may have changed during the check): %s",
				ErrValidation, name, detail)
		}
		snapshot.definitions[name] = *v.Definition
	}
	return snapshot, nil
}

func missingBenchmarkInputs(declared []string) []string {
	var missing []string
	for _, name := range benchmarkFlowInputs {
		if !slices.Contains(declared, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// ignoreBenchmarkDir は .flywheel/.gitignore に benchmark/ の行が無ければ足す。ファイルが無ければ作らない（flow/ と同じ）。
func ignoreBenchmarkDir(workspace string) error {
	path := filepath.Join(workspace, flywheelDirName, ".gitignore")
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	_, err := appendMissingGitignoreLines(path, []string{benchmarkDirName + "/"})
	return err
}

// copyBenchmarkDefinitions は dir/.flywheel/ へ、定義の解決に使うエージェントの宣言と、選んだワークスペースの定義の YAML と
// 指示文（flows/prompts/）を写す。システムの定義は写さない（ワークスペースに無い名前はシステムで動く）。
// 写す YAML は確かめが解決したファイル（Path）。ファイル名は選んだ名前と違うことがある（Codex のワークスペースの ticket は
// ticket-codex.yaml）。そのファイルが無ければ ErrValidation。
func (s *Store) copyBenchmarkDefinitions(dir string, flows []string, checked map[string]FlowCheckDefinition) error {
	from := filepath.Join(s.workspace, flywheelDirName)
	to := filepath.Join(dir, flywheelDirName)
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil { // MkdirTemp は 0700 で作る
		return err
	}
	if err := copyFileIfExists(agentFilePath(s.workspace), agentFilePath(dir)); err != nil {
		return err
	}
	usesWorkspace := false
	for _, name := range flows {
		d := checked[name]
		if d.Source != FlowDefinitionSourceWorkspace {
			continue
		}
		usesWorkspace = true
		if filepath.Ext(d.Path) != ".yaml" {
			return fmt.Errorf("%w: the flow check did not report the definition file of the flow %q", ErrValidation, name)
		}
		rel := filepath.Join("flows", filepath.Base(d.Path))
		src := filepath.Join(from, rel)
		if err := copyFile(src, filepath.Join(to, rel)); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: the definition file %s of the flow %q is not there (it may have changed during the check)", ErrValidation, src, name)
		} else if err != nil {
			return err
		}
	}
	if !usesWorkspace {
		return nil
	}
	prompts := filepath.Join(from, "flows", "prompts")
	return filepath.WalkDir(prompts, func(p string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == prompts {
			return nil
		}
		if err != nil {
			return err
		}
		// シンボリックリンクは写さない（定義が指していれば、確かめが先に断っている）。
		if !e.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		return copyFileIfExists(p, filepath.Join(to, rel))
	})
}

// copyFileIfExists は copyFile と同じだが、src が無ければ何もしない。
func copyFileIfExists(src, dst string) error {
	if err := copyFile(src, dst); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// copyFile は src を dst へ写す（親のディレクトリは作る）。
func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}
