package flow

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/internal/flow/runstate"
	"github.com/masanami/flywheel/internal/flow/workflow"
)

const qualityGatesPath = ".flywheel/quality-gates.yaml"

// loadQualityGates は実装を始める前に、ワークスペースの宣言を読み、対象 repo の設定を固定する。
// リポジトリ内の設定とは独立し、宣言なし・対象外のときは従来の処理に任せる。
func loadQualityGates(workspace, cwd string, wf *workflow.Workflow) (*runstate.QualityGateProfile, error) {
	usesGate := false
	for _, step := range wf.Steps {
		if step.Kind == "command" && (step.Run == "quality-gate" || step.Run == "promotion-gate") {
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
		return nil, nil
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
	// remote.origin.url は URL の書き換え前のリポジトリの識別に使う。認証情報は記録しない。
	cmd := exec.Command("git", "config", "--local", "--get", "remote.origin.url")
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
		return nil, fmt.Errorf("%s: cannot identify repository origin: %w", qualityGatesPath, err)
	}
	repo := repositoryKey(string(b))
	if repo == "" {
		return nil, fmt.Errorf("%s: cannot identify owner/name from origin", qualityGatesPath)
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
