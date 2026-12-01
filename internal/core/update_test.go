package core_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/masanami/flywheel/internal/core"
	"github.com/masanami/flywheel/internal/core/coretest"
)

type testReleaseDownloader func(context.Context, string, string, string) error

func (f testReleaseDownloader) DownloadRelease(ctx context.Context, tag, asset, dir string) error {
	return f(ctx, tag, asset, dir)
}

func TestStageReleaseBinary(t *testing.T) {
	t.Parallel()
	release := core.ReleaseInfo{Tag: "v1.2.3", Commit: "0123456789abcdef0123456789abcdef01234567"}
	valid := coretest.ReleaseBinaryFixture(t, "darwin", "arm64", release.Commit, false)
	wrongCPU := coretest.ReleaseBinaryFixture(t, "darwin", "amd64", release.Commit, false)
	wrongOS := coretest.ReleaseBinaryFixture(t, "linux", "arm64", release.Commit, false)
	linuxAMD64 := coretest.ReleaseBinaryFixture(t, "linux", "amd64", release.Commit, false)
	dirty := coretest.ReleaseBinaryFixture(t, "darwin", "arm64", release.Commit, true)
	for _, tc := range []struct {
		name                                                     string
		wrongDigest, race, symlink, absent, failure, wrongCommit bool
		fixture, targetOS, targetArch                            string
		plain, invalidIdentity                                   bool
	}{
		{name: "valid darwin arm64"},
		{name: "valid darwin amd64", fixture: wrongCPU, targetOS: "darwin", targetArch: "amd64"},
		{name: "valid linux arm64", fixture: wrongOS, targetOS: "linux", targetArch: "arm64"},
		{name: "valid linux amd64", fixture: linuxAMD64, targetOS: "linux", targetArch: "amd64"},
		{name: "wrong digest", wrongDigest: true},
		{name: "concurrent installation", race: true},
		{name: "symlink asset", symlink: true},
		{name: "missing checksum", absent: true},
		{name: "download failure", failure: true},
		{name: "wrong commit", wrongCommit: true},
		{name: "wrong CPU", fixture: wrongCPU, invalidIdentity: true},
		{name: "wrong OS", fixture: wrongOS, invalidIdentity: true},
		{name: "dirty build", fixture: dirty, invalidIdentity: true},
		{name: "non-executable content with valid checksum", plain: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			goos, goarch := tc.targetOS, tc.targetArch
			if goos == "" {
				goos, goarch = "darwin", "arm64"
			}
			requested := release
			if tc.wrongCommit {
				requested.Commit = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			}
			fixture := valid
			if tc.fixture != "" {
				fixture = tc.fixture
			}
			payload, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatal(err)
			}
			if tc.plain {
				payload = []byte("test binary")
			}
			dir := t.TempDir()
			dest := filepath.Join(dir, "flywheel")
			source := testReleaseDownloader(func(_ context.Context, tag, asset, stage string) error {
				if tag != release.Tag || asset != "flywheel-"+goos+"-"+goarch {
					t.Fatalf("unexpected download: %s %s", tag, asset)
				}
				if tc.failure {
					return fmt.Errorf("network failure")
				}
				if tc.race {
					if err := os.WriteFile(dest, []byte("existing"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if tc.symlink {
					if err := os.Symlink(dest, filepath.Join(stage, asset)); err != nil {
						t.Fatal(err)
					}
				} else if err := os.WriteFile(filepath.Join(stage, asset), payload, 0o600); err != nil {
					t.Fatal(err)
				}
				if tc.absent {
					return nil
				}
				hash := sha256.Sum256(payload)
				if tc.wrongDigest {
					hash[0] ^= 0xff
				}
				return os.WriteFile(filepath.Join(stage, asset+".sha256"), []byte(fmt.Sprintf("%x\n", hash)), 0o600)
			})
			got, err := core.StageReleaseBinary(context.Background(), source, requested, goos, goarch, dir)
			wantErr := tc.wrongDigest || tc.race || tc.symlink || tc.absent || tc.failure || tc.wrongCommit || tc.invalidIdentity || tc.plain
			if tc.failure && !errors.Is(err, core.ErrReleaseFetchFailed) {
				t.Fatalf("download error classification: %v", err)
			}
			if (err != nil) != wantErr {
				t.Fatalf("path=%q err=%v", got, err)
			}
			switch {
			case tc.race:
				b, e := os.ReadFile(dest)
				if e != nil || string(b) != "existing" {
					t.Fatalf("existing binary changed: %q %v", b, e)
				}
			case wantErr:
				if _, e := os.Lstat(dest); !os.IsNotExist(e) {
					t.Fatalf("failed staging left a binary: %v", e)
				}
			default:
				b, e := os.ReadFile(got)
				if e != nil || string(b) != string(payload) || got != dest {
					t.Fatalf("unexpected destination: %q %q %v", got, b, e)
				}
				st, e := os.Stat(got)
				if e != nil || st.Mode().Perm() != 0o755 {
					t.Fatalf("not executable: %v %v", st, e)
				}
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) > 1 || (len(entries) == 1 && entries[0].Name() != "flywheel") {
				t.Fatalf("staging contents: %v %v", entries, err)
			}
		})
	}
}

func TestStageReleaseRefusesBeforeDownload(t *testing.T) {
	t.Parallel()
	release := core.ReleaseInfo{Tag: "v1.2.3", Commit: "0123456789abcdef0123456789abcdef01234567"}
	source := testReleaseDownloader(func(context.Context, string, string, string) error { t.Fatal("unexpected download"); return nil })
	dir := t.TempDir()
	if err := os.Symlink("missing", filepath.Join(dir, "flywheel")); err != nil {
		t.Fatal(err)
	}
	if _, err := core.StageReleaseBinary(context.Background(), source, release, "linux", "amd64", dir); err == nil {
		t.Fatal("accepted existing symlink")
	}
	if _, err := core.StageReleaseBinary(context.Background(), source, release, "windows", "amd64", dir); err == nil {
		t.Fatal("accepted unsupported OS")
	}
	release.Draft = true
	if _, err := core.StageReleaseBinary(context.Background(), source, release, "linux", "amd64", dir); err == nil {
		t.Fatal("accepted draft")
	}
}
