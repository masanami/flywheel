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

test("その他: 冒頭の注記と、サイクルの状態の表の計画の側・実行の側・振り返りの側の行（状態・使った額・最後に終わった理由）と共有の費用の上限が出て、幅 360px で横にはみ出さない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/other");
  await expect(
    page.getByRole("heading", { name: "その他・手動の操作", exact: true }),
  ).toBeVisible();
  await expect(page.getByTestId("more-lead")).toContainText(
    "日常では使わない画面です。",
  );
  for (const [side, name] of [
    ["plan", "計画の側"],
    ["exec", "実行の側"],
    ["retro", "振り返りの側"],
  ]) {
    const row = page.getByTestId(`cycle-side-${side}`);
    await expect(row.getByRole("rowheader", { name })).toBeVisible();
    await expect(row.getByTestId("cycle-side-state")).toHaveText("実行中");
    await expect(row.getByTestId("cycle-side-spent")).toContainText("USD");
    await expect(row.getByTestId("cycle-side-end-reason")).toBeVisible();
  }
  await expect(page.getByTestId("cycle-shared-budget")).toContainText(
    "/ 300 USD",
  );
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
  await noHorizontalScroll(page);
});

test("その他: 「計画の側を止める」を押すと、計画の側だけが止める指示を出した旨に変わり、実行の側の止めるボタンは残る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/other");
  const plan = page.getByTestId("cycle-side-plan");
  const exec = page.getByTestId("cycle-side-exec");
  await plan.getByRole("button", { name: "計画の側を止める" }).click();
  await expect(plan.getByTestId("cycle-stop-requested")).toBeVisible();
  await expect(
    plan.getByRole("button", { name: "計画の側を止める" }),
  ).toHaveCount(0);
  await expect(
    exec.getByRole("button", { name: "実行の側を止める" }),
  ).toBeVisible();
  await exec.getByRole("button", { name: "実行の側を止める" }).click();
  await expect(exec.getByTestId("cycle-stop-requested")).toBeVisible();
  await noHorizontalScroll(page);
});

test("その他: 「振り返りの側を止める」を押すと、振り返りの側だけが止める指示を出した旨に変わり、ほかの側の止めるボタンは残る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/other");
  const retro = page.getByTestId("cycle-side-retro");
  await retro.getByRole("button", { name: "振り返りの側を止める" }).click();
  await expect(retro.getByTestId("cycle-stop-requested")).toBeVisible();
  for (const [side, name] of [
    ["plan", "計画の側を止める"],
    ["exec", "実行の側を止める"],
  ]) {
    await expect(
      page.getByTestId(`cycle-side-${side}`).getByRole("button", { name }),
    ).toBeVisible();
  }
  await noHorizontalScroll(page);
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
  await expect(page.getByTestId("ingest-button")).toContainText(
    "選んだ 1 件を取り込んで、計画まで進める",
  );
  await page.getByTestId("ingest-button").click();
  await expect(page.getByTestId("ingest-done")).toBeVisible();
  await noHorizontalScroll(page);
  await page.getByRole("button", { name: "読み直す" }).click();
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
});

test("その他: ほかの画面の行き先から「すべて」が開く", async ({ page }) => {
  await page.goto("/#/a/alpha/other");
  await expect(
    page.getByRole("heading", { level: 2, name: "その他・手動の操作" }),
  ).toBeVisible();
  const nav = page.getByRole("navigation", { name: "ほかの画面" });
  await nav.getByRole("link", { name: "すべて", exact: true }).click();
  await expect(page).toHaveURL(/#\/all$/);
});
