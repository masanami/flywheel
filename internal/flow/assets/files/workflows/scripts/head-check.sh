#!/bin/bash
# head-check.sh --pr <番号> --recorded <コミット>
#
# ticket 系のフローの head-check（#1528）。レビュー待ちの間に PR の head が、品質ゲート（quality）を通らずに動いたかを確かめる。
# head が動く経路は、人が PR のブランチへ push した（レビュー待ちの refresh: pr-head が先頭を取り直す）場合と、統合の取り込み
# （land-sync・land-push）で取り込みのコミットを push した場合。完了の検証（J5）は、PR の head と一致する品質ゲートの記録だけを
# 品質の根拠にするので、動いた head は quality を回し直してから、レビュー待ちへ戻す。
#
#   1. origin の作業ブランチ（作業ツリーのブランチ）の先頭を取る。これが PR の head の正本（PR の head は、そのブランチの先頭）
#   2. gh で PR のいまの head（headRefOid）を読み、origin の先頭と一致するまで数回読み直す。push の直後は gh が古い先頭を返すことが
#      あるため。読み直しても一致しなければ、origin の先頭を正本にして続ける（detail に書く）
#   3. 作業ツリーの HEAD が先頭と違えば、手元が遅れているだけなら早送りする（quality は作業ツリーの HEAD を検査して記録するため、
#      PR の head と同じコミットにそろえてから回す）。未コミットの変更がある・detached HEAD・手元にだけコミットがある・
#      枝分かれしているときは、強制せず、stderr に理由を出して非 0 で終わる（ステップの誤りで止まる。品質の根拠を黙って省かない）
#   4. --recorded（最後に PR へ出した head。publish の head_sha。quality を通したコミットを push したもの）と先頭を比べる
#
# stdout に JSON を 1 つ出す（schemas/head-check.json）。outcome は current（head は最後に PR へ出したものと同じ。品質ゲートを
# 回し直さない）| moved（head が動いた。quality を回し直す）| unavailable（origin か gh へ届かない・gh の応答が読めない。
# 何も変えていないので、レビュー待ちへ戻す。品質ゲートの回し直しは、次にレビュー待ちを respond で再開したときに行う）。
# 環境変数 HEAD_CHECK_RETRY_SLEEP は、読み直しの間隔（秒。既定 2。試験用）。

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

retries=3
nap="${HEAD_CHECK_RETRY_SLEEP:-2}"
if ! [[ "$nap" =~ ^[0-9]+$ ]]; then nap=2; fi

emit() {
  # emit <outcome> <pr_head_sha> <detail>
  jq -n --arg outcome "$1" --arg head "$2" --arg rec "$recorded" --arg detail "$3" \
    '{outcome: $outcome, pr_head_sha: $head, recorded_sha: $rec, detail: $detail}'
}

# 何も変えていない一時的な失敗（origin・gh へ届かない）は、ステップの誤りにせず unavailable で返す。
unavailable() {
  echo "head-check: $1" >&2
  emit unavailable "" "$1"
  exit 0
}

local_head="$(git rev-parse --verify -q 'HEAD^{commit}')" || { echo "Error: cannot read HEAD in $(pwd)" >&2; exit 1; }
branch="$(git rev-parse --abbrev-ref HEAD)" || { echo "Error: cannot read the current branch" >&2; exit 1; }
if [ "$branch" = "HEAD" ] || ! git check-ref-format --branch "$branch" >/dev/null 2>&1; then
  echo "Error: the working tree is not on a branch (detached HEAD or an invalid name '${branch}'); cannot tell which branch is the PR head" >&2
  exit 1
fi

# 1. origin の作業ブランチの先頭（PR の head の正本）。
remote_ref="refs/remotes/origin/${branch}"
fetched=0
for ((i = 1; i <= retries; i++)); do
  if GIT_TERMINAL_PROMPT=0 git fetch -q origin "+refs/heads/${branch}:${remote_ref}" >&2; then fetched=1; break; fi
  [ "$i" -lt "$retries" ] && sleep "$nap"
done
if [ "$fetched" -ne 1 ]; then
  unavailable "origin の作業ブランチ ${branch} を取得できなかった（${retries} 回試した。手元は変えていない）。品質ゲートが PR の head で回ったかは確かめられていない。"
fi
origin_head="$(git rev-parse --verify -q "${remote_ref}^{commit}")" || { echo "Error: ${remote_ref} is not a commit" >&2; exit 1; }

# 2. gh の PR の head が origin の先頭と一致するまで読み直す（push の直後は古い先頭を返すことがある）。
note=""
gh_ok=0
gh_head=""
for ((i = 1; i <= retries; i++)); do
  if view="$(gh pr view "$pr" --json headRefOid)"; then
    gh_head="$(jq -r '.headRefOid // ""' <<<"$view" 2>/dev/null | tr 'A-F' 'a-f')"
    if [[ "$gh_head" =~ ^[0-9a-f]{40,64}$ ]]; then
      gh_ok=1
      [ "$gh_head" = "$origin_head" ] && break
    else
      gh_ok=0
    fi
  else
    gh_ok=0
  fi
  [ "$i" -lt "$retries" ] && sleep "$nap"
done
if [ "$gh_ok" -ne 1 ]; then
  unavailable "PR #${pr} の head を gh で読めなかった（${retries} 回試した。手元は変えていない）。品質ゲートが PR の head で回ったかは確かめられていない。"
fi
if [ "$gh_head" != "$origin_head" ]; then
  note="（gh は ${retries} 回読んでも PR の head を ${gh_head} と返した。origin の作業ブランチの先頭 ${origin_head} を PR の head として扱う。）"
fi
prhead="$origin_head"

# 3. 作業ツリーを PR の head へそろえる（遅れているだけのときの早送りだけ）。
if [ "$local_head" != "$prhead" ]; then
  if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
    echo "Error: the working tree has uncommitted changes; cannot move it to the PR head ${prhead}:" >&2
    git status --short --untracked-files=no >&2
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

# 4. 最後に PR へ出した head と同じか（recorded は 7 桁以上の前方一致も同じとみなす）。
if [ "$prhead" = "$recorded" ] || [[ "$prhead" == "$recorded"* ]]; then
  emit current "$prhead" "PR の head ${prhead} は、最後に品質ゲートを通して PR へ出した版と同じ。品質ゲートは回し直さない。${note}"
else
  emit moved "$prhead" "PR の head ${prhead} は、最後に品質ゲートを通して PR へ出した版 ${recorded} と違う（品質ゲートを通らずに動いた）。この head で品質ゲートを回し直す。${note}"
fi
