import { useState } from "react";
import { api } from "../api/client.ts";
import { isNotAwaitingError } from "../api/error.ts";
import type { ApprovalSummary, ReleaseOnlyStart } from "../api/types.gen.ts";
import { APPROVAL_REJECT_NOTE, guidesForContext } from "../guidance.ts";
import {
  BUTTON_LABELS,
  FLOW_LABELS,
  LOADING_TEXT,
  PLAN_TASK_FLOWS_HEADING,
  PLAN_TASK_FLOW_REASON_LABEL,
  TASK_FLOW_LABEL,
  label,
} from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { ClampedText } from "../parts/ClampedText.tsx";
import { FigureView } from "../parts/FigureView.tsx";
import { PlanTopicView } from "../parts/PlanTopicView.tsx";
import { SpecAnswerList } from "../parts/SpecAnswers.tsx";
import { SpecDocument } from "../parts/SpecDocument.tsx";
import { IssuesAnswerView, IssuesView } from "../parts/StagesDetail.tsx";
import {
  CONFLICT_TEXT,
  PLAN_UPDATED_TEXT,
  usePlanApprove,
  usePlanUpdated,
} from "../parts/usePlanApprove.ts";
import { CycleStartButton } from "../shell/CycleStartButton.tsx";
import { CycleStartLine } from "../shell/CycleStartLine.tsx";
import { ReleaseOnlyLine } from "../shell/ReleaseOnlyLine.tsx";
import { hrefOf } from "../shell/route.ts";
import { type ScreenData, useScreenData } from "../shell/useScreenData.ts";
import { TaskTree } from "../tree/TaskTree.tsx";
import { usd } from "../usd.ts";

export const NOT_AWAITING_PLAN_TEXT =
  "この課題は、計画の承認待ちではありません。";
export const APPROVED_TEXT = "承認しました。";
export { CONFLICT_TEXT, PLAN_UPDATED_TEXT };
export const RECOMMEND_OK_TEXT = "推奨のままでよければ、そのまま承認できます。";
export const NO_QUESTIONS_TEXT = "問いはありません。";
export const BUDGET_UNSET_TEXT = "未設定";

// 計画の承認の画面。承認の要約の API の応答から、計画の中身（方針・完了したら見えるもの・やらないこと・
// ツリー・問いと推奨・予算の見込みと上限・統合先）を出す。区分（phase）は応答の値をそのまま出し、画面では導かない。
// 画面のボタンで受けるのは「承認」と、承認の後の「サイクルを回す」だけ。
export function PlanApprovalScreen({
  live,
  agentName,
  id,
  workspacePath,
}: {
  live: LiveState;
  agentName: string;
  id: string;
  workspacePath: string;
}) {
  const { result, reload } = useScreenData(
    live,
    agentName,
    () => api.approvalSummary(agentName, id),
    [id],
  );
  // 承認が通った後は、課題の状態が進んで要約が読めなくなるので、読み直した結果ではなく、承認した時点の題名で出す。
  const [approved, setApproved] = useState<{
    title: string;
    cycle: string;
    releaseOnly?: ReleaseOnlyStart | null;
  } | null>(null);
  // 開いている間に、読み直しで計画の版が変わったら知らせる（承認の口へ送る版は表示している応答の版のまま）。
  const shownVersion =
    result.state === "ready" && result.data.approval.kind === "plan"
      ? result.data.approval.version
      : null;
  const { updated, clear: clearUpdated } = usePlanUpdated(shownVersion);
  const challengeHref = hrefOf({
    kind: "challenge",
    name: agentName,
    id,
    view: "tree",
  });

  if (approved) {
    const data = live.data[agentName];
    return (
      <section aria-labelledby="screen-title" data-testid="plan-approved">
        <h2 id="screen-title">計画の承認: {approved.title}</h2>
        <output className="plan-approved-note">{APPROVED_TEXT}</output>
        <CycleStartLine reason={approved.cycle} />
        <ReleaseOnlyLine release={approved.releaseOnly} />
        <p>
          <a href={challengeHref}>課題の詳細を開く</a>
        </p>
        <CycleStartButton
          workspace={agentName}
          total={data?.status?.cycle_work.total ?? 0}
          cycleState={data?.cycle?.state ?? ""}
        />
      </section>
    );
  }
  return (
    <Body
      result={result}
      reload={reload}
      agentName={agentName}
      id={id}
      workspacePath={workspacePath}
      challengeHref={challengeHref}
      updated={updated}
      onApproveStart={clearUpdated}
      onApproved={(title, cycle, releaseOnly) =>
        setApproved({ title, cycle, releaseOnly })
      }
    />
  );
}

function NotAwaiting({ href }: { href: string }) {
  return (
    <section aria-labelledby="screen-title" data-testid="plan-not-awaiting">
      <h2 id="screen-title">計画の承認</h2>
      <p>{NOT_AWAITING_PLAN_TEXT}</p>
      <p>
        <a href={href}>課題の詳細を開く</a>
      </p>
    </section>
  );
}

function Body({
  result,
  reload,
  agentName,
  id,
  workspacePath,
  challengeHref,
  updated,
  onApproveStart,
  onApproved,
}: {
  result: ScreenData<{ approval: ApprovalSummary }>;
  reload: () => void;
  agentName: string;
  id: string;
  workspacePath: string;
  challengeHref: string;
  updated: boolean;
  onApproveStart: () => void;
  onApproved: (
    title: string,
    cycle: string,
    releaseOnly?: ReleaseOnlyStart | null,
  ) => void;
}) {
  if (result.state === "loading") return <p>{LOADING_TEXT}</p>;
  if (result.state === "error") {
    const e = result.error;
    if (isNotAwaitingError(e)) {
      return <NotAwaiting href={challengeHref} />;
    }
    return <p role="alert">{e instanceof Error ? e.message : String(e)}</p>;
  }
  const summary = result.data.approval;
  if (summary.kind !== "plan") return <NotAwaiting href={challengeHref} />;
  return (
    <PlanView
      summary={summary}
      reload={reload}
      agentName={agentName}
      id={id}
      workspacePath={workspacePath}
      challengeHref={challengeHref}
      updated={updated}
      onApproveStart={onApproveStart}
      onApproved={onApproved}
    />
  );
}

function PlanView({
  summary,
  reload,
  agentName,
  id,
  workspacePath,
  challengeHref,
  updated,
  onApproveStart,
  onApproved,
}: {
  summary: ApprovalSummary;
  reload: () => void;
  agentName: string;
  id: string;
  workspacePath: string;
  challengeHref: string;
  updated: boolean;
  onApproveStart: () => void;
  onApproved: (
    title: string,
    cycle: string,
    releaseOnly?: ReleaseOnlyStart | null,
  ) => void;
}) {
  const plan = summary.plan;
  const { expected, non_goals, figure } = summary.stages;
  const { busy, notice, gone, approve } = usePlanApprove({
    agentName,
    id,
    title: summary.title,
    version: summary.version,
    reload,
    onApproveStart,
    onApproved,
  });

  if (gone) return <NotAwaiting href={challengeHref} />;

  const legacy =
    plan !== null && plan.tasks.length === 0 && plan.summary === null;
  const questionCount =
    plan?.topics.reduce((n, t) => n + t.questions.length, 0) ?? 0;
  const answer = guidesForContext("plan_approval", workspacePath).find(
    (g) => g.id === "answer-choice",
  );

  return (
    <section
      aria-labelledby="screen-title"
      className="plan-approval"
      data-testid="plan-approval"
    >
      <h2 id="screen-title">計画の承認: {summary.title}</h2>
      {plan && (
        <dl className="plan-meta">
          <dt>見込み</dt>
          <dd data-testid="plan-budget">
            {plan.budget_usd !== null
              ? `${usd(plan.budget_usd)} USD`
              : BUDGET_UNSET_TEXT}
          </dd>
          <dt>上限</dt>
          <dd data-testid="plan-budget-limit">
            {plan.budget_limit_usd !== null
              ? `${usd(plan.budget_limit_usd)} USD`
              : BUDGET_UNSET_TEXT}
          </dd>
          {plan.budget_limit_reason !== null && (
            <>
              <dt>上限の理由</dt>
              <dd data-testid="plan-budget-limit-reason">
                {plan.budget_limit_reason}
              </dd>
            </>
          )}
          {plan.uses_integration !== null && (
            <>
              <dt>統合先</dt>
              <dd data-testid="plan-integration">
                {plan.uses_integration ? "使う" : "使わない"}
              </dd>
            </>
          )}
        </dl>
      )}
      <p>
        <a
          href={hrefOf({
            kind: "challenge",
            name: agentName,
            id,
            view: "plan",
          })}
        >
          計画の本文を読む
        </a>
      </p>
      {summary.spec_path !== null && (
        // 計画の版か仕様の文書の場所が変わったら畳み直す（前の中身を、新しい計画の横に残さない）。
        <SpecDocument
          key={JSON.stringify([
            agentName,
            id,
            summary.spec_path,
            summary.version,
          ])}
          agentName={agentName}
          challengeId={id}
        />
      )}

      {/* 広い画面では、左に計画の中身、右に「問いと推奨」を並べる。狭い画面では縦に並ぶ（styles.css の .plan-cols） */}
      <div className="plan-cols" data-testid="plan-cols">
        <div className="plan-main" data-testid="plan-main">
          {plan?.issue_repo && <p>Issue 作成先: {plan.issue_repo}</p>}
          {legacy && plan ? (
            <section aria-label="計画の本文" data-testid="plan-legacy-body">
              <h3>計画の本文</h3>
              <Markdown text={plan.body} />
            </section>
          ) : (
            plan?.summary != null && (
              <section aria-label="方針" data-testid="plan-summary">
                <h3>方針</h3>
                <Markdown text={plan.summary} />
              </section>
            )
          )}
          {expected !== null && expected.length > 0 && (
            <section aria-label="完了したら見えるもの" data-stage="expected">
              <h3>完了したら見えるもの</h3>
              <ol>
                {expected.map((e, i) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
                  <li key={i} data-field="expected">
                    <div data-field="scene">
                      場面: <ClampedText text={e.scene} />
                    </div>
                    <div data-field="before">
                      いま: <ClampedText text={e.before} />
                    </div>
                    <div data-field="after">
                      終わった後: <ClampedText text={e.after} />
                    </div>
                  </li>
                ))}
              </ol>
            </section>
          )}
          {non_goals !== null && non_goals.length > 0 && (
            <section aria-label="やらないこと" data-stage="non-goals">
              <h3>やらないこと</h3>
              <ul>
                {non_goals.map((g, i) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
                  <li key={i}>
                    <ClampedText text={g} />
                  </li>
                ))}
              </ul>
            </section>
          )}
          {plan && plan.tasks.length > 0 && (
            <section aria-label="タスクのツリー">
              <h3>
                タスクのツリー（
                <span data-testid="plan-task-count">{plan.tasks.length}</span>）
              </h3>
              {/* 承認の前はタスクの ID が無いので、箱は押せない（リンクにしない） */}
              <TaskTree tasks={plan.tasks} />
            </section>
          )}
          {plan?.tasks.some((t) => t.planned_flow !== null) && (
            <section
              aria-label={PLAN_TASK_FLOWS_HEADING}
              data-testid="plan-task-flows"
            >
              <h3>{PLAN_TASK_FLOWS_HEADING}</h3>
              <ul>
                {plan.tasks
                  .filter((t) => t.planned_flow !== null)
                  .map((t) => (
                    <li key={t.key} data-testid="plan-task-flow">
                      <b>{t.title}</b>
                      <div data-testid="plan-task-flow-name">
                        {TASK_FLOW_LABEL}:{" "}
                        {label(FLOW_LABELS, t.planned_flow ?? "")}
                      </div>
                      {t.flow_reason !== null ? (
                        <div
                          data-testid="plan-task-flow-reason"
                          style={{ whiteSpace: "pre-wrap" }}
                        >
                          {PLAN_TASK_FLOW_REASON_LABEL}: {t.flow_reason}
                        </div>
                      ) : null}
                    </li>
                  ))}
              </ul>
            </section>
          )}
          <FigureView figure={figure} />
          {summary.spec_draft_answers.length > 0 && (
            <section
              aria-label="下書きづくりで答えた問い"
              data-testid="spec-answers"
            >
              <h3>下書きづくりで答えた問い</h3>
              <SpecAnswerList answers={summary.spec_draft_answers} showBy />
            </section>
          )}
          {legacy && summary.stages.issues !== null && (
            <IssuesView issues={summary.stages.issues} />
          )}
          {legacy && summary.stages.issues_answer !== null && (
            <IssuesAnswerView answer={summary.stages.issues_answer} />
          )}
        </div>
        {!legacy && (
          <section
            aria-label="問いと推奨"
            className="plan-side"
            data-testid="plan-topics"
          >
            <h3>問いと推奨</h3>
            {plan?.topics.map((t, i) => (
              <PlanTopicView key={`${i}:${t.title}`} topic={t} />
            ))}
            {questionCount === 0 ? (
              <p>{NO_QUESTIONS_TEXT}</p>
            ) : (
              <>
                <p>{RECOMMEND_OK_TEXT}</p>
                <p>
                  推奨と違う答えにしたいときは、ターミナルで次のコマンドを実行します。
                </p>
                {answer && (
                  <pre data-guide={answer.id}>
                    <code>{answer.command.replaceAll("<C-ID>", id)}</code>
                  </pre>
                )}
              </>
            )}
          </section>
        )}
      </div>

      <div className="approval-control">
        {/* 食い違い（conflict）の直後は、同じことを伝える文がもう出ているので、重ねて出さない。 */}
        {updated && notice !== CONFLICT_TEXT && (
          <p
            className="approval-control-error"
            role="alert"
            data-testid="plan-updated"
          >
            {PLAN_UPDATED_TEXT}
          </p>
        )}
        <button
          type="button"
          className="approval-control-confirm"
          disabled={busy}
          onClick={approve}
        >
          {BUTTON_LABELS.plan.approve}
        </button>
        {notice && (
          <p className="approval-control-error" role="alert">
            {notice}
          </p>
        )}
        <p className="approval-control-question">{APPROVAL_REJECT_NOTE}</p>
      </div>
    </section>
  );
}
