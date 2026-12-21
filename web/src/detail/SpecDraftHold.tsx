import type { ReactNode } from "react";
import type { SpecDraft, SpecDraftQuestion } from "../api/types.gen.ts";
import { ChatTellButton } from "../chat/ChatTellButton.tsx";
import { specDraftQuestionsDraft } from "../chat/drafts.ts";
import { PLAN_ANSWER_IN_CHAT_LABEL } from "../labels.ts";
import { PlanQuestionView } from "../parts/PlanQuestionView.tsx";
import { SpecAnswerList } from "../parts/SpecAnswers.tsx";

// 保留の理由の値（core の閉集合のうち、案内を出し分ける値）。
const HOLD_REASON_QUESTION = "spec_question";

export const SPEC_ANSWER_GUIDE_TEXT =
  "推奨と違う答えにしたいときは、下書きの推奨を書き直して送ります。";

// 下書きづくりの保留の所に足す中身: 下書きの場所・仕様の文書を開く口（specDocument）・
// スーパーバイザーがこの回の実行の問いに答えた分・残った問い（どちらも表示だけ）・推奨と違う答えの案内。
// どの保留に出すかは呼び出し側が決める（draft.hold_id と同じ ID の保留）。選ぶのは、保留の選択肢のボタンだけ。
export function SpecDraftHold({
  draft,
  challengeId,
  challengeTitle,
  holdId,
  specDocument,
}: {
  draft: SpecDraft;
  challengeId: string;
  challengeTitle: string;
  holdId: string;
  specDocument: ReactNode;
}) {
  // この回の実行の問いに答えた分。前の回の分・オーナーの答え・添え書きは出さない。
  const supervisorAnswers = draft.answers.filter(
    (a) =>
      a.kind === "answer" &&
      a.by === "supervisor" &&
      a.attempt === draft.attempts,
  );
  const asksQuestion = draft.hold_reason === HOLD_REASON_QUESTION;
  return (
    <>
      <p>下書き: {draft.path}</p>
      {specDocument}
      {supervisorAnswers.length > 0 && (
        <div data-testid="spec-sv-answers">
          <p>スーパーバイザーが答えた問い</p>
          <SpecAnswerList answers={supervisorAnswers} />
        </div>
      )}
      {draft.questions.length > 0 && (
        <div data-testid="spec-questions">
          {draft.questions.map((s, i) => (
            <SpecQuestion
              // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
              key={i}
              number={i + 1}
              spec={s}
            />
          ))}
        </div>
      )}
      {asksQuestion && (
        <SpecAnswerGuide
          challengeId={challengeId}
          challengeTitle={challengeTitle}
          holdId={holdId}
          questions={draft.questions}
        />
      )}
    </>
  );
}

// 下書きの問いを、計画の論点の問いの部品の形にする。番号は記録の並びの順（保留の問いの文の Q1 からと同じ）。
function SpecQuestion({
  number,
  spec,
}: {
  number: number;
  spec: SpecDraftQuestion;
}) {
  return (
    <PlanQuestionView
      q={{
        answer: null,
        number,
        options: spec.options.map((o) => ({ example: null, label: o.label })),
        question: spec.question,
        recommended: spec.recommended,
      }}
      recommendedMark="（推奨）"
      reason={spec.reason}
    />
  );
}

// 推奨と違う答えにしたいときの案内と、「対話の欄で伝える」の口。
export const SPEC_TELL_GUIDE_TEXT =
  "選択肢に無い答えが 1 件でもあるときは、すべての答えを対話の欄でまとめて伝えます。";

export function SpecAnswerGuide({
  challengeId,
  challengeTitle,
  holdId,
  questions,
  selected,
}: {
  challengeId: string;
  challengeTitle: string;
  holdId: string;
  questions: readonly SpecDraftQuestion[];
  // 画面でいま選んでいる答え（問いごとの選択肢の番号）。渡すのは、問いごとに選べる保留。
  selected?: readonly number[];
}) {
  return (
    <div data-testid="spec-answer-guide">
      <p>
        {selected === undefined ? SPEC_ANSWER_GUIDE_TEXT : SPEC_TELL_GUIDE_TEXT}
      </p>
      <ChatTellButton
        draft={specDraftQuestionsDraft(
          challengeTitle,
          challengeId,
          holdId,
          questions,
          selected,
        )}
        subject="仕様の下書きの問い"
        testId="spec-draft-tell"
        label={selected === undefined ? undefined : PLAN_ANSWER_IN_CHAT_LABEL}
      />
    </div>
  );
}
