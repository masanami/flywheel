import { useEffect, useId, useRef, useState } from "react";
import { api } from "../api/client.ts";
import type { CompletionSurvey } from "../api/types.gen.ts";

// 完了の承認のアンケート（docs/features/before-start-evaluation.md「1. アンケート」）。完了を承認する画面（あなた待ちの行・課題の詳細の判断の箱）と、
// 完了した課題の詳細が同じ部品を使う。押すたびに保存し、保存のボタンは置かない。答えの有無・保存中・失敗で、承認の操作は変えない。
// 保存は 1 本の列に並べて順に送るので、続けて速く押しても最後に押したものが残る。

export const SURVEY_QUESTION =
  "頼んだものになりましたか?(答えなくてもかまいません)";
export const SURVEY_REASON_LEAD = "いちばん近い理由";
export const SURVEY_FAILED_TEXT =
  "答えを保存できませんでした。もう一度押してください。";

const ANSWERS: ReadonlyArray<readonly [string, string]> = [
  ["good", "良い"],
  ["fair", "普通"],
  ["poor", "悪い"],
];
const REASONS: ReadonlyArray<readonly [string, string]> = [
  ["too_much", "やりすぎ"],
  ["not_enough", "足りない"],
  ["wrong_direction", "方向が違う"],
  ["hard_to_use", "使いにくい"],
];

// 選ぶ操作は onClick で受ける（押した理由をもう一度押すと外せるように、選んでいるものの再選択も拾う）。
const noop = () => undefined;

const chains = new Map<string, Promise<void>>();

interface Choice {
  answer: string;
  reason: string | null;
}

const choiceOf = (s: CompletionSurvey | null): Choice | null =>
  s === null ? null : { answer: s.answer, reason: s.reason };

export function CompletionSurveyView({
  agentName,
  id,
  saved,
}: {
  agentName: string;
  id: string;
  // 画面が読んでいる、保存されている答え（無ければ null）。
  saved: CompletionSurvey | null;
}) {
  const questionId = useId();
  const [stored, setStored] = useState<Choice | null>(choiceOf(saved));
  // 押してからサーバが答えるまでの、選んだ印。無ければ保存されている答えを出す。
  const [pending, setPending] = useState<Choice | null>(null);
  const [failed, setFailed] = useState(false);
  const inflight = useRef(0);
  // サーバが知っている最新の答え（読み直した値か、保存の応答）。保存が済んだ・失敗したときの戻り先。
  const known = useRef<Choice | null>(choiceOf(saved));
  // 続けて押したときの「いま選んでいる答え」（描画を待たずに最後の押しを土台にする）。
  const current = useRef<Choice | null>(stored);
  const savedKey = saved === null ? "" : `${saved.answer}|${saved.reason}`;
  const keyRef = useRef(savedKey);
  useEffect(() => {
    // 読み直しで保存されている答えが変わったら追う（送っている間は、送ったものを優先する）。
    if (keyRef.current === savedKey) return;
    keyRef.current = savedKey;
    const next = choiceOf(saved);
    known.current = next;
    if (inflight.current > 0) return;
    setStored(next);
    current.current = next;
  }, [savedKey, saved]);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const chainKey = `${agentName}/${id}`;

  const shown = pending ?? stored;
  const choose = (next: Choice) => {
    if (
      current.current?.answer === next.answer &&
      current.current.reason === next.reason
    )
      return;
    current.current = next;
    setFailed(false);
    setPending(next);
    inflight.current += 1;
    // 保存の列は課題ごとに 1 本（部品が作り直されても、前の部品の保存と並行して送らない）。
    const prev = chains.get(chainKey) ?? Promise.resolve();
    const run = prev.then(async () => {
      try {
        const r = await api.saveSurvey(agentName, id, next.answer, next.reason);
        if (!mounted.current) return;
        known.current = { answer: r.survey.answer, reason: r.survey.reason };
        setStored(known.current);
        setFailed(false);
      } catch {
        if (mounted.current) setFailed(true);
      } finally {
        inflight.current -= 1;
        if (inflight.current === 0) {
          // 全部送り終えた。選んだ印を保存されている答えへそろえる（失敗したときは、ここで保存されている答えへ戻る）。
          if (mounted.current) {
            setPending(null);
            setStored(known.current);
            current.current = known.current;
          }
        }
      }
    });
    chains.set(chainKey, run);
    run.then(() => {
      if (chains.get(chainKey) === run) chains.delete(chainKey);
    });
  };
  const pickAnswer = (answer: string) => {
    const now = current.current;
    // 「普通」と「悪い」の間では、選んでいる理由を一緒に送って残す。「良い」は理由なし。
    const keep =
      answer !== "good" && now !== null && now.answer !== "good"
        ? now.reason
        : null;
    choose({ answer, reason: keep });
  };
  const pickReason = (reason: string) => {
    const now = current.current;
    if (now === null || now.answer === "good") return;
    choose({
      answer: now.answer,
      reason: now.reason === reason ? null : reason,
    });
  };

  const showReasons = shown !== null && shown.answer !== "good";
  return (
    <section
      className="survey"
      aria-labelledby={questionId}
      data-testid="completion-survey"
    >
      <p id={questionId} className="survey-question">
        {SURVEY_QUESTION}
      </p>
      <div
        className="survey-choices"
        role="radiogroup"
        aria-labelledby={questionId}
      >
        {ANSWERS.map(([value, text]) => (
          <label key={value} className="survey-choice">
            <input
              type="radio"
              name={`${questionId}-answer`}
              checked={shown?.answer === value}
              data-testid={`survey-answer-${value}`}
              onClick={() => pickAnswer(value)}
              onChange={noop}
            />
            {text}
          </label>
        ))}
      </div>
      {showReasons && (
        <div
          className="survey-choices survey-reasons"
          role="radiogroup"
          aria-label={SURVEY_REASON_LEAD}
          data-testid="survey-reasons"
        >
          {REASONS.map(([value, text]) => (
            <label key={value} className="survey-choice">
              <input
                type="radio"
                name={`${questionId}-reason`}
                checked={shown?.reason === value}
                data-testid={`survey-reason-${value}`}
                onClick={() => pickReason(value)}
                onChange={noop}
              />
              {text}
            </label>
          ))}
        </div>
      )}
      {failed && (
        <p role="alert" className="error-text" data-testid="survey-error">
          {SURVEY_FAILED_TEXT}
        </p>
      )}
    </section>
  );
}
