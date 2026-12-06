import { type Page, expect, test } from "@playwright/test";

// 課題の詳細の画面を、偽のデータ（mock モード。alpha の C-28 は 8 列のツリー・長い URL・表とコードを含む計画）で確かめる。#808

const pageOverflows = (page: Page) =>
  page.evaluate(
    () =>
      document.documentElement.scrollWidth >
      document.documentElement.clientWidth,
  );

const C28 = "請求データの夜間集計を新しい基盤へ載せ替える";

test("AC-104 #808: 課題の詳細の画面で再読み込みすると、同じ課題の詳細の画面が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28/plan");
  await expect(page.getByRole("heading", { name: C28 })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { name: C28 })).toBeVisible();
  expect(page.url()).toContain("#/a/alpha/challenges/C-28/plan");
  await expect(page.getByTestId("detail-plan-view")).toBeVisible();
});

test("AC-105 #808: 課題の画面から課題の詳細へ移った後、ブラウザの「戻る」を押すと、課題の画面に戻る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges");
  await expect(page.getByTestId("challenge-frame").first()).toBeVisible();
  await page.getByRole("link", { name: C28, exact: true }).click();
  await expect(page.getByTestId("challenge-detail")).toBeVisible();
  expect(page.url()).toContain("/challenges/C-28");
  await page.goBack();
  await expect(page.getByTestId("challenge-frame").first()).toBeVisible();
  expect(page.url()).toMatch(/#\/a\/alpha\/challenges$/);
});

test("AC-431 #808: 幅 360px で、課題の詳細の画面は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-28");
  await expect(page.getByTestId("detail-source-children")).toBeVisible();
  await expect(page.getByTestId("task-tree")).toBeVisible();
  expect(await pageOverflows(page)).toBe(false);
  // 8 列のツリーは、枠の中で横にスクロールする
  const sizes = await page
    .getByTestId("task-tree")
    .evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }));
  expect(sizes.scroll).toBeGreaterThan(sizes.client);
  // 画面の中身（shell-body）も、枠より広くならない
  const body = await page
    .locator(".shell-body")
    .evaluate((el) => el.scrollWidth <= el.clientWidth);
  expect(body).toBe(true);
});

test("AC-436 #808: 幅 360px で、課題の詳細の「計画の本文」（表とコードのブロックを含む本文）は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-28/plan");
  const plan = page.getByTestId("plan-body");
  await expect(plan.locator("table")).toBeVisible();
  await expect(plan.locator("pre")).toBeVisible();
  expect(await pageOverflows(page)).toBe(false);
  // 長い 1 行のコードは、そのブロックの中で横にスクロールする（表は枠の幅に収まるよう折り返す）
  const code = await plan
    .locator("pre")
    .evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }));
  expect(code.scroll).toBeGreaterThan(code.client);
  expect(code.client).toBeLessThanOrEqual(360);
  const body = await page
    .locator(".shell-body")
    .evaluate((el) => el.scrollWidth <= el.clientWidth);
  expect(body).toBe(true);
});

test("旧 history URL は同じ課題の詳細を開き、独立した記録を出さない", async ({
  page,
}) => {
  const requests: string[] = [];
  page.on("request", (r) => requests.push(r.url()));
  await page.goto("/#/a/alpha/challenges/C-28/history");
  await expect(page.getByTestId("challenge-detail")).toBeVisible();
  await expect(page.getByTestId("task-tree")).toBeVisible();
  await expect(page.getByTestId("detail-history")).toHaveCount(0);
  await expect(page.getByTestId("conflict-fixes")).toHaveCount(0);
  expect(requests.some((url) => url.includes("/log?challenge="))).toBe(false);
});

test("AC-126 #964: 完了承認画面に、通したコンフリクトの解消の件数と、宛先の語・直したファイルが出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-7/approve-completion");
  await expect(page.getByTestId("approve-completion")).toBeVisible();
  const box = page.getByTestId("conflict-fixes");
  await expect(box).toBeVisible();
  await expect(box.getByTestId("conflict-fixes-count")).toHaveText("1");
  await expect(box.getByTestId("conflict-fix-target")).toHaveText("マージ先");
  await expect(box.getByTestId("conflict-fix-files")).toContainText(
    "pricing/table.csv",
  );
});

test("AC-128 #964: 通したコンフリクトの解消が 0 件の課題では、完了承認画面にも課題の詳細にも、その区画が出ない", async ({
  page,
}) => {
  // beta の C-3 は完了確認待ちで、通したコンフリクトの解消を持たない
  await page.goto("/#/a/beta/challenges/C-3/approve-completion");
  await expect(page.getByTestId("approve-completion")).toBeVisible();
  await expect(page.getByTestId("conflict-fixes")).toHaveCount(0);
  await page.goto("/#/a/alpha/challenges/C-5");
  await expect(page.getByTestId("challenge-detail")).toBeVisible();
  await expect(page.getByTestId("conflict-fixes")).toHaveCount(0);
});

test("AC-129 #964: 確かめ待ちの中身がある実行を持つタスクの詳細に、コンフリクトの解消の確かめを待っている旨が出て、持たないタスクには出ない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28/tasks/T-43");
  await expect(page.getByTestId("task-detail")).toBeVisible();
  await expect(page.getByTestId("task-fix-pending")).toHaveText(
    "コンフリクトの解消の確かめを待っています。",
  );
  await page.goto("/#/a/alpha/challenges/C-28/tasks/T-44");
  await expect(page.getByTestId("task-detail")).toBeVisible();
  await expect(page.getByTestId("task-fix-pending")).toHaveCount(0);
});

test("仕様づくりの費用を保ち、独立した会話の一覧を出さない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-3");
  await expect(page.getByTestId("spec-cost")).toContainText(
    "仕様づくり $0.42（実装の予算には数えません）",
  );
  await expect(page.getByTestId("detail-chat-sessions")).toHaveCount(0);
});

test("#1288: 全文が無くなった会話の全文の画面は、欄の記録で読めることを案内する", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/chat/mock-alpha-gone");
  await expect(page.getByTestId("chat-transcript-unavailable")).toContainText(
    "発言と返事は、欄の記録で読めます。",
  );
});

test("計画承認待ちでは背景より前に承認の入口があり、期待と決定を同じ画面で読める", async ({
  page,
}) => {
  // 回答済みの問いを外すのは詳細の API の値だけで行う（承認の要約の API は読まない）。
  const approvalRequests: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/approval")) approvalRequests.push(r.url());
  });
  await page.goto("/#/a/alpha/challenges/C-3");
  const status = page.getByTestId("detail-status");
  await expect(status).toContainText("あなた待ち");
  const judgment = page.getByTestId("detail-judgment");
  await expect(judgment.getByTestId("plan-approval-link")).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-3/approve-plan",
  );
  const background = page.getByTestId("detail-background");
  await expect(background).toContainText("同じ通知が 2 通届く");
  expect(
    await judgment.evaluate(
      (el) =>
        !!(
          el.compareDocumentPosition(
            document.querySelector('[data-testid="detail-background"]') ?? el,
          ) & Node.DOCUMENT_POSITION_FOLLOWING
        ),
    ),
  ).toBe(true);
  await expect(page.getByTestId("stages-detail")).toContainText("現状");
  await expect(page.getByTestId("stages-detail")).toContainText("変更後");
  await expect(page.getByTestId("detail-answers")).toContainText(
    "送信側で冪等キーを持つ",
  );
  const issues = page.getByTestId("detail-issues");
  await expect(issues).toContainText("再送の回数に上限を付けますか。");
  await expect(issues.locator('[data-recommended="true"]')).toContainText(
    "付ける（5 回まで）",
  );
  await expect(issues).not.toContainText(
    "失敗が続いたとき、あなたに知らせますか。",
  );
  await expect(issues).not.toContainText("再送の重複をどこで止めますか");
  expect(approvalRequests).toEqual([]);
});

test("進行中の課題の一覧と詳細で区分が一致し、core の今のステップと回数を表示する", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/work");
  // 「仕事の状態」の画面（#1553）では、区分ごとの節に行が並ぶ。
  const row = page.locator('[data-work-id="C-11"]');
  await expect(
    page
      .locator('[data-work-category="in_progress"]')
      .locator('[data-work-id="C-11"]'),
  ).toBeVisible();
  await row.click();
  const status = page.getByTestId("detail-status");
  await expect(status.getByTestId("progress-category")).toHaveText("進行中");
  await expect(status).toContainText("品質検査（3 回目）");
  await expect(status).toContainText("ほかに 1 タスク");
  await expect(status.getByTestId("tasks-done")).toHaveText("2");
  await expect(status.getByTestId("tasks-total")).toHaveText("5");
});

test("完了確認待ちは期待と実物を対応させ、片側の対と確認の入口を残す", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-7");
  await expect(
    page.getByTestId("detail-judgment").getByTestId("completion-approval-link"),
  ).toHaveAttribute("href", "#/a/alpha/challenges/C-7/approve-completion");
  const pairs = page.getByTestId("stages-detail").locator("[data-pair]");
  await expect(pairs).toHaveCount(3);
  await expect(pairs.nth(0)).toContainText("請求書と同じ金額が出る");
  await expect(pairs.nth(0)).toContainText("請求書と同じ金額が出た");
  await expect(pairs.nth(2)).toContainText("実物なし");
});

test("通常 URL と plan URL で同じ画面を開き、plan は末尾を開く", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  const plan = page.getByTestId("plan-body");
  await expect(plan).toBeVisible();
  await expect(plan).not.toHaveAttribute("open", "");
  await plan.locator("summary").click();
  await expect(plan).toHaveAttribute("open", "");
  await page.goto("/#/a/alpha/challenges/C-28/plan");
  await expect(plan).toHaveAttribute("open", "");
  await expect(page.getByTestId("task-tree")).toBeVisible();
  await expect(plan).toBeInViewport();
  await page.goto("/#/a/beta/challenges/C-3/plan");
  await expect(page.getByTestId("detail-title")).toHaveText(
    "監視のしきい値見直し",
  );
  await expect(page.getByTestId("plan-body")).toHaveCount(0);
});

test("#1571: 課題の詳細の「関係」の節に、目標・前提の課題・この課題を待つ課題が出て、押すとその課題の詳細へ移る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  const rel = page.getByTestId("detail-relation");
  await expect(rel).toBeVisible();
  await expect(rel.getByRole("heading", { name: /関係/ })).toContainText(
    "外部の依存を減らす",
  );
  await expect(
    rel.getByTestId("relation-before").getByRole("link"),
  ).toContainText("ビルドの高速化");
  await expect(rel.getByTestId("relation-self")).toContainText("C-28");
  await rel.getByTestId("relation-after").getByRole("link").click();
  await expect(page.getByTestId("challenge-detail")).toBeVisible();
  expect(page.url()).toContain("/challenges/C-20");
});

test("#1571: 目標も前提も待つ課題も無い課題の詳細では、「関係」の節を出さない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-5");
  await expect(page.getByTestId("challenge-detail")).toBeVisible();
  await expect(page.getByTestId("detail-relation")).toHaveCount(0);
});

test("#1571: 幅 360px で、「関係」の節はページ全体を横にスクロールさせない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-28");
  await expect(page.getByTestId("detail-relation")).toBeVisible();
  expect(await pageOverflows(page)).toBe(false);
});

// タスクの行の ▼ とフローの図（偽の API の C-28。T-43 は ticket-light で修正へ戻った回あり、
// T-44 は ticket で CI の後にレビューを通って指摘対応へ進み今はレビュー待ち〔本物と同じくレビューの行は steps に無い〕、
// T-45 は表に無いフロー、T-46 は steps が 0 件、T-47 は ticket でまだ図に写せるステップが無い、T-40 などは委譲の記録なし）
const row = (page: Page, id: string) =>
  page.locator(`[data-testid="task-flow-row"][data-task="${id}"]`);

test("タスクの行の ▼ で図が開閉し、開いているのは同時に 1 つだけ", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  const t43 = row(page, "T-43");
  const t44 = row(page, "T-44");
  await expect(page.getByTestId("task-flow-diagram")).toHaveCount(0);
  await t43.getByTestId("task-flow-toggle").click();
  await expect(page.getByTestId("task-flow-diagram")).toHaveCount(1);
  await expect(t43.getByTestId("task-flow-diagram")).toBeVisible();
  await t44.getByTestId("task-flow-toggle").click();
  await expect(page.getByTestId("task-flow-diagram")).toHaveCount(1);
  await expect(t44.getByTestId("task-flow-diagram")).toBeVisible();
  await t44.getByTestId("task-flow-toggle").click();
  await expect(page.getByTestId("task-flow-diagram")).toHaveCount(0);
});

test("ticket-light の図: 今いる CI を強調し、通った線と修正へ戻った線を濃くする", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await row(page, "T-43").getByTestId("task-flow-toggle").click();
  const d = page.getByTestId("task-flow-diagram");
  await expect(d.locator('[data-node="CI"]')).toHaveAttribute(
    "data-current",
    "true",
  );
  await expect(d.locator('[data-node="品質検査"]')).toHaveAttribute(
    "data-current",
    "false",
  );
  for (const e of [
    "実装>品質検査",
    "品質検査>修正",
    "修正>品質検査",
    "品質検査>PR作成",
    "PR作成>CI",
  ])
    await expect(d.locator(`[data-edge="${e}"]`)).toHaveAttribute(
      "data-taken",
      "true",
    );
  await expect(d.locator('[data-edge="CI>レビュー"]')).toHaveAttribute(
    "data-taken",
    "false",
  );
});

test("ticket の図: 表に無い同期は飛ばし、steps に行の無いレビューを補って、レビュー待ちのレビューを今いるステップにする", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await row(page, "T-44").getByTestId("task-flow-toggle").click();
  const d = page.getByTestId("task-flow-diagram");
  await expect(d.locator('[data-node="レビュー"]')).toHaveAttribute(
    "data-current",
    "true",
  );
  await expect(d.locator('[data-node="CI"]')).toHaveAttribute(
    "data-current",
    "false",
  );
  await expect(d).toHaveAttribute(
    "aria-label",
    "タスクのフローの図。今いるステップ: レビュー",
  );
  for (const e of [
    "実装>品質検査",
    "品質検査>PR作成",
    "PR作成>CI",
    "CI>レビュー",
    "レビュー>指摘対応",
    "指摘対応>レビュー",
  ])
    await expect(d.locator(`[data-edge="${e}"]`)).toHaveAttribute(
      "data-taken",
      "true",
    );
  await expect(d.locator('[data-edge="レビュー>完了確認"]')).toHaveAttribute(
    "data-taken",
    "false",
  );
});

test("図の右端の節点が切れず、往復の線は別の座標を通る", async ({ page }) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await row(page, "T-44").getByTestId("task-flow-toggle").click();
  const d = page.getByTestId("task-flow-diagram");
  const box = await d.boundingBox();
  const land = await d.locator('[data-node="完了確認"] rect').boundingBox();
  expect(box).not.toBeNull();
  expect(land).not.toBeNull();
  expect((land?.x ?? 0) + (land?.width ?? 0)).toBeLessThanOrEqual(
    (box?.x ?? 0) + (box?.width ?? 0),
  );
  const go = await d
    .locator('[data-edge="レビュー>指摘対応"]')
    .getAttribute("points");
  const back = await d
    .locator('[data-edge="指摘対応>レビュー"]')
    .getAttribute("points");
  expect(go).not.toBe(back);
  const xs = (p: string | null) =>
    (p ?? "").split(" ").map((pt) => pt.split(",")[0]);
  expect(xs(go)[0]).not.toBe(xs(back)[0]);
});

test("まだ図に写せるステップが無いタスクは、開くと図の代わりに「まだ始まっていません」が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await row(page, "T-47").getByTestId("task-flow-toggle").click();
  await expect(page.getByTestId("task-flow-diagram")).toHaveCount(0);
  await expect(page.getByTestId("task-flow-body")).toHaveText(
    "まだ始まっていません",
  );
});

test("表に無いフローは図でなく、通ったステップが始まった順に 1 列で出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await row(page, "T-45").getByTestId("task-flow-toggle").click();
  await expect(page.getByTestId("task-flow-diagram")).toHaveCount(0);
  await expect(page.getByTestId("task-flow-steps").locator("li")).toHaveText([
    "prepare",
    "実装",
    "verify",
  ]);
});

test("委譲の記録が無い・steps が 0 件のタスクの行には ▼ が出ない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await expect(row(page, "T-40")).toBeVisible();
  await expect(row(page, "T-40").getByTestId("task-flow-toggle")).toHaveCount(
    0,
  );
  await expect(row(page, "T-46").getByTestId("task-flow-toggle")).toHaveCount(
    0,
  );
  await expect(row(page, "T-43").getByTestId("task-flow-toggle")).toHaveCount(
    1,
  );
});
