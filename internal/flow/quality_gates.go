package flow

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/internal/flow/engine"
	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

const qualityGatesPath = ".flywheel/quality-gates.yaml"

// loadQualityGates は実装を始める前に、ワークスペースの宣言を読み、対象 repo の設定を固定する。
// リポジトリ内の設定とは独立し、宣言なし・対象外のときは従来の処理に任せる。
func loadQualityGates(workspace, cwd string, wf *workflow.Workflow) (*runstate.QualityGateProfile, error) {
	usesGate := false
	for _, step := range wf.Steps {
		if step.Kind == "command" && runsQualityGateScript(step.Run) {
			usesGate = true
			break
		}
	}
	if !usesGate {
		return nil, nil
	}
	path := filepath.Join(workspace, qualityGatesPath)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		// A dangling link is an explicitly configured but unreadable file,
		// not permission to fall back to a different gate.
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", qualityGatesPath, err)
	}
	gates, hash, err := workflow.ParseQualityGates(data)
	if err != nil {
		return nil, fmt.Errorf("invalid %s: %w", qualityGatesPath, err)
	}
	if len(gates) == 0 {
		return nil, nil
	}
	// origin の fetch が使う最初の URL を選ぶ（複数 URL の最後を返す --get は使わない）。
	// include も含めた設定を読む。insteadOf 展開前の owner/name を使い、認証情報は記録しない。
	cmd := exec.Command("git", "config", "--includes", "--null", "--get-all", "remote.origin.url")
	cmd.Dir = cwd
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch key {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE":
			continue
		}
		cmd.Env = append(cmd.Env, v)
	}
	b, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return nil, nil // origin がない場合は既存フローの判断に任せる
		}
		return nil, fmt.Errorf("%s: cannot identify repository origin: %w", qualityGatesPath, err)
	}
	first, _, _ := strings.Cut(string(b), "\x00")
	repo := repositoryKey(first)
	if repo == "" {
		// ローカル bare repo など owner/name を持たない origin も従来方式で扱える。
		return nil, nil
	}
	selected, ok := gates[repo]
	if !ok {
		return nil, nil
	}
	return &runstate.QualityGateProfile{Repository: repo, Path: qualityGatesPath, SHA256: hash,
		Quality: resolveGatePaths(selected.Quality, workspace), Promotion: resolveGatePaths(selected.Promotion, workspace)}, nil
}

// repositoryKey は core のリポジトリ宣言と同じ owner/name を URL から得る。
func repositoryKey(raw string) string {
	s := strings.TrimSpace(raw)
	var path string
	if i := strings.Index(s, "://"); i >= 0 {
		rest := s[i+3:]
		slash := strings.Index(rest, "/")
		if slash < 0 {
			return ""
		}
		path = rest[slash+1:]
	} else {
		colon := strings.Index(s, ":")
		if colon < 0 || strings.Contains(s[:colon], "/") {
			return ""
		}
		path = s[colon+1:]
	}
	parts := strings.Split(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	return strings.ToLower(parts[0] + "/" + parts[1])
}

// resolveGatePaths はワークスペース側で管理する Makefile 等を、作業ツリーの cwd からも
// 指せるようにする。引数の先頭の ${workspace}/ だけを置き換え、シェル展開はしない。
func resolveGatePaths(commands [][]string, workspace string) [][]string {
	out := make([][]string, len(commands))
	for i, command := range commands {
		out[i] = make([]string, len(command))
		for j, arg := range command {
			if path, ok := strings.CutPrefix(arg, "${workspace}/"); ok {
				arg = filepath.Join(workspace, path)
			}
			out[i][j] = arg
		}
	}
	return out
}

// runsQualityGateScript は、command のステップの run が、ワークスペースの品質検査（HARNESS_WORKSPACE_QUALITY_GATE）を読むシステムの
// スクリプトか。quality-gate・promotion-gate（過去の標準と reflect）と、プラグインに頼らない repo-quality-gate（ticket-v2）。
// internal/flow/engine の同名の規則（QualityGateScripts）と同じ集合を使う。
func runsQualityGateScript(run string) bool { return engine.RunsQualityGateScript(run) }
