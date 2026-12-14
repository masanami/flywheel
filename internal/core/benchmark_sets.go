package core

// このファイルは、バイナリに埋め込んだシステムの題材の組（docs/features/benchmark.md「題材の組」）を持つ。
// データは benchmarkdata/ にある: sets.json（組と題材の並び）・tasks/<題材の識別>/（欄と課題の文と判定の試験と
// 元のプロジェクトのライセンス）・LICENSE と NOTICE.md（配布元のライセンスと、課題の文を直したことの注記）。
// 題材のリポジトリの中身と参照の解答は持たない。

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
)

//go:embed benchmarkdata
var benchmarkData embed.FS

// BuiltinBenchmarkSets はシステムの題材の組（default・full）を引く口を返す。
func BuiltinBenchmarkSets() BenchmarkSetSource { return builtinBenchmarkSets{} }

type builtinBenchmarkSets struct{}

func (builtinBenchmarkSets) BenchmarkSet(name string) (BenchmarkSet, bool) {
	sets, err := loadBuiltinBenchmarkSets()
	if err != nil {
		return BenchmarkSet{}, false // 埋め込んだデータの誤り。試験で固定している
	}
	set, ok := sets[name]
	return set, ok
}

var loadBuiltinBenchmarkSets = sync.OnceValues(func() (map[string]BenchmarkSet, error) {
	var index struct {
		SourceURL    string `json:"source_url"`
		SourceCommit string `json:"source_commit"`
		Sets         []struct {
			Name    string   `json:"name"`
			Repeats int      `json:"repeats"`
			Tasks   []string `json:"tasks"`
		} `json:"sets"`
	}
	if err := readBenchmarkJSON("benchmarkdata/sets.json", &index); err != nil {
		return nil, err
	}
	out := map[string]BenchmarkSet{}
	for _, s := range index.Sets {
		set := BenchmarkSet{Name: s.Name, Repeats: s.Repeats, SourceURL: index.SourceURL, SourceCommit: index.SourceCommit}
		for _, id := range s.Tasks {
			c, err := loadBuiltinBenchmarkCase(id)
			if err != nil {
				return nil, fmt.Errorf("benchmark case %s: %w", id, err)
			}
			set.Cases = append(set.Cases, c)
		}
		version, err := benchmarkSetVersion(set)
		if err != nil {
			return nil, err
		}
		set.Version = version
		out[set.Name] = set
	}
	return out, nil
})

func readBenchmarkJSON(name string, v any) error {
	data, err := benchmarkData.ReadFile(name)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func loadBuiltinBenchmarkCase(id string) (BenchmarkCase, error) {
	dir := path.Join("benchmarkdata", "tasks", id)
	var t struct {
		ID           string `json:"id"`
		Language     string `json:"language"`
		RepoURL      string `json:"repo_url"`
		BaseCommit   string `json:"base_commit"`
		Image        string `json:"image"`
		ImageDigest  string `json:"image_digest"`
		Platform     string `json:"platform"`
		JudgeCommand string `json:"judge_command"`
		PassRule     string `json:"pass_rule"`
		TimeoutSec   int    `json:"timeout_sec"`
		Network      string `json:"network"`
		CPUs         int    `json:"cpus"`
		MemoryMB     int    `json:"memory_mb"`
	}
	if err := readBenchmarkJSON(path.Join(dir, "task.json"), &t); err != nil {
		return BenchmarkCase{}, err
	}
	if t.ID != id {
		return BenchmarkCase{}, fmt.Errorf("task.json is of %q", t.ID)
	}
	instruction, err := benchmarkData.ReadFile(path.Join(dir, "instruction.md"))
	if err != nil {
		return BenchmarkCase{}, err
	}
	license, err := benchmarkData.ReadFile(path.Join(dir, "UPSTREAM_LICENSE"))
	if err != nil {
		return BenchmarkCase{}, err
	}
	c := BenchmarkCase{
		ID: t.ID, Language: t.Language, Repo: t.RepoURL, BaseCommit: t.BaseCommit, Prompt: string(instruction),
		Image: t.Image, ImageDigest: t.ImageDigest, Platform: t.Platform, JudgeCommand: t.JudgeCommand, PassRule: t.PassRule,
		TimeoutSec: t.TimeoutSec, Network: t.Network, CPUs: t.CPUs, MemoryMB: t.MemoryMB, UpstreamLicense: string(license),
	}
	files, err := fs.ReadDir(benchmarkData, path.Join(dir, "tests"))
	if err != nil {
		return BenchmarkCase{}, err
	}
	for _, f := range files {
		content, err := benchmarkData.ReadFile(path.Join(dir, "tests", f.Name()))
		if err != nil {
			return BenchmarkCase{}, err
		}
		c.Tests = append(c.Tests, BenchmarkFile{Path: f.Name(), Content: content})
	}
	return c, nil
}

// benchmarkSetVersion は組の版を返す: 版を除く組の欄を、キーをバイト順に並べた JSON（字下げ・末尾の改行・HTML の文字の
// 置き換えなし）にしたバイト列の SHA-256 の、16 進の先頭 12 桁。回数は含めない。
func benchmarkSetVersion(set BenchmarkSet) (string, error) {
	tasks := []any{}
	for _, c := range set.Cases {
		files := map[string]any{}
		for _, f := range c.Tests {
			files[f.Path] = base64.StdEncoding.EncodeToString(f.Content)
		}
		tasks = append(tasks, map[string]any{
			"id": c.ID, "language": c.Language, "repo_url": c.Repo, "base_commit": c.BaseCommit, "instruction": c.Prompt,
			"image": c.Image, "image_digest": c.ImageDigest, "platform": c.Platform, "judge_files": files,
			"judge_command": c.JudgeCommand, "pass_rule": c.PassRule, "timeout_sec": c.TimeoutSec, "network": c.Network,
			"cpus": c.CPUs, "memory_mb": c.MemoryMB, "upstream_license": c.UpstreamLicense,
		})
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]any{
		"name": set.Name, "source_url": set.SourceURL, "source_commit": set.SourceCommit, "tasks": tasks,
	}); err != nil {
		return "", err
	}
	sum := sha256.Sum256(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:])[:12], nil
}

// BenchmarkSetSummary は題材の組の概要（画面の「実行する」の節が選ぶ組の一覧に出す）。
type BenchmarkSetSummary struct {
	Name    string
	Version string
	// Cases は題材の数、Repeats は 1 つの題材を 1 つのフローで回す回数。
	Cases   int
	Repeats int
}

// ListBuiltinBenchmarkSets は埋め込んだシステムの題材の組の概要を、名前の昇順で返す。ストアを使わず、何も書かない。
func ListBuiltinBenchmarkSets() ([]BenchmarkSetSummary, error) {
	sets, err := loadBuiltinBenchmarkSets()
	if err != nil {
		return nil, fmt.Errorf("%w: builtin benchmark sets: %w", ErrStoreError, err)
	}
	out := make([]BenchmarkSetSummary, 0, len(sets))
	for _, s := range sets {
		out = append(out, BenchmarkSetSummary{Name: s.Name, Version: s.Version, Cases: len(s.Cases), Repeats: s.Repeats})
	}
	slices.SortFunc(out, func(a, b BenchmarkSetSummary) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}
