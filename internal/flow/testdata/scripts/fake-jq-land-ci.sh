#!/bin/bash
# テスト用の jq の包み（scripts/land-ci.sh の予約の結果の試験用）。FAKE_JQ_REAL（本物の jq の絶対パス）へそのまま渡す。
# $FAKE_GH_DIR/land-ci.jq があり、呼び出しが land-ci.sh の出力の組み立て（引数に --arg prev がある）のときだけ、中身に従って壊す:
#   garbage → 出力の型に合わない JSON を出して 0 で終わる（スクリプトは 0 で終わる。invalid_output）
#   kill    → 呼び出し元（land-ci.sh）を SIGKILL する（スクリプトが 0 以外で終わる。step_error）
#   hang    → 返らない（ステップの時間切れで、プロセスグループごと止められる。step_timeout）
set -u
mode="$(cat "${FAKE_GH_DIR:-/nonexistent}/land-ci.jq" 2>/dev/null || true)"
case " $* " in
  *" --arg prev "*)
    case "$mode" in
      garbage) echo '{"outcome":"bogus"}'; exit 0 ;;
      kill) kill -9 "$PPID"; exit 1 ;;
      hang) while :; do sleep 1; done ;;
    esac ;;
esac
exec "$FAKE_JQ_REAL" "$@"
