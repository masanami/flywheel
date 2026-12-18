#!/bin/sh
# measure-gocache.sh [<コミット>] [<場所の数>]
#
# 検査を作業の場所ごとに回したときの Go のビルドのキャッシュの増え方を、-trimpath あり・なしで測る。
# 条件は 4 つ（-trimpath なし・あり × 空のキャッシュの 1 回目・別の作業ツリーの 2 回目）。
# 1 回分は go vet ./... → go test -race -count=1 -run '^$' ./...（コンパイルだけ。試験は走らせない）
# → CGO_ENABLED=0 go build -o <一時のパス> ./cmd/flywheel。UI のビルドは含めない。
# 使うのは mktemp -d で作った専用の GOCACHE と GOLANGCI_LINT_CACHE だけで、既定のキャッシュ（go env GOCACHE）は
# 読まない・消さない。作業ツリー A・B は対象のコミットの一時の worktree。終わる・失敗する・中断すると全部消す。
# 引数: コミット（既定 HEAD）・見込みを出す場所の数（既定 31）。標準出力に Markdown の表と見立てを出す。
# POSIX sh で書く（macOS と Linux の両方で動かす）。git・go・du・df が要る。
set -eu

fail() {
	echo "measure-gocache: $*" >&2
	exit 1
}

rev=${1:-HEAD}
sites=${2:-31}
case $sites in
'' | *[!0-9]* | 0) fail "the number of sites must be a positive integer: $sites" ;;
esac
min_free_kb=$((20 * 1024 * 1024))

top=$(git rev-parse --show-toplevel) || fail "not inside a git repository"
commit=$(git -C "$top" rev-parse --verify -q --end-of-options "$rev^{commit}") ||
	fail "cannot find the commit $rev"

free_kb=$(df -Pk "${TMPDIR:-/tmp}" | awk 'NR==2 {print $4}')
if [ "$free_kb" -lt "$min_free_kb" ]; then
	fail "free space is under 20 GB ($((free_kb / 1024 / 1024)) GB); not measuring"
fi

work=$(mktemp -d "${TMPDIR:-/tmp}/flywheel-measure-gocache.XXXXXX")
wt_a="$work/tree-a"
wt_b="$work/tree-b"
cache="$work/gocache"
lintcache="$work/golangci-lint-cache"
bin="$work/flywheel-bin"
results="$work/results"
: >"$results"

cleanup() {
	status=$?
	trap - EXIT INT TERM
	for wt in "$wt_a" "$wt_b"; do
		if [ -d "$wt" ]; then
			git -C "$top" worktree remove --force "$wt" >/dev/null 2>&1 || true
		fi
	done
	# 専用の場所は読み取り専用のファイルを含む（モジュールの展開）ので、権限を戻してから消す。
	chmod -R u+w "$work" >/dev/null 2>&1 || true
	rm -rf "$work"
	if [ ! -e "$work" ]; then
		echo "cleanup: removed $work (dedicated GOCACHE, GOLANGCI_LINT_CACHE, worktrees A and B, temporary binary)" >&2
	else
		echo "cleanup: FAILED to remove $work" >&2
	fi
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir -p "$cache" "$lintcache"
git -C "$top" worktree add --detach "$wt_a" "$commit" >/dev/null 2>&1 || fail "cannot create worktree A"
git -C "$top" worktree add --detach "$wt_b" "$commit" >/dev/null 2>&1 || fail "cannot create worktree B"

# run_pass <作業ツリー> <ラベル> <GOFLAGS に足す値（空でよい）>
# 専用のキャッシュの増えた量（KB）と秒数を results へ「ラベル 増えた量 秒」で書く。
run_pass() {
	dir=$1
	label=$2
	extra=$3
	before=$(du -sk "$cache" | awk '{print $1}')
	start=$(date +%s)
	(
		cd "$dir"
		export GOCACHE="$cache" GOLANGCI_LINT_CACHE="$lintcache"
		# 利用者の GOFLAGS は引き継がない（なし・ありの条件が環境で変わらないように、なしは空、ありは -trimpath だけにする）。
		unset GOFLAGS
		if [ -n "$extra" ]; then
			export GOFLAGS="$extra"
		fi
		# サブシェルは || の左辺で set -e が効かないので、&& でつないで途中の失敗を落とさない。
		go vet ./... &&
			go test -race -count=1 -run '^$' ./... &&
			CGO_ENABLED=0 go build -o "$bin" ./cmd/flywheel
	) >&2 || fail "a measuring command failed ($label)"
	end=$(date +%s)
	after=$(du -sk "$cache" | awk '{print $1}')
	echo "$label $((after - before)) $((end - start))" >>"$results"
	rm -f "$bin"
}

# 専用のキャッシュを空にし直す（専用の場所を GOCACHE に渡したときだけ go clean -cache を使う）。
reset_cache() {
	(cd "$wt_a" && GOCACHE="$cache" go clean -cache) >&2 || fail "cannot clean the dedicated cache"
	rm -rf "$lintcache"
	mkdir -p "$lintcache"
}

reset_cache
run_pass "$wt_a" "notrim-1" ""
run_pass "$wt_b" "notrim-2" ""
reset_cache
run_pass "$wt_a" "trim-1" "-trimpath"
run_pass "$wt_b" "trim-2" "-trimpath"

mb() { awk -v k="$1" 'BEGIN { printf "%.0f", k / 1024 }'; }
get() { awk -v l="$1" -v f="$2" '$1 == l { print $f }' "$results"; }

os=$(uname -sr)
gover=$(go version)
n1=$(get notrim-1 2); n2=$(get notrim-2 2)
t1=$(get trim-1 2); t2=$(get trim-2 2)

echo "## measure-gocache: commit $commit"
echo
echo "- OS: $os"
echo "- go version: $gover"
echo "- 1 回分: go vet ./... → go test -race -count=1 -run '^\$' ./... → CGO_ENABLED=0 go build -o <一時のパス> ./cmd/flywheel"
echo
echo "| 条件 | -trimpath | 作業ツリー | 増えた量 (MB) | かかった時間 (秒) |"
echo "|---|---|---|---|---|"
echo "| 1 | なし | A（空のキャッシュ） | $(mb "$n1") | $(get notrim-1 3) |"
echo "| 2 | なし | B（同じキャッシュ） | $(mb "$n2") | $(get notrim-2 3) |"
echo "| 3 | あり（GOFLAGS=-trimpath） | A（空のキャッシュ） | $(mb "$t1") | $(get trim-1 3) |"
echo "| 4 | あり（GOFLAGS=-trimpath） | B（同じキャッシュ） | $(mb "$t2") | $(get trim-2 3) |"
echo
awk -v sites="$sites" -v n1="$n1" -v n2="$n2" -v t1="$t1" -v t2="$t2" 'BEGIN {
	nt = n1 + (sites - 1) * n2
	tt = t1 + (sites - 1) * t2
	printf "見込み（%d か所 = 1 か所目 + %d か所 × 2 回目の増え）: -trimpath なし %.1f GB・あり %.1f GB\n", sites, sites - 1, nt / 1048576, tt / 1048576
	if (n2 > 0) printf "2 回目に増えた量の比（あり / なし）: %.3f\n", t2 / n2
}'
