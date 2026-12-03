package engine

// 偽の codex（シェルの台本）に、柵のフックの確認の受け答えを足す断片。
// 柵つきの起動は引数に hooks.PreToolUse=… を持ち、確認用のプロセスは hooks.state を持たない（codex.StartFenced）。
// 台本は、冒頭に fakeCodexHandshake を置き、以後の応答の id を $((N+fence)) にする（柵つきのときだけ hooks/list の分が 1 つ増える）。
// FAKE_FENCE_LOG があれば、柵つきの本番の起動の引数を 1 行ずつ足す。
const fakeCodexHandshake = `
cmd=""; state=0; fence=0
for a in "$@"; do
  case "$a" in
    hooks.PreToolUse=*) cmd=$(printf '%s' "$a" | sed 's/.*command="\(.*\)"}\]}\]$/\1/'); fence=1 ;;
    hooks.state=*) state=1 ;;
  esac
done
read -r init
printf '%s\n' '{"id":1,"result":{}}'
read -r initialized
if [ "$fence" = 1 ]; then
  read -r hooklist
  trust=untrusted; if [ "$state" = 1 ]; then trust=trusted; fi
  printf '{"id":2,"result":{"data":[{"cwd":".","hooks":[{"key":"K:0","eventName":"preToolUse","handlerType":"command","command":"%s","enabled":true,"currentHash":"sha256:H","trustStatus":"%s"}],"warnings":[],"errors":[]}]}}\n' "$cmd" "$trust"
  if [ "$state" = 0 ]; then read -r finish || true; exit 0; fi
  if [ -n "${FAKE_FENCE_LOG:-}" ]; then printf '%s\n' "$*" >> "$FAKE_FENCE_LOG"; fi
fi
`
