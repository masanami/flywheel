#!/bin/bash
# quality-gate.sh --base <ブランチ>
#
# ticket ワークフローの quality（#326）。push するコミットに対して品質ゲートを機械で回し、結果をコミットの SHA と一緒に返す。
#   1. 作業ツリーに未コミットの変更が無いことを確かめ、HEAD を控える（検査したものとコミットを一致させる）
#   2. 宣言 .claude-harness/quality-gate.json を PR の宛先（origin/<base>）から読む。作業ツリーからは読まない
#      （実装した子が同じ PR の中で宣言を書き換えてゲートを弱められないようにするため。宣言を足す PR 自身では効かない）。
#      宛先に無いときだけ、利用者の home の <根>/<owner>/<repo>/quality-gate.json を読む（読む順・置き場・守り方は自分の置き場の
#      lib/declarations.sh。プラグイン側の lib は使わない。run の始めに控えた sha256 と違えば止まる）。
#      ワークスペースの品質検査（HARNESS_WORKSPACE_QUALITY_GATE）が在れば、宛先も home も読まずにそちらで回す
#   3. 宣言の lint・typecheck・test を plugin/scripts/quality-check-runner.sh に --auto-fix なしで渡す（コミットの後に作業ツリーを変えない）
#   4. 実行の後も HEAD と作業ツリーが変わっていないことを確かめる
#
# 宣言の形: {"lint": "<コマンド>", "typecheck": "<コマンド>", "test": "<コマンド>"}（どれも省略可。値は runner と同じ約束:
# シェルを介さず、plugin/scripts/config/command-allowlist.txt に載った実行系だけ）。このリポジトリでは {"test": "make check"}。
# ゲートの値は {"cmd": "<コマンド>", "dir": "<ディレクトリ>"} でもよく、最上位の "dir" は全ゲートの既定（ゲートの dir が優先。
# claude-harness 5.6.0 の #436 と同じ規則）。dir はリポジトリのルートからの相対パスで、実行の前に検査する（'..'・絶対パス・'~'・
# 実在しない・ディレクトリでない・リンクで外へ出るものは、どのゲートも走らせずに undeclared）。dir を含む宣言は runner に
# --<ゲート>-dir で渡し、claude-harness プラグイン 5.6.0 以上を求める（足りなければ undeclared。dir の無い宣言は版を問わない）。
# dir のある宣言では、どちらにも dir が無いゲートはルート（"."）で実行し、記録（gates.gates.<名前>.dir）に実行したディレクトリが残る。
#
# stdout に JSON を 1 つ出す（schemas/quality-gate.json）。result は pass | fail | undeclared。ゲートが落ちても exit 0。
#   fail: ゲートが落ちた。failure_excerpt に、落ちたゲートの出力の末尾（4000 バイトまで）を載せる（fix へ渡す）
#   undeclared: 宣言が宛先にも home にも無い・JSON として読めない・知らないキーや形の違う値がある・dir が拒否された・dir に対してプラグインが
#               古い・ゲートが 1 つも走らない（runner の exit 3）・コマンドの形か dir が runner に拒否された（runner の exit 4）。message に直し方を載せる
# 実行のエラー（未コミットの変更・base を取得できない・runner が JSON を返さない・実行中に HEAD や作業ツリーが変わった・
# home の宣言が読めない／run の始めから変わった）は
# stderr に理由を出して非 0 で終わる（runtime は step_error にする。fail-closed）。
# runner の置き場は runtime が HARNESS_SCRIPTS_DIR で渡す。git は PATH のものを使う。
# ゲートのコマンドには、環境変数 HARNESS_PR_BASE で PR の宛先（--base の値）を渡す。
#
# 回し直し（#1901）: 宣言に "rerun"（test と同じ形。落ちた分・済んでいない分だけを回すコマンド）があり、この作業ツリーで前に回した
# 品質ゲートが通らずに終わっていて（落ちた・時間切れ・途中で止まった）、そのときと HEAD が同じなら、test の代わりに rerun を回す
# （lint・typecheck は宣言のまま回す）。何を回すかは、この決まりだけで決める（呼び出し側は指定できない）。前に回した HEAD は
# git の置き場（git rev-parse --git-dir の下の flywheel-quality-gate-last）に控え、通ったら消す。HEAD が違う・控えが無い・
# rerun が無いなら、test を回す。前の結果が古くないこと・足りないときに全部を回すことは、rerun のコマンドの責任。
# 出力の mode は、test を回したら full、rerun を回したら rerun。

set -u -o pipefail

decl_path=".claude-harness/quality-gate.json"
excerpt_bytes=4000
base=""
usage="usage: quality-gate.sh --base <branch>"
while [ $# -gt 0 ]; do
  case "$1" in
    --base)
      if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi
      base="$2"; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
if [ -z "$base" ] || [[ "$base" == -* ]] || ! [[ "$base" =~ ^[A-Za-z0-9._/-]+$ ]]; then
  echo "Error: --base must be a branch name, got '${base}'" >&2
  exit 2
fi
# ゲートのコマンドへ PR の宛先を渡す（PR を作る前に回るので、コマンドは gh や上流の設定から宛先を読めない。
# 宛先で検査の範囲を変えるコマンド〔このリポジトリの make gate-pr〕が読む）。
export HARNESS_PR_BASE="$base"
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi
if [ -n "${HARNESS_WORKSPACE_QUALITY_GATE:-}" ]; then
  exec bash "$(dirname "$0")/workspace-quality-gate.sh" quality "$base"
fi
runner="${HARNESS_SCRIPTS_DIR:-}/quality-check-runner.sh"
if [ -z "${HARNESS_SCRIPTS_DIR:-}" ] || [ ! -f "$runner" ]; then
  echo "Error: quality-check-runner.sh not found (HARNESS_SCRIPTS_DIR='${HARNESS_SCRIPTS_DIR:-}')" >&2
  exit 1
fi
declarations="$(dirname "$0")/lib/declarations.sh"
if [ ! -f "$declarations" ]; then
  echo "Error: lib/declarations.sh not found next to quality-gate.sh ($(dirname "$0"))" >&2
  exit 1
fi
# shellcheck source=lib/declarations.sh
source "$declarations"

# failed_output は runner の stderr から、落ちたゲート（gates.<名前>.status が fail）の区間だけを取り出す。runner はゲートごとに
# `--- <名前>: <コマンド> ---` から `--- <名前> exit: <N> ---` までに出力を書き、1 つが落ちても残りのゲートを実行するので、
# 末尾だけを取ると、後に通ったゲートの出力で落ちたゲートの出力が押し出される。区間が見つからなければ stderr 全体を返す。
failed_output() {
  local gates_json="$1" file="$2" names
  names="$(jq -r '.gates | to_entries[] | select(.value.status == "fail") | .key' <<<"$gates_json" | tr '\n' ' ')"
  local out
  out="$(awk -v names=" ${names}" '
    /^--- [a-z]+: / { label = substr($2, 1, length($2) - 1); inside = (index(names, " " label " ") > 0) }
    inside { print }
    /^--- [a-z]+ exit: [0-9]+ ---$/ { inside = 0 }
  ' "$file")"
  if [ -n "$out" ]; then
    printf '%s\n' "$out"
  else
    cat "$file"
  fi
}

# DIR_MIN_PLUGIN は gate の dir を runner へ渡せる claude-harness プラグインの最小の版（claude-harness#436）。
# flywheel が受けるプラグインの下限（internal/flow/plugin.go の PluginMin）とは別で、dir のある宣言のときだけ求める。
DIR_MIN_PLUGIN="5.6.0"

# semver_ge <版> <下限> は、版 X.Y.Z[-pre][+build] が下限以上なら 0。build は比較に使わず、pre の付く版は同じ X.Y.Z の無印より小さい。
# 版として読めなければ 2（呼び出し側で fail-closed にする）。
semver_ge() {
  local v="${1%%+*}" min="$2" pre="" i
  local -a vn mn
  case "$v" in *-*) pre="${v#*-}"; v="${v%%-*}" ;; esac
  [[ "$v" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || return 2
  IFS=. read -r -a vn <<<"$v"
  IFS=. read -r -a mn <<<"$min"
  for i in 0 1 2; do
    if [ "$((10#${vn[$i]}))" -gt "$((10#${mn[$i]}))" ]; then return 0; fi
    if [ "$((10#${vn[$i]}))" -lt "$((10#${mn[$i]}))" ]; then return 1; fi
  done
  [ -z "$pre" ]
}

# plugin_version は解決したプラグインの版を出す。runtime が HARNESS_PLUGIN_VERSION で渡す値を使い、無ければ HARNESS_SCRIPTS_DIR（<プラグイン>/scripts）
# の隣の .claude-plugin/plugin.json の version を読む（internal/flow/plugin.go の ResolvePlugin と同じ置き場）。読めなければ何も出さず 1。
plugin_version() {
  local v="${HARNESS_PLUGIN_VERSION:-}" manifest
  if [ -z "$v" ]; then
    manifest="${HARNESS_SCRIPTS_DIR}/../.claude-plugin/plugin.json"
    [ -f "$manifest" ] && v="$(jq -r '.version // empty' "$manifest" 2>/dev/null)"
  fi
  [ -n "$v" ] || return 1
  printf '%s' "$v"
}

# check_gate_dir は dir（リポジトリのルートからの相対パス）を検査する（claude-harness の plugin/scripts/quality-check-runner.sh の
# resolve_gate_dir と同じ規則。fail-closed）。違反なら 1 を返し GATE_DIR_ERROR に理由を入れる。
# リンクの解決は `cd -P` と `pwd -P` で行う（macOS にも Linux にもある。realpath・readlink -f には頼らない）。
check_gate_dir() {
  local dir="$1" top real_top real
  GATE_DIR_ERROR=""
  case "$dir" in
    "")
      GATE_DIR_ERROR="the directory is empty"; return 1 ;;
    /*)
      GATE_DIR_ERROR="the directory must be relative to the repository root, not an absolute path"; return 1 ;;
    "~"*)
      GATE_DIR_ERROR="the directory must be relative to the repository root ('~' is not expanded)"; return 1 ;;
    ..|../*|*/..|*/../*)
      GATE_DIR_ERROR="the directory must not contain a '..' component"; return 1 ;;
  esac
  if [[ "$dir" == *[[:cntrl:]]* ]]; then
    GATE_DIR_ERROR="the directory must not contain control characters"
    return 1
  fi
  top="$(git rev-parse --show-toplevel 2>/dev/null)" || top=""
  if [ -z "$top" ]; then
    GATE_DIR_ERROR="not inside a git work tree; the directory is relative to the repository root"
    return 1
  fi
  real_top="$(cd -P -- "$top" 2>/dev/null && pwd -P)" || real_top=""
  if [ -z "$real_top" ]; then
    GATE_DIR_ERROR="cannot resolve the repository root '${top}'"
    return 1
  fi
  if [ ! -d "${real_top}/${dir}" ]; then
    GATE_DIR_ERROR="'${dir}' does not exist or is not a directory under the repository root '${real_top}'"
    return 1
  fi
  real="$(cd -P -- "${real_top}/${dir}" 2>/dev/null && pwd -P)" || real=""
  if [ -z "$real" ]; then
    GATE_DIR_ERROR="cannot enter '${dir}' under the repository root '${real_top}'"
    return 1
  fi
  case "$real" in
    "$real_top" | "$real_top"/*) ;;
    *)
      GATE_DIR_ERROR="'${dir}' resolves to '${real}', which is outside the repository root '${real_top}'"
      return 1 ;;
  esac
  return 0
}

# tree_state は HEAD と、未コミットの変更（追跡外のファイルを含む。.gitignore のものは除く）の一覧。
tree_state() {
  git rev-parse HEAD && git status --porcelain --untracked-files=all
}

head="$(git rev-parse --verify -q HEAD)" || { echo "Error: cannot read HEAD in $(pwd)" >&2; exit 1; }
before="$(tree_state)" || { echo "Error: cannot read the working tree state" >&2; exit 1; }
if [ -n "$(git status --porcelain --untracked-files=all)" ]; then
  echo "Error: the working tree has uncommitted changes; the quality gate checks a commit, so commit them first:" >&2
  git status --short --untracked-files=all >&2
  exit 1
fi

# 宣言は PR の宛先の最新から読む（remote の base を取り直す。取れなければ古い版で黙って続けない）。
ref="refs/remotes/origin/${base}"
if ! git fetch -q origin "+refs/heads/${base}:${ref}" >&2; then
  echo "Error: cannot fetch the base '${base}' from origin" >&2
  exit 1
fi
base_commit="$(git rev-parse --verify -q "${ref}^{commit}")" || { echo "Error: ${ref} is not a commit" >&2; exit 1; }

# 宣言は 宛先 → home の順に読む（lib/declarations.sh）。読めない・home の宣言が run の始めから変わったときは止まる（fail-closed）。
decl_read quality-gate.json "$base_commit" || exit 1
decl="$DECL_CONTENT"
decl_sha="$DECL_SHA256"
decl_source="$DECL_SOURCE"
# 記録の path は、宛先から読んだ（・どちらにも無い）ときはリポジトリの中のパス、home から読んだときは絶対パス。
where="origin/${base}（${base_commit}）の ${decl_path}"
if [ "$decl_source" = "home" ]; then
  decl_record_path="$DECL_HOME_PATH"
  where="home の ${DECL_HOME_PATH}（origin/${base}〔${base_commit}〕に宣言が無いため）"
else
  decl_record_path="$decl_path"
fi

mode="full"
emit() {
  # emit <result> <decl_sha256> <gates JSON または null> <failure_excerpt> <message>
  jq -n --arg result "$1" --arg sha "$head" --arg base "$base" --arg source "$decl_source" \
    --arg path "$decl_record_path" --arg ref "origin/${base}" --arg commit "$base_commit" --arg dsha "$2" \
    --argjson gates "$3" --arg excerpt "$4" --arg message "$5" --arg mode "$mode" \
    '{result: $result, mode: $mode, commit_sha: $sha, base: $base,
      declaration: {source: $source, path: $path, ref: $ref, commit: $commit, sha256: $dsha},
      gates: $gates, failure_excerpt: $excerpt, message: $message}'
}

if [ -n "$DECL_HOME_PATH" ]; then
  home_hint="利用者の home（${DECL_HOME_PATH}）"
else
  home_hint='利用者の home（~/.claude-harness/repos/<owner>/<repo>/quality-gate.json。origin の URL から <owner>/<repo> を求められないリポジトリでは読まない）'
fi
how_to="宣言を置く（例: {\"test\": \"make check\"}。値はシェルを介さずに実行され、plugin/scripts/config/command-allowlist.txt に載った実行系だけが通る。下のディレクトリで実行するなら {\"test\": {\"cmd\": \"npm test\", \"dir\": \"web\"}}。dir はリポジトリのルートからの相対パスで、'..'・絶対パス・'~' は使えず、claude-harness プラグイン ${DIR_MIN_PLUGIN} 以上が要る）か、pre-commit 等で同じゲートが既に回るなら、ワークフローの上書き（.claude-harness/overrides/ticket.yaml）で quality を省く（docs/harness-runtime-overrides.md §5.2）。宣言は PR の宛先から読むので、宣言を足すコミットを先に ${base} へ入れてから再実行する。リポジトリにコミットしたくなければ、${home_hint}に置いて新しい run を始める（宛先に宣言が無いときだけ読む）"

if [ "$decl_source" = "none" ]; then
  emit undeclared "" null "" "品質ゲートのコマンドの宣言 ${decl_path} が PR の宛先 origin/${base}（${base_commit}）にも、${home_hint}にも無い。${how_to}"
  exit 0
fi
# JSON の値がちょうど 1 つで、それがオブジェクトであること（複数の値を並べた宣言は、どれを読んだかが曖昧になるので拒否する）。
# ゲートの値は文字列か {"cmd": 文字列, "dir": 文字列（省略可）}。最上位の dir は文字列。
if ! jq -s -e 'length == 1 and (.[0] | type == "object"
      and ((keys - ["lint", "typecheck", "test", "rerun", "dir"]) | length == 0)
      and ((has("dir") | not) or (.dir | type == "string"))
      and all(to_entries[] | select(.key != "dir") | .value;
              type == "string"
              or (type == "object" and ((keys - ["cmd", "dir"]) | length == 0)
                  and (.cmd | type == "string") and ((has("dir") | not) or (.dir | type == "string")))))' <<<"$decl" >/dev/null 2>&1; then
  emit undeclared "$decl_sha" null "" "${where} が宣言の形になっていない（JSON のオブジェクト 1 つで、キーは lint・typecheck・test・rerun と既定の dir、ゲートの値は文字列か {\"cmd\": 文字列, \"dir\": 文字列}、dir は文字列）。${how_to}"
  exit 0
fi

# dir は最上位とゲートごとの全部を、どのゲートも走らせる前に検査する（1 つでも外れたら undeclared）。末尾の改行も値のうち
# （$(...) に削らせない。制御文字を含む dir は check_gate_dir が拒否する）。
# 回し直し（#1901）: 前に回した品質ゲートが通らずに終わっていて、そのときと HEAD が同じなら、test を rerun に置き換える。
marker=""
if git_dir="$(git rev-parse --absolute-git-dir 2>/dev/null)" && [ -n "$git_dir" ]; then
  marker="${git_dir}/flywheel-quality-gate-last"
fi
previous_head=""
if [ -n "$marker" ] && [ -f "$marker" ]; then
  previous_head="$(head -n 1 "$marker" 2>/dev/null)" || previous_head=""
fi
if jq -e 'has("rerun")' <<<"$decl" >/dev/null; then
  if [ -n "$previous_head" ] && [ "$previous_head" = "$head" ]; then
    mode="rerun"
    decl="$(jq -c '.test = .rerun | del(.rerun)' <<<"$decl")"
    echo "quality-gate: the previous run on ${head} did not pass; running the rerun command instead of test" >&2
  else
    decl="$(jq -c 'del(.rerun)' <<<"$decl")"
  fi
fi

has_dir="false"
dir_labels=()
dir_values=()
if jq -e 'has("dir")' <<<"$decl" >/dev/null; then
  has_dir="true"
  dir_labels+=("最上位")
  dir_values+=("$(jq -j '.dir' <<<"$decl"; printf x)")
fi
for gate in lint typecheck test; do
  if jq -e --arg g "$gate" '(.[$g] | type) == "object" and (.[$g] | has("dir"))' <<<"$decl" >/dev/null; then
    has_dir="true"
    dir_labels+=("$gate")
    dir_values+=("$(jq -j --arg g "$gate" '.[$g].dir' <<<"$decl"; printf x)")
  fi
done
for i in ${dir_values[@]+"${!dir_values[@]}"}; do
  d="${dir_values[$i]%x}"
  if ! check_gate_dir "$d"; then
    emit undeclared "$decl_sha" null "" "${where} の ${dir_labels[$i]} の dir（${d}）が拒否された: ${GATE_DIR_ERROR}。dir はリポジトリのルートからの相対パスで、'..'・絶対パス・'~'・実在しないディレクトリ・リンクでリポジトリの外へ出るものは使えない。ゲートは 1 つも実行していない。${how_to}"
    exit 0
  fi
done

# dir を渡せるのは claude-harness プラグイン 5.6.0 以上。dir のある宣言のときだけ求める（dir の無い宣言は、プラグインの対応範囲のままの版で今までどおり）。
if [ "$has_dir" = "true" ]; then
  plugin_ver="$(plugin_version)" || plugin_ver=""
  semver_ge "$plugin_ver" "$DIR_MIN_PLUGIN"
  case $? in
    0) ;;
    1)
      emit undeclared "$decl_sha" null "" "${where} に dir がある。dir には claude-harness プラグイン ${DIR_MIN_PLUGIN} 以上が要るが、入っているのは ${plugin_ver}。プラグインを更新するか、dir を外して宣言を直す。ゲートは 1 つも実行していない。${how_to}"
      exit 0 ;;
    *)
      emit undeclared "$decl_sha" null "" "${where} に dir がある。dir には claude-harness プラグイン ${DIR_MIN_PLUGIN} 以上が要るが、プラグインの版を読めなかった（読んだ値: '${plugin_ver}'）。ゲートは 1 つも実行していない。${how_to}"
      exit 0 ;;
  esac
fi

# 実行するディレクトリは ゲートの dir → 最上位の dir → ルート（"."）の順。dir のある宣言では、実行するゲートすべてに
# --<ゲート>-dir を渡す（runner も同じ規則で実行の前に検査し、違反は exit 4）。dir の無い宣言には渡さない（5.6.0 より前の runner が知らない引数のため）。
args=()
for gate in lint typecheck test; do
  cmd="$(jq -r --arg g "$gate" '.[$g] | if type == "object" then .cmd else (. // "") end' <<<"$decl")"
  if [ -n "$cmd" ]; then
    args+=("--${gate}" "$cmd")
    if [ "$has_dir" = "true" ]; then
      dir="$(jq -j --arg g "$gate" '(if (.[$g] | type) == "object" then .[$g].dir else null end) // .dir // "."' <<<"$decl"; printf x)"
      args+=("--${gate}-dir" "${dir%x}")
    fi
  fi
done

if [ -n "$marker" ]; then
  printf '%s\n' "$head" >"$marker" 2>/dev/null || true   # 通ったら消す。書けなければ、次も test を回すだけ
fi
errf="$(mktemp "${TMPDIR:-/tmp}/quality-gate.XXXXXX")" || { echo "Error: cannot create a temporary file" >&2; exit 1; }
trap 'rm -f "$errf"' EXIT
out="$(bash "$runner" ${args[@]+"${args[@]}"} 2>"$errf")"
rc=$?
cat "$errf" >&2

after="$(tree_state)" || { echo "Error: cannot read the working tree state after the gates" >&2; exit 1; }
if [ "$after" != "$before" ]; then
  echo "Error: the quality gates changed HEAD or the working tree (before: ${head}); the result would not belong to the commit:" >&2
  git status --short --untracked-files=all >&2
  exit 1
fi

gates="null"
if [ -n "$out" ] && jq -e 'type == "object" and has("result")' <<<"$out" >/dev/null 2>&1; then
  gates="$out"
fi
case "$rc" in
  0)
    if [ "$gates" = "null" ] || [ "$(jq -r '.result' <<<"$gates")" != "pass" ]; then
      echo "Error: quality-check-runner.sh exited 0 without a pass result" >&2
      exit 1
    fi
    if [ -n "$marker" ]; then rm -f "$marker"; fi
    emit pass "$decl_sha" "$gates" "" ""
    ;;
  1)
    if [ "$gates" = "null" ] || [ "$(jq -r '.result' <<<"$gates")" != "fail" ]; then
      echo "Error: quality-check-runner.sh exited 1 without a fail result (an argument error?)" >&2
      exit 1
    fi
    emit fail "$decl_sha" "$gates" "$(failed_output "$gates" "$errf" | tail -c "$excerpt_bytes")" ""
    ;;
  3)
    emit undeclared "$decl_sha" "$gates" "" "${where} に、実行するゲート（lint・typecheck・test）が 1 つも無い。何も検査していない状態を通過とは扱わない。${how_to}"
    ;;
  4)
    emit undeclared "$decl_sha" null "" "${where} のコマンドか実行するディレクトリが拒否された: $(tail -c "$excerpt_bytes" "$errf" | tr '\n' ' ')。${how_to}"
    ;;
  *)
    echo "Error: quality-check-runner.sh failed (exit ${rc})" >&2
    exit 1
    ;;
esac
