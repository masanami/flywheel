import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { LiveState } from "../live/useLive.ts";
import { ErrorText } from "../parts/ErrorText.tsx";
import { FigureView } from "../parts/FigureView.tsx";
import { IssueLifecycleView } from "../parts/IssueLifecycleView.tsx";
import { IssueNumberTag } from "../parts/ListMarks.tsx";
import { Loading } from "../parts/Loading.tsx";
import { SpecDocument } from "../parts/SpecDocument.tsx";
import { safeHref } from "../safeHref.ts";
import {
  BACKGROUND_HEADING,
  CRUMB_CHALLENGE,
  JUDGE_AI_LABEL,
  JUDGE_HUMAN_LABEL,
} from "../screens/challenge/words.ts";
import { NotFound } from "../shell/NotFound.tsx";
import { TOP_ITEMS } from "../shell/TopBar.tsx";
import { type ChallengeView, hrefOf } from "../shell/route.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { DetailStages } from "./DetailStages.tsx";
import { JudgeStatus, JudgeUsed, SourceInfo } from "./Items.tsx";
import { Body, PlanView } from "./PlanView.tsx";
import { PrototypeLinks } from "./PrototypeLinks.tsx";
import { Relation } from "./Relation.tsx";
import { RequirementSection } from "./RequirementSection.tsx";
import { SourceChildren, TreeView } from "./TreeView.tsx";
import { Waiting, showsSpecDraftHold } from "./Waiting.tsx";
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
    () => api.challenge(agentName, id),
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
      {/* 判断の箱（試作 v8 の .st-judge）: 区分の札・あなたを待っているもの（要約・推奨・ボタン）・使った額を 1 つにまとめる。 */}
      <section
        data-testid="detail-judgment"
        className="detail-judge"
        data-turn={humanTurn ? "human" : "ai"}
        aria-label={humanTurn ? JUDGE_HUMAN_LABEL : JUDGE_AI_LABEL}
      >
        <JudgeStatus show={show} humanTurn={humanTurn} />
        <Waiting
          impact={impact}
          live={live}
          show={show}
          agentName={agentName}
          reload={reload}
        />
        <JudgeUsed show={show} />
      </section>
      {show.challenge.description.trim() ||
      show.stages.figure?.trim() ||
      show.request_document?.prototype ||
      show.requirement ||
      show.source_binding ||
      show.source_children.length ||
      show.issue_lifecycle ? (
        <section
          className="detail-section"
          aria-label={BACKGROUND_HEADING}
          data-testid="detail-background"
        >
          <h3>{BACKGROUND_HEADING}</h3>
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
      {canOpenSpec(show.challenge) && !showsSpecDraftHold(show) ? (
        <SpecDocument
          key={specDocumentKey(agentName, show.challenge)}
          agentName={agentName}
          challengeId={id}
        />
      ) : null}
      {/* 試作 v8 の並び: 背景 → タスク → 関係 → 期待する結果 → やらないこと → 決めてほしいこと → 決めた問い */}
      <TreeView show={show} agentName={agentName} />
      <Relation
        show={show}
        agentName={agentName}
        titleOf={titleOf}
        stateLabelOf={stateLabelOf}
      />
      <DetailStages show={show} />
      <PlanView
        key={`${agentName}/${id}`}
        show={show}
        focusPlan={view === "plan"}
      />
    </article>
  );
}
