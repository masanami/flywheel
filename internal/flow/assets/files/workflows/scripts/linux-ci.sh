#!/bin/bash
# linux-ci.sh --pr <番号> --base <ブランチ> --head <コミット> [--timeout <秒>]
#
# ticket 系のフローの linux-ci（#1536）。Linux だけで壊れうる変更（画面の見た目・疑似端末・子のプロセス・シグナル・時間・並列化）を
# 含む PR は、レビュー待ちの前に、PR の先頭のコミットで Linux の CI（workflow_dispatch）を回し、結果（run の URL・結論・対象のコミット）を
# 記録に残す。完了の検証と、マージの了承の前の確かめが、この記録を読む。flywheel の core は CI を待たない。待つのはこのステップ（委譲先の
# フローの中）だけ。
#
#   1. 「Linux で壊れうる」かを、変更の中身から決定的に見分ける（下の規則）。当たらなければ CI を起動せず not_needed で返す
#   2. 当たるときは、PR の先頭（--head）の run を探す。同じ先頭の run が既にあれば（進行中・成功・失敗）それを使い、無ければ
#      gh workflow run で起動して、新しい run を探す。起動した run の先頭が --head でなければ（起動の間に PR の先頭が動いた）
#      別のコミットの結果は使わず、unverified にする
#   3. run が終わるまで待つ（--timeout 秒。既定 3600。CI は 30〜40 分かかる）。終わらなければ unverified
#
# 見分ける規則（既定。宛先の宣言 .claude-harness/linux-ci.json で上書きできる）:
#   - 変わったパスが paths のどれかに当たる（末尾が / なら前方一致、それ以外は case の glob。* は / も越える）
#   - 追加した行（Markdown を除く）が diff_patterns のどれか（POSIX の拡張正規表現。\b は使えない）に当たる
#   どちらかに当たれば Linux で壊れうる変更とする。
# 宣言の形: {"enabled": <真偽>, "workflow": "<名前>", "paths": [...], "diff_patterns": [...], "timeout_minutes": <整数>}（どれも省略可。
#   省略したキーは既定のまま。paths や diff_patterns を [] にすれば、その規則だけを外せる。enabled が false なら CI を起動しない）。
#   宣言は PR の宛先（origin/<base>）から読む（実装した子が同じ PR の中で宣言を書き換えて外せないように。品質ゲートの宣言と同じ）。
#   宣言が無く、宛先に workflow_dispatch を持つワークフローも無いときは、起動できる CI が無いので not_needed にする。
#   宣言が読めない（JSON でない・形が違う）ときは、既定の規則で続け、detail に書く。
#
# stdout に JSON を 1 つ出す（schemas/linux-ci.json）。outcome は
#   not_needed（当たらない・起動できる CI が無い。起動していない）| passed（run が success）| failed（run が failure。失敗ログを
#   failure_log_excerpt に載せる）| failed_no_log（failure だが失敗ログが空）| unverified（Linux 未確認: 起動できない・run が見つからない・
#   結論が取れない・待ちきれない・success でも failure でもない終わり方・PR の先頭が動いた。止めずに人の判断へ回す）
# 起動できない・結果が取れないことは実行の失敗にしない（unverified で返す）。引数の誤りだけが非 0。
# 環境変数（試験用）: LINUX_CI_POLL_SLEEP（run を探す・待つ間隔の秒。既定 20）、LINUX_CI_DISCOVER_TIMEOUT（起動した run を探す秒。既定 180）。

set -u -o pipefail

decl_path=".claude-harness/linux-ci.json"
excerpt_bytes=4000
usage="usage: linux-ci.sh --pr <number> --base <branch> --head <commit> [--timeout <seconds>]"
pr=""
base=""
head=""
wait_secs=""
while [ $# -gt 0 ]; do
  case "$1" in
    --pr) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; pr="$2"; shift 2 ;;
    --base) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; base="$2"; shift 2 ;;
    --head) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; head="$2"; shift 2 ;;
    --timeout) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; wait_secs="$2"; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
if ! [[ "$pr" =~ ^[1-9][0-9]*$ ]]; then
  echo "Error: --pr must be a positive integer, got '${pr}'" >&2
  exit 2
fi
if [ -z "$base" ] || [[ "$base" == -* ]] || ! [[ "$base" =~ ^[A-Za-z0-9._/-]+$ ]]; then
  echo "Error: --base must be a branch name, got '${base}'" >&2
  exit 2
fi
head="$(printf '%s' "$head" | tr 'A-F' 'a-f')"
if ! [[ "$head" =~ ^[0-9a-f]{7,64}$ ]]; then
  echo "Error: --head must be a commit (7 to 64 hex digits), got '${head}'" >&2
  exit 2
fi
if [ -n "$wait_secs" ] && ! [[ "$wait_secs" =~ ^[1-9][0-9]*$ ]]; then
  echo "Error: --timeout must be a positive integer (seconds), got '${wait_secs}'" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi

poll="${LINUX_CI_POLL_SLEEP:-20}"
if ! [[ "$poll" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then poll=20; fi
discover_secs="${LINUX_CI_DISCOVER_TIMEOUT:-180}"
if ! [[ "$discover_secs" =~ ^[0-9]+$ ]]; then discover_secs=180; fi

default_workflow="CI"
default_timeout_minutes=60
default_paths='["web/", ".github/workflows/", "scripts/", "*.sh", "Makefile", "Dockerfile"]'
default_patterns='["exec\\.Command", "syscall\\.", "os/signal", "signal\\.Notify", "Setpgid", "(^|[^A-Za-z0-9_])pty([^A-Za-z0-9_]|$)", "openpty", "time\\.(Sleep|After|AfterFunc|NewTimer|NewTicker|Tick)\\(", "t\\.Parallel\\(", "runtime\\.GOOS", "/proc/"]'

reasons='[]'
notes=""
branch="$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo "")"

# emit <outcome> <needed:true|false> <run_id> <run_url> <conclusion> <workflow> <detail> <excerpt>
emit() {
  jq -n --arg outcome "$1" --argjson needed "$2" --arg commit "$head" --arg base "$base" --arg branch "$branch" \
    --arg run_id "$3" --arg run_url "$4" --arg conclusion "$5" --arg workflow "$6" --arg detail "$7" --arg excerpt "$8" \
    --argjson reasons "$reasons" \
    '{outcome: $outcome, needed: $needed, commit_sha: $commit, base: $base, branch: $branch, workflow: $workflow,
      run_id: $run_id, run_url: $run_url, conclusion: $conclusion, reasons: $reasons, detail: $detail, failure_log_excerpt: $excerpt}'
}

workflow="$default_workflow"
unverified() {
  # unverified <理由>。Linux 未確認として、止めずに返す。
  echo "linux-ci: $1" >&2
  emit unverified true "${run_id:-}" "${run_url:-}" "${conclusion:-}" "$workflow" "Linux 未確認: $1${notes}" ""
  exit 0
}

# 1. 宛先の宣言（origin/<base>）と、変更の中身。宛先を取り直す（取れなければ手元にある版で続ける。無ければ判定できない）。
ref="refs/remotes/origin/${base}"
GIT_TERMINAL_PROMPT=0 git fetch -q origin "+refs/heads/${base}:${ref}" >&2 || echo "linux-ci: cannot fetch origin/${base}; using the local ref if any" >&2
base_commit="$(git rev-parse --verify -q "${ref}^{commit}")" || { run_id=""; run_url=""; conclusion=""; unverified "宛先 origin/${base} を取得できず、変更が Linux で壊れうるかを判定できない。"; }
head_full="$(git rev-parse --verify -q "${head}^{commit}")" || { run_id=""; run_url=""; conclusion=""; unverified "PR の先頭 ${head} のコミットが手元に無く、変更が Linux で壊れうるかを判定できない。"; }

paths="$default_paths"
patterns="$default_patterns"
timeout_minutes="$default_timeout_minutes"
declared=0
if git cat-file -e "${base_commit}:${decl_path}" 2>/dev/null; then
  declared=1
  decl="$(git cat-file blob "${base_commit}:${decl_path}")"
  if jq -s -e 'length == 1 and (.[0] | type == "object"
      and ((keys - ["enabled", "workflow", "paths", "diff_patterns", "timeout_minutes"]) | length == 0)
      and (if has("enabled") then (.enabled | type == "boolean") else true end)
      and ((.workflow // "x") | type == "string" and length > 0 and test("^[A-Za-z0-9 ._/-]+$"))
      and ((.paths // []) | type == "array" and all(.[]; type == "string" and length > 0))
      and ((.diff_patterns // []) | type == "array" and all(.[]; type == "string" and length > 0))
      and ((.timeout_minutes // 1) | type == "number" and . >= 1 and . == floor))' <<<"$decl" >/dev/null 2>&1; then
    if [ "$(jq -r '.enabled == false' <<<"$decl")" = "true" ]; then
      emit not_needed false "" "" "" "$workflow" "宛先の宣言 ${decl_path} が enabled: false。Linux の CI を起動しない。" ""
      exit 0
    fi
    workflow="$(jq -r --arg d "$default_workflow" '.workflow // $d' <<<"$decl")"
    paths="$(jq -c --argjson d "$default_paths" '.paths // $d' <<<"$decl")"
    patterns="$(jq -c --argjson d "$default_patterns" '.diff_patterns // $d' <<<"$decl")"
    timeout_minutes="$(jq -r --argjson d "$default_timeout_minutes" '.timeout_minutes // $d' <<<"$decl")"
  else
    declared=0
    notes="（宛先の宣言 ${decl_path} が宣言の形になっていないので、既定の規則で判定した）"
  fi
fi
if [ -z "$wait_secs" ]; then
  wait_secs=$((timeout_minutes * 60))
fi

# 宣言が無く、起動できる CI（workflow_dispatch を持つワークフロー）も宛先に無いときは、このリポジトリでは Linux の CI を回せない。
if [ "$declared" -eq 0 ] && [ -z "$notes" ]; then
  has_dispatch=0
  for f in $(git ls-tree -r --name-only "$base_commit" -- .github/workflows 2>/dev/null); do
    if git cat-file blob "${base_commit}:${f}" 2>/dev/null | grep -q 'workflow_dispatch'; then has_dispatch=1; break; fi
  done
  if [ "$has_dispatch" -eq 0 ]; then
    emit not_needed false "" "" "" "$workflow" "宛先 origin/${base} に、起動できる CI（workflow_dispatch を持つワークフロー）も宣言 ${decl_path} も無い。Linux の CI を起動しない。" ""
    exit 0
  fi
fi

match_path() {
  # match_path <パス> <規則>
  local f="$1" e="$2"
  case "$e" in
    */) [[ "$f" == "$e"* ]] ;;
    *) case "$f" in $e) return 0 ;; esac; return 1 ;;
  esac
}

changed="$(git -c core.quotepath=off diff --name-only "${base_commit}...${head_full}")" || { run_id=""; run_url=""; conclusion=""; unverified "宛先との差分を読めず、変更が Linux で壊れうるかを判定できない。"; }

matches=0
add_reason() {
  matches=$((matches + 1))
  if [ "$matches" -le 10 ]; then
    reasons="$(jq -c --arg r "$1" '. + [$r]' <<<"$reasons")"
  fi
}
while IFS= read -r f; do
  [ -n "$f" ] || continue
  while IFS= read -r e; do
    [ -n "$e" ] || continue
    if match_path "$f" "$e"; then add_reason "パス: ${f}（規則 ${e}）"; break; fi
  done < <(jq -r '.[]' <<<"$paths")
done <<<"$changed"

pat_lines="$(jq -r '.[]' <<<"$patterns")"
if [ -n "$pat_lines" ]; then
  word_hits="$(git -c core.quotepath=off diff -U0 "${base_commit}...${head_full}" -- . ':(exclude)*.md' \
    | LINUX_CI_PATTERNS="$pat_lines" awk '
        BEGIN { n = split(ENVIRON["LINUX_CI_PATTERNS"], pats, "\n") }
        /^\+\+\+ / { file = substr($0, 7); next }
        /^\+/ { line = substr($0, 2); for (i = 1; i <= n; i++) if (pats[i] != "" && line ~ pats[i]) { print file "\t" pats[i]; break } }
      ' | sort -u)"
  while IFS=$'\t' read -r f p; do
    [ -n "$f" ] || continue
    add_reason "追加した行: ${f}（語の規則 ${p}）"
  done <<<"$word_hits"
fi

if [ "$matches" -eq 0 ]; then
  emit not_needed false "" "" "" "$workflow" "変更は Linux だけで壊れうるものに当たらない（パスの規則・追加した行の語の規則のどちらにも当たらない）。Linux の CI を起動しない。${notes}" ""
  exit 0
fi

# 2. PR の先頭の run を探す。同じ先頭の run が既にあれば使い（進行中・success・failure）、無ければ起動する。
run_id=""
run_url=""
conclusion=""
list_runs() {
  gh run list --workflow "$workflow" --branch "$branch" --event workflow_dispatch --limit 30 --json databaseId,headSha,status,conclusion,url 2>/dev/null
}
# pick_run <JSON> <除く id の一覧（改行区切り）>: 先頭が head の run のうち、新しいもの（databaseId の最大）を 1 件 JSON で返す。
pick_run() {
  jq -c --arg head "$head_full" --arg skip "$2" '
    ($skip | split("\n") | map(select(length > 0))) as $s
    | [.[] | select(.headSha == $head and ((.databaseId | tostring) as $i | ($s | index($i)) == null))
        | select(.status != "completed" or .conclusion == "success" or .conclusion == "failure")]
    | sort_by(.databaseId) | last // empty' <<<"$1" 2>/dev/null
}

if [ -z "$branch" ] || [ "$branch" = "HEAD" ]; then
  unverified "作業ツリーがブランチの上に無く、起動する先（ref）を決められない。"
fi
before="$(list_runs)" || before=""
if [ -z "$before" ] || ! jq -e 'type == "array"' <<<"$before" >/dev/null 2>&1; then
  unverified "gh で ${workflow} の run の一覧を読めなかった（gh が使えないか、ワークフロー ${workflow} が無い）。"
fi
existing="$(pick_run "$before" "")"
reused=""
if [ -n "$existing" ]; then
  run_id="$(jq -r '.databaseId' <<<"$existing")"
  run_url="$(jq -r '.url' <<<"$existing")"
  reused="（PR の先頭に対する、起動済みの run を使った）"
else
  before_ids="$(jq -r '.[].databaseId' <<<"$before")"
  if ! dispatch_err="$(gh workflow run "$workflow" --ref "$branch" 2>&1)"; then
    unverified "gh workflow run ${workflow} --ref ${branch} に失敗した（権限・ワークフローに workflow_dispatch が無い等）: $(printf '%s' "$dispatch_err" | head -n 1)"
  fi
  start="$(date +%s)"
  while :; do
    cur="$(list_runs)" || cur=""
    if [ -n "$cur" ]; then
      # 起動した run（起動の前に無かったもの）のうち、先頭が head のものを探す。先頭が違う run だけが見えたら、PR の先頭が動いている。
      fresh="$(pick_run "$cur" "$before_ids")"
      if [ -n "$fresh" ]; then
        run_id="$(jq -r '.databaseId' <<<"$fresh")"
        run_url="$(jq -r '.url' <<<"$fresh")"
        break
      fi
      other="$(jq -c --arg skip "$before_ids" '($skip | split("\n") | map(select(length > 0))) as $s
        | [.[] | select((.databaseId | tostring) as $i | ($s | index($i)) == null)] | sort_by(.databaseId) | last // empty' <<<"$cur" 2>/dev/null)"
      if [ -n "$other" ]; then
        run_id="$(jq -r '.databaseId' <<<"$other")"
        run_url="$(jq -r '.url' <<<"$other")"
        unverified "起動した run（${run_url}）の先頭が PR の先頭 ${head_full} と違う（起動の間に PR の先頭が動いた）。別のコミットの結果は使わない。"
      fi
    fi
    if [ $(( $(date +%s) - start )) -ge "$discover_secs" ]; then
      unverified "起動した ${workflow} の run が ${discover_secs} 秒たっても見つからなかった。"
    fi
    sleep "$poll"
  done
fi

# 3. run が終わるまで待つ。
start="$(date +%s)"
status=""
while :; do
  if view="$(gh run view "$run_id" --json status,conclusion,url,headSha 2>/dev/null)" && jq -e 'type == "object" and (.status | type == "string")' <<<"$view" >/dev/null 2>&1; then
    status="$(jq -r '.status' <<<"$view")"
    conclusion="$(jq -r '.conclusion // ""' <<<"$view")"
    url="$(jq -r '.url // ""' <<<"$view")"
    [ -n "$url" ] && run_url="$url"
    if [ "$status" = "completed" ]; then break; fi
  fi
  if [ $(( $(date +%s) - start )) -ge "$wait_secs" ]; then
    conclusion=""
    unverified "run（${run_url}）が ${wait_secs} 秒たっても終わらなかった（または状態を読めなかった。最後に読めた状態: ${status:-不明}）。"
  fi
  sleep "$poll"
done

case "$conclusion" in
  success)
    emit passed true "$run_id" "$run_url" "$conclusion" "$workflow" "Linux の CI（${run_url}）が、PR の先頭 ${head_full} で成功した。${reused}${notes}" ""
    ;;
  failure)
    log="$(gh run view "$run_id" --log-failed 2>/dev/null | tail -c "$excerpt_bytes")"
    if [ -n "$(printf '%s' "$log" | tr -d '[:space:]')" ]; then
      emit failed true "$run_id" "$run_url" "$conclusion" "$workflow" "Linux の CI（${run_url}）が、PR の先頭 ${head_full} で失敗した。${reused}${notes}" \
        "Linux の CI（${run_url}）が失敗した。失敗したジョブのログの末尾:
${log}"
    else
      emit failed_no_log true "$run_id" "$run_url" "$conclusion" "$workflow" "Linux の CI（${run_url}）が、PR の先頭 ${head_full} で失敗したが、失敗ログを取れなかった。${reused}${notes}" ""
    fi
    ;;
  *)
    unverified "run（${run_url}）が success でも failure でもない終わり方をした（結論: ${conclusion:-なし}）。"
    ;;
esac
