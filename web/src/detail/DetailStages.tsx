import type { Hold, PlanQuestion, ShowCardResponse } from "../api/types.gen.ts";
import { WHO_ANSWER_UNRECORDED } from "../labels.ts";
import { ClampedText } from "../parts/ClampedText.tsx";
import { ExplainedHoldHistory } from "../parts/ExplainedHold.tsx";
import { SpecAnswerList } from "../parts/SpecAnswers.tsx";
import { NonGoalsView, PairsView } from "../parts/StagesDetail.tsx";
import { When } from "../parts/When.tsx";
import { hasExplanation } from "../parts/explanation.ts";
import {
  ANSWERS_HEADING,
  BEFORE_LABEL,
  DONE_CRITERIA_HEADING,
  EXPECTED_HEADING,
} from "../screens/challenge/words.ts";
import { answeredBy } from "../task/DecisionRecords.tsx";
import { ownerAnswers } from "./PlanSections.tsx";
import { Body } from "./PlanView.tsx";

// 決めた問いと回答は引用の形（試作 v8 の .st-qa: 左 3px の線・問いは太字・答えた人と日時は補足の灰）。
function Answer({ hold }: { hold: Hold }) {
  if (hasExplanation(hold))
    return (
      <li data-testid="detail-qa-explained">
        <ExplainedHoldHistory hold={hold} />
        <small className="hint">
          {answeredBy(hold) ?? WHO_ANSWER_UNRECORDED}{" "}
          {hold.answered_at && <When at={hold.answered_at} />}
        </small>
      </li>
    );
  return (
    <li>
      {hold.question.trim() && (
        <div className="detail-qa-q">
          <ClampedText text={hold.question} />
        </div>
      )}
      {hold.answer && (
        <div className="detail-qa-a">
          <ClampedText text={hold.answer} />
        </div>
      )}
      <small className="hint">
        {answeredBy(hold) ?? WHO_ANSWER_UNRECORDED}{" "}
        {hold.answered_at && <When at={hold.answered_at} />}
      </small>
    </li>
  );
}

function PlanAnswer({ q }: { q: PlanQuestion }) {
  const a = q.answer;
  const text = a?.text?.trim() || a?.label?.trim() || "";
  return (
    <li data-testid="detail-plan-answer">
      <div className="detail-qa-q">
        <ClampedText text={q.question} />
      </div>
      {text && (
        <div className="detail-qa-a">
          <ClampedText text={text} />
        </div>
      )}
      {a?.recommended && <small className="hint">推奨どおり</small>}
    </li>
  );
}

// 期待する結果（完了条件を含む）とやらないこと。畳んだ節で出す。値の無い節は出さない。
export function DetailExpected({ show }: { show: ShowCardResponse }) {
  const { stages, challenge } = show;
  // 対は API の順序を保つ。両側とも空の行には表示する情報が無い。
  const pairs = show.pairs.filter(
    (p) =>
      (p.expected &&
        [
          p.expected.scene,
          p.expected.before,
          p.expected.after,
          p.expected.kind,
        ].some((s) => s.trim())) ||
      (p.actual && [p.actual.scene, p.actual.after].some((s) => s.trim())),
  );
  const nonGoals = (stages.non_goals ?? []).filter((g) => g.trim());
  return (
    <>
      {pairs.length > 0 || challenge.done_criteria.trim() ? (
        <details
          className="detail-section"
          aria-label={EXPECTED_HEADING}
          data-testid="stages-detail"
        >
          <summary>{EXPECTED_HEADING}</summary>
          {pairs.length > 0 && (
            <PairsView
              pairs={pairs}
              quietWhenNoActual
              detail
              beforeLabel={BEFORE_LABEL}
            />
          )}
          {challenge.done_criteria.trim() && (
            <div data-testid="detail-done-criteria">
              <h4>{DONE_CRITERIA_HEADING}</h4>
              <Body text={challenge.done_criteria} />
            </div>
          )}
        </details>
      ) : null}
      {nonGoals.length > 0 && <NonGoalsView nonGoals={nonGoals} detail />}
    </>
  );
}

// 決めた問いと回答。オーナーが答えた問い（保留・計画の問い・下書きの問い）と添え書きをまとめる。AI が決めたことは入れない。
export function DetailAnswers({ show }: { show: ShowCardResponse }) {
  const decision = show.stages.issues_answer?.trim() ?? "";
  const answered = show.holds
    .filter((h) => h.answer?.trim())
    // 同時刻の回答は API の順序を維持（安定ソート）。
    .sort(
      (a, b) =>
        (Date.parse(b.answered_at ?? "") || 0) -
        (Date.parse(a.answered_at ?? "") || 0),
    );
  const latest = answered[0];
  const older = answered.slice(1);
  // 計画の問いへの回答（詳細の API の plans[].topics。最新版の回答済みの問い）。
  const latestPlan = [...show.plans].sort((a, b) => b.version - a.version)[0];
  const planAnswered = (latestPlan?.topics ?? [])
    .flatMap((t) => t.questions)
    .filter((q) => q.answer !== null);
  const specOwner = ownerAnswers(show);
  const standaloneDecision =
    decision && !answered.some((h) => h.answer?.trim() === decision);
  if (
    !latest &&
    !standaloneDecision &&
    planAnswered.length === 0 &&
    specOwner.length === 0
  )
    return null;
  return (
    <section
      className="detail-section"
      aria-label={ANSWERS_HEADING}
      data-testid="detail-answers"
    >
      <h3>{ANSWERS_HEADING}</h3>
      {planAnswered.length > 0 && (
        <ol className="detail-qa">
          {planAnswered.map((q) => (
            <PlanAnswer key={q.number} q={q} />
          ))}
        </ol>
      )}
      {specOwner.length > 0 && (
        <div data-testid="detail-spec-owner-answers">
          <SpecAnswerList answers={specOwner} />
        </div>
      )}
      {latest && (
        <ol className="detail-qa">
          <Answer key={latest.hold_id} hold={latest} />
        </ol>
      )}
      {standaloneDecision && (
        <ol className="detail-qa">
          <li>
            <div className="detail-qa-q">論点の決定</div>
            <div className="detail-qa-a">
              <ClampedText text={decision} />
            </div>
          </li>
        </ol>
      )}
      {older.length > 0 && (
        <details className="detail-fold">
          <summary>過去の問いと回答 {older.length} 件</summary>
          <ol className="detail-qa">
            {older.map((h) => (
              <Answer key={h.hold_id} hold={h} />
            ))}
          </ol>
        </details>
      )}
    </section>
  );
}
