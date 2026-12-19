import { type Page, expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// 計画の承認の部品（課題の詳細の頭）を、偽のデータ（mock モード。alpha の C-3・C-4 は計画の承認待ち）で確かめる。#811

async function openPlan(page: Page, id: string) {
  await page.goto(`/#/a/alpha/challenges/${id}`);
  const panel = page.getByTestId("plan-panel");
  await expect(panel).toBeVisible();
  return panel;
}

test("AC-427 #811: 偽のデータで「承認」を押すと、承認した旨とサイクルを始めた旨が出る", async ({
  page,
}) => {
  const panel = await openPlan(page, "C-3");
  await panel.getByTestId("plan-panel-approve").click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "の計画を承認しました。実装を始めます。",
  );
});

test("AC-a2c301d4・AC-51f8e944: 判断の箱には下書きづくりで答えた問い・タスク・費用の上限の行が出ず（詳細ページの節で読む）、幅 360px でも横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  const panel = await openPlan(page, "C-4");
  await expect(panel.getByTestId("plan-panel-question-count")).toBeVisible();
  for (const t of [
    "plan-panel-spec-answers",
    "plan-panel-tasks",
    "plan-panel-budget",
    "plan-panel-topics",
  ])
    await expect(panel.getByTestId(t)).toHaveCount(0);
  await expect(page.getByText("計画を開いて確かめる")).toHaveCount(0);
  await expectNoPageOverflow(page);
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
