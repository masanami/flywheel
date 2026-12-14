import { type Page, expect, test } from "@playwright/test";
import ticketDetail from "../src/mock/fixtures/flow-detail-impl-heavy.json" with {
  type: "json",
};
import { expectNoPageOverflow } from "./overflow.ts";

// フローの詳細（頭・小さなタブ・グラフ・ステップの中身・外せない線・検査の結果）を、偽のデータ（mock モード。
// web/src/mock/flows.ts・flowDetails.ts）で確かめる。値は架空のもの。標準のフローだけは、実物の組み込みの定義から作った JSON
// （web/src/mock/fixtures/flow-detail-impl-heavy.json。ステップが 30 を超える）で、名前はそこから取る。

const real = ticketDetail as unknown as {
  flow: { name: string; display_name: string };
  steps: Array<{
    id: string;
    kind: string;
    locked: boolean;
    condition: string | null;
    quality_gate: boolean;
  }>;
};
const REAL = real.flow.name;
const node = (page: Page, id: string) =>
  page.locator(`[data-testid="flow-node"][data-step="${id}"]`);

test("詳細: URL を開き直すと同じフローの詳細が開き、頭に「← 一覧へ戻る」・表示名・札・派生元が出て、保存のボタンは無い", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard-2");
  await expect(page.getByTestId("flow-detail")).toHaveAttribute(
    "data-flow",
    "tom-standard-2",
  );
  await expect(page.getByTestId("flow-detail-name")).toHaveText(
    "Tom 用の標準 のコピー",
  );
  await page.reload();
  await expect(page.getByTestId("flow-detail-name")).toHaveText(
    "Tom 用の標準 のコピー",
  );
  const derived = page.getByTestId("flow-detail-derived");
  await expect(derived).toContainText("Tom 用の標準");
  await expect(derived).toContainText("tom-standard");
  await expect(page.getByTestId("flow-detail-readonly")).toHaveCount(0);
  await expect(page.getByRole("button", { name: /保存/ })).toHaveCount(0);
  // 派生元を押すと、その詳細（ハッシュと「派生元は複製の後に変わっています」は派生元の頭ではなく、複製の頭に出る）
  await derived.getByRole("link").click();
  await expect(page).toHaveURL(/#\/a\/alpha\/flows\/tom-standard$/);
  await expect(page.getByTestId("flow-detail-derived")).toContainText("重い");
  await expect(page.getByTestId("flow-derived-hash")).toHaveText("a1b2c3d4");
  // 戻る
  await page.getByTestId("flow-detail-back").click();
  await expect(page).toHaveURL(/#\/a\/alpha\/flows$/);
  await expect(page.getByTestId("flow-group-custom")).toBeVisible();
});

test("詳細: システムのフローの頭は、システムの札・使われ方・版と、書き換えられない旨を出す。派生元が見つからないフローは内部の名前と理由だけでリンクにしない", async ({
  page,
}) => {
  await page.goto(`/#/a/alpha/flows/${REAL}`);
  await expect(page.getByTestId("flow-detail-name")).toHaveText(
    real.flow.display_name,
  );
  await expect(page.getByTestId("flow-detail-badges")).toContainText(
    "システム",
  );
  await expect(page.getByTestId("flow-detail-badges")).toContainText("使用中");
  await expect(page.getByTestId("flow-detail-readonly")).toHaveText(
    "システムのフローは書き換えられません。複製して直します。",
  );
  await expect(page.getByTestId("flow-detail-version")).toBeVisible();
  await page.goto("/#/a/alpha/flows/orphan");
  const derived = page.getByTestId("flow-detail-derived");
  await expect(derived).toContainText("gone-flow");
  await expect(derived).toContainText(
    "見つかりません（消されたか、名前が変わりました）",
  );
  await expect(derived.getByRole("link")).toHaveCount(0);
});

test("詳細: 小さなタブは「定義 / 実績 / ベンチマーク」で既定は定義、実績は実績の表、ベンチマークはそのフローの成績（無ければ回していない旨）を出す", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard");
  const tabs = page.locator('[role="tab"][id^="flow-subtab-"]');
  await expect(tabs).toHaveText(["定義", "実績", "ベンチマーク"]);
  await expect(tabs.nth(0)).toHaveAttribute("aria-selected", "true");
  await expect(page.getByTestId("flow-graph")).toBeVisible();
  await tabs.nth(1).click();
  await expect(page.getByTestId("flow-stats-none")).toHaveCount(0);
  await expect(page.getByTestId("flow-graph")).toHaveCount(0);
  await tabs.nth(2).click();
  await expect(page.getByTestId("flow-detail-bench-none")).toContainText(
    "このフローのベンチマークは、まだ回していません。",
  );
});

test("詳細: 小さなタブ「ベンチマーク」は、そのフローの成績の行だけを組と版ごとに出し、タブの表と同じ値で、回せないフローにはその旨を出す", async ({
  page,
}) => {
  await page.goto(`/#/a/alpha/flows/${REAL}?sub=bench`);
  const root = page.getByTestId("flow-detail-bench");
  await expect(root).toBeVisible();
  await expect(root.getByTestId("bench-table").first()).toHaveAttribute(
    "data-set",
    "default",
  );
  const flows = await root
    .getByTestId("bench-row")
    .evaluateAll((els) => els.map((e) => e.getAttribute("data-flow")));
  expect(flows.length).toBeGreaterThan(0);
  expect(new Set(flows)).toEqual(new Set([REAL]));
  await expect(root.getByTestId("bench-flow")).toHaveCount(0);
  const detailPassed = await root.getByTestId("bench-passed").allTextContents();
  const detailCost = await root.getByTestId("bench-cost").allTextContents();
  await page.goto("/#/a/alpha/flows?tab=bench");
  const tab = page.getByTestId("flow-bench");
  const mine = tab.locator(`[data-testid="bench-row"][data-flow="${REAL}"]`);
  await expect(mine.first()).toBeVisible();
  expect(await mine.getByTestId("bench-passed").allTextContents()).toEqual(
    detailPassed,
  );
  expect(await mine.getByTestId("bench-cost").allTextContents()).toEqual(
    detailCost,
  );
  await page.goto("/#/a/alpha/flows/merge-to-default?sub=bench");
  await expect(page.getByTestId("flow-detail-bench-not-runnable")).toHaveText(
    "このフローは、ベンチマークで回せません（タスクを実装するフローだけを回せます）。",
  );
  await expect(page.getByText("ほかのフローと比べる")).toHaveCount(0);
});

test("詳細: グラフにすべてのステップがノードで出て、区分・ひし形・「最大 N 回」・上限が尽きたときの矢印・凡例があり、編集の操作は無い", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard");
  await expect(page.getByTestId("flow-graph")).toBeVisible();
  await expect(page.getByTestId("flow-node")).toHaveCount(9);
  await expect(node(page, "design")).toHaveAttribute("data-category", "llm");
  await expect(node(page, "implement")).toHaveAttribute("data-category", "llm");
  await expect(node(page, "prepare")).toHaveAttribute(
    "data-category",
    "machine",
  );
  await expect(node(page, "publish")).toHaveAttribute(
    "data-category",
    "machine",
  );
  await expect(node(page, "review")).toHaveAttribute("data-category", "human");
  const legend = page.getByTestId("flow-graph-legend");
  await expect(legend).toContainText("エージェントに頼む");
  await expect(legend).toContainText("機械が行う");
  await expect(legend).toContainText("人を待つ");
  await expect(legend).toContainText("条件つき");
  // 分岐はひし形
  await expect(page.getByTestId("flow-node-diamond")).toHaveCount(1);
  await expect(
    node(page, "route").getByTestId("flow-node-diamond"),
  ).toHaveCount(1);
  // 戻りの「最大 N 回」と、上限が尽きたときの矢印
  const loop = page.locator('[data-testid="flow-edge"][data-limit="rework"]');
  await expect(loop).toHaveAttribute("data-from", "quality");
  await expect(loop).toHaveAttribute("data-to", "implement");
  await expect(loop.getByTestId("flow-edge-label")).toHaveText("最大 3 回");
  await expect(
    page.locator('[data-testid="flow-edge"][data-kind="exhausted"]'),
  ).toHaveCount(1);
  // 編集の操作は無く、並びは対話で頼む旨が出る
  await expect(page.getByTestId("flow-graph-note")).toHaveText(
    "並びを変えるときは、対話で頼みます。",
  );
  const def = page.getByTestId("flow-def");
  await expect(
    def.getByRole("button", { name: /外す|足す|追加|削除|並べ替/ }),
  ).toHaveCount(0);
  await expect(def.locator("input, select, textarea")).toHaveCount(0);
  await expectNoPageOverflow(page);
});

test("詳細: ステップを押すと右に中身（種類・プロンプトの全文と出どころ・サブエージェント・上限・通過条件・行き先）が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard");
  await expect(page.getByTestId("flow-step-hint")).toBeVisible();
  await node(page, "design").click();
  const panel = page.getByTestId("flow-step");
  await expect(panel).toHaveAttribute("data-step", "design");
  await expect(panel.getByTestId("flow-step-kind")).toContainText(
    "エージェントに頼む（llm）",
  );
  await expect(panel.getByTestId("flow-step-prompt-text")).toContainText(
    "設計を書いて返してください。",
  );
  await expect(panel.getByTestId("flow-step-prompt-origin")).toHaveText(
    "出どころ: 複製",
  );
  const subs = panel.getByTestId("flow-step-subagents");
  await expect(subs).toContainText("システム（プラグイン）");
  await expect(subs.getByTestId("flow-subagent-copy")).toHaveText(
    "控えは実行に使われません",
  );
  await expect(subs).not.toContainText("出どころ: 複製");
  await expect(panel.getByTestId("flow-step-budget")).toHaveText("$3");
  await expect(panel.getByTestId("flow-step-timeout")).toHaveText("20m0s");
  await expect(panel.getByTestId("flow-budget-note")).toContainText(
    "予算は課題と委譲先の宣言の上限で止まります",
  );
  await expect(panel.getByTestId("flow-step-routes")).toContainText(
    "ok → implement",
  );
  await node(page, "quality").click();
  await expect(page.getByTestId("flow-step-loops")).toContainText(
    "rework 3 回",
  );
  await expect(page.getByTestId("flow-step-routes")).toContainText(
    "fail → implement（戻り・最大 3 回）",
  );
  await expect(page.getByTestId("flow-step-stops")).toContainText(
    "undeclared → 失敗: quality_gate_undeclared",
  );
  await expect(page.getByTestId("flow-step-budget")).toHaveText("—");
});

test("詳細: 条件つきのステップに札と条件の文が出る（標準のフローの e2e は「e2e-route（$steps.analyze.e2e_target）が yes のとき」）", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard");
  await expect(node(page, "design")).toHaveAttribute(
    "data-conditional",
    "true",
  );
  await expect(
    node(page, "design").getByTestId("flow-node-caption"),
  ).toContainText("条件つき");
  await node(page, "design").click();
  await expect(page.getByTestId("flow-step-cond-badge")).toHaveText("条件つき");
  await expect(page.getByTestId("flow-step-cond")).toHaveText(
    "route（$steps.prepare.size）が big のとき",
  );
  await expect(node(page, "implement")).toHaveAttribute(
    "data-conditional",
    "false",
  );
  // 実物の標準の定義
  await page.goto(`/#/a/alpha/flows/${REAL}`);
  const cond = real.steps.find((s) => s.condition?.endsWith("yes のとき"));
  expect(cond).toBeTruthy();
  await node(page, cond?.id ?? "").click();
  await expect(page.getByTestId("flow-step-cond")).toHaveText(
    cond?.condition ?? "",
  );
  await expect(page.getByTestId("flow-step-cond")).toContainText(
    "が yes のとき",
  );
});

test("詳細: 外せない線の錠と札は PR・レビュー待ち・マージのステップだけに出て、品質ゲートの command と allow_pr_merge の llm には出ない。説明は右の欄にいつも出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard");
  for (const id of ["publish", "review", "merge"]) {
    await expect(node(page, id)).toHaveAttribute("data-locked", "true");
    await expect(node(page, id).getByTestId("flow-node-caption")).toContainText(
      "🔒",
    );
    await expect(node(page, id).getByTestId("flow-node-caption")).toContainText(
      "外せない線",
    );
  }
  for (const id of ["quality", "respond", "implement", "prepare", "route"]) {
    await expect(node(page, id)).toHaveAttribute("data-locked", "false");
    await expect(node(page, id).getByText(/外せない線|🔒/)).toHaveCount(0);
  }
  await node(page, "publish").click();
  await expect(page.getByTestId("flow-step-locked-badge")).toContainText(
    "外せない線",
  );
  await expect(page.getByTestId("flow-step-locked")).toHaveText(
    "中身はシステムのもので差し替えられません。",
  );
  await node(page, "quality").click();
  await expect(page.getByTestId("flow-step-locked-badge")).toHaveCount(0);
  const explain = page.getByTestId("flow-locked-explain");
  await expect(explain).toContainText(
    "PR・レビュー待ち・マージの中身はシステムのもので、差し替えられません。",
  );
  await expect(explain).toContainText(
    "既定ブランチへ入るのは、完了と反映の承認の後だけです。",
  );
  await expect(explain).toContainText(
    "予算は、課題と委譲先の宣言の上限で止まります。",
  );
  // 実物の標準の定義でも、API が返した外せない線と一致する
  await page.goto(`/#/a/alpha/flows/${REAL}`);
  await expect(
    page.locator('[data-testid="flow-node"][data-locked="true"]'),
  ).toHaveCount(real.steps.filter((s) => s.locked).length);
  // 品質ゲートのステップ（impl-heavy は手元の品質ゲートをプラグインに頼らない repo-quality-gate で回すので、印が無ければ id で引く）
  const gate =
    real.steps.find((s) => s.quality_gate) ??
    real.steps.find((s) => s.id === "quality");
  expect(gate).toBeTruthy();
  await expect(node(page, gate?.id ?? "")).toHaveAttribute(
    "data-locked",
    "false",
  );
});

test("詳細: 検査の結果は、通過なら通過、落ちたら誤りをファイルと行つき（行なしはファイルだけ）で並べ、「直すまで使われません」を添え、構文として読める定義はグラフも出す。「用意した入れる道は、人の承認の後だけ」はいつも出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard");
  const ok = page.getByTestId("flow-check-result");
  await expect(ok).toContainText("通過");
  await expect(ok.getByTestId("flow-check-unusable")).toHaveCount(0);
  await expect(ok.getByTestId("flow-check-route")).toContainText(
    "用意した入れる道は、人の承認の後だけ",
  );
  await page.goto("/#/a/alpha/flows/tom-draft");
  const bad = page.getByTestId("flow-check-result");
  await expect(bad).toContainText("誤り 2 件");
  await expect(bad.getByTestId("flow-check-where")).toHaveText([
    "flows/tom-draft/flow.yaml:12",
    "flows/tom-draft/flow.yaml",
  ]);
  await expect(bad.getByTestId("flow-check-unusable")).toHaveText(
    "直すまで使われません。",
  );
  await expect(bad.getByTestId("flow-check-route")).toBeVisible();
  await expect(page.getByTestId("flow-graph")).toBeVisible();
});

test("詳細: 構文として読めない定義は、グラフもステップの中身も出さず、検査の結果だけを出す", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/broken-syntax");
  const bad = page.getByTestId("flow-check-result");
  await expect(bad).toContainText("誤り 1 件");
  await expect(bad.getByTestId("flow-check-where")).toHaveText([
    "flows/broken-syntax.yaml",
  ]);
  await expect(bad.getByTestId("flow-check-unusable")).toBeVisible();
  await expect(bad.getByTestId("flow-check-route")).toBeVisible();
  await expect(page.getByTestId("flow-graph")).toHaveCount(0);
  await expect(page.getByTestId("flow-step-hint")).toHaveCount(0);
  await expect(page.getByTestId("flow-locked-explain")).toHaveCount(0);
});

test("詳細: ステップが 30 を超える実物の標準の定義でも、全ステップが畳まれずに出て、グラフの欄を縦に送ってたどれ、どのステップも押して中身を出せる", async ({
  page,
}) => {
  expect(real.steps.length).toBeGreaterThan(30);
  await page.goto(`/#/a/alpha/flows/${REAL}`);
  await expect(page.getByTestId("flow-node")).toHaveCount(real.steps.length);
  // 欄に収まらないので、欄の中で縦に送る（ページ全体は伸びない）
  const graph = page.getByTestId("flow-graph");
  const m = await graph.evaluate((el) => ({
    scroll: el.scrollHeight,
    client: el.clientHeight,
    overflowY: getComputedStyle(el).overflowY,
  }));
  expect(m.scroll).toBeGreaterThan(m.client);
  expect(["auto", "scroll"]).toContain(m.overflowY);
  await expectNoPageOverflow(page);
  // 最後に宣言されたステップまで、欄を送ればたどりつける。どのステップも押せて、中身が右に出る
  for (const s of real.steps) {
    const n = node(page, s.id);
    await n.scrollIntoViewIfNeeded();
    await n.click();
    await expect(page.getByTestId("flow-step")).toHaveAttribute(
      "data-step",
      s.id,
    );
    await expect(page.getByTestId("flow-step-kind")).toContainText(
      `（${s.kind}）`,
    );
  }
  // 区分ごとの数が、定義の種類と合う
  const count = (cat: string) =>
    page.locator(`[data-testid="flow-node"][data-category="${cat}"]`);
  await expect(count("llm")).toHaveCount(
    real.steps.filter((s) => s.kind === "llm").length,
  );
  await expect(count("human")).toHaveCount(
    real.steps.filter((s) => s.kind === "gate").length,
  );
  await expect(page.getByTestId("flow-node-diamond")).toHaveCount(
    real.steps.filter((s) => s.kind === "select").length,
  );
});

test("詳細: 一覧に無い名前の URL は、見つからない旨と戻る道を出す", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/no-such-flow");
  await expect(page.getByTestId("flow-detail-missing")).toBeVisible();
  await expect(page.getByTestId("flow-detail-back")).toBeVisible();
});
