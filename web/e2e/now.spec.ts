import { expect, test } from "@playwright/test";

// 「いま進められること」を、偽のデータ（mock モード。エージェント alpha）で確かめる。#805

test("AC-429 #805: 幅 360px で、「いま進められること」の画面は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/old/now");
  await expect(
    page.getByRole("heading", { name: "いま進められること" }),
  ).toBeVisible();
  // 取り込めるものが読めてから測る（長いコマンドの行が出た状態）
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
  await expect(page.getByTestId("waiting-list")).toBeVisible();
  const overflow = await page.evaluate(() => ({
    doc:
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
    body: document.body.scrollWidth - document.body.clientWidth,
  }));
  expect(overflow.doc).toBeLessThanOrEqual(0);
  expect(overflow.body).toBeLessThanOrEqual(0);
});

test("#805: 偽のデータで、取り込めるものと待っているものと「サイクルを回す」が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/old/now");
  await expect(page.getByTestId("ingestable-list")).toContainText(
    "取り込める例",
  );
  await expect(page.getByTestId("waiting-list")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "サイクルを回す" }),
  ).toBeVisible();
});

test("AC-157 #805: 偽のデータで「読み直す」を押すと「読んでいます」を経て、取り込めるものが再び出る", async ({
  page,
}) => {
  // 偽の API はブラウザの中にあり通信が出ないので、要求の回数は Vitest（AC-156・AC-157）で確かめ、
  // ここでは押した後も画面が読み直しを終えて元の一覧に戻ることを確かめる。
  await page.goto("/#/a/alpha/old/now");
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
  await page.getByRole("button", { name: "読み直す" }).click();
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
  await expect(page.getByTestId("ingest-button")).toBeDisabled();
});

test("AC-125 #805 #1582: 偽のデータで、計画の承認の行のリンクを押すと課題の詳細へ移る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/old/now");
  const row = page.locator('[data-kind="plan_approval"]').first();
  await expect(row).toBeVisible();
  await row.getByRole("link").click();
  await expect(page).toHaveURL(/#\/a\/alpha\/challenges\/[^/]+$/);
  await expect(page.getByTestId("detail-plan-panel-toggle")).toBeVisible();
});

test("AC-144 #805: 偽のデータで、承認の種類の印は data-kind-group=approval を持ち、回答の印は持たない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/old/now");
  const plan = page.locator('[data-kind="plan_approval"] .now-kind').first();
  await expect(plan).toHaveAttribute("data-kind-group", "approval");
  const answer = page.locator('[data-kind="answer"] .now-kind').first();
  await expect(answer).toBeVisible();
  await expect(answer).not.toHaveAttribute("data-kind-group", /.*/);
});

test("AC-109・AC-110・AC-114 #1184: 偽のデータで、チェックを付けると取り込みのボタンが押せて、取り込むと課題のリンクが出る（幅 360px で横にはみ出さない）", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/old/now");
  await expect(page.getByTestId("ingestable-list")).toBeVisible();
  await expect(page.getByTestId("ingest-button")).toBeDisabled();
  await page
    .getByTestId("ingestable-list")
    .getByRole("checkbox")
    .first()
    .check();
  await expect(page.getByTestId("ingest-button")).toBeEnabled();
  await expect(page.getByTestId("ingest-button")).toContainText(
    "選んだ 1 件を取り込んで、計画まで進める",
  );
  await page.getByTestId("ingest-button").click();
  await expect(page.getByTestId("ingest-done")).toBeVisible();
  const overflow = await page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  expect(overflow).toBeLessThanOrEqual(0);
});

test("#1484: 偽のデータで、「いま進められること」は判断が必要・対応が進行中・確認用の通知の 3 区分に分かれる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/old/now");
  await expect(
    page.getByRole("heading", { name: /あなたの判断が必要/ }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "対応が進行中" }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "確認用の通知" }),
  ).toBeVisible();
});

test("#1484: 偽のデータで、更新日時だけの変化は「取り込み元が更新されました」として通知に出て、判断待ちには出ない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/old/now");
  const notices = page.getByTestId("source-updated-list");
  await expect(notices).toBeVisible();
  await expect(notices).toContainText("取り込み元が更新されました");
  await expect(notices).toContainText("判断は不要");
  // 更新日時だけの取り込み元は通知の 1 件で、判断待ちの「取り込み元の確認」の行には数えない。
  await expect(notices.locator("li")).toHaveCount(1);
  await expect(
    page.getByTestId("waiting-list").locator('[data-kind="discrepancy"]'),
  ).toHaveCount(2);
});

test("#1484: 偽のデータで、新しいコメントのある取り込み元は、判断待ちに内容を言葉で示して出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/old/now");
  await expect(page.getByTestId("waiting-list")).toContainText(
    "取り込み元に新しいコメントがあります",
  );
});

test("flywheel#1556: 偽のデータで、24 時間以上待っている計画の承認の行に「停滞中」と「n 時間待ち」が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/old/now");
  const rows = page.locator('[data-kind="plan_approval"]');
  const stalled = rows.filter({ hasText: "通知メールの再送制御" });
  await expect(stalled.getByTestId("stalled-mark")).toHaveText("停滞中");
  await expect(stalled.getByTestId("waited")).toHaveText("30 時間待ち");
  // 3 時間待ちの行には、待ち時間は出るが停滞中の印は出ない
  const recent = rows.filter({ hasText: "管理画面の権限チェックを直す" });
  await expect(recent.getByTestId("waited")).toHaveText("3 時間待ち");
  await expect(recent.getByTestId("stalled-mark")).toHaveCount(0);
});
