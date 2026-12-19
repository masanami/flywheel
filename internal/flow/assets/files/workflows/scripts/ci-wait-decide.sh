#!/bin/bash
# ci-wait-decide.sh --base <ブランチ> --head <コミット> [--uses_integration true|false]
#
# 実装のフロー（impl・impl-codex・impl-heavy・impl-heavy-codex）の「この作業で CI（ci・linux-ci）を待つか」を決めるステップ（ci-decide）のスクリプト
# （docs/features/ci-wait-once-before-main.md の機能要件 1・3-1・7）。claude・gh は呼ばない（git と宣言の読み取りだけ）。
# pr-check-where.sh の結果は使わない（宣言を読めないときに local を返し、「宣言が無い」と見分けられないため）。pr-check-where.sh・pr-ci-wait.sh・linux-ci.sh の結果は変えない。
#
# 決める順（上から。判定できないときは、いつも待つ）:
#   a. 今の先頭（--head）が、同じ実行で最後に終わった linux-ci の先頭から、衝突の無い取り込みだけで動いていて、その結果が
#      failed・unverified・failed_no_log・skipped_no_ci のどれでもない（scripts/merge-only-check.sh が merge_only を返す）→ 待たない
#   b. --uses_integration が true でない（宛先が main、または人が選んだほかのブランチ）→ 待つ
#   c. true（宛先は flywheel が作った統合ブランチ）: 宛先の宣言を次の順に読む。
#        1. 宣言を読めない（宛先を取得できない、pr-check.json が宣言の形でない・where が知らない値、ci.json が壊れている、home の宣言が run の途中で変わった）→ 待つ
#        2. pr-check.json が where: ci → 待つ
#        3. ci.json があり、trigger が after-merge でない（per-push・trigger なし・壊れている）→ 待つ
#        4. それ以外（宣言が無い・where: local・trigger: after-merge）→ 待たない（統合先へ入れる作業の既定。main の前に上げるフローがまとめて確かめる）
#      ci.json は宛先（origin/<base>）の .claude-harness/ci.json を読み、宛先に無いときだけ home（~/.claude-harness/repos/<owner>/<repo>/ci.json）を読む（lib/declarations.sh）。
#      pr-check.json は宛先だけを読み、home は読まない。
#
# stdout に JSON を 1 つ出す（schemas/ci-wait-decide.json）。outcome は decision フィールド（wait | skip）。
# 待たない（skip）ときの detail に理由を残す。統合先へ入れる作業では「main の前にまとめて確かめる」旨を書く（linux-ci の結果の種類は増やさない）。
# 引数の誤り・jq が無いときだけ非 0（呼び出し側のフローは、時間切れ・誤りも待つ側 ci へ進める）。

set -u -o pipefail

usage="usage: ci-wait-decide.sh --base <branch> --head <commit> [--uses_integration true|false]"
base=""
head=""
uses_integration=""
while [ $# -gt 0 ]; do
  case "$1" in
    --base) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; base="$2"; shift 2 ;;
    --head) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; head="$2"; shift 2 ;;
    --uses_integration) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; uses_integration="$2"; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
if [ -z "$base" ] || [[ "$base" == -* ]] || ! [[ "$base" =~ ^[A-Za-z0-9._/-]+$ ]]; then
  echo "Error: --base must be a branch name, got '${base}' ($usage)" >&2
  exit 2
fi
head="$(printf '%s' "$head" | tr 'A-F' 'a-f')"
if ! [[ "$head" =~ ^[0-9a-f]{7,64}$ ]]; then
  echo "Error: --head must be a commit (7 to 64 hex digits), got '${head}' ($usage)" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi

integration=false
[ "$uses_integration" = "true" ] && integration=true
deferred_note=""
if [ "$integration" = true ]; then
  deferred_note="統合先へ入れる作業なので、この作業では CI を待たない（main の前にまとめて確かめる。上げるフローが累積の差分で Linux の CI を 1 回回す）。"
fi

emit() {
  # emit <wait|skip> <理由の印> <説明>
  jq -n --arg decision "$1" --arg reason "$2" --arg head "$head" --argjson integration "$integration" --arg detail "$3" \
    '{decision: $decision, reason: $reason, head_sha: $head, uses_integration: $integration, detail: $detail}'
  exit 0
}

# a. 前に Linux の CI を確かめた先頭から、衝突の無い取り込みだけで動いたか。
script_dir="$(cd "$(dirname "$0")" && pwd)"
if [ -f "${script_dir}/merge-only-check.sh" ]; then
  if mo="$(bash "${script_dir}/merge-only-check.sh" --head "$head" --base "$base" 2>/dev/null)" && [ "$(jq -r '.outcome' <<<"$mo" 2>/dev/null)" = "merge_only" ]; then
    emit skip merge_only "前に Linux の CI を確かめた先頭から、衝突の無い取り込みだけで動いた先頭なので、CI を起動も待ちもしない。$(jq -r '.detail' <<<"$mo") ${deferred_note}"
  fi
fi

# b. 統合先を使う実行でなければ待つ。
if [ "$integration" != true ]; then
  emit wait not_integration "宛先は統合先ではない（main か、人が選んだほかのブランチ）ので、レビュー待ちの前に ci・linux-ci を通る。"
fi

# c. 統合先を使う実行: 宛先の宣言を読む。読めなければ待つ。
ref="refs/remotes/origin/${base}"
if ! GIT_TERMINAL_PROMPT=0 git fetch -q origin "+refs/heads/${base}:${ref}" >/dev/null 2>&1; then
  emit wait declaration_unreadable "宛先 origin/${base} を取得できないので、宣言を読めない。作業ごとに CI を待つ側にする。"
fi
if ! commit="$(git rev-parse --verify -q "${ref}^{commit}")"; then
  emit wait declaration_unreadable "宛先 origin/${base} のコミットを読めないので、宣言を読めない。作業ごとに CI を待つ側にする。"
fi

# 宣言の有無は ls-tree で調べる（cat-file -e の失敗は「無い」と「読めない」を区別できず、読めないのに無いと見なして待たない側へ倒れる）。
# 木を読めない → 待つ。エントリが有るのに blob を読めない → 待つ。
decl_present() {
  local out
  out="$(git ls-tree "$commit" -- "$1" 2>/dev/null)" || return 2
  [ -n "$out" ] || return 1
  git cat-file blob "${commit}:$1" >/dev/null 2>&1 || return 2
  return 0
}
for _d in .claude-harness/pr-check.json .claude-harness/ci.json; do
  decl_present "$_d"
  if [ "$?" -eq 2 ]; then
    emit wait declaration_unreadable "宛先 origin/${base}（${commit}）の ${_d} が有るかを読めない。作業ごとに CI を待つ側にする。"
  fi
done

# c-1・c-2: pr-check.json（宛先だけ）。
pc_path=".claude-harness/pr-check.json"
if decl_present "$pc_path"; then
  if ! pc="$(git show "${commit}:${pc_path}" 2>/dev/null)"; then
    emit wait declaration_unreadable "宛先 origin/${base}（${commit}）の ${pc_path} を読めない。作業ごとに CI を待つ側にする。"
  fi
  if ! jq -s -e 'length == 1 and (.[0] | type == "object") and ((.[0] | keys - ["where", "skip_ci_on_push"]) | length == 0) and ((.[0] | has("skip_ci_on_push") | not) or (.[0].skip_ci_on_push | type == "boolean"))' <<<"$pc" >/dev/null 2>&1; then
    emit wait declaration_unreadable "宛先 origin/${base}（${commit}）の ${pc_path} が宣言の形でない。作業ごとに CI を待つ側にする。"
  fi
  case "$(jq -c '.where' <<<"$pc")" in
    '"ci"') emit wait where_ci "宛先の ${pc_path} が where: ci。作業ごとに CI を待つ。" ;;
    '"local"') ;;
    null)
      if jq -e 'has("where")' <<<"$pc" >/dev/null 2>&1; then
        emit wait declaration_unreadable "宛先 origin/${base}（${commit}）の ${pc_path} の where が null。作業ごとに CI を待つ側にする。"
      fi
      ;;
    *) emit wait declaration_unreadable "宛先 origin/${base}（${commit}）の ${pc_path} の where が知らない値（$(jq -c '.where' <<<"$pc")）。作業ごとに CI を待つ側にする。" ;;
  esac
fi

# c-3: ci.json（宛先 → home の順。lib/declarations.sh の読み方のまま）。
if [ ! -f "${script_dir}/lib/declarations.sh" ]; then
  emit wait declaration_unreadable "lib/declarations.sh が無いので、ci.json を読めない。作業ごとに CI を待つ側にする。"
fi
# shellcheck source=lib/declarations.sh
source "${script_dir}/lib/declarations.sh"
decl_read ci.json "$commit" 2>/dev/null
rc=$?
if [ "$rc" -ne 0 ]; then
  emit wait declaration_unreadable "ci.json を読めない（宛先 origin/${base}・home の宣言が読めない、または run の途中で変わった）。作業ごとに CI を待つ側にする。"
fi
if [ "$DECL_SOURCE" != "none" ]; then
  if ! jq -s -e 'length == 1 and (.[0] | type == "object")' <<<"$DECL_CONTENT" >/dev/null 2>&1; then
    emit wait ci_trigger_not_after_merge "ci.json（${DECL_SOURCE}）が JSON のオブジェクト 1 つになっていない。作業ごとに CI を待つ。"
  fi
  if [ "$(jq -c '.trigger' <<<"$DECL_CONTENT")" != '"after-merge"' ]; then
    emit wait ci_trigger_not_after_merge "ci.json（${DECL_SOURCE}）の trigger が after-merge でない（$(jq -c '.trigger' <<<"$DECL_CONTENT")）。作業ごとに CI を待つ。"
  fi
fi

# c-4: 待たない。
emit skip integration_deferred "宛先 origin/${base}（${commit}）の宣言に、作業ごとに待つ印が無い。${deferred_note}"
