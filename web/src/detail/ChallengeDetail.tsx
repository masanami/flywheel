import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import { LOADING_TEXT } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { FigureView } from "../parts/FigureView.tsx";
import { IssueLifecycleView } from "../parts/IssueLifecycleView.tsx";
import { SpecDocument } from "../parts/SpecDocument.tsx";
import { BACKGROUND_HEADING } from "../screens/challenge/words.ts";
import { NotFound } from "../shell/NotFound.tsx";
import { type ChallengeView, hrefOf } from "../shell/route.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { DetailStages } from "./DetailStages.tsx";
import { SourceInfo, StatusBand } from "./Items.tsx";
import { Body, PlanView } from "./PlanView.tsx";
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
  workspacePath,
  id,
  view,
}: {
  live: LiveState;
  agentName: string;
  workspacePath: string;
  id: string;
  view: ChallengeView;
}) {
  const { result, reload } = useScreenData(
    live,
    agentName,
    () => api.challenge(agentName, id),
    [id],
  );
  const home = hrefOf({ kind: "agent", name: agentName, screen: "now" });
  if (result.state === "loading") return <p>{LOADING_TEXT}</p>;
  if (result.state === "error") {
    const e = result.error;
    if (e instanceof ApiError && e.code === "not_found") {
      return <NotFound homeHref={home} />;
    }
    return <p role="alert">{e instanceof Error ? e.message : String(e)}</p>;
  }
  const show = result.data;
  const titleOf = (cid: string) =>
    live.data[agentName]?.challenges?.challenges.find((c) => c.id === cid)
      ?.title;
  const stateLabelOf = (cid: string) =>
    live.data[agentName]?.challenges?.challenges.find((c) => c.id === cid)
      ?.status_label;
  return (
    <article
      className="detail"
      data-testid="challenge-detail"
      aria-labelledby="detail-title"
    >
      <h2 id="detail-title" data-testid="detail-title">
        {show.challenge.title}
      </h2>
      {show.card.headline?.trim() && (
        <p className="detail-headline">{show.card.headline}</p>
      )}
      <StatusBand show={show} />
      <div data-testid="detail-judgment" className="detail-judgment">
        <Waiting
          show={show}
          agentName={agentName}
          workspacePath={workspacePath}
          reload={reload}
        />
        {/* 後続の判断操作はこの判断領域に配置する。 */}
      </div>
      {show.challenge.description.trim() ||
      show.stages.figure?.trim() ||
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
      <Relation
        show={show}
        agentName={agentName}
        titleOf={titleOf}
        stateLabelOf={stateLabelOf}
      />
      {canOpenSpec(show.challenge) && !showsSpecDraftHold(show) ? (
        <SpecDocument
          key={specDocumentKey(agentName, show.challenge)}
          agentName={agentName}
          challengeId={id}
        />
      ) : null}
      <TreeView show={show} agentName={agentName} titleOf={titleOf} />
      <DetailStages show={show} agentName={agentName} />
      <PlanView
        key={`${agentName}/${id}`}
        show={show}
        focusPlan={view === "plan"}
      />
    </article>
  );
}
