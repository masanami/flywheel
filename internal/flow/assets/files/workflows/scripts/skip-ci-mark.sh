#!/bin/bash
# skip-ci-mark.sh --skip_ci <true|false>
#
# ticket-light-v2 の skip-ci-mark。宛先の宣言 .claude-harness/pr-check.json の skip_ci_on_push が真のとき（check-where が skip_ci として渡す）、
# flywheel が作業ブランチへ push しうる先頭のコミット（作業ツリーの HEAD）のメッセージの末尾に [skip ci] の行を足す。
# GitHub は push の先頭のコミットのメッセージを見て、PR の push で走るワークフローを走らせない。claude・gh は呼ばない（git だけ）。
#
# 書き換えてよいのは、次の 3 つにすべて当たるときだけ。中身（ツリー）は変えず、メッセージだけを書き換える（git commit --amend --only）:
#   - まだ push していない（HEAD が origin の作業ブランチに含まれていない。origin に作業ブランチが無いときも、まだ push していない）
#   - マージのコミットでない（親が 1 つ）
#   - メッセージにまだ [skip ci] が無い
# 当たらなかったとき・書き換えに失敗したときは、HEAD を変えずに進み（実行を止めない）、付けなかった理由を reason に残す（その push では CI が走りうる）。
# push はしない（publish・land-push が強制せずに行う）。印は品質ゲート（quality）より前に付けるので、品質ゲートが記録する先頭と push する先頭は同じになる。
#
# stdout に JSON を 1 つ出す（schemas/skip-ci-mark.json）:
#   {"outcome": "ok", "marked": <bool>, "head_before": "<sha>", "head_sha": "<sha>", "reason": "<説明>"}
# 引数の誤り・git が使えないときだけ非 0（runtime は step_error にする）。

set -u -o pipefail

marker="[skip ci]"
usage="usage: skip-ci-mark.sh --skip_ci <true|false>"
skip=""
while [ $# -gt 0 ]; do
  case "$1" in
    --skip_ci)
      if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi
      skip="$2"; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
if [ "$skip" != "true" ] && [ "$skip" != "false" ]; then
  echo "Error: --skip_ci must be true or false, got '${skip}' ($usage)" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi
before="$(git rev-parse --verify -q 'HEAD^{commit}')" || { echo "Error: HEAD is not a commit" >&2; exit 1; }

emit() {
  # emit <marked: true|false> <head_sha> <reason>
  jq -n --argjson marked "$1" --arg before "$before" --arg head "$2" --arg reason "$3" \
    '{outcome: "ok", marked: $marked, head_before: $before, head_sha: $head, reason: $reason}'
  exit 0
}
keep() {
  # keep <理由>: HEAD を変えずに進む。
  echo "skip-ci-mark: $1" >&2
  emit false "$before" "$1"
}

[ "$skip" = "true" ] || emit false "$before" "宣言の skip_ci_on_push が真でない。先頭のコミットを変えない。"

parents="$(git rev-list --parents -n 1 "$before" | wc -w | tr -d ' ')"
if [ "$parents" -gt 2 ]; then
  keep "先頭 ${before} はマージのコミットなので、書き換えない（取り込みの action が作るマージのコミットには、作るときに印が入る）。"
elif [ "$parents" -lt 2 ]; then
  keep "先頭 ${before} の親が 1 つでない（最初のコミット）ので、書き換えない。"
fi

msg="$(git log -1 --format=%B "$before")"
if [[ "$msg" == *"$marker"* ]]; then
  keep "先頭 ${before} のメッセージにすでに ${marker} があるので、書き換えない。"
fi

# 同名のタグがあると --short は heads/<名前> を返すので、完全な ref から接頭辞を外す。
fullref="$(git symbolic-ref -q HEAD)" || keep "作業ツリーがブランチの上に無い（detached HEAD）ので、書き換えない。"
branch="${fullref#refs/heads/}"
if ! [[ "$branch" =~ ^[A-Za-z0-9._/-]+$ ]] || [[ "$branch" == -* ]]; then
  keep "ブランチ名 '${branch}' を扱えないので、書き換えない。"
fi
# 宛先など origin のどのブランチにも含まれている先頭（新しい作業ブランチに作業コミットが無い場合）は、公開済みなので書き換えない。
if [ -n "$(git for-each-ref --count=1 --contains "$before" refs/remotes/origin)" ]; then
  keep "先頭 ${before} はすでに origin のブランチに含まれている（push 済み・公開済み）ので、書き換えない。"
fi
GIT_TERMINAL_PROMPT=0 git ls-remote --exit-code --heads origin "refs/heads/${branch}" >/dev/null 2>&1
case $? in
  0)
    remote_ref="refs/remotes/origin/${branch}"
    if ! GIT_TERMINAL_PROMPT=0 git fetch -q origin "+refs/heads/${branch}:${remote_ref}" >/dev/null 2>&1; then
      keep "origin の作業ブランチ ${branch} を取得できず、先頭が push 済みか確かめられないので、書き換えない。"
    fi
    if git merge-base --is-ancestor "$before" "$remote_ref" 2>/dev/null; then
      keep "先頭 ${before} はすでに origin の作業ブランチ ${branch} に在る（push 済み）ので、書き換えない。新しい push が無いので、この先頭では CI も新しくは走らない。"
    fi
    ;;
  2) : ;; # origin に作業ブランチが無い: まだ push していない
  *) keep "origin へ届かず、先頭が push 済みか確かめられないので、書き換えない。" ;;
esac

tmp="$(mktemp "${TMPDIR:-/tmp}/skip-ci-mark.XXXXXX")" || { echo "Error: cannot create a temporary file" >&2; exit 1; }
trap 'rm -f "$tmp"' EXIT
tree_before="$(git rev-parse "${before}^{tree}")"
# 題名（1 行目）は変えない。末尾の空行は $(...) が落としているので、空行 1 つを挟んで印の行を足す。
printf '%s\n\n%s\n' "$msg" "$marker" >"$tmp"
want="$(printf '%s\n\n%s' "$msg" "$marker")"
if ! amend_err="$(git commit --amend --only --allow-empty -q -F "$tmp" 2>&1)"; then
  # 失敗したとき、HEAD がまだ開始時の先頭なら何も変わっていない。別の更新があっても巻き戻さない。
  keep "メッセージの書き換えに失敗した（リポジトリのフック等。$(printf '%s' "$amend_err" | head -n 1)）ので、書き換えない。"
fi
after="$(git rev-parse --verify -q 'HEAD^{commit}')" || after=""
revert() {
  # このステップ自身が作った先頭（$after）のときだけ、元の先頭へ戻す。
  if [ "$(git rev-parse --verify -q 'HEAD^{commit}')" = "$after" ]; then git reset -q --soft "$before" >/dev/null 2>&1 || true; fi
  keep "$1"
}
[ -n "$after" ] || keep "書き換え後の先頭を読めなかった。"
if [ "$(git rev-parse "${after}^{tree}")" != "$tree_before" ]; then
  revert "書き換えで中身（ツリー）が変わったので、元の先頭へ戻した。"
fi
if [ "$(git log -1 --format=%B "$after" | sed -e :a -e '/^\n*$/{$d;N;ba' -e '}')" != "$want" ]; then
  revert "リポジトリのフック等でメッセージが想定と違う形になった（題名の変更・印の脱落を含む）ので、元の先頭へ戻した。"
fi
emit true "$after" "先頭 ${before} のメッセージの末尾に ${marker} を足した（新しい先頭 ${after}。題名と中身は同じ）。"
