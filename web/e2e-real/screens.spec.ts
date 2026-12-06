import { type Locator, expect, test } from "@playwright/test";
import { BASE_URL_ENV } from "./global-setup";

// 会話の一覧・新しい会話・費用は見出しの ☰ のメニューの中。閉じていれば開いて返す。
async function menuItem(panel: Locator, name: string, exact = false) {
  const menu = panel.getByRole("toolbar", { name: "対話のメニュー" });
  if (!(await menu.isVisible()))
    await panel.getByRole("button", { name: "メニュー" }).click();
  return panel.getByRole("button", { name, exact });
}

// 本物の `flywheel serve` と種のストア（Go のテスト TestE2ESeed）で、画面が出そろった後の筋書きを確かめる。#813
// 種: C-1 計画の承認待ち（タスク 2 件・問い 2 件。2 件目だけ回答済み）・C-2 進行中（タスク 3 件）・C-3 対応待ち・C-4 完了、
// F-1 未・F-2 済み・F-3 捨てた（フォローアップ）。種の題名は internal/core/e2e_seed_test.go と同じにする。
// 試験は 1 つの serve と 1 つの種を共有する。計画の承認の試験だけが種を書き換えるので、最後に置く。
test.use({ baseURL: process.env[BASE_URL_ENV] });

const AGENT = "seed";

test("AC-440 #813: 本物の serve で、課題の画面に、種にした課題のタスクのツリーが出る", async ({
  page,
}) => {
  await page.goto(`/#/a/${AGENT}/challenges`);
  await expect(
    page.getByRole("heading", { name: "課題", exact: true }),
  ).toBeVisible();
  const frame = page
    .getByTestId("challenge-frame")
    .filter({ hasText: "進行中の課題" });
  await expect(frame).toBeVisible();
  const tree = frame.getByTestId("task-tree");
  await expect(tree).toBeVisible();
  // 進行中の課題のタスク 3 件
  for (const key of ["タスク a", "タスク b", "タスク c"]) {
    await expect(tree.getByText(key, { exact: false }).first()).toBeVisible();
  }
});

test("AC-441 #813: 本物の serve で、フォローアップの一覧に、種にしたフォローアップの題名が出る", async ({
  page,
}) => {
  await page.goto(`/#/a/${AGENT}/followups`);
  await expect(
    page.getByRole("heading", { name: "フォローアップ" }),
  ).toBeVisible();
  await expect(
    page.getByTestId("followup-row").filter({ hasText: "未のフォローアップ" }),
  ).toBeVisible();
  // 済みへ切り替えると、済みの題名が出る。切り替えの札は「済み（件数）」の形で、
  // 未の行をまとめて整理する「済みにする」のボタンと取り違えないよう、括弧まで合わせる。
  await page.getByRole("button", { name: /^済み（/ }).click();
  await expect(
    page
      .getByTestId("followup-row")
      .filter({ hasText: "済みのフォローアップ" }),
  ).toBeVisible();
  // 捨てたへ切り替えると、捨てた題名が出る
  await page.getByRole("button", { name: /^捨てた（/ }).click();
  await expect(
    page
      .getByTestId("followup-row")
      .filter({ hasText: "捨てたフォローアップ" }),
  ).toBeVisible();
});

test("AC-442 #813: 本物の serve で、「いま進められること」に、種にした計画の承認待ちの課題の題名が出る", async ({
  page,
}) => {
  await page.goto(`/#/a/${AGENT}/now`);
  await expect(
    page.getByRole("heading", { name: "いま進められること" }),
  ).toBeVisible();
  await expect(
    page
      .locator('[data-kind="plan_approval"]')
      .filter({ hasText: "計画の承認待ちの課題" }),
  ).toBeVisible();
});

test("#1604: 本物の serve で、課題の詳細は、詳細の API だけで回答済みの問いを「決めてほしいこと」から外す", async ({
  page,
  request,
}) => {
  const base = process.env[BASE_URL_ENV];
  const res = await request.get(
    `${base}/api/v1/workspaces/${AGENT}/challenges/C-1`,
  );
  expect(res.status()).toBe(200);
  const detail = (await res.json()) as {
    plans: {
      topics: { questions: { question: string; answer: unknown }[] }[];
    }[];
  };
  const qs = detail.plans[0]?.topics.flatMap((t) => t.questions) ?? [];
  expect(qs.map((q) => [q.question, q.answer !== null])).toEqual([
    ["どちらの案で進めますか", false],
    ["いつ始めますか", true],
  ]);

  const approvalRequests: string[] = [];
  page.on("request", (r) => {
    if (r.url().endsWith("/approval")) approvalRequests.push(r.url());
  });
  await page.goto(`/#/a/${AGENT}/challenges/C-1`);
  const issues = page.getByTestId("detail-issues");
  await expect(issues).toContainText("どちらの案で進めますか");
  await expect(issues).not.toContainText("いつ始めますか");
  expect(approvalRequests).toEqual([]);
});

test("#1560: 本物の serve で、設定の画面に、いま効いている設定が出て、編集の部品は無く、対話の欄で伝える案内がある", async ({
  page,
  request,
}) => {
  const res = await request.get(
    `${process.env[BASE_URL_ENV]}/api/v1/workspaces/${AGENT}/settings`,
  );
  expect(res.status()).toBe(200);
  expect(Object.keys(await res.json()).sort()).toEqual([
    "auto_cycle",
    "cycle_budget",
    "max_run_budget",
    "repos",
    "size_budgets",
  ]);
  await page.goto(`/#/a/${AGENT}/settings`);
  await expect(page.getByRole("heading", { name: "設定" })).toBeVisible();
  await expect(page.getByTestId("settings-cost")).toContainText("USD");
  await expect(page.getByTestId("settings-auto-cycle")).toBeVisible();
  await expect(page.getByTestId("settings-guide")).toContainText(
    "当面は右の対話の欄で伝えてください。",
  );
  const screen = page.getByTestId("settings-screen");
  await expect(screen.getByRole("button")).toHaveCount(0);
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

test("目標と優先度: 本物の serve で、優先度の API が状態つきで返り、画面に節の中身か「読めない・節が無い」の旨が出て、編集の部品は無い", async ({
  page,
  request,
}) => {
  const res = await request.get(
    `${process.env[BASE_URL_ENV]}/api/v1/workspaces/${AGENT}/priorities`,
  );
  expect(res.status()).toBe(200);
  const json = await res.json();
  expect(Object.keys(json).sort()).toEqual(["body", "heading", "state"]);
  expect(["ok", "no_section", "unreadable"]).toContain(json.state);
  await page.goto(`/#/a/${AGENT}/goals`);
  await expect(
    page.getByRole("heading", { name: "目標と優先度", level: 2 }),
  ).toBeVisible();
  const shown = {
    ok: "goals-priorities",
    no_section: "goals-no-section",
    unreadable: "goals-unreadable",
  }[json.state as "ok" | "no_section" | "unreadable"];
  await expect(page.getByTestId(shown)).toBeVisible();
  await expect(page.getByTestId("goals-guide")).toContainText(
    "当面は右の対話の欄で伝えてください。",
  );
  const screen = page.getByTestId("goals-screen");
  await expect(screen.getByRole("button")).toHaveCount(0);
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

// 種を書き換える（C-1 が進行中になる）ので、最後に置く
test("#1055: 本物の serve で、対話の欄の「新しい会話」が 204（本文なし）で成功し、欄にエラーが出ない", async ({
  page,
}) => {
  await page.goto(`/#/a/${AGENT}/challenges`);
  const panel = page.getByTestId("chat-panel");
  await expect(panel).toBeVisible();
  const done = page.waitForResponse(
    (r) =>
      r.url().endsWith(`/api/v1/workspaces/${AGENT}/chat/new`) &&
      r.request().method() === "POST",
  );
  await (await menuItem(panel, "新しい会話")).click();
  expect((await done).status()).toBe(204);
  await expect(panel.getByTestId("chat-error")).toHaveCount(0);
});

test("AC-352 #813: 本物の serve で、計画の承認の画面の「承認」を押すと、課題が進行中（in_progress）になる", async ({
  page,
  request,
}) => {
  const base = process.env[BASE_URL_ENV];
  const stateOf = async () => {
    const res = await request.get(
      `${base}/api/v1/workspaces/${AGENT}/challenges/C-1`,
    );
    expect(res.status()).toBe(200);
    return ((await res.json()) as { challenge: { status: string } }).challenge
      .status;
  };
  expect(await stateOf()).toBe("awaiting_plan_approval");

  await page.goto(`/#/a/${AGENT}/challenges/C-1/approve-plan`);
  await expect(
    page.getByRole("heading", { name: /^計画の承認: / }),
  ).toBeVisible();
  await page.getByRole("button", { name: "承認", exact: true }).click();
  await expect(page.getByText("承認しました。")).toBeVisible();
  expect(await stateOf()).toBe("in_progress");
});
