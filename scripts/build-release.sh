#!/bin/sh
# Run from the repository root. Build UI once and package supported targets.
set -eu
[ "$(git rev-parse --show-toplevel)" = "$(pwd -P)" ] || { echo 'Run from the repository root' >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo 'Release requires a clean checkout' >&2; exit 1; }
out=build/release
[ ! -e "$out" ] || { echo "$out already exists; use a fresh checkout" >&2; exit 1; }
mkdir -p "$out"
make ui-build
for os in darwin linux; do
    for arch in arm64 amd64; do
        asset="flywheel-$os-$arch"
        GOOS="$os" GOARCH="$arch" make build BINARY="$out/$asset"
        if command -v sha256sum >/dev/null 2>&1; then
            hash=$(sha256sum < "$out/$asset")
        else
            hash=$(shasum -a 256 < "$out/$asset")
        fi
        printf '%s\n' "${hash%% *}" > "$out/$asset.sha256"
    done
done
cp scripts/install-flywheel.sh "$out/install-flywheel.sh"
