import { type Page, expect, test } from "@playwright/test";

// 「すべて」の画面と、「その他」の画面のサイクルの対象の絞り込みを、偽のデータ（mock モード。alpha・beta・読めない gamma）で確かめる。#806

test.use({ viewport: { width: 360, height: 740 } });

// ページ全体が横にスクロールしない（文書の幅が表示の幅を超えない）。
async function noHorizontalScroll(page: Page) {
  const m = await page.evaluate(() => ({
    doc: document.documentElement.scrollWidth,
    docClient: document.documentElement.clientWidth,
    body: document.body.scrollWidth,
    inner: window.innerWidth,
    // 本文の欄の中で横にあふれていないか（本文が自前で横スクロールを持つ形で隠さない）
    main: (() => {
      const el = document.querySelector(".shell-body");
      return el ? el.scrollWidth - el.clientWidth : 0;
    })(),
  }));
  expect(m.main).toBeLessThanOrEqual(0);
  expect(m.doc).toBeLessThanOrEqual(m.docClient);
  expect(m.body).toBeLessThanOrEqual(m.inner);
}

test("AC-438 #806: 幅 360px で、「すべて」の画面は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.goto("/#/all");
  await expect(
    page.getByRole("heading", { name: "すべてのエージェント" }),
  ).toBeVisible();
  await expect(page.getByTestId("all-agent-row")).toHaveCount(3);
  await expect(page.getByTestId("all-agent-unreadable")).toHaveText(
    "読めません: ストアが見つかりません",
  );
  await noHorizontalScroll(page);
});

// 以下は幅を既定に戻し、「すべて」の画面の中身を偽のデータで確かめる。

test.describe("中身（既定の幅）", () => {
  test.use({ viewport: { width: 1280, height: 800 } });

  test("AC-382〜387 #806: 「すべて」に見出し・名前つきの待っているもの・エージェントの区分・読めない理由が出て、名前から「あなた待ち」へ移れる", async ({
    page,
  }) => {
    await page.goto("/#/all");
    await expect(
      page.getByRole("heading", { name: "すべてのエージェント" }),
    ).toBeVisible();
    const waiting = page.getByTestId("all-waiting-row");
    await expect(waiting.first()).toBeVisible();
    const hrefs = await waiting
      .locator("a")
      .evaluateAll((as) => as.map((a) => a.getAttribute("href")));
    expect(hrefs.length).toBeGreaterThan(0);
    for (const h of hrefs) expect(h).toMatch(/^#\/a\/[^/]+\//);
    const rows = page.getByTestId("all-agent-row");
    await expect(rows).toHaveCount(3);
    await expect(rows.nth(0).getByTestId("all-agent-cycle")).toContainText(
      "サイクル:",
    );
    await expect(rows.nth(0).getByTestId("all-agent-waiting")).toContainText(
      "あなたを待っている",
    );
    await expect(page.getByTestId("all-agent-unreadable")).toHaveText(
      "読めません: ストアが見つかりません",
    );
    await rows.nth(1).getByRole("link", { name: "beta" }).click();
    await expect(page).toHaveURL(/#\/a\/beta\/waiting$/);
    await expect(
      page.getByRole("heading", { name: /^あなた待ち/ }),
    ).toBeVisible();
  });
});

test("#1472: 対象の保存・開始・終了後の維持・解除（狭い画面）", async ({
  page,
}) => {
  await page.goto("/#/a/beta/other");
  await expect(page.getByTestId("cycle-scope-state")).toHaveText(
    "すべての課題",
  );
  await page.getByText("対象を選択・変更・解除", { exact: true }).click();
  await page.getByRole("checkbox", { name: /C-1 レポート/ }).check();
  await page.getByRole("checkbox", { name: /C-2 デプロイ/ }).check();
  await page.getByRole("button", { name: "絞り込みを保存" }).click();
  await expect(page.getByTestId("cycle-scope-state")).toHaveText(
    "絞り込み中：2件",
  );
  const execState = page
    .getByTestId("cycle-side-exec")
    .getByTestId("cycle-side-state");
  await expect(execState).toContainText("走っていない");
  await page.getByRole("button", { name: "サイクルを回す" }).click();
  await expect(execState).toContainText("実行中");
  await expect(
    page.getByText(
      "変更は次のラウンドから適用されます。既存の実行は取り消しません。",
    ),
  ).toBeVisible();
  await page.getByRole("button", { name: "実行の側を止める" }).click();
  await expect(execState).toContainText("走っていない");
  await expect(page.getByTestId("cycle-scope-state")).toHaveText(
    "絞り込み中：2件",
  );
  await noHorizontalScroll(page);
  await page.getByRole("button", { name: "絞り込みを解除" }).click();
  await expect(page.getByTestId("cycle-scope-state")).toHaveText(
    "すべての課題",
  );
});

test("#1472: 実行中の対象変更と範囲外依存の表示", async ({ page }) => {
  await page.goto("/#/a/alpha/other");
  const execState = page
    .getByTestId("cycle-side-exec")
    .getByTestId("cycle-side-state");
  await expect(execState).toContainText("実行中");
  await page.getByText("対象を選択・変更・解除", { exact: true }).click();
  await page.getByRole("checkbox", { name: /C-18 旧テーブル/ }).check();
  await page.getByRole("checkbox", { name: /C-23 エラーページ/ }).check();
  await page.getByRole("button", { name: "絞り込みを保存" }).click();
  await expect(page.getByTestId("cycle-scope-state")).toHaveText(
    "絞り込み中：2件",
  );
  await expect(
    page.getByText(/C-18 は範囲外の依存先 C-6 .*の完了・main マージ待ち/),
  ).toBeVisible();
  await expect(
    page.getByText(/変更は次のラウンドから適用されます/),
  ).toBeVisible();
  await page.getByRole("checkbox", { name: /C-18 旧テーブル/ }).uncheck();
  await page.getByRole("button", { name: "絞り込みを保存" }).click();
  await expect(page.getByTestId("cycle-scope-state")).toHaveText(
    "絞り込み中：1件",
  );
  await expect(page.getByText(/C-18 は範囲外の依存先/)).toHaveCount(0);
  await expect(execState).toContainText("実行中");
  await noHorizontalScroll(page);
});
