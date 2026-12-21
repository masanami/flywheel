import type { OperationQuestion } from "../api/types.gen.ts";
import { ClampedText } from "../parts/ClampedText.tsx";
import { When } from "../parts/When.tsx";

export const OPERATION_QUESTION_HEADING = "上げる途中の問い";

// 問いの状態の文。回答待ちの間は、答える場所（あなた待ちの画面）を案内する。
function stateOf(q: OperationQuestion): string {
  if (q.answer !== null) {
    const o = q.options.find((x) => x.id === q.answer?.option);
    return `回答済み: ${o?.label ?? q.answer.option}`;
  }
  if (q.closed_at !== null) return "閉じた（答えずに先へ進んだ）";
  return "回答待ち（あなた待ちの画面で答えます）";
}

// 課題の反映の操作に付いた問いと、回答の履歴（読むだけ。答える口はあなた待ちの画面）。0 件なら区画ごと出さない。
// 理由と回答の文は、HTML として解釈しない文字のまま出す。
export function OperationQuestionHistory({
  questions,
}: {
  questions: readonly OperationQuestion[];
}) {
  if (questions.length === 0) return null;
  return (
    <section
      className="detail-section"
      aria-label={OPERATION_QUESTION_HEADING}
      data-testid="operation-question-history"
    >
      <h3>
        {OPERATION_QUESTION_HEADING}（{questions.length} 件）
      </h3>
      <ul>
        {questions.map((q) => (
          <li
            key={q.id}
            className="operation-question-history-item"
            data-testid="operation-question-history-item"
          >
            <p>
              <b>{q.operation_id}</b>{" "}
              <span data-testid="operation-question-state">{stateOf(q)}</span>{" "}
              <When at={q.raised_at} />
            </p>
            <div className="operation-question-reason">
              <ClampedText text={q.reason} lines={4} />
            </div>
            {q.answer !== null && q.answer.text !== "" ? (
              <div
                className="operation-question-reason"
                data-testid="operation-question-answer-text"
              >
                添えた文: <ClampedText text={q.answer.text} lines={4} />
              </div>
            ) : null}
          </li>
        ))}
      </ul>
    </section>
  );
}
