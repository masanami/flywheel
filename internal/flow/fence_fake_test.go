package flow

// internal/flow/engine/fence_fake_test.go と同じ断片（偽の codex の柵のフックの受け答え。パッケージが別なので写している）。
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
