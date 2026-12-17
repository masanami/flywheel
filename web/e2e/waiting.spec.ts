import { type Page, expect, test } from "@playwright/test";
import type { ApiClient } from "../src/api/client.ts";
import { openWaitingRow as openRow } from "./waitingIds";

const url = "/?mock=waiting#/a/alpha/waiting";
// 並びは待ち始めた時刻の新しい順（種類でまとめない）。種の時刻: 問い 30 分前（いちばん新しい問い）、
// 提案・完了確認・操作・分類・スロット 2 時間前（同時刻は元の順）、計画の承認 30 時間前、時刻の無い食い違い・予算は最後。
const kinds = [
  "answer",
  "plan_approval",
  "completion_approval",
  "operation",
  "triage",
  "slot",
  "plan_approval",
  "discrepancy",
  "budget",
];
// 行は並びでなく課題の ID で指す。
const byId = (page: Page, id: string) =>
  page.locator(`[data-testid=waiting-rows] > li[data-challenge-id="${id}"]`);

test.beforeEach(async ({ page }) => {
  await page.clock.install({ time: new Date("2026-10-12T09:00:00Z") });
  await page.clock.setFixedTime(new Date("2026-10-12T09:00:00Z"));
});

test("#1551: 新しい順の並び、件数、複数の問いの経過時間と全行の行き先", async ({
  page,
}) => {
  await page.goto(url);
  const list = page.getByTestId("waiting-rows");
  const rows = list.locator(":scope > li");
  await expect(rows).toHaveCount(9);
  expect(
    await rows.evaluateAll((els) =>
      els.map((el) => el.getAttribute("data-kind")),
    ),
  ).toEqual(kinds);
  await expect(rows.locator(".waiting-kind")).toHaveText([
    "問い",
    "提案",
    "完了確認",
    "その他",
    "その他",
    "その他",
    "計画の承認",
    "その他",
    "その他",
  ]);
  await expect(
    page.getByRole("heading", { name: "あなた待ち 9 件" }),
  ).toBeVisible();
  const rail = page.getByRole("navigation", { name: "エージェント" });
  await expect(
    rail.getByRole("link", { name: /alpha/ }).getByTestId("waiting-count"),
  ).toHaveText("9");
  const answer = byId(page, "C-28");
  // 題名はリンクにしない（#1770）。行き先は開いた中のリンク（問いのリンクと「詳細」）。
  await expect(rows.getByRole("link")).toHaveCount(0);
  await answer.locator(".waiting-head").click();
  await expect(answer.getByTestId("question-waited")).toHaveText([
    "2 時間待ち",
    "30 分待ち",
  ]);
  await expect(answer).not.toContainText("beta の問い");
  await answer.locator(".waiting-head").click();
  const destinations = [
    ["C-7", "/challenges/C-7"],
    ["C-28", "/challenges/C-28/tasks/T-44"],
    ["C-3", "/challenges/C-3"],
    ["C-112", "/challenges/C-112"],
    ["C-101", "/challenges/C-101"],
    ["C-102", "/challenges/C-102"],
    ["C-103", "/challenges/C-103"],
    ["C-104", "/challenges/C-104"],
  ] as const;
  for (const [id, dest] of destinations) {
    const target = byId(page, id);
    await openRow(target);
    await target.getByRole("link").first().click();
    await expect(page).toHaveURL(new RegExp(`#/a/alpha${dest}$`));
    await page.goBack();
    await expect(rows).toHaveCount(9);
  }
  await openRow(answer);
  await answer.getByRole("link").nth(1).click();
  await expect(page).toHaveURL(/#\/a\/alpha\/challenges\/C-28$/);
  await page.goBack();
  await expect(rows).toHaveCount(9);
  const slotRow = list.locator(":scope > li[data-kind=slot]");
  await openRow(slotRow);
  await expect(slotRow).toContainText("S-1");
  await expect(slotRow).toContainText("example/repo");
  const panel = page.getByTestId("chat-panel");
  await panel.getByRole("button", { name: "たたむ" }).click();
  await slotRow.getByRole("button", { name: "対話の欄で伝える" }).click();
  const input = panel.getByRole("textbox", {
    name: "オーケストレーターへの文",
  });
  await expect(input).toBeFocused();
  await expect(input).toHaveValue(
    /の作業場所の片付けについて伝えます。\n内容: $/,
  );
  await expect(panel.getByRole("heading", { name: /alpha/ })).toBeVisible();
  await expect(rows).toHaveCount(9);
  // 読み直して、全部の行が閉じた形で数える
  await page.reload();
  await expect(rows).toHaveCount(9);
  const screen = page.getByTestId("waiting-screen");
  await expect(screen.locator("form, input, textarea, select")).toHaveCount(0);
  // 閉じた行のボタンは、行そのもの（見出し）の 9 つだけ（開くまで承認・採用・相談のボタンは無い）。
  await expect(
    screen.locator(".waiting-head[aria-expanded=false]"),
  ).toHaveCount(9);
  await expect(screen.getByRole("button")).toHaveCount(9);
  await expect(
    screen.getByRole("button", { name: /^(承認|採用)$/ }),
  ).toHaveCount(0);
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
  for (const row of await rows.locator(":scope > li").all()) await openRow(row);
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
  expect(
    await rows
      .locator(":scope > li")
      .evaluateAll((els) =>
        els.map((el) => el.getAttribute("data-challenge-id")),
      ),
  ).toEqual(["C-7", "C-4", "C-111", "C-28"]);
});

test("#1551: 幅360pxで横にはみ出さない", async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto(url);
  await expect(
    page.getByTestId("waiting-rows").locator(":scope > li"),
  ).toHaveCount(9);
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
  await expect(railCount).toHaveText("9");
  await byId(page, "C-3").locator(".waiting-head").click();
  await byId(page, "C-3").getByRole("link", { name: "詳細" }).click();
  await page.getByTestId("detail-plan-panel-toggle").click();
  await page.getByTestId("plan-panel-approve").click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "の計画を承認しました。",
  );
  await page.goBack();
  await page.clock.fastForward(60_000);
  await expect(railCount).toHaveText("8");
  await expect(
    page.getByRole("heading", { name: "あなた待ち 8 件" }),
  ).toBeVisible();
  await expect(
    page.getByTestId("waiting-rows").locator(":scope > li"),
  ).toHaveCount(8);
});

// 開発時の mock モードでは読み口がブラウザ内にある。試験の中だけでその読み口の
// 応答を差し替え、60 秒の再取得を通して実際の画面を確かめる（本番コードは変えない）。
test("#1551: 再取得で問いが読めなくても課題は残り、判断待ちの取得失敗と0件を区別する", async ({
  page,
}) => {
  await page.goto(url);
  const heading = page.locator("#screen-title");
  const rail = page
    .getByRole("navigation", { name: "エージェント" })
    .getByRole("link", { name: /alpha/ });
  const answer = page
    .getByTestId("waiting-rows")
    .locator('[data-kind="answer"]');
  await expect(heading).toHaveText("あなた待ち 9 件");
  await openRow(answer);
  await expect(answer.getByTestId("question-waited")).toHaveText([
    "2 時間待ち",
    "30 分待ち",
  ]);

  const { questions, needsHuman } = await page.evaluate(async () => {
    const path = "/src/api/client.ts";
    const { api } = (await import(path)) as { api: ApiClient };
    const questions = await api.questions();
    const needsHuman = await api.needsHuman();
    api.questions = async () => {
      throw new Error("questions unavailable");
    };
    return { questions, needsHuman };
  });
  await page.clock.fastForward(60_000);
  // 問いが読めない間は、開いた中に課題の詳細へのリンクだけが残る
  await expect(answer.getByRole("link")).toHaveCount(1);
  await expect(answer.getByRole("link", { name: "詳細" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-28",
  );
  await expect(answer).not.toContainText("書き出し先の表を作り直しますか。");
  await expect(answer.getByTestId("question-waited")).toHaveCount(0);
  await expect(heading).toHaveText("あなた待ち 9 件");
  await expect(rail.getByTestId("waiting-count")).toHaveText("9");

  // 別の問いが立って取得が回復したら、その問いだけが表示される。
  await page.evaluate(
    async (response) => {
      const path = "/src/api/client.ts";
      const { api } = (await import(path)) as { api: ApiClient };
      api.questions = async () => response;
    },
    {
      ...questions,
      questions: questions.questions
        .filter((q) => q.workspace === "alpha" && q.challenge_id === "C-28")
        .slice(0, 1)
        .map((q) => ({ ...q, question: "新しい問い", task_id: null })),
    },
  );
  await page.clock.fastForward(60_000);
  await expect(answer.getByRole("link")).toHaveText(["詳細"]);
  await expect(answer.locator(".waiting-question-body")).toHaveText(
    "新しい問い",
  );
  await expect(answer.getByTestId("question-waited")).toHaveCount(1);
  await expect(rail.getByTestId("waiting-count")).toHaveText("9");

  await page.evaluate(async () => {
    const path = "/src/api/client.ts";
    const { api } = (await import(path)) as { api: ApiClient };
    api.needsHuman = async () => {
      throw new Error("needs-human unavailable");
    };
  });
  await page.clock.fastForward(60_000);
  await expect(page.getByTestId("waiting-screen")).toContainText(
    "判断待ちを読めませんでした。",
  );
  await expect(heading).toHaveText("あなた待ち");
  await expect(rail).toContainText("待ちを読めません");
  await expect(rail.getByTestId("waiting-count")).toHaveCount(0);

  await page.evaluate(
    async (response) => {
      const path = "/src/api/client.ts";
      const { api } = (await import(path)) as { api: ApiClient };
      api.needsHuman = async () => response;
    },
    {
      ...needsHuman,
      workspaces: needsHuman.workspaces.map((w) =>
        w.name === "alpha"
          ? {
              ...w,
              needs_human: {
                challenges: [],
                operations: [],
                discrepancies: [],
                budget_exhausted: [],
                halted_cycles: [],
                stuck: [],
                triage: [],
                slots: [],
              },
            }
          : w,
      ),
    },
  );
  await page.clock.fastForward(60_000);
  await expect(heading).toHaveText("あなた待ち 0 件");
  await expect(page.getByTestId("waiting-screen")).toContainText(
    "あなたを待っているものはありません。",
  );
  await expect(rail).not.toContainText("待ちを読めません");
  await expect(rail.getByTestId("waiting-count")).toHaveCount(0);
});

test("#1551: 同種のAPI順と集計単位を保ち、判断待ちとAIが対応中の重複を除く", async ({
  page,
}) => {
  await page.goto(url);
  const rows = page.getByTestId("waiting-rows");
  await expect(rows.locator(":scope > li")).toHaveCount(9);
  // status は元の種のまま、横断の needs-human の取得時差と複数要素を再現する。
  await page.evaluate(async () => {
    const path = "/src/api/client.ts";
    const { api } = (await import(path)) as { api: ApiClient };
    const response = await api.needsHuman();
    const alpha = response.workspaces.find((w) => w.name === "alpha");
    if (!alpha) throw new Error("alpha の種がありません");
    const nh = alpha.needs_human;
    const plan = nh.challenges.find(
      (c) => c.status === "awaiting_plan_approval",
    );
    const operation = nh.operations.find((o) => o.approvable);
    const discrepancy = nh.discrepancies.find(
      (d) => !d.cycle_only && !d.notification_only,
    );
    const [budget] = nh.budget_exhausted;
    const [triage] = nh.triage;
    const [slot] = nh.slots;
    const [parent] = (await api.status("alpha")).parent_agent.challenges;
    if (
      !plan ||
      !operation ||
      !discrepancy ||
      !budget ||
      !triage ||
      !slot ||
      !parent
    )
      throw new Error("あなた待ちの種が不足しています");
    nh.challenges.unshift(
      { ...plan, id: "C-109", title: "先に返った計画" },
      parent,
    );
    nh.operations.unshift({
      ...operation,
      id: "O-999",
      summary: "先に返った操作",
    });
    nh.discrepancies.push({ ...discrepancy, kinds: ["out_of_policy"] });
    nh.budget_exhausted.push({ ...budget, task_id: "T-99" });
    nh.triage.unshift({ ...triage, run_id: "R-999", reason: "先に返った分類" });
    nh.slots.unshift({ ...slot, slot_id: "S-99" });
    api.needsHuman = async () => response;
  });
  await page.clock.fastForward(60_000);
  await expect(rows.locator(":scope > li")).toHaveCount(15);
  await expect(page.locator("#screen-title")).toHaveText("あなた待ち 15 件");
  await expect(
    page
      .getByRole("navigation", { name: "エージェント" })
      .getByRole("link", { name: /alpha/ })
      .getByTestId("waiting-count"),
  ).toHaveText("15");
  await expect(
    rows.locator('[data-kind="plan_approval"] .waiting-title'),
  ).toHaveText([
    // 新しい順（提案は 2 時間前）。同じ時刻の 2 件は API が返した順
    "取り込んだ Issue の計画",
    "先に返った計画",
    "通知メールの再送制御",
  ]);
  await expect(
    rows.locator('[data-kind="operation"] .waiting-title'),
  ).toHaveText(["先に返った操作", "変更を通知する"]);
  await expect(rows.locator('[data-kind="discrepancy"]')).toHaveCount(1);
  await expect(rows.locator('[data-kind="budget"]')).toHaveCount(2);
  const triage = rows.locator('[data-kind="triage"]');
  await expect(triage).toHaveCount(2);
  await openRow(triage.first());
  await expect(triage.first()).toContainText("先に返った分類");
  const slots = rows.locator('[data-kind="slot"]');
  await expect(slots).toHaveCount(2);
  await expect(slots.first()).toContainText("S-99");
  await expect(slots.last()).toContainText("S-1");
  await expect(rows.locator('[data-kind="answer"]')).toHaveCount(2);
  const parentRow = rows
    .locator(":scope > li")
    .filter({ hasText: "親が調べている課題" });
  await openRow(parentRow);
  await expect(parentRow.getByRole("link", { name: "詳細" })).toHaveAttribute(
    "href",
    "#/a/alpha/challenges/C-106",
  );
  const ai = page.getByRole("region", { name: /AI が対応中/ });
  await expect(ai.getByRole("link")).toHaveCount(1);
  await expect(ai.getByRole("link")).toHaveText("スーパーバイザー確認中の課題");
});

test("#1557: 提案の行を開くと「採用」が出て、押すと承認と同じ操作が記録され、行が消える。計画の承認の行は「承認」", async ({
  page,
}) => {
  await page.goto(url);
  const rows = page.getByTestId("waiting-rows").locator(":scope > li");
  await expect(rows).toHaveCount(9);
  // 計画の承認の行: 要旨・費用の上限・決めてほしいことが出て、「承認」だけが押せる
  await byId(page, "C-3").locator(".waiting-head").click();
  const plan = byId(page, "C-3").getByTestId("plan-panel");
  await expect(plan.getByRole("button", { name: "承認" })).toBeVisible();
  await expect(plan.getByRole("button", { name: "採用" })).toHaveCount(0);
  await expect(plan).toContainText("費用の上限");
  // 承認の本文がある計画は、本文が先頭に出る
  await expect(plan.locator(":scope > *").first()).toHaveAttribute(
    "data-testid",
    "plan-panel-brief",
  );
  await expect(plan.getByTestId("plan-panel-brief")).toContainText(
    "同じ通知が重ならない",
  );
  // 提案の行: 同じ操作を「採用」で出す
  await byId(page, "C-112").locator(".waiting-head").click();
  const proposal = byId(page, "C-112").getByTestId("plan-panel");
  await expect(proposal.getByRole("button", { name: "承認" })).toHaveCount(0);
  // 承認の本文が無い計画は、これまでの表示（要旨。無ければ計画の本文）が先頭に出る
  await expect(proposal.locator(":scope > *").first()).toHaveAttribute(
    "data-testid",
    "plan-panel-summary",
  );
  await expect(proposal.getByTestId("plan-panel-summary")).toContainText(
    "手順を一つにまとめる",
  );
  await expect(proposal.getByTestId("plan-panel-brief")).toHaveCount(0);
  await proposal.getByRole("button", { name: "採用" }).click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "の提案を採用しました。",
  );
  // 受け付けた行は、✓ を見せてから外す。見せている間も件数は受け付けた分を数えない
  await expect(byId(page, "C-112").getByTestId("decision-accepted")).toHaveText(
    "✓ 採用しました",
  );
  await expect(
    page.getByRole("heading", { name: "あなた待ち 8 件" }),
  ).toBeVisible();
  await page.clock.fastForward(2_000);
  await expect(
    page.getByTestId("waiting-rows").locator(":scope > li"),
  ).toHaveCount(8);
  await expect(
    page.getByRole("heading", { name: "あなた待ち 8 件" }),
  ).toBeVisible();
  const rail = page.getByRole("navigation", { name: "エージェント" });
  await expect(
    rail.getByRole("link", { name: /alpha/ }).getByTestId("waiting-count"),
  ).toHaveText("8");
});

test("#1557: 問いの行を開くと、ボタンで選べる選択肢で答えられ、選べないものはボタンにならず、答えが無ければ「対話の欄で伝える」が出る", async ({
  page,
}) => {
  await page.goto(url);
  const rows = page.getByTestId("waiting-rows").locator(":scope > li");
  await byId(page, "C-28").locator(".waiting-head").click();
  const answer = byId(page, "C-28").getByTestId("now-answer");
  await expect(answer).toBeVisible();
  const buttons = answer.getByTestId("hold-option-button");
  const chat = answer.getByRole("button", { name: "対話の欄で伝える" });
  // 選べない選択肢はボタンにならず（ボタンの数は選択肢の数以下）、ボタンで選べる選択肢が無い問いには対話の欄へのつなぎが出る
  const optionCount = await answer
    .getByTestId("hold-options")
    .locator("li")
    .count();
  const conversation = await answer
    .getByTestId("hold-option-conversation")
    .count();
  expect((await buttons.count()) + conversation).toBe(optionCount);
  if ((await buttons.count()) === 0) await expect(chat.first()).toBeVisible();
});

const STAMP_KEY = "flywheel.lastOpened.alpha";
const NOW = new Date("2026-10-12T09:00:00Z").getTime();
const seed =
  (hoursAgo: number) => async (page: import("@playwright/test").Page) =>
    page.addInitScript(
      ([key, at]) => {
        if (!localStorage.getItem(key))
          localStorage.setItem(key, JSON.stringify({ at, keys: [] }));
      },
      [STAMP_KEY, NOW - hoursAgo * 3600_000] as const,
    );

test("#1559: 1 時間以上空くと挨拶と要約が出て、× で閉じると読み直しても出ない", async ({
  page,
}) => {
  await seed(7)(page);
  await page.goto(url);
  const g = page.getByTestId("waiting-greeting");
  await expect(g).toContainText("7 時間ぶり");
  await expect(g).toContainText("あなた待ちが 9 件増えました");
  await expect(g).toContainText("main マージ");
  await g.getByRole("button", { name: "閉じる" }).click();
  await expect(g).toHaveCount(0);
  await page.reload();
  await expect(page.getByTestId("waiting-rows")).toBeVisible();
  await expect(page.getByTestId("waiting-greeting")).toHaveCount(0);
});

test("#1559: 1 時間未満なら見出しも要約も出ない", async ({ page }) => {
  await seed(0.5)(page);
  await page.goto(url);
  await expect(page.getByTestId("waiting-rows")).toBeVisible();
  await expect(page.getByTestId("waiting-greeting")).toHaveCount(0);
});

test("#1559: ブラウザの保存が使えなくても画面は壊れず、見出しは出ない", async ({
  page,
}) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, "localStorage", {
      get() {
        throw new Error("denied");
      },
    });
  });
  await page.goto(url);
  await expect(page.getByTestId("waiting-rows")).toBeVisible();
  await expect(page.getByTestId("waiting-greeting")).toHaveCount(0);
});

test("#1574: 計画の承認の行の「却下」と完了確認の行の「差し戻す」は、理由を書くまで押せず、押すと行が消える。提案の行に「却下」は無い", async ({
  page,
}) => {
  await page.goto(url);
  const rows = page.getByTestId("waiting-rows").locator(":scope > li");
  await expect(rows).toHaveCount(9);
  await byId(page, "C-112").locator(".waiting-head").click();
  const proposal = byId(page, "C-112").getByTestId("plan-panel");
  await expect(proposal.getByRole("button", { name: "採用" })).toBeVisible();
  await expect(proposal.getByRole("button", { name: "却下" })).toHaveCount(0);

  await byId(page, "C-3").locator(".waiting-head").click();
  const plan = byId(page, "C-3").getByTestId("plan-panel");
  const reject = plan.getByRole("button", { name: "却下" });
  await expect(reject).toBeDisabled();
  await plan.getByLabel("却下の理由").fill("範囲が広すぎる");
  await reject.click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "の計画を却下しました。",
  );
  await expect(rows).toHaveCount(8);

  const completion = page
    .getByTestId("waiting-rows")
    .locator('[data-kind="completion_approval"]')
    .first();
  await completion.getByTestId("completion-toggle").click();
  const sendBack = completion.getByRole("button", { name: "差し戻す" });
  await expect(sendBack).toBeDisabled();
  await completion.getByLabel("差し戻しの理由").fill("検証が足りない");
  await sendBack.click();
  await expect(page.getByTestId("operation-text").last()).toContainText(
    "完了を差し戻しました。",
  );
  await expect(rows).toHaveCount(7);
});

test("#1574: 課題の詳細の頭からも「差し戻す」ができる", async ({ page }) => {
  await page.goto("/#/a/alpha/challenges/C-7");
  const waiting = page.getByTestId("detail-waiting");
  await waiting.getByLabel("差し戻しの理由").fill("検証が足りない");
  await waiting.getByRole("button", { name: "差し戻す" }).click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "完了を差し戻しました。",
  );
});

test("#1574: 課題の詳細の頭からも計画の「却下」ができる", async ({ page }) => {
  await page.goto("/#/a/alpha/challenges/C-3");
  const waiting = page.getByTestId("detail-waiting");
  await waiting.getByTestId("detail-plan-panel-toggle").click();
  const reject = waiting.getByRole("button", { name: "却下" });
  await expect(reject).toBeDisabled();
  await waiting.getByLabel("却下の理由").fill("範囲が広すぎる");
  await reject.click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "計画を却下しました。",
  );
});

test("#1575: 提案の行の「見送り」は理由なしで押せ、押すと行が消える。計画の承認の行に「見送り」は無い", async ({
  page,
}) => {
  await page.goto(url);
  const rows = page.getByTestId("waiting-rows").locator(":scope > li");
  await expect(rows).toHaveCount(9);
  await byId(page, "C-3").locator(".waiting-head").click();
  const plan = byId(page, "C-3").getByTestId("plan-panel");
  await expect(plan.getByRole("button", { name: "却下" })).toBeVisible();
  await expect(plan.getByRole("button", { name: "見送り" })).toHaveCount(0);

  await byId(page, "C-112").locator(".waiting-head").click();
  const proposal = byId(page, "C-112").getByTestId("plan-panel");
  await expect(proposal.getByRole("button", { name: "採用" })).toBeVisible();
  await proposal.getByRole("button", { name: "見送り" }).click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "「取り込んだ Issue の計画」の提案を見送りました。",
  );
  await expect(rows).toHaveCount(8);
});

test("#1575: 課題の詳細の頭からも、理由を書いて「見送り」ができる", async ({
  page,
}) => {
  await page.goto("/?mock=waiting#/a/alpha/challenges/C-112");
  const waiting = page.getByTestId("detail-waiting");
  await waiting.getByTestId("detail-plan-panel-toggle").click();
  await expect(waiting.getByRole("button", { name: "採用" })).toBeVisible();
  await waiting.getByLabel("見送りの理由（任意）").fill("いまはやらない");
  await waiting.getByRole("button", { name: "見送り" }).click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "を見送りました。",
  );
});

test("#1578: 「提案」の区分は出どころではなく応答の proposal で決まり、改修の提案も提案に出る", async ({
  page,
}) => {
  await page.goto(url);
  const rows = page.getByTestId("waiting-rows");
  await expect(rows.locator(":scope > li")).toHaveCount(9);
  await page.evaluate(async () => {
    const path = "/src/api/client.ts";
    const { api } = (await import(path)) as { api: ApiClient };
    const response = await api.needsHuman();
    const alpha = response.workspaces.find((w) => w.name === "alpha");
    const plan = alpha?.needs_human.challenges.find(
      (c) => c.status === "awaiting_plan_approval" && c.proposal,
    );
    if (!alpha || !plan) throw new Error("提案の種がありません");
    alpha.needs_human.challenges.push(
      {
        ...plan,
        id: "C-120",
        title: "改修の提案の計画",
        source: "improvement",
        proposal: true,
      },
      {
        ...plan,
        id: "C-121",
        title: "対話で頼んで取り込んだ計画",
        source: "issue",
        proposal: undefined,
      },
    );
    api.needsHuman = async () => response;
  });
  await page.clock.fastForward(60_000);
  await expect(rows.locator(":scope > li")).toHaveCount(11);
  const row = (title: string) =>
    rows.locator(":scope > li").filter({ hasText: title });
  await expect(row("改修の提案の計画").locator(".waiting-kind")).toHaveText(
    "提案",
  );
  await expect(
    row("対話で頼んで取り込んだ計画").locator(".waiting-kind"),
  ).toHaveText("計画の承認");
});

// #1770: 行そのもの（見出し）を押すと開閉する（試作 v8 の turn.html）。キーボードでも開閉でき、左端に ▸／▾ が出る。
// 題名は黒の太字、開いた行だけ白地、見出しにかざすと淡い橙、見出しの件数は橙の 13px。ライトとダークで見る。
for (const colorScheme of ["light", "dark"] as const) {
  test(`#1770: あなた待ちの行は見出しを押して開閉し、試作の色と形で出る（${colorScheme}）`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme });
    await page.goto(url);
    const rows = page.getByTestId("waiting-rows").locator(":scope > li");
    await expect(rows).toHaveCount(9);
    const vars = await page.evaluate(() => {
      const probe = document.createElement("div");
      document.body.append(probe);
      const color = (v: string) => {
        probe.style.color = `var(${v})`;
        return getComputedStyle(probe).color;
      };
      const out = {
        fg: color("--board-fg"),
        human: color("--st-human"),
        humanBg: color("--st-human-bg"),
        cardBg: color("--board-card-bg"),
      };
      probe.remove();
      return out;
    });
    const count = page.locator(".waiting-count");
    await expect(count).toHaveCSS("color", vars.human);
    await expect(count).toHaveCSS("font-size", "13px");
    const row = byId(page, "C-101");
    const head = row.locator(".waiting-head");
    const title = head.locator(".waiting-title");
    await expect(title).toHaveCSS("font-weight", "700");
    await expect(title).toHaveCSS("color", vars.fg);
    await expect(row.getByRole("link")).toHaveCount(0);
    // 閉じた行は地を透かし、開閉の印は ▸
    await expect(row).toHaveCSS("background-color", "rgba(0, 0, 0, 0)");
    const mark = () =>
      head.evaluate((el) => getComputedStyle(el, "::before").content);
    expect(await mark()).toBe('"▸"');
    await head.hover();
    await expect(head).toHaveCSS("background-color", vars.humanBg);
    // キーボード（Enter と Space）で開閉できる
    await head.focus();
    await page.keyboard.press("Enter");
    await expect(head).toHaveAttribute("aria-expanded", "true");
    expect(await mark()).toBe('"▾"');
    await expect(row).toHaveCSS("background-color", vars.cardBg);
    await expect(row.getByRole("link", { name: "詳細" })).toHaveAttribute(
      "href",
      "#/a/alpha/challenges/C-101",
    );
    await page.keyboard.press("Space");
    await expect(head).toHaveAttribute("aria-expanded", "false");
    await expect(row.getByRole("link")).toHaveCount(0);
    // 見出しは箱の幅いっぱい（左右の端までかざした色が届く）
    const [rowBox, headBox] = await Promise.all([
      row.boundingBox(),
      head.boundingBox(),
    ]);
    expect(Math.round((headBox?.width ?? 0) + 2)).toBe(
      Math.round(rowBox?.width ?? 0),
    );
  });
}

const betaUrl = "/?mock=waiting#/a/beta/waiting";

test("#1791: 仕様の下書きの問いの行には回答ボタンが出ず、「詳細」で課題の詳細へ移り、詳細で問いごとの中身を読んで答えられる", async ({
  page,
}) => {
  await page.goto(betaUrl);
  const row = page.locator('li.waiting-row[data-challenge-id="C-4"]');
  await openRow(row);
  await expect(row.getByTestId("spec-draft-pointer")).toContainText(
    "問いが 4 件残っています",
  );
  await expect(row.getByTestId("hold-option-button")).toHaveCount(0);
  await expect(
    row.getByRole("button", { name: "対話の欄で伝える" }),
  ).toHaveCount(0);
  // 「詳細」のリンクと二重にならない
  await expect(
    row.getByRole("link", { name: "詳細", exact: true }),
  ).toHaveCount(1);
  await row.getByRole("link", { name: "詳細" }).click();
  await expect(page).toHaveURL(/#\/a\/beta\/challenges\/C-4/);
  const frame = page.locator(".detail-question");
  const questions = frame.getByTestId("spec-questions");
  await expect(questions.getByTestId("plan-question")).toHaveCount(4);
  await expect(questions).toContainText(
    "取り消した予約の枠は、すぐ空きに戻しますか",
  );
  await expect(questions).toContainText(
    "推奨の理由: 取り消しの取り違えを後から直せるようにするため",
  );
  // 選択肢の名前は見出しとボタンに重ならない
  await expect(
    frame.getByRole("button", { name: "推奨のまま進める" }),
  ).toHaveCount(1);
  await expect(frame.getByText("推奨のまま進める")).toHaveCount(1);
  await frame.getByRole("button", { name: "推奨のまま進める" }).click();
  await page.getByTestId("hold-confirm-send").click();
  await expect(page.locator(".detail-question")).toHaveCount(0);
});

test("#1791: 通常の選択肢つきの問いの行では、選択肢の名前がボタンに 1 回だけ出て、行の中で答えられる", async ({
  page,
}) => {
  await page.goto(betaUrl);
  const row = page.locator('li.waiting-row[data-challenge-id="C-7"]');
  await openRow(row);
  await expect(row.getByTestId("spec-draft-pointer")).toHaveCount(0);
  const buttons = row.getByTestId("hold-option-button");
  await expect(buttons).toHaveCount(2);
  await expect(row.getByText("この案で分ける")).toHaveCount(1);
  await buttons.first().click();
  await expect(row.getByTestId("hold-confirm")).toBeVisible();
});

test("375pxで長文をキーボードで開閉し、空行と末尾までリンクなしで読める", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 812 });
  await page.goto(url);
  const row = page.locator('.waiting-row[data-kind="answer"]');
  await expect(row).toBeVisible();
  const body = `背景です。\n\n${"A1".repeat(100)}表示時間は数秒です。`;
  await page.evaluate(async (question) => {
    const path = "/src/api/client.ts";
    const { api } = (await import(path)) as { api: ApiClient };
    const r = await api.questions();
    r.questions = r.questions
      .filter((q) => q.workspace === "alpha" && q.challenge_id === "C-28")
      .slice(0, 1)
      .map((q) => ({ ...q, question, question_title: "お知らせを表示するか" }));
    api.questions = async () => r;
  }, body);
  await page.clock.fastForward(60000);
  const button = row.getByRole("button", { name: /お知らせを表示するか/ });
  await expect(button).toHaveAttribute("aria-expanded", "false");
  await expect(row).not.toContainText("背景です");
  await button.press("Enter");
  await expect(button).toHaveAttribute("aria-expanded", "true");
  const content = row.locator(".waiting-question-body");
  expect((await row.textContent())?.split(body)).toHaveLength(2);
  expect((await row.textContent())?.split("お知らせを表示するか")).toHaveLength(
    2,
  );
  await expect(content).toHaveCSS("white-space", "pre-wrap");
  await expect(content).toBeVisible();
  const layout = await content.evaluate((el) => {
    const text = el.firstChild as Text;
    const start = text.data.indexOf("A1");
    const range = document.createRange();
    range.setStart(text, start);
    range.setEnd(text, start + 200);
    const lines = range.getClientRects().length;
    range.selectNodeContents(el);
    const bounds = el.getBoundingClientRect();
    return {
      lines,
      linked: Boolean(
        el.closest("a,[role=link]") || el.querySelector("a,[role=link]"),
      ),
      fits:
        Array.from(range.getClientRects()).every(
          (r) => r.left >= 0 && r.right <= 375 && r.bottom <= bounds.bottom + 1,
        ) &&
        el.scrollWidth <= el.clientWidth &&
        document.documentElement.scrollWidth <= 375,
    };
  });
  expect(layout.lines).toBeGreaterThan(1);
  expect(layout.linked).toBe(false);
  expect(layout.fits).toBe(true);
  await button.press("Space");
  await expect(button).toHaveAttribute("aria-expanded", "false");
  await expect(content).toHaveCount(0);
});
