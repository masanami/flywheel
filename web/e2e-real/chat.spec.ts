import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { type Locator, type Page, expect, test } from "@playwright/test";
import { BASE_URL_ENV, FAKE_LOG_ENV, WORKSPACE_ENV } from "./global-setup";

// 会話の一覧・新しい会話・費用は見出しの ☰ のメニューの中。閉じていれば開いて返す。
async function menuItem(panel: Locator, name: string, exact = false) {
  const menu = panel.getByRole("toolbar", { name: "対話のメニュー" });
  if (!(await menu.isVisible()))
    await panel.getByRole("button", { name: "メニュー" }).click();
  return panel.getByRole("button", { name, exact });
}

// 対話の欄を、ブラウザから本物の `flywheel serve` と本物の対話の実行（internal/invoker）まで通して確かめる（#1289）。
// 偽にするのは claude（e2e-real/fake-claude.sh）だけ。返事の文の「起動N <指定> 受信M」で、同じプロセスへ
// 送られたか、どの指定で起動し直したかを見る。会話は 1 つの serve で共有するので、各試験は「新しい会話」から始める。
test.use({ baseURL: process.env[BASE_URL_ENV] });

async function openFresh(page: Page) {
  await page.goto("/#/a/seed/waiting");
  const panel = page.getByTestId("chat-panel");
  await expect(panel).toBeVisible();
  const fresh = await menuItem(panel, "新しい会話");
  await expect(fresh).toBeEnabled();
  await fresh.click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);
  return panel;
}

async function send(page: Page, text: string) {
  const panel = page.getByTestId("chat-panel");
  await panel
    .getByRole("textbox", { name: "オーケストレーターへの文" })
    .fill(text);
  await panel.getByRole("button", { name: "送る" }).click();
}

const replies = (page: Page) =>
  page.getByTestId("chat-panel").getByTestId("chat-message-orchestrator");

// i 番目の返事の「起動N <指定> 受信M」を読む。
async function engineLine(page: Page, i: number) {
  const reply = replies(page).nth(i);
  await expect(reply).toContainText(/起動\d+ --[a-z-]+ 受信\d+/);
  const m = (await reply.innerText()).match(/起動(\d+) (--[a-z-]+) 受信(\d+)/);
  return { start: Number(m?.[1]), mode: m?.[2], received: Number(m?.[3]) };
}

function pidOf(start: number, name: "pid" | "child"): number {
  const file = join(process.env[FAKE_LOG_ENV] ?? "", `start.${start}`, name);
  if (!existsSync(file)) return 0;
  return Number(readFileSync(file, "utf8").trim());
}

function alive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
}

const idle = (page: Page) =>
  expect(
    page.getByTestId("chat-panel").getByRole("button", { name: "止める" }),
  ).toHaveCount(0);

test("#1289: 2 通目は同じプロセスへ送られ、「新しい会話」はそのプロセスを終わらせて新しい指定で起動する", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "1 通目");
  const first = await engineLine(page, 0);
  expect(first).toMatchObject({ mode: "--session-id", received: 1 });
  await idle(page);
  const activity = replies(page).nth(0).getByTestId("chat-activity");
  await activity.getByText("使った道具（1 件）").click();
  await expect(activity.getByRole("listitem")).toHaveText([
    "Bash flywheel status 成功",
  ]);

  await send(page, "2 通目");
  expect(await engineLine(page, 1)).toEqual({ ...first, received: 2 });
  await idle(page);
  // 費用は累計の差で数える（0.1 → 0.2 の合計は 0.20）。
  await menuItem(panel, "新しい会話");
  await expect(panel.getByTestId("chat-cost")).toHaveText("$0.20");

  const pid = pidOf(first.start, "pid");
  expect(alive(pid)).toBe(true);
  await (await menuItem(panel, "新しい会話")).click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);
  await expect.poll(() => alive(pid)).toBe(false);
  await send(page, "別の会話");
  const next = await engineLine(page, 0);
  expect(next).toMatchObject({ mode: "--session-id", received: 1 });
  expect(next.start).toBeGreaterThan(first.start);
  await idle(page);
});

test("#1562: 入力欄の「/」で候補が出て、/clear を送ると発言とせず新しい会話が始まる", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "消す前の会話");
  const first = await engineLine(page, 0);
  await idle(page);
  const box = panel.getByRole("textbox", { name: "オーケストレーターへの文" });
  await box.fill("/");
  const candidates = panel.getByRole("list", { name: "コマンドの候補" });
  await expect(candidates).toContainText("/clear");
  await expect(candidates).toContainText("/compact");
  await candidates.getByRole("button", { name: /\/clear/ }).click();
  await expect(box).toHaveValue("/clear");
  await panel.getByRole("button", { name: "送る" }).click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);
  await expect(box).toHaveValue("");
  await expect.poll(() => alive(pidOf(first.start, "pid"))).toBe(false);
  await send(page, "消した後");
  const next = await engineLine(page, 0);
  expect(next).toMatchObject({ mode: "--session-id", received: 1 });
  expect(next.start).toBeGreaterThan(first.start);
  await idle(page);
});

test("S5: 入力欄から /compact を送ると、完了の文が出て前のやり取りが残り、次の発言は同じプロセスへ続く。完了のしるしが無いと失敗の文になる", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "圧縮の前の発言");
  const first = await engineLine(page, 0);
  await idle(page);
  const state = panel.getByTestId("chat-compact-state");

  await send(page, "/compact 決めたことは必ず残して");
  await expect(state).toHaveCount(1);
  await expect(state).toContainText(
    "会話を要約しました。このまま同じ会話を続けられます。",
  );
  await idle(page);
  // 圧縮の行は発言として出て、前の発言と返事が同じ順で残る。
  await expect(panel.getByTestId("chat-message-owner")).toHaveText([
    "圧縮の前の発言",
    "/compact 決めたことは必ず残して",
  ]);
  await expect(replies(page)).toHaveCount(1);
  // 読み直しても同じ所に同じ文で出る。
  await page.reload();
  await expect(
    page.getByTestId("chat-panel").getByTestId("chat-compact-state"),
  ).toContainText("会話を要約しました。");

  // 圧縮の後の発言は、同じ会話の続きとして同じプロセスへ送られる（見出し付きの普通の発言）。
  await send(page, "圧縮の後の発言");
  const after = await engineLine(page, 1);
  expect(after.start).toBe(first.start);
  await idle(page);

  // 完了のしるしが無いまま終わりの行が成功の形で届いても、失敗の文を出す。
  await send(page, "/compact 完了のしるしを出さない");
  await expect(state).toHaveCount(2);
  await expect(state.nth(1)).toContainText("会話を要約できませんでした。");
  await expect(state.nth(1)).not.toContainText("会話を要約しました。");
  await idle(page);
});

test("#1289: 「止める」はプロセスと子を終わらせて出た文を残し、次の発言は続きで起動する", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "子を残して待つ");
  const first = await engineLine(page, 0);
  await expect.poll(() => pidOf(first.start, "child")).toBeGreaterThan(0);
  const pids = [pidOf(first.start, "pid"), pidOf(first.start, "child")];
  // 返事の進行中は「新しい会話」を押せない。
  await expect(await menuItem(panel, "新しい会話")).toBeDisabled();

  await panel.getByRole("button", { name: "止める" }).click();
  await expect(replies(page).nth(0).getByTestId("chat-state")).toHaveText(
    "止めました。",
  );
  await expect(replies(page).nth(0)).toContainText(
    `起動${first.start} --session-id 受信1`,
  );
  for (const pid of pids) await expect.poll(() => alive(pid)).toBe(false);

  await send(page, "続き");
  const next = await engineLine(page, 1);
  expect(next).toMatchObject({ mode: "--resume", received: 1 });
  expect(next.start).toBeGreaterThan(first.start);
  await idle(page);
});

test("#1289: 返事の途中でプロセスが落ちると失敗になって出た文が残り、次の発言は続きで起動する", async ({
  page,
}) => {
  await openFresh(page);
  await send(page, "途中で落ちる");
  const first = await engineLine(page, 0);
  await expect(replies(page).nth(0).getByTestId("chat-state")).toHaveText(
    "返事を作れませんでした。もう一度送れます。",
  );
  await expect(replies(page).nth(0)).toContainText(`起動${first.start}`);

  await send(page, "続き");
  expect(await engineLine(page, 1)).toMatchObject({
    mode: "--resume",
    received: 1,
  });
  await idle(page);
});

test("#1289: 確認を待つ間に「止める」を押すと、返事が止まり、確認は答えられなかったになる", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "許可を求める");
  const prompt = panel.getByTestId("chat-prompt");
  await expect(prompt).toHaveAttribute("data-state", "pending");
  await expect(prompt.getByTestId("chat-prompt-target")).toHaveText(
    "rm -rf build",
  );
  await panel.getByRole("button", { name: "止める" }).click();
  await expect(prompt).toHaveAttribute("data-state", "expired");
  await expect(replies(page).nth(0).getByTestId("chat-state")).toHaveText(
    "止めました。",
  );
});

// i 番目に起動した実行エンジンが受けた、確認への答えの行。
function answersOf(start: number): unknown[] {
  const file = join(
    process.env[FAKE_LOG_ENV] ?? "",
    `start.${start}`,
    "answers",
  );
  if (!existsSync(file)) return [];
  return readFileSync(file, "utf8")
    .trim()
    .split("\n")
    .map((l) => JSON.parse(l));
}

for (const { button, reason, state, response } of [
  {
    button: "許可する",
    reason: "",
    state: "allowed",
    response: {
      behavior: "allow",
      updatedInput: { command: "rm -rf build", description: "d" },
    },
  },
  {
    button: "断る",
    reason: "消さないで",
    state: "denied",
    response: { behavior: "deny", message: "消さないで" },
  },
]) {
  test(`#1290: 許可の確認で「${button}」を押すと、実行エンジンへその答えだけが届き、返事が続く`, async ({
    page,
  }) => {
    const panel = await openFresh(page);
    await send(page, "許可を求める");
    const first = await engineLine(page, 0);
    const prompt = panel.getByTestId("chat-prompt");
    await expect(prompt).toHaveAttribute("data-state", "pending");
    if (reason !== "")
      await prompt.getByRole("textbox", { name: "断る理由" }).fill(reason);
    await prompt.getByRole("button", { name: button }).click();
    await expect(prompt).toHaveAttribute("data-state", state);
    await expect(prompt.getByRole("button")).toHaveCount(0);
    await expect(replies(page).nth(0)).toContainText("答えを受けた");
    await idle(page);
    // 許可の書き足し（updatedPermissions）を含まない、その 1 回だけの答え。
    expect(answersOf(first.start)).toEqual([
      {
        type: "control_response",
        response: { subtype: "success", request_id: "r1", response },
      },
    ]);
  });
}

test("#1290: 問いの選択肢を押すと、答えが updatedInput.answers に入って届き、返事が続く", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "問いを出す");
  const first = await engineLine(page, 0);
  const prompt = panel.getByTestId("chat-prompt");
  await expect(prompt).toHaveAttribute("data-state", "pending");
  await prompt.getByRole("radio", { name: /案B/ }).check();
  await prompt.getByRole("button", { name: "送る" }).click();
  await expect(prompt).toHaveAttribute("data-state", "answered");
  // 回答済みの問い・引用つきの回答の下の、新しい返事の吹き出しに続きが出る
  await expect(replies(page).nth(1)).toContainText("答えを受けた");
  await expect(panel.getByTestId("chat-answer")).toContainText(
    "案B (Recommended)",
  );
  await idle(page);
  expect(answersOf(first.start)).toMatchObject([
    {
      response: {
        request_id: "q1",
        response: {
          behavior: "allow",
          updatedInput: { answers: { "どちらにする？": "案B (Recommended)" } },
        },
      },
    },
  ]);
});

// 「並びを流す」の会話の並び（文1・道具a｜問い｜回答｜文2・文3・道具b・許可の確認）。
async function expectFlowOrder(panel: Locator) {
  const order = async () =>
    panel
      .getByTestId("chat-log")
      .locator(
        "[data-testid='chat-message-orchestrator'], [data-testid='chat-question'], [data-testid='chat-answer']",
      )
      .evaluateAll((els) =>
        els.map((e) => ({
          kind: e.getAttribute("data-testid"),
          text: (e.textContent ?? "").replace(/\s+/g, " "),
        })),
      );
  {
    const got = await order();
    expect(got.map((g) => g.kind)).toEqual([
      "chat-message-orchestrator",
      "chat-question",
      "chat-answer",
      "chat-message-orchestrator",
    ]);
    const [before, , answer, after] = got;
    expect(before?.text).toContain("文1");
    expect(before?.text).toContain("使った道具（1 件）");
    expect(before?.text).not.toContain("文2");
    expect(answer?.text).toContain("どちらにする？");
    expect(answer?.text).toContain("案A");
    expect(after?.text).toContain("文2");
    expect(after?.text).toContain("文3");
    expect(after?.text).toContain("使った道具（1 件）");
    expect(after?.text).toContain("許可しました");
    expect(after?.text).not.toContain("文1");
  }
}

test("S3: 文1→道具a→問い→回答→文2→道具b→許可の確認→文3 の並びで、問いの前後に分かれて出て、読み直しても同じ", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "並びを流す");
  const question = panel.getByTestId("chat-question");
  await expect(question).toContainText("どちらにする？");
  await question.getByRole("radio", { name: /案A/ }).check();
  await question.getByRole("button", { name: "送る" }).click();
  const permission = panel
    .getByTestId("chat-message-orchestrator")
    .getByTestId("chat-prompt");
  await expect(permission).toContainText("許可の確認");
  await permission.getByRole("button", { name: "許可する" }).click();
  await idle(page);

  const check = () => expectFlowOrder(panel);
  await check();
  await page.reload();
  await expect(panel.getByTestId("chat-answer")).toBeVisible();
  await check();
});

test("S3: 閉じた会話を「続ける」で開いた後も、文・問い・回答・続きの文が同じ順で見える", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "並びを流す");
  const question = panel.getByTestId("chat-question");
  await expect(question).toContainText("どちらにする？");
  await question.getByRole("radio", { name: /案A/ }).check();
  await question.getByRole("button", { name: "送る" }).click();
  await panel
    .getByTestId("chat-prompt")
    .filter({ hasText: "許可の確認" })
    .getByRole("button", { name: "許可する" })
    .click();
  await idle(page);
  await expectFlowOrder(panel);
  await (await menuItem(panel, "新しい会話")).click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);
  await send(page, "別の相談");
  await engineLine(page, 0);
  await idle(page);
  await openSessionList(page);
  await sessionRows(page)
    .filter({ hasText: "並びを流す" })
    // 前の試験の同じ発言の会話も残るので、新しい順の先頭（この試験の会話）を選ぶ
    .first()
    .getByRole("button", { name: "続ける" })
    .click();
  await expect(panel.getByTestId("chat-answer")).toBeVisible();
  await expectFlowOrder(panel);
});

const sessionRows = (page: Page) =>
  page.getByTestId("chat-panel").getByTestId("chat-session");

async function openSessionList(page: Page) {
  await (
    await menuItem(page.getByTestId("chat-panel"), "会話の一覧", true)
  ).click();
}

test("#1290: 会話の一覧から閉じた会話を続けると、前のプロセスが終わり、次の発言は --resume で起動する。全文も開ける", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "続きを話す相談");
  await engineLine(page, 0);
  await idle(page);
  await (await menuItem(panel, "新しい会話")).click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);
  await send(page, "別の相談");
  const other = await engineLine(page, 0);
  await idle(page);
  const otherPid = pidOf(other.start, "pid");
  expect(alive(otherPid)).toBe(true);

  await openSessionList(page);
  // 開いている会話が先頭（枠の色が違う）。開いている会話には「続ける」が無い。
  await expect(sessionRows(page).nth(0)).toContainText("別の相談");
  await expect(
    sessionRows(page).nth(0).getByRole("button", { name: "続ける" }),
  ).toHaveCount(0);
  const target = sessionRows(page).nth(1);
  await expect(target).toContainText("続きを話す相談");
  await target.getByRole("button", { name: "続ける" }).click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveText([
    /続きを話す相談/,
  ]);
  await expect.poll(() => alive(otherPid)).toBe(false);

  await send(page, "続き");
  const next = await engineLine(page, 1);
  expect(next).toMatchObject({ mode: "--resume", received: 1 });
  expect(next.start).toBeGreaterThan(other.start);
  await idle(page);

  await openSessionList(page);
  await sessionRows(page)
    .filter({ hasText: "続きを話す相談" })
    .getByRole("link", { name: "全文" })
    .click();
  const entries = page
    .getByTestId("chat-transcript")
    .getByTestId("transcript-entry");
  await expect(entries).toHaveText([
    /続きを話す相談/,
    /受信1/,
    /続き/,
    /--resume 受信1/,
  ]);
});

test("#1290: 全文のファイルが無い会話は「全文はもう無い」になり、続ける口と全文の口は transcript_unavailable で断る", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "全文を残さない相談");
  await engineLine(page, 0);
  await idle(page);
  const chat = await (
    await page.request.get("/api/v1/workspaces/seed/chat")
  ).json();
  await (await menuItem(panel, "新しい会話")).click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);

  await openSessionList(page);
  const row = sessionRows(page).filter({ hasText: "全文を残さない相談" });
  await expect(row).toContainText("全文はもう無い");
  await expect(row.getByRole("button", { name: "続ける" })).toHaveCount(0);
  await expect(row.getByRole("link", { name: "全文" })).toHaveCount(0);

  const base = `/api/v1/workspaces/seed/chat/sessions/${chat.session_id}`;
  const transcript = await page.request.get(`${base}/transcript`);
  expect(transcript.status()).toBe(404);
  expect((await transcript.json()).error.code).toBe("transcript_unavailable");
  const csrf = await page
    .locator('meta[name="flywheel-csrf"]')
    .getAttribute("content");
  const resume = await page.request.post(`${base}/resume`, {
    headers: { "X-Flywheel-CSRF": csrf ?? "" },
  });
  expect(resume.status()).toBe(409);
  expect((await resume.json()).error.code).toBe("transcript_unavailable");
});

test("#1290: 確認への答えと「続ける」は CSRF の値が無いと断られ、よそのサイトからの読み取りも断られる", async ({
  page,
}) => {
  const panel = await openFresh(page);
  await send(page, "許可を求める");
  const first = await engineLine(page, 0);
  const prompt = panel.getByTestId("chat-prompt");
  await expect(prompt).toHaveAttribute("data-state", "pending");
  const chat = await (
    await page.request.get("/api/v1/workspaces/seed/chat")
  ).json();
  const id = chat.messages.at(-1).prompts[0].id;
  const base = "/api/v1/workspaces/seed/chat";

  for (const path of [
    `/prompts/${id}/answer`,
    `/sessions/${chat.session_id}/resume`,
  ]) {
    const res = await page.request.post(base + path, {
      data: { decision: "allow" },
    });
    expect(res.status()).toBe(403);
  }
  for (const path of ["/sessions", `/sessions/${chat.session_id}/transcript`]) {
    const res = await page.request.get(base + path, {
      headers: { Origin: "http://evil.example" },
    });
    expect(res.status()).toBe(403);
  }
  await expect(prompt).toHaveAttribute("data-state", "pending");
  expect(answersOf(first.start)).toEqual([]);
  await panel.getByRole("button", { name: "止める" }).click();
  await expect(prompt).toHaveAttribute("data-state", "expired");
});

// 仕様: docs/features/prototype-links.md の「対話の欄のリンク」。返事の試作のリンクを押すと、その会話のワークスペースの
// 試作が新しいタブで開く（AC-53a652e1）。置いた試作は一時のワークスペースの中だけに作り、種のストアは書き換えない。
test("AC-53a652e1: 対話の欄の返事の試作のリンクを押すと、新しいタブに試作が出る", async ({
  page,
}) => {
  const workspace = process.env[WORKSPACE_ENV];
  if (!workspace) throw new Error("ワークスペースの場所が渡っていない");
  const dir = join(
    workspace,
    ".flywheel",
    "request-inbox",
    "prototypes",
    "linkdemo",
  );
  mkdirSync(dir, { recursive: true });
  writeFileSync(
    join(dir, "index.html"),
    '<!doctype html><meta charset="utf-8"><title>linkdemo</title><p id="m">試作が出た</p>',
  );
  await openFresh(page);
  await send(page, "試作のリンクを見せる");
  const link = replies(page).nth(0).getByRole("link", { name: "リンクの試作" });
  await expect(link).toHaveAttribute("href", "/prototypes/seed/linkdemo/");
  const [opened] = await Promise.all([
    page.context().waitForEvent("page"),
    link.click(),
  ]);
  await opened.waitForLoadState();
  expect(new URL(opened.url()).pathname).toBe("/prototypes/seed/linkdemo/");
  await expect(opened.locator("#m")).toHaveText("試作が出た");
});
