#!/bin/bash
# 開始時に固定したワークスペースの品質ゲートを、検査対象の作業ツリーで実行する。
# stdout は quality-gate.json の出力。検査のログは stderr。引数は配列のまま渡し、シェル式にしない。
set -eu -o pipefail
kind="${1:?quality or promotion}"
base="${2:?base}"
profile="${HARNESS_WORKSPACE_QUALITY_GATE:?workspace quality gate profile is required}"
unset HARNESS_WORKSPACE_QUALITY_GATE
# テスト対象のプロセスが運用中のストア・別の Git 作業ツリーを指さないようにする。
for name in ${!FLYWHEEL_@}; do unset "$name"; done
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR

case "$kind" in quality|promotion) ;; *) exit 2 ;; esac
if ! jq -e --arg kind "$kind" '
  type == "object" and (.repository | type == "string") and (.path | type == "string")
  and (.sha256 | type == "string" and test("^[0-9a-f]{64}$"))
  and (.[$kind] | type == "array" and length > 0 and all(.[]; type == "array" and length > 0 and
       all(.[]; type == "string" and (explode | index(0) == null)) and .[0] != ""))
' <<<"$profile" >/dev/null; then
  echo "invalid workspace quality gate profile" >&2
  exit 1
fi

head="$(git rev-parse --verify HEAD)"
clean() {
  local status
  status="$(git status --porcelain --untracked-files=all)" || return 1
  [ -z "$status" ] && [ "$(git rev-parse --verify HEAD)" = "$head" ]
}
if ! clean; then
  echo "workspace quality gate requires a clean worktree" >&2
  exit 1
fi

log="$(mktemp "${TMPDIR:-/tmp}/workspace-quality-gate.XXXXXX")"
trap 'rm -f "$log" "$log.fail"' EXIT
results='[]'
overall=pass
count="$(jq -r --arg kind "$kind" '.[$kind] | length' <<<"$profile")"
for ((i=0; i<count; i++)); do
  command_json="$(jq -c --arg kind "$kind" --argjson i "$i" '.[$kind][$i]' <<<"$profile")"
  args=()
  while IFS= read -r -d '' arg; do args+=("$arg"); done < <(jq -j '.[] | ., "\u0000"' <<<"$command_json")
  echo "==> workspace $kind gate $((i+1))/$count: $command_json" >&2
  started="$(date +%s)"
  rc=0
  # cwd は対象の worktree。検査コマンドはユーザーの宣言に従う。
  ( "${args[@]}" ) >"$log" 2>&1 || rc=$?
  elapsed=$(( $(date +%s) - started ))
  cat "$log" >&2
  status=pass
  if [ "$rc" -ne 0 ]; then
    status=fail
    overall=fail
    { printf '%s\n' "gate $((i+1)): $command_json (exit $rc)"; tail -c 4000 "$log"; } >>"$log.fail"
  fi
  result_json="$(jq -cn --argjson argv "$command_json" --arg status "$status" --argjson rc "$rc" --argjson seconds "$elapsed" \
    '{argv: $argv, status: $status, exit_code: $rc, duration_seconds: $seconds}')"
  # 途中の異常終了や後続コマンドの timeout でも完了済みの検査結果を失わない。
  printf 'workspace_gate_result: %s\n' "$result_json" >&2
  results="$(jq -c --argjson command "$result_json" '. + [$command]' <<<"$results")"
  if ! clean; then
    echo "workspace quality gate changed the checked commit or worktree" >&2
    exit 1
  fi
done
excerpt=""
if [ -f "$log.fail" ]; then excerpt="$(tail -c 4000 "$log.fail")"; fi
jq -n --arg result "$overall" --arg head "$head" --arg base "$base" --argjson profile "$profile" \
  --argjson commands "$results" --arg excerpt "$excerpt" '
  {result: $result, commit_sha: $head, base: $base,
   declaration: {source: "workspace", path: $profile.path, ref: ("workspace:" + $profile.repository), commit: "", sha256: $profile.sha256},
   gates: {result: $result, commands: $commands}, failure_excerpt: $excerpt, message: ""}'
