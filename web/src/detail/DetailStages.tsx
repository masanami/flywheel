import type { Hold, PlanQuestion, ShowCardResponse } from "../api/types.gen.ts";
import { ClampedText } from "../parts/ClampedText.tsx";
import { NonGoalsView, PairsView } from "../parts/StagesDetail.tsx";
import {
  ANSWERS_HEADING,
  BEFORE_LABEL,
  DONE_CRITERIA_HEADING,
  EXPECTED_HEADING,
} from "../screens/challenge/words.ts";
import { answeredBy } from "../task/DecisionRecords.tsx";
import { shortTime } from "../when.ts";
import { PlanIssues } from "./PlanIssues.tsx";
import { Body } from "./PlanView.tsx";

function Answer({ hold }: { hold: Hold }) {
  return (
    <li>
      {hold.question.trim() && (
        <div>
          <ClampedText text={hold.question} />
        </div>
      )}
      {hold.answer && (
        <div>
          <ClampedText text={hold.answer} />
        </div>
      )}
      <small>
        {answeredBy(hold)}{" "}
        {hold.answered_at && (
          <time dateTime={hold.answered_at}>{shortTime(hold.answered_at)}</time>
        )}
      </small>
    </li>
  );
}

function PlanAnswer({ q }: { q: PlanQuestion }) {
  const a = q.answer;
  const text = a?.text?.trim() || a?.label?.trim() || "";
  return (
    <li data-testid="detail-plan-answer">
      <div>
        <ClampedText text={q.question} />
      </div>
      {text && (
        <div>
          <ClampedText text={text} />
        </div>
      )}
      {a?.recommended && <small>推奨どおり</small>}
    </li>
  );
}

export function DetailStages({ show }: { show: ShowCardResponse }) {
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
  const decision = stages.issues_answer?.trim() ?? "";
  // issues_answer は core が論点用の保留から取り出した回答。ここで個別論点の答えを推測しない。
  const issues = decision
    ? []
    : (stages.issues ?? []).filter(
        (i) =>
          i.question.trim() ||
          i.options.some((o) => o.label.trim() || o.example?.trim()),
      );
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
  const standaloneDecision =
    decision && !answered.some((h) => h.answer?.trim() === decision);
  return (
    <>
      {pairs.length > 0 || challenge.done_criteria.trim() ? (
        <section
          className="detail-section"
          aria-label={EXPECTED_HEADING}
          data-testid="stages-detail"
        >
          <h3>{EXPECTED_HEADING}</h3>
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
        </section>
      ) : null}
      {nonGoals.length > 0 && <NonGoalsView nonGoals={nonGoals} detail />}
      <PlanIssues show={show} legacyIssues={issues} />
      {latest || standaloneDecision || planAnswered.length > 0 ? (
        <section
          className="detail-section"
          aria-label={ANSWERS_HEADING}
          data-testid="detail-answers"
        >
          <h3>{ANSWERS_HEADING}</h3>
          {planAnswered.length > 0 && (
            <ol className="detail-answers">
              {planAnswered.map((q) => (
                <PlanAnswer key={q.number} q={q} />
              ))}
            </ol>
          )}
          {latest && (
            <ol className="detail-answers">
              <Answer hold={latest} />
            </ol>
          )}
          {standaloneDecision && (
            <div>
              <h4>論点の決定</h4>
              <ClampedText text={decision} />
            </div>
          )}
          {older.length > 0 && (
            <details>
              <summary>過去の問いと回答 {older.length} 件</summary>
              <ol className="detail-answers">
                {older.map((h) => (
                  <Answer key={h.hold_id} hold={h} />
                ))}
              </ol>
            </details>
          )}
        </section>
      ) : null}
    </>
  );
}
