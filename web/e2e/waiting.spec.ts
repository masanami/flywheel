import { expect, test } from "@playwright/test";

const url = "/?mock=waiting#/a/alpha/waiting";
const kinds = [
  "completion_approval",
  "answer",
  "plan_approval",
  "operation",
  "discrepancy",
  "budget",
  "triage",
  "slot",
];

test.beforeEach(async ({ page }) => {
  await page.clock.install({ time: new Date("2026-10-12T09:00:00Z") });
  await page.clock.setFixedTime(new Date("2026-10-12T09:00:00Z"));
});

test("#1551: 8種類の順、件数、複数の問いの経過時間と全行の行き先", async ({
  page,
}) => {
  await page.goto(url);
  const list = page.getByTestId("waiting-rows");
  const rows = list.locator(":scope > li");
  await expect(rows).toHaveCount(8);
  expect(
    await rows.evaluateAll((els) =>
      els.map((el) => el.getAttribute("data-kind")),
    ),
  ).toEqual(kinds);
  await expect(rows.locator(".waiting-kind")).toHaveText([
    "完了確認",
    "問い",
    "計画の承認",
    "その他",
    "その他",
    "その他",
    "その他",
    "その他",
  ]);
  await expect(
    page.getByRole("heading", { name: "あなた待ち 8 件" }),
  ).toBeVisible();
  const rail = page.getByRole("navigation", { name: "エージェント" });
  await expect(
    rail.getByRole("link", { name: /alpha/ }).getByTestId("waiting-count"),
  ).toHaveText("8");
  const answer = rows.nth(1);
  await expect(answer.getByTestId("question-waited")).toHaveText([
    "2 時間待ち",
    "30 分待ち",
  ]);
  await expect(answer).not.toContainText("beta の問い");
  const destinations = [
    "/challenges/C-7/approve-completion",
    "/challenges/C-28/tasks/T-44",
    "/challenges/C-3/approve-plan",
    "/challenges/C-101",
    "/challenges/C-102",
    "/challenges/C-103",
    "/challenges/C-104",
  ];
  for (const [i, dest] of destinations.entries()) {
    await rows.nth(i).getByRole("link").first().click();
    await expect(page).toHaveURL(new RegExp(`#/a/alpha${dest}$`));
    await page.goBack();
    await expect(rows).toHaveCount(8);
  }
  await answer.getByRole("link").nth(1).click();
  await expect(page).toHaveURL(/#\/a\/alpha\/challenges\/C-28$/);
  await page.goBack();
  await expect(rows).toHaveCount(8);
  await expect(rows.nth(7)).toContainText("S-1");
  await expect(rows.nth(7)).toContainText("example/repo");
  const panel = page.getByTestId("chat-panel");
  await panel.getByRole("button", { name: "たたむ" }).click();
  await rows.nth(7).getByRole("button").click();
  const input = panel.getByRole("textbox", {
    name: "オーケストレーターへの文",
  });
  await expect(input).toBeFocused();
  await expect(input).toHaveValue("");
  await expect(panel.getByRole("heading", { name: /alpha/ })).toBeVisible();
  await expect(rows).toHaveCount(8);
  const screen = page.getByTestId("waiting-screen");
  await expect(screen.locator("form, input, textarea, select")).toHaveCount(0);
  await expect(screen.getByRole("button")).toHaveCount(1);
});

test("#1551: AI が対応中の区分は判断待ちに含めず、特別な問いも同じ区分で表示する", async ({
  page,
}) => {
  await page.goto(url);
  const ai = page.getByRole("region", { name: /AI が対応中/ });
  await expect(ai.getByRole("link")).toHaveCount(2);
  await expect(ai).toContainText("親のエージェントの番");
  await expect(ai).toContainText("スーパーバイザーが確認中");
  await expect(page.getByTestId("waiting-rows")).not.toContainText(
    "確認中の問い",
  );
  for (const id of ["C-106", "C-107"]) {
    await ai.locator(`a[href="#/a/alpha/challenges/${id}"]`).click();
    await expect(page).toHaveURL(new RegExp(`${id}$`));
    await page.goBack();
  }
  await page
    .getByRole("navigation", { name: "エージェント" })
    .getByRole("link", { name: /beta/ })
    .click();
  const rows = page.getByTestId("waiting-rows");
  await expect(rows.locator(":scope > li")).toHaveCount(4);
  await expect(rows).toContainText("区切り");
  await expect(rows).toContainText("仕様の下書き");
  await expect(rows).toContainText("足すと上限を超えるので、足してよいか");
  await expect(rows).toContainText("beta の問い");
  await expect(rows.locator(".waiting-kind")).toHaveText([
    "問い",
    "問い",
    "問い",
    "問い",
  ]);
  const links = rows.getByRole("link");
  expect(
    await links.evaluateAll((els) => els.map((el) => el.getAttribute("href"))),
  ).toEqual(
    ["C-7", "C-4", "C-111", "C-28"].map((id) => `#/a/beta/challenges/${id}`),
  );
});

test("#1551: 幅360pxで横にはみ出さない", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto(url);
  await expect(
    page.getByTestId("waiting-rows").locator(":scope > li"),
  ).toHaveCount(8);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(360);
});

test("#1551: 計画承認後の定期再取得で左の件数と一覧が同時に減る", async ({
  page,
}) => {
  await page.goto(url);
  const railCount = page
    .getByRole("navigation", { name: "エージェント" })
    .getByRole("link", { name: /alpha/ })
    .getByTestId("waiting-count");
  await expect(railCount).toHaveText("8");
  await page
    .getByTestId("waiting-rows")
    .locator('[data-kind="plan_approval"]')
    .getByRole("link")
    .click();
  await page.getByRole("button", { name: "承認", exact: true }).click();
  await expect(page.getByText("承認しました。")).toBeVisible();
  await page.goBack();
  await page.clock.fastForward(60_000);
  await expect(railCount).toHaveText("7");
  await expect(
    page.getByRole("heading", { name: "あなた待ち 7 件" }),
  ).toBeVisible();
  await expect(
    page.getByTestId("waiting-rows").locator(":scope > li"),
  ).toHaveCount(7);
});
