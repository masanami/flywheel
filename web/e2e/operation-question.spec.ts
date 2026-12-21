import { expect, test } from "@playwright/test";
import { measureOverflow } from "./overflow";

// 上げる途中の問い（承認の後に、上げるフローが検査の失敗・衝突を直せずに出した問い）を、実物の画面で通す。
// 偽のデータ（?mock=operation-question）に、検査の失敗（試験を直す・もう一度検査する・やめる）と衝突（回答を付けて上げ直す・やめる）がある。
// 問いの中身は、core が実際に立てた問い（src/testdata/operation-questions.json）そのもの。
// FLYWHEEL_E2E_SHOTS に置き場を渡すと、確認の画像（PR の説明用）をそこへ書く。
const url = "/?mock=operation-question#/a/alpha/waiting";
const shots = process.env.FLYWHEEL_E2E_SHOTS;
const byId = (page: import("@playwright/test").Page, id: string) =>
  page.locator(`[data-testid=waiting-rows] > li[data-challenge-id="${id}"]`);

test("検査の失敗の問い: 理由と 3 つの選択肢が出て、確かめてから答えると、一覧と件数から消える", async ({
  page,
}) => {
  await page.goto(url);
  await expect(
    page.getByRole("heading", { name: /^あなた待ち/ }),
  ).toContainText("2 件");
  const row = byId(page, "C-120");
  await expect(row).toHaveAttribute("data-kind", "operation_question");
  await row.locator(":scope > .waiting-head").click();
  await expect(row.getByTestId("operation-reason")).toContainText(
    "main に入れる前の検査が落ちた",
  );
  await expect(row.getByTestId("operation-option-button")).toHaveText([
    "試験を直す",
    "もう一度検査する",
    "やめる",
  ]);
  // 承認のボタンは出ない
  await expect(page.getByTestId("plan-panel-approve")).toHaveCount(0);
  if (shots)
    await page.screenshot({
      path: `${shots}/operation-question-checks.png`,
      fullPage: true,
    });
  await row.getByTestId("operation-option-button").first().click();
  await expect(row.getByTestId("operation-confirm")).toContainText(
    "「試験を直す」で答えます",
  );
  await row.getByTestId("operation-text").fill("試験を直して");
  await row.getByTestId("operation-confirm-send").click();
  await expect(row.getByTestId("decision-accepted")).toContainText(
    "✓ 「試験を直す」で答えました",
  );
  // 2 秒の後に行が外れ、件数が減る
  await expect(byId(page, "C-120")).toHaveCount(0, { timeout: 10_000 });
  await expect(
    page.getByRole("heading", { name: /^あなた待ち/ }),
  ).toContainText("1 件");
});

test("衝突の問い: 回答を付けて上げ直すは文が必須で、書くまで送れない", async ({
  page,
}) => {
  await page.goto(url);
  const row = byId(page, "C-121");
  await row.locator(":scope > .waiting-head").click();
  await expect(row.getByTestId("operation-option-button")).toHaveText([
    "回答を付けて上げ直す",
    "やめる",
  ]);
  await row.getByTestId("operation-option-button").first().click();
  const send = row.getByTestId("operation-confirm-send");
  await expect(send).toBeDisabled();
  await row.getByTestId("operation-text").fill("main の側を残して");
  await expect(send).toBeEnabled();
  if (shots)
    await page.screenshot({
      path: `${shots}/operation-question-conflict.png`,
      fullPage: true,
    });
  await send.click();
  await expect(row.getByTestId("decision-accepted")).toContainText(
    "回答を付けて上げ直す",
  );
});

test("狭い画面でも、長い理由や検査の出力が横にはみ出さない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 700 });
  await page.goto(url);
  await byId(page, "C-120").locator(":scope > .waiting-head").click();
  await expect(
    byId(page, "C-120").getByTestId("operation-reason"),
  ).toBeVisible();
  const o = await measureOverflow(page);
  expect(o.offenders, JSON.stringify(o)).toEqual([]);
  expect(o.doc).toBeLessThanOrEqual(o.viewport);
});
