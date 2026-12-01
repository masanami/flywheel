#!/bin/sh
# Initial install (or download to a separate staging directory). Never replaces
# an installed binary: updating an operational fleet requires its own procedure.
set -eu

usage() {
    printf '%s\n' 'Usage: install-flywheel.sh [--version vX.Y.Z] [--bin-dir DIRECTORY]'
    printf '%s\n' 'Default: latest stable release, ~/.local/bin. Existing binaries are never overwritten.'
}

fail() { printf 'flywheel install: %s\n' "$*" >&2; exit 1; }
repo=github.com/masanami/flywheel
tag=
bin_dir="${HOME:?HOME is required}/.local/bin"
while [ "$#" -gt 0 ]; do
    case "$1" in
        --version) [ "$#" -ge 2 ] || fail '--version requires a value'; tag=$2; shift 2;;
        --bin-dir) [ "$#" -ge 2 ] || fail '--bin-dir requires a value'; bin_dir=$2; shift 2;;
        -h|--help) usage; exit 0;;
        *) fail "unknown argument: $1";;
    esac
done

case "$(uname -s)" in
    Darwin) os=darwin;;
    Linux) os=linux;;
    *) fail 'unsupported operating system';;
esac
case "$(uname -m)" in
    arm64|aarch64) arch=arm64;;
    x86_64|amd64) arch=amd64;;
    *) fail 'unsupported CPU architecture';;
esac
asset="flywheel-$os-$arch"
command -v gh >/dev/null 2>&1 || fail 'GitHub CLI (gh) is required'
if [ -n "$tag" ]; then
    printf '%s\n' "$tag" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || fail 'expected a stable release tag (vX.Y.Z)'
    set -- "$tag"
else
    set --
fi
# Resolve the release once so assets cannot come from different versions.
meta=$(gh release view "$@" --repo "$repo" --json tagName,targetCommitish,isDraft,isPrerelease \
    --jq '[.tagName,.targetCommitish,(.isDraft|tostring),(.isPrerelease|tostring)] | @tsv') || fail 'could not resolve release'
tab=$(printf '\t')
IFS="$tab" read -r resolved commit draft prerelease <<EOF_META
$meta
EOF_META
printf '%s\n' "$resolved" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' || fail 'invalid release tag'
[ -z "$tag" ] || [ "$tag" = "$resolved" ] || fail 'release tag mismatch'
printf '%s\n' "$commit" | grep -Eq '^[0-9a-f]{40}$' || fail 'release is not pinned to a commit'
[ "$draft" = false ] && [ "$prerelease" = false ] || fail 'only published stable releases are supported'

[ -n "$bin_dir" ] || fail 'empty destination directory'
mkdir -p -- "$bin_dir"
bin_dir=$(cd -- "$bin_dir" && pwd -P)
dest="$bin_dir/flywheel"
[ ! -e "$dest" ] && [ ! -L "$dest" ] || fail "already exists: $dest (use a separate directory to stage an update)"
stage=$(mktemp -d "$bin_dir/.flywheel-install.XXXXXX")
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 1' HUP INT TERM
gh release download "$resolved" --repo "$repo" --pattern "$asset" --pattern "$asset.sha256" --dir "$stage" || fail 'download failed'
[ -f "$stage/$asset" ] && [ ! -L "$stage/$asset" ] && [ -f "$stage/$asset.sha256" ] && [ ! -L "$stage/$asset.sha256" ] || fail 'missing release assets'
# Each checksum asset contains exactly the digest of the matching executable.
expected=$(cat "$stage/$asset.sha256")
printf '%s\n' "$expected" | grep -Eq '^[0-9a-f]{64}$' || fail 'invalid checksum'
if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum < "$stage/$asset")
elif command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 < "$stage/$asset")
else
    fail 'sha256sum or shasum is required'
fi
actual=${actual%% *}
[ "$actual" = "$expected" ] || fail 'checksum mismatch; nothing installed'
chmod 0755 "$stage/$asset"
# version is deliberately store-independent. Do not start the downloaded app.
version=$("$stage/$asset" version) || fail 'downloaded executable cannot report its version'
printf '%s\n' "$version" | grep -Fxq "commit: $commit" || fail 'downloaded executable commit mismatch'
printf '%s\n' "$version" | grep -Fxq 'modified: false' || fail 'downloaded executable is not a clean build'

# link cannot overwrite an existing name (including one created concurrently).
# The staging directory is on the same filesystem as the destination.
mv -- "$stage/$asset" "$stage/flywheel"
ln -- "$stage/flywheel" "$bin_dir" || fail 'could not install without replacing an existing binary'
printf 'Installed %s (%s) at %s\n' "$resolved" "$commit" "$dest"
