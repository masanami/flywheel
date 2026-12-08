import { type Page, expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// 画面の隅の知らせ（トースト）を、偽のデータ（mock モード。エージェント alpha）で確かめる。#1563

const push = (page: Page, notice: Record<string, unknown>) =>
  page.evaluate(
    (n) =>
      (
        window as unknown as {
          __mockPushNotice: (name: string, n: unknown) => void;
        }
      ).__mockPushNotice("alpha", n),
    notice,
  );

test("#1563: 開いた時点で既にあった知らせはトーストにならない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  await expect(
    page.getByRole("heading", { name: /^あなた待ち/ }),
  ).toBeVisible();
  await page.waitForTimeout(1000);
  await expect(page.getByTestId("toast")).toHaveCount(0);
});

test("#1563 条件③: 開いた後の知らせは出て、× で先に閉じられる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  await expect(
    page.getByRole("heading", { name: /^あなた待ち/ }),
  ).toBeVisible();
  await page.waitForTimeout(1000);
  await push(page, {
    kind: "cycle_ended",
    cycle_id: "Y-9",
    end_reason: "settled",
  });
  const toast = page.getByTestId("toast");
  await expect(toast).toHaveCount(1);
  await expect(toast).toContainText("サイクルが終わりました");
  await page.getByRole("button", { name: "閉じる" }).click();
  await expect(toast).toHaveCount(0);
});

test("#1563 条件③: 正常な知らせは数秒で消える", async ({ page }) => {
  await page.goto("/#/a/alpha/waiting");
  await expect(
    page.getByRole("heading", { name: /^あなた待ち/ }),
  ).toBeVisible();
  await page.waitForTimeout(1000);
  await push(page, {
    kind: "cycle_ended",
    cycle_id: "Y-10",
    end_reason: "settled",
  });
  await expect(page.getByTestId("toast")).toHaveCount(1);
  await expect(page.getByTestId("toast")).toHaveCount(0, { timeout: 12_000 });
});

test("#1563 条件②: 異常で終わったサイクルの知らせは自動では消えない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  await expect(
    page.getByRole("heading", { name: /^あなた待ち/ }),
  ).toBeVisible();
  await page.waitForTimeout(1000);
  await push(page, {
    kind: "cycle_ended",
    cycle_id: "Y-11",
    end_reason: "error",
  });
  const toast = page.getByTestId("toast");
  await expect(toast).toHaveCount(1);
  await expect(toast).toHaveAttribute("data-sticky", "true");
  await page.waitForTimeout(8000);
  await expect(toast).toHaveCount(1);
});

test("#1563 条件①: スーパーバイザーが上げた知らせはトーストに加えて、同じ課題の行が「あなた待ち」にある", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  const rows = page.getByTestId("waiting-rows");
  await expect(rows).toBeVisible();
  // 「あなた待ち」の先頭の行が指す課題を、上げられた知らせの課題にする。
  const rowLink = rows.getByRole("link").first();
  const href = await rowLink.getAttribute("href");
  const id = /challenges\/([^/]+)/.exec(href ?? "")?.[1];
  expect(id).toBeTruthy();
  await page.waitForTimeout(1000);
  await push(page, {
    kind: "supervisor_escalated",
    challenge_id: id,
    challenge_title: "上げられた課題",
  });
  const toast = page.getByTestId("toast");
  await expect(toast).toContainText("スーパーバイザーがあなたへ上げました");
  await expect(toast.getByRole("link")).toHaveAttribute(
    "href",
    new RegExp(`challenges/${id}`),
  );
  await expect(
    rows.locator(`a[href*="challenges/${id}"]`).first(),
  ).toBeVisible();
});

test("#1736: 幅 360px で、長い題名の知らせも画面の幅に収まり、ページ全体を横にスクロールさせない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/waiting");
  await expect(
    page.getByRole("heading", { name: /^あなた待ち/ }),
  ).toBeVisible();
  await page.waitForTimeout(1000);
  await push(page, {
    kind: "supervisor_escalated",
    challenge_id: "C-28",
    challenge_title: "区切りの無い長い題名".repeat(8) + "x".repeat(80),
  });
  const toast = page.getByTestId("toast");
  await expect(toast).toHaveCount(1);
  const box = await toast.boundingBox();
  expect(box).not.toBeNull();
  expect((box?.x ?? 0) + (box?.width ?? 0)).toBeLessThanOrEqual(360);
  await expectNoPageOverflow(page);
});
