package core

import (
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ReleaseInfo identifies a published, stable binary release and its source commit.
type ReleaseInfo struct {
	Tag        string
	Commit     string
	Draft      bool
	Prerelease bool
}

var releaseTagPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)
var releaseCommitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
var releaseDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidReleaseTag accepts the stable release format used by the release workflow.
func ValidReleaseTag(tag string) bool { return releaseTagPattern.MatchString(tag) }

// Validate rejects releases outside the stable distribution contract.
func (r ReleaseInfo) Validate(requested string) error {
	if !ValidReleaseTag(r.Tag) || (requested != "" && requested != r.Tag) {
		return fmt.Errorf("release tag does not match: %q", r.Tag)
	}
	if !releaseCommitPattern.MatchString(r.Commit) || r.Draft || r.Prerelease {
		return fmt.Errorf("release must be published, stable, and pinned to a commit")
	}
	return nil
}

// ReleaseAsset names the binary and its checksum. Unsupported platforms cannot
// silently receive an incompatible binary.
func ReleaseAsset(goos, goarch string) (string, error) {
	if (goos != "darwin" && goos != "linux") || (goarch != "arm64" && goarch != "amd64") {
		return "", fmt.Errorf("unsupported platform: %s/%s", goos, goarch)
	}
	return "flywheel-" + goos + "-" + goarch, nil
}

// ErrReleaseFetchFailed distinguishes upstream download failure from local validation or I/O.
var ErrReleaseFetchFailed = errors.New("release download failed")

// ReleaseDownloader downloads exactly the requested asset and its checksum to dir.
type ReleaseDownloader interface {
	DownloadRelease(ctx context.Context, tag, asset, dir string) error
}

// StageReleaseBinary verifies a release binary and places it in a separate
// directory. It never replaces an existing binary or opens a workspace store.
// Updating an installed binary and its registered fleet is a separate operation.
func StageReleaseBinary(ctx context.Context, source ReleaseDownloader, release ReleaseInfo, goos, goarch, dir string) (string, error) {
	if err := release.Validate(""); err != nil {
		return "", err
	}
	asset, err := ReleaseAsset(goos, goarch)
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", fmt.Errorf("empty destination directory")
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(dir, "flywheel")
	if _, err := os.Lstat(dest); err == nil {
		return "", fmt.Errorf("destination already exists: %s", dest)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	stage, err := os.MkdirTemp(dir, ".flywheel-release-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	if err := source.DownloadRelease(ctx, release.Tag, asset, stage); err != nil {
		return "", fmt.Errorf("%w: %w", ErrReleaseFetchFailed, err)
	}
	binary := filepath.Join(stage, asset)
	checksum := binary + ".sha256"
	for _, path := range []string{binary, checksum} {
		st, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("release asset is not a regular file: %s", path)
		}
	}
	if err := verifyReleaseDigest(binary, checksum); err != nil {
		return "", err
	}
	if err := verifyReleaseIdentity(binary, release.Commit, goos, goarch); err != nil {
		return "", err
	}
	if err := os.Chmod(binary, 0o755); err != nil {
		return "", err
	}
	// Unlike Rename, Link cannot overwrite an existing destination, including
	// one created while the download was in progress.
	if err := os.Link(binary, dest); err != nil {
		return "", fmt.Errorf("place verified binary without replacement: %w", err)
	}
	return dest, nil
}

func verifyReleaseDigest(binary, checksum string) error {
	digest, err := os.ReadFile(checksum)
	if err != nil {
		return err
	}
	expected := strings.TrimSuffix(string(digest), "\n")
	if !releaseDigestPattern.MatchString(expected) {
		return fmt.Errorf("invalid release checksum")
	}
	f, err := os.Open(binary)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != expected {
		return fmt.Errorf("release checksum mismatch")
	}
	return nil
}

// verifyReleaseIdentity reads metadata without ever running the downloaded file.
// Release builds use Makefile's exact -X stamps and disable Go's inferred VCS
// stamping, so the recorded linker arguments are the source of release identity.
func verifyReleaseIdentity(path, commit, goos, goarch string) error {
	if err := verifyReleaseExecutableFormat(path, goos, goarch); err != nil {
		return err
	}
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read release binary build information: %w", err)
	}
	const module = "github.com/masanami/flywheel"
	if info.Path != module+"/cmd/flywheel" || info.Main.Path != module {
		return fmt.Errorf("release binary is not Flywheel")
	}
	settings := make(map[string]string, len(info.Settings))
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	if settings["GOOS"] != goos || settings["GOARCH"] != goarch || settings["-buildmode"] != "exe" {
		return fmt.Errorf("release binary platform or build mode mismatch")
	}
	stamps := map[string]string{}
	fields := strings.Fields(settings["-ldflags"])
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] != "-X" {
			continue
		}
		i++
		key, value, ok := strings.Cut(fields[i], "=")
		if !ok || !strings.HasPrefix(key, module+"/internal/core.stamp") {
			continue
		}
		if _, duplicate := stamps[key]; duplicate {
			return fmt.Errorf("duplicate release build stamp")
		}
		stamps[key] = value
	}
	if stamps[module+"/internal/core.stampRevision"] != commit || stamps[module+"/internal/core.stampModified"] != "false" {
		return fmt.Errorf("release binary commit or clean-build stamp mismatch")
	}
	return nil
}

func verifyReleaseExecutableFormat(path, goos, goarch string) error {
	switch goos {
	case "darwin":
		f, err := macho.Open(path)
		if err != nil {
			return fmt.Errorf("read macOS release executable: %w", err)
		}
		defer func() { _ = f.Close() }()
		cpu := macho.CpuAmd64
		if goarch == "arm64" {
			cpu = macho.CpuArm64
		}
		if f.Type != macho.TypeExec || f.Cpu != cpu {
			return fmt.Errorf("release binary executable type or CPU mismatch")
		}
	case "linux":
		f, err := elf.Open(path)
		if err != nil {
			return fmt.Errorf("read Linux release executable: %w", err)
		}
		defer func() { _ = f.Close() }()
		machine := elf.EM_X86_64
		if goarch == "arm64" {
			machine = elf.EM_AARCH64
		}
		if f.Type != elf.ET_EXEC || f.Class != elf.ELFCLASS64 || f.Machine != machine {
			return fmt.Errorf("release binary executable type or CPU mismatch")
		}
	default:
		return fmt.Errorf("unsupported release platform")
	}
	return nil
}
