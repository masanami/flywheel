#!/bin/bash
# pr-check-where.sh --base <ブランチ>
#
# ticket-light-v2 の check-where（flywheel#1974）。重い機械の検査（品質ゲートの全体）を、PR の前に手元で回すか、PR の先頭の CI で回すかを、
# PR の宛先の宣言から読んで返す。claude・gh は呼ばない（git だけ）。
#
# 宣言の形: PR の宛先（origin/<base>）の .claude-harness/pr-check.json に {"where": "ci" | "local"}
#   local（既定。宣言が無い・読めない・知らない値のときもこれ）: 手元の品質ゲートを PR の前に回す（CI を持たないプロダクトでは、これが唯一の機械の検査）
#   ci: 手元の品質ゲートを通常は回さず、PR の先頭の CI で 1 回回す（手元の品質ゲートは、取り込みで衝突を解いたときなどだけ回る）
# 宣言は、作業ブランチではなく宛先から読む（実装した子が同じ PR の中で宣言を書き換えても、その PR の判定は変わらない。品質ゲートの宣言と同じ）。
# 宛先を取り直せないとき・宣言が宣言の形でないときは、検査を省く側（ci）へは倒さず local にして、理由を detail と stderr に書く。
# 利用者の home の宣言（~/.claude-harness/repos/…）は読まない（リポジトリの宛先だけ）。
#
# stdout に JSON を 1 つ出す（schemas/pr-check-where.json）:
#   {"outcome": "ok", "where": "ci"|"local", "ci_always": "true"|"false", "declared": <bool>, "detail": "<説明>"}
#   ci_always は、linux-ci へ渡す --always の値（where が ci のとき "true"）。
# 引数の誤り・jq が無いときだけ非 0（runtime は step_error にする）。

set -u -o pipefail

decl_path=".claude-harness/pr-check.json"
usage="usage: pr-check-where.sh --base <branch>"
base=""
while [ $# -gt 0 ]; do
  case "$1" in
    --base)
      if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi
      base="$2"; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
if [ -z "$base" ] || [[ "$base" == -* ]] || ! [[ "$base" =~ ^[A-Za-z0-9._/-]+$ ]]; then
  echo "Error: --base must be a branch name, got '${base}' ($usage)" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi

emit() {
  # emit <where> <declared> <detail>
  local always="false"
  [ "$1" = "ci" ] && always="true"
  jq -n --arg where "$1" --arg always "$always" --argjson declared "$2" --arg detail "$3" \
    '{outcome: "ok", where: $where, ci_always: $always, declared: $declared, detail: $detail}'
  exit 0
}
fallback() {
  # fallback <declared> <理由>。検査を省く側へは倒さない。
  echo "pr-check-where: $2" >&2
  emit local "$1" "$2"
}

ref="refs/remotes/origin/${base}"
if ! GIT_TERMINAL_PROMPT=0 git fetch -q origin "+refs/heads/${base}:${ref}" >/dev/null 2>&1; then
  fallback false "宛先 origin/${base} を取得できないので、${decl_path} を読まずに local（手元の品質ゲート）にする。"
fi
commit="$(git rev-parse --verify -q "${ref}^{commit}")" || fallback false "宛先 origin/${base} のコミットを読めないので、local（手元の品質ゲート）にする。"
if ! git cat-file -e "${commit}:${decl_path}" 2>/dev/null; then
  emit local false "宛先 origin/${base}（${commit}）に ${decl_path} が無い。既定の local（手元の品質ゲートを PR の前に回す）。"
fi
decl="$(git show "${commit}:${decl_path}" 2>/dev/null)" || fallback true "宛先 origin/${base}（${commit}）の ${decl_path} を読めないので、local にする。"
if ! jq -s -e 'length == 1 and (.[0] | type == "object") and ((.[0] | keys - ["where"]) | length == 0)' <<<"$decl" >/dev/null 2>&1; then
  fallback true "宛先 origin/${base}（${commit}）の ${decl_path} が宣言の形でない（{\"where\": \"ci\" | \"local\"}）ので、local にする。"
fi
case "$(jq -c '.where' <<<"$decl")" in
  '"ci"') emit ci true "宛先 origin/${base}（${commit}）の ${decl_path} が where: ci。手元の品質ゲートを通常は回さず、PR の先頭の CI で 1 回回す。" ;;
  '"local"' | null) emit local true "宛先 origin/${base}（${commit}）の ${decl_path} が where: local（か where なし）。手元の品質ゲートを PR の前に回す。" ;;
  *) fallback true "宛先 origin/${base}（${commit}）の ${decl_path} の where が知らない値（$(jq -c '.where' <<<"$decl")）なので、local にする。" ;;
esac
