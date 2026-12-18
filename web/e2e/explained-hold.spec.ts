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

test("受け付けの知らせ: 押した場所の ✓ と右下の知らせが表示名で出て、元の値は出ない", async ({
  page,
}) => {
  await page.goto("/?mock=explained#/a/alpha/challenges/C-210");
  const hold = page.getByTestId("explained-hold");
  await hold.getByRole("button", { name: "試験を直す" }).click();
  await page.getByTestId("hold-confirm-send").click();
  const accepted = page.getByTestId("decision-accepted");
  await expect(accepted).toContainText("「試験を直す」で答えました");
  const notice = page.getByTestId("operation-text");
  await expect(notice).toContainText("の問いに「試験を直す」で答えました。");
  await expect(accepted).not.toContainText("fix");
  await expect(notice).not.toContainText("fix");
});

// 4 つの欄: 何が起きたか・見立て・おすすめ・選択肢（表示名と、選ぶと何が起きるか）
const FIELDS = [
  "explained-happened",
  "explained-assessment",
  "explained-recommendation",
];
const taskUrl = "/?mock=explained#/a/alpha/challenges/C-28/tasks/T-44";
type Scope = import("@playwright/test").Locator;
const OPTION_LABELS = ["試験を直す", "もう一度検査する", "やめる"];
// 4 つの欄の文と、選択肢の表示名・選ぶと何が起きるか。答える前はボタンと効果、履歴は一覧から読む。
const readFields = async (scope: Scope, history = false) => ({
  fields: await Promise.all(
    FIELDS.map((t) => scope.getByTestId(t).textContent()),
  ),
  labels: history
    ? await scope.locator("[data-testid=explained-options] b").allTextContents()
    : (await scope.getByRole("button").allTextContents()).filter((t) =>
        OPTION_LABELS.includes(t),
      ),
  effects: await scope
    .locator(history ? ".hold-option-note" : "[data-testid=hold-option-effect]")
    .allTextContents(),
});

test("タスクの詳細: 答えを待つ問いに 4 つの欄が出て、全文と保留の番号は「詳しい記録」の外に出ない", async ({
  page,
}) => {
  await page.goto(taskUrl);
  const hold = page
    .getByTestId("task-hold-question")
    .getByTestId("explained-hold");
  await expect(hold.getByTestId("explained-happened")).toContainText(
    "この課題の作業 6 件のうち 5 件は終わっています",
  );
  await expect(hold.getByTestId("explained-assessment")).toHaveText(
    "ありません",
  );
  await expect(hold.getByTestId("hold-option-effect").first()).toHaveText(
    "落ちた原因を直してから検査をやり直す",
  );
  await expect(hold.getByRole("button", { name: "試験を直す" })).toBeVisible();
  const rest = await hold.evaluate((el) => {
    const c = el.cloneNode(true) as HTMLElement;
    c.querySelector("[data-testid=explained-record]")?.remove();
    return c.textContent ?? "";
  });
  for (const bad of [
    "task-quality.log",
    "H-213",
    "タスクの品質検査が落ちました",
  ])
    expect(rest).not.toContain(bad);
  await expect(hold.getByTestId("explained-record-body")).toHaveCount(0);
  await hold.getByTestId("explained-record-toggle").click();
  await expect(hold.getByTestId("explained-record-id")).toContainText("H-213");
  await expect(hold.getByTestId("explained-record-question")).toContainText(
    "task-quality.log",
  );
});

test("同じ 1 件の問いの 4 つの欄の文が、「あなた待ち」・課題の詳細・タスクの詳細で一致し、答えた後の履歴（課題の詳細・タスクの詳細）でも同じ", async ({
  page,
}) => {
  await page.goto("/?mock=explained#/a/alpha/waiting");
  const r = row(page, "C-28");
  await openWaitingRow(r);
  const waitingHold = r
    .getByTestId("explained-hold")
    .filter({ hasText: "この課題の作業 6 件" });
  const onWaiting = await readFields(waitingHold);
  expect(onWaiting.labels).toEqual(
    expect.arrayContaining(["試験を直す", "もう一度検査する", "やめる"]),
  );

  await page.goto("/?mock=explained#/a/alpha/challenges/C-28");
  const onChallenge = await readFields(
    page
      .getByTestId("explained-hold")
      .filter({ hasText: "この課題の作業 6 件" }),
  );
  await page.goto(taskUrl);
  const taskHold = page
    .getByTestId("task-hold-question")
    .getByTestId("explained-hold");
  const onTask = await readFields(taskHold);
  expect(onChallenge).toEqual(onWaiting);
  expect(onTask).toEqual(onWaiting);

  await taskHold.getByRole("button", { name: "もう一度検査する" }).click();
  await page.getByTestId("hold-confirm-send").click();
  await expect(page.getByTestId("explained-hold")).toHaveCount(0);

  // タスクの詳細の「問いと回答」の履歴
  const taskHistory = page
    .getByTestId("task-holds")
    .getByTestId("explained-history")
    .filter({ hasText: "この課題の作業 6 件" });
  await expect(taskHistory.getByTestId("explained-answer")).toHaveText(
    "回答: もう一度検査する",
  );
  const histTask = await readFields(taskHistory.first(), true);
  await expect(
    taskHistory.getByTestId("explained-record-toggle"),
  ).toBeVisible();
  await expect(taskHistory.getByTestId("explained-record-body")).toHaveCount(0);

  // 課題の詳細の履歴
  await page.goto("/?mock=explained#/a/alpha/challenges/C-28");
  const chHistory = page
    .getByTestId("explained-history")
    .filter({ hasText: "この課題の作業 6 件" })
    .first();
  await expect(chHistory.getByTestId("explained-answer")).toHaveText(
    "回答: もう一度検査する",
  );
  const histChallenge = await readFields(chHistory, true);
  expect(histChallenge.fields).toEqual(onWaiting.fields);
  expect(histTask.fields).toEqual(onWaiting.fields);
  expect(histChallenge.labels).toEqual(onWaiting.labels);
  expect(histTask.labels).toEqual(onWaiting.labels);
  expect(histChallenge.effects).toEqual(onWaiting.effects);
  expect(histTask.effects).toEqual(onWaiting.effects);
  expect(onWaiting.effects).toHaveLength(3);
});
