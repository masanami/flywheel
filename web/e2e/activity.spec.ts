import { expect, test } from "@playwright/test";

// 「いま実際に動いているか」の表示を、偽のデータ（mock モード）で確かめる。#1481
// alpha の請求データの夜間集計は、4 番目のタスクだけ AI が動いている。C-11 の「入力を受ける」は着手済みだが再開待ち。

const box = (page: import("@playwright/test").Page, title: string) =>
  page.getByTestId("task-box").filter({ hasText: title });

test("#1481: 着手済みで再開待ちのタスクと、AI が動いているタスクを、文言で区別できる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/old/challenges");
  const live = box(page, "手順 4 を進める");
  await expect(live.getByTestId("task-box-activity")).toContainText(
    "AI 稼働中",
  );
  await expect(live.getByTestId("task-box-activity")).toHaveAttribute(
    "data-activity",
    "ai_working",
  );
  await expect(live).toContainText(/最終確認 \d\d:\d\d/);
  const idle = box(page, "入力を受ける").first();
  await expect(idle.getByTestId("task-box-activity")).toContainText("再開待ち");
  await expect(idle.getByTestId("task-box-activity")).not.toContainText(
    "稼働中",
  );
  // 進捗の区分は、どちらも「着手済み」のまま
  await expect(live).toContainText("着手済み");
  await expect(idle).toContainText("着手済み");
});

test("#1481: 動きのある表示を無効にしても、文言で状態を区別できる", async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/#/a/alpha/old/challenges");
  const dot = box(page, "手順 4 を進める").locator(".activity-dot");
  await expect(dot).toBeVisible();
  expect(await dot.evaluate((el) => getComputedStyle(el).animationName)).toBe(
    "none",
  );
  await expect(
    box(page, "手順 4 を進める").getByTestId("task-box-activity"),
  ).toContainText("AI 稼働中");
});
