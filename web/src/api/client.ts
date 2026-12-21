import { ApiError } from "./error.ts";
import type {
  ApprovalSummaryResponse,
  BeforeStartMetricsResponse,
  BenchmarkResultsResponse,
  BenchmarkSetListResponse,
  BenchmarkStatusResponse,
  ChallengeSpecResponse,
  ChatCompactRequest,
  ChatCompactResponse,
  ChatMessage,
  ChatPostRequest,
  ChatPostResponse,
  ChatPromptAnswerRequest,
  ChatResponse,
  ChatRuntimeInfo,
  ChatSessionsResponse,
  ChatTranscriptResponse,
  ChatWaitingRequest,
  CycleScope,
  CycleStart,
  CycleStarted,
  CycleStatus,
  CycleStopRequest,
  CycleStopResponse,
  FlowCopyResponse,
  FlowDetailResponse,
  FlowListResponse,
  FlowMetricsResponse,
  FlowProblem,
  FlowSaveResponse,
  GoalAddRequest,
  GoalEditRequest,
  GoalListResponse,
  GoalResponse,
  GoalWithdrawRequest,
  HoldAnswerRequest,
  HoldAnswerResponse,
  IngestAcceptedResponse,
  IngestRequest,
  IssueLifecycle,
  ListCardResponse,
  NeedsHumanResponse,
  NoticesResponse,
  OperationAnswerUIRequest,
  OperationAnswerUIResponse,
  OperationNotice,
  PassRequest,
  PassResponse,
  PrioritiesResponse,
  ProvisionalConfirmRequest,
  ProvisionalConfirmResponse,
  ProvisionalCorrectRequest,
  ProvisionalDecisionResponse,
  ProvisionalDecisionsAllResponse,
  QuestionsResponse,
  RejectRequest,
  RejectResponse,
  RunObservationGroup,
  RunReportResponse,
  RunsResponse,
  SettingsResponse,
  SettingsUpdateRequest,
  SettingsUpdateResponse,
  ShowCardResponse,
  StatusResponse,
  SurveyRequest,
  SurveyResponse,
  TreeResponse,
  WorkspaceChanged,
  WorkspaceList,
} from "./types.gen.ts";

// 失敗の応答 {"error":{"code","message"}} を ApiError にする。読めない本文は status だけを持つ ApiError にする。
async function failure(res: Response, what: string): Promise<ApiError> {
  let code = "internal_error";
  let message = `${what}: ${res.status}`;
  let problems: FlowProblem[] = [];
  try {
    const body = (await res.json()) as {
      error?: { code?: unknown; message?: unknown; problems?: unknown };
    } | null;
    if (typeof body?.error?.code === "string") code = body.error.code;
    if (typeof body?.error?.message === "string") message = body.error.message;
    if (Array.isArray(body?.error?.problems))
      problems = body.error.problems as FlowProblem[];
  } catch {
    // 本文が JSON でない失敗（逆プロキシの応答など）は status だけで扱う
  }
  return new ApiError(code, message, res.status, problems);
}

// ブラウザは同じ相手への接続を 6 本ほどに絞る。SSE・会話の読み取り・書き込みの分を空けるため、
// 会話の読み取りを除く GET は合わせて同時に MAX_READS 本までにし、超えた分は来た順に待たせる。
// 画面を開いた・移ったときの最初の読み込み（markInitial した signal の GET）は、待っている普通の読み取りより先に出す。
// 走っている読み取りは追い出さない。待っている間に signal が中止されたら、始めずに捨てる。
export const MAX_READS = 3;
let maxReads = MAX_READS;

const initialSignals = new WeakSet<AbortSignal>();
// 最初の読み込みの GET に渡す signal を印付けする。
export function markInitial(signal: AbortSignal): void {
  initialSignals.add(signal);
}

interface Waiter {
  grant: () => void;
  reject: (e: unknown) => void;
  signal?: AbortSignal;
  onAbort: () => void;
}
let readsRunning = 0;
const initialQueue: Waiter[] = [];
const normalQueue: Waiter[] = [];

// 試験用: 枠の状態（走っている数・待ち）を空に戻し、上限を指定する（既定は MAX_READS）。止まったままの要求が次の試験へ枠を持ち越さないようにする。
export function resetReadLimiter(limit: number = MAX_READS): void {
  maxReads = limit;
  readsRunning = 0;
  initialQueue.length = 0;
  normalQueue.length = 0;
}

function abortError(signal: AbortSignal): unknown {
  return (
    signal.reason ??
    new DOMException("The operation was aborted.", "AbortError")
  );
}

function dispatchReads(): void {
  while (readsRunning < maxReads) {
    const w = initialQueue.shift() ?? normalQueue.shift();
    if (!w) return;
    w.signal?.removeEventListener("abort", w.onAbort);
    readsRunning++;
    w.grant();
  }
}

// 枠が空いていれば取って null を返す（すぐ fetch できる）。埋まっていれば、枠が回ってきたときに解ける Promise を返す。
function acquireRead(signal: AbortSignal | undefined): Promise<void> | null {
  if (signal?.aborted) return Promise.reject(abortError(signal));
  if (readsRunning < maxReads) {
    readsRunning++;
    return null;
  }
  return new Promise<void>((grant, reject) => {
    const queue =
      signal && initialSignals.has(signal) ? initialQueue : normalQueue;
    const w: Waiter = {
      grant,
      reject,
      signal,
      onAbort: () => {
        const i = queue.indexOf(w);
        if (i >= 0) queue.splice(i, 1);
        reject(abortError(signal as AbortSignal));
      },
    };
    signal?.addEventListener("abort", w.onAbort, { once: true });
    queue.push(w);
  });
}

function releaseRead(): void {
  readsRunning--;
  dispatchReads();
}

// 取り消しの失敗か。画面は、取り消した読み取りを失敗として見せない。
export function isAbort(e: unknown): boolean {
  return e instanceof DOMException && e.name === "AbortError";
}

// 読み取りは GET（SSE は EventSource）。書き込みは下の post だけで、呼ぶのは計画の承認・フローの複製・完了確認・「サイクルを回す」・対話の欄・画面のボタン（選ぶだけの回答・取り込み・サイクルを止める）の POST に限る。
// uncounted は会話の読み取り（GET …/chat）。同時の数に数えず、待たせない。枠は、成功・失敗・取り消しのどれでも必ず空ける。
async function get<T>(
  path: string,
  signal?: AbortSignal,
  uncounted = false,
): Promise<T> {
  if (!uncounted) {
    const wait = acquireRead(signal);
    if (wait) await wait;
  }
  try {
    const res = await fetch(path, {
      method: "GET",
      headers: { Accept: "application/json" },
      signal,
    });
    if (!res.ok) {
      throw await failure(res, `GET ${path}`);
    }
    return (await res.json()) as T;
  } finally {
    if (!uncounted) releaseRead();
  }
}

// サーバが index.html に埋め込む CSRF の値。無ければ空のまま送り、サーバの 403 で拒否させる。
function csrfToken(): string {
  return (
    document
      .querySelector('meta[name="flywheel-csrf"]')
      ?.getAttribute("content") ?? ""
  );
}

// すべての POST は CSRF の値を X-Flywheel-CSRF に載せる。ここでは自動の再送はしない。
export async function post<T>(path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = {
    Accept: "application/json",
    "X-Flywheel-CSRF": csrfToken(),
  };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(path, {
    method: "POST",
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (!res.ok) {
    throw await failure(res, `POST ${path}`);
  }
  // 中身の無い成功（204。対話の「止める」「新しい会話」）は読まずに返す。
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

// サイクルの側（計画の側・実行の側・振り返りの側）。API の sides[].side と、止める口の本文の side の値。
export type CycleSideCode = "plan" | "exec" | "retro";

const ws = (name: string) => `/api/v1/workspaces/${encodeURIComponent(name)}`;

export interface ReadApi {
  workspaces(signal?: AbortSignal): Promise<WorkspaceList>;
  status(name: string, signal?: AbortSignal): Promise<StatusResponse>;
  // 取り込めるもの（上流の読み取り）を含む状況。手動の取り込みの節を出す画面だけが呼ぶ。
  // サーバは上流の Issue の一覧を短時間保持する。refresh なら保持を使わずに読み直させる（「読み直す」）。
  statusIngestable(
    name: string,
    opts?: { refresh?: boolean },
    signal?: AbortSignal,
  ): Promise<StatusResponse>;
  // 課題のツリー（表示の区分・タスクの進み・費用は core の値）。
  tree(name: string, signal?: AbortSignal): Promise<TreeResponse>;
  challenges(name: string, signal?: AbortSignal): Promise<ListCardResponse>;
  // サイクルの様子（`flywheel cycle status --json` と同じ形）。
  cycle(name: string, signal?: AbortSignal): Promise<CycleStatus>;
  challenge(
    name: string,
    id: string,
    signal?: AbortSignal,
  ): Promise<ShowCardResponse>;
  // 課題の仕様の文書の本文。読む場所は core が決める（送るのは課題の ID だけ）。
  challengeSpec(
    name: string,
    id: string,
    signal?: AbortSignal,
  ): Promise<ChallengeSpecResponse>;
  runReport(
    name: string,
    runId: string,
    signal?: AbortSignal,
  ): Promise<RunReportResponse>;
  // 束ねた状態確認の中身（課題の詳細の observation_groups の 1 要素を開く）。
  observedRuns(
    name: string,
    challengeId: string,
    group: RunObservationGroup,
    signal?: AbortSignal,
  ): Promise<RunsResponse>;
  // since（RFC3339）より後に始まった実行の記録。
  runs(
    name: string,
    since: string,
    signal?: AbortSignal,
  ): Promise<RunsResponse>;
  needsHuman(signal?: AbortSignal): Promise<NeedsHumanResponse>;
  questions(signal?: AbortSignal): Promise<QuestionsResponse>;
  // 起きたことの知らせ（新しい順に、直近の 20 件まで）。
  notices(name: string, signal?: AbortSignal): Promise<NoticesResponse>;
  // 任せた判断（SV の仮決め）の一覧（?all=true。記録だけのものと確かめた済みを含む全部で、区分 review_class・状態 status で見分ける）。
  // challengeId を渡すとその課題の分だけ（課題の状態に関わらず。無ければ空の配列）。「任せた判断」の画面は challengeId なしで 1 回読む。
  provisionalDecisionsAll(
    name: string,
    opts?: { challengeId?: string },
    signal?: AbortSignal,
  ): Promise<ProvisionalDecisionsAllResponse>;
  // 目標の一覧（表示だけ。status 省略は active。active・withdrawn・all）。
  goals(
    name: string,
    status?: string,
    signal?: AbortSignal,
  ): Promise<GoalListResponse>;
  // いま効いている設定（表示だけ。書く口は無い）。
  settings(name: string, signal?: AbortSignal): Promise<SettingsResponse>;
  // ポジションのファイルの優先度の節（表示だけ。読めない・節が無いときも成功で、state で返る）。
  priorities(name: string, signal?: AbortSignal): Promise<PrioritiesResponse>;
  // フローの一覧（読み取りだけ。ワークスペースのフローとシステムのフロー。欄の振り分けに要る用途・対象の AI・主の AI を含む）。
  flows(name: string, signal?: AbortSignal): Promise<FlowListResponse>;
  // フロー 1 つの詳細（読み取りだけ。ステップ・行き先・上限・検査の結果。名前が無ければ not_found）。flow はフローの内部の名前。
  flowDetail(
    name: string,
    flow: string,
    signal?: AbortSignal,
  ): Promise<FlowDetailResponse>;
  // フローの実績（読み取りだけ。版ごとの数値とステップの表）。filter は省略でき、省略は全期間・絞り込みなし。
  // since・until は YYYY-MM-DD、repo・flow は繰り返せて、どれかに一致するもの。空の値は送らない（サーバーが 400 にする）。
  flowMetrics(
    name: string,
    filter?: FlowMetricsFilter,
    signal?: AbortSignal,
  ): Promise<FlowMetricsResponse>;
  // 「着手まで」の前と後の比べ（読み取りだけ）。change は一覧にある変更の日付（YYYY-MM-DD）。省けばいちばん新しい変更。
  beforeStartMetrics(
    name: string,
    change?: string,
    signal?: AbortSignal,
  ): Promise<BeforeStartMetricsResponse>;
  // ベンチマーク（読み取りだけ）。題材の組・進み具合（作った順）・成績。成績の set は default か full、run は実行の識別（題材ごとの結果も返す）、flow は内部の名前（その行だけ）。
  benchmarkSets(
    name: string,
    signal?: AbortSignal,
  ): Promise<BenchmarkSetListResponse>;
  benchmarkRuns(
    name: string,
    signal?: AbortSignal,
  ): Promise<BenchmarkStatusResponse>;
  benchmarkResults(
    name: string,
    query?: BenchmarkResultsQuery,
    signal?: AbortSignal,
  ): Promise<BenchmarkResultsResponse>;
}

export interface BenchmarkResultsQuery {
  set?: string;
  run?: string;
  flow?: string;
}

// 成績の問い合わせ文字列（先頭の ? を含む。絞り込みが無ければ空）。
export function benchmarkResultsQuery(q?: BenchmarkResultsQuery): string {
  const p = new URLSearchParams();
  if (q?.set !== undefined) p.append("set", q.set);
  if (q?.run !== undefined) p.append("run", q.run);
  if (q?.flow !== undefined) p.append("flow", q.flow);
  const s = p.toString();
  return s === "" ? "" : `?${s}`;
}

export interface FlowMetricsFilter {
  since?: string;
  until?: string;
  repo?: string[];
  flow?: string[];
}

// 実績の問い合わせ文字列（先頭の ? を含む。絞り込みが無ければ空）。
export function flowMetricsQuery(filter?: FlowMetricsFilter): string {
  const q = new URLSearchParams();
  if (filter?.since !== undefined) q.append("since", filter.since);
  if (filter?.until !== undefined) q.append("until", filter.until);
  for (const r of filter?.repo ?? []) q.append("repo", r);
  for (const f of filter?.flow ?? []) q.append("flow", f);
  const s = q.toString();
  return s === "" ? "" : `?${s}`;
}

// 承認の応答は、承認後の課題（ShowCardResponse）に、サイクルを始めたかの結果 cycle を足した形。
// tree は、承認が確定した後の課題のツリーの読み直しに失敗したとき null（応答は成功のまま。ツリーは次の読み直しで出す）。
export type ApproveResponse = Omit<ShowCardResponse, "tree"> & {
  tree: ShowCardResponse["tree"] | null;
  cycle: CycleStart;
  notice: OperationNotice;
};

// 承認（計画の承認・完了確認。2 段階）。① 要約と版を得る → ② 版を添えて承認する。
// 完了確認は、① が示した release ごとの head（releaseHeads。取れなかったものは null）も添える。押した時点の
// head と食い違えば conflict（409）で拒まれ、画面は ① を取り直す。
export interface ApprovalApi {
  approvalSummary(
    name: string,
    id: string,
    signal?: AbortSignal,
  ): Promise<ApprovalSummaryResponse>;
  approve(
    name: string,
    id: string,
    version: number,
    releaseHeads?: Record<string, string | null>,
    // 真なら main マージを承認せず、完了だけを承認する（「完了だけ承認」）。完了確認待ち以外では拒まれる。
    holdRelease?: boolean,
    // 完了確認で見せた、認めたことになる見てほしいものの ID の組（承認の要約の provisional_ids と照らされる）。
    provisionalIds?: string[],
  ): Promise<ApproveResponse>;
  // 計画の却下・完了の差し戻し。理由は必須。版が変わっていれば conflict で、何も記録しない。
  reject(
    name: string,
    id: string,
    version: number,
    reason: string,
  ): Promise<RejectResponse>;
  // 提案の見送り。理由は任意。版が変わっていれば conflict で、何も記録しない。
  pass(
    name: string,
    id: string,
    version: number,
    reason: string,
  ): Promise<PassResponse>;
  // 完了の承認のアンケートの答え。送った組（答えと理由。理由なしは null）で置き換える。完了確認待ちと完了のほかの状態では拒まれる。
  saveSurvey(
    name: string,
    id: string,
    answer: string,
    reason: string | null,
  ): Promise<SurveyResponse>;
}

// 「サイクルを回す」のボタンが呼ぶサイクルの起動。成功は {"started": true}。
export interface CycleApi {
  startCycle(name: string): Promise<CycleStarted>;
  setCycleScope(
    name: string,
    selected: string[],
    clear: boolean,
  ): Promise<CycleScope>;
}

// 対話の欄。読み取りは GET …/chat・会話の一覧・全文、書き込みは文を送る・止める・新しい会話・確認への答え・
// 閉じた会話の続き（CSRF つきの POST）。
export interface ChatApi {
  chat(name: string, signal?: AbortSignal): Promise<ChatResponse>;
  chatRuntime(name: string, signal?: AbortSignal): Promise<ChatRuntimeInfo>;
  chatWaiting(
    name: string,
    req: ChatWaitingRequest,
  ): Promise<ChatMessage | null>;
  chatSend(name: string, req: ChatPostRequest): Promise<ChatPostResponse>;
  chatStop(name: string): Promise<unknown>;
  // 返事が進行中の間に送って、まだ渡していない発言（送信待ち）の取り消し。
  chatCancelAddition(name: string, additionId: number): Promise<unknown>;
  chatNew(name: string): Promise<unknown>;
  // 会話の要約（/compact）。残してほしいことは instructions（空なら添えない）。
  chatCompact(
    name: string,
    req: ChatCompactRequest,
  ): Promise<ChatCompactResponse>;
  // 許可の確認と問いへの答え。
  chatAnswer(
    name: string,
    promptId: number,
    req: ChatPromptAnswerRequest,
  ): Promise<unknown>;
  chatSessions(
    name: string,
    signal?: AbortSignal,
  ): Promise<ChatSessionsResponse>;
  chatResume(name: string, sessionId: string): Promise<unknown>;
  // 記録のある会話の名前を変える（空の文字列は名前を無くす。検査はサーバが行う）。
  chatSessionName(
    name: string,
    sessionId: string,
    sessionName: string,
  ): Promise<unknown>;
  // まだ記録が無いいまの会話に名前を付ける（開いている会話が無ければ記録を作る。空なら何も作らない。
  // 開いている会話がすでにあれば 409 conflict）。
  chatNewSessionName(name: string, sessionName: string): Promise<unknown>;
  chatTranscript(
    name: string,
    sessionId: string,
    signal?: AbortSignal,
  ): Promise<ChatTranscriptResponse>;
}

// 画面のボタンで受ける操作（いまの守りの CSRF つきの POST）。回答は保留の ID で指し、読んだときの照合の値を送る。
export interface ScreenWriteApi {
  closeIssue(name: string, target: string): Promise<IssueLifecycle | null>;
  answerHold(
    name: string,
    challengeId: string,
    holdId: string,
    req: HoldAnswerRequest,
  ): Promise<HoldAnswerResponse>;
  // 上げる途中の問い（操作の問い）への回答。操作は OP-<n> で指す。
  answerOperation(
    name: string,
    operationId: string,
    req: OperationAnswerUIRequest,
  ): Promise<OperationAnswerUIResponse>;
  ingest(name: string, req: IngestRequest): Promise<IngestAcceptedResponse>;
  // side を渡せばその側だけ、渡さなければ走っているすべての側を止める。
  cycleStop(name: string, side?: CycleSideCode): Promise<CycleStopResponse>;
  settingsUpdate(
    name: string,
    req: SettingsUpdateRequest,
  ): Promise<SettingsUpdateResponse>;
  goalAdd(name: string, req: GoalAddRequest): Promise<GoalResponse>;
  goalEdit(
    name: string,
    id: string,
    req: GoalEditRequest,
  ): Promise<GoalResponse>;
  goalWithdraw(
    name: string,
    id: string,
    req: GoalWithdrawRequest,
  ): Promise<GoalResponse>;
  // 課題 1 件の、見せた未確認の見てほしいものをまとめて認める。見せた組が書き込みの時点と違えば 409 conflict で、1 件も変えない。
  provisionalConfirm(
    name: string,
    req: ProvisionalConfirmRequest,
  ): Promise<ProvisionalConfirmResponse>;
  // 未確認の仮決め 1 件を直す。応答は直した後の要素（correction_effect が起きたこと）。確かめ済み・対応待ちなどは 409 invalid_transition。
  provisionalCorrect(
    name: string,
    id: string,
    req: ProvisionalCorrectRequest,
  ): Promise<ProvisionalDecisionResponse>;
  // フローの複製（元の内部の名前を渡す。本文は無い。置き場はこのエージェントのカスタム。コミットの結果は応答の commit）。
  flowCopy(name: string, flow: string): Promise<FlowCopyResponse>;
  // フローの保存（プロンプトと上限の直し。version は詳細を読んだときの definition_version）。検査で拒まれたら ApiError の problems、
  // バージョンが違えば 409。
  flowSave(
    name: string,
    flow: string,
    req: FlowSaveRequest,
  ): Promise<FlowSaveResponse>;
}

// 保存の本文（internal/server/flows.go の flowSaveBody と同じ欄だけ）。
export interface FlowSaveStepRequest {
  prompt?: string;
  budget_usd?: number;
  timeout?: string;
}
export interface FlowSaveRequest {
  version: string;
  steps: Record<string, FlowSaveStepRequest>;
  limits: Record<string, number>;
}

export type ApiClient = ReadApi &
  ApprovalApi &
  CycleApi &
  ChatApi &
  ScreenWriteApi;

const readApi: ReadApi = {
  workspaces: (signal) => get<WorkspaceList>("/api/v1/workspaces", signal),
  status: (name, signal) => get<StatusResponse>(`${ws(name)}/status`, signal),
  statusIngestable: (name, opts, signal) =>
    get<StatusResponse>(
      `${ws(name)}/status?ingestable=true${opts?.refresh ? "&refresh=true" : ""}`,
      signal,
    ),
  tree: (name, signal) => get<TreeResponse>(`${ws(name)}/tree`, signal),
  challenges: (name, signal) =>
    get<ListCardResponse>(`${ws(name)}/challenges`, signal),
  cycle: (name, signal) => get<CycleStatus>(`${ws(name)}/cycle`, signal),
  challenge: (name, id, signal) =>
    get<ShowCardResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}`,
      signal,
    ),
  challengeSpec: (name, id, signal) =>
    get<ChallengeSpecResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}/spec`,
      signal,
    ),
  runReport: (name, runId, signal) =>
    get<RunReportResponse>(
      `${ws(name)}/runs/${encodeURIComponent(runId)}/report`,
      signal,
    ),
  observedRuns: (name, challengeId, g, signal) => {
    const q = new URLSearchParams({
      challenge: challengeId,
      observed_first: g.first_run_id,
      observed_last: g.last_run_id,
    });
    if (g.contract_run_id !== null) {
      q.set("contract_run", String(g.contract_run_id));
    } else if (g.task_id !== null) {
      q.set("task", g.task_id);
    }
    return get<RunsResponse>(`${ws(name)}/runs?${q.toString()}`, signal);
  },
  runs: (name, since, signal) =>
    get<RunsResponse>(
      `${ws(name)}/runs?since=${encodeURIComponent(since)}`,
      signal,
    ),
  needsHuman: (signal) =>
    get<NeedsHumanResponse>("/api/v1/needs-human", signal),
  questions: (signal) => get<QuestionsResponse>("/api/v1/questions", signal),
  notices: (name, signal) =>
    get<NoticesResponse>(`${ws(name)}/notices`, signal),
  provisionalDecisionsAll: (name, opts, signal) =>
    get<ProvisionalDecisionsAllResponse>(
      `${ws(name)}/provisional-decisions?all=true${
        opts?.challengeId === undefined
          ? ""
          : `&challenge_id=${encodeURIComponent(opts.challengeId)}`
      }`,
      signal,
    ),
  goals: (name, status, signal) =>
    get<GoalListResponse>(
      `${ws(name)}/goals${status === undefined ? "" : `?status=${encodeURIComponent(status)}`}`,
      signal,
    ),
  settings: (name, signal) =>
    get<SettingsResponse>(`${ws(name)}/settings`, signal),
  priorities: (name, signal) =>
    get<PrioritiesResponse>(`${ws(name)}/priorities`, signal),
  flows: (name, signal) => get<FlowListResponse>(`${ws(name)}/flows`, signal),
  flowDetail: (name, flow, signal) =>
    get<FlowDetailResponse>(
      `${ws(name)}/flows/${encodeURIComponent(flow)}`,
      signal,
    ),
  flowMetrics: (name, filter, signal) =>
    get<FlowMetricsResponse>(
      `${ws(name)}/flow-metrics${flowMetricsQuery(filter)}`,
      signal,
    ),
  beforeStartMetrics: (name, change, signal) =>
    get<BeforeStartMetricsResponse>(
      `${ws(name)}/before-start-metrics${
        change === undefined ? "" : `?change=${encodeURIComponent(change)}`
      }`,
      signal,
    ),
  benchmarkSets: (name, signal) =>
    get<BenchmarkSetListResponse>(`${ws(name)}/benchmark/sets`, signal),
  benchmarkRuns: (name, signal) =>
    get<BenchmarkStatusResponse>(`${ws(name)}/benchmark/runs`, signal),
  benchmarkResults: (name, q, signal) =>
    get<BenchmarkResultsResponse>(
      `${ws(name)}/benchmark/results${benchmarkResultsQuery(q)}`,
      signal,
    ),
};

const approvalApi: ApprovalApi = {
  approvalSummary: (name, id, signal) =>
    get<ApprovalSummaryResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}/approval`,
      signal,
    ),
  approve: (name, id, version, releaseHeads, holdRelease, provisionalIds) =>
    post<ApproveResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}/approve`,
      {
        version,
        ...(releaseHeads === undefined ? {} : { release_heads: releaseHeads }),
        ...(holdRelease === true ? { hold_release: true } : {}),
        ...(provisionalIds === undefined
          ? {}
          : { provisional_ids: provisionalIds }),
      },
    ),
  reject: (name, id, version, reason) =>
    post<RejectResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}/reject`,
      { version, reason } satisfies RejectRequest,
    ),
  pass: (name, id, version, reason) =>
    post<PassResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}/pass`,
      { version, reason } satisfies PassRequest,
    ),
  saveSurvey: (name, id, answer, reason) =>
    post<SurveyResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}/survey`,
      { answer, reason } satisfies SurveyRequest,
    ),
};

const cycleApi: CycleApi = {
  startCycle: (name) => post<CycleStarted>(`${ws(name)}/cycle`),
  setCycleScope: (name, selected, clear) =>
    post<CycleScope>(`${ws(name)}/cycle/scope`, { selected, clear }),
};

const chatSessionPath = (name: string, sessionId: string) =>
  `${ws(name)}/chat/sessions/${encodeURIComponent(sessionId)}`;

// 開発時の mock モードの、画面の通しの試験が本物の要求を確かめるときにも使う（mock/install.ts）。
export const chatApi: ChatApi = {
  // 会話の読み取りは同時の数に数えず、待たせない。
  chat: (name, signal) => get<ChatResponse>(`${ws(name)}/chat`, signal, true),
  chatRuntime: (name, signal) =>
    get<ChatRuntimeInfo>(`${ws(name)}/chat/runtime`, signal),
  chatWaiting: (name, req) =>
    post<ChatMessage | null>(`${ws(name)}/chat/waiting`, req),
  chatSend: (name, req) =>
    post<ChatPostResponse>(`${ws(name)}/chat/messages`, req),
  chatStop: (name) => post<unknown>(`${ws(name)}/chat/stop`),
  chatCancelAddition: (name, additionId) =>
    post<unknown>(`${ws(name)}/chat/additions/${additionId}/cancel`),
  chatNew: (name) => post<unknown>(`${ws(name)}/chat/new`),
  chatCompact: (name, req) =>
    post<ChatCompactResponse>(`${ws(name)}/chat/compact`, req),
  chatAnswer: (name, promptId, req) =>
    post<unknown>(`${ws(name)}/chat/prompts/${promptId}/answer`, req),
  chatSessions: (name, signal) =>
    get<ChatSessionsResponse>(`${ws(name)}/chat/sessions`, signal),
  chatResume: (name, sessionId) =>
    post<unknown>(`${chatSessionPath(name, sessionId)}/resume`),
  chatSessionName: (name, sessionId, sessionName) =>
    post<unknown>(`${chatSessionPath(name, sessionId)}/name`, {
      name: sessionName,
    }),
  chatNewSessionName: (name, sessionName) =>
    post<unknown>(`${ws(name)}/chat/name`, { name: sessionName }),
  chatTranscript: (name, sessionId, signal) =>
    get<ChatTranscriptResponse>(
      `${chatSessionPath(name, sessionId)}/transcript`,
      signal,
    ),
};

const screenWriteApi: ScreenWriteApi = {
  closeIssue: (name, target) =>
    post<IssueLifecycle | null>(
      `${ws(name)}/close-issue/${encodeURIComponent(target)}`,
    ),
  answerHold: (name, challengeId, holdId, req) =>
    post<HoldAnswerResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(challengeId)}/holds/${encodeURIComponent(holdId)}/answer`,
      req,
    ),
  answerOperation: (name, operationId, req) =>
    post<OperationAnswerUIResponse>(
      `${ws(name)}/operations/${encodeURIComponent(operationId)}/answer`,
      req,
    ),
  ingest: (name, req) =>
    post<IngestAcceptedResponse>(`${ws(name)}/ingest`, req),
  cycleStop: (name, side) =>
    post<CycleStopResponse>(
      `${ws(name)}/cycle/stop`,
      side === undefined ? undefined : ({ side } satisfies CycleStopRequest),
    ),
  settingsUpdate: (name, req) =>
    post<SettingsUpdateResponse>(`${ws(name)}/settings`, req),
  provisionalConfirm: (name, req) =>
    post<ProvisionalConfirmResponse>(
      `${ws(name)}/provisional-decisions/confirm`,
      req,
    ),
  provisionalCorrect: (name, id, req) =>
    post<ProvisionalDecisionResponse>(
      `${ws(name)}/provisional-decisions/${encodeURIComponent(id)}/correct`,
      req,
    ),
  goalAdd: (name, req) => post<GoalResponse>(`${ws(name)}/goals/add`, req),
  goalEdit: (name, id, req) =>
    post<GoalResponse>(`${ws(name)}/goals/${encodeURIComponent(id)}/edit`, req),
  flowCopy: (name, flow) =>
    post<FlowCopyResponse>(
      `${ws(name)}/flows/${encodeURIComponent(flow)}/copy`,
    ),
  flowSave: (name, flow, req) =>
    post<FlowSaveResponse>(
      `${ws(name)}/flows/${encodeURIComponent(flow)}/save`,
      req,
    ),
  goalWithdraw: (name, id, req) =>
    post<GoalResponse>(
      `${ws(name)}/goals/${encodeURIComponent(id)}/withdraw`,
      req,
    ),
};

const realApi: ApiClient = {
  ...readApi,
  ...approvalApi,
  ...cycleApi,
  ...chatApi,
  ...screenWriteApi,
};

// 呼び出し口は差し替えられる。開発時の mock モードだけが setApi でブラウザ内の偽の API を入れる。
let impl: ApiClient = realApi;
export function setApi(next: ApiClient): void {
  impl = next;
}
export function resetApi(): void {
  impl = realApi;
}

// 呼び出し側は常に `api.xxx` と書く。差し替えは呼び出しの時点で効く。
export const api: ApiClient = {
  workspaces: (s) => impl.workspaces(s),
  status: (n, s) => impl.status(n, s),
  statusIngestable: (n, o, s) => impl.statusIngestable(n, o, s),
  tree: (n, s) => impl.tree(n, s),
  challenges: (n, s) => impl.challenges(n, s),
  cycle: (n, s) => impl.cycle(n, s),
  challenge: (n, id, s) => impl.challenge(n, id, s),
  challengeSpec: (n, id, s) => impl.challengeSpec(n, id, s),
  runReport: (n, r, s) => impl.runReport(n, r, s),
  observedRuns: (n, c, g, s) => impl.observedRuns(n, c, g, s),
  runs: (n, since, s) => impl.runs(n, since, s),
  needsHuman: (s) => impl.needsHuman(s),
  questions: (s) => impl.questions(s),
  notices: (n, s) => impl.notices(n, s),
  goals: (n, st, s) => impl.goals(n, st, s),
  settings: (n, s) => impl.settings(n, s),
  priorities: (n, s) => impl.priorities(n, s),
  flows: (n, s) => impl.flows(n, s),
  flowDetail: (n, f, s) => impl.flowDetail(n, f, s),
  flowMetrics: (n, f, s) => impl.flowMetrics(n, f, s),
  beforeStartMetrics: (n, c, s) => impl.beforeStartMetrics(n, c, s),
  benchmarkSets: (n, s) => impl.benchmarkSets(n, s),
  benchmarkRuns: (n, s) => impl.benchmarkRuns(n, s),
  benchmarkResults: (n, q, s) => impl.benchmarkResults(n, q, s),
  approvalSummary: (n, id, s) => impl.approvalSummary(n, id, s),
  approve: (n, id, v, h, hold, p) => impl.approve(n, id, v, h, hold, p),
  reject: (n, id, v, r) => impl.reject(n, id, v, r),
  pass: (n, id, v, r) => impl.pass(n, id, v, r),
  saveSurvey: (n, id, a, r) => impl.saveSurvey(n, id, a, r),
  startCycle: (n) => impl.startCycle(n),
  setCycleScope: (n, selected, clear) => impl.setCycleScope(n, selected, clear),
  chat: (n, s) => impl.chat(n, s),
  chatRuntime: (n, s) => impl.chatRuntime(n, s),
  chatWaiting: (n, r) => impl.chatWaiting(n, r),
  chatSend: (n, r) => impl.chatSend(n, r),
  chatStop: (n) => impl.chatStop(n),
  chatCancelAddition: (n, a) => impl.chatCancelAddition(n, a),
  chatNew: (n) => impl.chatNew(n),
  chatCompact: (n, r) => impl.chatCompact(n, r),
  chatAnswer: (n, p, r) => impl.chatAnswer(n, p, r),
  chatSessions: (n, s) => impl.chatSessions(n, s),
  chatResume: (n, s) => impl.chatResume(n, s),
  chatSessionName: (n, s, v) => impl.chatSessionName(n, s, v),
  chatNewSessionName: (n, s) => impl.chatNewSessionName(n, s),
  chatTranscript: (n, id, s) => impl.chatTranscript(n, id, s),
  closeIssue: (n, t) => impl.closeIssue(n, t),
  answerHold: (n, c, h, r) => impl.answerHold(n, c, h, r),
  answerOperation: (n, o, r) => impl.answerOperation(n, o, r),
  ingest: (n, r) => impl.ingest(n, r),
  cycleStop: (n, s) => impl.cycleStop(n, s),
  settingsUpdate: (n, r) => impl.settingsUpdate(n, r),
  provisionalDecisionsAll: (n, o, s) => impl.provisionalDecisionsAll(n, o, s),
  provisionalConfirm: (n, r) => impl.provisionalConfirm(n, r),
  provisionalCorrect: (n, i, r) => impl.provisionalCorrect(n, i, r),
  goalAdd: (n, r) => impl.goalAdd(n, r),
  goalEdit: (n, i, r) => impl.goalEdit(n, i, r),
  goalWithdraw: (n, i, r) => impl.goalWithdraw(n, i, r),
  flowCopy: (n, f) => impl.flowCopy(n, f),
  flowSave: (n, f, r) => impl.flowSave(n, f, r),
};

export const eventsPath = "/api/v1/events";

// SSE の 1 通を読む。workspace_changed 以外は null。
export function parseChanged(data: string): WorkspaceChanged | null {
  try {
    const v = JSON.parse(data) as Partial<WorkspaceChanged> | null;
    if (
      v &&
      v.type === "workspace_changed" &&
      typeof v.workspace === "string"
    ) {
      return { type: v.type, workspace: v.workspace };
    }
  } catch {
    // keep-alive 以外の壊れた通知は無視する
  }
  return null;
}
