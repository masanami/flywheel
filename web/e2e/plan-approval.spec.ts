import { type Page, expect, test } from "@playwright/test";

// 計画の承認の部品（課題の詳細の頭）を、偽のデータ（mock モード。alpha の C-3・C-4 は計画の承認待ち）で確かめる。#811

const pageOverflows = (page: Page) =>
  page.evaluate(
    () =>
      document.documentElement.scrollWidth >
      document.documentElement.clientWidth,
  );

async function openPlan(page: Page, id: string) {
  await page.goto(`/#/a/alpha/challenges/${id}`);
  await page.getByTestId("detail-plan-panel-toggle").click();
  const panel = page.getByTestId("plan-panel");
  await expect(panel).toBeVisible();
  return panel;
}

test("AC-427 #811: 偽のデータで「承認」を押すと、承認した旨とサイクルを始めた旨が出る", async ({
  page,
}) => {
  const panel = await openPlan(page, "C-3");
  await panel.getByTestId("plan-panel-approve").click();
  await expect(page.getByText(/承認しました。/)).toBeVisible();
  await expect(page.getByText("サイクルを始めました。")).toBeVisible();
});

test("AC-328・AC-329・AC-331・AC-333・AC-433 #1383: 計画の部品の答えの一覧に、問い・答え・答えた者・根拠の場所・添え書きの文が出る。幅 360px でも横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  const panel = await openPlan(page, "C-4");
  const items = panel
    .getByTestId("plan-panel-spec-answers")
    .getByRole("listitem");
  await expect(items).toHaveCount(2);
  await expect(items.nth(0)).toContainText("権限の表は、どこに置きますか");
  await expect(items.nth(0)).toContainText("いまの設定の読み込みに足す");
  await expect(items.nth(0)).toContainText("答えた者: スーパーバイザー");
  await expect(items.nth(0)).toContainText("docs/architecture.md（設定の節）");
  await expect(items.nth(1)).toContainText("断るときの文は、短くしてほしい");
  await page.getByRole("button", { name: "仕様の文書を開く" }).first().click();
  await expect(
    page.getByRole("heading", { name: "権限チェックの仕様" }),
  ).toBeVisible();
  expect(await pageOverflows(page)).toBe(false);
});

test("AC-309・AC-314・AC-312 #1383: 課題の詳細は、仕様の文書の場所を持つ課題で「仕様の文書を開く」を 1 つ出し、場所も記録も無い課題では出さない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-4");
  await expect(page.getByTestId("detail-title")).toBeVisible();
  await expect(page.getByTestId("spec-open")).toHaveCount(1);
  await page.goto("/#/a/alpha/challenges/C-3");
  await expect(page.getByTestId("detail-title")).toHaveText(
    "通知メールの再送制御",
  );
  await expect(page.getByTestId("spec-open")).toHaveCount(0);
});
