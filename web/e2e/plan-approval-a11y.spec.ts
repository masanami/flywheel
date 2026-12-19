import { type Locator, type Page, expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";
import { openWaitingRow } from "./waitingIds";

// 計画の承認まわりの画面（あなた待ちの要約・詳細ページ）の、幅 360px とキーボードだけの操作。
// 偽のデータの場面: C-35（問いなし・並行するまとまり 1 →（2 3）→ 4）・C-40（長い題名・タスク 10 件・長い問い）。

const waitingUrl = "/#/a/alpha/waiting";
const detail = (id: string) => `/#/a/alpha/challenges/${id}`;

// 起点（クリックして順番の出発点にした要素）から Tab だけで対象へ届くことを確かめる。直接 focus() しない。
// 出発点が見出しのボタンのとき（クリックで開閉が変わる）は focus() で出発点を置く。
async function tabTo(page: Page, start: Locator, target: Locator, max = 80) {
  if ((await start.evaluate((e) => e.tagName)) === "BUTTON")
    await start.focus();
  else await start.click();
  for (let i = 0; i < max; i++) {
    await page.keyboard.press("Tab");
    if (await target.evaluate((e) => e === document.activeElement)) return;
  }
  throw new Error("Tab で対象へ届かない");
}

const waitingRow = (page: Page, id: string) =>
  page.locator(`[data-testid=waiting-rows] > li[data-challenge-id="${id}"]`);

async function openWaiting(page: Page, id: string) {
  await page.goto(waitingUrl);
  const row = waitingRow(page, id);
  await expect(row).toBeVisible();
  await row.locator(":scope > .waiting-head").click();
  await expect(row.getByTestId("plan-panel")).toBeVisible();
  return row;
}

// 読み上げの値（アクセシビリティ木の expanded）を読む。<details> の summary は属性を持たないので、ブラウザが公開する値で見る。
async function axExpanded(page: Page, el: Locator): Promise<boolean | null> {
  await el.evaluate((e) => e.setAttribute("data-ax-probe", "1"));
  const cdp = await page.context().newCDPSession(page);
  try {
    const { root } = await cdp.send("DOM.getDocument", { depth: 0 });
    const { nodeId } = await cdp.send("DOM.querySelector", {
      nodeId: root.nodeId,
      selector: "[data-ax-probe]",
    });
    const { node } = await cdp.send("DOM.describeNode", { nodeId });
    const { nodes } = await cdp.send("Accessibility.getPartialAXTree", {
      backendNodeId: node.backendNodeId,
      fetchRelatives: false,
    });
    const prop = nodes[0]?.properties?.find((p) => p.name === "expanded");
    return prop ? Boolean(prop.value.value) : null;
  } finally {
    await cdp.detach();
    await el.evaluate((e) => e.removeAttribute("data-ax-probe"));
  }
}

test("AC-7101a7f1: 幅 360px で、あなた待ちの計画の行（開いた状態）がはみ出さない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await openWaiting(page, "C-40");
  await expectNoPageOverflow(page);
  await page.goto(waitingUrl);
  await page.locator("[data-testid=waiting-rows] > li").first().waitFor();
  await expectNoPageOverflow(page);
});

test("AC-7101a7f1: 幅 360px で、詳細ページ（タスク 10 件・行と畳んだ節と問いを開いた状態）がはみ出さない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto(detail("C-40"));
  await expect(page.getByTestId("plan-tasks")).toBeVisible();
  await expectNoPageOverflow(page);
  const rows = page.getByTestId("plan-task-row");
  expect(await rows.count()).toBe(10);
  // 全部の行を開く（行は同時に 1 つだけ開く。1 つずつ開いて確かめる）
  for (let i = 0; i < 10; i++) {
    await rows.nth(i).getByTestId("plan-task-toggle").click();
    await expectNoPageOverflow(page);
  }
  // 畳んだ節を全部開く
  const sections = page.locator("details");
  const n = await sections.count();
  for (let i = 0; i < n; i++) {
    await sections.nth(i).evaluate((d) => {
      (d as HTMLDetailsElement).open = true;
    });
  }
  await expectNoPageOverflow(page);
  // 問い（決めてほしいこと）が開いている
  await expect(page.getByTestId("detail-decide")).toBeVisible();
  await expectNoPageOverflow(page);
});

test("AC-5c7f7f39: あなた待ちの計画の行の見出し・承認・却下・対話の欄で答える・詳細リンクへ Tab で届き、Enter・Space で動き、要素が決まった順に並ぶ", async ({
  page,
}) => {
  await page.goto(waitingUrl);
  // 問いなし（C-35）: 見出しの開閉、承認（Enter）、却下（Space）、詳細リンク（Enter）
  const row = waitingRow(page, "C-35");
  const head = row.locator(":scope > .waiting-head");
  await head.focus();
  await expect(head).toHaveAttribute("aria-expanded", "false");
  await page.keyboard.press("Enter");
  await expect(head).toHaveAttribute("aria-expanded", "true");
  await page.keyboard.press("Space");
  await expect(head).toHaveAttribute("aria-expanded", "false");
  await page.keyboard.press("Space");
  await expect(head).toHaveAttribute("aria-expanded", "true");
  const panel = row.getByTestId("plan-panel");
  const approve = panel.getByTestId("plan-panel-approve");
  const link = panel.getByTestId("plan-panel-detail-link");
  await tabTo(page, head, approve);
  await tabTo(page, head, link);
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/a\/alpha\/challenges\/C-35/);
  // 承認（Enter）
  await page.goto(waitingUrl);
  const row2 = waitingRow(page, "C-35");
  const head2 = row2.locator(":scope > .waiting-head");
  await openWaitingRow(row2);
  const approve2 = row2.getByTestId("plan-panel-approve");
  await tabTo(page, head2, approve2);
  await page.keyboard.press("Enter");
  await expect(page.getByTestId("operation-text")).toContainText(
    "の計画を承認しました。",
  );
  // 却下（C-4）: 理由の欄へ Tab で届いて入力し、続けて却下のボタンへ Tab で届き、Space で動く
  await page.goto(waitingUrl);
  const row4 = waitingRow(page, "C-4");
  const head4 = row4.locator(":scope > .waiting-head");
  await openWaitingRow(row4);
  const reason = row4.getByLabel("却下の理由");
  const reject = row4.getByRole("button", { name: "却下" });
  await expect(reject).toBeDisabled();
  await tabTo(page, head4, reason);
  await page.keyboard.type("範囲が広すぎる");
  await tabTo(page, reason, reject);
  await page.keyboard.press("Space");
  await expect(page.getByTestId("operation-text").last()).toContainText(
    "の計画を却下しました。",
  );
  // 答えが要る問いあり（C-3）: 「対話の欄で答える」へ Tab で届き、Space で動く
  await page.goto(waitingUrl);
  const row3 = waitingRow(page, "C-3");
  const head3 = row3.locator(":scope > .waiting-head");
  await openWaitingRow(row3);
  const chat = row3.getByTestId("answer-in-chat");
  await tabTo(page, head3, chat);
  const panel3 = row3.getByTestId("plan-panel");
  const ys: number[] = [];
  for (const el of [
    head3,
    panel3.getByTestId("plan-panel-differences"),
    panel3.getByTestId("plan-panel-scale-line"),
    panel3.getByTestId("plan-panel-topics"),
    panel3.getByTestId("plan-panel-approve"),
    chat,
    panel3.getByTestId("plan-panel-detail-link"),
  ])
    ys.push((await el.boundingBox())?.y ?? Number.NaN);
  expect(
    ys,
    "あなた待ちの並び（題名・開始の 1 行・問い・ボタン・リンク）",
  ).toEqual([...ys].sort((x, y) => x - y));
  await page.keyboard.press("Space");
  const input = page
    .getByTestId("chat-panel")
    .getByRole("textbox", { name: "オーケストレーターへの文" });
  await expect(input).toBeFocused();
  await expect(input).not.toHaveValue("");
});

test("AC-5c7f7f39: 詳細ページの進行図の番号・タスクの行・畳んだ節・AI が決めたことが、キーボードだけで開閉でき、開閉の状態が読み上げの値に出る", async ({
  page,
}) => {
  await page.goto(detail("C-35"));
  const diagram = page.getByTestId("plan-diagram");
  await expect(diagram).toBeVisible();
  const numbers = diagram.getByTestId("plan-diagram-number");
  await expect(numbers).toHaveCount(4);
  // 進行図の番号へ Tab で届く（先頭の番号から順に）
  const title = page.getByTestId("detail-title");
  await tabTo(page, title, numbers.nth(0));
  await page.keyboard.press("Tab");
  await expect(numbers.nth(1)).toBeFocused();
  // 番号 3 を Enter で押すと、その行が開き、フォーカスがその行の開閉のボタンへ移る
  await tabTo(page, title, numbers.nth(2));
  await page.keyboard.press("Space");
  const row3 = page.locator('[data-testid=plan-task-row][data-number="3"]');
  const toggle3 = row3.getByTestId("plan-task-toggle");
  await expect(toggle3).toHaveAttribute("aria-expanded", "true");
  await expect(toggle3).toBeFocused();
  await expect(row3.getByTestId("plan-task-body")).toBeVisible();
  // Space で閉じ、Enter で開く
  await page.keyboard.press("Space");
  await expect(toggle3).toHaveAttribute("aria-expanded", "false");
  await page.keyboard.press("Enter");
  await expect(toggle3).toHaveAttribute("aria-expanded", "true");
  // 4 の行は番号のボタンへ Tab で届く。開くと 3 が青くなる（待つ相手）
  const toggle4 = page
    .locator('[data-testid=plan-task-row][data-number="4"]')
    .getByTestId("plan-task-toggle");
  await tabTo(page, title, toggle4);
  await page.keyboard.press("Space");
  await expect(toggle4).toHaveAttribute("aria-expanded", "true");
  await expect(toggle3).toHaveAttribute("aria-expanded", "false");
  await expect(row3.getByTestId("plan-task-awaited")).toBeVisible();

  // 畳んだ節: summary へ Tab で届き、Enter・Space で開閉し、読み上げの値（expanded）が変わる
  const body = page.getByTestId("plan-body");
  const summary = body.locator(":scope > summary");
  await tabTo(page, title, summary);
  expect(await axExpanded(page, summary)).toBe(false);
  await page.keyboard.press("Enter");
  await expect(body).toHaveJSProperty("open", true);
  expect(await axExpanded(page, summary)).toBe(true);
  await page.keyboard.press("Space");
  await expect(body).toHaveJSProperty("open", false);
  expect(await axExpanded(page, summary)).toBe(false);

  // AI が決めたこと: 節と、その中の 1 件ずつ
  const section = page.getByTestId("detail-ai-decisions");
  const sectionSummary = section.locator(":scope > summary");
  await tabTo(page, title, sectionSummary);
  await page.keyboard.press("Enter");
  await expect(section).toHaveJSProperty("open", true);
  expect(await axExpanded(page, sectionSummary)).toBe(true);
  const item = section.getByTestId("ai-decision").first();
  const itemSummary = item.getByTestId("ai-decision-title");
  await page.keyboard.press("Tab");
  await expect(itemSummary).toBeFocused();
  await page.keyboard.press("Space");
  await expect(item).toHaveJSProperty("open", true);
  expect(await axExpanded(page, itemSummary)).toBe(true);
  await page.keyboard.press("Enter");
  await expect(item).toHaveJSProperty("open", false);
  expect(await axExpanded(page, itemSummary)).toBe(false);
});

test("AC-a2c301d4・AC-51f8e944: 全部のタスクを合わせた画面で、詳細ページの節が決まった順（何を → なぜいま → 決めてほしいこと → 計画のタスク → 費用の上限 → AI が決めたこと → 期待する結果 → やらないこと → 背景 → 計画の本文）に並び、前の 5 つが見え、後ろの畳んだ節が閉じている", async ({
  page,
}) => {
  const open = [
    "detail-what",
    "detail-why",
    "detail-decide",
    "plan-tasks",
    "detail-cost",
  ];
  const folded = [
    "detail-ai-decisions",
    "stages-detail",
    "detail-non-goals",
    "detail-background",
    "plan-body",
  ];
  const seen = new Set<string>();
  for (const id of ["C-35", "C-40", "C-3"]) {
    await page.goto(detail(id));
    await expect(page.getByTestId("detail-title")).toBeVisible();
    const present: string[] = [];
    const tops: number[] = [];
    for (const t of [...open, ...folded]) {
      const el = page.getByTestId(t);
      if ((await el.count()) === 0) continue;
      present.push(t);
      seen.add(t);
      tops.push((await el.first().boundingBox())?.y ?? Number.NaN);
    }
    expect(tops, `${id} の上から下への並び: ${present.join(" → ")}`).toEqual(
      [...tops].sort((a, b) => a - b),
    );
    for (const t of present.filter((x) => folded.includes(x)))
      await expect(page.getByTestId(t).first(), `${id} ${t}`).toHaveJSProperty(
        "open",
        false,
      );
  }
  // 畳んだ 5 つの節が、どれかの場面で実際に出て順序の検査に入っている
  expect([...seen].sort()).toEqual(
    expect.arrayContaining(["detail-ai-decisions", "plan-body"]),
  );
  console.log("順序を検査した節:", [...seen].join(","));
});
