// 任せた判断（SV の仮決め。GET …/provisional-decisions?all=true と、認める・直す口）の偽の応答。alpha だけが持つ。
// 本物の口（internal/server/provisional.go・core の provisional*.go）と同じ規則: 見せた組が違えば 409 conflict で 1 件も変えない・
// 直しは課題の状態で計画の作り直し／新しい課題／記録だけに分かれ、確かめ済みと対応待ちは 409 invalid_transition・空の文は 400。
// 固定の ID は PD-901 以降（ほかの偽のデータでは使わない）。

import type { ApiClient } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { ProvisionalDecisionWithStatus } from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";
import { STATUS_LABEL } from "./store.ts";

const row = (
  id: string,
  p: Partial<ProvisionalDecisionWithStatus>,
): ProvisionalDecisionWithStatus => ({
  alternatives: [],
  basis: [],
  by_recommendation: false,
  challenge_id: "C-8",
  challenge_status: "done",
  challenge_title: "書き出しの期間を指定する",
  confirmed_at: null,
  confirmed_method: null,
  confirmed_quote: null,
  confirmed_route: null,
  confirmed_session: null,
  correction_challenge_id: null,
  correction_effect: null,
  correction_text: null,
  decision: "",
  id,
  kind: "answer",
  question_index: 0,
  questions: [],
  reason: "",
  recorded_at: "2026-12-10T01:00:00.000Z",
  review_class: "review",
  status: "pending",
  summary: "",
  supervisor_action_id: 1,
  task_id: null,
  ...p,
});

const seed = (): ProvisionalDecisionWithStatus[] => [
  row("PD-901", {
    summary: "書き出しの期間は、直近 90 日までに絞ることにした",
    reason: "全期間を書き出すと、巨大な表で画面が固まるため。",
    alternatives: ["期間を無制限にする", "直近 30 日までに絞る"],
    questions: ["書き出しの期間に上限を置くか"],
    decision: "直近 90 日までに絞る。それより前は別の操作で書き出す。",
    basis: [{ locator: "§2", path: "docs/features/export.md" }],
  }),
  row("PD-902", {
    summary: "完了の条件の書き方を直して、計画へ進めた",
    recorded_at: "2026-12-10T02:00:00.000Z",
    kind: "proceed",
    question_index: null,
    questions: ["下書きの条件のまま進めてよいか"],
    decision: "いまの下書きのまま計画へ進めた。",
  }),
  row("PD-903", {
    summary: "落ちた検査を直して回し直した",
    recorded_at: "2026-12-10T03:00:00.000Z",
    review_class: "record_only",
    questions: ["検査が落ちた。直すか回し直すか"],
    decision: "直して回し直した。",
    reason: "原因は一時的な通信の失敗だった。",
  }),
  row("PD-904", {
    challenge_id: "C-4",
    challenge_status: "awaiting_human",
    challenge_title: "予約の取り消しを足す",
    summary: "取り消しの期限を前日の 24 時までにした",
    recorded_at: "2026-12-11T01:00:00.000Z",
    reason: "当日の取り消しは席の再販売に間に合わないため。",
    alternatives: ["当日の朝まで"],
    questions: ["取り消しの期限をいつにするか"],
    decision: "前日の 24 時まで。",
  }),
  row("PD-905", {
    challenge_id: "C-3",
    challenge_status: "awaiting_plan_approval",
    challenge_title: "予約の一覧を日付順にする",
    summary: "並び順の既定を日付の昇順にした",
    recorded_at: "2026-12-12T01:00:00.000Z",
    questions: ["並び順の既定は何か"],
    decision: "日付の昇順。",
  }),
  row("PD-906", {
    challenge_id: "C-6",
    challenge_status: "in_progress",
    challenge_title: "予約の通知を足す",
    summary: "計画の第 2 版を承認した",
    recorded_at: "2026-12-12T02:00:00.000Z",
    kind: "approve_plan",
    review_class: "record_only",
    question_index: null,
    decision: "計画の版 2 を承認した。",
  }),
  // 完了確認待ちの C-7（あなた待ちの行・課題の詳細）に見せる分。見てほしいもの 2 件と記録だけのもの 1 件。
  row("PD-907", {
    challenge_id: "C-7",
    challenge_status: "awaiting_completion_approval",
    challenge_title: "料金表の計算を直す",
    summary: "端数は請求書と同じく切り捨てにした",
    recorded_at: "2026-12-13T01:00:00.000Z",
    reason: "請求書の計算と同じ規則にそろえるため。",
    alternatives: ["四捨五入にする"],
    questions: ["料金表の端数をどう丸めるか"],
    decision: "切り捨てにする。",
    basis: [{ locator: "§3", path: "docs/billing.md" }],
  }),
  row("PD-908", {
    challenge_id: "C-7",
    challenge_status: "awaiting_completion_approval",
    challenge_title: "料金表の計算を直す",
    summary: "税込の表示だけを直し、税抜は触らないことにした",
    recorded_at: "2026-12-13T02:00:00.000Z",
    questions: ["税抜の表示も直すか"],
    decision: "税込の表示だけを直す。",
  }),
  row("PD-909", {
    challenge_id: "C-7",
    challenge_status: "awaiting_completion_approval",
    challenge_title: "料金表の計算を直す",
    summary: "落ちた検査を回し直した",
    recorded_at: "2026-12-13T03:00:00.000Z",
    review_class: "record_only",
    questions: ["検査が落ちた。回し直すか"],
    decision: "回し直した。",
    reason: "一時的な通信の失敗だった。",
  }),
];

let ALPHA: ProvisionalDecisionWithStatus[] = seed();
let nextChallenge = 9001;

/** 偽のサーバの状態を最初に戻す（試験用）。 */
export function resetDecisionsMock(): void {
  ALPHA = seed();
  nextChallenge = 9001;
}

/** alpha の未確認の見てほしいものの件数（status の provisional_pending）。 */
export function pendingReviewCount(name: string): number {
  return name === "alpha"
    ? ALPHA.filter((d) => d.status === "pending" && d.review_class === "review")
        .length
    : 0;
}

/** 課題の未確認の見てほしいものの ID（承認の要約の provisional_ids。alpha だけが持つ）。 */
export function pendingReviewIds(cid: string): string[] {
  return pendingReview(cid).map((d) => d.id);
}

/** 人の完了の承認で、課題の見てほしいものを認めたことにする（偽の承認の口が呼ぶ）。 */
export function confirmPendingReview(cid: string): void {
  const at = new Date().toISOString();
  for (const d of pendingReview(cid)) {
    d.status = "confirmed";
    d.confirmed_at = at;
    d.confirmed_route = "ui";
    d.confirmed_method = "none";
  }
}

const pendingReview = (cid: string) =>
  ALPHA.filter(
    (d) =>
      d.challenge_id === cid &&
      d.status === "pending" &&
      d.review_class === "review",
  );

export function decisionsMock(
  ctx: MockContext,
): Pick<
  ApiClient,
  "provisionalDecisionsAll" | "provisionalConfirm" | "provisionalCorrect"
> {
  const list = (name: string) => (name === "alpha" ? ALPHA : []);
  return {
    async provisionalDecisionsAll(name, opts) {
      await ctx.wait();
      ctx.wsOf(name);
      const cid = opts?.challengeId;
      if (cid !== undefined && !/^C-[1-9][0-9]*$/.test(cid))
        throw new ApiError("not_found", "見つからない", 404);
      return {
        provisional_decisions: list(name)
          .filter((d) => cid === undefined || d.challenge_id === cid)
          .map((d) => ({ ...d })),
      };
    },
    async provisionalConfirm(name, req) {
      await ctx.wait();
      ctx.wsOf(name);
      if (req.provisional_ids.length === 0)
        throw new ApiError("validation_failed", "組が空", 400);
      const now = pendingReview(req.challenge_id);
      const shown = new Set(req.provisional_ids);
      if (now.length !== shown.size || !now.every((d) => shown.has(d.id)))
        throw new ApiError(
          "conflict",
          `${req.challenge_id} の未確認の見てほしいものが、見せた後に変わりました（何も変えていません）`,
          409,
        );
      const at = new Date().toISOString();
      for (const d of now) {
        d.status = "confirmed";
        d.confirmed_at = at;
        d.confirmed_route = "ui";
        d.confirmed_method = "none";
      }
      return { provisional_decisions: now.map((d) => ({ ...d })) };
    },
    async provisionalCorrect(name, id, req) {
      await ctx.wait();
      ctx.wsOf(name);
      if (req.text.trim() === "")
        throw new ApiError("validation_failed", "直しの文が空", 400);
      const d = list(name).find((x) => x.id === id);
      if (!d) throw new ApiError("not_found", "見つからない", 404);
      if (d.status !== "pending")
        throw new ApiError(
          "invalid_transition",
          `${id} はすでに確かめ済みです`,
          409,
        );
      if (d.challenge_status === "awaiting_human")
        throw new ApiError(
          "invalid_transition",
          `${d.challenge_id} は対応待ちです。先に保留へ答えてください（${id} は直していません）`,
          409,
        );
      d.status = "corrected";
      d.correction_text = req.text;
      d.confirmed_at = new Date().toISOString();
      d.confirmed_route = "ui";
      d.confirmed_method = "none";
      if (d.challenge_status === "withdrawn") d.correction_effect = "none";
      else if (d.challenge_status === "done") {
        d.correction_effect = "new_challenge";
        d.correction_challenge_id = `C-${nextChallenge++}`;
      } else {
        d.correction_effect = "replan";
        // 課題は分類済へ戻る（計画の作り直し）。
        for (const x of ALPHA)
          if (x.challenge_id === d.challenge_id)
            x.challenge_status = "classified";
      }
      return { provisional_decision: { ...d } };
    },
  };
}
