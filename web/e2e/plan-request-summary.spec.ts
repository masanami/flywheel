import { type Page, expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";
import { openWaitingRow } from "./waitingIds";

// 計画の承認のあなた待ちの行（仕様 plan-approval-summary 1.1・1.6〜1.8）。偽のデータの場面:
// C-35（違う点 4 件・標準 2 件）・C-36（依頼どおり）・C-37（作り直した版 2・違う点 1 件）・C-39（違う点が書かれていない）・
// C-40（長い要約と 20 件の違う点）・C-38（提案。違う点が書かれている）。

const waitingUrl = "/#/a/alpha/waiting";
const row = (page: Page, id: string) =>
  page.locator(`[data-testid=waiting-rows] > li[data-challenge-id="${id}"]`);

async function open(page: Page, id: string) {
  await page.goto(waitingUrl);
  const r = row(page, id);
  await expect(r).toBeVisible();
  await openWaitingRow(r);
  const panel = r.getByTestId("plan-panel");
  await expect(panel).toBeVisible();
  return panel;
}

test("AC-41815a2f・AC-fb1b499e・AC-531accb5: 違う点のある計画は、要約・囲み・規模の 1 行・ボタンの順で、札つきの違う点を全部出す", async ({
  page,
}) => {
  const panel = await open(page, "C-35");
  const ys: number[] = [];
  for (const t of [
    "plan-panel-request-summary",
    "plan-panel-differences",
    "plan-panel-scale-line",
    "plan-panel-approve",
    "plan-panel-detail-link",
  ])
    ys.push((await panel.getByTestId(t).boundingBox())?.y ?? Number.NaN);
  expect(ys).toEqual([...ys].sort((a, b) => a - b));
  const box = panel.getByTestId("plan-panel-differences");
  await expect(box).toContainText("依頼と違う点が 4 件あります");
  await expect(box.getByTestId("plan-panel-difference")).toHaveCount(4);
  for (const kind of ["入らない", "増えた", "AI が決めた", "戻しにくい"])
    await expect(box).toContainText(`${kind}:`);
  await expect(box).toHaveAttribute("data-state", "differs");
  await expect(panel.getByTestId("plan-panel-scale-line")).toHaveText(
    /^\d+ 件の作業・.*上限 122.5 USD$/,
  );
  await expect(panel).not.toContainText("決めてほしいこと");
  await expect(panel.getByTestId("plan-panel-start-line")).toHaveCount(0);
});

test("AC-231971d7・AC-531accb5・AC-639132f3・AC-b9d1ce7d: 依頼どおり・書かれていない・作り直した版が、それぞれの文と色で出る", async ({
  page,
}) => {
  const color = (box: ReturnType<Page["locator"]>) =>
    box.evaluate((e) => getComputedStyle(e).backgroundColor);
  const calm = (await open(page, "C-36")).getByTestId("plan-panel-differences");
  await expect(calm).toHaveText("依頼どおりの計画です");
  const calmColor = await color(calm);
  const unchecked = (await open(page, "C-39")).getByTestId(
    "plan-panel-differences",
  );
  await expect(unchecked).toContainText(
    "依頼との違いは確かめられていません。詳細ページを見てください。",
  );
  await expect(unchecked).not.toContainText("依頼どおり");
  const attention = (await open(page, "C-37")).getByTestId(
    "plan-panel-differences",
  );
  await expect(attention).toContainText("依頼と違う点が 1 件あります");
  expect(await color(unchecked)).toBe(await color(attention));
  expect(await color(unchecked)).not.toBe(calmColor);
  const panel37 = row(page, "C-37").getByTestId("plan-panel");
  await expect(panel37.getByTestId("plan-panel-scale-line")).toContainText(
    /^残り \d+ 件の作業・.*（済んだ分を含む）$/,
  );
});

test("AC-5c974af7・AC-6ea00417: 提案の行には、要約・違う点の囲み・規模の 1 行が出ず、「採用すると、」の 1 行が出る", async ({
  page,
}) => {
  const panel = await open(page, "C-38");
  await expect(panel.getByTestId("plan-panel-start-line")).toContainText(
    "採用すると、",
  );
  for (const t of [
    "plan-panel-request-summary",
    "plan-panel-differences",
    "plan-panel-scale-line",
  ])
    await expect(panel.getByTestId(t)).toHaveCount(0);
});

test("AC-a55233a7: 幅 360px で、長い要約・20 件の長い違う点・切れ目の無い語を出しても、ページが横にはみ出さない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  const panel = await open(page, "C-40");
  await expect(panel.getByTestId("plan-panel-difference")).toHaveCount(20);
  await expectNoPageOverflow(page);
});
