#!/bin/sh
# find-bad-merge.sh [<落ちたコミット>]
#
# フルの CI が落ちたときに、原因のマージがある範囲を出す。引数を省くと origin/main の先頭（先に git fetch origin をしておく）。
# 出すもの: 落ちたコミットより前で、フルの CI が成功した直近のコミット・そこから落ちたコミットまでの main のコミット
# （first parent。マージ 1 件が 1 コミット）の一覧と件数・中間のコミット。
# フルの成功の判定は release.yml と同じで、ci.yml の success の run のうち、ジョブ go-test が success のもの
# （軽い run はこのジョブが skipped。手動の起動でしか走らないので、手動の run だけを調べる）。ブランチは問わない。
# 読むだけで、ブランチの作成・push・fetch・CI の起動はしない。絞り込みの手順は docs/ci-full-run.md。
# POSIX sh で書く（macOS と Linux の両方で動かす）。gh と git が要る。
set -eu

fail() {
	echo "find-bad-merge: $*" >&2
	exit 1
}

[ $# -le 1 ] || fail "usage: scripts/find-bad-merge.sh [<failing commit>]"
rev=${1:-origin/main}
bad=$(git rev-parse --verify -q --end-of-options "$rev^{commit}") ||
	fail "cannot find the commit $rev (run git fetch origin first)"

runs=$(gh run list --workflow ci.yml --event workflow_dispatch --status success --limit 500 \
	--json databaseId,headSha --jq '.[] | "\(.headSha) \(.databaseId)"') || fail "gh run list failed"
history=$(git rev-list --first-parent --skip=1 "$bad") || fail "cannot read the history of $bad"

# 履歴の新しい順に、成功した run があるコミットだけを「コミット run の id」の行にする。
candidates=$(printf '%s\n--\n%s\n' "$runs" "$history" | awk '
	$0 == "--" { in_history = 1; next }
	!in_history { if (NF == 2) ids[$1] = ids[$1] " " $2; next }
	$1 in ids { n = split(ids[$1], list, " "); for (i = 1; i <= n; i++) print $1, list[i] }
')

good=""
good_run=""
while read -r commit id; do
	[ -n "$commit" ] || continue
	conclusion=$(gh run view "$id" --json jobs --jq '.jobs[] | select(.name == "go-test") | .conclusion' </dev/null) ||
		fail "gh run view $id failed"
	if [ "$conclusion" = success ]; then
		good=$commit
		good_run=$id
		break
	fi
done <<CANDIDATES
$candidates
CANDIDATES
[ -n "$good" ] || fail "no successful full CI run found on any commit before $bad (shallow clone, or the run is older than the latest 500 successful manual runs?)"

describe() {
	git log -1 --format='%H %s' "$1"
}
commits=$(git rev-list --first-parent --reverse "$good..$bad")
count=$(printf '%s\n' "$commits" | wc -l | tr -d ' ')

echo "last full success: $(describe "$good") (run $good_run)"
echo "failing commit: $(describe "$bad")"
echo "commits since the last full success ($count, oldest first):"
for commit in $commits; do
	echo "  $(describe "$commit")"
done
if [ "$count" -gt 1 ]; then
	middle=$(printf '%s\n' "$commits" | sed -n "$((count / 2))p")
	echo "midpoint: $(describe "$middle")"
else
	echo "midpoint: none (the only commit left is the cause: $bad)"
fi
