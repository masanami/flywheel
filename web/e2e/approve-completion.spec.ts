import { expect, test } from "@playwright/test";

// 完了承認画面を、偽のデータ（mock モード。alpha の C-7 は完了確認待ち）で確かめる。

test("AC-34 #930: 「いま進められること」の完了確認の行から完了承認画面を開き、「承認」を押すと、承認を記録した旨が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/now");
  const row = page.locator('[data-kind="completion_approval"]').first();
  await expect(row).toBeVisible();
  await row.getByRole("link").click();
  await expect(page).toHaveURL(
    /#\/a\/alpha\/challenges\/[^/]+\/approve-completion$/,
  );
  await expect(
    page.getByRole("heading", { level: 2, name: /^完了確認: / }),
  ).toBeVisible();
  await expect(page.getByTestId("approve-completion")).toBeVisible();
  await expect(
    page
      .getByRole("navigation", { name: "画面" })
      .getByRole("link", { name: "仕事の状態", exact: true }),
  ).toHaveAttribute("aria-current", "page");
  await page.getByRole("button", { name: "承認", exact: true }).click();
  await expect(page.getByRole("status")).toContainText(
    "完了確認を記録しました。「同時に承認されます」と示した main マージ（main に入る PR）も同時に承認しました。",
  );
  // AC-180 #995: 承認の応答の cycle.reason に応じた 1 行が、計画の承認の画面と同じ部品で出る
  await expect(page.getByTestId("cycle-start-line")).toHaveText(
    "サイクルを始めました。",
  );
});

test("AC-27・AC-29・AC-30 #930: 計画の承認待ちの課題の完了承認画面には、ボタンが出ず、完了確認待ちでない旨と課題の詳細へのリンクが出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-3/approve-completion");
  await expect(page.getByTestId("completion-not-awaiting")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "承認", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByText("この課題は、完了確認待ちではありません。"),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "課題の詳細を開く" }),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-3");
});

test("AC-18・AC-22・AC-23・AC-31・AC-32 #930: 完了承認画面に、差し戻しのボタンとコマンドの例は無く、対話での案内が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-7/approve-completion");
  await expect(page.getByTestId("approve-completion")).toBeVisible();
  await expect(
    page.getByTestId("approve-completion").getByRole("button"),
  ).toHaveCount(1);
  await expect(page.getByTestId("completion-release-note")).toBeVisible();
  await expect(page.getByTestId("completion-reject-note")).toBeVisible();
  await expect(page.getByTestId("approve-completion")).not.toContainText(
    /flywheel /,
  );
});

test("#930: 幅 360px で、完了承認画面は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-7/approve-completion");
  await expect(page.getByTestId("approve-completion")).toBeVisible();
  const overflows = await page.evaluate(
    () =>
      document.documentElement.scrollWidth >
      document.documentElement.clientWidth,
  );
  expect(overflows).toBe(false);
});

test("#970: 完了承認画面は承認の要約 1 つだけを読み、課題の詳細は読まない。要約が返したタスク・通したコンフリクトの解消が出て、「課題が更新されました」の画面は出ない", async ({
  page,
}) => {
  const requests: string[] = [];
  page.on("request", (r) => requests.push(new URL(r.url()).pathname));
  await page.goto("/#/a/alpha/challenges/C-7/approve-completion");
  await expect(page.getByTestId("approve-completion")).toBeVisible();
  await expect(page.getByTestId("completion-tasks")).toBeVisible();
  await expect(page.getByTestId("completion-followups")).toBeVisible();
  await expect(page.getByTestId("conflict-fixes")).toBeVisible();
  await expect(page.getByText("課題が更新されました")).toHaveCount(0);
  await expect(page.getByTestId("completion-incoherent")).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "承認", exact: true }),
  ).toBeEnabled();
  // mock モードはブラウザ内の偽の応答なので、ネットワークの要求の検査は、要求が出ていないことだけを確かめる。
  expect(requests.filter((p) => p.endsWith("/challenges/C-7"))).toHaveLength(0);
});

// ---- #1558: あなた待ちの行を開くと、本文・推奨・承認の対象が出て、「承認」の 1 回で済む ----

const rowOf = (page: import("@playwright/test").Page, title: string) =>
  page
    .locator('[data-kind="completion_approval"]')
    .filter({ has: page.getByRole("link", { name: title }) });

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
    "承認すると PR #412 を main マージする（最新のコミット 3f9c2ab7d41e）",
  );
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
