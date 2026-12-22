import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { ShowCardResponse } from "../api/types.gen.ts";
import type { LiveState } from "../live/useLive.ts";
import { CompletionSurveyView } from "../parts/CompletionSurvey.tsx";
import { ErrorText } from "../parts/ErrorText.tsx";
import { FigureView } from "../parts/FigureView.tsx";
import { IssueLifecycleView } from "../parts/IssueLifecycleView.tsx";
import { ImpactTag, IssueNumberTag } from "../parts/ListMarks.tsx";
import { Loading } from "../parts/Loading.tsx";
import { SpecDocument } from "../parts/SpecDocument.tsx";
import { safeHref } from "../safeHref.ts";
import {
  BACKGROUND_HEADING,
  CRUMB_CHALLENGE,
  JUDGE_AI_LABEL,
  JUDGE_HUMAN_LABEL,
  SOURCE_HEADING,
} from "../screens/challenge/words.ts";
import { NotFound } from "../shell/NotFound.tsx";
import { TOP_ITEMS } from "../shell/TopBar.tsx";
import { type ChallengeView, hrefOf } from "../shell/route.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { DetailAnswers, DetailExpected } from "./DetailStages.tsx";
import { JudgeStatus, JudgeUsed, SourceInfo } from "./Items.tsx";
import { OperationQuestionHistory } from "./OperationQuestionHistory.tsx";
import {
  AiDecisions,
  CostSection,
  PlanBrief,
  PlanDecide,
  latestPlanOf,
  useApprovalPlan,
} from "./PlanSections.tsx";
import { Body, PlanView } from "./PlanView.tsx";
import { PrototypeLinks } from "./PrototypeLinks.tsx";
import { Relation } from "./Relation.tsx";
import { RequirementSection } from "./RequirementSection.tsx";
import { SpecRounds } from "./SpecRounds.tsx";
import { SourceChildren, TreeView } from "./TreeView.tsx";
import {
  KindTag,
  Waiting,
  isProposal,
  needsHumanEntryOf,
  showsSpecDraftHold,
} from "./Waiting.tsx";
import { canOpenSpec, specDocumentKey } from "./specLocation.ts";

// 課題の詳細の画面。理解と判断のための情報を一続きに出す。
// 課題の詳細の API は、この画面を開いている間だけ読み、そのエージェントの変化の通し番号が進んだら読み直す。
// 応答が返るまでは「見つかりません」を出さない（not_found の応答だけが見つかりませんになる）。
export function ChallengeDetail({
  live,
  agentName,
  id,
  view,
}: {
  live: LiveState;
  agentName: string;
  id: string;
  view: ChallengeView;
}) {
  const { result, reload } = useScreenData(
    live,
    agentName,
    (signal) => api.challenge(agentName, id, signal),
    [id],
  );
  const home = hrefOf({ kind: "agent", name: agentName, screen: "waiting" });
  if (result.state === "loading") return <Loading />;
  if (result.state === "error") {
    const e = result.error;
    if (e instanceof ApiError && e.code === "not_found") {
      return <NotFound homeHref={home} />;
    }
    return <ErrorText error={e} />;
  }
  const show = result.data;
  const titleOf = (cid: string) =>
    live.data[agentName]?.challenges?.challenges.find((c) => c.id === cid)
      ?.title;
  const stateLabelOf = (cid: string) =>
    live.data[agentName]?.challenges?.challenges.find((c) => c.id === cid)
      ?.status_label;
  // 人の番（あなたを待っているものがある）なら橙、AI が進めているときは紫の箱（試作 v8 の .st-judge・.st-judge.running）。
  const humanTurn = show.card.next_human_actions.length > 0;
  // パンくずの戻り先: 人の番なら「あなた待ち」、ほかは「仕事の状態」。
  const crumbScreen = humanTurn ? "waiting" : "work";
  const crumbLabel =
    TOP_ITEMS.find((it) => it.screen === crumbScreen)?.label ?? "";
  // 承認したときの影響は、あなた待ちの一覧と同じ core の値（状況の API の行）を使う。
  const impact = live.needsHuman?.workspaces
    .find((w) => w.name === agentName)
    ?.needs_human.challenges.find((c) => c.id === id)?.impact;
  const awaitingPlan = show.card.next_human_actions.includes("approve_plan");
  const hasBackground = Boolean(
    show.challenge.description.trim() ||
      show.stages.figure?.trim() ||
      show.request_document?.prototype ||
      show.requirement,
  );
  return (
    <article
      className="detail"
      data-testid="challenge-detail"
      aria-labelledby="detail-title"
    >
      <p className="detail-crumb" data-testid="detail-crumb">
        <a
          href={hrefOf({ kind: "agent", name: agentName, screen: crumbScreen })}
        >
          {crumbLabel}
        </a>{" "}
        ／ {CRUMB_CHALLENGE}{" "}
        <span className="issue-tag" data-testid="challenge-id">
          {show.challenge.id}
        </span>{" "}
        <IssueNumberTag
          number={show.tree.issue_number}
          href={safeHref(show.source_binding?.url)}
        />
      </p>
      <h2 id="detail-title" data-testid="detail-title">
        {show.challenge.title}
      </h2>
      {show.card.headline?.trim() && (
        <p className="detail-headline">{show.card.headline}</p>
      )}
      {awaitingPlan ? (
        <div className="detail-plan-tags" data-testid="detail-plan-tags">
          <JudgeStatus show={show} humanTurn={humanTurn} />
          <KindTag
            action="approve_plan"
            proposal={isProposal(needsHumanEntryOf(live, agentName, id))}
          />
          <ImpactTag impact={impact} />
        </div>
      ) : null}
      {/* 判断の箱（試作 v8 の .st-judge）: 区分の札・あなたを待っているもの（要約・推奨・ボタン）・使った額を 1 つにまとめる。
          計画の承認待ちの箱は、件数とボタンだけにする（札は題名の下、使った額は費用の上限の節へ移した）。 */}
      <section
        data-testid="detail-judgment"
        className="detail-judge"
        data-turn={humanTurn ? "human" : "ai"}
        aria-label={humanTurn ? JUDGE_HUMAN_LABEL : JUDGE_AI_LABEL}
      >
        {awaitingPlan ? null : (
          <JudgeStatus show={show} humanTurn={humanTurn} />
        )}
        <Waiting
          impact={impact}
          live={live}
          show={show}
          agentName={agentName}
          reload={reload}
        />
        {awaitingPlan ? null : <JudgeUsed show={show} />}
      </section>
      {/* 完了した課題のアンケート（判断の箱のすぐ下。flywheel が自動で完了させた課題も同じ）。完了確認待ちのときは、
          承認の画面（CompletionApproval）の中に出る。 */}
      {show.challenge.status === "done" && (
        <CompletionSurveyView
          key={`survey/${agentName}/${id}`}
          agentName={agentName}
          id={id}
          saved={show.survey}
        />
      )}
      {/* 並び: 判断の箱 → 何を・どこまで → なぜいま → 決めてほしいこと → 計画のタスク → 費用の上限（開いたまま）
          → AI が決めたこと → 期待する結果 → やらないこと → 背景 → 計画の本文（畳む）→ 残す情報 */}
      <PlanFacts
        live={live}
        show={show}
        agentName={agentName}
        awaiting={awaitingPlan}
      />
      <AiDecisions show={show} />
      <SpecRounds show={show} />
      <DetailExpected show={show} />
      {hasBackground ? (
        <details
          className="detail-section"
          aria-label={BACKGROUND_HEADING}
          data-testid="detail-background"
          open={show.plans.length === 0}
        >
          <summary>{BACKGROUND_HEADING}</summary>
          {show.challenge.description.trim() && (
            <div data-testid="detail-description">
              <Body text={show.challenge.description} />
            </div>
          )}
          <PrototypeLinks
            workspace={agentName}
            prototype={show.request_document?.prototype}
          />
          <FigureView
            figure={show.stages.figure?.trim() ? show.stages.figure : null}
          />
          {show.requirement && (
            <RequirementSection
              requirement={show.requirement}
              agentName={agentName}
            />
          )}
        </details>
      ) : null}
      <PlanView
        key={`${agentName}/${id}`}
        show={show}
        focusPlan={view === "plan"}
      />
      {canOpenSpec(show.challenge) && !showsSpecDraftHold(show) ? (
        <SpecDocument
          key={specDocumentKey(agentName, show.challenge)}
          agentName={agentName}
          challengeId={id}
        />
      ) : null}
      {/* 背景の外へ出した、取り込み元・子・Issue の状況 */}
      {show.source_binding ||
      show.source_children.length ||
      show.issue_lifecycle ||
      show.requirement?.issue_lifecycle ? (
        <section
          className="detail-section"
          aria-label={SOURCE_HEADING}
          data-testid="detail-source"
        >
          <SourceInfo show={show} />
          <SourceChildren show={show} />
          {show.issue_lifecycle && (
            <IssueLifecycleView
              agentName={agentName}
              status={show.issue_lifecycle}
              onChanged={reload}
            />
          )}
          {show.requirement?.issue_lifecycle && (
            <IssueLifecycleView
              agentName={agentName}
              status={show.requirement.issue_lifecycle}
              onChanged={reload}
            />
          )}
        </section>
      ) : null}
      <OperationQuestionHistory questions={show.operation_questions ?? []} />
      <Relation
        show={show}
        agentName={agentName}
        titleOf={titleOf}
        stateLabelOf={stateLabelOf}
      />
      <DetailAnswers show={show} />
    </article>
  );
}

// 計画の事実の節（開いたまま）: 何を・どこまで → なぜいま → 決めてほしいこと → 計画のタスク → 費用の上限。
// 計画の承認待ちの間だけ、承認の要約の API も読む（Issue の作成先と、本文の無い計画の要旨のため）。
function PlanFacts({
  live,
  show,
  agentName,
  awaiting,
}: {
  live: LiveState;
  show: ShowCardResponse;
  agentName: string;
  awaiting: boolean;
}) {
  const approvalPlan = useApprovalPlan(
    live,
    agentName,
    show.challenge.id,
    awaiting,
    latestPlanOf(show)?.version ?? null,
  );
  return (
    <>
      <PlanBrief show={show} approvalPlan={approvalPlan} />
      <PlanDecide show={show} />
      <TreeView show={show} agentName={agentName} />
      <CostSection
        show={show}
        approvalPlan={approvalPlan}
        awaiting={awaiting}
      />
    </>
  );
}
