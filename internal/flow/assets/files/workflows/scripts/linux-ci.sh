#!/bin/bash
# linux-ci.sh --pr <番号> --base <ブランチ> --head <コミット> [--timeout <秒>] [--always <true|false>] [--branch <ブランチ>]
#
# ticket 系のフローの linux-ci（#1536）。Linux だけで壊れうる変更（画面の見た目・疑似端末・子のプロセス・シグナル・時間）を
# 含む PR は、レビュー待ちの前に、PR の先頭のコミットで Linux の CI（workflow_dispatch）を回し、結果（run の URL・結論・対象のコミット）を
# 記録に残す。完了の検証と、マージの了承の前の確かめが、この記録を読む。flywheel の core は CI を待たない。待つのはこのステップ（委譲先の
# フローの中）だけ。
#
#   1. 「Linux で壊れうる」かを、変更の中身から決定的に見分ける（下の規則）。CI があるか・宣言で外してあるかを調べる前に行う。
#      当たらなければ CI を起動せず not_needed で返す（needed: false）
#   2. 当たったのに、宣言が enabled: false なら disabled、起動できる CI（対象のワークフローの workflow_dispatch）が宛先に無ければ
#      skipped_no_ci を返す（どちらも needed: true のまま。Linux では確かめていない）
#   3. 当たって起動できるときは、PR の先頭（--head）の run を探す。同じ先頭でいちばん新しい run が進行中か成功ならそれを使う。失敗・取り消し等は
#      使い回さず、gh workflow run で起動して、新しい run を探す（不安定な失敗を同じ先頭で拾い直し続けない。先に落ちた run があったことは、
#      passed の detail に残す）。起動した run の先頭が --head でなければ（起動の間に PR の先頭が動いた）別のコミットの結果は使わず、unverified にする
#   4. run が終わるまで待つ（--timeout 秒。既定は宣言の timeout_minutes〔既定 60、60 まで〕。CI は 30〜40 分かかる）。待ちは、このスクリプトの
#      開始からの経過で数える（ステップの時間切れ 75 分に、判定・起動・run の探索の時間も収める）。終わらなければ unverified
#
# --always true（flywheel#1974）: 下の規則に当たらなくても、当たったものとして扱う（needed: true。理由に「呼び出し元の指定」を残す）。
#   重い機械の検査を、手元の品質ゲートではなく PR の先頭の CI で 1 回回すフロー（ticket-light-v2 で、宛先の宣言 .claude-harness/pr-check.json が
#   where: ci、かつ PR の push では CI が走らないとき）が渡す。宣言の enabled: false・起動できる CI が無いときの扱い（disabled・skipped_no_ci）は変わらない。
#   渡さない・false のときは、今までどおり規則で決める。
#
# --branch <ブランチ>: CI を起動して run を探す先のブランチ。渡さなければ、作業ツリーの今のブランチ（git rev-parse --abbrev-ref HEAD）を使う。
#   作業ツリーが detached（ブランチの上に無い）でも起動できるようにする（上げるフローの作業ツリーは detached。統合ブランチの先頭で CI を回す）。
#   渡さない呼び出しの結果は変わらない。
#
# 見分ける規則（既定。宛先の宣言 .claude-harness/linux-ci.json で上書きできる）:
#   - 変わったパスが paths のどれかに当たる（末尾が / なら前方一致、それ以外は case の glob。* は / も越える）
#   - 追加した行（Markdown を除く）が diff_patterns のどれか（POSIX の拡張正規表現。\b は使えない）に当たる
#   - 追加した行（Markdown と *_test.go を除く）が diff_patterns_non_test のどれかに当たる
#   どれかに当たれば Linux で壊れうる変更とする。宣言ファイル自身の変更は、宣言の paths に関わらず当たる。
# 宣言の形: {"enabled": <真偽>, "workflow": "<名前かファイル名>", "paths": [...], "diff_patterns": [...], "diff_patterns_non_test": [...],
#   "timeout_minutes": <1 以上の数>}（どれも省略可。省略したキーは既定のまま。paths や diff_patterns を [] にすれば、その規則だけを外せる。
#   timeout_minutes は整数に切り捨て、60 を超える値は 60 にする。つまり宣言で短くはできるが、既定より長くはできない）。
#   宣言は PR の宛先（origin/<base>）から読む。実装した子が同じ PR の中で宣言を書き換えても、その PR の判定は変わらない（宛先の版で判定する。
#   品質ゲートの宣言と同じ）。宣言を変える PR は、宣言ファイル自身の変更として当たるので、Linux の CI が回る。そのときは declaration_changed: true と
#   detail に残す（その PR が入ると以後の判定の規則が変わる。成功しても、人が確かめる）。名前の変更も、変更前の名前の削除と変更後の名前の追加として見る。
#   宣言が読めない（JSON でない・形が違う）ときは、既定の規則で続け、detail に書く。
# PR が .github/workflows/ を変えているときは、起動した run は PR の変えたワークフローの定義で走る（宛先の定義ではない）。そのときは
#   workflow_changed: true にし、detail に残す（成功しても、宛先の定義での成功とは言えない）。
#
# stdout に JSON を 1 つ出す（schemas/linux-ci.json）。outcome は
#   not_needed（当たらない。起動していない）| disabled（当たったが宣言が enabled: false）| skipped_no_ci（当たったが起動できる CI が無い）|
#   passed（run が success）| failed（run が failure。失敗ログを failure_log_excerpt に載せる）| failed_no_log（failure だが失敗ログが空）|
#   unverified（Linux 未確認: 起動できない・run が見つからない・結論が取れない・待ちきれない・success でも failure でもない終わり方
#   〔取り消し・startup_failure 等〕・PR の先頭が動いた・判定できない。止めずに人の判断へ回す）
# 起動できない・結果が取れないことは実行の失敗にしない（unverified で返す）。引数の誤りだけが非 0。
# 環境変数（試験用）: LINUX_CI_POLL_SLEEP（run を探す・待つ間隔の秒。既定 20）、LINUX_CI_DISCOVER_TIMEOUT（起動した run を探す秒。既定 180）、LINUX_CI_MINUTE_SECS（1 分を何秒として数えるか。既定 60）。

set -u -o pipefail

step_start="$(date +%s)" # run の待ちは、ここからの経過で打ち切る（ステップの時間切れに、判定・起動・探索の時間も収める）。
decl_path=".claude-harness/linux-ci.json"
excerpt_bytes=4000
usage="usage: linux-ci.sh --pr <number> --base <branch> --head <commit> [--timeout <seconds>] [--always <true|false>] [--branch <branch>]"
pr=""
base=""
head=""
wait_secs=""
always="false"
branch_arg=""
while [ $# -gt 0 ]; do
  case "$1" in
    --pr) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; pr="$2"; shift 2 ;;
    --base) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; base="$2"; shift 2 ;;
    --head) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; head="$2"; shift 2 ;;
    --timeout) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; wait_secs="$2"; shift 2 ;;
    --always) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; always="$2"; shift 2 ;;
    --branch) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; branch_arg="$2"; shift 2 ;;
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
if [ "$always" != "true" ] && [ "$always" != "false" ]; then
  echo "Error: --always must be true or false, got '${always}'" >&2
  exit 2
fi
if [ -n "$branch_arg" ] && { [[ "$branch_arg" == -* ]] || ! [[ "$branch_arg" =~ ^[A-Za-z0-9._/-]+$ ]]; }; then
  echo "Error: --branch must be a branch name, got '${branch_arg}'" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi

poll="${LINUX_CI_POLL_SLEEP:-20}"
if ! [[ "$poll" =~ ^[0-9]+(\.[0-9]+)?$ ]]; then poll=20; fi
minute_secs="${LINUX_CI_MINUTE_SECS:-60}"
if ! [[ "$minute_secs" =~ ^[1-9][0-9]*$ ]]; then minute_secs=60; fi
discover_secs="${LINUX_CI_DISCOVER_TIMEOUT:-180}"
if ! [[ "$discover_secs" =~ ^[0-9]+$ ]]; then discover_secs=180; fi

default_workflow="CI"
default_timeout_minutes=60
max_timeout_minutes=60
default_paths='["web/e2e/", "web/e2e-real/", "web/*.css", ".github/workflows/", ".claude-harness/linux-ci.json", "scripts/", "*.sh", "Makefile", "Dockerfile"]'
default_patterns='["os/signal", "signal\\.Notify", "Setpgid", "Setsid", "SysProcAttr", "syscall\\.Kill", "(^|[^A-Za-z0-9_])pty([^A-Za-z0-9_]|$)", "openpty", "/proc/"]'
default_patterns_non_test='["exec\\.Command", "syscall\\.", "time\\.(Sleep|AfterFunc|NewTimer|NewTicker|Tick)\\(", "runtime\\.GOOS"]'

reasons='[]'
notes=""
workflow_changed=false
declaration_changed=false
needed=false
branch="$branch_arg"
if [ -z "$branch" ]; then
  branch="$(git rev-parse --abbrev-ref HEAD 2>/dev/null || echo "")"
fi
workflow="$default_workflow"
run_id=""
run_url=""
conclusion=""

# emit <outcome> <detail> <excerpt>。needed・workflow_changed・reasons・workflow・run_id・run_url・conclusion は、その時点の値を使う。
emit() {
  jq -n --arg outcome "$1" --argjson needed "$needed" --arg commit "$head" --arg base "$base" --arg branch "$branch" \
    --arg run_id "$run_id" --arg run_url "$run_url" --arg conclusion "$conclusion" --arg workflow "$workflow" --arg detail "$2" --arg excerpt "$3" \
    --argjson reasons "$reasons" --argjson wfc "$workflow_changed" --argjson dc "$declaration_changed" \
    '{outcome: $outcome, needed: $needed, commit_sha: $commit, base: $base, branch: $branch, workflow: $workflow,
      workflow_changed: $wfc, declaration_changed: $dc, run_id: $run_id, run_url: $run_url, conclusion: $conclusion, reasons: $reasons, detail: $detail, failure_log_excerpt: $excerpt}'
}

unverified() {
  # unverified <理由>。Linux 未確認として、止めずに返す。
  echo "linux-ci: $1" >&2
  needed=true # 判定できないときも、壊れうるものとして扱う（当たらないとは言えない）
  emit unverified "Linux 未確認: $1${notes}" ""
  exit 0
}

# git の diff は、利用者の設定（color.ui=always・diff.noprefix・外部の diff・mnemonicPrefix）に左右されない形に固定する。
# 名前の変更は、変更前の名前の削除と変更後の名前の追加として見る（--no-renames。変更前の名前が宣言ファイルでも見落とさない）。
gitdiff() {
  git -c core.quotepath=off diff --no-color --no-ext-diff --no-textconv --no-renames --src-prefix=a/ --dst-prefix=b/ "$@"
}

# 1. 宛先の宣言（origin/<base>）と、変更の中身。宛先を取り直す（取れなければ手元にある版で続ける。無ければ判定できない）。
ref="refs/remotes/origin/${base}"
GIT_TERMINAL_PROMPT=0 git fetch -q origin "+refs/heads/${base}:${ref}" >&2 || echo "linux-ci: cannot fetch origin/${base}; using the local ref if any" >&2
base_commit="$(git rev-parse --verify -q "${ref}^{commit}")" || unverified "宛先 origin/${base} を取得できず、変更が Linux で壊れうるかを判定できない。"
head_full="$(git rev-parse --verify -q "${head}^{commit}")" || unverified "PR の先頭 ${head} のコミットが手元に無く、変更が Linux で壊れうるかを判定できない。"

paths="$default_paths"
patterns="$default_patterns"
patterns_non_test="$default_patterns_non_test"
timeout_minutes="$default_timeout_minutes"
enabled=true
declared=0
if git cat-file -e "${base_commit}:${decl_path}" 2>/dev/null; then
  declared=1
  decl="$(git cat-file blob "${base_commit}:${decl_path}")"
  if jq -s -e 'length == 1 and (.[0] | type == "object"
      and ((keys - ["enabled", "workflow", "paths", "diff_patterns", "diff_patterns_non_test", "timeout_minutes"]) | length == 0)
      and (if has("enabled") then (.enabled | type == "boolean") else true end)
      and ((.workflow // "x") | type == "string" and length > 0 and test("^[A-Za-z0-9 ._/-]+$"))
      and ((.paths // []) | type == "array" and all(.[]; type == "string" and length > 0))
      and ((.diff_patterns // []) | type == "array" and all(.[]; type == "string" and length > 0))
      and ((.diff_patterns_non_test // []) | type == "array" and all(.[]; type == "string" and length > 0))
      and ((.timeout_minutes // 1) | type == "number" and . >= 1))' <<<"$decl" >/dev/null 2>&1; then
    [ "$(jq -r '.enabled == false' <<<"$decl")" = "true" ] && enabled=false
    workflow="$(jq -r --arg d "$default_workflow" '.workflow // $d' <<<"$decl")"
    paths="$(jq -c --argjson d "$default_paths" '.paths // $d' <<<"$decl")"
    patterns="$(jq -c --argjson d "$default_patterns" '.diff_patterns // $d' <<<"$decl")"
    patterns_non_test="$(jq -c --argjson d "$default_patterns_non_test" '.diff_patterns_non_test // $d' <<<"$decl")"
    timeout_minutes="$(jq -r --argjson d "$default_timeout_minutes" --argjson m "$max_timeout_minutes" '(.timeout_minutes // $d) | floor | if . > $m then $m else . end | tostring' <<<"$decl")"
    if [ "$(jq -r --argjson m "$max_timeout_minutes" '(.timeout_minutes // 0) > $m' <<<"$decl")" = "true" ]; then
      notes="${notes}（宣言の timeout_minutes が ${max_timeout_minutes} を超えるので ${max_timeout_minutes} にした）"
    fi
  else
    declared=0
    notes="（宛先の宣言 ${decl_path} が宣言の形になっていないので、既定の規則で判定した）"
  fi
fi
# 宣言ファイル自身の変更は、paths に関わらず当たる（宣言を弱める変更を、Linux の CI を通さずに入れさせない）。
paths="$(jq -c --arg d "$decl_path" 'if index($d) then . else . + [$d] end' <<<"$paths")"
if [ -z "$wait_secs" ]; then
  wait_secs=$((timeout_minutes * minute_secs))
fi

match_path() {
  # match_path <パス> <規則>
  local f="$1" e="$2"
  case "$e" in
    */) [[ "$f" == "$e"* ]] ;;
    *) case "$f" in $e) return 0 ;; esac; return 1 ;;
  esac
}

changed="$(gitdiff --name-only "${base_commit}...${head_full}")" || unverified "宛先との差分を読めず、変更が Linux で壊れうるかを判定できない。"

matches=0
add_reason() {
  matches=$((matches + 1))
  if [ "$matches" -le 10 ]; then
    reasons="$(jq -c --arg r "$1" '. + [$r]' <<<"$reasons")"
  fi
}
while IFS= read -r f; do
  [ -n "$f" ] || continue
  case "$f" in .github/workflows/*) workflow_changed=true ;; esac
  [ "$f" = "$decl_path" ] && declaration_changed=true
  while IFS= read -r e; do
    [ -n "$e" ] || continue
    if match_path "$f" "$e"; then add_reason "パス: ${f}（規則 ${e}）"; break; fi
  done < <(jq -r '.[]' <<<"$paths")
done <<<"$changed"

if [ "$declaration_changed" = true ]; then
  notes="${notes}（PR が宣言 ${decl_path} を変えている。この PR の判定は宛先の版の宣言で行った。この PR が入ると以後の規則が変わるので、人が確かめる）"
fi

# 追加した行の語。hunk の中（@@ の後）の + の行だけを内容として読む（内容が "++ " で始まる行を、ファイルの見出し "+++ " と取り違えない）。
# ファイル名に空白があると、見出しの末尾に TAB が付く。
word_hits="$(gitdiff -U0 "${base_commit}...${head_full}" -- . ':(exclude)*.md' \
  | LINUX_CI_PATTERNS="$(jq -r '.[]' <<<"$patterns")" LINUX_CI_PATTERNS_NON_TEST="$(jq -r '.[]' <<<"$patterns_non_test")" awk '
      BEGIN { n = split(ENVIRON["LINUX_CI_PATTERNS"], pats, "\n"); m = split(ENVIRON["LINUX_CI_PATTERNS_NON_TEST"], npats, "\n") }
      /^diff --git / { inhunk = 0; next }
      /^@@ / { inhunk = 1; next }
      !inhunk && /^\+\+\+ / { file = substr($0, 7); sub(/\t$/, "", file); next }
      inhunk && /^\+/ {
        line = substr($0, 2)
        hit = 0
        for (i = 1; i <= n && !hit; i++) if (pats[i] != "" && line ~ pats[i]) { print file "\t" pats[i]; hit = 1 }
        if (!hit && file !~ /_test\.go$/) for (i = 1; i <= m && !hit; i++) if (npats[i] != "" && line ~ npats[i]) { print file "\t" npats[i]; hit = 1 }
      }
    ' | sort -u)"
while IFS=$'\t' read -r f p; do
  [ -n "$f" ] || continue
  add_reason "追加した行: ${f}（語の規則 ${p}）"
done <<<"$word_hits"

if [ "$matches" -eq 0 ] && [ "$always" = "true" ]; then
  add_reason "呼び出し元の指定: 重い機械の検査を PR の先頭の CI で回す（--always true。変更は Linux だけで壊れうるものの規則には当たらない）"
fi
if [ "$matches" -eq 0 ]; then
  emit not_needed "変更は Linux だけで壊れうるものに当たらない（パスの規則・追加した行の語の規則のどれにも当たらない）。Linux の CI を起動しない。${notes}" ""
  exit 0
fi
needed=true

# 2. 当たった。外してある・起動できる CI が無いときは、起動せずその旨を返す（Linux では確かめていない）。
if [ "$enabled" = false ]; then
  emit disabled "変更は Linux だけで壊れうるものに当たるが、宛先の宣言 ${decl_path} が enabled: false なので、Linux の CI を起動しない（Linux では確かめていない）。${notes}" ""
  exit 0
fi
# 起動対象のワークフロー（名前かファイル名が workflow に一致するもの）が、宛先で workflow_dispatch を持つか。
dispatchable=0
while IFS= read -r f; do
  [ -n "$f" ] || continue
  body_text="$(git cat-file blob "${base_commit}:${f}" 2>/dev/null)" || continue
  wf_name="$(printf '%s\n' "$body_text" | grep -m1 -E '^name:' | sed -E "s/^name:[[:space:]]*//; s/[[:space:]]+#.*\$//; s/[[:space:]]+\$//; s/^[\"']//; s/[\"']\$//")"
  if [ "$wf_name" = "$workflow" ] || [ "$(basename "$f")" = "$workflow" ]; then
    # コメントの行の workflow_dispatch は数えない。
    if printf '%s\n' "$body_text" | grep -v -E '^[[:space:]]*#' | grep -q 'workflow_dispatch'; then dispatchable=1; break; fi
  fi
done < <(git ls-tree -r --name-only "$base_commit" -- .github/workflows 2>/dev/null)
if [ "$dispatchable" -eq 0 ]; then
  emit skipped_no_ci "変更は Linux だけで壊れうるものに当たるが、宛先 origin/${base} に、起動できる CI（ワークフロー ${workflow} の workflow_dispatch）が無いので、Linux の CI を起動しない（Linux では確かめていない）。${notes}" ""
  exit 0
fi
if [ "$workflow_changed" = true ]; then
  notes="${notes}（PR が .github/workflows/ を変えているので、起動する run は PR が変えたワークフローの定義で走る）"
fi

# 3. PR の先頭の run を探す。同じ先頭の進行中か成功の run が既にあれば使い、無ければ起動する。
# gh run list は、一時的な失敗に備えて 1 回だけ読み直す。
list_runs() {
  local out
  out="$(gh run list --workflow "$workflow" --branch "$branch" --event workflow_dispatch --limit 30 --json databaseId,headSha,status,conclusion,url 2>/dev/null)" && jq -e 'type == "array"' <<<"$out" >/dev/null 2>&1 && { printf '%s' "$out"; return 0; }
  sleep "$poll"
  out="$(gh run list --workflow "$workflow" --branch "$branch" --event workflow_dispatch --limit 30 --json databaseId,headSha,status,conclusion,url 2>/dev/null)" && jq -e 'type == "array"' <<<"$out" >/dev/null 2>&1 && { printf '%s' "$out"; return 0; }
  return 1
}
# reusable_run <JSON>: 先頭が head の run のうちいちばん新しいものが、進行中か success なら、それを 1 件返す。失敗・取り消し等は使い回さない
# （新しい run が落ちているのに、古い成功を使わない）。
reusable_run() {
  jq -c --arg head "$head_full" '[.[] | select(.headSha == $head)] | sort_by(.databaseId) | last | select(. != null and (.status != "completed" or .conclusion == "success")) // empty' <<<"$1" 2>/dev/null
}
# prior_failures <JSON>: 先頭が head の、終わって success でない run の URL を（新しい順に 3 件まで）改行で返す。
prior_failures() {
  jq -r --arg head "$head_full" '[.[] | select(.headSha == $head and .status == "completed" and .conclusion != "success")] | sort_by(.databaseId) | reverse | .[:3][] | "\(.url)（\(.conclusion)）"' <<<"$1" 2>/dev/null
}
# new_run <JSON> <除く id の一覧> <same|other>: 起動の前に無かった run のうち、先頭が head（same）・head でない（other）新しい方を 1 件返す。結論は問わない。
new_run() {
  jq -c --arg head "$head_full" --arg skip "$2" --arg want "$3" '
    ($skip | split("\n") | map(select(length > 0))) as $s
    | [.[] | select(((.databaseId | tostring) as $i | ($s | index($i)) == null) and ((.headSha == $head) == ($want == "same")))]
    | sort_by(.databaseId) | last // empty' <<<"$1" 2>/dev/null
}

if [ -z "$branch" ] || [ "$branch" = "HEAD" ]; then
  unverified "作業ツリーがブランチの上に無く、起動する先（ref）を決められない。"
fi
before="$(list_runs)" || unverified "gh で ${workflow} の run の一覧を読めなかった（gh が使えないか、ワークフロー ${workflow} が無い）。"
existing="$(reusable_run "$before")"
reused=""
prior_note=""
if [ -n "$existing" ]; then
  run_id="$(jq -r '.databaseId' <<<"$existing")"
  run_url="$(jq -r '.url' <<<"$existing")"
  reused="（PR の先頭に対する、進行中か成功の run を使った）"
else
  before_ids="$(jq -r '.[].databaseId' <<<"$before")"
  prior="$(prior_failures "$before" | paste -sd '、' -)"
  if [ -n "$prior" ]; then
    prior_note="（同じ先頭で、先に失敗した run があった: ${prior}。起動し直した run の結果を使った）"
  fi
  if ! dispatch_err="$(gh workflow run "$workflow" --ref "$branch" 2>&1)"; then
    unverified "gh workflow run ${workflow} --ref ${branch} に失敗した（権限・ワークフローに workflow_dispatch が無い等）: $(printf '%s' "$dispatch_err" | head -n 1)"
  fi
  start="$(date +%s)"
  while :; do
    cur="$(list_runs)" || cur=""
    if [ -n "$cur" ]; then
      fresh="$(new_run "$cur" "$before_ids" same)"
      if [ -n "$fresh" ]; then
        run_id="$(jq -r '.databaseId' <<<"$fresh")"
        run_url="$(jq -r '.url' <<<"$fresh")"
        break
      fi
      # 起動の後に現れた run が、先頭の違うものだけなら、起動の間に PR の先頭が動いている。
      other="$(new_run "$cur" "$before_ids" other)"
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

# 4. run が終わるまで待つ（スクリプトの開始 step_start からの経過で打ち切る）。
status=""
while :; do
  if view="$(gh run view "$run_id" --json status,conclusion,url,headSha 2>/dev/null)" && jq -e 'type == "object" and (.status | type == "string")' <<<"$view" >/dev/null 2>&1; then
    status="$(jq -r '.status' <<<"$view")"
    conclusion="$(jq -r '.conclusion // ""' <<<"$view")"
    url="$(jq -r '.url // ""' <<<"$view")"
    [ -n "$url" ] && run_url="$url"
    if [ "$status" = "completed" ]; then break; fi
  fi
  if [ $(( $(date +%s) - step_start )) -ge "$wait_secs" ]; then
    conclusion=""
    unverified "run（${run_url}）が ${wait_secs} 秒たっても終わらなかった（または状態を読めなかった。最後に読めた状態: ${status:-不明}）。"
  fi
  sleep "$poll"
done

case "$conclusion" in
  success)
    emit passed "Linux の CI（${run_url}）が、PR の先頭 ${head_full} で成功した。${reused}${prior_note}${notes}" ""
    ;;
  failure)
    log="$(gh run view "$run_id" --log-failed 2>/dev/null | tail -c "$excerpt_bytes")"
    if [ -n "$(printf '%s' "$log" | tr -d '[:space:]')" ]; then
      emit failed "Linux の CI（${run_url}）が、PR の先頭 ${head_full} で失敗した。${reused}${notes}" \
        "Linux の CI（${run_url}）が失敗した。失敗したジョブのログの末尾:
${log}"
    else
      emit failed_no_log "Linux の CI（${run_url}）が、PR の先頭 ${head_full} で失敗したが、失敗ログを取れなかった。${reused}${notes}" ""
    fi
    ;;
  *)
    unverified "run（${run_url}）が success でも failure でもない終わり方をした（結論: ${conclusion:-なし}）。"
    ;;
esac
