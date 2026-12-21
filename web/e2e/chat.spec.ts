import { type Locator, type Page, expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow";

// 会話の一覧・新しい会話・費用は見出しの ☰ のメニューの中。閉じていれば開いて返す。
async function menuItem(panel: Locator, name: string, exact = false) {
  const menu = panel.getByRole("toolbar", { name: "対話のメニュー" });
  if (!(await menu.isVisible()))
    await panel.getByRole("button", { name: "メニュー" }).click();
  return panel.getByRole("button", { name, exact });
}

// 対話の欄の通し（偽の API＝テスト用の実行エンジン）。実物の実行エンジンでの確かめは、
// オーケストレーターが試し用のワークスペースで行う（受入基準 AC-185〜AC-191）。

test("AC-193: 文を送ると、自分の文と返事が欄に出て、使った道具も見える", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await expect(panel).toBeVisible();

  await panel
    .getByRole("textbox", { name: "オーケストレーターへの文" })
    .fill("いま進められることは？");
  await panel.getByRole("button", { name: "送る" }).click();

  await expect(panel.getByTestId("chat-message-owner")).toHaveText(
    "いま進められることは？",
  );
  const reply = panel.getByTestId("chat-message-orchestrator");
  await expect(reply).toContainText("確認しました");
  const activity = reply.getByTestId("chat-activity");
  await activity.getByText("使った道具（1 件）").click();
  await expect(activity.getByRole("listitem")).toBeVisible();
  await expect(activity).toContainText("flywheel status");
  await expect(activity).not.toContainText("実行中");
  // 返事が終わると、入力欄は空に戻る
  await expect(
    panel.getByRole("textbox", { name: "オーケストレーターへの文" }),
  ).toHaveValue("");
});

const send = async (page: Page, text: string) => {
  const panel = page.getByTestId("chat-panel");
  await panel
    .getByRole("textbox", { name: "オーケストレーターへの文" })
    .fill(text);
  await panel.getByRole("button", { name: "送る" }).click();
  return panel;
};

// 対話の欄の口だけを本物の HTTP の呼び出しにして（?mock=chat-http）、画面が送る要求をブラウザの側で受ける。
test("#1562: 入力欄の先頭の「/」でコマンドの候補が出て、/clear を送ると新しい会話になる", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await send(page, "前の会話");
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(1);
  const box = panel.getByRole("textbox", { name: "オーケストレーターへの文" });
  await box.fill("/");
  const candidates = panel.getByRole("list", { name: "コマンドの候補" });
  await expect(candidates).toContainText("会話を消して新しく始める");
  await expect(candidates).toContainText("会話を要約して続ける");
  await candidates.getByRole("button", { name: /\/clear/ }).click();
  await expect(box).toHaveValue("/clear");
  await panel.getByRole("button", { name: "送る" }).click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);
  await expect(box).toHaveValue("");
});

test("AC-7faff60a・AC-9a45eb68・AC-620be91b: /compact を送ると、要約の結果の文が出て、前のやり取りが残り、入力欄が空になる", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await send(page, "前の会話");
  await expect(panel.getByTestId("chat-message-orchestrator")).toBeVisible();
  const box = panel.getByRole("textbox", { name: "オーケストレーターへの文" });
  await box.fill("/co");
  await panel
    .getByRole("list", { name: "コマンドの候補" })
    .getByRole("button", { name: /\/compact/ })
    .click();
  await expect(box).toHaveValue("/compact");
  await box.fill("/compact 決めたことは必ず残して");
  await panel.getByRole("button", { name: "送る" }).click();
  await expect(box).toHaveValue("");
  await expect(panel.getByTestId("chat-compact-state")).toContainText(
    "会話を要約しました。このまま同じ会話を続けられます。",
  );
  const owners = panel.getByTestId("chat-message-owner");
  await expect(owners).toHaveText([
    "前の会話",
    "/compact 決めたことは必ず残して",
  ]);
  await expect(panel.getByTestId("chat-message-orchestrator")).toContainText(
    "確認しました",
  );
});

test("AC-f584acd7・AC-12cf534d: 要約が失敗すると、失敗の文と実行エンジンの理由が出る", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await send(page, "前の会話");
  await expect(panel.getByTestId("chat-message-orchestrator")).toBeVisible();
  await send(page, "/compact 要約の失敗");
  await expect(panel.getByTestId("chat-compact-state")).toContainText(
    "会話を要約できませんでした。理由: 実行エンジンが要約を断りました。",
  );
});

test("AC-f225b2f3・AC-02edee94: 会話の無い欄で /compact を送ると、要約する会話が無い旨が出て、文が残る", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  const sessions = panel.getByTestId("chat-session");
  await (await menuItem(panel, "会話の一覧")).click();
  await expect(sessions.first()).toBeVisible();
  const before = await sessions.count();
  await send(page, "/compact");
  await expect(panel.getByTestId("chat-error")).toContainText(
    "要約する会話がまだありません。",
  );
  // 断られた後も、会話の一覧は増えていない（開き直して数える）
  const close = panel.getByRole("button", { name: "会話の一覧を閉じる" });
  if (await close.isVisible()) await close.click();
  await (await menuItem(panel, "会話の一覧", true)).click();
  await expect(sessions.first()).toBeVisible();
  await expect(sessions).toHaveCount(before);
  await expect(
    panel.getByRole("textbox", { name: "オーケストレーターへの文" }),
  ).toHaveValue("/compact");
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);
});

test("許可の確認で「許可する」を押すと、確認への答えの口へ decision: allow が送られる", async ({
  page,
}) => {
  const command = `printf '%s' ${"abcdefghij".repeat(60)} && echo 末尾の印`;
  let state = "pending";
  const posted: { path: string; body: unknown; csrf: string | undefined }[] =
    [];
  await page.route("**/api/v1/workspaces/alpha/chat**", async (route) => {
    const req = route.request();
    if (new URL(req.url()).pathname.endsWith("/chat/runtime")) {
      await route.fulfill({
        json: {
          measured_at: new Date().toISOString(),
          models: [],
          rate_limits: [],
        },
      });
      return;
    }
    const path = new URL(req.url()).pathname;
    if (req.method() === "POST") {
      posted.push({
        path,
        body: req.postDataJSON(),
        csrf: req.headers()["x-flywheel-csrf"],
      });
      state = "allowed";
      await route.fulfill({ status: 204 });
      return;
    }
    const at = "2026-11-25T00:00:00.000Z";
    await route.fulfill({
      json: {
        cost_usd: 0,
        session_id: "s-1",
        additions: [],
        started_at: at,
        state: state === "pending" ? "replying" : "idle",
        messages: [
          {
            activity: [
              { id: "t1", tool: "Bash", target: "printf", state: "running" },
            ],
            body: "実行してよいですか。",
            cost_usd: 0,
            created_at: at,
            id: 2,
            role: "orchestrator",
            state: state === "pending" ? "replying" : "done",
            viewing: null,
            prompts: [
              {
                id: 41,
                kind: "permission",
                state,
                tool: "Bash",
                target: command,
                questions: [],
                answer:
                  state === "pending"
                    ? null
                    : { decision: "allow", message: null, answers: null },
                created_at: at,
                answered_at: state === "pending" ? null : at,
              },
            ],
          },
        ],
      },
    });
  });
  await page.route("**/api/v1/workspaces/*/chat/waiting", (route) =>
    route.fulfill({ body: "null", contentType: "application/json" }),
  );
  await page.goto("/?mock=chat-http");
  const panel = page.getByTestId("chat-panel");
  const prompt = panel.getByTestId("chat-prompt");
  await expect(prompt.getByTestId("chat-prompt-target")).toHaveText(command);
  // 対象は切らずに出る（枠の中で折り返し、はみ出して隠れない）
  const clipped = await prompt
    .getByTestId("chat-prompt-target")
    .evaluate(
      (el) =>
        el.scrollWidth > el.clientWidth || el.scrollHeight > el.clientHeight,
    );
  expect(clipped).toBe(false);
  await expect(panel.getByRole("button", { name: "止める" })).toBeEnabled();
  await prompt.getByRole("button", { name: "許可する" }).click();

  await expect(prompt).toContainText("許可しました");
  await expect(prompt.getByRole("button")).toHaveCount(0);
  expect(posted).toEqual([
    {
      path: "/api/v1/workspaces/alpha/chat/prompts/41/answer",
      body: { decision: "allow" },
      csrf: expect.any(String),
    },
  ]);
});

test("問いに選択肢のボタンで答えると、答えが欄に出て返事が終わる", async ({
  page,
}) => {
  await page.goto("/");
  const panel = await send(page, "選択肢の問い を出して");
  const prompt = panel.getByTestId("chat-prompt");
  await expect(panel.getByRole("button", { name: "止める" })).toBeEnabled();
  await expect(prompt.getByTestId("chat-prompt-waiting")).toHaveText(
    "回答待ち",
  );
  // カードを選んだだけでは送られず、「送る」で確定する
  const card = prompt.locator(".chat-card", { hasText: "再送だけ" });
  await card.locator(".chat-card-title").click();
  await expect(prompt.getByRole("radio", { name: /再送だけ/ })).toBeChecked();
  await expect(prompt).toHaveAttribute("data-state", "pending");
  await prompt.getByRole("button", { name: "送る" }).click();
  // 答えた問いは「回答済みの問い」にたたまれ、その下に引用つきの回答の吹き出しが出る
  await expect(prompt).toContainText("回答済みの問い");
  await expect(prompt.getByRole("button")).toHaveCount(0);
  await expect(panel.getByTestId("chat-answer")).toContainText("再送だけ");
  await expect(panel.getByRole("button", { name: "止める" })).toHaveCount(0);
});

// 位置を持つ問いのある返事は、問いの所で分かれて出て、読み直しても同じ順で見える。
// 引用はキーボードだけで、元の問いの行へフォーカスを移し、たたんだ行を開け閉めできる。
test("S3: 答えた問いは回答済みの問い・引用つきの回答・返事の続きの順に出て、読み直しても同じ。引用と行はキーボードで操作できる", async ({
  page,
}) => {
  const at = "2026-11-25T00:00:00.000Z";
  const q = "どれにしますか？";
  const tool = (id: string) => ({
    id,
    tool: "Read",
    target: `docs/${id}.md`,
    state: "ok",
  });
  await page.route("**/api/v1/workspaces/alpha/chat**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/chat/runtime")) {
      await route.fulfill({
        json: { measured_at: at, models: [], rate_limits: [] },
      });
      return;
    }
    await route.fulfill({
      json: {
        cost_usd: 0,
        session_id: "s-1",
        additions: [],
        started_at: at,
        state: "idle",
        messages: [
          {
            activity: [tool("a"), tool("b")],
            // 絵文字（1 文字が 2 単位）を含む問いの前の文
            body: "😀問いの前\n\n続きの文",
            cost_usd: 0,
            created_at: at,
            id: 2,
            role: "orchestrator",
            state: "done",
            viewing: null,
            prompts: [
              {
                id: 52,
                kind: "question",
                state: "answered",
                tool: "AskUserQuestion",
                target: null,
                position: { body_chars: 6, activity_count: 1 },
                questions: [
                  {
                    question: q,
                    multi_select: false,
                    options: [
                      { label: "案A", description: "小さく" },
                      { label: "案B", description: "大きく" },
                    ],
                  },
                ],
                answer: {
                  answers: { [q]: "案B" },
                  decision: null,
                  message: null,
                },
                created_at: at,
                answered_at: at,
              },
            ],
          },
        ],
      },
    });
  });
  await page.route("**/api/v1/workspaces/*/chat/waiting", (route) =>
    route.fulfill({ body: "null", contentType: "application/json" }),
  );
  const log = (page: Page) =>
    page
      .getByTestId("chat-panel")
      .getByTestId("chat-log")
      .locator(
        "[data-testid='chat-message-orchestrator'], [data-testid='chat-question'], [data-testid='chat-answer']",
      );
  const check = async () => {
    await expect(log(page)).toHaveCount(4);
    const texts = await log(page).allInnerTexts();
    expect(texts[0]).toContain("😀問いの前");
    expect(texts[0]).not.toContain("続きの文");
    expect(texts[1]).toContain("回答済みの問い");
    expect(texts[2]).toContain(q);
    expect(texts[2]).toContain("案B");
    expect(texts[3]).toContain("続きの文");
  };
  await page.goto("/?mock=chat-http");
  await check();
  await page.reload();
  await check();

  const panel = page.getByTestId("chat-panel");
  const summary = panel.getByText("回答済みの問い");
  const details = panel.locator("details.chat-answered");
  // たたんだ行は勝手に開かない。引用をキーボードで押すと、その行へフォーカスが移る
  await expect(details).not.toHaveAttribute("open", "");
  const quote = panel.getByRole("button", { name: q });
  await quote.focus();
  await page.keyboard.press("Enter");
  await expect(summary).toBeFocused();
  await expect(details).not.toHaveAttribute("open", "");
  // 行はキーボードで開け閉めできる
  await page.keyboard.press("Enter");
  await expect(details).toHaveAttribute("open", "");
  await expect(details).toContainText("大きく");
  await expect(details.locator("li[data-selected='true']")).toContainText(
    "案B",
  );
  await page.keyboard.press("Enter");
  await expect(details).not.toHaveAttribute("open", "");
});

test("S3: 引用の元の問いの行が画面の外にあるとき、引用を押すと行が見える位置まで動き、フォーカスが移る。開いても行は押し出されない", async ({
  page,
}) => {
  const at = "2026-11-25T00:00:00.000Z";
  const q = "どれにしますか？";
  const long = (w: string) =>
    Array.from({ length: 60 }, (_, i) => `${w}${i}`).join("\n\n");
  const before = long("前");
  await page.route("**/api/v1/workspaces/alpha/chat**", async (route) => {
    if (new URL(route.request().url()).pathname.endsWith("/chat/runtime")) {
      await route.fulfill({
        json: { measured_at: at, models: [], rate_limits: [] },
      });
      return;
    }
    await route.fulfill({
      json: {
        cost_usd: 0,
        session_id: "s-1",
        additions: [],
        started_at: at,
        state: "idle",
        messages: [
          {
            activity: [],
            body: `${before}\n\n${long("後")}`,
            cost_usd: 0,
            created_at: at,
            id: 2,
            role: "orchestrator",
            state: "done",
            viewing: null,
            prompts: [
              {
                id: 52,
                kind: "question",
                state: "answered",
                tool: "AskUserQuestion",
                target: null,
                position: {
                  body_chars: Array.from(before).length,
                  activity_count: 0,
                },
                questions: [
                  {
                    question: q,
                    multi_select: false,
                    options: [{ label: "案A", description: "小さく" }],
                  },
                ],
                answer: {
                  answers: { [q]: "案A" },
                  decision: null,
                  message: null,
                },
                created_at: at,
                answered_at: at,
              },
            ],
          },
        ],
      },
    });
  });
  await page.route("**/api/v1/workspaces/*/chat/waiting", (route) =>
    route.fulfill({ body: "null", contentType: "application/json" }),
  );
  await page.goto("/?mock=chat-http");
  const panel = page.getByTestId("chat-panel");
  const summary = panel.getByText("回答済みの問い");
  const quote = panel.getByRole("button", { name: q });
  await expect(quote).toBeVisible();
  // 新着へ追従して下端にいるので、問いの行は画面の外にある
  await expect(summary).not.toBeInViewport();
  await quote.click();
  await expect(summary).toBeInViewport();
  await expect(summary).toBeFocused();
  // 開いても、開いた行は表示範囲の外へ押し出されない
  await page.keyboard.press("Enter");
  await expect(panel.locator("details.chat-answered")).toHaveAttribute(
    "open",
    "",
  );
  await expect(summary).toBeInViewport();
});

test("会話の一覧で、閉じた会話の全文を開き、続けられる。全文が無い会話は続けられない", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  // 初回の「あなた待ち」の知らせで会話が始まってから一覧を開く。
  await expect(panel.getByTestId("chat-message-flywheel")).toContainText(
    "あなた待ち",
  );
  await (await menuItem(panel, "会話の一覧")).click();
  const rows = panel.getByTestId("chat-session");
  await expect(rows).toHaveCount(3);
  // flywheel の文だけの会話は、名前の無いいまの会話として、一番上に出る。
  await expect(rows.nth(0)).toContainText("新しい会話(まだ発言なし)");
  await expect(rows.nth(0)).toContainText("いまの会話");
  await expect(rows.nth(0)).toContainText("始めたばかり");
  const gone = rows.filter({ hasText: "古い相談の続き" });
  await expect(gone).toContainText("全文はもう無い");
  await expect(gone.getByRole("link", { name: "全文" })).toHaveCount(0);
  await expect(gone.getByRole("button", { name: "続ける" })).toHaveCount(0);

  const kept = rows.filter({ hasText: "通知メールの再送の仕様を作りたい" });
  await kept.getByRole("link", { name: "全文" }).click();
  const transcript = page.getByTestId("chat-transcript");
  await expect(
    transcript.getByTestId("transcript-entry").first(),
  ).toContainText("通知メールの再送の仕様を作りたい");

  await kept.getByRole("button", { name: "続ける" }).click();
  await expect(panel.getByTestId("chat-message-owner")).toHaveText(
    "通知メールの再送の仕様を作りたい",
  );
  // 開いた会話の行には「続ける」が出ない
  await (await menuItem(panel, "会話の一覧")).click();
  await expect(kept).toContainText("いまの会話");
  await expect(kept.getByRole("button", { name: "続ける" })).toHaveCount(0);
});

test("会話の一覧: 1 つの会話は 2 行の枠で、課題はたたまれ、キーボードだけで開け閉めできる。狭い幅では 2 行目だけが折り返す", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await expect(panel.getByTestId("chat-message-flywheel")).toContainText(
    "あなた待ち",
  );
  await (await menuItem(panel, "会話の一覧")).click();
  const kept = panel
    .getByTestId("chat-session")
    .filter({ hasText: "通知メールの再送の仕様を作りたい" });
  // 始めた日時は出ず、最後の発言の日時だけが 1 つ出る。
  await expect(kept).toContainText("最後の発言");
  await expect(kept.locator("time")).toHaveCount(1);
  await expect(kept.getByRole("button", { name: "続ける" })).toBeVisible();
  await expect(kept.getByRole("link", { name: "全文" })).toBeVisible();
  // 1 つの枠で、2 行に収まる（課題はたたまれている）。
  const lines = kept.locator(".chat-session-line");
  await expect(lines).toHaveCount(2);
  const heights = await lines.evaluateAll((els) =>
    els.map((el) => el.getBoundingClientRect().height),
  );
  const lineHeight = await kept.evaluate(
    (el) => Number.parseFloat(getComputedStyle(el).lineHeight) || 24,
  );
  for (const h of heights) expect(h).toBeLessThan(lineHeight * 1.8);
  // いまの会話の枠は、ほかの枠と色が違う。
  const color = (loc: typeof kept) =>
    loc.evaluate((el) => getComputedStyle(el).borderTopColor);
  expect(await color(panel.getByTestId("chat-session").first())).not.toBe(
    await color(kept),
  );

  // 課題はキーボードだけで開け閉めできる。
  const toggle = kept.getByRole("button", { name: /^課題 1 件/ });
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await expect(kept.getByText("通知メールの再送制御")).toHaveCount(0);
  await toggle.focus();
  await page.keyboard.press("Enter");
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await expect(
    kept.getByRole("link", { name: "通知メールの再送制御" }),
  ).toBeVisible();
  await expect(kept).toContainText("C-3");
  await expect(kept).toContainText("進行中");
  await page.keyboard.press("Space");
  await expect(toggle).toHaveAttribute("aria-expanded", "false");

  // 狭い幅でも枠から横にはみ出さず、1 行目は折り返さない。
  await page.setViewportSize({ width: 360, height: 800 });
  const box = await kept.boundingBox();
  const pbox = await panel.boundingBox();
  expect(box && pbox && box.x + box.width <= pbox.x + pbox.width + 1).toBe(
    true,
  );
  const first = kept.locator(".chat-session-line").first();
  const firstHeight = await first.evaluate(
    (el) => el.getBoundingClientRect().height,
  );
  expect(firstHeight).toBeLessThan(lineHeight * 1.8);
});

test("会話の一覧: 名前の変更は、Tab・Enter・Space のキーだけで「名前を変える」から「保存」まで・「やめる」までできる", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await (await menuItem(panel, "会話の一覧")).click();
  // 名前を変えると文字での絞り込みが外れるので、行の位置で固定する。
  const rows = panel.getByTestId("chat-session");
  await expect(
    rows.filter({ hasText: "通知メールの再送の仕様を作りたい" }),
  ).toBeVisible();
  const index = await rows.evaluateAll((els) =>
    els.findIndex((el) =>
      el.textContent?.includes("通知メールの再送の仕様を作りたい"),
    ),
  );
  expect(index).toBeGreaterThanOrEqual(0);
  const kept = rows.nth(index);
  const firstLine = kept.locator(".chat-session-line").first();
  const original = (
    await firstLine.locator(".chat-session-name").innerText()
  ).trim();

  for (const [key, newName] of [
    ["Enter", "キーで付けた名前 Enter"],
    ["Space", "キーで付けた名前 Space"],
  ] as const) {
    // 保存まで: キーでフォーカスを移し、キーで押す。
    const start = kept.getByRole("button", { name: "名前を変える" });
    await start.focus();
    await expect(start).toBeFocused();
    await page.keyboard.press(key);
    const input = kept.getByRole("textbox", { name: "会話の名前" });
    await expect(input).toBeFocused();
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.type(newName);
    await page.keyboard.press("Tab");
    const save = kept.getByRole("button", { name: "保存" });
    await expect(save).toBeFocused();
    await page.keyboard.press(key);
    await expect(input).toHaveCount(0);
    await expect(firstLine.locator(".chat-session-name")).toHaveText(newName);

    // やめるまで: 文字を打っても、「やめる」を押せば名前は変わらない。
    await kept.getByRole("button", { name: "名前を変える" }).focus();
    await page.keyboard.press(key);
    await expect(input).toBeFocused();
    await page.keyboard.press("ControlOrMeta+a");
    await page.keyboard.type("捨てる名前");
    await page.keyboard.press("Tab");
    await page.keyboard.press("Tab");
    const cancel = kept.getByRole("button", { name: "やめる" });
    await expect(cancel).toBeFocused();
    await page.keyboard.press(key);
    await expect(input).toHaveCount(0);
    await expect(firstLine.locator(".chat-session-name")).toHaveText(newName);
  }
  expect(original).not.toBe("");
});

test("会話の一覧: 名前 60 文字・課題 33 件・一部不明の費用でも、たたんだ枠は 2 行のまま、1 行目は「…」で切れ、最小幅 280px でも枠から出ない", async ({
  page,
}) => {
  const longName = "長".repeat(60);
  await page.route("**/api/v1/workspaces/alpha/chat", (route) =>
    route.fulfill({
      json: {
        additions: [],
        cost_usd: 0,
        messages: [],
        session_id: null,
        started_at: null,
        state: "idle",
      },
    }),
  );
  await page.route("**/api/v1/workspaces/*/chat/waiting", (route) =>
    route.fulfill({ body: "null", contentType: "application/json" }),
  );
  await page.route("**/api/v1/workspaces/alpha/chat/sessions", (route) =>
    route.fulfill({
      json: {
        sessions: [
          {
            challenges: Array.from({ length: 33 }, (_, i) => ({
              challenge_id: `C-${i + 1}`,
              status: i % 2 === 0 ? "in_progress" : "done",
              title: `課題 ${i + 1}`,
            })),
            closed_at: "2026-12-18T10:00:00.000Z",
            cost_unknown: true,
            cost_usd: 12.34,
            first_message: longName,
            id: "long-session",
            name: longName,
            last_message_at: "2026-12-18T09:12:00.000Z",
            open: false,
            started_at: "2026-12-18T08:00:00.000Z",
            transcript_available: true,
          },
        ],
      },
    }),
  );
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/?mock=chat-http");
  const panel = page.getByTestId("chat-panel");
  await (await menuItem(panel, "会話の一覧")).click();
  const row = panel.getByTestId("chat-session").filter({ hasText: longName });
  await expect(row).toContainText("課題 33 件");
  await expect(row).toContainText("一部不明");
  const line = row.locator(".chat-session-line");
  const lineHeight = await row.evaluate(
    (el) => Number.parseFloat(getComputedStyle(el).lineHeight) || 24,
  );
  // 既定の幅: 2 行のまま。1 行目の名前は 1 行で、はみ出した分が「…」になる。
  const nameEl = row.locator(".chat-session-name");
  await expect(line).toHaveCount(2);
  await expect(nameEl).toHaveCSS("text-overflow", "ellipsis");
  await expect(nameEl).toHaveCSS("white-space", "nowrap");
  const wide = await row.evaluate((el) => el.getBoundingClientRect().height);
  // 枠の高さは、行ごとの高さ（ボタンの高さを含む）の和と枠の余白だけ。各行が 1 行に収まる（行の高さが行間の 2 倍未満）ことで 2 行を確かめる。
  for (const h of await line.evaluateAll((els) =>
    els.map((e) => e.getBoundingClientRect().height),
  )) {
    expect(h).toBeLessThan(lineHeight * 2);
  }
  expect(wide).toBeLessThan(lineHeight * 5);

  // 欄の最小幅（280px）: 名前は切れて「…」になり、2 行目だけが折り返して、枠から横にはみ出さない。
  await panel.evaluate((el) =>
    (el as HTMLElement).style.setProperty("--chat-width", "280px"),
  );
  await expect
    .poll(async () => (await panel.boundingBox())?.width)
    .toBeLessThanOrEqual(281);
  const overflowing = await nameEl.evaluate(
    (el) => el.scrollWidth > el.clientWidth,
  );
  expect(overflowing).toBe(true);
  const first = line.first();
  expect(
    await first.evaluate((el) => el.getBoundingClientRect().height),
  ).toBeLessThan(lineHeight * 1.8);
  const rowBox = await row.boundingBox();
  const panelBox = await panel.boundingBox();
  expect(
    rowBox &&
      panelBox &&
      rowBox.x + rowBox.width <= panelBox.x + panelBox.width + 1,
  ).toBe(true);
  const meta = await row.locator(".chat-session-meta").evaluate((el) => ({
    sw: el.scrollWidth,
    cw: el.clientWidth,
  }));
  expect(meta.sw).toBeLessThanOrEqual(meta.cw + 1);
  const rightmost = await row.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return Array.from(el.querySelectorAll("*")).every(
      (c) => c.getBoundingClientRect().right <= r.right + 1,
    );
  });
  expect(rightmost).toBe(true);
});

test("会話の一覧: 閉じて開き直すと課題はたたまれた状態に戻る", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await expect(panel.getByTestId("chat-message-flywheel")).toContainText(
    "あなた待ち",
  );
  await (await menuItem(panel, "会話の一覧")).click();
  const toggle = panel.getByRole("button", { name: /^課題 1 件/ });
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await panel.getByRole("button", { name: "会話の一覧を閉じる" }).click();
  await (await menuItem(panel, "会話の一覧")).click();
  await expect(
    panel.getByRole("button", { name: /^課題 1 件/ }),
  ).toHaveAttribute("aria-expanded", "false");
});

test("会話の一覧: 「新しい会話」を押した直後は、記録の無いいまの会話の枠が一番上に出て、最初の発言の後は 1 つだけになる", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await expect(panel.getByTestId("chat-message-flywheel")).toContainText(
    "あなた待ち",
  );
  await (await menuItem(panel, "新しい会話")).click();
  await (await menuItem(panel, "会話の一覧")).click();
  const placeholder = panel.getByTestId("chat-session-placeholder");
  await expect(placeholder).toContainText("新しい会話(まだ発言なし)");
  await expect(placeholder).toContainText("いまの会話");
  await expect(placeholder).toContainText("始めたばかり");
  await expect(placeholder).not.toContainText("全文");
  await expect(panel.getByText("会話はまだありません。")).toHaveCount(0);
  await panel.getByRole("button", { name: "会話の一覧を閉じる" }).click();

  const sent = await send(page, "最初の発言");
  await expect(sent.getByTestId("chat-message-owner")).toHaveText("最初の発言");
  await (await menuItem(panel, "会話の一覧")).click();
  await expect(panel.getByTestId("chat-session-placeholder")).toHaveCount(0);
  await expect(
    panel.getByTestId("chat-session").filter({ hasText: "いまの会話" }),
  ).toHaveCount(1);
});

test("許可の確認は理由の欄つきの「許可する」「断る」を出し、理由を添えて断ると結果だけになる", async ({
  page,
}) => {
  await page.goto("/");
  const panel = await send(page, "許可の確認 を出して");
  const prompt = panel.getByTestId("chat-prompt");
  await expect(prompt.getByTestId("chat-prompt-target")).toContainText(
    "末尾の印",
  );
  await expect(prompt.getByRole("button")).toHaveText(["許可する", "断る"]);
  await prompt
    .getByRole("textbox", { name: "断る理由（任意）" })
    .fill("題名を直してから");
  await prompt.getByRole("button", { name: "断る" }).click();
  await expect(prompt).toContainText(
    "断りました（伝えた文: 題名を直してから）",
  );
  await expect(prompt.getByRole("button")).toHaveCount(0);
  await expect(prompt.getByRole("textbox")).toHaveCount(0);
});

test("答えを待つ確認がある間に「止める」を押すと、返事が止まり、確認は答えられなかったになる", async ({
  page,
}) => {
  await page.goto("/");
  const panel = await send(page, "許可の確認 を出して");
  const prompt = panel.getByTestId("chat-prompt");
  await expect(prompt.getByRole("button", { name: "許可する" })).toBeVisible();
  await panel.getByRole("button", { name: "止める" }).click();
  await expect(prompt).toContainText("答えられませんでした");
  await expect(prompt.getByRole("button")).toHaveCount(0);
  await expect(panel.getByText("止めました。")).toBeVisible();
});

// 偽の API に無い形（実行中の行と終わった行の混在・複数を選べる問い）は、応答を差し込んで確かめる。
test("道具の一覧の「実行中」は running の行だけに出て、複数を選べる問いはチェックと「送る」で答える", async ({
  page,
}) => {
  const at = "2026-11-25T00:00:00.000Z";
  const question = "どれを直しますか？";
  const posted: unknown[] = [];
  await page.route("**/api/v1/workspaces/alpha/chat**", async (route) => {
    const req = route.request();
    if (new URL(req.url()).pathname.endsWith("/chat/runtime")) {
      await route.fulfill({
        json: {
          measured_at: new Date().toISOString(),
          models: [],
          rate_limits: [],
        },
      });
      return;
    }
    if (req.method() === "POST") {
      posted.push(req.postDataJSON());
      await route.fulfill({ status: 204 });
      return;
    }
    await route.fulfill({
      json: {
        cost_usd: 0,
        session_id: "s-1",
        additions: [],
        started_at: at,
        state: "replying",
        messages: [
          {
            activity: [
              { id: "a", tool: "Read", target: "docs/a.md", state: "ok" },
              { id: "b", tool: "Bash", target: "make gate", state: "error" },
              { id: "c", tool: "Grep", target: "再送", state: "running" },
            ],
            body: "選んでください。",
            cost_usd: 0,
            created_at: at,
            id: 2,
            role: "orchestrator",
            state: "replying",
            viewing: null,
            prompts: [
              {
                id: 52,
                kind: "question",
                state: "pending",
                tool: "AskUserQuestion",
                target: null,
                questions: [
                  {
                    question,
                    multi_select: true,
                    options: [
                      { label: "試験", description: "" },
                      { label: "文書", description: "" },
                    ],
                  },
                ],
                answer: null,
                created_at: at,
                answered_at: null,
              },
            ],
          },
        ],
      },
    });
  });
  await page.route("**/api/v1/workspaces/*/chat/waiting", (route) =>
    route.fulfill({ body: "null", contentType: "application/json" }),
  );
  await page.goto("/?mock=chat-http");
  const panel = page.getByTestId("chat-panel");
  const activity = panel.getByTestId("chat-activity");
  await activity.getByText("使った道具（3 件）").click();
  await expect(activity.getByRole("listitem")).toHaveText([
    "Read docs/a.md 成功",
    "Bash make gate 失敗",
    "Grep 再送 実行中",
  ]);

  const prompt = panel.getByTestId("chat-prompt");
  await expect(prompt.getByRole("checkbox")).toHaveCount(3); // 2 + ほかの答えを書く
  await expect(prompt.getByRole("textbox")).toHaveCount(0);
  const submit = prompt.getByRole("button", { name: "送る" });
  await expect(submit).toBeDisabled();
  await prompt.getByRole("checkbox", { name: "文書" }).check();
  await prompt.getByRole("checkbox", { name: "試験" }).check();
  // 見出しは太字、説明の無いカードは見出しだけ。選んだカードは選んでいないカードと色が違う
  const cards = prompt.locator(".chat-card");
  await expect(cards.first().locator("b")).toHaveCSS("font-weight", "700");
  const bg = (i: number) =>
    cards.nth(i).evaluate((el) => getComputedStyle(el).backgroundColor);
  expect(await bg(0)).not.toBe(await bg(2));
  await submit.click();
  await expect
    .poll(() => posted)
    .toEqual([{ answers: { [question]: "試験, 文書" } }]);
});

test("S3: 問いのカードは枠で区切られ、説明は見出しの下の行に通常の太さで出て、狭い幅でも長文がはみ出さず、余白を押しても選べ、キーボードだけで答えられる", async ({
  page,
}) => {
  const at = "2026-11-25T00:00:00.000Z";
  const question = "どちらにしますか？";
  const long = `${"とても長い説明の文".repeat(12)}${"x".repeat(60)}`;
  const posted: unknown[] = [];
  await page.route("**/api/v1/workspaces/alpha/chat**", async (route) => {
    const req = route.request();
    if (new URL(req.url()).pathname.endsWith("/chat/runtime")) {
      await route.fulfill({
        json: { measured_at: at, models: [], rate_limits: [] },
      });
      return;
    }
    if (req.method() === "POST") {
      posted.push(req.postDataJSON());
      await route.fulfill({ status: 204 });
      return;
    }
    await route.fulfill({
      json: {
        cost_usd: 0,
        session_id: "s-1",
        additions: [],
        started_at: at,
        state: "replying",
        messages: [
          {
            activity: [],
            body: "選んでください。",
            cost_usd: 0,
            created_at: at,
            id: 2,
            role: "orchestrator",
            state: "replying",
            viewing: null,
            prompts: [
              {
                id: 53,
                kind: "question",
                state: "pending",
                tool: "AskUserQuestion",
                target: null,
                questions: [
                  {
                    question,
                    multi_select: false,
                    options: [
                      { label: "案A", description: long },
                      { label: "案B", description: "" },
                    ],
                  },
                ],
                answer: null,
                created_at: at,
                answered_at: null,
              },
            ],
          },
        ],
      },
    });
  });
  await page.route("**/api/v1/workspaces/*/chat/waiting", (route) =>
    route.fulfill({ body: "null", contentType: "application/json" }),
  );
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/?mock=chat-http");
  const prompt = page.getByTestId("chat-panel").getByTestId("chat-prompt");
  const cards = prompt.locator(".chat-card");
  await expect(cards).toHaveCount(3);
  // 枠: 各カードに境界線がある
  for (let i = 0; i < 3; i++)
    await expect(cards.nth(i)).toHaveCSS("border-top-width", "1px");
  // 説明は通常の太さで、見出しより下の行にある
  const title = cards.first().locator("b");
  const desc = cards.first().locator(".chat-prompt-description");
  await expect(desc).toHaveCSS("font-weight", "400");
  const tb = await title.boundingBox();
  const db = await desc.boundingBox();
  expect(db && tb && db.y >= tb.y + tb.height - 1).toBe(true);
  // 長文が枠・確認の枠からはみ出さない
  const pb = await prompt.boundingBox();
  for (let i = 0; i < 3; i++) {
    const cb = await cards.nth(i).boundingBox();
    expect(
      cb && pb && cb.x >= pb.x - 1 && cb.x + cb.width <= pb.x + pb.width + 1,
    ).toBe(true);
  }
  expect(
    await cards.first().evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
  ).toBe(true);
  // 余白（枠の端）を押しても選べる
  await cards.nth(1).click({ position: { x: 2, y: 2 } });
  await expect(prompt.getByRole("radio", { name: /案B/ })).toBeChecked();
  // キーボードだけ: 選択肢を矢印で動かし、ほかの答えを選んで入力し、送る
  await prompt.getByRole("radio", { name: /案A/ }).focus();
  await page.keyboard.press("Space");
  await expect(prompt.getByRole("radio", { name: /案A/ })).toBeChecked();
  await page.keyboard.press("ArrowDown");
  await expect(prompt.getByRole("radio", { name: /案B/ })).toBeChecked();
  await page.keyboard.press("ArrowDown");
  await expect(
    prompt.getByRole("radio", { name: "ほかの答えを書く" }),
  ).toBeChecked();
  const submit = prompt.getByRole("button", { name: "送る" });
  await expect(submit).toBeDisabled();
  await page.keyboard.press("Tab");
  await expect(prompt.getByRole("textbox")).toBeFocused();
  await page.keyboard.type("案C");
  await page.keyboard.press("Tab");
  await expect(submit).toBeFocused();
  await expect(submit).toBeEnabled();
  await page.keyboard.press("Enter");
  await expect.poll(() => posted).toEqual([{ answers: { [question]: "案C" } }]);
});

test("#1460: 境界で幅を調整し、折りたたみ・再読み込み・狭い画面でも操作できる", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  const separator = page.getByRole("separator", { name: "対話欄の横幅" });
  await expect(separator).toBeVisible();
  const width = () => panel.evaluate((el) => el.getBoundingClientRect().width);
  const initial = await width();
  const box = await separator.boundingBox();
  if (!box) throw new Error("対話欄の境界が見つかりません");
  await page.mouse.move(box.x + box.width / 2, box.y + 80);
  await page.mouse.down();
  await page.mouse.move(box.x - 180, box.y + 80, { steps: 5 });
  await page.mouse.up();
  await expect.poll(width).toBeGreaterThan(initial + 150);
  const dragged = await width();
  await separator.press("ArrowLeft");
  await expect.poll(width).toBe(dragged + 20);
  const adjusted = await width();
  await panel.getByRole("button", { name: "対話の欄をたたむ" }).click();
  await expect(separator).toBeHidden();
  await panel.getByRole("button", { name: "対話の欄を開く" }).click();
  await expect.poll(width).toBe(adjusted);
  await page.reload();
  await expect.poll(width).toBe(adjusted);
  await separator.press("End");
  expect(
    await page.locator(".shell-main").evaluate((el) => el.clientWidth),
  ).toBeGreaterThanOrEqual(360);
  await separator.press("Home");
  await expect.poll(width).toBe(280);
  await page.setViewportSize({ width: 700, height: 900 });
  await expect(separator).toBeHidden();
  const body = await page.locator(".shell-main").boundingBox();
  const chat = await panel.boundingBox();
  if (!body || !chat) throw new Error("画面が見つかりません");
  expect(chat.y).toBeGreaterThanOrEqual(body.y + body.height - 1);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(700);
});

test("#1460: 入力欄は改行で伸び、長文は欄内スクロール、Ctrl/Cmd+Enter で送信（Enter・Shift+Enter は送らない）", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  const input = panel.getByRole("textbox", {
    name: "オーケストレーターへの文",
  });
  const height = () =>
    input.evaluate((el) => el.getBoundingClientRect().height);
  const initial = await height();
  await input.fill("一行目");
  await input.press("Enter");
  await page.keyboard.insertText("二");
  await expect(input).toHaveValue("一行目\n二");
  await input.fill("一行目\n二行目\n三行目\n四行目\n五行目");
  await expect.poll(height).toBeGreaterThan(initial);
  await input.fill("長い文\n".repeat(100));
  await expect
    .poll(() => input.evaluate((el) => el.scrollHeight > el.clientHeight))
    .toBe(true);
  await input.fill("一行目\n二行目");
  // 読み込み中はショートカットでも送信しない。送信可能になってから操作する。
  await expect(panel.getByRole("button", { name: "送る" })).toBeEnabled();
  await input.press("Enter");
  await input.press("Shift+Enter");
  // 改行として入るだけで送られない（送信は非同期なので少し待ってから確かめる）。
  await expect(input).toHaveValue("一行目\n二行目\n\n");
  await page.waitForTimeout(500);
  await expect(panel.getByTestId("chat-message-owner")).toHaveCount(0);
  await input.fill("一行目\n二行目");
  await input.press("ControlOrMeta+Enter");
  await expect(panel.getByTestId("chat-message-owner")).toHaveText(
    "一行目 二行目",
  );
  await expect(input).toHaveValue("");
  await expect.poll(height).toBe(initial);
});

test("#1460: 長い会話を最新位置で開き、過去を読んだ後に最新へ戻る", async ({
  page,
}) => {
  const at = "2026-11-25T00:00:00.000Z";
  await page.route("**/api/v1/workspaces/alpha/chat**", async (route) => {
    if (new URL(route.request().url()).pathname.endsWith("/chat/runtime")) {
      await route.fulfill({
        json: {
          measured_at: new Date().toISOString(),
          models: [],
          rate_limits: [],
        },
      });
      return;
    }
    await route.fulfill({
      json: {
        cost_usd: 0,
        session_id: "s-1",
        additions: [],
        started_at: at,
        state: "idle",
        messages: Array.from({ length: 40 }, (_, i) => ({
          id: i + 1,
          role: i % 2 === 0 ? "owner" : "orchestrator",
          body: `メッセージ ${i + 1}：${"長い会話の本文です。".repeat(7)}`,
          activity: [],
          prompts: [],
          cost_usd: 0,
          created_at: at,
          state: "done",
          viewing: null,
        })),
      },
    });
  });
  await page.route("**/api/v1/workspaces/*/chat/waiting", (route) =>
    route.fulfill({ body: "null", contentType: "application/json" }),
  );
  await page.goto("/?mock=chat-http");
  const panel = page.getByTestId("chat-panel");
  const log = panel.getByTestId("chat-log");
  await expect(panel.getByTestId("chat-message-orchestrator")).toHaveCount(20);
  const distance = () =>
    log.evaluate((el) =>
      Math.abs(el.scrollHeight - el.clientHeight - el.scrollTop),
    );
  await expect.poll(distance).toBeLessThanOrEqual(1);
  await log.evaluate((el) => {
    el.scrollTop = 0;
  });
  const latest = panel.getByRole("button", { name: "最新のメッセージへ ↓" });
  await expect(latest).toBeVisible();
  await latest.click();
  await expect.poll(distance).toBeLessThanOrEqual(1);
  await expect(latest).toBeHidden();
});

test("#1462: モデルと effort を選んで送ると、同じ会話に選択が残る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  const panel = page.getByTestId("chat-panel");
  const model = panel.getByLabel("対話モデル");
  const effort = panel.getByLabel("対話 effort");
  await expect(model).toBeEnabled();
  await model.selectOption("sonnet");
  await effort.selectOption("medium");
  await send(page, "モデルを変更した相談");
  await expect(panel.getByTestId("chat-message-owner")).toContainText(
    "モデルを変更した相談",
  );
  await expect(model).toHaveValue("sonnet");
  await expect(effort).toHaveValue("medium");
  // 使用量の表は欄の上に重ねて開き、外側のクリック（選択の操作を含む）で閉じる（#1771）ので、確かめる直前に開く。
  await panel.getByRole("button", { name: "使用量" }).click();
  await expect(panel.getByText("5時間: —")).toBeVisible();
});

test("#1561: 会話の一覧・新しい会話・枠は常には出ず、☰ と「使用量」で開く。モデルは常に見える", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/waiting");
  const panel = page.getByTestId("chat-panel");
  await expect(
    panel.getByRole("heading", { name: "alpha との対話" }),
  ).toBeVisible();
  await expect(panel.getByRole("button", { name: "使用量" })).toBeVisible();
  await expect(panel.getByLabel("対話モデル")).toBeVisible();
  await expect(panel.getByRole("button", { name: "会話の一覧" })).toHaveCount(
    0,
  );
  await expect(panel.getByRole("button", { name: "新しい会話" })).toHaveCount(
    0,
  );
  await expect(panel.getByText(/^5時間:/)).toHaveCount(0);
  await panel.getByRole("button", { name: "メニュー" }).click();
  await expect(panel.getByRole("button", { name: "会話の一覧" })).toBeVisible();
  await expect(panel.getByRole("button", { name: "新しい会話" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(panel.getByRole("button", { name: "新しい会話" })).toHaveCount(
    0,
  );
  await panel.getByRole("button", { name: "使用量" }).click();
  await expect(panel.getByText(/^5時間:/)).toBeVisible();
  await expect(panel.getByText(/^週間:/)).toBeVisible();
});

test("#2109: 覚えた幅が無いと左の列を除いた領域の半分で開き、ウィンドウ幅に追従する。覚えた幅があればそれを使い、既定の幅は保存しない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  const separator = page.getByRole("separator", { name: "対話欄の横幅" });
  const width = () => panel.evaluate((el) => el.getBoundingClientRect().width);
  await expect.poll(width).toBeCloseTo((1440 - 64) / 2, 0);
  await expect(separator).toHaveAttribute("aria-valuenow", "688");
  await expect(separator).toHaveAttribute("aria-valuetext", "688px");
  expect(
    await page.evaluate(() => localStorage.getItem("flywheel.chat.width")),
  ).toBeNull();
  await page.setViewportSize({ width: 1200, height: 900 });
  await expect.poll(width).toBeCloseTo((1200 - 64) / 2, 0);
  // 欄の幅は CSS ですぐ変わるが、キーの起点の幅は ResizeObserver の通知の後に変わる。反映を待ってから押す。
  await expect(separator).toHaveAttribute("aria-valuenow", "568");
  // 既定の幅から、見えている幅を起点にキーで動く。
  await separator.press("ArrowLeft");
  await expect.poll(width).toBe(568 + 20);
  // 最小の幅・本文に残す幅の制限は既定の幅にも効く。
  await page.evaluate(() => localStorage.removeItem("flywheel.chat.width"));
  await page.setViewportSize({ width: 1024, height: 900 });
  await page.reload();
  await expect.poll(width).toBeCloseTo((1024 - 64) / 2, 0);
  expect(
    await page.locator(".shell-main").evaluate((el) => el.clientWidth),
  ).toBeGreaterThanOrEqual(360);
  // 覚えた幅があればそれを使う。
  await page.evaluate(() => localStorage.setItem("flywheel.chat.width", "400"));
  await page.reload();
  await expect.poll(width).toBe(400);
});

test("#2109: 対話の欄が既定の幅でも、1024px と 1440px で各画面がページ全体で横にスクロールしない", async ({
  page,
}) => {
  for (const viewport of [1024, 1440]) {
    await page.setViewportSize({ width: viewport, height: 900 });
    for (const screen of ["waiting", "work", "goals"]) {
      await page.goto(`/#/a/alpha/${screen}`);
      await expect(page.getByTestId("chat-panel")).toBeVisible();
      await expect(page.getByTestId(`${screen}-screen`)).toBeVisible();
      await page.waitForLoadState("networkidle");
      await expectNoPageOverflow(page);
    }
  }
});

// AC-f0d44696・AC-435537a5: モデルを選ぶ欄の幅と、いちばん狭い幅での 1 行。
async function routeRuntimeChat(
  page: Page,
  modelName: string,
  selected = "long",
) {
  const at = new Date().toISOString();
  await page.route("**/api/v1/workspaces/alpha/chat**", async (route) => {
    if (new URL(route.request().url()).pathname.endsWith("/chat/runtime")) {
      await route.fulfill({
        json: {
          measured_at: at,
          engine: "claude",
          models: [
            { value: "long", name: modelName, efforts: ["low", "high"] },
            { value: "default", name: "Default", efforts: [] },
          ],
          rate_limits: [],
        },
      });
      return;
    }
    await route.fulfill({
      json: {
        cost_usd: 0,
        session_id: "s-1",
        additions: [],
        started_at: at,
        state: "idle",
        messages: [],
        settings: { model: selected, effort: "low" },
        usage: {
          model: "long",
          effort: "low",
          input_tokens: 100000,
          context_window: 100000,
          model_measured_at: at,
          effort_measured_at: at,
          context_measured_at: at,
        },
      },
    });
  });
}

const LONG_NAME = "Claude Opus 4.7 (1M context) とても長いモデル名";

// 選んでいるのが既定（一覧に長い名前があっても短い幅）と長い名前の両方で、既定の幅から欄を広げても幅が変わらない。
for (const selected of ["", "long"]) {
  test(`AC-f0d44696: 欄を広げてもモデルを選ぶ欄の幅は変わらず、名前が切れない（選択: ${selected || "既定"}）`, async ({
    page,
  }) => {
    await routeRuntimeChat(page, LONG_NAME, selected);
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto("/?mock=chat-http");
    const panel = page.getByTestId("chat-panel");
    const model = panel.getByLabel("対話モデル");
    await expect(model).toBeEnabled();
    const separator = page.getByRole("separator", { name: "対話欄の横幅" });
    const measure = () =>
      model.evaluate((el) => ({
        box: el.getBoundingClientRect().width,
        clipped: el.scrollWidth > el.clientWidth,
      }));
    const initial = await measure();
    // ArrowLeft は欄を広げる
    for (let i = 0; i < 5; i++) await separator.press("ArrowLeft");
    await separator.press("End");
    const wider = await measure();
    expect(wider.box).toBe(initial.box);
    expect(initial.clipped).toBe(false);
    // 幅は選んでいる名前（見えない写し）で決まり、一覧の最長の名前では決まらない。
    const sizer = panel.locator(".chat-runtime-model-size");
    await expect(sizer).toHaveText(
      selected === "" ? "既定（Claude の設定）" : LONG_NAME,
    );
    const sizerWidth = await sizer.evaluate(
      (el) => el.getBoundingClientRect().width,
    );
    expect(initial.box).toBeCloseTo(sizerWidth, 0);
  });
}

test("AC-435537a5: いちばん狭い幅 280px で、モデル・effort・ctx・使用量の上端がそろい、横にはみ出さない", async ({
  page,
}) => {
  await routeRuntimeChat(
    page,
    "Claude Opus 4.7 (1M context) とても長いモデル名",
  );
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto("/?mock=chat-http");
  const panel = page.getByTestId("chat-panel");
  const separator = page.getByRole("separator", { name: "対話欄の横幅" });
  await separator.press("Home");
  await expect
    .poll(() => panel.evaluate((el) => el.getBoundingClientRect().width))
    .toBe(280);
  const ctx = panel.getByText("ctx 100%");
  await expect(ctx).toBeVisible();
  const items = [
    panel.getByLabel("対話モデル"),
    panel.getByLabel("対話 effort"),
    ctx,
    panel.getByRole("button", { name: "使用量" }),
  ];
  const boxes = await Promise.all(items.map((l) => l.boundingBox()));
  const row = panel.locator(".chat-runtime-line");
  const rowBox = await row.boundingBox();
  if (!rowBox || boxes.some((b) => !b)) throw new Error("要素が見つかりません");
  const tops = boxes.map((b) => Math.round((b?.y ?? 0) + (b?.height ?? 0) / 2));
  expect(Math.max(...tops) - Math.min(...tops)).toBeLessThanOrEqual(6);
  for (const b of boxes)
    expect((b?.x ?? 0) + (b?.width ?? 0)).toBeLessThanOrEqual(
      rowBox.x + rowBox.width + 1,
    );
  expect(await row.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(
    true,
  );
  await expectNoPageOverflow(page);
});

test("AC-e99e27e4・AC-395bb08d: 開くボタンは「«」だけが見え、読み上げ名は「対話の欄を開く」。「»」で閉じる", async ({
  page,
}) => {
  await page.goto("/");
  const panel = page.getByTestId("chat-panel");
  await panel.getByRole("button", { name: "対話の欄をたたむ" }).click();
  const open = panel.getByRole("button", { name: "対話の欄を開く" });
  await expect(open).toHaveText("«");
  await open.click();
  const fold = panel.getByRole("button", { name: "対話の欄をたたむ" });
  await expect(fold).toHaveText("»");
});

test("S4: 画面を読み直した後、枠の取り直し（GET …/chat/runtime）の応答を止めたままでも、残した 5 つの値が先に出る", async ({
  page,
}) => {
  const now = Date.now();
  const iso = (offsetMs: number) => new Date(now + offsetMs).toISOString();
  let release: () => void = () => {};
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  let runtimeAsked = 0;
  await page.route("**/api/v1/workspaces/alpha/chat**", async (route) => {
    if (new URL(route.request().url()).pathname.endsWith("/chat/runtime")) {
      runtimeAsked++;
      // 取り直しの応答は止めたまま（テストの終わりに放す）。
      await held;
      await route.abort();
      return;
    }
    await route.fulfill({
      json: {
        cost_usd: 0,
        session_id: "s-1",
        additions: [],
        started_at: iso(-60_000),
        state: "idle",
        messages: [],
        rate_limits: [
          {
            kind: "session",
            used_percent: 30,
            resets_at: iso(3_600_000),
            measured_at: iso(-1_000),
          },
          {
            kind: "weekly_all",
            used_percent: 62,
            resets_at: iso(7_200_000),
            measured_at: iso(-1_000),
          },
        ],
        usage: {
          model: "claude-test-model",
          effort: "high",
          input_tokens: 25000,
          context_window: 100000,
          model_measured_at: iso(-1_000),
          effort_measured_at: iso(-1_000),
          context_measured_at: iso(-1_000),
        },
      },
    });
  });
  try {
    await page.goto("/?mock=chat-http");
    await page.reload();
    const panel = page.getByTestId("chat-panel");
    await expect(panel.getByText("ctx 25%")).toBeVisible();
    await panel.getByRole("button", { name: "使用量" }).click();
    await expect(
      panel.getByText(/^直近の実行モデル: claude-test-model（/),
    ).toBeVisible();
    await expect(panel.getByText(/^実効 effort: high（/)).toBeVisible();
    await expect(panel.getByText(/^コンテキスト: 25%（/)).toBeVisible();
    await expect(panel.getByText(/^5時間: 30%（/)).toBeVisible();
    await expect(panel.getByText(/^週間: 62%（/)).toBeVisible();
    // 取り直しは出ているが応答は止まったまま（その間も値は消えない）。
    expect(runtimeAsked).toBeGreaterThan(0);
    await expect(panel.getByRole("button", { name: "取得中…" })).toBeVisible();
  } finally {
    release();
  }
});
