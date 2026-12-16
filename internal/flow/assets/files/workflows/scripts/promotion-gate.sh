#!/bin/bash
# reflect の head に対する昇格前の検査。既存のリポジトリ宣言を使う。
# stdout はステップの結果だけ。コマンドの出力は stderr の run ログに残す。
set -eu -o pipefail

source_kind="" base="" head="" detail=""
while [ "$#" -gt 0 ]; do
  [ "$#" -ge 2 ] || exit 2
  case "$1" in
    --source) source_kind="$2" ;;
    --base) base="$2" ;;
    --detail) detail="$2" ;;
    *) echo "unknown argument: $1" >&2; exit 2 ;;
  esac
  shift 2
done
# emit <result> <message> [<failure_excerpt>]: 落ちた出力の末尾（4000 バイトまで）は failure_excerpt に載せる（昇格前の検査の待ちの詳細。直すステップへ渡す）。
emit() {
  jq -n --arg result "$1" --arg ref "$head" --arg message "$2" --arg excerpt "${3:-}" \
    '{result: $result, verified_ref: $ref, message: $message, failure_excerpt: $excerpt}'
}
if [ "$source_kind" = pr ]; then
  emit pass "$detail"
  exit 0
fi
if [ "$source_kind" != integration ]; then
  echo "invalid integration source" >&2; exit 2
fi

# 旧 core の検査と同様、運用中のワークスペースや別の Git 作業ツリーを指す環境を渡さない。
for name in ${!FLYWHEEL_@}; do unset "$name"; done
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR
if git symbolic-ref -q HEAD >/dev/null; then
  echo "promotion gate requires the detached reflect worktree" >&2; exit 1
fi
clean() {
  local status
  status="$(git status --porcelain --untracked-files=all)" || return 1
  [ -z "$status" ]
}

head="$(git rev-parse --verify HEAD)"
if ! clean; then
  # 直すステップが未コミットの変更・追跡していないファイルを残したときも、待ちへ戻れるよう fail で返す（検査は回さない）。
  emit fail "promotion gate requires a clean worktree" "作業ツリーがきれいでない（直した内容をコミットし、成果物を残さないこと）:
$(git status --porcelain --untracked-files=all | head -c 3000)"
  exit 0
fi

if [ -n "${HARNESS_WORKSPACE_QUALITY_GATE:-}" ]; then
  out="$(bash "$(dirname "$0")/workspace-quality-gate.sh" promotion "$base")"
  printf '%s\n' "$out" >&2
  # 検査した実際の HEAD を残す。land が承認された PR の先頭と照合する。
  jq --arg detail "$detail" --arg head "$head" '
    {result: (if .result == "pass" and .commit_sha == $head then "pass" else "fail" end),
     verified_ref: $head,
     failure_excerpt: (if .result == "pass" and .commit_sha == $head then "" else (.failure_excerpt // "" | .[-4000:]) end),
     message: (if .result == "pass" and .commit_sha == $head then ($detail + "\n昇格前の品質検査が通過した（" + $head + "）。") else "ワークスペースの昇格前品質検査が失敗した、または検査した先頭が異なる" end),
     declaration: .declaration, gates: .gates}' <<<"$out"
  exit 0
fi

decl=".claude-harness/promotion-gate.json"
if ! git cat-file -e "$head:$decl" 2>/dev/null; then
  # 専用宣言の無い既存リポジトリでは、従来の reflect の品質検査をここで回す。
  out="$(bash "$(dirname "$0")/quality-gate.sh" --base "$base")"
  printf '%s\n' "$out" >&2
  if [ "$(jq -r '.result' <<<"$out")" = pass ]; then
    emit pass "$detail
昇格専用の宣言が無いため、従来の品質検査を実施し、通過した。"
  else
    emit fail "no promotion declaration; existing quality gate did not pass" "$(jq -r '.failure_excerpt // .message // ""' <<<"$out" | tail -c 4000)"
  fi
  exit 0
fi
declaration="$(git cat-file blob "$head:$decl")"
if ! jq -s -e 'length == 1 and (.[0] | type == "object" and keys == ["command"] and (.command | type == "array" and length > 0 and all(.[]; type == "string" and (explode | index(0) == null)) and .[0] != ""))' <<<"$declaration" >/dev/null; then
  echo "invalid promotion gate declaration: $decl" >&2; exit 1
fi
# 引数の配列をそのまま実行（eval や sh -c に組み立てない）。
args=()
while IFS= read -r -d '' arg; do args+=("$arg"); done < <(jq -j '.command[] | ., "\u0000"' <<<"$declaration")
rc=0
out_dir="$(mktemp -d "${TMPDIR:-/tmp}/flywheel-promotion-gate.XXXXXX")"   # 作業ツリーの外（検査が作業ツリーを汚さない確かめに掛からない）
trap 'rm -rf "$out_dir"' EXIT
if [[ "${args[0]}" == */* ]]; then
  command_path="${args[0]}"
else
  command_path="$(type -P "${args[0]}")" || { echo "promotion gate command not found: ${args[0]}" >&2; exit 1; }
fi
if [ ! -f "$command_path" ] || [ ! -x "$command_path" ]; then
  echo "promotion gate command is not executable: $command_path" >&2; exit 1
fi
# 出力はいったんファイルへ受け、終わってから run ログ（stderr）へ流す（検査が残した子プロセスが出力を開いたままでも、終了を待ち続けない）。
"$command_path" "${args[@]:1}" >"$out_dir/out" 2>&1 || rc=$?
cat "$out_dir/out" >&2
if [ "$(git rev-parse HEAD)" != "$head" ] || ! clean; then
  echo "promotion gate changed the checked commit or worktree" >&2; exit 1
fi
if [ "$rc" -eq 0 ]; then
  emit pass "$detail
昇格前の品質検査が通過した（${head}）。"
else
  emit fail "promotion gate failed with exit code $rc" "$(tail -c 4000 "$out_dir/out")"
fi
