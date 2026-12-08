import { type Locator, expect } from "@playwright/test";
import type { ChallengeCard } from "../src/api/types.gen.ts";

// 実際の「あなた待ち」の行から課題を得る。行の課題は行の data-challenge-id（閉じた行は題名をリンクにしない。#1770）。
// スロット行は課題を持たないため、行に表示されたスロット ID と API の Card.slot_ids の結びだけを使う。
// 課題に結び付かないスロットは ids が空になる。
export async function waitingRowsWithIds(
  list: Locator,
  cards: readonly ChallengeCard[],
) {
  const rows = await list
    .locator(":scope > li.waiting-row")
    .evaluateAll((els) =>
      els.map((el) => ({
        kind: el.getAttribute("data-kind"),
        id: el.getAttribute("data-challenge-id") ?? undefined,
        slotId:
          el.getAttribute("data-kind") === "slot"
            ? el.querySelector(":scope > .waiting-head .waiting-title")
                ?.textContent
            : undefined,
      })),
    );
  return rows.map(({ kind, id, slotId }) => {
    if (kind === "slot") {
      expect(slotId).toMatch(/^SL-\d+$/);
      return {
        kind,
        slotId,
        ids: cards
          .filter((c) => c.card.slot_ids.includes(slotId as string))
          .map((c) => c.id),
      };
    }
    expect(id, `課題へのリンクが無い待ち行: ${kind}`).toBeDefined();
    return { kind, ids: [id as string] };
  });
}

// あなた待ちの行を開く（#1770: 行そのもの＝見出しを押す）。開いたままの行は押さない（押すと閉じる）。
export async function openWaitingRow(row: Locator) {
  const head = row.locator(":scope > .waiting-head");
  if ((await head.getAttribute("aria-expanded")) !== "true") await head.click();
}
