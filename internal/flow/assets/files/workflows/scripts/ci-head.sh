#!/bin/bash
# ci-head.sh --always <true|false>
#
# 実装のフローの linux-ci へ渡す先頭のコミットを、作業ツリーの HEAD から読む（git だけ）。--always は ci から受けた値をそのまま返す（linux-ci へ渡す）。
# 決めるステップ（ci-decide）は、時間切れ・誤りのときも ci へ進めるので、その出力を linux-ci が読むことは定義の検査が断る。
# 一方、publish の head_sha は、レビュー待ちの後に取り込んだ先頭を push した道（land-push）では古い。
# どの道から ci・linux-ci へ来ても、必ず成功して通るこのステップが、今の先頭（push 済みの作業ブランチの HEAD）を渡す。
# 結果は常に ok（読めないときだけ非 0）。

set -u -o pipefail
usage="usage: ci-head.sh --always <true|false>"
always=""
while [ $# -gt 0 ]; do
  case "$1" in
    --always) if [ $# -lt 2 ]; then echo "Error: $1 needs a value ($usage)" >&2; exit 2; fi; always="$2"; shift 2 ;;
    *) echo "Error: unknown argument '$1' ($usage)" >&2; exit 2 ;;
  esac
done
if [ "$always" != "true" ] && [ "$always" != "false" ]; then
  echo "Error: --always must be true or false, got '${always}' ($usage)" >&2
  exit 2
fi
if ! command -v jq >/dev/null 2>&1; then
  echo "Error: jq is required but was not found in PATH" >&2
  exit 1
fi
if ! sha="$(git rev-parse --verify -q 'HEAD^{commit}' 2>/dev/null)" || [ -z "$sha" ]; then
  echo "Error: cannot read HEAD of the working tree" >&2
  exit 1
fi
jq -n --arg sha "$sha" --arg always "$always" '{outcome: "ok", head_sha: $sha, always: $always}'
