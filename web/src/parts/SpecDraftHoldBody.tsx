import { type ReactNode, useState } from "react";
import type { Hold, SpecDraftQuestion } from "../api/types.gen.ts";
import { RECORD_LABEL } from "./ExplainedHold.tsx";
import { HoldAnswer } from "./HoldAnswer.tsx";
import type { AnswerableHold } from "./HoldAnswer.tsx";
import type { HoldAnswerState } from "./HoldOptions.tsx";

// 仕様の下書きに残った問い（hold.explanation を持つ下書きの問いの保留）を出す部品。「あなた待ち」の行と課題の詳細が同じ部品を使う。
// 順は、何が起きたか → 問いを番号順に → 答えるボタン → 閉じた「詳しい記録」。
// 出すのは保存された値だけで、画面は文を作らない。どの文もふつうの文字として出す（Markdown もタグも解釈しない）。

export const SECTION_WHY = "なぜ決めるか";
export const SECTION_NOW = "いまどうなっているか";
export const SECTION_OPTIONS = "選択肢";
export const SECTION_REASON = "おすすめの理由";
export const RECOMMENDED_MARK = "おすすめ";
export const DECISION_CHANGE_LABEL = "以前の決定が変わります: ";

// 問いの見出し。題名が無いときは番号で呼ぶ。
export const questionLabel = (number: number, title: string | null): string =>
  title !== null && title !== "" ? `${number}. ${title}` : `問い ${number}`;

// 読む文を持つ問い。題名／なぜ決めるか／いまどうなっているか／選択肢／おすすめの理由。
function OwnerTextQuestion({
  q,
  number,
}: {
  q: SpecDraftQuestion;
  number: number;
}) {
  const t = q.owner_text;
  if (t === null) return null;
  return (
    <>
      <h4 className="spec-hold-title" data-testid="spec-hold-title">
        {questionLabel(number, q.title)}
      </h4>
      <dl className="explained-fields">
        <dt>{SECTION_WHY}</dt>
        <dd data-testid="spec-hold-why">{t.why}</dd>
        <dt>{SECTION_NOW}</dt>
        <dd data-testid="spec-hold-now">{t.now}</dd>
      </dl>
      <h5 className="explained-heading">{SECTION_OPTIONS}</h5>
      <ul className="explained-options" data-testid="spec-hold-options">
        {t.options.map((o, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
          <li key={i} data-option={i + 1}>
            <b>{o.name}</b>
            {i + 1 === q.recommended ? (
              <span className="hold-option-mark">（{RECOMMENDED_MARK}）</span>
            ) : null}
            <span className="hold-option-note">{o.effect}</span>
            {o.decision_change !== null ? (
              <span
                className="hold-option-note"
                data-testid="spec-hold-decision-change"
              >
                {DECISION_CHANGE_LABEL}
                {o.decision_change}
              </span>
            ) : null}
          </li>
        ))}
      </ul>
      <dl className="explained-fields">
        <dt>{SECTION_REASON}</dt>
        <dd data-testid="spec-hold-reason">{t.recommended_reason}</dd>
      </dl>
    </>
  );
}

// 全文で出す問い（読む文が無い・決まりに合わない問い）。省略や要約をせず、改行を保つ。
function FullTextQuestion({
  q,
  number,
}: {
  q: SpecDraftQuestion;
  number: number;
}) {
  return (
    <>
      <h4 className="spec-hold-title" data-testid="spec-hold-title">
        {questionLabel(number, q.title)}
      </h4>
      <pre className="explained-plain" data-testid="spec-hold-full-question">
        {q.question}
      </pre>
      <ul className="explained-options" data-testid="spec-hold-options">
        {q.options.map((o, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
          <li key={i} data-option={i + 1}>
            <pre className="explained-plain">{o.label}</pre>
            {i + 1 === q.recommended ? (
              <span className="hold-option-mark">（{RECOMMENDED_MARK}）</span>
            ) : null}
          </li>
        ))}
      </ul>
      <dl className="explained-fields">
        <dt>{SECTION_REASON}</dt>
        <dd>
          <pre className="explained-plain" data-testid="spec-hold-full-reason">
            {q.reason}
          </pre>
        </dd>
      </dl>
    </>
  );
}

// 「詳しい記録」。はじめは閉じる。保留の番号・保留の文（下書きの場所を含む）・読む文を持つ問いの全文を入れる。
// 全文で出す問いは本文に全文があるので繰り返さず、読む文を使わなかった理由を入れる。
function SpecHoldRecord({
  holdId,
  holdQuestion,
  questions,
}: {
  holdId: string;
  holdQuestion: string;
  questions: readonly SpecDraftQuestion[];
}) {
  const [open, setOpen] = useState(false);
  return (
    <div className="explained-record" data-testid="explained-record">
      <button
        type="button"
        className="open-toggle"
        data-testid="explained-record-toggle"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
      >
        {RECORD_LABEL}
      </button>
      {open ? (
        <div
          className="explained-record-body"
          data-testid="explained-record-body"
        >
          <p data-testid="explained-record-id">保留: {holdId}</p>
          <pre
            className="explained-plain"
            data-testid="explained-record-question"
          >
            {holdQuestion}
          </pre>
          {questions.map((q, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
            <section key={i} data-testid="spec-hold-record-question">
              <h5>{questionLabel(i + 1, q.title)}</h5>
              {q.owner_text !== null ? (
                <>
                  <pre className="explained-plain">{q.question}</pre>
                  <ul className="explained-options">
                    {q.options.map((o, j) => (
                      // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
                      <li key={j}>
                        <pre className="explained-plain">{o.label}</pre>
                        {j + 1 === q.recommended ? (
                          <span className="hold-option-mark">
                            （{RECOMMENDED_MARK}）
                          </span>
                        ) : null}
                      </li>
                    ))}
                  </ul>
                  <pre className="explained-plain">{q.reason}</pre>
                </>
              ) : q.owner_text_unused_reason !== null ? (
                <p data-testid="spec-hold-unused-reason">
                  {q.owner_text_unused_reason}
                </p>
              ) : null}
            </section>
          ))}
        </div>
      ) : null}
    </div>
  );
}

export function SpecDraftHoldBody({
  hold,
  questions,
  state,
  draft,
  hideTell,
  tell,
}: {
  hold: AnswerableHold & Pick<Hold, "question">;
  questions: readonly SpecDraftQuestion[];
  // 答えるボタンの下に足す口（選択肢に無い答えを対話の欄で伝える案内）。
  tell?: ReactNode;
  state: HoldAnswerState;
  draft: string;
  hideTell?: boolean;
}) {
  const ex = hold.explanation;
  if (ex === undefined || ex === null) return null;
  return (
    <div
      className="explained-hold spec-hold"
      data-testid="spec-hold"
      data-hold={hold.hold_id}
    >
      <p data-testid="spec-hold-happened">{ex.happened}</p>
      <ol className="spec-hold-questions" data-testid="spec-hold-questions">
        {questions.map((q, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
          <li key={i} data-testid="spec-hold-question" data-number={i + 1}>
            {q.owner_text !== null ? (
              <OwnerTextQuestion q={q} number={i + 1} />
            ) : (
              <FullTextQuestion q={q} number={i + 1} />
            )}
          </li>
        ))}
      </ol>
      <HoldAnswer
        hold={hold}
        state={state}
        showNote={false}
        draft={draft}
        hideTell={hideTell}
      />
      {tell}
      <SpecHoldRecord
        holdId={hold.hold_id}
        holdQuestion={hold.question}
        questions={questions}
      />
    </div>
  );
}
