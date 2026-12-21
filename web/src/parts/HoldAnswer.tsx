import type { Hold } from "../api/types.gen.ts";
import { ChatTellButton } from "../chat/ChatTellButton.tsx";
import {
  type HoldAnswerState,
  HoldOptions,
  SupervisorNote,
  hasOptions,
} from "./HoldOptions.tsx";

// 画面に出す問い 1 件ぶんの値（問いの一覧の要素・課題の詳細の保留のどちらからも渡せる）。
export type AnswerableHold = Pick<
  Hold,
  | "hold_id"
  | "options"
  | "check"
  | "supervisor_findings"
  | "supervisor_recommendation"
  | "explanation"
>;

// すべての選択肢を画面のボタンで選べるか。選べるかは core が決めた option.button の値で、ここでは判定し直さない。
export const allButtonOptions = (h: Pick<Hold, "options" | "check">): boolean =>
  hasOptions(h) && h.options.every((o) => o.button === true);

// 問い 1 件の答える部品。ボタンで選べる選択肢はボタン（確かめをはさんで回答の口へ）、選べないものは押せる形で出さない。
// 選択肢が無い問い・ボタンで選べない選択肢を含む問いは、保留ごとに 1 つ「対話の欄で伝える」を出す（draft が下書き）。
// ボタンで答えて ✓ を見せている間は出さない（答え終えた問いの場所は ✓ の表示だけにする）。
export function HoldAnswer({
  hold,
  state,
  showNote = true,
  draft,
  hideTell = false,
  onConfirming,
}: {
  onConfirming?: (open: boolean) => void;
  hold: AnswerableHold;
  // 「対話の欄で伝える」が入れる下書き。
  draft: string;
  // 呼び出し元が別の「対話の欄で伝える」を出すとき（仕様の下書きの問い）は true。
  hideTell?: boolean;
  state: HoldAnswerState;
  // スーパーバイザーの調べたこと・推奨を、この部品の中で出すか（呼び出し元がすでに出しているときは false）。
  showNote?: boolean;
}) {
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
          onConfirming={onConfirming}
        />
      ) : null}
      {!hideTell &&
      !allButtonOptions(hold) &&
      state.phaseOf(hold.hold_id).kind !== "accepted" ? (
        <ChatTellButton
          draft={draft}
          subject={hold.hold_id}
          testId="answer-in-chat"
        />
      ) : null}
    </div>
  );
}
