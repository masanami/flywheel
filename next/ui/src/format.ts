import type { UsageT } from "./model.ts";

export const count = (n: number) => n.toLocaleString("ja-JP");
export const time = (ms?: number) =>
  ms ? new Date(ms).toLocaleString("ja-JP", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" }) : "";

export function span(ms: number | null): string {
  if (ms === null) return "未計測";
  // 計測できた短い時間（整数ミリ秒）を、ゼロと同じ「0.0秒」に丸めない。
  if (Number.isInteger(ms) && ms > 0 && ms < 50) return "0.1秒未満";
  const s = ms / 1000;
  if (s < 60) return `${s < 10 ? s.toFixed(1) : Math.round(s)}秒`;
  const m = Math.round(s / 60);
  return m < 60 ? `${m}分` : `${Math.floor(m / 60)}時間${m % 60 ? `${m % 60}分` : ""}`;
}

// 未計測・ゼロ・微小な額を、同じ表示にしない。
export function money(v: number | null): string {
  if (v === null) return "未計測";
  if (v === 0) return "$0";
  return v < 0.01 ? "$0.01未満" : `$${v.toFixed(2)}`;
}

export function measured(u: UsageT, what: "tokens" | "cost"): { text: string; note: string } {
  const v = u[what];
  const missing = what === "tokens" ? u.tokensUnknown : u.costUnknown;
  if (!u.calls) return { text: "—", note: "AI の処理なし" };
  const text = what === "cost" ? money(v) : v === null ? "未計測" : count(v);
  const exact = what === "cost" && v !== null && v > 0 && v < 0.01 ? `$${v.toPrecision(2)}　` : "";
  return { text: v !== null && missing ? `${text}＋` : text, note: exact + (missing ? `${u.calls} 回中 ${missing} 回は未計測` : `${u.calls} 回の合計`) };
}

const windowNames: Record<string, string> = { five_hour: "5 時間の枠", seven_day: "7 日の枠", seven_day_opus: "7 日の枠（Opus）", seven_day_sonnet: "7 日の枠（Sonnet）" };
export function windowName(name: string, minutes?: number): string {
  if (windowNames[name]) return windowNames[name];
  if (!minutes) return name;
  return minutes % 1440 === 0 ? `${minutes / 1440} 日の枠` : minutes % 60 === 0 ? `${minutes / 60} 時間の枠` : `${minutes} 分の枠`;
}
// 契約枠の利用率。知らされていない値を 0% と示さない。
export const used = (v: number | null) => (v === null ? "利用率は未取得" : v > 0 && v < 1 ? "1%未満" : `${Math.round(v)}%`);

export const rate = (n: number, of: number) => (of ? `${Math.round((n / of) * 100)}%` : "—");
export const short = (v: string) => v.slice(0, 8);

const labels: Record<string, string> = {
  considering: "検討中",
  adopted: "採用",
  achieved: "達成",
  declined: "見送り",
  todo: "未着手",
  running: "実行中",
  done: "完了",
  withdrawn: "取り下げ",
  waiting: "待機中",
  paused: "停止中",
  failed: "失敗",
  superseded: "方法を変更",
  cancelled: "取消",
  live: "実行中",
  ok: "完了",
  open: "未回答",
  answered: "回答済み",
  pass: "合格",
  fail: "不合格",
  unknown: "未確認",
  met: "確認済み",
  unmet: "未達",
  found: "指摘あり",
  kept: "後続候補",
  judge: "指摘への判断",
  now: "今回直す",
  later: "後で直す",
  none: "対応しない",
  ask: "あなたの判断が必要",
  resolved: "解消を確認",
  remains: "残っている",
  acceptance: "受入条件を満たさない",
  permission: "権限の逸脱",
  secret: "情報の混入",
  loss: "データの消失",
  checking: "検査中",
  passed: "検査に合格",
  prepare: "準備",
  work: "開発と受入テスト作成",
  rework: "修正",
  verify: "受入テスト",
  review: "独立レビュー",
  develop: "開発",
  accept: "受入テスト作成",
  advise: "整理・相談",
  before: "変更前の受入テスト",
  after: "提出版の受入テスト",
  full: "フル検査",
  pick: "追加検証の選択",
  kit: "追加検証の作成",
  probe: "追加検証",
  chosen: "追加検証を選択",
  plain: "追加検証なし",
  property: "性質テスト",
  model: "モデル検査",
  plan: "課題への整理",
  assess: "要求との照合",
  propose: "次の課題の提案",
  reconsider: "提案の確かめ直し",
  retrospect: "振り返り",
  choose: "開発方法の選択",
  grade: "共通の評価",
  trial: "ベンチマークの試行",
  consult: "相談",
  research: "調査",
  document: "業務知識への記録",
  ordered: "依頼",
  release: "出荷候補の検査",
  S: "小",
  light: "軽量検査",
  integrate: "Latest へ統合",
  evaluate: "受入評価",
  inspect: "受入基準の再確認",
  weigh: "基準の点検への判断",
  sort: "指摘の扱いの判断",
  upstream: "元の枝の取り込み",
  improve: "改善候補",
  fix: "修正課題",
  suite: "固定した受入テスト",
  test: "既存のテスト",
  screen: "実際の操作",
  read: "コードか文書の確認",
};
export const label = (k: string) => labels[k] || k;

// 実行枠の名前。AI の枠は、Flywheel が同時に動かす AI の処理の数で、AI の内部の人数や契約枠の利用率ではない。
const slots: Record<string, string> = { ai: "AI同時実行枠", chat: "チャット枠", check: "テスト枠", heavy: "フル検査枠" };
export const slotName = (k: string) => slots[k] || k;
export const slotUnit = (k: string) => (k === "ai" ? "AI枠" : slotName(k)); // 件数や待ちに添える短い名前

// 指摘への判断は合否ではないので、結果を言葉で示す。
const judged: Record<string, string> = { pass: "今回直す指摘なし", fail: "今回直す指摘あり", unknown: "決めきれない指摘あり" };
// 追加検証を動かせなかったことを、合格と見分けられる言葉で示す。
const probed: Record<string, string> = { fail: "不合格（性質の破れか検査自体の失敗かは、出力で確かめる）", unknown: "実施できていない" };
export const verdict = (kind: string, v: string): string | undefined => (kind === "judge" ? judged[v] : kind === "probe" ? probed[v] : undefined);

// 任せた仕事が、どこまで進み、どこには書き込まないか。自動反映を許可した枝だけは例外として示す。
export const reach = (s: { settings: { integration?: string; reflect?: { branch: string } } }) =>
  `${s.settings.integration === "latest" ? "任せると、実装から Latest への統合、独立した受入評価まで進めます。" : "任せると、実装・受入テスト・別モデルのレビューまで進めます。"}${limits(s)}`;
export const limits = (s: { settings: { reflect?: { branch: string } } }) =>
  s.settings.reflect ? `出荷の検証に合格した版は、あなたが許可した枝 ${s.settings.reflect.branch} にだけ反映します。push や公開は行いません。` : "元のリポジトリへの反映や公開は行いません。";

const events: Record<string, string> = {
  "request.recorded": "記録しました",
  "request.delegated": "任せました",
  "request.scope_changed": "任せる範囲を変えました",
  "request.achieved": "要求を達成しました",
  "request.declined": "見送りました",
  "request.paused": "停止しました",
  "request.resumed": "再開しました",
  "request.priority_changed": "優先度を変えました",
  "workspace.paused": "全体を停止しました",
  "workspace.resumed": "全体を再開しました",
  "issue.created": "課題を作りました",
  "issue.done": "課題が完了しました",
  "issue.risk_accepted": "残存リスクを受け入れました",
  "issue.withdrawn": "課題を取り下げました",
  "issue.merged": "元の枝に入りました",
  "issue.dependency_removed": "先行課題を外しました",
  "run.started": "着手しました",
  "run.submitted": "提出しました",
  "run.tests_fixed": "受入テストを固定しました",
  "run.probes_fixed": "追加検証を固定しました",
  "run.stopped": "処理が止まりました",
  "run.rework": "差し戻しました",
  "finding.kept": "後で直す候補に残しました",
  "decision.asked": "判断を求めています",
  "decision.answered": "回答しました",
  "consult.asked": "相談しました",
  "research.asked": "調査を依頼しました",
  "research.done": "調査が終わりました",
  "document.asked": "業務知識への記録を依頼しました",
  "document.done": "業務知識に残しました",
  "proposal.held": "提案を保留しました",
  "proposal.dropped": "確かめ直して、提案をやめました",
  "proposals.paused": "自動提案を休止しました",
  "proposals.resumed": "自動提案を再開しました",
  "proposals.limit_changed": "自動提案の上限を変えました",
  "latest.started": "Latest を用意しました",
  "latest.integrated": "Latest に統合しました",
  "run.criteria": "受入の基準を決めました",
  "run.weighed": "基準の懸念の扱いを決めました",
  "run.conflict": "Latest と競合しました",
  "run.clash": "競合の見込みを知らせました",
  "review.started": "独立レビューを始めました",
  "review.done": "独立レビューを終えました",
  "flaw.dismissed": "問題を不問にしました",
  "issue.stand": "反映済みかを確かめました",
  "issue.unsure": "反映済みか決められません",
  "issue.restore": "元の振る舞いに戻す課題を加えました",
  "issue.restoring": "元の振る舞いに戻しています",
  "incoming.conflict": "元の枝の変更が競合しています",
  "incoming.failed": "元の枝の変更が検査に合格しません",
  "incoming.unsure": "元の枝の履歴を確かめられません",
  "incoming.cleared": "元の枝の内容を合わせると決めました",
  "incoming.retry": "元の枝の取り込みをやり直します",
  "landing.done": "ローカルの枝に反映しました",
  "landing.held": "枝への反映を待っています",
  "landing.dropped": "枝への反映をやめました",
  "settings.reflect": "自動反映の許可を変えました",
  "settings.changed": "設定を変えました",
  "candidate.created": "出荷候補を作りました",
  "candidate.passed": "出荷候補が合格しました",
  "candidate.failed": "出荷候補が不合格でした",
  "method.changed": "開発方法を変えました",
  "choose.started": "開発方法を選んでいます",
  "bench.created": "ベンチマークを作りました",
  "bench.started": "ベンチマークを始めました",
  "bench.exposed": "読み取りを制限できないまま進めることを受け入れました",
  "bench.stopped": "ベンチマークを止めました",
  "bench.done": "ベンチマークが終わりました",
  "change.adopted": "変更案を採用しました",
  "change.declined": "変更案を見送りました",
};
export const eventLabel = (k: string) => events[k] || "";
