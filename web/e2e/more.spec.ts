import { type Page, expect, test } from "@playwright/test";

// 「その他」の画面を、偽のデータ（mock モード。alpha・beta）で確かめる。元は cycle-all.spec.ts の形。

test.use({ viewport: { width: 360, height: 740 } });

async function noHorizontalScroll(page: Page) {
  const m = await page.evaluate(() => ({
    doc:
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
    body: document.body.scrollWidth - window.innerWidth,
    main: (() => {
      const el = document.querySelector(".shell-body");
      return el ? el.scrollWidth - el.clientWidth : 0;
    })(),
  }));
  expect(m.main).toBeLessThanOrEqual(0);
  expect(m.doc).toBeLessThanOrEqual(0);
  expect(m.body).toBeLessThanOrEqual(0);
}

test("その他: 冒頭の注記と、サイクルの状態・使った額・最後に終わった理由が出て、幅 360px で横にはみ出さない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/other");
  await expect(
    page.getByRole("heading", { name: "その他", exact: true }),
  ).toBeVisible();
  await expect(page.getByTestId("more-lead")).toContainText(
    "日常では使わない画面です。",
  );
  await expect(page.getByTestId("cycle-state")).toBeVisible();
  await expect(page.getByTestId("more-cycle-spent")).toContainText("USD");
  await expect(page.getByTestId("more-cycle-end-reason")).toBeVisible();
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
  await noHorizontalScroll(page);
});

test("その他: 走っているサイクルで「サイクルを止める」を押すと、止める指示を出した旨に変わる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/other");
  await page.getByRole("button", { name: "サイクルを止める" }).click();
  await expect(page.getByTestId("cycle-stop-requested")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "サイクルを止める" }),
  ).toHaveCount(0);
});

test("その他: 取り込める Issue を選んで取り込むと、課題へのリンクが出る。「読み直す」で一覧を読み直せる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/other");
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
  await expect(page.getByTestId("ingest-button")).toBeDisabled();
  await page
    .getByTestId("ingestable-list")
    .getByRole("checkbox")
    .first()
    .check();
  await page.getByTestId("ingest-button").click();
  await expect(page.getByTestId("ingest-done")).toBeVisible();
  await page.getByRole("button", { name: "読み直す" }).click();
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
});

test("その他: いまの画面への行き先から、フォローアップとサイクルの画面が開く", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/other");
  const nav = page.getByRole("navigation", { name: "ほかの画面" });
  await nav.getByRole("link", { name: "フォローアップ", exact: true }).click();
  await expect(page).toHaveURL(/#\/a\/alpha\/followups$/);
  await page.goto("/#/a/alpha/other");
  await nav.getByRole("link", { name: "サイクル", exact: true }).click();
  await expect(page).toHaveURL(/#\/a\/alpha\/cycle$/);
  await expect(
    page.getByRole("heading", { name: "サイクル", exact: true }),
  ).toBeVisible();
});
