import { type Page, expect, test } from "@playwright/test";

// フローの詳細での編集（プロンプトと上限）を、偽のデータ（mock モード。web/src/mock/flows.ts）で確かめる。
// 偽の API の保存はブラウザの中だけに持つので、「開き直しても残る」は、ページを読み直さず、一覧へ戻って開き直して確かめる。

const node = (page: Page, id: string) =>
  page.locator(`[data-testid="flow-node"][data-step="${id}"]`);

test("編集: 複製したフローのプロンプトと上限を直して保存すると、コミットの先頭 7 文字が出て、開き直しても残る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard-2");
  await expect(page.getByTestId("flow-save")).toHaveCount(0);
  await page.getByTestId("flow-edit-toggle").click();
  await node(page, "implement").click();
  const panel = page.getByTestId("flow-step");
  await expect(panel).toHaveAttribute("data-step", "implement");
  await panel.getByTestId("flow-step-budget-input").fill("12");
  await panel.getByTestId("flow-step-timeout-input").fill("90m");
  await panel
    .getByTestId("flow-step-prompt-input")
    .fill("# 実装\n\n直した文。\n");
  await expect(node(page, "implement")).toHaveAttribute("data-dirty", "true");
  await expect(page.getByTestId("flow-step-dirty")).toBeVisible();
  await page.getByTestId("flow-save").click();
  const changes = page.getByTestId("flow-save-changes");
  await expect(changes).toContainText("implement.budget_usd");
  await expect(changes).toContainText("implement.timeout");
  await expect(changes).toContainText("implement.prompt");
  await expect(page.getByTestId("flow-save-effect")).toContainText(
    "この後に始める委譲から効く。走っている実行は始めたときの定義のまま",
  );
  await page.getByTestId("flow-save-confirm-ok").click();
  await expect(page.getByTestId("flow-save-commit")).toContainText("abc1def");
  await expect(node(page, "implement")).toHaveAttribute("data-dirty", "false");
  // 一覧へ戻って開き直す
  await page.getByTestId("flow-detail-back").click();
  await expect(page.getByTestId("flow-group-custom")).toBeVisible();
  await page.goto("/#/a/alpha/flows/tom-standard-2");
  await node(page, "implement").click();
  const again = page.getByTestId("flow-step");
  await expect(again.getByTestId("flow-step-budget")).toHaveText("$12");
  await expect(again.getByTestId("flow-step-timeout")).toHaveText("90m");
  await expect(again.getByTestId("flow-step-prompt-text")).toContainText(
    "直した文。",
  );
});

test("編集: 検査の誤りが保存の欄にファイルと行つきで出て、手元の直しは残る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard-2");
  await page.getByTestId("flow-edit-toggle").click();
  await node(page, "design").click();
  const input = page.getByTestId("flow-step-prompt-input");
  await input.fill("   ");
  await page.getByTestId("flow-save").click();
  await page.getByTestId("flow-save-confirm-ok").click();
  const problem = page.getByTestId("flow-save-problem").first();
  await expect(problem).toContainText(
    "flows/tom-standard-2/prompts/design.md:1",
  );
  await expect(problem).toContainText("プロンプトが空です");
  await expect(input).toHaveValue("   ");
  await expect(page.getByTestId("flow-save-commit")).toHaveCount(0);
});

test("編集: システムのフローには編集の切り替えも保存も出ず、「複製して直す」で複製した先が同じステップを選んだまま編集の状態で開く", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard");
  // カスタムの複製元は、いま見ているフロー自体がフォルダーの形で編集できる
  await expect(page.getByTestId("flow-edit-toggle")).toBeVisible();
  await page.goto("/#/a/alpha/flows/ticket-light");
  await expect(page.getByTestId("flow-edit-toggle")).toHaveCount(0);
  await expect(page.getByTestId("flow-save")).toHaveCount(0);
  await node(page, "implement").click();
  await page.getByTestId("flow-copy-to-edit").click();
  await expect(page).toHaveURL(/#\/a\/alpha\/flows\/ticket-light-copy/);
  await expect(page.getByTestId("flow-detail-name")).toContainText("のコピー");
  await expect(page.getByTestId("flow-step")).toHaveAttribute(
    "data-step",
    "implement",
  );
  await expect(page.getByTestId("flow-step-prompt-input")).toBeVisible();
  await expect(page.getByTestId("flow-save")).toBeVisible();
});

test("編集: 1 ファイルの定義には、直せない旨の文と「複製して直す」が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/hand-made");
  await expect(page.getByTestId("flow-edit-toggle")).toHaveCount(0);
  await expect(page.getByTestId("flow-detail-single-file")).toContainText(
    "共有のプロンプトを使うため、画面では直せません",
  );
  await expect(page.getByTestId("flow-copy-to-edit")).toBeVisible();
});

test("編集: 直しがあるまま別のフローへ移ろうとすると確かめ、捨てないを選ぶと移らない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/flows/tom-standard-2");
  await page.getByTestId("flow-edit-toggle").click();
  await node(page, "design").click();
  await page.getByTestId("flow-step-budget-input").fill("9");
  let asked = 0;
  page.once("dialog", (d) => {
    asked += 1;
    void d.dismiss();
  });
  await page.getByTestId("flow-detail-derived").getByRole("link").click();
  await expect.poll(() => asked).toBe(1);
  await expect(page).toHaveURL(/#\/a\/alpha\/flows\/tom-standard-2$/);
  await expect(page.getByTestId("flow-step-budget-input")).toHaveValue("9");
});
