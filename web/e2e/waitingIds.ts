import { type Locator, expect } from "@playwright/test";
import type { ChallengeCard } from "../src/api/types.gen.ts";

// 実際の「あなた待ち」の行から課題を得る。スロット行はリンクを持たないため、
// 行に表示されたスロット ID と API の Card.slot_ids の結びだけを使う。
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
        id: el
          .querySelector("a")
          ?.getAttribute("href")
          ?.match(/\/challenges\/([^/]+)/)?.[1],
        slotId:
          el.getAttribute("data-kind") === "slot"
            ? el.querySelector(":scope > .waiting-content > b")?.textContent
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
