import { expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// 完了確認の承認（あなた待ちの行と課題の詳細の頭）を、偽のデータ（mock モード。alpha の C-7 は完了確認待ち）で確かめる。

// ---- #1558: あなた待ちの行を開くと、本文・推奨・承認の対象が出て、「承認」の 1 回で済む ----

const rowOf = (page: import("@playwright/test").Page, title: string) =>
  page
    .locator('[data-kind="completion_approval"]')
    .filter({ has: page.locator(".waiting-title", { hasText: title }) });

test("#1558: 完了確認の行は、開くまで本文を出さず、開くと要旨・期待する結果・検証の判定と理由・推奨・承認の対象・使った額が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  const row = rowOf(page, "料金表の計算を直す");
  await expect(row).toBeVisible();
  // 開くまで本文は出ない（承認の要約は、行を開いたときだけ読む。偽の API は通信しないので、描画の有無で見る）。
  await expect(row.getByTestId("completion-approval")).toHaveCount(0);
  await row.getByTestId("completion-toggle").click();
  const body = row.getByTestId("completion-approval");
  await expect(body.getByTestId("completion-headline")).toHaveText(
    "料金表の丸めを請求書とそろえる",
  );
  await expect(body.getByTestId("completion-expected")).toContainText(
    "請求書と同じ金額が出た",
  );
  await expect(body.getByTestId("completion-verification")).toContainText(
    "丸めの計算を直す: 満たした（請求書と全件一致した）",
  );
  await expect(body.getByTestId("completion-recommendation")).toContainText(
    "承認",
  );
  await expect(body.getByTestId("completion-targets")).toContainText(
    "承認すると PR #412 を main マージする",
  );
  // #1730: 行は画面の見出し（h2）の直下に並ぶので、開いた中身の見出しは h3
  // 推奨は帯、承認の対象は枠の行で、見出しを立てない（試作 v8。#1777）。
  for (const name of ["期待する結果", "完了の検証"]) {
    await expect(body.getByRole("heading", { level: 3, name })).toBeVisible();
  }
  await expect(
    body.getByTestId("approval-conditions-after-release"),
  ).toContainText("本番の料金表の画面で、請求書と同じ金額が出る");
  await expect(body.getByTestId("completion-budget")).toContainText(
    "使った額 5 USD",
  );
});

test("#1558: 行の「承認」の 1 回で完了と main マージが承認され、承認した旨が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  const row = rowOf(page, "料金表の計算を直す");
  await row.getByTestId("completion-toggle").click();
  await row.getByRole("button", { name: "承認", exact: true }).click();
  await expect(
    page.getByTestId("waiting-screen").getByRole("status"),
  ).toContainText(
    "「同時に承認されます」と示した main マージ（main に入る PR）も同時に承認しました。",
  );
});

test("#1654: 行に「承認」と「完了だけ承認」の 2 つが出て、「完了だけ承認」を押すと main マージが保留のままの旨が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  const row = rowOf(page, "料金表の計算を直す");
  await row.getByTestId("completion-toggle").click();
  await expect(
    row.getByRole("button", { name: "承認", exact: true }),
  ).toBeVisible();
  await row.getByRole("button", { name: "完了だけ承認", exact: true }).click();
  await expect(
    page.getByTestId("waiting-screen").getByRole("status"),
  ).toContainText("main マージは承認していないので、保留のまま残っています。");
});

test("#1654: 課題の詳細の頭でも「完了だけ承認」で完了を承認できる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-7");
  const w = page.getByTestId("detail-waiting");
  await expect(
    w.getByRole("button", { name: "承認", exact: true }),
  ).toBeVisible();
  await w.getByRole("button", { name: "完了だけ承認", exact: true }).click();
  await expect(w.getByRole("status")).toContainText("保留のまま残っています");
});

test("#1558: 課題の詳細の頭にも同じ承認の部品が出て、そこで承認できる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-7");
  const w = page.getByTestId("detail-waiting");
  await expect(w.getByTestId("completion-approval")).toBeVisible();
  await w.getByRole("button", { name: "承認", exact: true }).click();
  await expect(w.getByRole("status")).toContainText("完了確認を記録しました");
});

test("#1558: 承認の後に先頭が動いてやり直した課題が、もう一度完了確認に出ると「先頭が動いたため確かめ直しました」が出る。動いていない課題には出ない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-29");
  await expect(
    page.getByTestId("detail-waiting").getByTestId("completion-head-moved"),
  ).toHaveText("先頭が動いたため確かめ直しました");
  await page.goto("/#/a/alpha/challenges/C-7");
  await expect(page.getByTestId("completion-approval")).toBeVisible();
  await expect(page.getByTestId("completion-head-moved")).toHaveCount(0);
});

// ---- #1576: 完了の検証が書いた本文と推奨 ----

test("#1576: 本文のある完了確認は、本文 → 推奨（理由つき）→ 承認の対象の順に出て、規則の本文は畳まれ、「承認」の 1 回で承認できる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-29");
  const w = page.getByTestId("detail-waiting");
  const body = w.getByTestId("completion-approval");
  await expect(body.getByTestId("completion-brief")).toContainText(
    "問い合わせの窓口を 1 つにまとめ",
  );
  await expect(body.getByTestId("completion-recommendation")).toContainText(
    "古い通知先を誰も使っていないか",
  );
  const ids = await body
    .locator(
      '[data-testid="completion-brief"], [data-testid="completion-recommendation"], [data-testid="completion-targets"]',
    )
    .evaluateAll((els) => els.map((e) => e.getAttribute("data-testid")));
  expect(ids).toEqual([
    "completion-brief",
    "completion-recommendation",
    "completion-targets",
  ]);
  await expect(body.getByTestId("completion-headline")).toBeHidden();
  await body.getByText("詳しく").click();
  await expect(body.getByTestId("completion-headline")).toBeVisible();
  // 本文は文字のまま（リンクにしない）。
  await expect(body.getByTestId("completion-brief")).toContainText(
    "[手順](https://example.com/steps)",
  );
  await expect(
    body.getByTestId("completion-brief").getByRole("link"),
  ).toHaveCount(0);
  await w.getByRole("button", { name: "承認", exact: true }).click();
  await expect(w.getByRole("status")).toContainText("完了確認を記録しました");
});

test("#1576: あなた待ちの行を開くと本文と推奨が出て、行の「承認」の 1 回で承認できる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  const row = rowOf(page, "問い合わせ窓口の一本化と旧フォームの撤去");
  await row.getByTestId("completion-toggle").click();
  const body = row.getByTestId("completion-approval");
  await expect(body.getByTestId("completion-brief")).toContainText(
    "問い合わせの窓口を 1 つにまとめ",
  );
  await expect(body.getByTestId("completion-recommendation")).toContainText(
    "確かめてから",
  );
  await row.getByRole("button", { name: "承認", exact: true }).click();
  await expect(
    page.getByTestId("waiting-screen").getByRole("status"),
  ).toContainText("完了確認を記録しました");
});

test("#1576: 本文の無い完了確認は、規則の本文と推奨が畳まれずに出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-7");
  const body = page
    .getByTestId("detail-waiting")
    .getByTestId("completion-approval");
  await expect(body.getByTestId("completion-headline")).toBeVisible();
  await expect(body.getByTestId("completion-verification")).toBeVisible();
  await expect(body.getByTestId("completion-recommendation")).toContainText(
    "承認",
  );
  await expect(body.getByTestId("completion-brief")).toHaveCount(0);
  await expect(body.getByTestId("completion-details")).toHaveCount(0);
});

test("AC-34 #930・AC-180 #995: 課題の詳細の頭で承認すると、承認を記録した旨と、サイクルを始めた 1 行が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-7");
  const w = page.getByTestId("detail-waiting");
  await w.getByRole("button", { name: "承認", exact: true }).click();
  await expect(w.getByTestId("cycle-start-line")).toHaveText(
    "サイクルを始めました。",
  );
});

test("AC-126・AC-128 #964: 完了確認の部品に、通したコンフリクトの解消が出る。0 件の課題には出ない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-7");
  const box = page
    .getByTestId("completion-approval")
    .getByTestId("conflict-fixes");
  await expect(box.getByTestId("conflict-fixes-count")).toHaveText("1");
  await expect(box.getByTestId("conflict-fix-target")).toHaveText("マージ先");
  await expect(box.getByTestId("conflict-fix-files")).toContainText(
    "pricing/table.csv",
  );
  // beta の C-3 は完了確認待ちで、通したコンフリクトの解消を持たない
  await page.goto("/#/a/beta/challenges/C-3");
  await expect(page.getByTestId("completion-approval")).toBeVisible();
  await expect(page.getByTestId("conflict-fixes")).toHaveCount(0);
});

test("#930: 幅 360px で、完了確認の承認の部品を開いた課題の詳細は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-7");
  await expect(page.getByTestId("completion-approval")).toBeVisible();
  await expectNoPageOverflow(page);
});
