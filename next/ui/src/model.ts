// サーバの記録の形。internal/domain と internal/view に合わせる。
export type Condition = { text: string; status: string; basis?: string };
export type DelegationT = {
  version: number;
  scope: string;
  exclusions: string;
  protected: string[] | null;
  tokenLimit: number;
  ask: boolean;
  method: string;
  at: number;
};
export type Request = {
  id: string;
  title: string;
  body: string;
  acceptance?: string; // 利用者と合意した受入条件
  status: string;
  priority: number;
  plan: boolean;
  planned: boolean;
  delegation: DelegationT | null;
  past?: DelegationT[];
  paused: boolean;
  conditions: Condition[] | null;
  assess: boolean;
  createdAt: number;
  adjusted?: { requestId: string; note: string }[]; // 計画のときに、並行する要求と調整したこと
};
// 残存リスクを受け入れて完了した記録。
export type Acceptance = {
  decision: string;
  revision: string;
  risks: { id: string; title: string; where: string; condition: string; impact: string; now?: string; reason: string; by: string; view?: string }[];
  by: string;
  note?: string;
  at: number;
};
export type Breach = { id: string; title: string; condition: string; remaining: string; reported: boolean; admitted: boolean; outcome: string; reason: string; by: string; revision: string; judge: string };
export type Issue = {
  id: string;
  requestId: string;
  title: string;
  body: string;
  acceptance: string;
  status: string;
  size: string;
  points: number;
  sizeBy: string;
  dependsOn: string[] | null;
  origin: string;
  runId?: string;
  revision: string;
  wait: string;
  waitKind?: string; // setup なら、設定を直すまで着手できない
  merged: boolean;
  version?: number; // 受入に合格した Latest の版
  stand?: { state: string; head: string; commit?: string; basis: string; by: string }; // 元の枝に反映済みかを確かめた結果
  restores?: string; // 元の振る舞いへ戻す対象の課題
  fixes?: string; // 直す対象の問題
  accepted?: Acceptance;
  breaches?: Breach[]; // 受入条件の違反の報告を残して完了した記録
  conflicts?: string[]; // 並行する要求との矛盾の判断
};
export type UsageT = {
  tokens: number | null;
  tokensUnknown: number;
  cost: number | null;
  costUnknown: number;
  calls: number;
};
// 必須の検証に加えて、SV が選んだ検証。
export type Probe = {
  id: string;
  kind: string;
  aim: string;
  why: string;
  normal: string;
  assumed: string;
  uncovered: string;
  impact: string;
  minutes: number;
  command: string[] | null;
};
export type EvidenceShort = { kind: string; verdict: string; revision: string; summary: string; current: boolean; probes?: { kind: string; aim: string }[] };
export type Run = {
  id: string;
  kind: string;
  requestId: string;
  issueId: string;
  candidateId?: string;
  messageId?: string;
  status: string;
  stage: string;
  method: string;
  methodVersion: string;
  methodReason: string;
  pick?: { method: string; version: string; reason: string; fallback?: boolean; basis: PickBasis[] | null; at: number }; // SV が選んだ記録
  base: string;
  revision: string;
  refs: { name: string; version: string }[] | null;
  suite: { command: string[]; cases: string[] | null; summary: string } | null;
  submissions: { round: number; revision: string; files: string[] | null; summary: string; at: number }[] | null;
  rework: number;
  summary: string;
  choices: { what: string; why: string; alternative: string }[] | null;
  unconfirmed: string[] | null;
  wait: string;
  waits?: { role?: string; kind: string; on?: string; text: string; retryAt?: number }[]; // 並行する担当ごとの待つ理由
  reason: string;
  startedAt: number;
  endedAt?: number;
  usage: UsageT;
  active: string[];
  evidence: EvidenceShort[];
  mock: boolean;
  flow?: string; // latest なら、Latest に統合してから受入を評価する
  criteria?: { id: string; text: string; must: boolean; how: string }[];
  concerns?: { id: string; title: string; detail?: string }[];
  weighed?: { id: string; title?: string; action: string; note: string; reason: string }[];
  integrated?: { version: number; round: number; revision: string };
};
// Latest の 1 つの版と、出荷までの状況。
export type LatestVersion = { n: number; revision: string; kind: string; issueId?: string; source: string; title: string; check: string; tookMs: number; files: number; lines: number; at: number };
export type Flaw = { id: string; finding: Finding; action: string; grave: boolean; since: number; seen: number; issueId?: string; fixId?: string; askId?: string; reason: string; status: string; note?: string; actual: boolean; at: number };
export type Latest = {
  on: boolean;
  head: LatestVersion | null;
  versions: LatestVersion[]; // 新しい順
  total: number;
  joining: string[];
  accept: string[];
  incoming: { revision: string; state: string; reason: string; files?: string[]; issueId?: string } | null;
  unsure: string[];
  review: { version: number; at: number; running: boolean; versions: number; files: number; lines: number };
  flaws: Flaw[];
  release: { checked: number; next: number; holds: { version: number; issueId?: string; flawId?: string; kind: string; text: string }[]; landed: number; wait: string; stale?: string };
  landings: { id: string; version: number; repo: string; branch: string; commit: string; message: string; status: string; reason?: string; at: number; endedAt?: number }[];
};
// 次の課題の候補。standing より後は、挙げる前に SV が確かめたこと。この確認が無かった頃の提案には無い。
export type Proposal = {
  title: string;
  body: string;
  acceptance: string;
  size: string;
  why: string;
  standing?: string;
  checked?: string;
  unconfirmed?: string;
  reason?: string;
  skip?: string;
  need?: string;
};
// 自動提案の様子。held は、休止か上限のためにまだ尋ねていない候補。
export type Proposals = {
  paused: boolean;
  limit: number;
  open: number;
  held: { requestId: string; title: string; why: string; need: string; revision: string; at: number; wait: string }[];
};
// ハーネスが知らせた契約枠。used が null なら未取得で、0% ではない。
export type Quota = {
  harness: string;
  status: string; // none|fresh|stale
  source?: string;
  how: string;
  windows: { name: string; minutes?: number; used: number | null; resetsAt: string | null; at: string; stale?: string }[];
};
export type Decision = {
  id: string;
  kind: string;
  requestId: string;
  issueId: string;
  runId?: string;
  question: string;
  why: string;
  recommend: string;
  reason: string;
  alternative: string;
  impact: string;
  options: { id: string; label: string; effect: string }[];
  proposal?: Proposal;
  origin?: string; // sv 自動提案、user 頼まれた提案。提案でない判断と後で直す候補には無い
  notifiedAt?: number; // ブラウザの通知を、いずれかの画面が受け持った時刻
  paths?: string[];
  revision: string;
  findingKey?: string; // レビューか追加検証の指摘から残した後続候補
  adopted?: string; // 採用して作った課題
  other?: string; // 条件が両立しない相手の要求（kind が conflict のとき）
  status: string; // open|answered|cancelled|kept（後続候補。答えなくても何も待たせない）
  answer: string;
  note: string;
  voidReason?: string;
  createdAt: number;
  endedAt?: number;
};
// 改善の相談で AI が示した変更案。before は、案を示したときの内容。
export type Change = { path: string; remove?: boolean; body: string; reason: string; before?: string; fresh?: boolean; status: string; decidedAt?: number };
export type EventT = { seq: number; kind: string; actor: string; requestId?: string; issueId?: string; text: string; at: number };
export type Message = {
  id: string;
  kind: string;
  targetId: string;
  role: string;
  text: string;
  draft?: Draft;
  ordered?: string; // 下書きから出した依頼の発言
  order?: Order; // 利用者が会話から出した依頼
  report?: Report; // 依頼の結果
  change?: Change;
  status: string;
  cause?: string;
  reason?: string;
  conversationId?: string;
  answer?: boolean; // 質問への答え
  carry?: boolean; // 会話を分ける前の相談を引き継いで始めた、最初の発言
  at: number;
};
export type Question = { key: string; text: string; options: { label: string; description: string }[]; multi: boolean };
export type Ask = { id: string; questions: Question[] };
export type Conversation = {
  id: string;
  kind: string;
  targetId: string;
  title: string;
  count: number;
  pending: boolean;
  past: boolean; // 会話を分ける前の相談。読み返すだけ
  at: number;
  harness: string;
  sessionId: string;
  launches: number;
  alive: boolean;
  lost: string;
  wait: string;
  waitKind?: string;
  waitOn?: string;
  ask: Ask | null;
};
// 依頼の内容。AI の下書きと、利用者が送る依頼の両方に使う。kind が無ければ開発。
export type Draft = {
  title: string;
  body: string;
  kind?: string; // develop|research|document
  acceptance?: string;
  reason?: string; // 文書化の、合意の理由
  place?: string; // 文書化で、残す場所。repo|knowledge
  unclear?: string[]; // AI の下書きで、まだ決まっていないこと
  unasked?: boolean; // 利用者が頼んでいないのに、AI が挙げた
};
export type Order = Draft & { from?: string; requestId?: string; issueId?: string; runId?: string; decisionId?: string };
export type Report = { order: string; status: string; basis?: string[]; unconfirmed?: string[]; file?: string; revision?: string };
// 登録せずに返った、登録の前に確かめること。
export type Confirm = { doubts: string[]; order: Draft; lacks?: boolean; drafts?: string[]; exclusions?: string };
export type Settings = {
  revision: number;
  mode: string;
  paused: boolean;
  method: string;
  branch: string;
  fullCheck: string;
  checkNetwork: boolean;
  allowUnconfined: boolean;
  refs: { name: string; path: string }[] | null;
  seen: number;
  seenAt?: number;
  autoProposals?: { paused: boolean; limit: number };
  integration?: string; // latest なら、これから始める課題を Latest に統合する
  lightCheck?: string;
  reflect?: { repo: string; branch: string; at: number }; // ローカルの枝への自動反映の許可
  chooseMethod?: boolean; // 指定の無い課題の開発方法を、SV が選ぶ
};
export type Candidate = {
  id: string;
  base: string;
  revision: string;
  issues: { id: string; title: string; revision: string }[];
  refs: { name: string; version: string }[] | null;
  runId: string;
  status: string;
  stale: string;
  published: boolean;
  version?: number; // 固定した Latest の版
  auto?: boolean;
  landWait?: string;
  createdAt: number;
};
export type MethodStats = {
  method: string;
  title: string;
  version: string;
  develop: string;
  review: string;
  mock: boolean;
  runs: number;
  done: number;
  accepted: number; // 完了のうち、残存リスクを受け入れたもの
  ended: number;
  firstPass: number;
  handsOff: number;
  rework: number;
  answers: number;
  failures: number;
  points: number;
  lead: number | null;
  waited: number | null;
  usage: UsageT;
};
// SV が開発方法を選んだ根拠。版ごとの実績とベンチマークの件数。tokens が null なら未計測。
export type PickBasis = { version: string; method: string; title: string; ended: number; done: number; firstPass: number; trials: number; passed: number; benches: number; rework: number; person: number; tokens: number | null; measured: number };
export type Version = { version: string; name: string; title: string; develop: string; review: string; mock: boolean };
// 題材の候補。why があれば、題材にできない理由。
export type Subject = { issueId: string; title: string; request: string; status: string; why: string; base: string; refs: { name: string; version: string }[]; tests: number; probes: number; guidance: string[]; allowed: string[]; endedAt: number; acceptance: string };
export type Spread = { n: number; mid: number; min: number; max: number };
export type Trial = {
  id: string;
  n: number;
  version: string;
  nth: number;
  outcome: string; // live|passed|failed|void|stopped|left
  stage: string;
  halt: string;
  reason: string;
  wait: string;
  rework: number;
  person: boolean;
  findings: number | null;
  harms: number;
  span: number | null;
  usage: UsageT;
  active: string[];
  exposed?: boolean; // 見せない場所の読み取りを制限できないまま動かした処理がある
  startedAt: number;
  endedAt: number;
};
export type TrialStats = {
  version: string;
  name: string;
  title: string;
  develop: Agent;
  review: Agent;
  planned: number;
  left: number;
  live: number;
  passed: number;
  failed: number;
  void: number;
  stopped: number;
  firstPass: number;
  rework: number;
  person: number;
  graded: number;
  findings: number;
  harms: number;
  span: Spread | null; // 測れた試行が無ければ null
  tokens: Spread | null;
  cost: Spread | null;
  usage: UsageT;
};
export type Bench = {
  id: string;
  title: string;
  status: string; // ready|running|stopped|done
  subject: {
    requestId: string;
    issueId: string;
    title: string;
    acceptance: string;
    base: string;
    refs: { name: string; version: string }[] | null;
    suite: { hash: string; cases: string[] | null };
    pick?: { probes?: Probe[] };
    guidance?: string[];
  };
  each: number;
  grader: Agent;
  tokenLimit: number;
  notes: string[];
  open?: { harness: string; why: string }[]; // 見せない場所の読み取りを制限できないハーネス
  accepted?: string[]; // そのうち、利用者が受け入れたもの
  reason?: string;
  wait?: string;
  createdAt: number;
  total: number;
  runs: Trial[];
  stats: TrialStats[];
  usage: UsageT; // 共通の評価も含む
  mock: boolean;
};
export type Home = {
  gained: number;
  total: number;
  headline: string;
  outlook: string;
  completed: string[];
  accepted: number;
  remaining: { size: string; points: number; todo: number; running: number; done: number }[];
  left: number;
  todo: number;
  running: number;
  done: number;
  provisional: number;
  added: number;
  working: string[];
  usage: UsageT;
  totalUsage: UsageT;
  first: boolean;
};
export type State = {
  requests: Request[];
  issues: Issue[];
  runs: Run[];
  activities: Run[];
  decisions: Decision[];
  events: EventT[];
  candidates: Candidate[];
  messages: Message[];
  conversations: Conversation[]; // 新しい順
  settings: Settings;
  home: Home;
  improve: MethodStats[];
  seq: number;
  workspace: { name: string; demo: boolean; repo: string; dir: string; confined: boolean };
  slots: { name: string; limit: number; holders: { by?: string; runId?: string; role?: string }[] | null }[]; // by は self|other|unknown
  limits: { harness: string; until: string; until_estimated?: boolean }[];
  unknown?: string[]; // 読めなかったもの: slots|limits|quotas
  proposals?: Proposals;
  quotas?: Quota[];
  benches?: Bench[]; // ベンチマーク。新しい順
  subjects?: Subject[];
  versions?: Version[];
  latest?: Latest;
};
export type Agent = { harness: string; model: string; effort: string; minutes: number };
export type Method = {
  version: string;
  name: string;
  title: string;
  purpose: string;
  develop: Agent;
  accept: Agent;
  review: Agent;
  advise: Agent;
  rework: number;
  verify?: string; // sv なら、追加検証を SV が選ぶ
  prompts: Record<string, string>;
};
export type Setup = {
  methods: Method[];
  problems: string[];
  harnesses: { name: string; ready: string; enforced: string[] | null; notEnforced: string[] | null }[];
  knowledge: string;
  fleet: string;
  confined: boolean;
};
export type Finding = {
  id?: string;
  title: string;
  where: string;
  condition?: string;
  impact?: string;
  basis?: string;
  acceptance?: string;
  touches?: string[];
  supposed?: string[]; // touches のうち、想定しただけで、起きると確かめていない害
  state?: string;
  now?: string;
  severity?: string; // severity と detail は、レビュー担当が重大判定をしていた頃の記録にだけある
  detail?: string;
};
export type RunDetail = {
  run: Run;
  attempts: {
    id: string;
    role: string;
    round: number;
    status: string;
    unsure: boolean;
    harness: string;
    model: string;
    modelActual: string;
    resumed: boolean;
    unconfined?: boolean;
    usage: { input: number; output: number; cacheRead: number; cacheWrite: number } | null;
    costUsd: number | null;
    error?: string;
    startedAt: number;
    endedAt?: number;
  }[];
  evidence: {
    id: string;
    kind: string;
    revision: string;
    verdict: string;
    summary: string;
    detail: string;
    probes?: Probe[]; // 選んだ追加検証か、動かした 1 件
    findings?: Finding[]; // この版に残る指摘
    checks?: { id: string; title?: string; state: string; basis: string }[]; // 前の版の指摘を確かめた結果
    calls?: { id: string; title: string; reason: string; remaining?: string; by: string; action?: string; touches?: string[]; outcome: string; why?: string }[]; // 指摘への対応の判断
    marks?: { id: string; text?: string; must: boolean; verdict: string; how: string; basis: string; unconfirmed: string; replacedBy?: string }[]; // 受入の基準ごとの評価
    suiteBad?: string;
    model?: string;
    unconfined?: boolean;
    at: number;
  }[];
  method: Method | null;
  diff: string;
  tests: { name: string; body: string }[];
  fetch: string;
};
export type Result = { ok: boolean; id?: string; requestId?: string; issueId?: string; conversationId?: string; already?: boolean; claimed?: string[]; runId?: string; decisionId?: string; confirm?: Confirm };
export type Send = (body: Record<string, unknown>) => Promise<Result | undefined>;
export type Target = { kind: string; id: string };
export type Consult = (t: Target, conversation?: string) => void; // conversation があれば、話題の最後の会話ではなく、その会話を開く
export type Ctx = { s: State; send: Send; busy: boolean; consult: Consult };

export class Denied extends Error {}

const KEY = "flywheel-key";
const store = (() => {
  try {
    return window.sessionStorage;
  } catch {
    return null; // 保存できない環境では、開いている間だけ覚える
  }
})();

// 使う接続の鍵。鍵はワークスペースごとに違う。URL の # にあれば受け取り、履歴に残らないように消す。
export function takeKey(now = "") {
  const h = location.hash.slice(1);
  if (!/^[A-Za-z0-9_-]{32,}$/.test(h)) return store?.getItem(KEY) || now;
  store?.setItem(KEY, h);
  history.replaceState(null, "", "#home");
  return h;
}

export async function call<T>(key: string, path: string, body?: unknown, tag?: string): Promise<{ value: T | null; tag: string }> {
  const headers: Record<string, string> = { Authorization: `Bearer ${key}` };
  if (body) headers["Content-Type"] = "application/json";
  if (tag) headers["If-None-Match"] = tag;
  const r = await fetch(path, { method: body ? "POST" : "GET", headers, body: body ? JSON.stringify(body) : undefined });
  if (r.status === 304) return { value: null, tag: tag || "" };
  const v = await r.json().catch(() => {
    if (r.ok) throw new Error("応答を最後まで受け取れませんでした"); // 受け付けられたかは、同じ鍵で送り直せば分かる
    return {};
  });
  if (r.status === 401) throw new Denied(v.error);
  if (!r.ok) throw new Error(v.error || `操作に失敗しました（${r.status}）`);
  return { value: v as T, tag: r.headers.get("ETag") || "" };
}
