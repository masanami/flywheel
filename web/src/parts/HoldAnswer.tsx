import type { Hold } from "../api/types.gen.ts";
import { useChat } from "../chat/context.ts";
import {
  type HoldAnswerState,
  HoldOptions,
  SupervisorNote,
  hasOptions,
} from "./HoldOptions.tsx";

export const ANSWER_IN_CHAT_TEXT = "対話の欄で答える";

// 画面に出す問い 1 件ぶんの値（問いの一覧の要素・課題の詳細の保留のどちらからも渡せる）。
export type AnswerableHold = Pick<
  Hold,
  | "hold_id"
  | "options"
  | "check"
  | "supervisor_findings"
  | "supervisor_recommendation"
>;

// 画面のボタンで選べる選択肢が 1 つでもあるか。選べるかは core が決めた option.button の値で、ここでは判定し直さない。
export const hasButtonOption = (h: Pick<Hold, "options" | "check">): boolean =>
  hasOptions(h) && h.options.some((o) => o.button === true);

// 問い 1 件の答える部品。ボタンで選べる選択肢はボタン（確かめをはさんで回答の口へ）、選べないものは押せる形で出さない。
// ボタンで選べる選択肢が無い問いは、ボタンの代わりに「対話の欄で答える」を出す。
export function HoldAnswer({
  hold,
  state,
  showNote = true,
}: {
  hold: AnswerableHold;
  state: HoldAnswerState;
  // スーパーバイザーの調べたこと・推奨を、この部品の中で出すか（呼び出し元がすでに出しているときは false）。
  showNote?: boolean;
}) {
  const chat = useChat();
  return (
    <div data-testid="now-answer-hold" data-hold={hold.hold_id}>
      {showNote ? (
        <SupervisorNote
          findings={hold.supervisor_findings}
          recommendation={hold.supervisor_recommendation}
        />
      ) : null}
      {hold.options.length > 0 ? (
        <HoldOptions
          key={JSON.stringify([hold.hold_id, hold.check])}
          hold={hold}
          state={state}
        />
      ) : null}
      {!hasButtonOption(hold) ? (
        <button
          type="button"
          data-testid="answer-in-chat"
          onClick={() => chat.openAndFocus()}
        >
          {ANSWER_IN_CHAT_TEXT}
        </button>
      ) : null}
    </div>
  );
}
