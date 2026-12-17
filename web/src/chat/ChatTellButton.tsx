import { useChat } from "./context.ts";

export const CHAT_TELL_LABEL = "対話の欄で伝える";

// 「対話の欄で伝える」ボタン。押すと、対話の欄を開き、入力欄にフォーカスを移して下書きを入れる
// （書きかけの文は残して改行して足し、末尾に同じ下書きがあれば重ねない）。送信はせず、会話も作らない。
// subject は、同じ画面に 2 つ以上並ぶときの読み上げ用の名前に入れる、何についてのボタンかの語。
export function ChatTellButton({
  draft,
  subject,
  testId,
}: {
  draft: string;
  subject?: string;
  testId?: string;
}) {
  const chat = useChat();
  return (
    <button
      type="button"
      className="chat-tell-button"
      data-testid={testId ?? "chat-tell"}
      aria-label={
        subject ? `${CHAT_TELL_LABEL}（${subject}について）` : undefined
      }
      onClick={() => chat.openAndFocus(draft)}
    >
      {CHAT_TELL_LABEL}
    </button>
  );
}
