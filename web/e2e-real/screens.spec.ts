import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { type Locator, expect, test } from "@playwright/test";
import { waitingRowsWithIds } from "../e2e/waitingIds";
import type { ListCardResponse } from "../src/api/types.gen.ts";
import { BASE_URL_ENV, WORKSPACE_ENV } from "./global-setup";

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
  // C-2 を前提にする課題にも同じリンクが出るので、枠の見出しにある課題自身のリンクで特定する。
  const frame = page.getByTestId("challenge-frame").filter({
    has: page
      .getByRole("heading", { level: 3 })
      .getByRole("link", { name: "進行中の課題", exact: true }),
  });
  await expect(frame).toHaveCount(1);
  await expect(frame).toBeVisible();
  await expect(
    frame
      .getByRole("heading", { level: 3 })
      .getByRole("link", { name: "進行中の課題", exact: true }),
  ).toHaveAttribute("href", `#/a/${AGENT}/challenges/C-2`);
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

test("#1560: 本物の serve で、設定の画面に、いま効いている設定が出て、編集は 3 欄だけで、ほかは対話の欄の案内がある", async ({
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
    "version",
  ]);
  await page.goto(`/#/a/${AGENT}/settings`);
  await expect(page.getByRole("heading", { name: "設定" })).toBeVisible();
  await expect(page.getByTestId("settings-cost")).toContainText("USD");
  await expect(page.getByTestId("settings-auto-cycle")).toBeVisible();
  await expect(page.getByTestId("settings-guide")).toContainText(
    "ほかの設定は右の対話の欄で伝えてください。",
  );
  const screen = page.getByTestId("settings-screen");
  await expect(screen.getByRole("button", { name: "編集" })).toHaveCount(2);
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

// 種のワークスペースを一時的に Git の作業ツリーにし、決まった中身の agent.json をコミットする。
// 返す restore は、agent.json を元に戻し（無かったなら消し）、.git を消す（後の試験は同じ種を使う）。
function gitWorkspaceWithAgent(content: string) {
  const ws = process.env[WORKSPACE_ENV] ?? "";
  const agent = join(ws, ".flywheel", "agent.json");
  const original = existsSync(agent) ? readFileSync(agent, "utf8") : null;
  const git = (...args: string[]) =>
    execFileSync("git", args, { cwd: ws, encoding: "utf8" }).trim();
  writeFileSync(agent, content);
  git("init", "-q");
  // コミットするのは serve の中の git なので、名乗りはリポジトリの設定に置く
  git("config", "user.name", "e2e");
  git("config", "user.email", "e2e@example.com");
  git("config", "commit.gpgsign", "false");
  git("add", "-f", ".flywheel/agent.json");
  git("commit", "-q", "-m", "base");
  writeFileSync(join(ws, "unrelated.txt"), "手元の別の変更\n");
  return {
    git,
    agentText: () => readFileSync(agent, "utf8"),
    restore: () => {
      if (original === null) rmSync(agent, { force: true });
      else writeFileSync(agent, original);
      rmSync(join(ws, "unrelated.txt"), { force: true });
      rmSync(join(ws, ".git"), { recursive: true, force: true });
    },
  };
}

test("#1581: 本物の serve で、設定の保存は agent.json のその欄だけを書き換えてそのファイルだけをコミットし、経路 ui で記録される。0 の上限は断られ、別の経路で先に変わっていれば上書きしない", async ({
  page,
}) => {
  const base = process.env[BASE_URL_ENV];
  const api = `${base}/api/v1/workspaces/${AGENT}/settings`;
  const read = async () =>
    (await (await page.request.get(api)).json()) as {
      cycle_budget: { usd: number };
      max_run_budget: { usd: number };
      version: string;
    };
  const before =
    '{\n  "version": 1,\n  "auto_cycle": true,\n  "cycle_budget_usd": 300,\n  "rework_limit": 3\n}\n';
  const ws = gitWorkspaceWithAgent(before);
  try {
    await page.goto(`/#/a/${AGENT}/settings`);
    const budgets = page.getByTestId("settings-block-budgets");
    const input = page.getByLabel("サイクル 1 回の上限（USD）");

    await budgets.getByRole("button", { name: "編集" }).click();
    await input.fill("0");
    await budgets.getByRole("button", { name: "保存" }).click();
    await expect(page.getByTestId("settings-error")).toContainText(
      "0 より大きい数",
    );
    expect(ws.agentText()).toBe(before);

    await input.fill("123");
    await budgets.getByRole("button", { name: "保存" }).click();
    await expect(page.getByTestId("settings-notice")).toHaveText(
      "保存しました。",
    );
    expect(ws.agentText()).toBe(before.replace("300", "123"));
    expect(ws.git("show", "--name-only", "--format=", "HEAD")).toBe(
      ".flywheel/agent.json",
    );
    expect(ws.git("rev-list", "--count", "HEAD")).toBe("2");
    expect(ws.git("status", "--porcelain", "--", "unrelated.txt")).toBe(
      "?? unrelated.txt",
    );
    const log = (await (
      await page.request.get(`${base}/api/v1/workspaces/${AGENT}/log`)
    ).json()) as {
      activities: {
        entity: string;
        channel: string;
        before: unknown;
        after: unknown;
      }[];
    };
    expect(
      log.activities.filter((a) => a.entity === "settings").at(-1),
    ).toMatchObject({
      channel: "ui",
      before: { cycle_budget_usd: 300 },
      after: { cycle_budget_usd: 123 },
    });

    // 画面が編集を始めた後に、別の経路（同じ API）で先に変える。
    await expect(page.getByTestId("settings-cost")).toContainText("123 USD");
    await budgets.getByRole("button", { name: "編集" }).click();
    const token = await page
      .locator('meta[name="flywheel-csrf"]')
      .getAttribute("content");
    const other = await page.request.post(api, {
      headers: { "X-Flywheel-CSRF": token ?? "" },
      data: {
        max_run_budget_usd: 45,
        expected_version: (await read()).version,
      },
    });
    expect(other.status()).toBe(200);
    await input.fill("999");
    await budgets.getByRole("button", { name: "保存" }).click();
    await expect(page.getByTestId("settings-error")).toContainText(
      "読み直して",
    );
    const now = await read();
    expect([now.cycle_budget.usd, now.max_run_budget.usd]).toEqual([123, 45]);
  } finally {
    ws.restore();
  }
});

test("#1551: 本物の serve のあなた待ちに計画・問いが出て、件数と行き先が一致する", async ({
  page,
}) => {
  await page.goto(`/#/a/${AGENT}/waiting`);
  const rows = page.getByTestId("waiting-rows");
  await expect(rows.locator(":scope > li")).toHaveCount(6);
  await expect(
    page.getByRole("heading", { name: "あなた待ち 6 件" }),
  ).toBeVisible();
  await expect(
    page
      .getByRole("navigation", { name: "エージェント" })
      .getByTestId("waiting-count"),
  ).toHaveText("6");
  // #1553 の種の追加分（C-6・C-9・スロット2件）も判断待ちに含まれる。
  await expect(rows.locator('[data-kind="answer"]')).toHaveCount(2);
  await expect(rows.locator('[data-kind="completion_approval"]')).toHaveCount(
    1,
  );
  await expect(rows.locator('[data-kind="plan_approval"]')).toHaveCount(1);
  await expect(rows.locator('[data-kind="slot"]')).toHaveCount(2);
  await rows.getByRole("link", { name: "どちらの案で進めますか" }).click();
  await expect(page).toHaveURL(/#\/a\/seed\/challenges\/C-3\/tasks\/T-\d+$/);
  await page.goBack();
  await rows.getByRole("link", { name: "計画の承認待ちの課題" }).click();
  await expect(page).toHaveURL(/#\/a\/seed\/challenges\/C-1\/approve-plan$/);
  await expect(
    page.getByRole("heading", { name: /^計画の承認:/ }),
  ).toBeVisible();
  // #1557: 行を開くと、本物の承認の要約から中身が出て、そこでだけ「承認」が押せる（押さない。種は最後の試験が使う）
  await page.goBack();
  const planRow = rows.locator('[data-kind="plan_approval"]');
  await expect(planRow.getByRole("button", { name: "承認" })).toHaveCount(0);
  await planRow.getByRole("button", { name: "開く" }).click();
  await expect(planRow.getByTestId("plan-panel")).toContainText("費用の上限");
  await expect(planRow.getByRole("button", { name: "承認" })).toBeVisible();
  // 問いの行を開くと、ボタンで選べる選択肢のボタンか「対話の欄で答える」が出る
  const answerRow = rows.locator('[data-kind="answer"]').first();
  await answerRow.getByRole("button", { name: "開く" }).click();
  await expect(answerRow.getByTestId("now-answer")).toBeVisible();
});

test("#1553: 本物の serve の課題の区分・件数・詳細・最近の完了・あなた待ちの集合が対応する", async ({
  page,
  request,
}) => {
  await page.goto(`/#/a/${AGENT}/work`);
  const root = page.getByTestId("work-screen");
  await expect(root.locator("[data-work-category]")).toHaveCount(5);
  const expected = [
    ["in_progress", ["C-2"]],
    ["stopped", []],
    ["awaiting_human", ["C-1", "C-3", "C-11"]],
    ["queued", ["C-5"]],
    ["unknown", ["C-6"]],
  ] as const;
  const groupIds = async (category: string) =>
    root
      .locator(`[data-work-category="${category}"] [data-work-id]`)
      .evaluateAll((els) =>
        els.map((el) => el.getAttribute("data-work-id") as string),
      );
  for (const [category, ids] of expected) {
    await expect(
      root.locator(`[data-work-category="${category}"] .work-count`),
    ).toHaveText(String(ids.length));
    expect(await groupIds(category)).toEqual(ids);
  }
  await expect(root).toContainText("AI が計画を作っているもの 1 件");
  await expect(root).toContainText("完了確認を待っているもの 1 件");
  await expect(root).toContainText("AI からは進めないもの 1 件");
  const recent = root.getByTestId("work-recent");
  await expect(recent.locator("summary")).toHaveText("最近の完了 1 件");
  await recent.locator("summary").click();
  await expect(recent.getByRole("link")).toHaveText("C-4 完了した課題");

  const waiting = await groupIds("awaiting_human");
  const unknown = await groupIds("unknown");
  expect(unknown).toContain("C-6");
  await page
    .getByRole("navigation", { name: "画面" })
    .getByRole("link", { name: "あなた待ち" })
    .click();
  const list = page.getByTestId("waiting-rows");
  await expect(list).toBeVisible();
  const response = await request.get(
    `${process.env[BASE_URL_ENV]}/api/v1/workspaces/${AGENT}/challenges`,
  );
  expect(response.status()).toBe(200);
  const { challenges } = (await response.json()) as ListCardResponse;
  const rows = await waitingRowsWithIds(list, challenges);
  expect(rows.some((r) => r.kind === "answer" && r.ids.includes("C-6"))).toBe(
    true,
  );
  expect(rows.filter((r) => r.kind === "slot")).toEqual([
    { kind: "slot", slotId: "SL-1", ids: ["C-11"] },
    { kind: "slot", slotId: "SL-2", ids: [] },
  ]);
  expect(rows.filter((r) => r.ids.includes("C-11")).map((r) => r.kind)).toEqual(
    ["slot"],
  );
  const completion = new Set(
    rows.filter((r) => r.kind === "completion_approval").flatMap((r) => r.ids),
  );
  expect(completion.has("C-9")).toBe(true);
  const actionable = new Set(
    rows
      .flatMap((r) => r.ids)
      .filter((id) => !completion.has(id) && id !== "C-6"),
  );
  expect([...actionable].sort()).toEqual(waiting.sort());
  await page
    .getByRole("navigation", { name: "画面" })
    .getByRole("link", { name: "仕事の状態" })
    .click();
  await root.locator('[data-work-id="C-2"]').click();
  await expect(page).toHaveURL(/#\/a\/seed\/challenges\/C-2$/);
  await expect(page.getByTestId("detail-title")).toContainText("進行中の課題");
});

test("目標と優先度: 本物の serve で、優先度の API が状態つきで返り、画面に節の中身か「読めない・節が無い」の旨が出て、目標のフォームは閉じている", async ({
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
  await expect(page.getByTestId("goals-add")).toBeVisible();
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

// 画面のフォームの書き込みを本物の serve に向けて確かめる。目標は種に無いので、足すところから始める。
test("目標と優先度: 本物の serve で、フォームから足す・直す・取り下げると API の読み取りに反映され、別の経路で先に変わっていれば上書きせずに知らせる", async ({
  page,
}) => {
  const base = process.env[BASE_URL_ENV];
  const goalsApi = `${base}/api/v1/workspaces/${AGENT}/goals`;
  const listed = async () =>
    (await (await page.request.get(`${goalsApi}?status=all`)).json()) as {
      goals: {
        id: string;
        statement: string;
        status: string;
        due_date: string | null;
      }[];
    };
  await page.goto(`/#/a/${AGENT}/goals`);
  await page.getByTestId("goals-add").click();
  const form = page.getByTestId("goals-form");
  await form.getByLabel("目標").fill("画面から足した目標");
  await form.getByLabel("期限").fill("2027-09-30");
  await form.getByRole("button", { name: "保存" }).click();
  await expect(form).toHaveCount(0);
  const item = page
    .getByTestId("goals-item")
    .filter({ hasText: "画面から足した目標" });
  await expect(item).toContainText("2027-09-30");
  const added = (await listed()).goals.find(
    (g) => g.statement === "画面から足した目標",
  );
  expect(added?.status).toBe("active");

  // 直す: 保存で API の読み取りも変わる
  await item.getByRole("button", { name: /を編集$/ }).click();
  await form.getByLabel("目標").fill("画面で直した目標");
  await form.getByLabel("期限").fill("");
  await form.getByRole("button", { name: "保存" }).click();
  await expect(form).toHaveCount(0);
  const edited = (await listed()).goals.find((g) => g.id === added?.id);
  expect(edited).toMatchObject({
    statement: "画面で直した目標",
    due_date: null,
  });

  // 別の経路で先に変わっていたら、上書きせずに知らせ、入力を残す
  const row = page
    .getByTestId("goals-item")
    .filter({ hasText: "画面で直した目標" });
  await row.getByRole("button", { name: /を編集$/ }).click();
  const csrf = await page
    .locator('meta[name="flywheel-csrf"]')
    .getAttribute("content");
  const current = await (await page.request.get(goalsApi)).json();
  const cur = current.goals.find((g: { id: string }) => g.id === added?.id);
  const other = await page.request.post(`${goalsApi}/${added?.id}/edit`, {
    headers: { "X-Flywheel-CSRF": csrf ?? "" },
    data: {
      statement: "別の経路で直した目標",
      due_date: "",
      expected_updated_at: cur.updated_at,
    },
  });
  expect(other.status()).toBe(200);
  await form.getByLabel("目標").fill("自分の入力");
  await form.getByRole("button", { name: "保存" }).click();
  await expect(page.getByTestId("goals-form-error")).toContainText(
    "上書きしていません",
  );
  await expect(form.getByLabel("目標")).toHaveValue("自分の入力");
  expect(
    (await listed()).goals.find((g) => g.id === added?.id)?.statement,
  ).toBe("別の経路で直した目標");

  // キャンセルして開き直し、最新の内容を取り下げる
  await form.getByRole("button", { name: "キャンセル" }).click();
  await expect(
    page.getByTestId("goals-item").filter({ hasText: "別の経路で直した目標" }),
  ).toHaveCount(1);
  await page
    .getByTestId("goals-item")
    .filter({ hasText: "別の経路で直した目標" })
    .getByRole("button", { name: /を編集$/ })
    .click();
  await form.getByRole("button", { name: "削除" }).click();
  await expect(form).toHaveCount(0);
  expect((await listed()).goals.find((g) => g.id === added?.id)?.status).toBe(
    "withdrawn",
  );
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

// 種を書き換える（C-9 の完了を差し戻す）ので、後ろに置く
test("#1574: 本物の serve で、課題の詳細の頭の「差し戻す」を押すと、理由つきの差し戻しが経路 ui で記録される", async ({
  page,
  request,
  baseURL,
}) => {
  const base = baseURL ?? "";
  await page.goto(`/#/a/${AGENT}/challenges/C-9`);
  const waiting = page.getByTestId("detail-waiting");
  const button = waiting.getByRole("button", { name: "差し戻す" });
  await expect(button).toBeDisabled();
  await waiting.getByLabel("差し戻しの理由").fill("E2E の差し戻しの理由");
  // 画面が読んだ版が古い要求は、本物の serve が断り、何も記録しない（送る版だけを 1 回ずらす）
  const detailURL = `${base}/api/v1/workspaces/${AGENT}/challenges/C-9`;
  const before = await (await request.get(detailURL)).json();
  await page.route(
    "**/challenges/C-9/reject",
    async (route) => {
      const sent = route.request().postDataJSON();
      await route.continue({
        postData: JSON.stringify({ ...sent, version: sent.version + 100 }),
      });
    },
    { times: 1 },
  );
  await button.click();
  await expect(
    waiting.getByText("承認の対象が更新されていました。"),
  ).toBeVisible();
  const refused = await (await request.get(detailURL)).json();
  expect(refused.challenge.status).toBe("awaiting_completion_approval");
  expect(refused.approvals).toEqual(before.approvals);
  await button.click();
  await expect(page.getByTestId("completion-rejected")).toContainText(
    "完了を差し戻しました。",
  );
  const res = await request.get(
    `${base}/api/v1/workspaces/${AGENT}/challenges/C-9`,
  );
  const body = await res.json();
  expect(body.challenge.status).not.toBe("awaiting_completion_approval");
  expect(body.approvals.at(-1)).toMatchObject({
    decision: "rejected",
    reason: "E2E の差し戻しの理由",
    channel: "ui",
  });
  const log = await (
    await request.get(`${base}/api/v1/workspaces/${AGENT}/log?challenge=C-9`)
  ).json();
  expect(log.activities).toContainEqual(
    expect.objectContaining({ action: "reject", channel: "ui" }),
  );
});

// 種を書き換える（C-8 に計画を足して提案にし、見送る）ので、後ろに置く
test("#1575: 本物の serve で、あなた待ちの提案の「見送り」を押すと、経路 ui の passed の記録になり、課題は分類済・P4 になる", async ({
  page,
  request,
  baseURL,
}) => {
  const base = baseURL ?? "";
  const workspace = process.env[WORKSPACE_ENV] ?? "";
  const planFile = join(workspace, "..", "pass-plan.txt");
  writeFileSync(planFile, "見送る提案の計画");
  execFileSync(resolve(import.meta.dirname, "..", "..", "build", "flywheel"), [
    "plan",
    "C-8",
    "--file",
    planFile,
    "--workspace",
    workspace,
  ]);
  const detailURL = `${base}/api/v1/workspaces/${AGENT}/challenges/C-8`;
  const before = await (await request.get(detailURL)).json();
  expect(before.challenge.status).toBe("awaiting_plan_approval");

  await page.goto(`/#/a/${AGENT}/waiting`);
  const row = page
    .getByTestId("waiting-rows")
    .locator(":scope > li")
    .filter({ hasText: "AI からは進めない課題" });
  await row.getByRole("button", { name: "開く" }).click();
  await expect(row.getByRole("button", { name: "採用" })).toBeVisible();
  await expect(row.getByRole("button", { name: "却下" })).toHaveCount(0);
  // 画面が読んだ版が古い要求は、本物の serve が断り、何も記録しない（送る版だけを 1 回ずらす）
  await page.route(
    "**/challenges/C-8/pass",
    async (route) => {
      const sent = route.request().postDataJSON();
      await route.continue({
        postData: JSON.stringify({ ...sent, version: sent.version + 100 }),
      });
    },
    { times: 1 },
  );
  await row.getByRole("button", { name: "見送り" }).click();
  await expect(row.getByText("もう一度見送ってください")).toBeVisible();
  const refused = await (await request.get(detailURL)).json();
  expect(refused.challenge.status).toBe("awaiting_plan_approval");
  expect(refused.approvals).toEqual(before.approvals);

  await row.getByRole("button", { name: "見送り" }).click();
  await expect(page.getByTestId("waiting-done")).toContainText(
    "を見送りました。",
  );
  await expect(row).toHaveCount(0);
  const body = await (await request.get(detailURL)).json();
  expect(body.challenge).toMatchObject({
    status: "classified",
    priority: "P4",
  });
  expect(body.approvals.at(-1)).toMatchObject({
    kind: "plan",
    decision: "passed",
    reason: null,
    channel: "ui",
  });
  const log = await (
    await request.get(`${base}/api/v1/workspaces/${AGENT}/log?challenge=C-8`)
  ).json();
  expect(log.activities).toContainEqual(
    expect.objectContaining({ action: "pass", channel: "ui" }),
  );
});
