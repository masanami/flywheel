#!/bin/bash
# merge-only-check.sh --head <コミット> --base <ブランチ> [--prev <コミット>] [--run-dir <絶対パス>]
#
# 「前に Linux の CI を確かめた先頭から今の先頭までが、衝突の無い取り込みだけで動いたか」を、git の事実で見分ける
# （docs/features/ci-wait-once-before-main.md の機能要件 3-1）。claude・gh は呼ばない。core の判定（internal/core/upstream_compare.go）は呼ばず、
# フローのスクリプトとして独立に作ってある。決めるステップ（ci-wait-decide）と、上げるフローの linux-ci の手前が、単独で呼ぶ。
#
# 前に確かめた先頭とその結果は、--prev を渡さなければ、実行の記録（--run-dir、無ければ $HARNESS_RUN_DIR の events.jsonl）の、同じ実行で最後に
# 終わった linux-ci のステップの出力（commit_sha と outcome）から読む。--prev を渡したときは、結果は読まず、先頭だけを使う（試験・単独の呼び出し用）。
# 前の結果が failed・unverified・failed_no_log・skipped_no_ci のときは、確かめ済みとは言えないので取り込みだけでも待ち直す（not_merge_only）。
#
# 「取り込みだけ」とみなすのは、前の先頭（prev）から今の先頭（head）までに足された PR 側のコミット（prev..head のうち、宛先の履歴に含まれないもの）が
# すべて次を満たすとき:
#   - 親が 2 つのマージである
#   - 取り込んだ側の親（2 つ目の親）が、宛先の履歴（origin/<base>）に含まれる
#   - 中身（tree）が、git が機械だけでマージした結果（git merge-tree --write-tree <1 つ目の親> <2 つ目の親>）と同じである
# prev が head の祖先でないときは見分けられない。足されたコミットが無い（prev = head）ときは取り込みだけ。
#
# stdout に JSON を 1 つ出す（schemas/merge-only-check.json）。outcome は
#   merge_only      : 衝突の無い取り込みだけで動いた（前の結果も、待ち直す結果ではない）
#   not_merge_only  : 取り込み以外のコミット・手の入ったマージが足された、または前の結果が待ち直す結果
#   unknown         : 見分けられない（前の記録が無い・読めない、コミットや宛先を読めない、git が merge-tree --write-tree を持たない、など）
# 呼び出し側は、merge_only のときだけ CI を待たず、それ以外は待つ（安全側）。引数の誤り・jq が無いときだけ非 0。

set -u -o pipefail

usage="usage: merge-only-check.sh --head <commit> --base <branch> [--prev <commit>] [--run-dir <absolute path>]"
head=""
base=""
prev=""
run_dir="${HARNESS_RUN_DIR:-}"
while [ $# -gt 0 ]; do
  case "$1" in
    --head) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; head="$2"; shift 2 ;;
    --base) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; base="$2"; shift 2 ;;
    --prev) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; prev="$2"; shift 2 ;;
    --run-dir) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; run_dir="$2"; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
head="$(printf '%s' "$head" | tr 'A-F' 'a-f')"
prev="$(printf '%s' "$prev" | tr 'A-F' 'a-f')"
if ! [[ "$head" =~ ^[0-9a-f]{7,64}$ ]]; then
  echo "Error: --head must be a commit (7 to 64 hex digits), got '${head}' ($usage)" >&2
  exit 2
fi
if [ -z "$base" ] || [[ "$base" == -* ]] || ! [[ "$base" =~ ^[A-Za-z0-9._/-]+$ ]]; then
  echo "Error: --base must be a branch name, got '${base}' ($usage)" >&2
  exit 2
fi
if [ -n "$prev" ] && ! [[ "$prev" =~ ^[0-9a-f]{7,64}$ ]]; then
  echo "Error: --prev must be a commit (7 to 64 hex digits), got '${prev}' ($usage)" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi

prev_outcome=""
emit() {
  # emit <outcome> <reason> <merge_commits> <detail>
  jq -n --arg outcome "$1" --arg reason "$2" --arg head "$head" --arg prev "$prev" --arg prev_outcome "$prev_outcome" \
    --argjson commits "$3" --arg detail "$4" \
    '{outcome: $outcome, reason: $reason, head_sha: $head, previous_sha: $prev, previous_outcome: $prev_outcome, merge_commits: $commits, detail: $detail}'
  exit 0
}

# 1. 前に確かめた先頭と結果を、実行の記録から読む（--prev があれば先頭だけを使う）。
if [ -z "$prev" ]; then
  if [ -z "$run_dir" ] || [ ! -f "${run_dir}/events.jsonl" ]; then
    emit unknown no_record 0 "実行の記録（events.jsonl）を読めないので、前に Linux の CI を確かめた先頭を知らない。"
  fi
  rec="$(jq -c -R 'fromjson? | select(.type == "step_finished" and .step_finished.step == "linux-ci" and (.step_finished.output != null) and ((.step_finished.interrupted // false) | not) and ((.step_finished.cancelled // false) | not)) | .step_finished.output' "${run_dir}/events.jsonl" 2>/dev/null | tail -n 1)"
  if [ -z "$rec" ]; then
    emit unknown no_record 0 "同じ実行に、終わった linux-ci の記録が無い（前に Linux の CI を確かめた先頭が無い）。"
  fi
  prev="$(jq -r '.commit_sha // ""' <<<"$rec" 2>/dev/null | tr 'A-F' 'a-f')"
  prev_outcome="$(jq -r '.outcome // ""' <<<"$rec" 2>/dev/null)"
  if ! [[ "$prev" =~ ^[0-9a-f]{7,64}$ ]]; then
    emit unknown no_record 0 "最後の linux-ci の記録の commit_sha を読めない。"
  fi
  case "$prev_outcome" in
    passed | not_needed | disabled) ;;
    failed | unverified | failed_no_log | skipped_no_ci)
      emit not_merge_only previous_result_unusable 0 "前に Linux の CI を確かめた先頭 ${prev} の結果が ${prev_outcome} なので、確かめ済みとは言えない。" ;;
    *) emit unknown no_record 0 "最後の linux-ci の記録の outcome（'${prev_outcome}'）を読めない。" ;;
  esac
fi

# 2. 先頭と宛先を読む。
if ! prev_full="$(git rev-parse --verify -q "${prev}^{commit}" 2>/dev/null)"; then
  emit unknown commit_unreadable 0 "前の先頭 ${prev} のコミットをこの作業ツリーで読めない。"
fi
if ! head_full="$(git rev-parse --verify -q "${head}^{commit}" 2>/dev/null)"; then
  emit unknown commit_unreadable 0 "今の先頭 ${head} のコミットをこの作業ツリーで読めない。"
fi
ref="refs/remotes/origin/${base}"
# 宛先の最新を取り直す。取れなければ古い追跡ブランチで判定しない（履歴が書き換わっていると誤って取り込みだけと見なす）ので、見分けられないとして待つ側へ回す。
if ! GIT_TERMINAL_PROMPT=0 git fetch -q origin "+refs/heads/${base}:${ref}" >/dev/null 2>&1; then
  emit unknown base_fetch_failed 0 "宛先 origin/${base} を取得できないので、取り込みだけかを見分けられない。"
fi
if ! base_full="$(git rev-parse --verify -q "${ref}^{commit}" 2>/dev/null)"; then
  emit unknown base_unreadable 0 "宛先 origin/${base} のコミットを読めない。"
fi
if [ "$prev_full" = "$head_full" ]; then
  emit merge_only same_head 0 "今の先頭は、前に Linux の CI を確かめた先頭と同じ。"
fi
if ! git merge-base --is-ancestor "$prev_full" "$head_full" 2>/dev/null; then
  emit unknown not_descendant 0 "前の先頭 ${prev} が今の先頭 ${head} の祖先でない（履歴が書き換わった）ので、見分けられない。"
fi
# 3. 足された PR 側のコミット（宛先の履歴に含まれないもの）を 1 つずつ確かめる。
if ! added="$(git rev-list "${prev_full}..${head_full}" "^${base_full}" 2>/dev/null)"; then
  emit unknown commit_unreadable 0 "前の先頭から今の先頭までのコミットを読めない。"
fi
merges=0
for c in $added; do
  parents="$(git rev-list --parents -n 1 "$c" 2>/dev/null)" || emit unknown commit_unreadable 0 "コミット ${c} を読めない。"
  # shellcheck disable=SC2086
  set -- $parents
  shift
  if [ "$#" -ne 2 ]; then
    emit not_merge_only not_a_merge "$merges" "足されたコミット ${c} は、親が 2 つのマージではない（親が $# 個）。取り込み以外の変更を含む。"
  fi
  p1="$1"
  p2="$2"
  if ! git merge-base --is-ancestor "$p2" "$base_full" 2>/dev/null; then
    emit not_merge_only parent_not_in_base "$merges" "マージ ${c} の取り込んだ側の親 ${p2} が、宛先 origin/${base} の履歴に含まれない。"
  fi
  merged_out="$(git merge-tree --write-tree "$p1" "$p2" 2>/dev/null)"
  rc=$?
  if [ "$rc" -eq 1 ]; then
    emit not_merge_only merge_conflicts "$merges" "マージ ${c} の 2 つの親は、git だけでは衝突なしにマージできない（衝突を人か AI が直したマージ）。"
  fi
  merged_tree="$(head -n 1 <<<"$merged_out")"
  if [ "$rc" -ne 0 ] || ! [[ "$merged_tree" =~ ^[0-9a-f]{40,64}$ ]]; then
    emit unknown merge_tree_unsupported "$merges" "git merge-tree --write-tree で ${c} の 2 つの親をマージできない（git が古い・読めない）ので、見分けられない。"
  fi
  if [ "$merged_tree" != "$(git rev-parse "${c}^{tree}" 2>/dev/null)" ]; then
    emit not_merge_only manual_changes "$merges" "マージ ${c} の中身が、git が機械だけでマージした結果と違う（手の変更が混ざっている）。"
  fi
  merges=$((merges + 1))
done
emit merge_only merge_only "$merges" "前に Linux の CI を確かめた先頭 ${prev} から今の先頭 ${head} までに足されたのは、衝突の無い取り込みのマージ ${merges} 件だけ。"
