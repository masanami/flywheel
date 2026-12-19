import { expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// フローの画面（一覧・系統樹）を、偽のデータ（mock モード。web/src/mock/flows.ts）で確かめる。値は架空のもの。

const nav = (page: import("@playwright/test").Page) =>
  page.getByRole("navigation", { name: "画面" });

test("フロー: 上の帯の「目標と優先度」と「設定」の間に「フロー」があり、押すと #/a/alpha/flows が開く。タブは 一覧・詳細・実績・ベンチマーク の順で一覧を選んでいる", async ({
  page,
}) => {
  await page.goto("/");
  // 「あなた待ち」には件数の印が付く
  await expect(nav(page).getByRole("link")).toHaveText([
    /^あなた待ち\d*$/,
    "仕事の状態",
    "目標と優先度",
    "フロー",
    "設定",
    /^任せた判断\d*$/,
  ]);
  await nav(page).getByRole("link", { name: "フロー" }).click();
  await expect(page).toHaveURL(/#\/a\/alpha\/flows$/);
  await expect(
    page.getByRole("heading", { name: "フロー", level: 2 }),
  ).toBeVisible();
  await expect(page.getByTestId("flows-lead")).toHaveText(
    "タスクを実装するフローを選び、直し、結果を見比べます。",
  );
  const tabs = page.getByRole("tab");
  await expect(tabs).toHaveText(["一覧", "詳細", "実績", "ベンチマーク"]);
  await expect(tabs.nth(0)).toHaveAttribute("aria-selected", "true");
  await expect(page.getByTestId("flow-group-custom")).toBeVisible();
  await expectNoPageOverflow(page);
});

test("フロー: 「実績」は実績の表、「ベンチマーク」は題材の組・進み具合・成績、フローを選ばない「詳細」は選ぶよう促す文が出て、どのタブにもドロップダウンは無い", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows");
  const screen = page.getByTestId("flows-screen");
  await expect(screen.locator("select")).toHaveCount(0);
  await page.getByRole("tab", { name: "実績" }).click();
  await expect(page.getByTestId("flow-compare-table")).toBeVisible();
  // 一覧にあるフロー（tom-standard）の行が出て、一覧に無いフロー（ticket・ticket-light）の行は出ない
  const flowsInTable = await page
    .getByTestId("flow-metrics-row")
    .evaluateAll((els) => els.map((e) => e.getAttribute("data-flow")));
  expect(flowsInTable.length).toBeGreaterThan(1);
  expect(new Set(flowsInTable)).toEqual(new Set(["tom-standard"]));
  await expect(screen.locator("select")).toHaveCount(0);
  await page.getByRole("tab", { name: "ベンチマーク" }).click();
  await expect(page.getByTestId("flow-bench")).toBeVisible();
  await page.getByRole("tab", { name: "詳細" }).click();
  await expect(page.getByTestId("flow-detail-empty")).toContainText(
    "一覧か系統樹から",
  );
  await expect(screen.locator("select")).toHaveCount(0);
  await expect(screen.getByRole("combobox")).toHaveCount(0);
});

test("フロー: 一覧は カスタム・デフォルト・畳んだ「そのほかのフロー」に分かれ、デフォルトには主の AI に合う実装のシステムのフローだけが並ぶ", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows");
  const rows = (group: string) =>
    page.getByTestId(`flow-group-${group}`).getByTestId("flow-row");
  await expect(rows("custom")).toHaveCount(6);
  await expect(rows("default")).toHaveCount(2);
  const others = page.getByTestId("flow-group-others");
  await expect(others).not.toHaveAttribute("open", "");
  await expect(others.getByTestId("flow-row").first()).toBeHidden();
  await others.getByText("そのほかのフロー").click();
  await expect(others.getByTestId("flow-row")).toHaveCount(3);
  await expect(others.getByTestId("flow-row").first()).toBeVisible();
  // 主の AI が codex の beta では、同じ材料でも並びが変わる
  await page.goto("/#/a/beta/flows");
  await expect(
    page.getByTestId("flow-group-default").getByTestId("flow-row"),
  ).toHaveCount(1);
  await expect(page.getByTestId("flow-group-default")).toContainText(
    "標準（Codex）",
  );
});

test("フロー: 札・バージョン・派生元（内部の名前つき・記録なし・見つからない）・使われ方・定義の検査・注記が出て、「開く」ボタンは無い", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows");
  const custom = page.getByTestId("flow-group-custom");
  const row = (name: string) =>
    page.locator(`[data-testid="flow-row"][data-flow="${name}"]`);
  await expect(custom.getByText("システム")).toHaveCount(0);
  const def = page.getByTestId("flow-group-default");
  await expect(def.getByText("システム", { exact: true })).toHaveCount(3); // 札 2 つと見出しの横の文の札
  await expect(def.getByTestId("flow-version").first()).toHaveText("v0.2.0");
  await expect(page.getByTestId("flow-default-note")).toHaveText(
    "システム は書き換えられません。複製して直します。",
  );
  // 派生元
  await expect(row("tom-standard").getByTestId("flow-derived")).toContainText(
    "重い",
  );
  await expect(row("tom-standard").getByTestId("flow-derived")).toContainText(
    "impl-heavy",
  );
  await expect(row("tom-standard").getByTestId("flow-derived-hash")).toHaveText(
    "a1b2c3d4",
  );
  await expect(row("tom-draft").getByTestId("flow-derived")).toContainText(
    "派生元は複製の後に変わっています",
  );
  await expect(row("hand-made").getByTestId("flow-derived")).toHaveText("—");
  const orphan = row("orphan").getByTestId("flow-derived");
  await expect(orphan).toContainText("gone-flow");
  await expect(orphan).toContainText(
    "見つかりません（消されたか、名前が変わりました）",
  );
  await expect(orphan.getByRole("link")).toHaveCount(0);
  // 使われ方
  await expect(row("impl-heavy").getByTestId("flow-usage")).toHaveText(
    "使用中 重い",
  );
  await expect(row("tom-standard").getByTestId("flow-usage")).toHaveText(
    "計画で選べる",
  );
  await expect(row("tom-draft").getByTestId("flow-usage")).toHaveText(
    "使えない",
  );
  await expect(row("hand-made").getByTestId("flow-usage")).toHaveText("—");
  // 検査
  await expect(row("tom-draft").getByTestId("flow-check")).toHaveText(
    "誤り 2 件",
  );
  await expect(row("tom-standard").getByTestId("flow-check")).toHaveText(
    "通過",
  );
  // 注記・「開く」ボタン無し・「操作」の欄は場所だけ
  await expect(page.getByTestId("flow-list-note")).toContainText(
    "タスクがどのフローで動くかは、計画が大きさで選びます。走っている実行は、始めたときの定義で最後まで動きます。",
  );
  await expect(page.getByTestId("flow-pin-note")).toContainText(
    "プロンプトごと固定したいときは複製を使います。",
  );
  await expect(page.getByRole("button", { name: /開く/ })).toHaveCount(0);
  // 「複製」は複製できる行にだけ出る（壊れた定義の行には出ない）
  await expect(
    page
      .locator('[data-testid="flow-row"][data-flow="broken-syntax"]')
      .getByTestId("flow-copy"),
  ).toHaveCount(0);
  await expect(page.getByTestId("flow-copy").first()).toBeVisible();
  await expect(
    page.getByRole("columnheader", { name: "操作" }).first(),
  ).toBeVisible();
  await expectNoPageOverflow(page);
});

test("フロー: 行の名前・派生元の表示名を押すと、そのフローの「詳細」のタブが開き、URL を開き直しても同じ", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows");
  await page
    .locator('[data-testid="flow-row"][data-flow="tom-standard-2"]')
    .getByTestId("flow-name")
    .click();
  await expect(page).toHaveURL(/#\/a\/alpha\/flows\/tom-standard-2$/);
  await expect(page.getByRole("tab", { name: "詳細" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(page.getByTestId("flow-detail-name")).toHaveText(
    "Tom 用の標準 のコピー",
  );
  await page.reload();
  await expect(page.getByTestId("flow-detail")).toHaveAttribute(
    "data-flow",
    "tom-standard-2",
  );
  // 一覧へ戻り、派生元の表示名を押す
  await page.getByRole("tab", { name: "一覧" }).click();
  await page
    .locator('[data-testid="flow-row"][data-flow="tom-standard-2"]')
    .getByTestId("flow-derived")
    .getByRole("link")
    .click();
  await expect(page).toHaveURL(/#\/a\/alpha\/flows\/tom-standard$/);
  await expect(page.getByTestId("flow-detail-name")).toHaveText("Tom 用の標準");
});

test("フロー: 「一覧 / 系統樹」の切り替えは既定が一覧で、系統樹には線・凡例・差の一言・誤りの件数が出て、ノードを押すと詳細が開く", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows");
  const sw = page.getByTestId("flow-view-switch");
  await expect(sw.getByRole("button", { name: "一覧" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await sw.getByRole("button", { name: "系統樹" }).click();
  const tree = page.getByTestId("flow-tree");
  await expect(tree).toBeVisible();
  await expect(page.getByTestId("flow-legend")).toContainText("システム");
  await expect(page.getByTestId("flow-legend")).toContainText(
    "カスタム（alpha）",
  );
  const item = (name: string) =>
    page.locator(`[data-testid="flow-tree-item"][data-flow="${name}"]`);
  // 線: impl-heavy → tom-standard → (tom-standard-2, tom-draft)。入れ子の中のノードが、線でつながった派生
  await expect(item("impl-heavy")).toHaveAttribute("data-line", "false");
  await expect(
    item("impl-heavy").locator(
      '[data-testid="flow-tree-item"][data-flow="tom-standard"]',
    ),
  ).toHaveAttribute("data-line", "true");
  await expect(
    item("tom-standard").locator('[data-testid="flow-tree-item"]'),
  ).toHaveCount(2);
  // 線の無いノード
  await expect(item("hand-made")).toHaveAttribute("data-line", "false");
  await expect(item("orphan")).toHaveAttribute("data-line", "false");
  const node = (name: string) =>
    item(name).getByTestId("flow-tree-node").first();
  await expect(node("tom-standard").getByTestId("flow-tree-diff")).toHaveText(
    "派生元との差: 外した: ci-wait",
  );
  await expect(node("tom-draft").getByTestId("flow-tree-errors")).toHaveText(
    "誤り 2 件",
  );
  await expect(node("orphan").getByTestId("flow-tree-diff")).toHaveText(
    "派生元を読めません",
  );
  // 短い成績（ベンチマークのデフォルトの組）: 終わった実行・途中・定義を変える前・まだ回していない・用途が違う
  await expect(page.getByTestId("flow-legend-bench")).toHaveText(
    "数値はベンチマーク（デフォルトの組）の成績です。",
  );
  const bench = (name: string) => node(name).getByTestId("flow-tree-bench");
  await expect(bench("impl-heavy")).toHaveText("通過 8 / 10・52 分・11.4 USD");
  await expect(bench("impl")).toHaveText("通過 3 / 5・52 分・11.4 USD（途中）");
  await expect(bench("tom-standard")).toHaveText(
    "通過 6 / 10・52 分・11.4 USD 定義を変える前",
  );
  await expect(bench("hand-made")).toHaveText(
    "ベンチマークはまだ回していません",
  );
  await expect(
    node("merge-to-default").getByTestId("flow-tree-bench"),
  ).toHaveCount(0);
  await expect(tree).not.toContainText(/有意|検定|差があるとは言えない/);
  // 線が描かれている（ノードの左に横線の疑似要素の枠が入る）
  const line = await item("tom-standard").evaluate(
    (el) => getComputedStyle(el, "::before").borderTopWidth,
  );
  expect(line).not.toBe("0px");
  await expectNoPageOverflow(page);
  await node("tom-draft").click();
  await expect(page).toHaveURL(/#\/a\/alpha\/flows\/tom-draft$/);
  await expect(page.getByTestId("flow-detail")).toHaveAttribute(
    "data-flow",
    "tom-draft",
  );
});

test("フロー: デフォルトのフローの「複製」を 2 回押すと、カスタムの欄に「のコピー」「のコピー 2」が派生元つきで並び、系統樹で元と線でつながる。知らせに「対話の欄で伝える」が出て、押すと下書きが入る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows");
  const custom = page.getByTestId("flow-group-custom");
  const defaultRow = page
    .getByTestId("flow-group-default")
    .locator('[data-testid="flow-row"][data-flow="impl-heavy"]');
  await defaultRow.getByTestId("flow-copy").click();
  const notice = page.getByTestId("flow-copy-notice");
  await expect(page.getByTestId("flow-copy-done")).toContainText(
    "複製しました: 「重い のコピー」（プロンプト 3 本も一緒に）。置き場所: カスタム（alpha）",
  );
  await expect(notice).not.toContainText("flywheel ");
  await expect(notice).not.toContainText("ターミナル");
  // 「対話の欄で伝える」を押すと、対話の欄の入力欄に下書きが入る（送信はしない）
  const input = page
    .getByTestId("chat-panel")
    .getByRole("textbox", { name: "オーケストレーターへの文" });
  const posts: string[] = [];
  page.on("request", (r) => {
    if (r.method() !== "GET") posts.push(r.url());
  });
  await input.fill("書きかけ");
  await notice.getByRole("button", { name: /対話の欄で伝える/ }).click();
  await expect(input).toBeFocused();
  const draft = "「重い のコピー」を計画で選べるようにして";
  await expect(input).toHaveValue(`書きかけ\n${draft}`);
  await notice.getByRole("button", { name: /対話の欄で伝える/ }).click();
  await expect(input).toHaveValue(`書きかけ\n${draft}`);
  expect(posts).toEqual([]);
  await expect(notice.getByTestId("flow-copy-not-selected")).toBeVisible();
  const copied = (name: string) =>
    custom.locator(`[data-testid="flow-row"][data-flow="${name}"]`);
  await expect(copied("impl-heavy-copy")).toBeVisible();
  await defaultRow.getByTestId("flow-copy").click();
  await expect(page.getByTestId("flow-copy-done")).toContainText(
    "「重い のコピー 2」",
  );
  await expect(copied("impl-heavy-copy-2")).toBeVisible();
  // 派生元は元の表示名と内部の名前つき
  for (const name of ["impl-heavy-copy", "impl-heavy-copy-2"]) {
    const derived = copied(name).getByTestId("flow-derived");
    await expect(derived).toContainText("重い");
    await expect(derived).toContainText("impl-heavy");
  }
  // 系統樹で元と線でつながる
  await page
    .getByTestId("flow-view-switch")
    .getByRole("button", { name: "系統樹" })
    .click();
  const item = (name: string) =>
    page.locator(`[data-testid="flow-tree-item"][data-flow="${name}"]`);
  for (const name of ["impl-heavy-copy", "impl-heavy-copy-2"]) {
    await expect(
      item("impl-heavy").locator(
        `[data-testid="flow-tree-item"][data-flow="${name}"]`,
      ),
    ).toHaveAttribute("data-line", "true");
  }
  // 知らせの表示名を押すと詳細が開き、頭にも同じ案内が出る
  await page.getByTestId("flow-copy-link").click();
  await expect(page).toHaveURL(/#\/a\/alpha\/flows\/impl-heavy-copy-2$/);
  const guide = page.getByTestId("flow-detail-guide");
  await expect(
    guide.getByRole("button", { name: /対話の欄で伝える/ }),
  ).toBeVisible();
  await expect(guide).not.toContainText("flywheel ");
  await expectNoPageOverflow(page);
});

test("フロー: 一覧に「ベンチマーク（デフォルトの組）」の列があり、定義の検査と操作の間で、系統樹と同じ短い成績か「—」を出す", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows");
  for (const group of ["custom", "default", "others"]) {
    const box = page.getByTestId(`flow-group-${group}`);
    if (group === "others") await box.locator("summary").click();
    await expect(box.locator("th")).toContainText([
      "名前",
      /^(派生元|バージョン)$/,
      "使われ方",
      "定義の検査",
      "ベンチマーク（デフォルトの組）",
      "操作",
    ]);
  }
  const cell = (name: string) =>
    page
      .locator(`[data-testid="flow-row"][data-flow="${name}"]`)
      .getByTestId("flow-bench");
  await expect(cell("impl-heavy")).toHaveText("通過 8 / 10・52 分・11.4 USD");
  await expect(cell("impl")).toHaveText("通過 3 / 5・52 分・11.4 USD（途中）");
  await expect(cell("tom-standard")).toHaveText(
    "通過 6 / 10・52 分・11.4 USD 定義を変える前",
  );
  await expect(cell("hand-made")).toHaveText("—");
  await expectNoPageOverflow(page);
});

test("フロー: 「ベンチマーク」のタブは、頭の文と 3 つの節・進み具合（終わった実行は出さない）・版ごとの成績の表と注記・題材ごとを出す", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows?tab=bench");
  const bench = page.getByTestId("flow-bench");
  await expect(bench.getByTestId("bench-lead-1")).toHaveText(
    "同じ題材を、選んだフローで回して成績を出します。フローを選ぶ目安にします。",
  );
  await expect(bench.getByTestId("bench-lead-2")).toHaveText(
    "実装とレビューの往復までを回し、PR は出しません。",
  );
  await expect(bench.getByRole("heading", { level: 3 })).toHaveText([
    "実行する",
    "進み具合",
    "成績",
  ]);
  await expect(bench.getByTestId("bench-run-set")).toHaveCount(2);
  await expect(bench.getByTestId("bench-run-set").first()).toContainText(
    "デフォルト",
  );
  await expect(
    bench.getByTestId("bench-run-set").first().getByRole("radio"),
  ).toBeChecked();
  await expect(bench.getByTestId("bench-run-item")).toHaveCount(3);
  await expect(bench.getByTestId("bench-run-item").first()).toContainText(
    "BM-3・デフォルト",
  );
  await expect(
    bench.getByTestId("bench-run-item").filter({ hasText: "BM-2" }),
  ).toHaveCount(0);
  await expect(bench.getByTestId("bench-table")).toHaveCount(2);
  await expect(bench.getByTestId("bench-note-range")).toBeVisible();
  const known = bench.locator(
    '[data-testid="bench-row"][data-flow="impl-heavy"] a',
  );
  await expect(known).toHaveAttribute(
    "href",
    "#/a/alpha/flows/impl-heavy?sub=bench",
  );
  await expect(
    bench.locator('[data-testid="bench-row"][data-flow="old-flow"] a'),
  ).toHaveCount(0);
  await bench.getByTestId("bench-cases-toggle").first().click();
  await expect(bench.getByTestId("bench-case").first()).toBeVisible();
  await known.click();
  await expect(page.getByTestId("flow-subpanel")).toHaveAttribute(
    "data-tab",
    "bench",
  );
  await page.goBack();
  await bench.getByRole("radio", { name: /フル/ }).last().check();
  await expect(bench.getByTestId("bench-results-none")).toHaveText(
    "この組の成績は、まだありません。",
  );
  await expectNoPageOverflow(page);
});

test("フロー: 計画で選べないカスタムのフローの詳細に「対話の欄で伝える」が出て、押すと下書きが入る。選べるフローには出ない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard-2");
  const guide = page.getByTestId("flow-detail-guide");
  await expect(guide).not.toContainText("flywheel ");
  const input = page
    .getByTestId("chat-panel")
    .getByRole("textbox", { name: "オーケストレーターへの文" });
  await guide.getByRole("button", { name: /対話の欄で伝える/ }).click();
  await expect(input).toBeFocused();
  await expect(input).toHaveValue(
    "「Tom 用の標準 のコピー」を計画で選べるようにして",
  );
  await page.goto("/#/a/alpha/flows/tom-standard");
  await expect(page.getByTestId("flow-detail-head")).toBeVisible();
  await expect(page.getByTestId("flow-detail-guide")).toHaveCount(0);
});
