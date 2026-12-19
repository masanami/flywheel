import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { type Locator, expect, test } from "@playwright/test";
import { openWaitingRow, waitingRowsWithIds } from "../e2e/waitingIds";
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
// 種: C-1 計画の承認待ち（タスク 2 件・問い 2 件。2 件目だけ回答済み）・C-2 進行中（タスク 3 件）・C-3 対応待ち・C-4 完了。種の題名は internal/core/e2e_seed_test.go と同じにする。
// 試験は 1 つの serve と 1 つの種を共有する。計画の承認の試験だけが種を書き換えるので、最後に置く。
test.use({ baseURL: process.env[BASE_URL_ENV] });

const AGENT = "seed";

test("AC-440 #813: 本物の serve で、課題の詳細に、種にした課題のタスクの一覧が出る", async ({
  page,
}) => {
  await page.goto(`/#/a/${AGENT}/work`);
  await page.getByRole("link", { name: "進行中の課題" }).first().click();
  await expect(page).toHaveURL(new RegExp(`#/a/${AGENT}/challenges/C-2$`));
  // #1782: タスクはツリーをやめて 1 タスク 1 行の一覧にした
  const tree = page.getByTestId("task-rows");
  await expect(tree).toBeVisible();
  // 進行中の課題のタスク 3 件
  for (const key of ["タスク a", "タスク b", "タスク c"]) {
    await expect(tree.getByText(key, { exact: false }).first()).toBeVisible();
  }
});

test("AC-442 #813: 本物の serve で、「あなた待ち」に、種にした計画の承認待ちの課題の題名が出る", async ({
  page,
}) => {
  await page.goto(`/#/a/${AGENT}/waiting`);
  await expect(
    page
      .getByTestId("waiting-rows")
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

  // 判断の箱は件数のために承認の要約を読むようになった。問いの節は詳細の API の値だけで作る。
  await page.goto(`/#/a/${AGENT}/challenges/C-1`);
  const issues = page.getByTestId("detail-decide");
  await expect(issues).toContainText("どちらの案で進めますか");
  await expect(issues).not.toContainText("いつ始めますか");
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
    "autonomy",
    "cycle_budget",
    "max_run_budget",
    "proposal_limit",
    "repos",
    "size_budgets",
    "version",
  ]);
  await page.goto(`/#/a/${AGENT}/settings`);
  await expect(page.getByRole("heading", { name: "設定" })).toBeVisible();
  await expect(page.getByTestId("settings-cost")).toContainText("USD");
  await expect(page.getByTestId("settings-auto-cycle")).toBeVisible();
  await expect(page.getByTestId("settings-proposal-limit")).toBeVisible();
  await expect(page.getByTestId("settings-guide")).toContainText(
    "ほかの設定は右の対話の欄で伝えてください。",
  );
  const screen = page.getByTestId("settings-screen");
  await expect(screen.getByRole("button", { name: "編集" })).toHaveCount(3);
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

// 作業ログは、画面の API には出さない（#1659）。CLI の `flywheel log [<課題>] --json` で読む（本物のストアの記録）。
function activityLog(challenge?: string): {
  activities: {
    action: string;
    channel: string;
    entity: string;
    before: unknown;
    after: unknown;
  }[];
} {
  const args = ["log", ...(challenge ? [challenge] : []), "--json"];
  return JSON.parse(
    execFileSync(
      resolve(import.meta.dirname, "..", "..", "build", "flywheel"),
      [...args, "--workspace", process.env[WORKSPACE_ENV] ?? ""],
      { encoding: "utf8" },
    ),
  );
}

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
    const log = activityLog();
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
  await expect(rows.locator(":scope > li")).toHaveCount(7);
  await expect(
    page.getByRole("heading", { name: "あなた待ち 7 件" }),
  ).toBeVisible();
  await expect(
    page
      .getByRole("navigation", { name: "エージェント" })
      .getByTestId("waiting-count"),
  ).toHaveText("7");
  // #1553 の種の追加分（C-6・C-9・スロット2件）も判断待ちに含まれる。
  await expect(rows.locator('[data-kind="answer"]')).toHaveCount(2);
  await expect(rows.locator('[data-kind="completion_approval"]')).toHaveCount(
    1,
  );
  await expect(rows.locator('[data-kind="plan_approval"]')).toHaveCount(2);
  await expect(rows.locator('[data-kind="slot"]')).toHaveCount(2);
  // C-3 の種はタイトルなし。タスクの代替見出しで開き、本文とは別のリンクで移動する。
  const taskQuestionRow = rows.locator(
    '[data-kind="answer"][data-challenge-id="C-3"]',
  );
  await expect(taskQuestionRow.locator(".waiting-title")).toHaveText(
    /^タスク T-\d+ の問い$/,
  );
  const question = taskQuestionRow.getByText("どちらの案で進めますか", {
    exact: true,
  });
  await expect(question).toHaveCount(0);
  await openWaitingRow(taskQuestionRow);
  await expect(question).toBeVisible();
  await taskQuestionRow
    .getByRole("link", { name: /^タスク T-\d+ の詳細$/ })
    .click();
  await expect(page).toHaveURL(/#\/a\/seed\/challenges\/C-3\/tasks\/T-\d+$/);
  await page.goBack();
  const planLinkRow = rows
    .locator(":scope > li")
    .filter({ hasText: "計画の承認待ちの課題" });
  await openWaitingRow(planLinkRow);
  await planLinkRow.getByRole("link", { name: "詳細" }).click();
  await expect(page).toHaveURL(/#\/a\/seed\/challenges\/C-1$/);
  await expect(page.getByTestId("detail-plan-panel")).toBeVisible();
  await expect(page.getByTestId("plan-panel-question-count")).toBeVisible();
  // #1557: 行を開くと、本物の承認の要約から中身が出て、そこでだけ「承認」が押せる（押さない。種は最後の試験が使う）
  await page.goBack();
  const planRow = rows
    .locator('[data-kind="plan_approval"]')
    .filter({ hasText: "計画の承認待ちの課題" });
  // 開いたままの行は閉じてから、開くまで「承認」が無いことを見る。
  // 行の見出し（ボタン）の名前は種類の札「計画の承認」を含むので、語の一致は exact で見る（#1770 の後）
  await page.reload();
  await expect(
    planRow.getByRole("button", { name: "承認", exact: true }),
  ).toHaveCount(0);
  await openWaitingRow(planRow);
  // 要約は規模の 1 行（上限の額を含む）。「費用の上限」の行は詳細ページへ移った。この計画は違う点が書かれていないので、確かめられていない旨が出る
  await expect(planRow.getByTestId("plan-panel-scale-line")).toContainText(
    "上限",
  );
  await expect(planRow.getByTestId("plan-panel-differences")).toContainText(
    "依頼との違いは確かめられていません。",
  );
  await expect(planRow.getByTestId("plan-panel-approve")).toBeVisible();
  // 問いの行を開くと、ボタンで選べる選択肢のボタンか「対話の欄で答える」が出る
  const answerRow = rows.locator('[data-kind="answer"]').first();
  await openWaitingRow(answerRow);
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
    ["awaiting_human", ["C-1", "C-3", "C-11", "C-12"]],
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
  await expect(recent.getByRole("link")).toHaveText("完了した課題");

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
  // 案内の枠は末尾の注記 1 つにまとめた（#1768）。mock の E2E（e2e/goals.spec.ts）と同じ語で見る
  await expect(page.getByTestId("goals-note")).toContainText(
    "右の対話の欄で伝えて",
  );
  const screen = page.getByTestId("goals-screen");
  await expect(page.getByTestId("goals-add")).toBeVisible();
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

// 画面のフォームの書き込みを本物の serve に向けて確かめる。目標は種に無いので、足すところから始める。
test("目標と優先度: 本物の serve で、フォームから足す・直す・理由を書いて取り下げると API の読み取りに反映され、別の経路で先に変わっていれば上書きせずに知らせる", async ({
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
  // 「取り下げ」は理由の欄を開くだけ。「取り下げる」で確定するまで取り下げない（#1652）
  await form.getByRole("button", { name: "取り下げ", exact: true }).click();
  const withdraw = page.getByTestId("goals-withdraw");
  await expect(withdraw).toBeVisible();
  expect((await listed()).goals.find((g) => g.id === added?.id)?.status).toBe(
    "active",
  );
  await withdraw.getByRole("textbox").fill("方針が変わったため");
  await withdraw
    .getByRole("button", { name: "取り下げる", exact: true })
    .click();
  await expect(form).toHaveCount(0);
  expect((await listed()).goals.find((g) => g.id === added?.id)?.status).toBe(
    "withdrawn",
  );
});

// 種を書き換える（C-1 が進行中になる）ので、最後に置く
test("フロー: 本物の serve で、デフォルトのフローの「複製」を 2 回押すと、カスタムの欄に新しい行が派生元つきで並び、一時のワークスペースに定義とプロンプトが置かれる", async ({
  page,
}) => {
  const ws = process.env[WORKSPACE_ENV] ?? "";
  await page.goto(`/#/a/${AGENT}/flows`);
  // 先頭の行が複製できない定義（検査を通らない・読めない）のこともあるので、「複製」ボタンのある行を選ぶ（名前は決め打ちにしない）。
  const defaultRows = page
    .getByTestId("flow-group-default")
    .getByTestId("flow-row");
  const copyableRow = defaultRows
    .filter({ has: page.getByTestId("flow-copy") })
    .first();
  // 一覧が出るまで待つ。claude-harness のプラグインが入っていない環境（CI の e2e-real など）では、どの定義も検査できず「複製」が出ないので、
  // この試験は実行できない（複製の API の試験は internal/server・internal/flow が行い、画面の振る舞いは web/e2e が確かめる）。
  await expect(page.getByTestId("flow-group-default")).toBeVisible();
  await expect(page.getByTestId("flow-group-custom")).toBeVisible();
  await expect(page.getByTestId("flows-error")).toHaveCount(0);
  const copyableCount = await page
    .getByTestId("flow-row")
    .filter({ has: page.getByTestId("flow-copy") })
    .count();
  test.skip(
    copyableCount === 0,
    "プラグインが無い環境では定義を検査できず、複製できる行が無い",
  );
  await expect(copyableRow).toBeVisible();
  const sourceName = await copyableRow.getAttribute("data-flow");
  expect(sourceName).toBeTruthy();
  // 複製の後の読み直しで行の並びが変わっても、同じ元の行を押す
  const row = defaultRows.and(page.locator(`[data-flow="${sourceName}"]`));
  const made: string[] = [];
  for (let i = 0; i < 2; i++) {
    await row.getByTestId("flow-copy").click();
    const link = page.getByTestId("flow-copy-link");
    await expect(link).toBeVisible();
    const href = (await link.getAttribute("href")) ?? "";
    const name = decodeURIComponent(href.split("/").pop() ?? "");
    expect(made).not.toContain(name);
    made.push(name);
    await expect(page.getByTestId("flow-copy-done")).toContainText(
      `置き場所: カスタム（${AGENT}）`,
    );
    await expect(
      page
        .getByTestId("flow-copy-notice")
        .getByRole("button", { name: /対話の欄で伝える/ }),
    ).toBeVisible();
    await expect(page.getByTestId("flow-command")).toHaveCount(0);
    await expect(
      page
        .getByTestId("flow-group-custom")
        .locator(`[data-testid="flow-row"][data-flow="${name}"]`)
        .getByTestId("flow-derived"),
    ).toContainText(sourceName ?? "");
    // 表示名は「<元の表示名> のコピー」「… のコピー 2」
    await expect(
      page
        .getByTestId("flow-group-custom")
        .locator(`[data-testid="flow-row"][data-flow="${name}"]`)
        .getByTestId("flow-name"),
    ).toHaveText(i === 0 ? /のコピー$/ : /のコピー 2$/);
  }
  // 系統樹で、どちらも元と線でつながる
  await page
    .getByTestId("flow-view-switch")
    .getByRole("button", { name: "系統樹" })
    .click();
  for (const name of made) {
    await expect(
      page
        .locator(`[data-testid="flow-tree-item"][data-flow="${sourceName}"]`)
        .locator(`[data-testid="flow-tree-item"][data-flow="${name}"]`),
    ).toHaveAttribute("data-line", "true");
  }
  // 一時のワークスペースに、定義（フォルダー）とプロンプトの控えが置かれる（実物のワークスペースには書かない）
  for (const name of made) {
    const dir = join(ws, ".flywheel", "flows", name);
    expect(existsSync(dir)).toBe(true);
    expect(existsSync(join(dir, "flow.yaml"))).toBe(true);
    expect(existsSync(join(dir, "prompts"))).toBe(true);
  }
});

test("#1055: 本物の serve で、対話の欄の「新しい会話」が 204（本文なし）で成功し、欄にエラーが出ない", async ({
  page,
}) => {
  await page.goto(`/#/a/${AGENT}/waiting`);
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

test("AC-352 #813: 本物の serve で、課題の詳細の計画の部品の「承認」を押すと、課題が進行中（in_progress）になる", async ({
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

  await page.goto(`/#/a/${AGENT}/challenges/C-1`);
  await page.getByTestId("plan-panel-approve").click();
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
  await expect(page.getByTestId("operation-text")).toContainText(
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
  const log = activityLog("C-9");
  expect(log.activities).toContainEqual(
    expect.objectContaining({ action: "reject", channel: "ui" }),
  );
});

// 種を書き換える（C-12 の提案を見送る）ので、後ろに置く。提案は種で用意する（internal/core/e2e_seed_test.go の C-12）。
// 手で書いた計画の版（flywheel plan <C-ID> --file）は、#1648 から「提案」と表示しないので、試験の中では作れない。
test("#1575: 本物の serve で、あなた待ちの提案の「見送り」を押すと、経路 ui の passed の記録になり、課題は分類済・P4 になる", async ({
  page,
  request,
  baseURL,
}) => {
  const base = baseURL ?? "";
  const detailURL = `${base}/api/v1/workspaces/${AGENT}/challenges/C-12`;
  const before = await (await request.get(detailURL)).json();
  expect(before.challenge.status).toBe("awaiting_plan_approval");

  await page.goto(`/#/a/${AGENT}/waiting`);
  const row = page
    .getByTestId("waiting-rows")
    .locator(":scope > li")
    .filter({ hasText: "AI が提案した課題" });
  await openWaitingRow(row);
  await expect(row.getByRole("button", { name: "採用" })).toBeVisible();
  await expect(row.getByRole("button", { name: "却下" })).toHaveCount(0);
  // 画面が読んだ版が古い要求は、本物の serve が断り、何も記録しない（送る版だけを 1 回ずらす）
  await page.route(
    "**/challenges/C-12/pass",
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
  await expect(page.getByTestId("operation-text")).toContainText(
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
  const log = activityLog("C-12");
  expect(log.activities).toContainEqual(
    expect.objectContaining({ action: "pass", channel: "ui" }),
  );
});
