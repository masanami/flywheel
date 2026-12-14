package flow

import (
	"embed"
	"io/fs"
	"maps"
	"path/filepath"
	"testing/fstest"

	"github.com/masanami/flywheel/internal/flow/assets"
)

// 引退したシステムのフロー（ticket・ticket-light と Codex 主体の 4 本。flywheel#1867）は、本物の資材から消えた。この包の試験の多くは、
// 始める・待つ・再開する・入れるといったフローの仕組みを、ticket の並び（偽の claude の応答の順）を題材にして確かめている。
// 仕組みの試験を残すため、試験の間だけ、消す直前の定義と専用の指示文（testdata/retired）を資材に重ね、古い名前の読み替えから
// ticket・ticket-light を外す。読み替えそのものと、本物の資材に無いことは、名前を変えた試験（names_test.go）が
// realAssetsFS と realRenamedBuiltins で確かめる。

//go:embed testdata/retired/workflows
var retiredFiles embed.FS

var (
	// realAssetsFS は重ねる前の本物の資材。
	realAssetsFS = assets.FS
	// realRenamedBuiltins は外す前の本物の読み替えの表。
	realRenamedBuiltins = maps.Clone(renamedBuiltins)
)

// retiredFixtureNames は、試験の間だけ資材に重ねる引退したフロー。
var retiredFixtureNames = []string{"ticket", "ticket-light", "ticket-codex", "ticket-codex-claude-review", "ticket-light-codex", "ticket-light-codex-claude-review"}

// useRetiredFixture は資材に引退したフローを重ね、その名前を読み替えから外す（TestMain が、試験のプロセスと切り離した runner の両方で呼ぶ）。
func useRetiredFixture() {
	m := fstest.MapFS{}
	add := func(src fs.FS, strip string) {
		_ = fs.WalkDir(src, ".", func(p string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return err
			}
			data, err := fs.ReadFile(src, p)
			if err != nil {
				return err
			}
			name := p
			if strip != "" {
				name = p[len(strip):]
			}
			m[name] = &fstest.MapFile{Data: data, Mode: 0o444}
			return nil
		})
	}
	add(realAssetsFS, "")
	add(retiredFiles, "testdata/retired/")
	assets.FS = m
	for _, n := range retiredFixtureNames {
		delete(renamedBuiltins, n)
	}
}

// builtinYAMLPath は、試験の資材のシステムの定義 id のファイルのパス（引退したフローは testdata/retired の写し）。
func builtinYAMLPath(id string) string {
	for _, n := range retiredFixtureNames {
		if n == id {
			return filepath.Join("testdata", "retired", "workflows", id+".yaml")
		}
	}
	return filepath.Join("assets", "files", "workflows", id+".yaml")
}
