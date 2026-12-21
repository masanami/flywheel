import { type ReactNode, useEffect, useState } from "react";
import type { Hold, SpecDraftQuestion } from "../api/types.gen.ts";
import { RECORD_LABEL } from "./ExplainedHold.tsx";
import { HoldAnswer } from "./HoldAnswer.tsx";
import type { AnswerableHold } from "./HoldAnswer.tsx";
import {
  CONFIRM_CANCEL,
  CONFIRM_SEND,
  type HoldAnswerState,
  hasOptions,
} from "./HoldOptions.tsx";
import { SENDING_LABEL } from "./decision.ts";
import {
  SELECTION_RESET_NOTE,
  type SpecSelections,
  hasChangedChoice,
} from "./specSelection.ts";

// 仕様の下書きに残った問い（hold.explanation を持つ下書きの問いの保留）を出す部品。「あなた待ち」の行と課題の詳細が同じ部品を使う。
// 順は、何が起きたか → 問いを番号順に → 答えるボタン → 閉じた「詳しい記録」。
// 出すのは保存された値だけで、画面は文を作らない。どの文もふつうの文字として出す（Markdown もタグも解釈しない）。

export const SECTION_WHY = "なぜ決めるか";
export const SECTION_NOW = "いまどうなっているか";
export const SECTION_OPTIONS = "選択肢";
export const SECTION_REASON = "おすすめの理由";
export const RECOMMENDED_MARK = "おすすめ";
export const DECISION_CHANGE_LABEL = "以前の決定が変わります: ";
export const ALL_RECOMMENDED_LABEL = "すべておすすめで進める";
export const SELECTED_ANSWERS_LABEL = "選んだ答えで進める";
export const DIFFERS_MARK = "おすすめと違う答え";
export const ALL_RECOMMENDED_NOTE = "選び直した答えは使いません。";
// 答える選択肢の識別（core の閉集合）。
const ANSWER_OPTION = "answer";

// 問いの見出し。題名が無いときは番号で呼ぶ。
export const questionLabel = (number: number, title: string | null): string =>
  title !== null && title !== "" ? `${number}. ${title}` : `問い ${number}`;

// 問いごとの選択。chosen は選んでいる選択肢の番号（1 始まり）、disabled は送っている間など。
interface Pick_ {
  holdId: string;
  chosen: (number: number) => number;
  set: (number: number, choice: number) => void;
  disabled: boolean;
}

// 選択肢 1 つぶんの選ぶ口（ラジオ。矢印キーとタブだけで操作できる）。
function OptionRadio({
  pick,
  number,
  choice,
  children,
}: {
  pick: Pick_;
  number: number;
  choice: number;
  children: ReactNode;
}) {
  return (
    <label className="spec-hold-choice">
      <input
        type="radio"
        name={`${pick.holdId}-q${number}`}
        data-testid="spec-hold-choice"
        checked={pick.chosen(number) === choice}
        disabled={pick.disabled}
        onChange={() => pick.set(number, choice)}
      />
      {children}
    </label>
  );
}

// 選んだ答えの短い名前。読む文を持つ問いは選択肢の名前、全文で出す問いは見出しの全文。
const choiceName = (q: SpecDraftQuestion, choice: number): string =>
  q.owner_text?.options[choice - 1]?.name ?? q.options[choice - 1]?.label ?? "";

// 読む文を持つ問い。題名／なぜ決めるか／いまどうなっているか／選択肢／おすすめの理由。
function OwnerTextQuestion({
  q,
  number,
  pick,
}: {
  q: SpecDraftQuestion;
  number: number;
  pick: Pick_;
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
            <OptionRadio pick={pick} number={number} choice={i + 1}>
              <b>{o.name}</b>
            </OptionRadio>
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
  pick,
}: {
  q: SpecDraftQuestion;
  number: number;
  pick: Pick_;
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
            <OptionRadio pick={pick} number={number} choice={i + 1}>
              <pre className="explained-plain">{o.label}</pre>
            </OptionRadio>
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

type AnswerMode = "all" | "selected";

// 答えるボタン（すべておすすめ・選んだ答え）と確かめ。そのほかの選択肢は、これまでの部品が出す。
function SpecAnswerButtons({
  hold,
  questions,
  state,
  choices,
  blocked,
  onOpenChange,
}: {
  hold: AnswerableHold;
  questions: readonly SpecDraftQuestion[];
  state: HoldAnswerState;
  choices: readonly number[];
  // 同じ保留の別の確かめが開いている間は、確かめを開かせない。
  blocked: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [mode, setMode] = useState<AnswerMode | null>(null);
  const isOpen = mode !== null;
  useEffect(() => {
    onOpenChange(isOpen);
    return () => onOpenChange(false);
  }, [isOpen, onOpenChange]);
  const check = hold.check ?? "";
  const phase = state.phaseOf(hold.hold_id);
  const sendingNow = phase.kind === "sending";
  const sending =
    sendingNow || state.staleChecks[hold.hold_id] === check || blocked;
  const differs = hasChangedChoice(questions, choices);
  if (phase.kind === "accepted") return null;
  // 保存した「選ぶとどうなるか」（上限の後の保留は、書き直さず計画へ進むと書く）。
  // 保存した文は「<答え方>。<その後に起きること>」の形。答え方はボタンごとに違うので、最初の文を除いた、その後に起きることだけを使う。
  const stored =
    hold.explanation?.options.find((o) => o.id === ANSWER_OPTION)?.effect ?? "";
  const cut = stored.indexOf("。");
  const effect = cut >= 0 ? stored.slice(cut + 1) : "";
  const label =
    mode === "selected" ? SELECTED_ANSWERS_LABEL : ALL_RECOMMENDED_LABEL;
  return (
    <div data-testid="spec-answer-buttons">
      <ul className="hold-options">
        <li className="card" data-option={ANSWER_OPTION}>
          <button
            type="button"
            data-testid="spec-answer-all"
            disabled={sending}
            onClick={() => setMode("all")}
          >
            {ALL_RECOMMENDED_LABEL}
          </button>
          <p className="hold-option-note">
            どの問いもおすすめで答えます。{effect}
          </p>
        </li>
        <li className="card" data-option={ANSWER_OPTION}>
          <button
            type="button"
            data-testid="spec-answer-selected"
            disabled={sending || !differs}
            onClick={() => setMode("selected")}
          >
            {SELECTED_ANSWERS_LABEL}
          </button>
          <p className="hold-option-note">
            問いごとに選んだ答えで答えます。{effect}
          </p>
        </li>
      </ul>
      {mode !== null ? (
        <div
          role="alertdialog"
          aria-label="回答の確かめ"
          data-testid="hold-confirm"
        >
          <p>「{label}」で答えます。よろしいですか？</p>
          <ol data-testid="spec-confirm-answers">
            {questions.map((q, i) => {
              const c =
                mode === "selected"
                  ? (choices[i] ?? q.recommended)
                  : q.recommended;
              const change = q.owner_text?.options[c - 1]?.decision_change;
              return (
                // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
                <li key={i} data-differs={c !== q.recommended}>
                  <b>{questionLabel(i + 1, q.title)}</b>: {choiceName(q, c)}
                  {c !== q.recommended ? (
                    <span data-testid="spec-confirm-differs">
                      （{DIFFERS_MARK}）
                    </span>
                  ) : null}
                  {change !== undefined && change !== null ? (
                    <span className="hold-option-note">
                      {DECISION_CHANGE_LABEL}
                      {change}
                    </span>
                  ) : null}
                </li>
              );
            })}
          </ol>
          {mode === "all" && differs ? (
            <p data-testid="spec-confirm-discard">{ALL_RECOMMENDED_NOTE}</p>
          ) : null}
          <button
            type="button"
            data-testid="hold-confirm-send"
            disabled={sending}
            onClick={() => {
              const m = mode;
              // 画面は、いつも全問の答えを送る（すべておすすめは、選び直しを使わずおすすめの番号を送る）。
              const items = questions.map((q, i) => ({
                question: i + 1,
                choice:
                  m === "selected"
                    ? (choices[i] ?? q.recommended)
                    : q.recommended,
              }));
              // 確かめの箱は、応答が返るまで開いたままにする。
              void state
                .answer(hold.hold_id, ANSWER_OPTION, check, label, items)
                .finally(() => setMode(null));
            }}
          >
            {sendingNow ? SENDING_LABEL : CONFIRM_SEND}
          </button>{" "}
          <button
            type="button"
            data-testid="hold-confirm-cancel"
            disabled={sending}
            onClick={() => setMode(null)}
          >
            {CONFIRM_CANCEL}
          </button>
        </div>
      ) : null}
    </div>
  );
}

export function SpecDraftHoldBody({
  hold,
  questions,
  state,
  selections,
  draft,
  hideTell,
  tell,
}: {
  hold: AnswerableHold & Pick<Hold, "question">;
  questions: readonly SpecDraftQuestion[];
  // 答えるボタンの下に足す口（選択肢に無い答えを対話の欄で伝える案内）。
  tell?: ReactNode;
  state: HoldAnswerState;
  // 問いごとに選んでいる答え。呼び出し元が、行を閉じても残る場所で持つ。
  selections: SpecSelections;
  draft: string;
  hideTell?: boolean;
}) {
  const [mineOpen, setMineOpen] = useState(false);
  const [otherOpen, setOtherOpen] = useState(false);
  const ex = hold.explanation;
  if (ex === undefined || ex === null) return null;
  const check = hold.check ?? "";
  const sel = selections.of(hold.hold_id, check, questions);
  const phase = state.phaseOf(hold.hold_id);
  // 答えるボタンで選べるときだけ、問いごとの選択を出す（そうでなければ、これまでの部品がそのまま出す）。
  const answerOption = hold.options.find((o) => o.id === ANSWER_OPTION);
  const selectable =
    hasOptions(hold) && answerOption?.button === true && questions.length > 0;
  const rest = selectable
    ? { ...hold, options: hold.options.filter((o) => o.id !== ANSWER_OPTION) }
    : hold;
  const pickOf = (i: number): Pick_ => ({
    holdId: hold.hold_id,
    chosen: (n) => sel.choices[n - 1] ?? questions[n - 1]?.recommended ?? 1,
    set: (n, c) => selections.choose(hold.hold_id, check, questions, n - 1, c),
    disabled: !selectable || phase.kind !== "idle",
  });
  return (
    <div
      className="explained-hold spec-hold"
      data-testid="spec-hold"
      data-hold={hold.hold_id}
    >
      <p data-testid="spec-hold-happened">{ex.happened}</p>
      {sel.reset ? (
        <p aria-live="polite" data-testid="spec-selection-reset">
          {SELECTION_RESET_NOTE}
        </p>
      ) : null}
      <ol className="spec-hold-questions" data-testid="spec-hold-questions">
        {questions.map((q, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
          <li key={i} data-testid="spec-hold-question" data-number={i + 1}>
            {q.owner_text !== null ? (
              <OwnerTextQuestion q={q} number={i + 1} pick={pickOf(i)} />
            ) : (
              <FullTextQuestion q={q} number={i + 1} pick={pickOf(i)} />
            )}
          </li>
        ))}
      </ol>
      {selectable ? (
        <SpecAnswerButtons
          key={check}
          blocked={otherOpen}
          onOpenChange={setMineOpen}
          hold={hold}
          questions={questions}
          state={state}
          choices={sel.choices}
        />
      ) : null}
      <fieldset
        className="spec-hold-rest"
        disabled={mineOpen}
        style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}
      >
        <HoldAnswer
          hold={rest}
          state={state}
          showNote={false}
          draft={draft}
          hideTell={hideTell}
          onConfirming={setOtherOpen}
        />
      </fieldset>
      {tell}
      <SpecHoldRecord
        holdId={hold.hold_id}
        holdQuestion={hold.question}
        questions={questions}
      />
    </div>
  );
}
