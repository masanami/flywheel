#!/bin/bash
# land-ci.sh --base <ブランチ> --head <コミット> (--prev <コミット> | --from_merge true --published <opened|updated>) [--branch <ブランチ>]
#
# ticket 系のフローと reflect 系のフローの land-ci（flywheel#1915・#1922）。入れる操作（land）が「宛先より遅れている」を返すと、フローは宛先を取り込んで push し
# （land-sync・land-push）、PR の先頭が動く。呼び出し元（flywheel の core）は、取り込みだけで動いた新しい先頭のチェックを読み、
# 取り込む前の先頭にチェックがあったのに新しい先頭に 1 件も無い間は、入れずに待つ。CI が手動の起動（workflow_dispatch）でしか走らない
# リポジトリでは、新しい先頭のチェックは誰かが起動するまで始まらない。このステップは、取り込む前の先頭（--prev）に、手動で起動した
# CI の run（フローの linux-ci が起動したもの・人が起動したもの）があったときに、新しい先頭（--head）でも同じワークフローを起動する。
# 結果は待たない（待つのは呼び出し元。run が終わるまで入れず、失敗なら止める）。
#
#   1. 作業ブランチの、手動で起動した run の一覧を読む（宛先の宣言 .claude-harness/linux-ci.json の workflow。既定は CI）
#   2. 新しい先頭の run が、進行中か成功で既にあれば、起動しない（started。reused: true）
#   3. 取り込む前の先頭の run が 1 件も無ければ、起動しない（not_needed。呼び出し元も、前の先頭にチェックが無ければ待たない）
#   4. 宛先の宣言が enabled: false なら、起動しない（disabled）
#   5. gh workflow run で起動し、新しい先頭の run が現れるのを確かめる（started）
#
# linux-ci.sh の「Linux で壊れうる変更か」の規則は使わない（呼び出し元が待つ条件〔前の先頭にチェックがあった〕にそろえる）。
#
# --from_merge true（flywheel#1995）は、--prev の代わりに使う。取り込みで中身が変わった道（land-sync の synced・land-sync-resolved）は、
# check-route・quality・publish・ci・linux-ci を経てレビュー待ちへ戻り、land-push を通らない。この道では取り込む前の先頭を変数で運べない
# （道が共有のステップを通る）ので、--head が「宛先を取り込んだマージのコミット」（親が 2 つで、第 2 親が origin/<宛先> に含まれる）のときだけ、
# 第 1 親（取り込む前の先頭）を --prev にする。そうでなければ（最初の publish・respond や fix の push など、取り込みの直後でない先頭）は not_needed。
#
# --branch は、CI を起動する先（PR のブランチ）。省くと、作業ツリーのいまのブランチ（ticket 系のフロー）。reflect 系のフローは、
# 作業ツリーをブランチの上に置かない（detached）ので、受けた PR のブランチの名前を渡す（flywheel#1922）。
#
# stdout に JSON を 1 つ出す（schemas/land-ci.json）。outcome は
#   started（新しい先頭の run がある）| not_needed（前の先頭に手動の run が無い。起動していない）| disabled（宣言が enabled: false。起動していない）|
#   unverified（起動できない・run の一覧が読めない・起動した run が見つからない・起動の間に先頭が動いた・作業ブランチが宛先と同じ。
#   止めずにレビュー待ちへ戻す）
# 起動できないことは実行の失敗にしない（unverified で返す）。引数の誤りだけが非 0。
# 環境変数（試験用。linux-ci.sh と同じ名前）: LINUX_CI_POLL_SLEEP（run を探す間隔の秒。既定 20）、LINUX_CI_DISCOVER_TIMEOUT（起動した run を探す秒。既定 180）。

set -u -o pipefail

decl_path=".claude-harness/linux-ci.json"
usage="usage: land-ci.sh --base <branch> --head <commit> (--prev <commit> | --from_merge true --published <opened|updated>) [--branch <branch>]"
base=""
head=""
prev=""
from_merge=false
published=""
branch_arg=""
branch_given=false
while [ $# -gt 0 ]; do
  case "$1" in
    --base) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; base="$2"; shift 2 ;;
    --head) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; head="$2"; shift 2 ;;
    --prev) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; prev="$2"; shift 2 ;;
    --from_merge) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi
      if [ "$2" != "true" ]; then echo "Error: --from_merge must be 'true', got '$2' ($usage)" >&2; exit 2; fi
      from_merge=true; shift 2 ;;
    --published) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; published="$2"; shift 2 ;;
    --branch) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; branch_arg="$2"; branch_given=true; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
if [ -z "$base" ] || [[ "$base" == -* ]] || ! [[ "$base" =~ ^[A-Za-z0-9._/-]+$ ]]; then
  echo "Error: --base must be a branch name, got '${base}'" >&2
  exit 2
fi
if [ "$branch_given" = true ] && { [ -z "$branch_arg" ] || [[ "$branch_arg" == -* ]] || ! [[ "$branch_arg" =~ ^[A-Za-z0-9._/-]+$ ]]; }; then
  echo "Error: --branch must be a branch name, got '${branch_arg}'" >&2
  exit 2
fi
head="$(printf '%s' "$head" | tr 'A-F' 'a-f')"
prev="$(printf '%s' "$prev" | tr 'A-F' 'a-f')"
if ! [[ "$head" =~ ^[0-9a-f]{7,64}$ ]]; then
  echo "Error: --head must be a commit (7 to 64 hex digits), got '${head}'" >&2
  exit 2
fi
if [ "$from_merge" = true ] && [ -n "$prev" ]; then
  echo "Error: --prev and --from_merge cannot be given together ($usage)" >&2
  exit 2
fi
if [ "$from_merge" = false ] && ! [[ "$prev" =~ ^[0-9a-f]{7,64}$ ]]; then
  echo "Error: --prev must be a commit (7 to 64 hex digits), got '${prev}'" >&2
  exit 2
fi
# run の一覧の先頭（headSha）は完全な識別なので、手元で引けるときは完全な識別にそろえる（引けなければ、受け取った値のまま比べる）。
if full="$(git rev-parse --verify -q "${head}^{commit}" 2>/dev/null)"; then head="$full"; fi
if full="$(git rev-parse --verify -q "${prev}^{commit}" 2>/dev/null)"; then prev="$full"; fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi

poll="${LINUX_CI_POLL_SLEEP:-20}"
if ! [[ "$poll" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then poll=20; fi
discover_secs="${LINUX_CI_DISCOVER_TIMEOUT:-180}"
if ! [[ "$discover_secs" =~ ^[0-9]+$ ]]; then discover_secs=180; fi

workflow="CI"
if [ "$branch_given" = true ]; then
  branch="$branch_arg"
else
  branch="$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo "")"
fi
run_id=""
run_url=""
reused=false

# emit <outcome> <detail>。workflow・run_id・run_url・reused は、その時点の値を使う。
emit() {
  jq -n --arg outcome "$1" --arg commit "$head" --arg prev "$prev" --arg base "$base" --arg branch "$branch" --arg workflow "$workflow" \
    --arg run_id "$run_id" --arg run_url "$run_url" --argjson reused "$reused" --arg detail "$2" \
    '{outcome: $outcome, commit_sha: $commit, previous_sha: $prev, base: $base, branch: $branch, workflow: $workflow,
      run_id: $run_id, run_url: $run_url, reused: $reused, detail: $detail}'
}

unverified() {
  # unverified <理由>。止めずに返す（新しい先頭のチェックは、起動できていない）。
  echo "land-ci: $1" >&2
  emit unverified "取り込みの後の先頭 ${head} の CI を起動できていない: $1"
  exit 0
}

# 宛先の宣言（origin/<base>）。取り直せなければ手元にある版で続け、無ければ既定（workflow は CI・enabled は真）のまま。
# ワークフローの名前が - で始まる宣言は、宣言の形でないものとして使わない（gh workflow run の引数として読まれないように）。
ref="refs/remotes/origin/${base}"
GIT_TERMINAL_PROMPT=0 git fetch -q origin "+refs/heads/${base}:${ref}" >&2 || echo "land-ci: cannot fetch origin/${base}; using the local ref if any" >&2
enabled=true
if decl="$(git cat-file blob "${ref}:${decl_path}" 2>/dev/null)" &&
  jq -s -e 'length == 1 and (.[0] | type == "object"
      and (if has("enabled") then (.enabled | type == "boolean") else true end)
      and ((.workflow // "x") | type == "string" and test("^[A-Za-z0-9._/][A-Za-z0-9 ._/-]*$")))' <<<"$decl" >/dev/null 2>&1; then
  [ "$(jq -r '.enabled == false' <<<"$decl")" = "true" ] && enabled=false
  workflow="$(jq -r --arg d "$workflow" '.workflow // $d' <<<"$decl")"
fi

if [ -z "$branch" ] || [ "$branch" = "HEAD" ]; then
  unverified "作業ツリーがブランチの上に無く、起動する先（ref）を決められない。"
fi
# 起動する先が宛先そのものなら、起動しない（PR のブランチではない。宛先の ref で CI を起動しない）。
if [ "$branch" = "$base" ]; then
  unverified "作業ツリーのブランチ ${branch} が宛先と同じで、PR のブランチで起動できない。"
fi

# gh run list は、一時的な失敗に備えて 1 回だけ読み直す。
list_runs() {
  local out
  out="$(gh run list --workflow "$workflow" --branch "$branch" --event workflow_dispatch --limit 30 --json databaseId,headSha,status,conclusion,url 2>/dev/null)" && jq -e 'type == "array"' <<<"$out" >/dev/null 2>&1 && { printf '%s' "$out"; return 0; }
  sleep "$poll"
  out="$(gh run list --workflow "$workflow" --branch "$branch" --event workflow_dispatch --limit 30 --json databaseId,headSha,status,conclusion,url 2>/dev/null)" && jq -e 'type == "array"' <<<"$out" >/dev/null 2>&1 && { printf '%s' "$out"; return 0; }
  return 1
}
# newest_at <JSON> <コミット>: 先頭がそのコミットの run のうち、いちばん新しいものを 1 件返す。
newest_at() {
  jq -c --arg sha "$2" '[.[] | select(.headSha == $sha)] | sort_by(.databaseId) | last // empty' <<<"$1" 2>/dev/null
}

before="$(list_runs)" || unverified "gh で ${workflow} の run の一覧を読めなかった（gh が使えないか、ワークフロー ${workflow} が無い）。"

# --from_merge（flywheel#1995）: 取り込みで中身が変わった道の最後。取り込む前の先頭は、変数で運べない（道が共有のステップを通る）ので、次で決める。
#   - publish が PR を更新したとき（--published updated）だけ。最初の publish（opened）では起動しない。
#   - 先頭の祖先のコミットに手動の run があるとき、いちばん近いもの（P）を取り込む前の先頭にする。
#   - P から先頭までの第 1 親の鎖に、宛先を取り込んだマージのコミット（第 2 親が origin/<宛先> に含まれる）が 1 つも無ければ起動しない
#     （取り込みの後に fix・respond がコミットを足した場合も、マージが鎖にあれば起動する）。
if [ "$from_merge" = true ]; then
  if [ "$published" != "updated" ]; then
    emit not_needed "publish の結果が updated ではない（${published:-なし}）。最初の publish は取り込みの後の先頭ではないので、起動しない。"
    exit 0
  fi
  best=""; best_n=""
  for sha in $(jq -r '.[].headSha' <<<"$before" | sort -u); do
    [ "$sha" = "$head" ] && continue
    git merge-base --is-ancestor "$sha" "$head" 2>/dev/null || continue
    n="$(git rev-list --count "${sha}..${head}" 2>/dev/null)" || continue
    if [ -z "$best" ] || [ "$n" -lt "$best_n" ]; then best="$sha"; best_n="$n"; fi
  done
  has_merge=false
  if [ -n "$best" ]; then
    for m in $(git rev-list --first-parent --merges "${best}..${head}" 2>/dev/null); do
      p2="$(git rev-parse --verify -q "${m}^2" 2>/dev/null || true)"
      if [ -n "$p2" ] && git merge-base --is-ancestor "$p2" "$ref" 2>/dev/null; then has_merge=true; break; fi
    done
  fi
  if [ -z "$best" ] || [ "$has_merge" = false ]; then
    emit not_needed "先頭 ${head} は、手動の run がある先頭から宛先 ${base} を取り込んだ後の先頭ではない。起動しない。"
    exit 0
  fi
  prev="$best"
fi

# 2. 新しい先頭の run が、進行中か成功で既にある（人が先に起動した・同じ先頭でやり直した）。失敗・取り消し等は使い回さない。
existing="$(newest_at "$before" "$head")"
if [ -n "$existing" ] && [ "$(jq -r '.status != "completed" or .conclusion == "success"' <<<"$existing")" = "true" ]; then
  run_id="$(jq -r '.databaseId' <<<"$existing")"
  run_url="$(jq -r '.url' <<<"$existing")"
  reused=true
  emit started "取り込みの後の先頭 ${head} には、手動で起動した ${workflow} の run（${run_url}）が、進行中か成功で既にある。起動し直していない。"
  exit 0
fi

# --from_merge では、新しい先頭に run が既にある（linux-ci が起動して落ちた等）なら、起動し直さない（契約の linux_ci の記録と食い違わせない）。
if [ "$from_merge" = true ] && [ -n "$existing" ]; then
  run_id="$(jq -r '.databaseId' <<<"$existing")"
  run_url="$(jq -r '.url' <<<"$existing")"
  emit not_needed "取り込みの後の先頭 ${head} には、手動で起動した ${workflow} の run（${run_url}）が既にある（失敗・取り消しを含む）。この道では起動し直さない。"
  exit 0
fi

# 3. 取り込む前の先頭に、手動で起動した run が無ければ、起動しない。
if [ -z "$(newest_at "$before" "$prev")" ]; then
  emit not_needed "取り込む前の先頭 ${prev} に、手動で起動した ${workflow} の run が無い。取り込みの後の先頭 ${head} でも起動しない。"
  exit 0
fi

# 4. 宣言で外してある。
if [ "$enabled" = false ]; then
  emit disabled "取り込む前の先頭 ${prev} には手動で起動した ${workflow} の run があるが、宛先の宣言 ${decl_path} が enabled: false なので、取り込みの後の先頭 ${head} では起動しない（チェックが要るなら、人が起動する）。"
  exit 0
fi

# 5. 起動して、新しい先頭の run が現れるのを確かめる。
before_ids="$(jq -r '.[].databaseId' <<<"$before")"
if ! dispatch_err="$(gh workflow run "$workflow" --ref "$branch" 2>&1)"; then
  unverified "gh workflow run ${workflow} --ref ${branch} に失敗した（権限・ワークフローに workflow_dispatch が無い等）: $(printf '%s' "$dispatch_err" | head -n 1)"
fi
start="$(date +%s)"
while :; do
  cur="$(list_runs)" || cur=""
  if [ -n "$cur" ]; then
    fresh="$(jq -c --arg skip "$before_ids" '($skip | split("\n") | map(select(length > 0))) as $s
      | [.[] | select((.databaseId | tostring) as $i | ($s | index($i)) == null)] | sort_by(.databaseId)' <<<"$cur" 2>/dev/null)"
    same="$(newest_at "${fresh:-[]}" "$head")"
    if [ -n "$same" ]; then
      run_id="$(jq -r '.databaseId' <<<"$same")"
      run_url="$(jq -r '.url' <<<"$same")"
      emit started "取り込む前の先頭 ${prev} に手動で起動した ${workflow} の run があったので、取り込みの後の先頭 ${head} でも起動した（${run_url}）。結果は待っていない。"
      exit 0
    fi
    other="$(jq -c 'last // empty' <<<"${fresh:-[]}" 2>/dev/null)"
    if [ -n "$other" ]; then
      run_id="$(jq -r '.databaseId' <<<"$other")"
      run_url="$(jq -r '.url' <<<"$other")"
      unverified "起動した run（${run_url}）の先頭が、取り込みの後の先頭 ${head} と違う（起動の間に PR の先頭が動いた）。"
    fi
  fi
  if [ $(( $(date +%s) - start )) -ge "$discover_secs" ]; then
    unverified "起動した ${workflow} の run が ${discover_secs} 秒たっても見つからなかった。"
  fi
  sleep "$poll"
done
