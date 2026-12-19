import { expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// 古い画面にしか無かった項目が、新しい画面にあることを偽のデータ（`?mock=moved`）で確かめる（#1582）。

test.beforeEach(async ({ page }) => {
  // 待ち始めた時刻と停滞中の判定を固定する。
  await page.clock.setFixedTime(new Date("2026-10-12T09:00:00Z"));
});

test("#1582: あなた待ちに、停滞中の印・まだ承認できない操作・CI の完了待ち・クローズに失敗した Issue が出る", async ({
  page,
}) => {
  await page.goto("/?mock=moved#/a/alpha/waiting");
  await expect(page.getByTestId("stalled-mark").first()).toHaveText("停滞中");
  const blocked = page.getByTestId("blocked-operations");
  await expect(blocked).toContainText("承認できない操作");
  await expect(blocked).toContainText("完了確認の後に承認できます。");
  await expect(page.getByRole("region", { name: /AI が対応中/ })).toContainText(
    "CI の完了待ち",
  );
  await expect(
    page.getByRole("button", { name: "クローズを再試行" }),
  ).toBeVisible();
});

test("#1582・AC-a2c301d4: あなた待ちの行で計画を開くと、見込み・上限の理由・作成先・タスクとフロー・下書きづくりの答えは出ず、1 行の文と決めてほしいことだけが出る（それらは詳細ページで読む）", async ({
  page,
}) => {
  await page.goto("/?mock=moved#/a/alpha/waiting");
  const row = page
    .getByTestId("waiting-rows")
    .locator('[data-kind="plan_approval"][data-challenge-id="C-3"]');
  await row.locator(".waiting-head").click();
  const panel = row.getByTestId("plan-panel");
  await expect(panel.getByTestId("plan-panel-scale-line")).toContainText(
    "上限",
  );
  await expect(panel.getByTestId("plan-panel-start-line")).toHaveCount(0);
  await expect(panel.getByTestId("plan-panel-topics")).toBeVisible();
  for (const t of [
    "plan-panel-tasks",
    "plan-task-flows",
    "plan-panel-spec-answers",
    "plan-panel-estimate",
    "plan-panel-limit-reason",
    "plan-panel-issue-repo",
  ])
    await expect(panel.getByTestId(t)).toHaveCount(0);
  await expect(panel).not.toContainText("上限の理由");
});

test("#1582: 古い完了の承認の URL から開いた課題の詳細に、取り込みの可否・後から入ったコミット・コンフリクトの解消が出る", async ({
  page,
}) => {
  await page.goto("/?mock=moved#/a/alpha/challenges/C-7/approve-completion");
  const part = page
    .getByTestId("detail-judgment")
    .getByTestId("completion-approval");
  await expect(part.getByTestId("approval-mergeability")).toContainText(
    "競合はありません",
  );
  await expect(part.getByTestId("release-merge-in").first()).toContainText(
    "検証の後にコミットが 1 件足されました",
  );
  await expect(part.getByTestId("conflict-fixes")).toContainText(
    "billing/total.go",
  );
  await expect(
    part.getByRole("button", { name: "承認", exact: true }),
  ).toBeVisible();
});

test("#1066: 幅 360px で、空白の無い極端に長いファイル名・成果物の URL があっても、完了確認の部品を開いた課題の詳細は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/?mock=moved#/a/alpha/challenges/C-7");
  const part = page.getByTestId("completion-approval");
  await expect(part.getByTestId("conflict-fixes")).toContainText(
    "conflict_resolution_target_file_name_that_never_fits.go",
  );
  await expect(part.getByTestId("direct-completion")).toContainText(
    "result.json",
  );
  await expectNoPageOverflow(page);
});
