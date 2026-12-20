import { useState } from "react";
import type { Hold, HoldExplanation, HoldOption } from "../api/types.gen.ts";
import { HoldAnswer } from "./HoldAnswer.tsx";
import type { AnswerableHold } from "./HoldAnswer.tsx";
import type { HoldAnswerState } from "./HoldOptions.tsx";
import {
  NONE_TEXT,
  answerNote,
  explainedOption,
  hasExplanation,
  recommendationText,
} from "./explanation.ts";

// 説明を持つ問い（hold.explanation がある問い）を出す部品。「あなた待ち」・課題の詳細・タスクの詳細と、
// 「問いと回答」の履歴が同じ部品を使う。出すのは保存された説明の値だけで、画面は文を作らない（空の欄の「ありません」だけ画面が出す）。
// すべての欄はふつうの文字として出す。Markdown を描く部品は通さない（飾りの記法もリンクの記法も URL も、書かれた文字のまま）。

export const RECORD_LABEL = "詳しい記録";
export const SECTION_HAPPENED = "何が起きたか";
export const SECTION_ASSESSMENT = "見立て";
export const SECTION_RECOMMENDATION = "おすすめ";
export const SECTION_OPTIONS = "選択肢";

// 何が起きたか・見立て・おすすめの 3 つの欄。選択肢の欄は、答えられる問いでは HoldAnswer のボタンが担う。
export function ExplanationFields({ ex }: { ex: HoldExplanation }) {
  return (
    <dl className="explained-fields" data-testid="explained-fields">
      <dt>{SECTION_HAPPENED}</dt>
      <dd data-testid="explained-happened">{ex.happened}</dd>
      <dt>{SECTION_ASSESSMENT}</dt>
      <dd data-testid="explained-assessment">{ex.assessment || NONE_TEXT}</dd>
      <dt>{SECTION_RECOMMENDATION}</dt>
      <dd data-testid="explained-recommendation">{recommendationText(ex)}</dd>
    </dl>
  );
}

// 「詳しい記録」。本文の下に 1 つ。はじめは閉じる。開閉は部品の状態で持つので、一覧を読み直しても勝手に変わらない
// （呼び出し元は保留の識別を key にして、同じ問いに同じ部品を使い続ける）。省略や切り詰めはしない。
export function HoldRecord({
  hold,
  ex,
  answered = false,
}: {
  hold: Pick<
    Hold,
    "hold_id" | "question" | "supervisor_findings" | "supervisor_recommendation"
  > &
    Partial<Pick<Hold, "answer" | "answer_option">>;
  ex: HoldExplanation;
  // 回答済みの履歴のとき、記録した値（選択肢の識別・回答の文）も読めるようにする。
  answered?: boolean;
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
          <p data-testid="explained-record-id">保留: {hold.hold_id}</p>
          <pre
            className="explained-plain"
            data-testid="explained-record-question"
          >
            {hold.question}
          </pre>
          {hold.supervisor_findings ? (
            <section aria-label="監督役が調べたこと">
              <h4>監督役が調べたこと</h4>
              <pre
                className="explained-plain"
                data-testid="explained-record-findings"
              >
                {hold.supervisor_findings}
              </pre>
            </section>
          ) : null}
          {hold.supervisor_recommendation ? (
            <section aria-label="推奨">
              <h4>推奨</h4>
              <pre
                className="explained-plain"
                data-testid="explained-record-recommendation"
              >
                {hold.supervisor_recommendation}
              </pre>
            </section>
          ) : null}
          {ex.source === "prepared" && ex.prepared_reason ? (
            <p data-testid="explained-record-reason">{ex.prepared_reason}</p>
          ) : null}
          {answered && hold.answer_option != null ? (
            <p data-testid="explained-record-value">
              記録した値: {hold.answer_option}
            </p>
          ) : null}
          {answered && hold.answer != null ? (
            <pre
              className="explained-plain"
              data-testid="explained-record-answer"
            >
              {hold.answer}
            </pre>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

// 答えを待つ問い。3 つの欄 → 選択肢（ボタン。表示名と、選ぶと何が起きるか）→ 詳しい記録。
export function ExplainedHold({
  hold,
  state,
  draft,
  hideTell,
}: {
  hold: AnswerableHold & Pick<Hold, "question">;
  state: HoldAnswerState;
  draft: string;
  hideTell?: boolean;
}) {
  const ex = hold.explanation;
  if (ex === undefined || ex === null) return null;
  return (
    <div
      className="explained-hold"
      data-testid="explained-hold"
      data-hold={hold.hold_id}
    >
      <ExplanationFields ex={ex} />
      {hold.options.length > 0 ? (
        <h4 className="explained-heading">{SECTION_OPTIONS}</h4>
      ) : null}
      <HoldAnswer
        hold={hold}
        state={state}
        showNote={false}
        draft={draft}
        hideTell={hideTell}
      />
      <HoldRecord hold={hold} ex={ex} />
    </div>
  );
}

// 下書きの問いへの回答の文が、おすすめと違う答えを含めた回答の見出し（core の specDraftChangedAnswerText の形）で始まるとき、
// 違う答えにした問いの番号の並び（例: "Q1・Q3"）と、見出しの後ろに続く添え書きを返す。そうでなければ null。
const CHANGED_ANSWER = /^問いに答えた（推奨と違う答え: ([^）]+)）/;
export const changedQuestionsOf = (
  answer: string | null,
): { which: string; rest: string | null } | null => {
  const m = answer === null ? null : CHANGED_ANSWER.exec(answer);
  if (m === null || answer === null) return null;
  const rest = answer.slice(m[0].length).trim();
  return { which: m[1] ?? "", rest: rest === "" ? null : rest };
};

// 「問いと回答」の履歴の 1 件（説明を持つ問い）。同じ欄に、選んだ表示名と添えた文を足す。全文と記録した値は「詳しい記録」。
export function ExplainedHoldHistory({
  hold,
}: {
  hold: Pick<
    Hold,
    | "hold_id"
    | "question"
    | "supervisor_findings"
    | "supervisor_recommendation"
    | "answer"
    | "answer_option"
  > & { explanation?: HoldExplanation | null; options?: HoldOption[] };
}) {
  const ex = hold.explanation;
  if (ex === undefined || ex === null) return null;
  const chosen =
    hold.answer_option !== null
      ? explainedOption(ex, hold.answer_option)
      : null;
  // 下書きの問いへ、おすすめと違う答えを含めて答えたときは、表示名の代わりに、どの問いを違う答えにしたかを出す。
  const changed = changedQuestionsOf(hold.answer);
  const note =
    changed !== null
      ? changed.rest
      : chosen !== null
        ? answerNote(hold.answer, hold.answer_option, hold.options ?? [])
        : null;
  return (
    <div
      className="explained-hold"
      data-testid="explained-history"
      data-hold={hold.hold_id}
    >
      <ExplanationFields ex={ex} />
      <h4 className="explained-heading">{SECTION_OPTIONS}</h4>
      <ul className="explained-options" data-testid="explained-options">
        {ex.options.map((o) => (
          <li key={o.id} data-option={o.id}>
            <b>{o.label}</b>
            <span className="hold-option-note">{o.effect}</span>
          </li>
        ))}
      </ul>
      {hold.answer !== null ? (
        <p data-testid="explained-answer">
          回答:{" "}
          {changed !== null
            ? `おすすめと違う答え（${changed.which}）`
            : chosen !== null
              ? chosen.label
              : (hold.answer ?? "")}
          {note !== null ? `（${note}）` : ""}
        </p>
      ) : null}
      <HoldRecord hold={hold} ex={ex} answered />
    </div>
  );
}

// 問い 1 件の答える欄。説明を持つ問いは 4 つの欄と「詳しい記録」、持たない問いは今の答える部品のまま。
export function AnswerBlock({
  hold,
  state,
  draft,
  hideTell,
  showNote,
}: {
  hold: AnswerableHold & Pick<Hold, "question">;
  state: HoldAnswerState;
  draft: string;
  hideTell?: boolean;
  showNote?: boolean;
}) {
  return hasExplanation(hold) ? (
    <ExplainedHold
      hold={hold}
      state={state}
      draft={draft}
      hideTell={hideTell}
    />
  ) : (
    <HoldAnswer
      hold={hold}
      state={state}
      draft={draft}
      hideTell={hideTell}
      showNote={showNote}
    />
  );
}
