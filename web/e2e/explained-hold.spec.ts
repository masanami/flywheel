import { expect, test } from "@playwright/test";
import { openWaitingRow } from "./waitingIds";

// 説明を持つ問い（4 つの欄と「詳しい記録」）。偽のデータ（mock=explained）の C-210・C-211・C-212 を使う。
const url = "/?mock=explained#/a/alpha/waiting";
const row = (page: import("@playwright/test").Page, id: string) =>
  page.locator(`[data-testid=waiting-rows] > li[data-challenge-id="${id}"]`);

test("「あなた待ち」: 題名と 4 つの欄が出て、ログ・番号・場所は「詳しい記録」を開くまで出ない", async ({
  page,
}) => {
  await page.goto(url);
  const r = row(page, "C-210");
  await expect(r.locator(".waiting-title")).toContainText(
    "同じ試験で 2 回落ちました",
  );
  await openWaitingRow(r);
  const hold = r.getByTestId("explained-hold");
  await expect(hold.getByTestId("explained-happened")).toContainText(
    "5 つの作業は終わっています",
  );
  await expect(hold.getByTestId("explained-recommendation")).toContainText(
    "試験を直す。",
  );
  await expect(hold.getByRole("button", { name: "試験を直す" })).toBeVisible();
  await expect(hold.getByTestId("hold-option-effect").first()).toHaveText(
    "直してから検査をやり直す",
  );
  const rest = await hold.evaluate((el) => {
    const c = el.cloneNode(true) as HTMLElement;
    c.querySelector("[data-testid=explained-record]")?.remove();
    return c.textContent ?? "";
  });
  for (const bad of [
    "検査のログ 1 行目",
    "20261218-123456-abcdef",
    "/var/tmp",
    "H-210",
  ])
    expect(rest).not.toContain(bad);
  await expect(hold.getByTestId("explained-record-body")).toHaveCount(0);
  await hold.getByTestId("explained-record-toggle").click();
  await expect(hold.getByTestId("explained-record-question")).toContainText(
    "検査のログ 200 行目",
  );
});

test("用意した文: 見立てとおすすめは「ありません」。表示名で選んで答えると、履歴にも表示名が出る", async ({
  page,
}) => {
  await page.goto("/?mock=explained#/a/alpha/challenges/C-211");
  const hold = page.getByTestId("explained-hold");
  await expect(hold.getByTestId("explained-assessment")).toHaveText(
    "ありません",
  );
  await expect(hold.getByTestId("explained-recommendation")).toHaveText(
    "ありません",
  );
  await hold.getByRole("button", { name: "もう一度検査する" }).click();
  await expect(page.getByTestId("hold-confirm")).toContainText(
    "「もう一度検査する」で答えます",
  );
  await page.getByTestId("hold-confirm-send").click();
  await expect(page.getByTestId("explained-hold")).toHaveCount(0);
  // 履歴: 同じ欄の文と、選んだ表示名
  const history = page.getByTestId("explained-history");
  await expect(history.getByTestId("explained-answer")).toHaveText(
    "回答: もう一度検査する",
  );
  await expect(history.getByTestId("explained-happened")).toContainText(
    "変更の品質検査が落ちたため",
  );
});

test("説明の無い問いは今の表示（元の値のボタン）のまま", async ({ page }) => {
  await page.goto("/?mock=explained#/a/alpha/challenges/C-212");
  await expect(page.getByTestId("explained-hold")).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "fix", exact: true }),
  ).toBeVisible();
});

test("「あなた待ち」と課題の詳細で 4 つの欄の文が一致し、答えると表示名で受け付けられ、送る値は選択肢の識別のまま", async ({
  page,
}) => {
  const fields = [
    "explained-happened",
    "explained-assessment",
    "explained-recommendation",
  ];
  await page.goto(url);
  const r = row(page, "C-211");
  await openWaitingRow(r);
  const onWaiting = await Promise.all(
    fields.map((t) => r.getByTestId(t).textContent()),
  );
  await page.goto("/?mock=explained#/a/alpha/challenges/C-211");
  const hold = page.getByTestId("explained-hold");
  const onDetail = await Promise.all(
    fields.map((t) => hold.getByTestId(t).textContent()),
  );
  expect(onDetail).toEqual(onWaiting);
  await hold.getByRole("button", { name: "やめる" }).click();
  await page.getByTestId("hold-confirm-send").click();
  await expect(page.getByTestId("decision-accepted")).toContainText("やめる");
});
