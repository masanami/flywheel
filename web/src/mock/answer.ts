// 画面のボタンで選ぶだけの回答（POST …/challenges/{id}/holds/{hold}/answer）の偽の応答。
// 本物の core の断り方（400・403・404・409）を同じ順で写す（照合の値が空 400 → 無い 404 → 閉じている 409 → 照合の値が違う 409 → 選択肢なし 403 → 識別が無い 400 → ボタンで選べない 403）。照合の値は、保留が持つ値をそのまま使う。

import type { ApiClient } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { MockContext } from "./context.ts";

export function answerMock(
  ctx: MockContext,
): Pick<ApiClient, "answerHold" | "answerOperation"> {
  return {
    // 上げる途中の問いへの回答（POST …/operations/{id}/answer）。本物の core の断り方を写す
    // （問いが無い 404 → 答え済み 400 → 問いの番号の食い違い 409 → 知らない選択肢 400 → 必須の文が空 400）。
    async answerOperation(name, operationId, req) {
      await ctx.wait();
      const m = ctx
        .wsOf(name)
        .items.find((i) =>
          i.operationQuestions.some((q) => q.operation_id === operationId),
        );
      const q = m?.operationQuestions.find(
        (x) => x.operation_id === operationId && x.closed_at === null,
      );
      if (m === undefined || q === undefined) {
        throw new ApiError("not_found", "答えられる問いがありません", 404);
      }
      if (q.answer !== null) {
        // 本物の口の本文（core の英語の文が、そのまま message に入る）。
        throw new ApiError(
          "validation_failed",
          `core: validation failed: the question of ${operationId} is already answered (${q.answer.option})`,
          400,
        );
      }
      if (req.question_id !== q.id) {
        throw new ApiError("conflict", "問いが変わりました", 409);
      }
      const opt = q.options.find((o) => o.id === req.option);
      if (opt === undefined) {
        throw new ApiError("validation_failed", "その選択肢はありません", 400);
      }
      const text = req.text ?? "";
      if (opt.id === "retry" && text.trim() === "") {
        throw new ApiError("validation_failed", "回答の文が要ります", 400);
      }
      q.answer = {
        answered_at: new Date().toISOString(),
        answered_by: "owner",
        channel: "ui",
        option: opt.id,
        relay_quote: null,
        relay_session: null,
        text,
        verification: "none",
      };
      return {
        question: { ...q },
        release: { challenge_id: m.c.id, started: true },
      };
    },
    async answerHold(name, challengeId, holdId, req) {
      await ctx.wait();
      if (req.check === "") {
        throw new ApiError("validation_failed", "照合の値が要ります", 400);
      }
      const m = ctx.itemOf(name, challengeId);
      const h = m.holds.find((x) => x.hold_id === holdId);
      if (h === undefined) {
        throw new ApiError("not_found", "その保留はありません", 404);
      }
      if (h.answer !== null || h.closed_at !== null) {
        throw new ApiError("conflict", "この保留はもう閉じています", 409);
      }
      if ((h.check ?? "") !== req.check) {
        throw new ApiError("conflict", "問いか選択肢が変わりました", 409);
      }
      if (h.options.length === 0) {
        throw new ApiError(
          "verification_rejected",
          "選択肢の無い問いは対話で答えます",
          403,
        );
      }
      const opt = h.options.find((o) => o.id === req.option);
      if (opt === undefined) {
        throw new ApiError("validation_failed", "その選択肢はありません", 400);
      }
      if (opt.button !== true) {
        throw new ApiError(
          "verification_rejected",
          "この選択肢は対話で伝えます",
          403,
        );
      }
      // 問いごとの答え（下書きの問いの保留の answer だけ）。本物の core と同じに、空・無い番号・重複・文の答えは 400。
      let changed: string | null = null;
      if (req.items !== undefined) {
        const qs = m.specDraft?.questions ?? [];
        if (
          m.specDraft?.hold_id !== h.hold_id ||
          opt.id !== "answer" ||
          req.items.length === 0
        )
          throw new ApiError(
            "validation_failed",
            "問いごとの答えは受けません",
            400,
          );
        const seen = new Set<number>();
        for (const it of req.items) {
          const q = qs[it.question - 1];
          if (
            q === undefined ||
            seen.has(it.question) ||
            typeof it.choice !== "number" ||
            it.choice < 1 ||
            it.choice > q.options.length
          )
            throw new ApiError(
              "validation_failed",
              "問いごとの答えが合いません",
              400,
            );
          seen.add(it.question);
        }
        const diff = qs
          .map((q, i) => ({
            n: i + 1,
            c:
              req.items?.find((it) => it.question === i + 1)?.choice ??
              q.recommended,
            r: q.recommended,
          }))
          .filter((x) => x.c !== x.r)
          .map((x) => `Q${x.n}`);
        if (diff.length > 0) changed = diff.join("・");
      }
      const now = new Date().toISOString();
      h.answer =
        changed === null
          ? opt.label
          : `問いに答えた（推奨と違う答え: ${changed}）`;
      h.answer_option = opt.id;
      h.answered_at = now;
      h.answered_by = "owner";
      h.answered_channel = "ui";
      h.answered_verification = "none";
      h.closed_at = now;
      const rest = m.holds.filter(
        (x) => x.answer === null && x.closed_at === null,
      ).length;
      // 知らせの語は、説明を持つ問いでは選んだ選択肢の表示名（サーバーと同じ決まり）。記録する答えは元の値のまま。
      const shown =
        changed !== null
          ? `おすすめと違う答え（${changed}）`
          : h.explanation?.options.find((o) => o.id === opt.id)?.label ||
            opt.label;
      return {
        cycle: { started: true, reason: "" },
        hold: { ...h },
        notice: {
          done: `「${m.c.title}」の問いに「${shown}」で答えました。`,
          needs_start: "",
          next:
            rest > 0
              ? `この課題には、答えていない問いがあと ${rest} 件あります。`
              : "答えを踏まえて、続きを進めます。",
          warnings: [],
        },
      };
    },
  };
}
