import { useEffect, useState } from "react";
import { ActivityBadge, isLive } from "../activity.tsx";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type {
  Hold,
  RunReport,
  ShowCardResponse,
  Task,
  TreeTask,
} from "../api/types.gen.ts";
import { ChatTellButton } from "../chat/ChatTellButton.tsx";
import { useChat } from "../chat/context.ts";
import {
  questionTitleOf,
  taskHoldQuestionDraft,
  taskWaitingDraft,
} from "../chat/drafts.ts";
import { ObservationGroupDetails } from "../detail/ObservationGroupDetails.tsx";
import {
  CONFLICT_FIX_PENDING_TEXT,
  DELEGATE_STATE_LABELS,
  FLOW_DEFINITION_SOURCE_LABELS,
  FLOW_LABELS,
  HOLD_KIND_PARENT_DIRECT,
  LANDING_LABELS,
  LINUX_CI_OUTCOME_LABELS,
  NO_COST_LABEL,
  PHASE_LABELS,
  REQUESTED_KIND_LABELS,
  RUN_KIND_LABELS,
  RUN_RESULT_LABELS,
  RUN_RUNNING_LABEL,
  STEP_LABELS,
  STEP_STATE_LABELS,
  TASK_FLOW_LABEL,
  TASK_FLOW_REASON_HEADING,
  TASK_SPENT_LABEL,
  UPSTREAM_STATE_LABELS,
  VERDICT_LABELS,
  artifactKindLabel,
  label,
} from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { ErrorText } from "../parts/ErrorText.tsx";
import {
  ExplainedHold,
  ExplainedHoldHistory,
} from "../parts/ExplainedHold.tsx";
import { HoldAnswer } from "../parts/HoldAnswer.tsx";
import {
  HoldAnswerNotices,
  HoldOptions,
  SupervisorNote,
  hasOptions,
  useHoldAnswer,
} from "../parts/HoldOptions.tsx";
import { Loading } from "../parts/Loading.tsx";
import { Tag } from "../parts/Tag.tsx";
import { When } from "../parts/When.tsx";
import { hasExplanation } from "../parts/explanation.ts";
import { useKeptList } from "../parts/keptList.ts";
import { safeHref } from "../safeHref.ts";
import { NotFound } from "../shell/NotFound.tsx";
import { hrefOf } from "../shell/route.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { costNote, formatUsd, usd } from "../usd.ts";
import { AddedMark } from "./AddedMark.tsx";
import { DecisionRecords, answeredBy } from "./DecisionRecords.tsx";

const REPORT_LOAD_FAILED_TEXT = "報告を読み込めませんでした。";
// 委譲の実行（報告の API を呼ぶ対象）の種類。
const DELEGATION_KINDS = ["delegate", "contract"];

// タスクの詳細の画面。課題の詳細の API の応答を、タスクの ID で結んで作る（tasks = 本文、tree.tasks = 区分・費用）。
// 区分と費用は core が返した値をそのまま出す。回答は選択肢のボタンと「対話の欄で伝える」で行う。
export function TaskDetail({
  live,
  agentName,
  id,
  taskId,
}: {
  live: LiveState;
  agentName: string;
  id: string;
  taskId: string;
}) {
  const chat = useChat();
  const { result, reload } = useScreenData(
    live,
    agentName,
    (signal) => api.challenge(agentName, id, signal),
    [id],
  );
  const taskTitle =
    result.state === "ready"
      ? (result.data.tasks.find((t) => t.id === taskId)?.title ?? null)
      : null;
  // 欄の「いま見ているもの」へ、開いているタスクの題名を知らせる。離れたら消す。
  const { reportTask } = chat;
  useEffect(() => {
    reportTask(taskId, taskTitle);
    return () => reportTask(null, null);
  }, [reportTask, taskId, taskTitle]);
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
  const task = show.tasks.find((t) => t.id === taskId);
  const node = show.tree.tasks.find((t) => t.id === taskId);
  if (!task || !node) return <NotFound homeHref={home} />;
  return (
    <TaskView
      key={`${id}/${taskId}`}
      show={show}
      task={task}
      node={node}
      agentName={agentName}
      questions={live.questions}
      reload={reload}
    />
  );
}

const taskHref = (agentName: string, id: string, taskId: string) =>
  hrefOf({ kind: "task", name: agentName, id, taskId });

function TaskView({
  show,
  task,
  node,
  agentName,
  questions,
  reload,
}: {
  show: ShowCardResponse;
  task: Task;
  node: TreeTask;
  agentName: string;
  questions: LiveState["questions"];
  reload: () => void;
}) {
  const id = show.challenge.id;
  const answerState = useHoldAnswer(
    agentName,
    id,
    reload,
    undefined,
    show.challenge.title,
  );
  const link = (t: { id: string; title: string }) => {
    const phase = show.tree.tasks.find((n) => n.id === t.id)?.phase;
    return (
      <>
        <a href={taskHref(agentName, id, t.id)}>{t.title}</a>
        {phase !== undefined ? (
          <>
            {" "}
            <small className="task-link-phase">
              {label(PHASE_LABELS, phase)}
            </small>
          </>
        ) : null}
      </>
    );
  };
  const titleOfId = (tid: string): string =>
    show.tasks.find((t) => t.id === tid)?.title ?? tid;
  const dependents = show.tasks.filter((t) => t.depends_on.includes(task.id));
  const child = task.source_key
    ? show.source_children.find((c) => c.external_key === task.source_key)
    : undefined;
  const holds = show.holds
    .filter((h) => h.task_id === task.id)
    .sort((a, b) => a.raised_at.localeCompare(b.raised_at));
  // 答えている間（送っている間と ✓ の間）の問いは、読み直しで消えても同じ場所に写しを出し続ける。答えた問いだけが対象。
  const openHolds = useKeptList(
    holds.filter(
      (h) =>
        h.answer === null &&
        h.closed_at === null &&
        h.kind !== HOLD_KIND_PARENT_DIRECT,
    ),
    (h) => h.hold_id,
    answerState.activeIds,
  );
  const runs = show.runs
    .filter((r) => r.task_id === task.id)
    .sort((a, b) => b.started_at.localeCompare(a.started_at));
  const latestDelegation = runs.find((r) => DELEGATION_KINDS.includes(r.kind));
  // 変化の無かった状態確認は、サーバが委譲ごとに束ねたもの（show.observation_groups）だけを出す（課題の詳細と同じ束ね方）。
  const observationGroups = show.observation_groups.filter(
    (g) => g.task_id === task.id,
  );

  return (
    <article
      className="detail task-detail"
      data-testid="task-detail"
      aria-labelledby="task-title"
    >
      <p className="hint task-crumb" data-testid="task-crumb">
        <a
          href={hrefOf({
            kind: "agent",
            name: agentName,
            screen: "work",
          })}
        >
          仕事の状態
        </a>
        {" › "}
        <a
          href={hrefOf({
            kind: "challenge",
            name: agentName,
            id,
            view: "tree",
          })}
        >
          {show.challenge.title}
        </a>
        {" ›"}
      </p>
      <h2 id="task-title" data-testid="task-title">
        {task.title}
      </h2>
      <AddedMark show={show} task={task} agentName={agentName} />
      {task.taken_over ? (
        <p data-testid="task-taken-over">
          <Tag className="status-pill">引き取り中</Tag>
        </p>
      ) : null}
      <dl className="detail-items" data-testid="task-items">
        <div>
          <dt>区分</dt>
          <dd data-testid="task-phase" data-phase={node.phase}>
            {label(PHASE_LABELS, node.phase)}
          </dd>
        </div>
        {task.activity !== null ? (
          <div>
            <dt>稼働</dt>
            <dd>
              <ActivityBadge activity={task.activity} testid="task-activity" />
            </dd>
          </div>
        ) : null}
        {task.planned_flow !== null ? (
          <div data-testid="task-planned-flow">
            <dt>{TASK_FLOW_LABEL}</dt>
            <dd>{label(FLOW_LABELS, task.planned_flow)}</dd>
          </div>
        ) : null}
        {task.depends_on.length > 0 ? (
          <div data-testid="task-prerequisites">
            <dt>前提</dt>
            <dd>
              <ul className="task-links">
                {task.depends_on.map((d) => (
                  <li key={d}>{link({ id: d, title: titleOfId(d) })}</li>
                ))}
              </ul>
            </dd>
          </div>
        ) : null}
        {dependents.length > 0 ? (
          <div data-testid="task-dependents">
            <dt>この後</dt>
            <dd>
              <ul className="task-links">
                {dependents.map((d) => (
                  <li key={d.id}>{link(d)}</li>
                ))}
              </ul>
            </dd>
          </div>
        ) : null}
        <div>
          <dt>費用</dt>
          <dd>
            <b data-testid="task-cost">{usd(node.cost_usd)}</b> USD
          </dd>
        </div>
        <div data-testid="task-budget">
          <dt>枠</dt>
          <dd>
            {TASK_SPENT_LABEL}{" "}
            <b data-testid="task-spent">{usd(task.spent_usd)}</b> USD ／ 実装{" "}
            <b data-testid="task-budget-impl">{usd(task.budget_impl_usd)}</b>{" "}
            USD ・ レビュー対応{" "}
            <b data-testid="task-budget-review">
              {usd(task.budget_review_usd)}
            </b>{" "}
            USD
          </dd>
        </div>
        {task.source_key !== null ? (
          <div data-testid="task-source">
            <dt>取り込み元の子</dt>
            <dd>
              {child ? (
                <>
                  <a
                    href={safeHref(child.url) ?? "#"}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    {child.title}
                  </a>{" "}
                  <Tag className="status-pill" data-testid="task-upstream">
                    {label(UPSTREAM_STATE_LABELS, child.upstream_state)}
                  </Tag>
                </>
              ) : (
                task.source_key
              )}
            </dd>
          </div>
        ) : null}
      </dl>
      {node.phase === "waiting" || openHolds.length > 0 ? (
        <section
          className="detail-waiting"
          aria-label="あなたを待っているもの"
          data-testid="task-waiting"
        >
          <h3>あなたを待っているもの</h3>
          {openHolds.map((h) => (
            <div
              key={h.hold_id}
              className="detail-question"
              data-testid="task-hold-question"
            >
              {hasExplanation(h) ? (
                <ExplainedHold
                  hold={h}
                  state={answerState}
                  draft={taskHoldQuestionDraft(
                    show.challenge.title,
                    id,
                    task.title,
                    task.id,
                    h.hold_id,
                    questionTitleOf(questions, agentName, id, h.hold_id),
                    h.question,
                  )}
                />
              ) : (
                <>
                  <p data-testid="task-hold-id">保留: {h.hold_id}</p>
                  <SupervisorNote
                    findings={h.supervisor_findings}
                    recommendation={h.supervisor_recommendation}
                  />
                  <Markdown text={h.question} />
                  <HoldAnswer
                    hold={h}
                    state={answerState}
                    showNote={false}
                    draft={taskHoldQuestionDraft(
                      show.challenge.title,
                      id,
                      task.title,
                      task.id,
                      h.hold_id,
                      questionTitleOf(questions, agentName, id, h.hold_id),
                      h.question,
                    )}
                  />
                </>
              )}
            </div>
          ))}
          {openHolds.length === 0 ? (
            <ChatTellButton
              draft={taskWaitingDraft(
                show.challenge.title,
                id,
                task.title,
                task.id,
              )}
              testId="task-waiting-tell"
            />
          ) : null}
        </section>
      ) : null}
      {/* 区画の外に置く: 最後の開いている保留が読み直しで消えても、失敗は残る。 */}
      <HoldAnswerNotices state={answerState} />
      {task.planned_flow !== null && task.flow_reason !== null ? (
        <section
          aria-label={TASK_FLOW_REASON_HEADING}
          data-testid="task-flow-reason"
        >
          <h3>{TASK_FLOW_REASON_HEADING}</h3>
          {/* 計画を作った判断点の文。Markdown として整えず、そのまま文字で出す。 */}
          <p className="card-detail-multiline">{task.flow_reason}</p>
        </section>
      ) : null}
      <section aria-label="やること" data-testid="task-body">
        <h3>やること</h3>
        <Markdown text={task.body} />
      </section>
      <section aria-label="完了条件" data-testid="task-done-criteria">
        <h3>完了条件</h3>
        <Markdown text={task.done_criteria} />
      </section>
      {task.non_goals.length > 0 ? (
        <section aria-label="やらないこと" data-testid="task-non-goals">
          <h3>やらないこと</h3>
          <ul>
            {task.non_goals.map((n, i) => (
              // 並びの位置で足りる（不変の入力）
              // biome-ignore lint/suspicious/noArrayIndexKey: 同じ文が並びうる
              <li key={i}>{n}</li>
            ))}
          </ul>
        </section>
      ) : null}
      {task.delegate !== null ? (
        <DelegateSection d={task.delegate} activity={task.activity} />
      ) : null}
      {task.artifacts.length > 0 ? (
        <ArtifactsSection artifacts={task.artifacts} />
      ) : null}
      {Object.keys(task.facts).length > 0 ? (
        <FactsSection facts={task.facts} />
      ) : null}
      {task.verification !== null || task.landing !== null ? (
        <VerificationSection
          verification={task.verification}
          landing={task.landing}
        />
      ) : null}
      {runs.some((r) => r.fix_pending_ref !== null) ? (
        <p data-testid="task-fix-pending">{CONFLICT_FIX_PENDING_TEXT}</p>
      ) : null}
      {holds.length > 0 ? <Holds holds={holds} /> : null}
      <DecisionRecords show={show} task={task} />
      <RunsView
        agentName={agentName}
        challengeId={show.challenge.id}
        runs={runs}
        observationGroups={observationGroups}
        latestDelegationId={latestDelegation?.id ?? null}
        latestEndedAt={latestDelegation?.ended_at ?? null}
      />
    </article>
  );
}

// 委譲先が返した値（要約・値・成果物の識別）は flywheel の外で作られた文字。Markdown として整えず、そのまま文字で出す
// （white-space: pre-wrap で改行だけ保つ）。リンクにするのは、成果物の識別のうち safeHref が通る http か https のものだけ。
function DelegateSection({
  d,
  activity,
}: {
  d: NonNullable<Task["delegate"]>;
  activity: Task["activity"];
}) {
  // 確認が途絶えているときは、最後に読んだ「実行中」を現在の状態として見せない。
  const staleRunning = !isLive(activity) && d.state === "running";
  return (
    <section aria-label="委譲先の実行" data-testid="task-delegate">
      <h3>委譲先の実行</h3>
      <p>
        状態:{" "}
        <b data-testid="delegate-state">
          {staleRunning
            ? "最後の確認では実行中"
            : label(DELEGATE_STATE_LABELS, d.state)}
        </b>{" "}
        <ActivityBadge activity={activity} testid="delegate-activity" />
      </p>
      {d.flow !== null ? (
        <p>
          フロー:{" "}
          <span data-testid="delegate-flow">{label(FLOW_LABELS, d.flow)}</span>
        </p>
      ) : null}
      {d.definition !== null ? (
        <p>
          定義:{" "}
          <span data-testid="delegate-definition">
            {label(FLOW_DEFINITION_SOURCE_LABELS, d.definition.source)}
            （ハッシュ {d.definition.sha256_prefix}）
          </span>
        </p>
      ) : null}
      <p data-testid="delegate-summary" className="card-detail-multiline">
        {d.summary}
      </p>
      {d.requested_kind !== null ? (
        <p>
          求めていること:{" "}
          <span data-testid="delegate-requested">
            {label(REQUESTED_KIND_LABELS, d.requested_kind)}
          </span>
        </p>
      ) : null}
      <StepsTable steps={d.steps} activity={activity} />
    </section>
  );
}

type Step = NonNullable<Task["delegate"]>["steps"][number];

const NO_VALUE = "—";
// 画面に出す種類（select・gate は出さない）。
const SHOWN_STEP_KINDS = ["llm", "command", "workspace", "pull-request"];

export function stepName(step: string, nth: number): string {
  const base = Object.hasOwn(STEP_LABELS, step)
    ? `${STEP_LABELS[step]} ${step}`
    : step;
  return nth >= 2 ? `${base}（${nth} 回目）` : base;
}

// 終わった行の結果の語。Linux の CI のステップだけ、結果の値を日本語の札にする（札の無い値・ほかのステップは値のまま）。
function outcomeText(s: Step): string {
  if (s.outcome === null) return NO_VALUE;
  if (
    s.step === "linux-ci" &&
    Object.hasOwn(LINUX_CI_OUTCOME_LABELS, s.outcome)
  ) {
    return LINUX_CI_OUTCOME_LABELS[s.outcome] ?? s.outcome;
  }
  return s.outcome;
}

// 結果。指摘の数を持つステップ（レビューのステップ）は、終わっていれば指摘の数を添える。
export function stepResult(s: Step, activity?: Task["activity"]): string {
  if (s.state === "running") return runningStepText(s, activity);
  if (s.state !== "finished") return label(STEP_STATE_LABELS, s.state);
  const base = outcomeText(s);
  return s.findings_count !== null
    ? `${base}（指摘 ${s.findings_count} 件）`
    : base;
}

// 動いている印の語（「実行中…」）は、実際に動いている区分のときだけ使う。確認が途絶えた・再開待ち・人の判断待ちでは
// 最後に読んだ記録としての語にする。
function runningStepText(s: Step, activity?: Task["activity"]): string {
  if (isLive(activity)) {
    return s.ai ? "AI 稼働中…" : "機械の処理中…";
  }
  switch (activity?.kind) {
    case "unconfirmed":
      return "確認が途絶えた（最後の確認時点で実行中）";
    case "awaiting_human":
      return "保留（人の判断待ち）";
    case "awaiting_resume":
      return "保留（再開待ち）";
    default:
      return "実行中の記録（動いているかは確認できない）";
  }
}

// ステップの種類（AI のステップか機械の処理か）。判定は core（ステップの ai）の値だけを使う。
export function stepKindText(s: Step): string {
  return s.ai ? "AI のステップ" : "機械の処理";
}

// 終わった行・中断・取り消しの区分の語。動いている行は stepResult が区分を語にする。
export function stepPhaseText(s: Step, activity?: Task["activity"]): string {
  switch (s.state) {
    case "running":
      return isLive(activity) ? "処理中" : "動いているか未確認";
    case "finished":
      return "終了済み";
    default:
      return label(STEP_STATE_LABELS, s.state);
  }
}

export function formatSeconds(sec: number): string {
  const n = Math.max(0, Math.floor(sec));
  return n < 60 ? `${n} 秒` : `${Math.floor(n / 60)} 分`;
}

export function stepDuration(
  s: Step,
  nowMs: number,
  activity?: Task["activity"],
): string {
  const start = Date.parse(s.started_at);
  if (s.ended_at !== null) {
    return formatSeconds((Date.parse(s.ended_at) - start) / 1000);
  }
  if (s.state !== "running") return NO_VALUE;
  // 確認が途絶えたときの経過は現在の状態ではないので出さない。
  if (!isLive(activity)) return NO_VALUE;
  return `${formatSeconds((nowMs - start) / 1000)}経過`;
}

export function stepCost(s: Step): string {
  if (s.cost_usd === null) return NO_VALUE;
  return formatUsd(s.cost_usd, {
    note: s.cost_unknown ? "unknown" : s.cost_estimated ? "estimated" : null,
  });
}

export function stepModels(s: Step): string {
  const base =
    (s.engine ? `${s.engine}: ` : "") +
    (s.models_used.length === 0 ? NO_VALUE : s.models_used.join("、"));
  return s.effort !== null ? `${base}（effort: ${s.effort}）` : base;
}

function StepsTable({
  steps,
  activity,
}: {
  steps: Step[];
  activity: Task["activity"];
}) {
  const shown = steps.filter((s) => SHOWN_STEP_KINDS.includes(s.kind));
  if (shown.length === 0) return null;
  const seen = new Map<string, number>();
  const nowMs = Date.now();
  let total = 0;
  const rows = shown.map((s, i) => {
    const nth = (seen.get(s.step) ?? 0) + 1;
    seen.set(s.step, nth);
    if (s.cost_usd !== null) total += s.cost_usd;
    return (
      // biome-ignore lint/suspicious/noArrayIndexKey: 同じ識別子が並びうる
      <tr key={i} data-testid="delegate-step">
        <td>{stepName(s.step, nth)}</td>
        <td>{stepResult(s, activity)}</td>
        <td>{stepDuration(s, nowMs, activity)}</td>
        <td>{stepCost(s)}</td>
        <td>{stepModels(s)}</td>
        <td data-testid="delegate-step-kind">
          {stepKindText(s)}・{stepPhaseText(s, activity)}
        </td>
      </tr>
    );
  });
  return (
    <div data-testid="delegate-steps">
      <h4>ステップの進み</h4>
      <div className="table-scroll">
        <table>
          <thead>
            <tr>
              <th>ステップ</th>
              <th>結果</th>
              <th>時間</th>
              <th>費用</th>
              <th>モデル</th>
              <th>種類・区分</th>
            </tr>
          </thead>
          <tbody>{rows}</tbody>
        </table>
      </div>
      <p data-testid="delegate-steps-total">合計 {formatUsd(total)}</p>
    </div>
  );
}

function ArtifactsSection({ artifacts }: { artifacts: Task["artifacts"] }) {
  return (
    <section aria-label="成果物" data-testid="task-artifacts">
      <h3>成果物</h3>
      <ul>
        {artifacts.map((a, i) => {
          const href = safeHref(a.ref);
          return (
            // biome-ignore lint/suspicious/noArrayIndexKey: 同じ識別が並びうる
            <li key={i} data-testid="task-artifact">
              <span data-testid="artifact-kind">
                {artifactKindLabel(a.kind)}
              </span>
              {" ・ "}
              {href !== null ? (
                <a
                  data-testid="artifact-ref"
                  href={href}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  {a.ref}
                </a>
              ) : (
                <span data-testid="artifact-ref">{a.ref}</span>
              )}
              {a.state === "" ? null : (
                <>
                  {" ・ "}
                  <span data-testid="artifact-state">{a.state}</span>
                </>
              )}
              {a.role === "integration" ? (
                <>
                  {" ・ "}
                  <Tag className="status-pill" data-testid="artifact-role">
                    統合先
                  </Tag>
                </>
              ) : null}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

function FactsSection({ facts }: { facts: Task["facts"] }) {
  return (
    <section aria-label="委譲先が値で返したこと" data-testid="task-facts">
      <h3>委譲先が値で返したこと</h3>
      <dl className="detail-items">
        {Object.entries(facts).map(([k, v]) => (
          <div key={k} data-testid="task-fact">
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

function VerificationSection({
  verification,
  landing,
}: {
  verification: Task["verification"];
  landing: Task["landing"];
}) {
  return (
    <section aria-label="検証" data-testid="task-verification">
      <h3>検証</h3>
      {verification !== null ? (
        <>
          <p>
            判定:{" "}
            <b data-testid="verification-verdict">
              {label(VERDICT_LABELS, verification.verdict)}
            </b>
          </p>
          <p data-testid="verification-reason">{verification.reason}</p>
          <p>
            判定した時刻:{" "}
            <When data-testid="verification-at" at={verification.at} />
          </p>
        </>
      ) : null}
      {landing !== null ? (
        <p>
          統合先へ入れる進み:{" "}
          <span data-testid="task-landing">
            {label(LANDING_LABELS, landing)}
          </span>
        </p>
      ) : null}
    </section>
  );
}

function Holds({ holds }: { holds: Hold[] }) {
  return (
    <section aria-label="問いと回答" data-testid="task-holds">
      <h3>問いと回答</h3>
      <ol className="task-holds">
        {holds.map((h) => (
          <li key={h.hold_id} data-testid="task-hold">
            {hasExplanation(h) ? (
              <ExplainedHoldHistory hold={h} />
            ) : (
              <>
                <p data-testid="task-hold-listed-id">保留: {h.hold_id}</p>
                <div className="detail-question">
                  <Markdown text={h.question} />
                </div>
              </>
            )}
            {hasExplanation(h) ? (
              h.closed_at !== null && h.answer === null ? (
                <p>答えないまま閉じました。</p>
              ) : h.answer === null ? (
                <p>まだ答えていません。</p>
              ) : (
                <>
                  {answeredBy(h) !== null ? (
                    <p data-testid="task-hold-by">答えた人: {answeredBy(h)}</p>
                  ) : null}
                  {h.relay_quote !== null ? (
                    <p data-testid="task-hold-quote">
                      対話での発言の要旨: {h.relay_quote}
                    </p>
                  ) : null}
                  {h.note_undelivered ? (
                    <p data-testid="task-hold-note-undelivered">
                      添えた文は作業者へ届いていません
                    </p>
                  ) : null}
                  {h.replan ? (
                    <p data-testid="task-hold-replan">計画の作り直しへ回した</p>
                  ) : null}
                </>
              )
            ) : h.answer !== null ? (
              <div data-testid="task-hold-answer">
                <b>回答:</b>
                <Markdown text={h.answer} />
                {answeredBy(h) !== null ? (
                  <p data-testid="task-hold-by">答えた人: {answeredBy(h)}</p>
                ) : null}
                {h.relay_quote !== null ? (
                  <p data-testid="task-hold-quote">
                    対話での発言の要旨: {h.relay_quote}
                  </p>
                ) : null}
                {h.note_undelivered ? (
                  <p data-testid="task-hold-note-undelivered">
                    添えた文は作業者へ届いていません
                  </p>
                ) : null}
                {h.replan ? (
                  <p data-testid="task-hold-replan">計画の作り直しへ回した</p>
                ) : null}
              </div>
            ) : h.closed_at !== null ? (
              <p>答えないまま閉じました。</p>
            ) : h.kind === HOLD_KIND_PARENT_DIRECT ? (
              <p>エージェントが直接進めています。</p>
            ) : (
              <p>まだ答えていません。</p>
            )}
          </li>
        ))}
      </ol>
    </section>
  );
}

function RunsView({
  agentName,
  challengeId,
  runs,
  observationGroups,
  latestDelegationId,
  latestEndedAt,
}: {
  agentName: string;
  challengeId: string;
  runs: ShowCardResponse["runs"];
  observationGroups: ShowCardResponse["observation_groups"];
  latestDelegationId: string | null;
  latestEndedAt: string | null;
}) {
  // 報告は、そのタスクのいちばん新しい委譲の実行の ID で 1 回だけ読む。
  // 読めなかったとき（通信の失敗・サーバのエラー）だけ、その旨を出す。実行が無い（not_found）のは「報告が無い」ので出さない。
  const [report, setReport] = useState<RunReport | null>(null);
  const [reportFailed, setReportFailed] = useState(false);
  // biome-ignore lint/correctness/useExhaustiveDependencies: latestEndedAt は読み直しの合図
  useEffect(() => {
    // 実行が終わったとき（latestEndedAt が変わったとき）にも読み直す。走っている間の報告は空のことがある。
    setReport(null);
    setReportFailed(false);
    if (latestDelegationId === null) return;
    let cancelled = false;
    const ctrl = new AbortController();
    api.runReport(agentName, latestDelegationId, ctrl.signal).then(
      (r) => {
        if (!cancelled) setReport(r.report);
      },
      (e) => {
        if (cancelled) return;
        if (e instanceof ApiError && e.code === "not_found") return;
        setReportFailed(true);
      },
    );
    return () => {
      cancelled = true;
      ctrl.abort();
    };
  }, [agentName, latestDelegationId, latestEndedAt]);

  // 実行の記録と確認の束を、新しい順の 1 本にする（束は最後の確認の時刻で並べる）。
  const entries: (
    | {
        at: string;
        n: number;
        run: ShowCardResponse["runs"][number];
        group?: undefined;
      }
    | {
        at: string;
        n: number;
        group: ShowCardResponse["observation_groups"][number];
      }
  )[] = [
    ...runs.map((run) => ({ at: run.started_at, run, n: runNumber(run.id) })),
    ...observationGroups.map((group) => ({
      at: group.last_at,
      group,
      n: runNumber(group.last_observation_run_id),
    })),
  ].sort((a, b) => b.at.localeCompare(a.at) || b.n - a.n);
  return (
    <section aria-label="実行の記録" data-testid="task-runs">
      <h3>実行の記録</h3>
      {runs.length === 0 && observationGroups.length === 0 ? (
        <p>実行の記録はまだありません。</p>
      ) : null}
      <ul className="task-runs rows">
        {entries.map((e) =>
          e.group !== undefined ? (
            <li
              key={`g${e.group.first_run_id}`}
              data-testid="task-run-observations"
            >
              {`状態確認 ${e.group.count} 回・変化なし ・ `}
              <When at={e.group.first_at} />
              {"〜"}
              <When at={e.group.last_at} />
              <ObservationGroupDetails
                agentName={agentName}
                challengeId={challengeId}
                group={e.group}
              />
            </li>
          ) : (
            <RunItem key={e.run.id} r={e.run} />
          ),
        )}
      </ul>
      {reportFailed ? (
        <p data-testid="run-report-error">{REPORT_LOAD_FAILED_TEXT}</p>
      ) : null}
      {report !== null && report.assumptions.length > 0 ? (
        <div data-testid="run-assumptions">
          <h4>仮定</h4>
          <ul>
            {report.assumptions.map((a, i) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: 同じ文が並びうる
              <li key={i}>{a}</li>
            ))}
          </ul>
        </div>
      ) : null}
      {report !== null && report.unverified.length > 0 ? (
        <div data-testid="run-unverified">
          <h4>確かめていないこと</h4>
          <ul>
            {report.unverified.map((a, i) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: 同じ文が並びうる
              <li key={i}>{a}</li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}

function RunItem({ r }: { r: ShowCardResponse["runs"][number] }) {
  return (
    <li data-testid="task-run" data-run-id={r.id}>
      <span data-testid="run-kind">{label(RUN_KIND_LABELS, r.kind)}</span>
      {" ・ "}
      <span data-testid="run-result">
        {r.result === null
          ? RUN_RUNNING_LABEL
          : label(RUN_RESULT_LABELS, r.result)}
      </span>
      {" ・ "}
      <span data-testid="run-cost">
        {r.cost_usd === null
          ? NO_COST_LABEL
          : formatUsd(r.cost_usd, { note: costNote(r.cost_source) })}
      </span>
      {" ・ 始まり "}
      <When data-testid="run-started" at={r.started_at} />
      {r.ended_at !== null ? (
        <>
          {" ・ 終わり "}
          <When data-testid="run-ended" at={r.ended_at} />
        </>
      ) : null}
    </li>
  );
}

// "R-<n>" の n（同じ時刻の並びの決着に使う）。読めなければ 0。
function runNumber(id: string): number {
  const n = Number(id.replace(/^R-/, ""));
  return Number.isNaN(n) ? 0 : n;
}
