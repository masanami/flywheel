// ブラウザ内の偽の API。ApiClient と同じ形を MockStore の上に実装する（読み取りだけ）。
// 失敗は本物と同じエラーコード（ApiError）で返し、画面の失敗表示を確かめられるようにする。

import type { ApiClient, ApproveResponse } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import { CONDITIONS_AFTER_RELEASE_HEADINGS } from "../api/types.gen.ts";
import type {
  Approval,
  ApprovalSummaryResponse,
  ChallengeSpecResponse,
  CycleStarted,
  NeedsHumanResponse,
  PassResponse,
  QuestionsResponse,
  RejectResponse,
  Run,
  RunObservationGroup,
  RunReportResponse,
  RunsResponse,
  ShowCardResponse,
  SurveyResponse,
  TreeChallenge,
  TreeResponse,
  WorkspaceList,
} from "../api/types.gen.ts";
import { HOLD_KIND_PARENT_DIRECT } from "../labels.ts";
import { answerMock } from "./answer.ts";
import { beforeStartMock } from "./beforeStart.ts";
import { benchmarkMock } from "./benchmark.ts";
import { chatMock } from "./chat.ts";
import type { MockContext } from "./context.ts";
import { cycleMock, cycleScreenExtras } from "./cycle.ts";
import {
  confirmPendingReview,
  decisionsMock,
  pendingReviewIds,
} from "./decisions.ts";
import { flowMetricsMock } from "./flowMetrics.ts";
import { flowsMock } from "./flows.ts";
import { alphaGoal, goalsMock } from "./goals.ts";
import { ingestMock } from "./ingest.ts";
import { noticesMock } from "./notices.ts";
import { RICH_PLANS } from "./plan.ts";
import { prioritiesMock } from "./priorities.ts";
import { settingsMock } from "./settings.ts";
import {
  type MockChallenge,
  type MockStore,
  type MockWorkspace,
  STATUS_LABEL,
  cardOf,
  ingestableOf,
  pairsOf,
  statusOf,
  toCard,
  waitingOf,
} from "./store.ts";
import { alphaDetailExtras, alphaTree } from "./tree.ts";

/** 課題の詳細の tree の空の値（試作の画面が使うまでは、タスクも件数も持たない）。 */
function emptyTree(
  id: string,
  title: string,
  status: string,
  statusLabel: string,
): TreeChallenge {
  return {
    activity: null,
    budget_usd: null,
    children: [],
    cost_usd: 0,
    dependencies: [],
    done_at: null,
    id,
    issue_number: null,
    next_human_actions: [],
    parent: null,
    progress: null,
    status,
    status_label: statusLabel,
    tasks: [],
    tasks_done: 0,
    tasks_total: 0,
    title,
    updated_at: "2026-11-01T00:00:00.000Z",
    uses_integration: null,
  };
}

// 偽のサーバが返す見出し。正本は internal/view の ConditionsAfterReleaseHeading で、生成物
// （types.gen.ts）の並びは Go の ConditionsOutlook の値の順（本番反映を承認しない／承認する／承認済みで未実行）。
// UI の承認は本番反映を承認しない側。
const [
  CONDITIONS_AFTER_RELEASE_HEADING,
  ,
  CONDITIONS_AFTER_APPROVED_RELEASE_HEADING,
] = CONDITIONS_AFTER_RELEASE_HEADINGS;

// 下書きの置き場（本物の is_draft の見分けと同じ）。
const SPEC_DRAFT_DIR = ".flywheel/specs/";
const isDraftPath = (path: string | null): boolean =>
  path?.startsWith(SPEC_DRAFT_DIR) ?? false;
// 下書きづくりが途中の状態（本物の本文を返す口が、記録の下書きの場所を読む状態）。
const DRAFTING_STATES = ["pending", "running", "awaiting_owner"];

export interface MockOptions {
  latencyMs?: number;
}

export function createMockApi(
  store: MockStore,
  opts: MockOptions = {},
): ApiClient {
  const latency = opts.latencyMs ?? 200;

  const wait = () =>
    latency > 0 ? new Promise<void>((r) => setTimeout(r, latency)) : undefined;

  const wsOf = (name: string): MockWorkspace => {
    const w = store.workspaces[name];
    if (!w)
      throw new ApiError(
        "not_found",
        `ワークスペース ${name} がありません`,
        404,
      );
    if (w.meta.state !== "ok")
      throw new ApiError(w.meta.state, w.meta.error ?? w.meta.state, 404);
    return w;
  };
  const itemOf = (name: string, id: string): MockChallenge => {
    const m = wsOf(name).items.find((i) => i.c.id === id);
    if (!m) throw new ApiError("not_found", `課題 ${id} がありません`, 404);
    return m;
  };

  // 課題の詳細の応答。alpha は課題のツリーの偽の応答（alphaTree）の値をそのまま tree に使い、
  // 画面が core の値を出すだけであることを確かめられるようにする。それ以外のエージェントは空の tree。
  const showOf = (
    name: string,
    id: string,
    m: MockChallenge,
  ): ShowCardResponse => {
    const t =
      name === "alpha"
        ? [...alphaTree().challenges, ...alphaTree().recent_done].find(
            (x) => x.id === id,
          )
        : undefined;
    const extra = name === "alpha" ? alphaDetailExtras(id) : {};
    return {
      additions: [],
      approvals: m.approvals,
      budget: { estimate_usd: null, limit_reason: null, limit_usd: null },
      card: cardOf(m),
      challenge: {
        ...m.c,
        ...chat.challengeChat(name, id),
        spec_draft: m.specDraft ?? null,
        spec_rounds: [],
        dependencies: (t?.dependencies ?? []).map((d) => ({
          challenge_id: d.challenge_id,
          policy_state: null,
          satisfied: d.satisfied,
          status: d.status,
          upstream_state: null,
        })),
        uses_integration: t?.uses_integration ?? null,
        dependents: extra.dependents ?? [],
        followup_of: null,
        improvement: null,
        integration_ref: null,
        source_issue_scope: null,
        spec_base_path: null,
        spec_is_draft: isDraftPath(m.specPath ?? null),
        spec_path: m.specPath ?? null,
      },
      conflict_fixes: extra.conflict_fixes ?? [],
      direct_completions: m.directCompletions,
      goals: name === "alpha" && id === "C-28" ? [alphaGoal("G-1")] : [],
      holds: m.holds,
      operations: m.operations,
      ...(m.operationQuestions.length > 0
        ? { operation_questions: m.operationQuestions }
        : {}),
      plans: m.plans,
      // 印付きの確認（変化の無かった状態確認）は、本物と同じく runs に入れず、委譲ごとの束にする。
      observation_groups: observationGroupsOf(m.runs),
      runs: m.runs
        .filter((r) => r.observation_unchanged !== true)
        .map((r) => ({
          ...r,
          fix_pending_ref: extra.fix_pending_runs?.includes(r.id)
            ? "abc1234"
            : null,
        })),
      pairs: pairsOf(m.stages),
      source_binding: extra.source_binding ?? null,
      request_document: extra.request_document ?? null,
      requirement: m.requirement ?? null,
      slice_split: m.sliceSplit ?? null,
      source_children: extra.source_children ?? [],
      survey: m.survey ?? null,
      supervisor_actions: [],
      supervisor_hands_taken: {},
      stages: m.stages,
      tasks: extra.tasks ?? [],
      // Issue の番号は、本物と同じく取り込み元の結び付きの値（偽のデータでは課題の値）を tree にも載せる。
      tree: {
        ...(t ?? emptyTree(m.c.id, m.c.title, m.c.status, m.c.status_label)),
        issue_number: m.c.issue_number ?? null,
      },
      waiting: waitingOf(wsOf(name), id),
    };
  };

  // 口ごとのファイル（chat・answer・ingest・cycle・notices・settings・priorities）へ振り分ける。
  const ctx: MockContext = { store, wait, wsOf, itemOf };
  const chat = chatMock(ctx);

  const api: ApiClient = {
    ...chat.api,
    ...answerMock(ctx),
    closeIssue: async () => null,
    ...ingestMock(ctx),
    ...cycleMock(ctx),
    ...noticesMock(ctx),
    ...goalsMock(ctx),
    ...decisionsMock(ctx),
    ...settingsMock(ctx),
    ...prioritiesMock(ctx),
    ...flowsMock(ctx),
    ...flowMetricsMock(ctx),
    ...beforeStartMock(ctx),
    ...benchmarkMock(ctx),
    async workspaces(): Promise<WorkspaceList> {
      await wait();
      return { workspaces: Object.values(store.workspaces).map((w) => w.meta) };
    },
    async status(name) {
      await wait();
      return statusOf(wsOf(name));
    },
    async statusIngestable(name) {
      await wait();
      return {
        ...statusOf(wsOf(name)),
        ingestable: ingestableOf(name),
      };
    },
    async tree(name): Promise<TreeResponse> {
      await wait();
      if (name === "alpha") {
        wsOf(name);
        return alphaTree();
      }
      const all = wsOf(name).items.map((m) =>
        emptyTree(
          m.c.id,
          m.c.title,
          m.c.status,
          STATUS_LABEL[m.c.status] ?? m.c.status,
        ),
      );
      return {
        challenges: all.filter((t) => t.status !== "done"),
        recent_done: all.filter((t) => t.status === "done"),
      };
    },
    async challenges(name) {
      await wait();
      return { challenges: wsOf(name).items.map(toCard) };
    },
    async challenge(name, id): Promise<ShowCardResponse> {
      await wait();
      const m = itemOf(name, id);
      return showOf(name, id, m);
    },
    // 本物と同じく、読む場所は課題と下書きづくりの記録から決める。本文を持たない偽の課題は「ファイルがまだ無い」。
    async challengeSpec(name, id): Promise<ChallengeSpecResponse> {
      await wait();
      const m = itemOf(name, id);
      const drafting =
        m.specDraft && DRAFTING_STATES.includes(m.specDraft.state)
          ? m.specDraft.path
          : null;
      const path = m.specPath ?? drafting;
      if (path === null)
        throw new ApiError(
          "not_found",
          `課題 ${id} に仕様の文書がありません`,
          404,
        );
      const body = m.specBody ?? null;
      return {
        body,
        is_draft: isDraftPath(path),
        path,
        unreadable_reason: body === null ? "missing" : null,
      };
    },
    async observedRuns(name, challengeId, g): Promise<RunsResponse> {
      await wait();
      const m = itemOf(name, challengeId);
      const [from, to] = [g.first_run_id, g.last_run_id];
      return {
        runs: m.runs.filter(
          (r) =>
            r.observation_unchanged === true &&
            r.id >= from &&
            r.id <= to &&
            (g.contract_run_id !== null
              ? r.contract_run_id === g.contract_run_id
              : r.task_id === g.task_id),
        ),
      };
    },
    async runs(name): Promise<RunsResponse> {
      await wait();
      wsOf(name);
      return { runs: [] };
    },
    async runReport(name, runId): Promise<RunReportResponse> {
      await wait();
      wsOf(name);
      return {
        report: {
          assumptions: ["モックの仮定: 既存のテストは変えない"],
          run_id: runId,
          unverified: ["モックの未検証: 本番の負荷での挙動"],
        },
      };
    },
    async needsHuman(): Promise<NeedsHumanResponse> {
      await wait();
      const okWs = Object.values(store.workspaces).filter(
        (w) => w.meta.state === "ok",
      );
      return {
        unreadable_workspaces: [],
        workspaces: okWs.map((w) => ({
          name: w.meta.name,
          needs_human: statusOf(w).needs_human,
        })),
      };
    },
    async questions(): Promise<QuestionsResponse> {
      await wait();
      const qs = Object.values(store.workspaces)
        .filter((w) => w.meta.state === "ok")
        .flatMap((w) =>
          w.items.flatMap((m) =>
            m.holds
              // 種類が親が直接行うの保留は、オーナーが答える問いではない
              .filter(
                (h) =>
                  h.answer === null &&
                  h.closed_at === null &&
                  h.kind !== HOLD_KIND_PARENT_DIRECT,
              )
              .map((h) => ({
                challenge_id: m.c.id,
                awaiting_human: h.supervisor_state !== "pending",
                check: h.check ?? "",
                explanation: h.explanation ?? null,
                from_status: h.from_status,
                hold_id: h.hold_id,
                options: h.options,
                question: h.question,
                question_title: null,
                raised_at: h.raised_at,
                run_id: null,
                scope: h.scope,
                // 下書きづくりの記録が指している保留のうち、理由が問い・回数の上限のものだけ、記録に残っている問いの数を持つ（失敗の保留は持たない）
                spec_draft_questions:
                  m.specDraft?.hold_id === h.hold_id &&
                  (m.specDraft.hold_reason === "spec_question" ||
                    m.specDraft.hold_reason === "spec_attempt_limit")
                    ? m.specDraft.questions.length
                    : null,
                // 説明を持つ下書きの問いの保留だけ、問いの一覧を持つ
                spec_questions:
                  h.explanation != null &&
                  m.specDraft?.hold_id === h.hold_id &&
                  m.specDraft.hold_reason === "spec_question"
                    ? m.specDraft.questions
                    : null,
                supervisor_findings: h.supervisor_findings,
                supervisor_recommendation: h.supervisor_recommendation,
                task_id: h.task_id,
                title: m.c.title,
                workspace: w.meta.name,
              })),
          ),
        );
      qs.sort((a, b) => (a.raised_at < b.raised_at ? -1 : 1));
      return { questions: qs, unreadable_workspaces: [] };
    },

    // ① 要約と版。完了確認待ちなら release の PR の head も付ける（取得できない release も 1 件混ぜて表示を確かめる）。
    async approvalSummary(name, id): Promise<ApprovalSummaryResponse> {
      await wait();
      const m = itemOf(name, id);
      const plan = m.plans.at(-1) ?? null;
      let kind: string;
      if (m.c.status === "awaiting_plan_approval") kind = "plan";
      else if (m.c.status === "awaiting_completion_approval")
        kind = "completion";
      else
        throw new ApiError(
          "invalid_transition",
          `課題 ${id} は承認待ちではありません`,
          409,
        );
      const releases = m.operations.filter(
        (o) => o.kind === "release" && o.state === "pending",
      );
      const hasApprovedRelease = m.operations.some(
        (o) => o.kind === "release" && o.state === "approved",
      );
      // 完了確認の値は、本物と同じく要約と 1 回で返す（課題の詳細の偽の応答から、完了確認待ちのときだけ引く）。
      const show = kind === "completion" ? showOf(name, id, m) : null;
      const tasks = (show?.tasks ?? []).flatMap((t) => {
        const node = show?.tree.tasks.find((n) => n.id === t.id);
        if (node !== undefined) {
          return [{ t, phase: node.phase }];
        }
        return t.status === "done" ? [{ t, phase: "done" }] : [];
      });
      return {
        approval: {
          challenge_id: id,
          conflict_fixes: show?.conflict_fixes ?? [],
          tasks: tasks.map(({ t, phase }) => ({
            budget_usd: t.budget_impl_usd + t.budget_review_usd,
            id: t.id,
            phase,
            spent_usd: t.spent_usd,
            title: t.title,
          })),
          uses_integration: show?.challenge.uses_integration ?? null,
          completion_brief:
            kind === "completion" && !m.completionDirect
              ? (m.completionBrief ?? null)
              : null,
          conditions_after_release:
            kind === "completion" ? m.conditionsAfterRelease : [],
          conditions_after_release_heading: hasApprovedRelease
            ? CONDITIONS_AFTER_APPROVED_RELEASE_HEADING
            : CONDITIONS_AFTER_RELEASE_HEADING,
          // 本物と同じく、いまの完了確認待ちが直接行った完了（T17）で入ったときだけ返す
          direct_completion:
            kind === "completion" && m.completionDirect
              ? (m.directCompletions[m.directCompletions.length - 1] ?? null)
              : null,
          done_criteria: m.c.done_criteria === "" ? null : m.c.done_criteria,
          kind,
          mergeability_note: "",
          other_pending_operations: m.operations
            .filter((o) => o.state === "pending" && o.kind !== "release")
            .map((o) => ({ id: o.id, kind: o.kind, summary: o.summary })),
          pairs: pairsOf(m.stages),
          provisional_ids: kind === "completion" ? pendingReviewIds(id) : [],
          plan:
            kind === "plan" && plan
              ? {
                  body: plan.body,
                  brief: null,
                  budget_limit_reason: null,
                  budget_limit_usd: null,
                  budget_usd: null,
                  has_source_binding: false,
                  request_differences: null,
                  request_summary: null,
                  source_issue_scope: null,
                  summary: null,
                  tasks: [],
                  topics: [],
                  uses_integration: null,
                  ...RICH_PLANS[`${name}/${id}`],
                  version: plan.version,
                }
              : null,
          releases:
            kind === "completion"
              ? releases.map((o, i) => ({
                  approved_with_completion: i === 0,
                  excluded_note:
                    i === 0
                      ? null
                      : "参照の PR の head を GitHub から取得できませんでした",
                  excluded_reason: i === 0 ? null : "head_unavailable",
                  head_sha: i === 0 ? "3f9c2ab7d41e" : null,
                  id: o.id,
                  merge_in: null,
                  ref: o.ref ?? "refs/pull/412/head",
                  summary: o.summary,
                }))
              : [],
          spec_draft_answers: m.specDraft?.answers ?? [],
          spec_path: m.specPath ?? null,
          stages: m.stages,
          title: m.c.title,
          version: m.c.version,
        },
      };
    },
    async setCycleScope(name, selected, clear) {
      await wait();
      const w = wsOf(name);
      if (clear === selected.length > 0)
        throw new ApiError("validation_failed", "対象を選択してください", 400);
      for (const id of selected) itemOf(name, id);
      const scope = {
        selected: clear ? [] : [...new Set(selected)].sort(),
        descendants: [],
        missing: [],
        waiting: clear
          ? []
          : w.deps.deps
              .filter(
                (d) =>
                  selected.includes(d.to) &&
                  !selected.includes(d.from) &&
                  w.items.find((m) => m.c.id === d.from)?.c.status !== "done",
              )
              .map((d) => ({ challenge_id: d.to, dependency_id: d.from })),
      };
      w.cycle.scope = scope;
      store.emit(name);
      return scope;
    },
    async startCycle(name): Promise<CycleStarted> {
      await wait();
      const w = wsOf(name);
      if (w.cycle.scope?.selected.length) {
        w.cycle.state = "running";
        store.emit(name);
      }
      const cycle = { reason: "started", side: "exec", started: true };
      return { cycle, sides: [{ cycle, side: "exec" }] };
    },
    // ② 版が違えば conflict。通れば状態を進める（ブラウザ内だけの偽の書き込み）。
    async approve(
      name,
      id,
      version,
      _heads,
      holdRelease,
      provisionalIds,
    ): Promise<ApproveResponse> {
      await wait();
      const m = itemOf(name, id);
      if (m.c.version !== version)
        throw new ApiError("conflict", "版が違う", 409);
      const completion = m.c.status === "awaiting_completion_approval";
      if (!completion && m.c.status !== "awaiting_plan_approval")
        throw new ApiError("invalid_transition", "承認待ちではない", 409);
      // 本物と同じく、見せた組がいまの未確認の見てほしいものと違えば conflict で、何も変えない（組を添えない呼び出しは照らさない）。
      if (completion && provisionalIds !== undefined) {
        const now = pendingReviewIds(id);
        const shown = new Set(provisionalIds);
        if (now.length !== shown.size || !now.every((x) => shown.has(x)))
          throw new ApiError(
            "conflict",
            "見せた後に、この課題の未確認の見てほしいものが変わりました（何も変えていません）",
            409,
          );
        confirmPendingReview(id);
      }
      if (holdRelease === true && !completion)
        throw new ApiError(
          "validation_failed",
          "hold_release は完了確認待ちの課題にだけ付けられる",
          400,
        );
      // 完了の承認で同時に承認される main マージ（要約で approved_with_completion が真の release）があるか。
      // 要約の偽の応答（上の releases）と同じく、承認待ちの release の先頭だけが対象で、holdRelease なら承認しない。
      const releaseApproved =
        completion &&
        holdRelease !== true &&
        m.operations.some((o) => o.kind === "release" && o.state === "pending");
      m.c.status = completion ? "done" : "in_progress";
      // 完了確認待ちを出る遷移で、直接行った完了の印は消える（本物の challenge.completion_direct と同じ）
      m.completionDirect = false;
      m.c.status_label = STATUS_LABEL[m.c.status] ?? m.c.status;
      m.c.version += 1;
      // 本物の serve と同じく、状態が変わったことを購読へ流す（「あなた待ち」の件数が読み直される）。
      store.emit(name);
      const t = `「${m.c.title}」`;
      return {
        ...showOf(name, id, m),
        cycle: { reason: "started", started: true },
        notice: completion
          ? {
              done:
                holdRelease === true
                  ? `${t}の完了を承認しました。main マージは承認していないので、保留のまま残っています。`
                  : releaseApproved
                    ? `${t}の完了を承認しました。main マージも承認しました。`
                    : `${t}の完了を承認しました。`,
              needs_start: "",
              next: releaseApproved
                ? "main マージを進めます。"
                : "サイクルを始めました。",
              warnings: [],
            }
          : {
              done:
                m.c.proposal === true
                  ? `${t}の提案を採用しました。`
                  : `${t}の計画を承認しました。`,
              needs_start: "",
              next: "実装を始めます。",
              warnings: [],
            },
      };
    },
    // 版が違えば conflict、理由が空なら validation_failed。通れば理由つきで記録して状態を戻す。
    async reject(name, id, version, reason): Promise<RejectResponse> {
      await wait();
      const m = itemOf(name, id);
      if (reason.trim() === "")
        throw new ApiError("validation_failed", "理由がありません", 400);
      const completion = m.c.status === "awaiting_completion_approval";
      if (!completion && m.c.status !== "awaiting_plan_approval")
        throw new ApiError("invalid_transition", "承認待ちではない", 409);
      if (m.c.version !== version)
        throw new ApiError("conflict", "版が違う", 409);
      const approval: Approval = {
        actor: "mock",
        channel: "ui",
        decided_at: new Date().toISOString(),
        decision: "rejected",
        id: `AP-${m.approvals.length + 1}`,
        kind: completion ? "completion" : "plan",
        merge_in_verified_head: null,
        operation_id: null,
        reason,
        rejected_fields: null,
        relay_quote: null,
        relay_session: null,
        superseded_at: null,
        superseded_by: null,
        superseded_reason: null,
        target_version: m.c.version,
        verification: "none",
      };
      m.approvals = [...m.approvals, approval];
      m.c.status = completion ? "in_progress" : "classified";
      m.completionDirect = false;
      m.c.status_label = STATUS_LABEL[m.c.status] ?? m.c.status;
      m.c.version += 1;
      store.emit(name);
      return {
        approval,
        challenge: { ...showOf(name, id, m).challenge },
        cycle: { reason: "started", started: true },
        notice: {
          done: `「${m.c.title}」の${completion ? "完了を差し戻しました。" : "計画を却下しました。"}`,
          needs_start: "",
          next: completion ? "やり直しを始めます。" : "計画を作り直します。",
          warnings: [],
        },
        running_releases: [],
        withdrawn_releases: [],
      };
    },
    // 提案（出どころが Issue・改修の提案の計画の承認待ち）だけを見送れる。分類済へ戻して P4 にする。サイクルは始めない。
    async pass(name, id, version, reason): Promise<PassResponse> {
      await wait();
      const m = itemOf(name, id);
      if (m.c.status !== "awaiting_plan_approval")
        throw new ApiError("invalid_transition", "承認待ちではない", 409);
      if (m.c.source !== "issue" && m.c.source !== "improvement")
        throw new ApiError("validation_failed", "提案ではありません", 400);
      if (m.c.version !== version)
        throw new ApiError("conflict", "版が違う", 409);
      const approval: Approval = {
        actor: "mock",
        channel: "ui",
        decided_at: new Date().toISOString(),
        decision: "passed",
        id: `AP-${m.approvals.length + 1}`,
        kind: "plan",
        merge_in_verified_head: null,
        operation_id: null,
        reason: reason.trim() === "" ? null : reason,
        rejected_fields: null,
        relay_quote: null,
        relay_session: null,
        superseded_at: null,
        superseded_by: null,
        superseded_reason: null,
        target_version: m.c.version,
        verification: "none",
      };
      m.approvals = [...m.approvals, approval];
      m.c.status = "classified";
      m.c.priority = "P4";
      m.c.status_label = STATUS_LABEL[m.c.status] ?? m.c.status;
      m.c.version += 1;
      store.emit(name);
      return {
        approval,
        challenge: { ...showOf(name, id, m).challenge },
        notice: {
          done: `「${m.c.title}」の提案を見送りました。`,
          needs_start: "",
          next: "優先度を P4 に下げて、置いておきます。",
          warnings: [],
        },
      };
    },
    // 完了の承認のアンケート。完了確認待ちと完了だけが受ける。送られた組で置き換え、課題の版は変えない。
    async saveSurvey(name, id, answer, reason): Promise<SurveyResponse> {
      await wait();
      const m = itemOf(name, id);
      if (
        !["good", "fair", "poor"].includes(answer) ||
        (reason !== null &&
          ![
            "too_much",
            "not_enough",
            "wrong_direction",
            "hard_to_use",
          ].includes(reason)) ||
        (answer === "good" && reason !== null)
      )
        throw new ApiError("validation_failed", "答えか理由が正しくない", 400);
      if (
        m.c.status !== "awaiting_completion_approval" &&
        m.c.status !== "done"
      )
        throw new ApiError(
          "invalid_transition",
          "その状態ではアンケートに答えられない",
          409,
        );
      const at = new Date().toISOString();
      m.survey = {
        answer,
        answered_at: m.survey?.answered_at ?? at,
        reason,
        updated_at: at,
      };
      return { survey: m.survey };
    },
    async cycle(name) {
      await wait();
      return {
        scope: { selected: [], descendants: [], missing: [], waiting: [] },
        ...wsOf(name).cycle,
        ...cycleScreenExtras(ctx, name),
      };
    },
  };
  return api;
}

// 印付きの run を、委譲（なければタスク）ごとに 1 つの束にする（モックの run には、間に挟まる変化の出来事が無い）。
function observationGroupsOf(runs: Run[]): RunObservationGroup[] {
  const by = new Map<string, Run[]>();
  for (const r of runs) {
    if (r.observation_unchanged !== true) continue;
    const k = String(r.contract_run_id ?? r.task_id);
    by.set(k, [...(by.get(k) ?? []), r]);
  }
  const groups = [...by.values()].map((rs) => {
    const sorted = [...rs].sort((a, b) =>
      a.started_at.localeCompare(b.started_at),
    );
    const first = sorted[0] as Run;
    const last = sorted[sorted.length - 1] as Run;
    return {
      contract_run_id: first.contract_run_id ?? null,
      count: sorted.reduce((n, r) => n + (r.observation_count ?? 1), 0),
      first_at: first.started_at,
      first_run_id: first.id,
      last_at: last.observation_last_started_at ?? last.started_at,
      last_observation_run_id: last.id,
      last_run_id: last.id,
      task_id: first.task_id,
    };
  });
  // 最後の確認の始まりが新しい順（サーバと同じ）。
  return groups.sort((a, b) => b.last_at.localeCompare(a.last_at));
}
