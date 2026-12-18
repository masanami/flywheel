package core

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// docs/features/m5-tom-migration-and-switchover.md「控えから戻す」: 圧縮したままの控えを ImportFromFile が読む。

func gzipBytes(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// AC-6f39b2da: 圧縮した控えから、バイト単位で同じ書き出しと次の課題の ID に戻る。
func TestImportFromFile_Gzip_RoundTripIsByteIdenticalAndKeepsNumbering(t *testing.T) {
	t.Parallel()
	src, _ := filledStore(t)
	exported := mustExport(t, src)
	dst, _ := newWorkspaceStore(t)
	path := writeTemp(t, "export-1.json.gz", gzipBytes(t, exported))
	res, err := dst.ImportFromFile(context.Background(), path)
	if err != nil {
		t.Fatalf("ImportFromFile: %v", err)
	}
	if res.Path != path || res.SchemaVersion == 0 {
		t.Errorf("result = %+v", res)
	}
	if again := mustExport(t, dst); !bytes.Equal(exported, again) {
		t.Error("export after import differs")
	}
	a, err := src.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "next"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := dst.CreateChallenge(context.Background(), ChannelCLI, CreateInput{Title: "next"})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != b.ID {
		t.Errorf("next challenge ID = %s, original gives %s", b.ID, a.ID)
	}
}

// 拡張子が .json でも、中身が gzip なら読める。圧縮していない書き出しは今までどおり読める。
func TestImportFromFile_GzipNamedJSONAndPlainBothRead(t *testing.T) {
	t.Parallel()
	src, _ := filledStore(t)
	exported := mustExport(t, src)
	for name, data := range map[string][]byte{"zipped.json": gzipBytes(t, exported), "plain.json.gz": exported} {
		dst, _ := newWorkspaceStore(t)
		if _, err := dst.ImportFromFile(context.Background(), writeTemp(t, name, data)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(mustExport(t, dst), exported) {
			t.Errorf("%s: export after import differs", name)
		}
	}
}

// AC-e3a2cb3e: 壊れた控え（途中で切れた・印だけ・展開した中身が JSON でない・末尾の検査が合わない）は
// 何も書かず validation_failed。
func TestImportFromFile_BrokenGzip_IsRejectedAndLeavesNoRows(t *testing.T) {
	t.Parallel()
	src, _ := filledStore(t)
	zipped := gzipBytes(t, mustExport(t, src))
	badCRC := append([]byte(nil), zipped...)
	badCRC[len(badCRC)-8] ^= 0xff // チェックサムの先頭の 1 バイト
	cases := map[string][]byte{
		"truncated":   zipped[:len(zipped)/2],
		"no-trailer":  zipped[:len(zipped)-8],
		"magic-only":  {0x1f, 0x8b},
		"not-json":    gzipBytes(t, []byte("this is not json")),
		"bad-crc":     badCRC,
		"empty-inner": gzipBytes(t, nil),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dst, dir := newWorkspaceStore(t)
			before := dumpAll(t, dir)
			_, err := dst.ImportFromFile(context.Background(), writeTemp(t, "broken.json.gz", data))
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("ImportFromFile = %v, want ErrValidation", err)
			}
			if after := dumpAll(t, dir); after != before {
				t.Error("a rejected import changed the store")
			}
		})
	}
}

// 行のあるストア・読める範囲の外の版は、圧縮した形でも validation_failed。読める範囲の中の古い版は読める。
func TestImportFromFile_Gzip_RowsAndSchemaVersionRules(t *testing.T) {
	t.Parallel()
	src, _ := filledStore(t)
	exported := mustExport(t, src)

	t.Run("store-with-rows", func(t *testing.T) {
		t.Parallel()
		other, _ := filledStore(t)
		_, err := other.ImportFromFile(context.Background(), writeTemp(t, "a.json.gz", gzipBytes(t, exported)))
		if !errors.Is(err, ErrValidation) {
			t.Errorf("import into a store with rows = %v, want ErrValidation", err)
		}
	})
	t.Run("out-of-range-version", func(t *testing.T) {
		t.Parallel()
		doc := replaceJSON(t, exported, func(d map[string]any) { d["schema_version"] = json.Number("11") })
		dst, dir := newWorkspaceStore(t)
		before := dumpAll(t, dir)
		_, err := dst.ImportFromFile(context.Background(), writeTemp(t, "a.json.gz", gzipBytes(t, doc)))
		if !errors.Is(err, ErrValidation) {
			t.Errorf("out-of-range version = %v, want ErrValidation", err)
		}
		if dumpAll(t, dir) != before {
			t.Error("a rejected import changed the store")
		}
	})
	t.Run("legacy-version-in-range", func(t *testing.T) {
		t.Parallel()
		doc := replaceJSON(t, exported, func(d map[string]any) {
			for _, row := range d["tables"].(map[string]any)["benchmark_trial"].([]any) {
				delete(row.(map[string]any), "docker_architecture")
				delete(row.(map[string]any), "docker_mem_total")
			}
			d["schema_version"] = json.Number("68")
		})
		plain, _ := newWorkspaceStore(t)
		zipped, _ := newWorkspaceStore(t)
		pv, err := plain.ImportFromFile(context.Background(), writeTemp(t, "a.json", doc))
		if err != nil {
			t.Fatalf("plain: %v", err)
		}
		zv, err := zipped.ImportFromFile(context.Background(), writeTemp(t, "a.json.gz", gzipBytes(t, doc)))
		if err != nil {
			t.Fatalf("gzip: %v", err)
		}
		if pv.SchemaVersion != 68 || zv.SchemaVersion != 68 {
			t.Errorf("versions = %d, %d, want 68", pv.SchemaVersion, zv.SchemaVersion)
		}
	})
}
