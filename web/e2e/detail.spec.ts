import { type Page, expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// 課題の詳細の画面を、偽のデータ（mock モード。alpha の C-28 は 8 列のツリー・長い URL・表とコードを含む計画）で確かめる。#808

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

test("AC-105 #808: 仕事の状態から課題の詳細へ移った後、ブラウザの「戻る」を押すと、仕事の状態に戻る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/work");
  await page.getByRole("link", { name: "C-28" }).click();
  await expect(page.getByTestId("challenge-detail")).toBeVisible();
  expect(page.url()).toContain("/challenges/C-28");
  await page.goBack();
  await expect(page.getByRole("heading", { name: "仕事の状態" })).toBeVisible();
  expect(page.url()).toMatch(/#\/a\/alpha\/work$/);
});

test("AC-431 #808: 幅 360px で、課題の詳細の画面は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-28");
  await expect(page.getByTestId("detail-source-children")).toBeVisible();
  await expect(page.getByTestId("task-rows")).toBeVisible();
  await expectNoPageOverflow(page);
  // タスクの行を開いたフローの図は、行の中で横にスクロールする（#1458 V6: タスクは 1 タスク 1 行）
  await page
    .locator('[data-testid="task-flow-toggle"][data-task="T-44"]')
    .click();
  await expect(page.getByTestId("task-flow-stages")).toBeVisible();
  await expectNoPageOverflow(page);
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
  await expectNoPageOverflow(page);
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
  await expect(page.getByTestId("task-rows")).toBeVisible();
  await expect(page.getByTestId("detail-history")).toHaveCount(0);
  await expect(page.getByTestId("conflict-fixes")).toHaveCount(0);
  expect(requests.some((url) => url.includes("/log?challenge="))).toBe(false);
});

test("AC-128 #964: 通したコンフリクトの解消が 0 件の課題の詳細には、その区画が出ない", async ({
  page,
}) => {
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
  const specCost = page.getByTestId("spec-cost");
  await expect(specCost).toContainText("仕様づくり");
  await expect(specCost).toContainText("0.42 USD（実装の予算には数えません）");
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

test("計画承認待ちでは、判断の箱の下に何を・なぜ → 決めてほしいこと → 費用の上限が開いて並び、期待・背景・計画の本文が畳んで続く", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-3");
  // 人の番の判断の箱（#1777）: 計画の承認待ちの箱は、件数とボタンだけ。札は題名の下にある。
  const judgment = page.getByTestId("detail-judgment");
  await expect(judgment).toHaveAttribute("data-turn", "human");
  await expect(judgment.getByTestId("detail-waiting")).toBeVisible();
  await expect(judgment.getByTestId("detail-plan-panel")).toBeVisible();
  await expect(judgment.getByTestId("plan-panel-question-count")).toBeVisible();
  await expect(judgment.getByText("計画を開いて確かめる")).toHaveCount(0);
  await expect(page.getByTestId("detail-plan-tags")).toContainText(
    "計画の承認",
  );
  // 開いたまま並ぶ節は判断の箱より後、畳んだ節（期待・背景・計画の本文）はその後に続く。
  const order = [
    "detail-judgment",
    "detail-decide",
    "detail-cost",
    "stages-detail",
    "detail-background",
    "detail-answers",
  ];
  const follows = await page.evaluate(
    (ids) =>
      ids.map((id, i) => {
        const prev =
          i === 0
            ? null
            : document.querySelector(`[data-testid="${ids[i - 1]}"]`);
        const cur = document.querySelector(`[data-testid="${id}"]`);
        return (
          cur !== null &&
          (prev === null ||
            !!(
              prev.compareDocumentPosition(cur) &
              Node.DOCUMENT_POSITION_FOLLOWING
            ))
        );
      }),
    order,
  );
  expect(follows).toEqual(order.map(() => true));
  const background = page.getByTestId("detail-background");
  await background.locator("summary").click();
  await expect(background).toContainText("同じ通知が 2 通届く");
  await page.getByTestId("stages-detail").locator("summary").click();
  await expect(page.getByTestId("stages-detail")).toContainText("現状");
  await expect(page.getByTestId("stages-detail")).toContainText("変更後");
  await expect(page.getByTestId("detail-answers")).toContainText(
    "送信側で冪等キーを持つ",
  );
  const issues = page.getByTestId("detail-decide");
  await expect(issues).toContainText("再送の回数に上限を付けますか。");
  await expect(issues.locator('[data-recommended="true"]')).toContainText(
    "付ける（5 回まで）",
  );
  await expect(issues).not.toContainText(
    "失敗が続いたとき、あなたに知らせますか。",
  );
  await expect(issues).not.toContainText("再送の重複をどこで止めますか");
});

test("幅 360px で、計画承認待ちの詳細は、畳んだ節をすべて開いてもページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-3");
  await expect(page.getByTestId("detail-decide")).toBeVisible();
  await page.evaluate(() => {
    for (const d of document.querySelectorAll("details")) d.open = true;
  });
  await expectNoPageOverflow(page);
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
    page.getByTestId("detail-judgment").getByTestId("completion-approval"),
  ).toBeVisible();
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
  await expect(page.getByTestId("task-rows")).toBeVisible();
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
  await expectNoPageOverflow(page);
});

// タスクの行の ▸ とフローの図（偽の API の C-28。図はタスクの委譲の実行が動いた定義〔delegate.graph〕から描く。#1694）。
// #1458 V6（決定 9）: 図はふだん段（準備・実装・検査・PR・レビュー・マージ）にまとめ、段を押すとその段の細かいステップが出る。
// T-43 は ticket-light で品質検査から修正へ戻った回があり今は CI、T-44 は ticket で指摘対応から戻って今はレビュー待ち
// 〔本物と同じくレビューの行は steps に無い〕、T-45 は定義の記録が無い実行、T-46 は steps が 0 件、T-47 は ticket で準備の最中、
// T-40 などは委譲の記録なし。
const toggle = (page: Page, id: string) =>
  page.locator(`[data-testid="task-flow-toggle"][data-task="${id}"]`);
const stages = (page: Page) => page.getByTestId("task-flow-stages");
const openStage = (page: Page, stage: string) =>
  stages(page).locator(`[data-stage="${stage}"]`).click();

test("タスクの行の ▸ で図が開閉し、開いているのは同時に 1 つだけ", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  const t43 = toggle(page, "T-43");
  const t44 = toggle(page, "T-44");
  const body = page.getByTestId("task-flow-body");
  await expect(stages(page)).toHaveCount(0);
  await t43.click();
  await expect(stages(page)).toHaveCount(1);
  await expect(body).toHaveAttribute("data-task", "T-43");
  await expect(body.getByTestId("task-flow-stages")).toBeVisible();
  await t44.click();
  await expect(stages(page)).toHaveCount(1);
  await expect(body).toHaveAttribute("data-task", "T-44");
  await t44.click();
  await expect(stages(page)).toHaveCount(0);
});

test("図はふだん段だけで、段を押すとその段の細かいステップが出る。ticket と ticket-light は定義どおりに中身が違う", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await toggle(page, "T-43").click();
  await expect(stages(page).locator("[data-stage]")).toHaveCount(6);
  await expect(page.getByTestId("task-flow-diagram")).toHaveCount(0);
  await openStage(page, "prepare");
  const light = page.getByTestId("task-flow-diagram");
  await expect(light).toHaveAttribute("data-stage", "prepare");
  await expect(light.locator('[data-step="branch"]')).toHaveCount(1);
  await expect(light.locator('[data-step="analyze"]')).toHaveCount(0);
  await openStage(page, "check");
  await expect(light.locator('[data-step="e2e"]')).toHaveCount(0);
  await toggle(page, "T-44").click();
  await openStage(page, "prepare");
  const full = page.getByTestId("task-flow-diagram");
  await expect(full.locator('[data-step="analyze"]')).toHaveCount(1);
  await expect(full.locator('[data-step="branch"]')).toHaveCount(0);
  await openStage(page, "check");
  await expect(full.locator('[data-step="e2e"]')).toHaveCount(1);
});

test("ticket-light の図: 今いる PR の段を強調し、修正へ戻った道を濃くする。段を開くと今いる CI が強調される", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await toggle(page, "T-43").click();
  const s = stages(page);
  await expect(s.locator('[data-stage="pr"]')).toHaveAttribute(
    "data-current",
    "true",
  );
  await expect(s.locator('[data-stage="check"]')).toHaveAttribute(
    "data-state",
    "visited",
  );
  for (const e of [
    "prepare>implement",
    "implement>check",
    "check>implement",
    "check>pr",
  ])
    await expect(s.locator(`[data-edge="${e}"]`)).toHaveAttribute(
      "data-taken",
      "true",
    );
  await expect(s.locator('[data-edge="pr>review"]')).toHaveAttribute(
    "data-taken",
    "false",
  );
  await openStage(page, "pr");
  const d = page.getByTestId("task-flow-diagram");
  await expect(d.locator('[data-step="ci"]')).toHaveAttribute(
    "data-current",
    "true",
  );
  await expect(d.locator('[data-edge="publish>ci"]')).toHaveAttribute(
    "data-taken",
    "true",
  );
  await expect(d.locator('[data-edge="ci>linux-ci"]')).toHaveAttribute(
    "data-taken",
    "false",
  );
});

test("ticket の図: steps に行の無いレビューを間に補い、レビュー待ちのレビューを今いる段とステップにする", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await toggle(page, "T-44").click();
  const s = stages(page);
  await expect(s.locator('[data-stage="review"]')).toHaveAttribute(
    "data-current",
    "true",
  );
  await expect(s).toHaveAttribute(
    "aria-label",
    "タスクのフローの段の図。今いる段: レビュー",
  );
  for (const e of ["pr>review", "review>check"])
    await expect(s.locator(`[data-edge="${e}"]`)).toHaveAttribute(
      "data-taken",
      "true",
    );
  // 指摘対応から品質検査へ戻った道は、段の図の下を回る
  await expect(s.locator('[data-edge="review>check"]')).toHaveAttribute(
    "data-back",
    "true",
  );
  await expect(s.locator('[data-edge="review>merge"]')).toHaveAttribute(
    "data-taken",
    "false",
  );
  await openStage(page, "review");
  const d = page.getByTestId("task-flow-diagram");
  await expect(d.locator('[data-step="review"]')).toHaveAttribute(
    "data-current",
    "true",
  );
  await expect(d).toHaveAttribute(
    "aria-label",
    "タスクのフローの図。今いるステップ: レビュー",
  );
  await expect(d.locator('[data-edge="review>respond"]')).toHaveAttribute(
    "data-taken",
    "true",
  );
});

test("段の図の右端の段が切れない", async ({ page }) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await toggle(page, "T-44").click();
  const s = stages(page);
  const box = await s.boundingBox();
  const last = await s.locator('[data-stage="merge"] rect').boundingBox();
  expect(box).not.toBeNull();
  expect(last).not.toBeNull();
  expect((last?.x ?? 0) + (last?.width ?? 0)).toBeLessThanOrEqual(
    (box?.x ?? 0) + (box?.width ?? 0),
  );
});

test("準備の最中のタスクも、図で今いる段とステップが分かる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await toggle(page, "T-47").click();
  await expect(stages(page).locator('[data-stage="prepare"]')).toHaveAttribute(
    "data-current",
    "true",
  );
  await openStage(page, "prepare");
  await expect(
    page.getByTestId("task-flow-diagram").locator('[data-step="workspace"]'),
  ).toHaveAttribute("data-current", "true");
});

test("定義の記録が無い実行は図でなく、通ったステップが始まった順に 1 列で出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  await toggle(page, "T-45").click();
  await expect(page.getByTestId("task-flow-diagram")).toHaveCount(0);
  await expect(stages(page)).toHaveCount(0);
  await expect(page.getByTestId("task-flow-steps").locator("li")).toHaveText([
    "prepare",
    "実装",
    "verify",
  ]);
});

test("委譲の記録が無い・steps が 0 件のタスクの行には ▸ が出ず、どの行にも「詳細」のリンクがある", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  const t40 = page.locator('[data-testid="task-row"][data-task="T-40"]');
  await expect(t40).toBeVisible();
  await expect(t40.getByRole("link", { name: "詳細" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-28/tasks/T-40",
  );
  await expect(toggle(page, "T-40")).toHaveCount(0);
  await expect(toggle(page, "T-46")).toHaveCount(0);
  await expect(toggle(page, "T-43")).toHaveCount(1);
});

test("タスクの名前は詳細の中で 1 回だけ出て、その行の ▸ で図が開き、図に「完了確認」が出ない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28");
  const title = page
    .getByTestId("detail-tree-view")
    .getByText("手順 4 を進める", {
      exact: true,
    });
  await expect(title).toHaveCount(1);
  await expect(page.getByTestId("task-flow-list")).toHaveCount(0);
  await toggle(page, "T-43").click();
  await expect(title).toHaveCount(1);
  await openStage(page, "merge");
  const d = page.getByTestId("task-flow-diagram");
  await expect(d.locator('[data-step="land"]')).toHaveCount(1);
  await expect(stages(page).getByText("完了確認")).toHaveCount(0);
  await expect(d.getByText("完了確認")).toHaveCount(0);
});
