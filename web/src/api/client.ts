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

// 読み取りは GET（SSE は EventSource）。書き込みは下の post だけで、呼ぶのは計画の承認・フローの複製・完了確認・「サイクルを回す」・対話の欄・画面のボタン（選ぶだけの回答・取り込み・サイクルを止める）の POST に限る。
async function get<T>(path: string): Promise<T> {
  const res = await fetch(path, {
    method: "GET",
    headers: { Accept: "application/json" },
  });
  if (!res.ok) {
    throw await failure(res, `GET ${path}`);
  }
  return (await res.json()) as T;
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
  workspaces(): Promise<WorkspaceList>;
  status(name: string): Promise<StatusResponse>;
  // 取り込めるもの（上流の読み取り）を含む状況。手動の取り込みの節を出す画面だけが呼ぶ。
  // サーバは上流の Issue の一覧を短時間保持する。refresh なら保持を使わずに読み直させる（「読み直す」）。
  statusIngestable(
    name: string,
    opts?: { refresh?: boolean },
  ): Promise<StatusResponse>;
  // 課題のツリー（表示の区分・タスクの進み・費用は core の値）。
  tree(name: string): Promise<TreeResponse>;
  challenges(name: string): Promise<ListCardResponse>;
  // サイクルの様子（`flywheel cycle status --json` と同じ形）。
  cycle(name: string): Promise<CycleStatus>;
  challenge(name: string, id: string): Promise<ShowCardResponse>;
  // 課題の仕様の文書の本文。読む場所は core が決める（送るのは課題の ID だけ）。
  challengeSpec(name: string, id: string): Promise<ChallengeSpecResponse>;
  runReport(name: string, runId: string): Promise<RunReportResponse>;
  // 束ねた状態確認の中身（課題の詳細の observation_groups の 1 要素を開く）。
  observedRuns(
    name: string,
    challengeId: string,
    group: RunObservationGroup,
  ): Promise<RunsResponse>;
  // since（RFC3339）より後に始まった実行の記録。
  runs(name: string, since: string): Promise<RunsResponse>;
  needsHuman(): Promise<NeedsHumanResponse>;
  questions(): Promise<QuestionsResponse>;
  // 起きたことの知らせ（新しい順に、直近の 20 件まで）。
  notices(name: string): Promise<NoticesResponse>;
  // 任せた判断（SV の仮決め）の一覧（?all=true。記録だけのものと確かめた済みを含む全部で、区分 review_class・状態 status で見分ける）。
  // challengeId を渡すとその課題の分だけ（課題の状態に関わらず。無ければ空の配列）。「任せた判断」の画面は challengeId なしで 1 回読む。
  provisionalDecisionsAll(
    name: string,
    opts?: { challengeId?: string },
  ): Promise<ProvisionalDecisionsAllResponse>;
  // 目標の一覧（表示だけ。status 省略は active。active・withdrawn・all）。
  goals(name: string, status?: string): Promise<GoalListResponse>;
  // いま効いている設定（表示だけ。書く口は無い）。
  settings(name: string): Promise<SettingsResponse>;
  // ポジションのファイルの優先度の節（表示だけ。読めない・節が無いときも成功で、state で返る）。
  priorities(name: string): Promise<PrioritiesResponse>;
  // フローの一覧（読み取りだけ。ワークスペースのフローとシステムのフロー。欄の振り分けに要る用途・対象の AI・主の AI を含む）。
  flows(name: string): Promise<FlowListResponse>;
  // フロー 1 つの詳細（読み取りだけ。ステップ・行き先・上限・検査の結果。名前が無ければ not_found）。flow はフローの内部の名前。
  flowDetail(name: string, flow: string): Promise<FlowDetailResponse>;
  // フローの実績（読み取りだけ。版ごとの数値とステップの表）。filter は省略でき、省略は全期間・絞り込みなし。
  // since・until は YYYY-MM-DD、repo・flow は繰り返せて、どれかに一致するもの。空の値は送らない（サーバーが 400 にする）。
  flowMetrics(
    name: string,
    filter?: FlowMetricsFilter,
  ): Promise<FlowMetricsResponse>;
  // 「着手まで」の前と後の比べ（読み取りだけ）。change は一覧にある変更の日付（YYYY-MM-DD）。省けばいちばん新しい変更。
  beforeStartMetrics(
    name: string,
    change?: string,
  ): Promise<BeforeStartMetricsResponse>;
  // ベンチマーク（読み取りだけ）。題材の組・進み具合（作った順）・成績。成績の set は default か full、run は実行の識別（題材ごとの結果も返す）、flow は内部の名前（その行だけ）。
  benchmarkSets(name: string): Promise<BenchmarkSetListResponse>;
  benchmarkRuns(name: string): Promise<BenchmarkStatusResponse>;
  benchmarkResults(
    name: string,
    query?: BenchmarkResultsQuery,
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
  approvalSummary(name: string, id: string): Promise<ApprovalSummaryResponse>;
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
  chat(name: string): Promise<ChatResponse>;
  chatRuntime(name: string): Promise<ChatRuntimeInfo>;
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
  chatSessions(name: string): Promise<ChatSessionsResponse>;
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
  workspaces: () => get<WorkspaceList>("/api/v1/workspaces"),
  status: (name) => get<StatusResponse>(`${ws(name)}/status`),
  statusIngestable: (name, opts) =>
    get<StatusResponse>(
      `${ws(name)}/status?ingestable=true${opts?.refresh ? "&refresh=true" : ""}`,
    ),
  tree: (name) => get<TreeResponse>(`${ws(name)}/tree`),
  challenges: (name) => get<ListCardResponse>(`${ws(name)}/challenges`),
  cycle: (name) => get<CycleStatus>(`${ws(name)}/cycle`),
  challenge: (name, id) =>
    get<ShowCardResponse>(`${ws(name)}/challenges/${encodeURIComponent(id)}`),
  challengeSpec: (name, id) =>
    get<ChallengeSpecResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}/spec`,
    ),
  runReport: (name, runId) =>
    get<RunReportResponse>(
      `${ws(name)}/runs/${encodeURIComponent(runId)}/report`,
    ),
  observedRuns: (name, challengeId, g) => {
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
    return get<RunsResponse>(`${ws(name)}/runs?${q.toString()}`);
  },
  runs: (name, since) =>
    get<RunsResponse>(`${ws(name)}/runs?since=${encodeURIComponent(since)}`),
  needsHuman: () => get<NeedsHumanResponse>("/api/v1/needs-human"),
  questions: () => get<QuestionsResponse>("/api/v1/questions"),
  notices: (name) => get<NoticesResponse>(`${ws(name)}/notices`),
  provisionalDecisionsAll: (name, opts) =>
    get<ProvisionalDecisionsAllResponse>(
      `${ws(name)}/provisional-decisions?all=true${
        opts?.challengeId === undefined
          ? ""
          : `&challenge_id=${encodeURIComponent(opts.challengeId)}`
      }`,
    ),
  goals: (name, status) =>
    get<GoalListResponse>(
      `${ws(name)}/goals${status === undefined ? "" : `?status=${encodeURIComponent(status)}`}`,
    ),
  settings: (name) => get<SettingsResponse>(`${ws(name)}/settings`),
  priorities: (name) => get<PrioritiesResponse>(`${ws(name)}/priorities`),
  flows: (name) => get<FlowListResponse>(`${ws(name)}/flows`),
  flowDetail: (name, flow) =>
    get<FlowDetailResponse>(`${ws(name)}/flows/${encodeURIComponent(flow)}`),
  flowMetrics: (name, filter) =>
    get<FlowMetricsResponse>(
      `${ws(name)}/flow-metrics${flowMetricsQuery(filter)}`,
    ),
  beforeStartMetrics: (name, change) =>
    get<BeforeStartMetricsResponse>(
      `${ws(name)}/before-start-metrics${
        change === undefined ? "" : `?change=${encodeURIComponent(change)}`
      }`,
    ),
  benchmarkSets: (name) =>
    get<BenchmarkSetListResponse>(`${ws(name)}/benchmark/sets`),
  benchmarkRuns: (name) =>
    get<BenchmarkStatusResponse>(`${ws(name)}/benchmark/runs`),
  benchmarkResults: (name, q) =>
    get<BenchmarkResultsResponse>(
      `${ws(name)}/benchmark/results${benchmarkResultsQuery(q)}`,
    ),
};

const approvalApi: ApprovalApi = {
  approvalSummary: (name, id) =>
    get<ApprovalSummaryResponse>(
      `${ws(name)}/challenges/${encodeURIComponent(id)}/approval`,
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
  chat: (name) => get<ChatResponse>(`${ws(name)}/chat`),
  chatRuntime: (name) => get<ChatRuntimeInfo>(`${ws(name)}/chat/runtime`),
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
  chatSessions: (name) =>
    get<ChatSessionsResponse>(`${ws(name)}/chat/sessions`),
  chatResume: (name, sessionId) =>
    post<unknown>(`${chatSessionPath(name, sessionId)}/resume`),
  chatSessionName: (name, sessionId, sessionName) =>
    post<unknown>(`${chatSessionPath(name, sessionId)}/name`, {
      name: sessionName,
    }),
  chatNewSessionName: (name, sessionName) =>
    post<unknown>(`${ws(name)}/chat/name`, { name: sessionName }),
  chatTranscript: (name, sessionId) =>
    get<ChatTranscriptResponse>(
      `${chatSessionPath(name, sessionId)}/transcript`,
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
  workspaces: () => impl.workspaces(),
  status: (n) => impl.status(n),
  statusIngestable: (n, o) => impl.statusIngestable(n, o),
  tree: (n) => impl.tree(n),
  challenges: (n) => impl.challenges(n),
  cycle: (n) => impl.cycle(n),
  challenge: (n, id) => impl.challenge(n, id),
  challengeSpec: (n, id) => impl.challengeSpec(n, id),
  runReport: (n, r) => impl.runReport(n, r),
  observedRuns: (n, c, g) => impl.observedRuns(n, c, g),
  runs: (n, since) => impl.runs(n, since),
  needsHuman: () => impl.needsHuman(),
  questions: () => impl.questions(),
  notices: (n) => impl.notices(n),
  goals: (n, s) => impl.goals(n, s),
  settings: (n) => impl.settings(n),
  priorities: (n) => impl.priorities(n),
  flows: (n) => impl.flows(n),
  flowDetail: (n, f) => impl.flowDetail(n, f),
  flowMetrics: (n, f) => impl.flowMetrics(n, f),
  beforeStartMetrics: (n, c) => impl.beforeStartMetrics(n, c),
  benchmarkSets: (n) => impl.benchmarkSets(n),
  benchmarkRuns: (n) => impl.benchmarkRuns(n),
  benchmarkResults: (n, q) => impl.benchmarkResults(n, q),
  approvalSummary: (n, id) => impl.approvalSummary(n, id),
  approve: (n, id, v, h, hold, p) => impl.approve(n, id, v, h, hold, p),
  reject: (n, id, v, r) => impl.reject(n, id, v, r),
  pass: (n, id, v, r) => impl.pass(n, id, v, r),
  saveSurvey: (n, id, a, r) => impl.saveSurvey(n, id, a, r),
  startCycle: (n) => impl.startCycle(n),
  setCycleScope: (n, selected, clear) => impl.setCycleScope(n, selected, clear),
  chat: (n) => impl.chat(n),
  chatRuntime: (n) => impl.chatRuntime(n),
  chatWaiting: (n, r) => impl.chatWaiting(n, r),
  chatSend: (n, r) => impl.chatSend(n, r),
  chatStop: (n) => impl.chatStop(n),
  chatCancelAddition: (n, a) => impl.chatCancelAddition(n, a),
  chatNew: (n) => impl.chatNew(n),
  chatCompact: (n, r) => impl.chatCompact(n, r),
  chatAnswer: (n, p, r) => impl.chatAnswer(n, p, r),
  chatSessions: (n) => impl.chatSessions(n),
  chatResume: (n, s) => impl.chatResume(n, s),
  chatSessionName: (n, s, v) => impl.chatSessionName(n, s, v),
  chatNewSessionName: (n, s) => impl.chatNewSessionName(n, s),
  chatTranscript: (n, s) => impl.chatTranscript(n, s),
  closeIssue: (n, t) => impl.closeIssue(n, t),
  answerHold: (n, c, h, r) => impl.answerHold(n, c, h, r),
  ingest: (n, r) => impl.ingest(n, r),
  cycleStop: (n, s) => impl.cycleStop(n, s),
  settingsUpdate: (n, r) => impl.settingsUpdate(n, r),
  provisionalDecisionsAll: (n, o) => impl.provisionalDecisionsAll(n, o),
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
