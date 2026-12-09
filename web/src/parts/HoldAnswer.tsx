import { useCallback } from "react";
import type { Hold } from "../api/types.gen.ts";
import { useChat } from "../chat/context.ts";
import {
  HoldAnswerNotices,
  HoldOptions,
  SupervisorNote,
  hasOptions,
  useHoldAnswer,
} from "./HoldOptions.tsx";

export const ANSWER_IN_CHAT_TEXT = "対話の欄で答える";

// 画面に出す問い 1 件ぶんの値（問いの一覧の要素・課題の詳細の保留のどちらからも渡せる）。
export type AnswerableHold = Pick<
  Hold,
  | "hold_id"
  | "options"
  | "check"
  | "question"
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
  showQuestion = false,
  showNote = true,
}: {
  hold: AnswerableHold;
  state: ReturnType<typeof useHoldAnswer>;
  showQuestion?: boolean;
  // スーパーバイザーの調べたこと・推奨を、この部品の中で出すか（呼び出し元がすでに出しているときは false）。
  showNote?: boolean;
}) {
  const chat = useChat();
  return (
    <div data-testid="now-answer-hold" data-hold={hold.hold_id}>
      {showQuestion ? <p>{hold.question}</p> : null}
      {showNote ? (
        <SupervisorNote
          findings={hold.supervisor_findings}
          recommendation={hold.supervisor_recommendation}
        />
      ) : null}
      {hasOptions(hold) ? (
        <HoldOptions
          key={`${hold.hold_id}:${hold.check ?? ""}`}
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

// 課題 1 件の、答えを待つ問いの一覧。1 件答えても残りの問いはそのまま出る（一覧は呼び出し元が読み直した値）。
// 通った回答は、選択肢の語を onAnswered へ渡す（行が消えた後も知らせを出すため）。送り始めたら null を渡して前の知らせを消す。
export function AnswerHolds({
  agentName,
  challengeId,
  holds,
  onChanged,
  onAnswered,
  showQuestions,
}: {
  agentName: string;
  challengeId: string;
  holds: readonly AnswerableHold[];
  // 問いの文を各問いの上に出すか。既定は問いが 2 件以上のとき。一覧に出ない問いがほかにあるときは呼び出し元が true にする。
  showQuestions?: boolean;
  onChanged: () => void;
  onAnswered?: (a: { challengeId: string; label: string } | null) => void;
}) {
  const report = useCallback(
    (holdId: string, option: string) => {
      const label =
        holds
          .find((q) => q.hold_id === holdId)
          ?.options.find((o) => o.id === option)?.label ?? option;
      onAnswered?.({ challengeId, label });
    },
    [holds, challengeId, onAnswered],
  );
  const sent = useHoldAnswer(agentName, challengeId, onChanged, report);
  const state = {
    ...sent,
    answer: (holdId: string, option: string, check: string) => {
      onAnswered?.(null);
      return sent.answer(holdId, option, check);
    },
  };
  return (
    <div data-testid="now-answer">
      {holds.map((q) => (
        <HoldAnswer
          key={`${q.hold_id}:${q.check ?? ""}`}
          hold={q}
          state={state}
          showQuestion={showQuestions ?? holds.length > 1}
        />
      ))}
      <HoldAnswerNotices state={state} />
    </div>
  );
}
