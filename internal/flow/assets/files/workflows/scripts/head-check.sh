#!/bin/bash
# head-check.sh --pr <番号> --recorded <コミット>
#
# ticket 系のフローの head-check（#1528）。レビュー待ちの間に PR の head が、品質ゲート（quality）を通らずに動いたかを確かめる。
# head が動く経路は、人が PR のブランチへ push した（レビュー待ちの refresh: pr-head が先頭を取り直す）場合と、統合の取り込み
# （land-sync・land-push）で取り込みのコミットを push した場合。完了の検証（J5）は、PR の head と一致する品質ゲートの記録だけを
# 品質の根拠にするので、動いた head は quality を回し直してから、レビュー待ちへ戻す。
#
#   1. gh で PR のいまの head（headRefOid）を読む
#   2. 作業ツリーの HEAD が head と違えば、origin の作業ブランチを取り、手元が遅れているだけなら早送りする（quality は作業ツリーの
#      HEAD を検査して記録するため、PR の head と同じコミットにそろえてから回す）。未コミットの変更がある・手元にだけコミットがある・
#      枝分かれしている・取っている間に head が動いたときは、強制せず、stderr に理由を出して非 0 で終わる（ステップの誤りで止まる。
#      品質の根拠を黙って省かない）
#   3. --recorded（最後に PR へ出した head。publish の head_sha。quality を通したコミットを push したもの）と PR の head を比べる
#
# stdout に JSON を 1 つ出す（schemas/head-check.json）。outcome は current（head は最後に PR へ出したものと同じ。品質ゲートを
# 回し直さない）| moved（head が動いた。quality を回し直す）。

set -u -o pipefail

usage="usage: head-check.sh --pr <number> --recorded <commit>"
pr=""
recorded=""
while [ $# -gt 0 ]; do
  case "$1" in
    --pr)
      if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi
      pr="$2"; shift 2 ;;
    --recorded)
      if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi
      recorded="$2"; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
if ! [[ "$pr" =~ ^[1-9][0-9]*$ ]]; then
  echo "Error: --pr must be a positive integer, got '${pr}'" >&2
  exit 2
fi
recorded="$(printf '%s' "$recorded" | tr 'A-F' 'a-f')"
if ! [[ "$recorded" =~ ^[0-9a-f]{7,64}$ ]]; then
  echo "Error: --recorded must be a commit (7 to 64 hex digits), got '${recorded}'" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi

view="$(gh pr view "$pr" --json headRefOid)" || { echo "Error: cannot read PR #${pr} (gh pr view failed)" >&2; exit 1; }
prhead="$(jq -r '.headRefOid // ""' <<<"$view" 2>/dev/null | tr 'A-F' 'a-f')"
if ! [[ "$prhead" =~ ^[0-9a-f]{40,64}$ ]]; then
  echo "Error: PR #${pr} has no readable head commit (headRefOid='${prhead}')" >&2
  exit 1
fi

local_head="$(git rev-parse --verify -q 'HEAD^{commit}')" || { echo "Error: cannot read HEAD in $(pwd)" >&2; exit 1; }
if [ "$local_head" != "$prhead" ]; then
  branch="$(git rev-parse --abbrev-ref HEAD)" || { echo "Error: cannot read the current branch" >&2; exit 1; }
  if [ "$branch" = "HEAD" ] || ! git check-ref-format --branch "$branch" >/dev/null 2>&1; then
    echo "Error: the working tree is not on a branch (got '${branch}'); cannot move it to the PR head ${prhead}" >&2
    exit 1
  fi
  if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
    echo "Error: the working tree has uncommitted changes; cannot move it to the PR head ${prhead}:" >&2
    git status --short --untracked-files=no >&2
    exit 1
  fi
  remote_ref="refs/remotes/origin/${branch}"
  if ! git fetch -q origin "+refs/heads/${branch}:${remote_ref}" >&2; then
    echo "Error: cannot fetch the branch '${branch}' from origin" >&2
    exit 1
  fi
  fetched="$(git rev-parse --verify -q "${remote_ref}^{commit}")" || { echo "Error: ${remote_ref} is not a commit" >&2; exit 1; }
  if [ "$fetched" != "$prhead" ]; then
    echo "Error: origin's '${branch}' is ${fetched}, not the PR head ${prhead} (the head moved while it was being read); run the step again" >&2
    exit 1
  fi
  if ! git merge-base --is-ancestor "$local_head" "$prhead"; then
    echo "Error: the working tree's HEAD ${local_head} is not behind the PR head ${prhead} (it has commits that are not pushed, or the branch has diverged); not moving it, and not skipping the quality gate for the PR head" >&2
    exit 1
  fi
  git merge -q --ff-only "$prhead" >&2 || { echo "Error: cannot fast-forward the working tree to the PR head ${prhead}" >&2; exit 1; }
  local_head="$(git rev-parse --verify -q 'HEAD^{commit}')" || { echo "Error: cannot read HEAD after the fast-forward" >&2; exit 1; }
  if [ "$local_head" != "$prhead" ]; then
    echo "Error: the working tree's HEAD is ${local_head} after the fast-forward, not the PR head ${prhead}" >&2
    exit 1
  fi
fi

# 最後に PR へ出した head と同じか（recorded は 7 桁以上の前方一致も同じとみなす）。
if [ "$prhead" = "$recorded" ] || [[ "$prhead" == "$recorded"* ]]; then
  outcome="current"
  detail="PR の head ${prhead} は、最後に品質ゲートを通して PR へ出した版と同じ。品質ゲートは回し直さない。"
else
  outcome="moved"
  detail="PR の head ${prhead} は、最後に品質ゲートを通して PR へ出した版 ${recorded} と違う（品質ゲートを通らずに動いた）。この head で品質ゲートを回し直す。"
fi
jq -n --arg outcome "$outcome" --arg head "$prhead" --arg rec "$recorded" --arg detail "$detail" \
  '{outcome: $outcome, pr_head_sha: $head, recorded_sha: $rec, detail: $detail}'
