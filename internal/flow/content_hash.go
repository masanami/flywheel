package flow

// フローの版のハッシュ（content_sha256）。実行が使う定義の中身の全部（定義の YAML と、定義が指す指示文・出力の型・
// つなぎのスクリプト）から作る。出どころ（システム・ワークスペース）に依らず同じ作り方で、flywheel のバイナリの版は
// 入れない。定義のハッシュ（definitionHash・システムの YAML の sha256）は実行の開き直しの照合に使う別の値。

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/masanami/flywheel/internal/flow/workflow"
)

// contentFile はハッシュの材料の 1 ファイル。Path は定義のルートからのスラッシュ区切りの相対パス。
type contentFile struct {
	Path string
	Data []byte
}

// contentHash は版のハッシュ: 各ファイルを「パス NUL 中身のバイト長（10 進）NUL 中身」にし、パスの昇順（バイトの順）に
// 区切りなしで連結したバイト列の sha256（16 進の小文字）。
func contentHash(files []contentFile) string {
	sorted := slices.Clone(files)
	slices.SortFunc(sorted, func(a, b contentFile) int { return strings.Compare(a.Path, b.Path) })
	h := sha256.New()
	for _, f := range sorted {
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00", f.Path, len(f.Data))
		h.Write(f.Data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// reSiblingScript は、つなぎのスクリプトが隣のスクリプトを呼ぶ・読み込む書き方（"$(dirname "$0")/<相対パス>.sh"）。
// システムのスクリプトが別のスクリプトを使うときは、この書き方にする（ほかの書き方で指したファイルはハッシュに入らない）。
var reSiblingScript = regexp.MustCompile(`\$\(dirname "\$0"\)/([A-Za-z0-9_./-]+\.sh)`)

// definitionFiles は、読み込んで検査した定義 wf が使うファイルを、定義のルート（wf.Dir）から集める。
// プラグインのスクリプト（scriptsDir）とエージェントは定義のルートの外なので入れない。
func definitionFiles(wf *workflow.Workflow, scriptsDir string) ([]contentFile, error) {
	var files []contentFile
	seen := map[string]bool{}
	add := func(rel string) ([]byte, error) {
		if seen[rel] {
			return nil, nil
		}
		b, err := os.ReadFile(filepath.Join(wf.Dir, filepath.FromSlash(rel)))
		if err != nil {
			return nil, err
		}
		seen[rel] = true
		files = append(files, contentFile{Path: rel, Data: b})
		return b, nil
	}
	// addScript はスクリプトと、そこから呼ぶ・読み込むスクリプトを足す。
	var addScript func(rel string) error
	addScript = func(rel string) error {
		b, err := add(rel)
		if err != nil {
			return err
		}
		for _, m := range reSiblingScript.FindAllSubmatch(b, -1) {
			// 指す先が無い書き方（説明の中の例など）は、実行も読まないので入れない。
			if err := addScript(path.Join(path.Dir(rel), string(m[1]))); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	}

	if _, err := add(filepath.Base(wf.Path)); err != nil {
		return nil, err
	}
	for _, s := range wf.Steps {
		for _, ref := range []string{s.Prompt, s.Output} {
			if ref == "" {
				continue
			}
			if _, err := add(filepath.ToSlash(filepath.Clean(ref))); err != nil {
				return nil, err
			}
		}
		if s.Kind != "command" {
			continue
		}
		script, err := workflow.ScriptPath(wf.Dir, scriptsDir, s.Run)
		if err != nil {
			return nil, err
		}
		if script != filepath.Join(wf.Dir, "scripts", s.Run+".sh") {
			continue // プラグインのスクリプト
		}
		if err := addScript("scripts/" + s.Run + ".sh"); err != nil {
			return nil, err
		}
	}
	// @名前 が指して実行に使う定義（agent: が指すプラグインの定義は入れない）。
	for _, name := range mentionedAgents(wf) {
		data, ok := usedAgentDefinition(wf, name)
		if !ok {
			continue
		}
		rel := workspaceAgentsDir + "/" + name + ".md"
		if !seen[rel] {
			seen[rel] = true
			files = append(files, contentFile{Path: rel, Data: data})
		}
	}
	return files, nil
}

// definitionContentHash は定義 wf の版のハッシュ。
func definitionContentHash(wf *workflow.Workflow, scriptsDir string) (string, error) {
	files, err := definitionFiles(wf, scriptsDir)
	if err != nil {
		return "", fmt.Errorf("定義のファイルを読めない: %w", err)
	}
	return contentHash(files), nil
}
