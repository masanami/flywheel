package engine

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/masanami/flywheel/internal/flow/runstate"
)

// The Codex spec-draft steps are read-only. Only the runtime may write the
// document, at the caller's fixed draft_file, after validating the response.
// Other drafts, the brief and the target repository are never write targets.
func isSpecDraftCodex(name string) bool { return name == "spec-draft-codex" }

// spec-draft（Claude が主）の Codex のステップ（2 人目の批評）も読み取り専用で起動する。
// 下書きの版の照合と保存は spec-draft-codex だけで、こちらは行わない（批評は下書きを書き換えない）。
func isSpecDraftClaude(name string) bool { return name == "spec-draft" }

type draftSnapshot struct {
	root        *os.Root
	name        string
	info        os.FileInfo
	data        []byte
	base        *draftSnapshot
	savedSHA256 string
}

func snapshotDraft(dir string, rawName json.RawMessage) (*draftSnapshot, error) {
	var name string
	if err := json.Unmarshal(rawName, &name); err != nil || name == "" || filepath.Base(name) != name || filepath.Ext(name) != ".md" || name == ".md" {
		return nil, errors.New("draft_file must be a Markdown file name in the working directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	d := &draftSnapshot{root: root, name: name}
	d.info, d.data, err = d.read()
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return d, nil
}

// Always snapshot the original specification, even if a draft already
// exists. Its version must stay fixed across all reviews and corrections.
// Only a new draft uses these bytes as the source of passage edits.
func (d *draftSnapshot) snapshotBase(rawRepoDir, rawBasePath json.RawMessage) error {
	if len(rawBasePath) == 0 {
		return nil
	}
	var repoDir, basePath string
	if err := json.Unmarshal(rawBasePath, &basePath); err != nil {
		return err
	}
	if basePath == "" {
		return nil
	}
	if !filepath.IsLocal(basePath) {
		return errors.New("base_path must identify a file within repo_dir")
	}
	if err := json.Unmarshal(rawRepoDir, &repoDir); err != nil || repoDir == "" {
		return errors.New("repo_dir is missing")
	}
	root, err := os.OpenRoot(repoDir)
	if err != nil {
		return err
	}
	base := &draftSnapshot{root: root, name: basePath}
	base.info, base.data, err = base.read()
	if err != nil || base.info == nil {
		_ = root.Close()
		return errors.Join(errors.New("cannot read the original specification"), err)
	}
	d.base = base
	return nil
}

func (d *draftSnapshot) close() {
	_ = d.root.Close()
	if d.base != nil {
		d.base.close()
	}
}

// The core accepts specification documents up to 2 MiB.
const maxDraftBytes = 2 << 20

func (d *draftSnapshot) read() (os.FileInfo, []byte, error) {
	info, err := d.root.Lstat(d.name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("draft_file is not a regular file")
	}
	f, err := d.root.Open(d.name)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, nil, errors.New("draft source changed while reading")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxDraftBytes+1))
	if len(b) > maxDraftBytes {
		return nil, nil, errors.New("specification exceeds the document size limit")
	}
	return info, b, err
}

func (d *draftSnapshot) unchanged() error {
	info, data, err := d.read()
	if err != nil {
		return err
	}
	if (d.info == nil) != (info == nil) || (info != nil && (!os.SameFile(d.info, info) || d.info.Mode() != info.Mode() || !d.info.ModTime().Equal(info.ModTime()))) || !bytes.Equal(d.data, data) {
		return errors.New("draft_file changed while Codex was working; refusing to overwrite")
	}
	if d.base != nil {
		return d.base.unchanged()
	}
	return nil
}

func (d *draftSnapshot) save(output json.RawMessage) error {
	var v struct {
		Markdown string `json:"draft_markdown"`
		Edits    []struct {
			Before string `json:"before"`
			After  string `json:"after"`
		} `json:"edits"`
	}
	if err := json.Unmarshal(output, &v); err != nil {
		return err
	}
	content := v.Markdown
	source := d
	if d.info == nil && d.base != nil {
		source = d.base
	}
	if source.info != nil {
		if v.Markdown != "" {
			return errors.New("codex must preserve the existing specification using exact passage edits")
		}
		content = string(source.data)
		for _, edit := range v.Edits {
			first := strings.Index(content, edit.Before)
			if edit.Before == "" || first < 0 || first != strings.LastIndex(content, edit.Before) {
				return errors.New("draft edit does not match exactly one passage; refusing partial changes")
			}
			if len(content)-len(edit.Before)+len(edit.After) > maxDraftBytes {
				return errors.New("draft exceeds the document size limit")
			}
			content = strings.Replace(content, edit.Before, edit.After, 1)
		}
	} else if len(v.Edits) > 0 {
		return errors.New("codex must return the full Markdown for a new specification")
	}
	if strings.TrimSpace(content) == "" || len(content) > maxDraftBytes {
		return errors.New("codex returned an empty or oversized draft")
	}
	if err := d.unchanged(); err != nil {
		return err
	}
	// Write to a new regular file, then atomically replace the named draft.
	// Do not truncate an existing file (or a hard link to another document).
	var suffix [12]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := ".draft-" + hex.EncodeToString(suffix[:])
	mode := os.FileMode(0o644)
	if d.info != nil {
		mode = d.info.Mode().Perm()
	}
	f, err := d.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() { _ = d.root.Remove(tmp) }()
	_, writeErr := f.WriteString(content)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if err := d.unchanged(); err != nil {
		return err
	}
	if err := d.root.Rename(tmp, d.name); err != nil {
		return fmt.Errorf("replace draft_file: %w", err)
	}
	d.savedSHA256 = draftSHA256([]byte(content))
	return nil
}

func draftSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// version is computed solely by the runtime, never by the model. A saved
// draft is identified by the bytes we actually wrote, not by a later read
// which might have observed someone else's edits.
func (d *draftSnapshot) version() runstate.SpecDraftVersion {
	v := runstate.SpecDraftVersion{DraftSHA256: d.savedSHA256}
	if d.info != nil && v.DraftSHA256 == "" {
		v.DraftSHA256 = draftSHA256(d.data)
	}
	if d.base != nil {
		v.BaseSHA256 = draftSHA256(d.base.data)
	}
	return v
}
