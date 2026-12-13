#!/bin/bash
# テスト用の偽の gh（scripts/linux-ci.sh の試験用。本物の GitHub は呼ばない）。FAKE_GH_DIR の下で動く。
#   calls: 受け取った argv（1 呼び出し 1 行。引数は TAB 区切り）
#   workflow run <名前> --ref <ブランチ> → workflow-run.code があればその終了コードで失敗（標準エラーに workflow-run.err）。
#                         無ければ dispatched を作り、run-list.after（無ければ run-list.json）以降の run の一覧が見えるようにする
#   run list ...          → dispatched が無ければ run-list.before（無ければ []）、あれば run-list.after.<n 回目の起動後の呼び出し>、無ければ run-list.after
#                           run-list.code があればその終了コードで失敗
#                           run-list.fail-first があれば、最初の 1 回だけ失敗する
#                           run-head-ref（1 行目: git ディレクトリ、2 行目: 参照）があれば、起動の後の一覧の中の @HEAD@ を、その参照の先頭に
#                           置き換える（起動の前には分からない先頭〔フローが取り込みで作るコミット〕の run を返すため）
#   run view <id> --json  → run-view.<n 回目>、無ければ run-view.json（無ければ exit 1）
#   run view <id> --log-failed → run-log（無ければ何も出さない）
set -u
dir="$FAKE_GH_DIR"
( IFS=$'\t'; printf '%s\n' "$*" ) >> "$dir/calls"
case "$1 ${2:-}" in
  "workflow run")
    if [ -f "$dir/workflow-run.code" ]; then cat "$dir/workflow-run.err" >&2 2>/dev/null; exit "$(cat "$dir/workflow-run.code")"; fi
    : > "$dir/dispatched" ;;
  "run list")
    if [ -f "$dir/run-list.fail-first" ] && [ ! -f "$dir/run-list.failed" ]; then : > "$dir/run-list.failed"; echo "fake gh: run list failed once" >&2; exit 1; fi
    [ -f "$dir/run-list.code" ] && { echo "fake gh: run list failed" >&2; exit "$(cat "$dir/run-list.code")"; }
    if [ ! -f "$dir/dispatched" ]; then cat "$dir/run-list.before" 2>/dev/null || echo '[]'; exit 0; fi
    n=$(( $(cat "$dir/run-list.count" 2>/dev/null || echo 0) + 1 )); echo "$n" > "$dir/run-list.count"
    if [ -f "$dir/run-list.after.$n" ]; then cat "$dir/run-list.after.$n"; else cat "$dir/run-list.after" 2>/dev/null || echo '[]'; fi |
      if [ -f "$dir/run-head-ref" ]; then sed "s/@HEAD@/$(git --git-dir="$(sed -n 1p "$dir/run-head-ref")" rev-parse "$(sed -n 2p "$dir/run-head-ref")")/g"; else cat; fi ;;
  "run view")
    case "$*" in
      *--log-failed*) cat "$dir/run-log" 2>/dev/null; exit 0 ;;
    esac
    n=$(( $(cat "$dir/run-view.count" 2>/dev/null || echo 0) + 1 )); echo "$n" > "$dir/run-view.count"
    if [ -f "$dir/run-view.$n" ]; then cat "$dir/run-view.$n"; elif [ -f "$dir/run-view.json" ]; then cat "$dir/run-view.json"; else exit 1; fi ;;
  *) echo "fake gh: unsupported: $*" >&2; exit 1 ;;
esac
