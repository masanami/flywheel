import { api } from "../api/client.ts";
import type {
  ApprovalPlan,
  PlanDetail,
  ShowCardResponse,
  SpecDraftAnswer,
  StageIssue,
} from "../api/types.gen.ts";
import { BUDGET_UNSET_TEXT } from "../labels.ts";
import { NO_OPEN_QUESTIONS_TEXT } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { ClampedText } from "../parts/ClampedText.tsx";
import {
  SOURCE_SCOPE_PARTIAL_TEXT,
  SOURCE_SCOPE_WHOLE_TEXT,
} from "../parts/PlanApprovalPanel.tsx";
import { PlanQuestionView } from "../parts/PlanQuestionView.tsx";
import { IssuesView } from "../parts/StagesDetail.tsx";
import {
  BUDGET_LABEL,
  COST_LABEL,
  ISSUES_HEADING,
  SPEC_COST_NOTE,
} from "../screens/challenge/words.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { usd } from "../usd.ts";
import { firstSentence } from "./firstSentence.ts";

export const WHAT_HEADING = "何を・どこまで";
export const WHY_HEADING = "なぜいま";
export const COST_HEADING = "費用の上限";
export const AI_DECISIONS_HEADING = "AI が決めたこと";
const AI_DECISION_QUESTION = "問い";
const AI_DECISION_DECIDED = "決めたこと";
const AI_DECISION_BASIS = "根拠";

// 計画の承認待ちの間だけ、承認の要約の API（Issue の作成先と、本文の無い計画の要旨）を読む。
// それ以外では読まず null を返す。読めなかったときも null（画面は詳細の応答の値だけで出す）。
export function useApprovalPlan(
  live: LiveState,
  agentName: string,
  id: string,
  awaiting: boolean,
  // 詳細が読んだ最新の計画の版。承認の要約の版と違えば、違う版の値を併記しないよう使わない。
  version: number | null,
): ApprovalPlan | null {
  const { result } = useScreenData(
    live,
    agentName,
    async (signal) => {
      if (!awaiting) return null;
      const r = await api.approvalSummary(agentName, id, signal);
      return r.approval.kind === "plan" ? r.approval.plan : null;
    },
    [id, awaiting],
  );
  const plan = result.state === "ready" ? result.data : null;
  return plan !== null && plan.version === version ? plan : null;
}

export const latestPlanOf = (show: ShowCardResponse): PlanDetail | undefined =>
  [...show.plans].sort((a, b) => b.version - a.version)[0];

// 旧い形の論点（stages.issues。答えを記録する仕組みの無いもの）。決定の回答（issues_answer）があれば出さない。
// 構造化された計画の問いと同じ文のものは、構造化の側を優先して出さない。
export function legacyIssuesOf(show: ShowCardResponse): StageIssue[] {
  if (show.stages.issues_answer?.trim()) return [];
  const texts = (latestPlanOf(show)?.topics ?? []).flatMap((t) =>
    t.questions.map((q) => q.question),
  );
  return (show.stages.issues ?? [])
    .filter(
      (i) =>
        i.question.trim() ||
        i.options.some((o) => o.label.trim() || o.example?.trim()),
    )
    .filter((q) => !texts.includes(q.question));
}

// 何を・どこまで、なぜいま。承認の本文（plans[].brief）を文字のまま出す。
// 本文の無い計画では、何を・どこまでに計画の要旨（無ければ計画の本文）を出し、なぜいまは出さない。
export function PlanBrief({
  show,
  approvalPlan,
}: { show: ShowCardResponse; approvalPlan: ApprovalPlan | null }) {
  const plan = latestPlanOf(show);
  if (!plan) return null;
  const brief = plan.brief;
  const fallback = approvalPlan?.summary?.trim() || plan.body.trim() || null;
  if (brief === null && fallback === null) return null;
  return (
    <>
      <section
        className="detail-section"
        aria-label={WHAT_HEADING}
        data-testid="detail-what"
      >
        <h3>{WHAT_HEADING}</h3>
        {brief !== null ? (
          <p className="plan-brief-text">{brief.what}</p>
        ) : (
          <Markdown text={fallback ?? ""} />
        )}
      </section>
      {brief !== null ? (
        <section
          className="detail-section"
          aria-label={WHY_HEADING}
          data-testid="detail-why"
        >
          <h3>{WHY_HEADING}</h3>
          <p className="plan-brief-text">{brief.why}</p>
        </section>
      ) : null}
    </>
  );
}

// 決めてほしいこと。承認待ちの間だけ、答えが要る問いの付いた論点ごとに、論点の題名・決めたこと・問いを出す。
// 旧い形の論点は、いまと同じ条件で出し、件数には数えない。
export function PlanDecide({ show }: { show: ShowCardResponse }) {
  const awaiting = show.challenge.status === "awaiting_plan_approval";
  const legacy = legacyIssuesOf(show);
  if (!awaiting && legacy.length === 0) return null;
  const topics = awaiting
    ? (latestPlanOf(show)?.topics ?? []).filter((t) =>
        t.questions.some((q) => q.answer === null),
      )
    : [];
  return (
    <section
      className="detail-section"
      aria-label={ISSUES_HEADING}
      data-testid="detail-decide"
    >
      <h3>{ISSUES_HEADING}</h3>
      {awaiting && topics.length === 0 ? (
        <p data-testid="open-questions-none">{NO_OPEN_QUESTIONS_TEXT}</p>
      ) : null}
      {topics.map((t, i) => (
        <article
          key={`${i}:${t.title}`}
          className="plan-topic"
          data-testid="decide-topic"
        >
          <h4>{t.title}</h4>
          {t.decision.trim() ? <Markdown text={t.decision} /> : null}
          {t.questions
            .filter((q) => q.answer === null)
            .map((q) => (
              <PlanQuestionView key={q.number} q={q} showExample />
            ))}
        </article>
      ))}
      {legacy.length > 0 ? (
        <IssuesView issues={legacy} detail embedded />
      ) : null}
    </section>
  );
}

// 費用の上限の節。値のあるものだけを出す。上限は無ければ「未設定」。
// 上限・見込み・理由は詳細の応答の budget を使う（計画の承認待ちの間、core はこれを承認を待つ版の値で返す。
// internal/core/budget_task.go の loadChallengeDetailBudget）。
export function CostSection({
  show,
  approvalPlan,
  awaiting,
}: {
  show: ShowCardResponse;
  approvalPlan: ApprovalPlan | null;
  // 使った額・仕様づくりの額も出すか。計画の承認以外の判断の箱は、これらを箱の中に持つ（変えない）ので、重ねて出さない。
  awaiting: boolean;
}) {
  const { budget, tree, challenge } = show;
  const reason = budget.limit_reason?.trim();
  const issueRepo = approvalPlan?.issue_repo;
  // 承認待ちの間は、承認を待つ版の範囲（承認の要約）を使う。読めるまでは出さない（承認済みの値は前の版のもの）。
  const scopeValue = awaiting
    ? (approvalPlan?.source_issue_scope ?? null)
    : challenge.source_issue_scope;
  const scopeKnown = !awaiting || approvalPlan !== null;
  const scope =
    show.source_binding && scopeKnown
      ? scopeValue === "partial"
        ? SOURCE_SCOPE_PARTIAL_TEXT
        : SOURCE_SCOPE_WHOLE_TEXT
      : null;
  return (
    <section
      className="detail-section"
      aria-label={COST_HEADING}
      data-testid="detail-cost"
    >
      <h3>{COST_HEADING}</h3>
      <dl className="detail-items detail-cost">
        <div data-testid="cost-limit">
          <dt>{BUDGET_LABEL}</dt>
          <dd>
            {budget.limit_usd !== null ? (
              <>
                <b data-testid="cost-limit-amount">{usd(budget.limit_usd)}</b>{" "}
                USD
              </>
            ) : (
              BUDGET_UNSET_TEXT
            )}
          </dd>
        </div>
        {reason ? (
          <div data-testid="cost-limit-reason">
            <dt>上限の理由</dt>
            <dd>{reason}</dd>
          </div>
        ) : null}
        {budget.estimate_usd !== null ? (
          <div data-testid="cost-estimate">
            <dt>費用の見込み</dt>
            <dd>
              <b>{usd(budget.estimate_usd)}</b> USD
            </dd>
          </div>
        ) : null}
        <>
          <div data-testid="cost-used">
            <dt>{COST_LABEL}</dt>
            <dd>
              <b data-testid={awaiting ? "cost" : "cost-section-amount"}>
                {usd(tree.cost_usd)}
              </b>{" "}
              USD
            </dd>
          </div>
          <div data-testid={awaiting ? "spec-cost" : "spec-cost-section"}>
            <dt>仕様づくり</dt>
            <dd>
              <b>{usd(challenge.spec_cost_usd)}</b> USD{SPEC_COST_NOTE}
            </dd>
          </div>
        </>
        {issueRepo ? (
          <div data-testid="cost-issue-repo">
            <dt>Issue 作成先</dt>
            <dd>{issueRepo}</dd>
          </div>
        ) : null}
        {scope !== null ? (
          <div data-testid="cost-source-scope">
            <dt>取り込み元の Issue</dt>
            <dd>{scope}</dd>
          </div>
        ) : null}
      </dl>
    </section>
  );
}

interface AiDecision {
  key: string;
  title: string;
  question: string | null;
  decided: string;
  basis: string[];
}

// 仕様の下書きで AI（スーパーバイザー）が答えた問い（記録された順）。
export function supervisorAnswers(show: ShowCardResponse): SpecDraftAnswer[] {
  return (show.challenge.spec_draft?.answers ?? []).filter(
    (a) => a.kind !== "note" && a.by === "supervisor",
  );
}

// オーナーが答えた問いと添え書き（「決めた問いと回答」に出す）。
export function ownerAnswers(show: ShowCardResponse): SpecDraftAnswer[] {
  return (show.challenge.spec_draft?.answers ?? []).filter(
    (a) => a.kind === "note" || a.by !== "supervisor",
  );
}

// AI が決めたこと: 問いが 1 つも付いていない計画の論点を先、スーパーバイザーが答えた下書きの問いを後に、記録された順で並べる。
export function aiDecisionsOf(show: ShowCardResponse): AiDecision[] {
  const out: AiDecision[] = [];
  for (const [i, t] of (latestPlanOf(show)?.topics ?? []).entries())
    if (t.questions.length === 0)
      out.push({
        key: `topic:${i}`,
        title: t.title,
        question: null,
        decided: t.decision,
        basis: [],
      });
  for (const [i, a] of supervisorAnswers(show).entries())
    out.push({
      key: `answer:${i}`,
      title: a.title?.trim() ? a.title : firstSentence(a.question),
      question: a.question,
      decided: a.answer,
      basis: a.basis.map((b) =>
        b.locator !== "" ? `${b.path}（${b.locator}）` : b.path,
      ),
    });
  return out;
}

export function AiDecisions({ show }: { show: ShowCardResponse }) {
  const items = aiDecisionsOf(show);
  if (items.length === 0) return null;
  return (
    <details
      className="detail-section detail-ai-decisions"
      data-testid="detail-ai-decisions"
    >
      <summary>{AI_DECISIONS_HEADING}</summary>
      <ul className="detail-ai-list">
        {items.map((d) => (
          <li key={d.key}>
            <details data-testid="ai-decision">
              <summary data-testid="ai-decision-title">{d.title}</summary>
              {d.question?.trim() ? (
                <div data-field="question">
                  <b>{AI_DECISION_QUESTION}:</b>{" "}
                  <ClampedText text={d.question} />
                </div>
              ) : null}
              {d.decided.trim() ? (
                <div data-field="decided">
                  <b>{AI_DECISION_DECIDED}:</b> <ClampedText text={d.decided} />
                </div>
              ) : null}
              {d.basis.map((b, j) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
                <p key={j} data-field="basis">
                  <b>{AI_DECISION_BASIS}:</b> {b}
                </p>
              ))}
            </details>
          </li>
        ))}
      </ul>
    </details>
  );
}
