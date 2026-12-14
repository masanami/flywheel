import { expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// 設定の画面（表示と、3 欄の編集）を、偽のデータ（mock モード）で確かめる。値は架空のもの。

test("設定: リポジトリと役割・費用の上限・自動でサイクルを始めるかが出て、変更は対話の欄へ誘導される", async ({
  page,
}) => {
  await page.goto("/");
  await page
    .getByRole("navigation", { name: "画面" })
    .getByRole("link", { name: "設定" })
    .click();
  await expect(page).toHaveURL(/#\/a\/alpha\/settings$/);
  await expect(page.getByRole("heading", { name: "設定" })).toBeVisible();
  const repos = page.getByTestId("settings-repos");
  await expect(repos.getByRole("row")).toHaveCount(3);
  await expect(repos.getByRole("row").nth(0)).toContainText("改修する");
  await expect(repos.getByRole("row").nth(2)).toContainText(
    "Issue を取り込むだけ",
  );
  await expect(page.getByTestId("settings-cost")).toContainText("100 USD");
  await expect(page.getByTestId("settings-auto-cycle")).toContainText(
    "始めない",
  );
  await expect(page.getByTestId("settings-guide")).toContainText(
    "ほかの設定は右の対話の欄で伝えてください。",
  );
  // 編集のボタンは費用の上限・自動サイクル・自走のモードの 3 つだけで、開くまで入力欄は無い
  const screen = page.getByTestId("settings-screen");
  await expect(screen.getByRole("button", { name: "編集" })).toHaveCount(3);
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

test("#1578: 設定の画面に、あなた待ちに同時に並べる提案の数の上限が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/settings");
  await expect(page.getByTestId("settings-proposal-limit")).toContainText(
    "同時に 3 件まで",
  );
});

test("設定: 保存すると値が変わり、0 の上限は断られ、別の経路で先に変わっていれば読み直しを促す", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/settings");
  const budgets = page.getByTestId("settings-block-budgets");
  const input = page.getByLabel("サイクル 1 回の上限（USD）");

  await budgets.getByRole("button", { name: "編集" }).click();
  await input.fill("0");
  await budgets.getByRole("button", { name: "保存" }).click();
  await expect(page.getByTestId("settings-error")).toContainText(
    "0 より大きい数",
  );

  await input.fill("250");
  await budgets.getByRole("button", { name: "保存" }).click();
  await expect(page.getByTestId("settings-notice")).toContainText(
    "保存しました",
  );
  await expect(page.getByTestId("settings-cost")).toContainText("250 USD");

  const auto = page.getByTestId("settings-block-auto");
  await auto.getByRole("button", { name: "編集" }).click();
  await auto.getByRole("combobox").selectOption("on");
  await page.evaluate(() =>
    (
      window as unknown as { __mockTouchSettings: (name: string) => void }
    ).__mockTouchSettings("alpha"),
  );
  await auto.getByRole("button", { name: "保存" }).click();
  await expect(page.getByTestId("settings-error")).toContainText("読み直して");
  await auto.getByRole("button", { name: "読み直す" }).click();
  await expect(page.getByTestId("settings-auto-cycle")).toContainText(
    "始めない",
  );
});

test("設定: 宣言の無いエージェントは、既定の値に「既定」の印が付く", async ({
  page,
}) => {
  await page.goto("/#/a/beta/settings");
  await expect(page.getByTestId("settings-cost")).toContainText("300 USD");
  await expect(
    page.getByTestId("settings-cost").getByTestId("settings-default").first(),
  ).toHaveText("既定");
  await expect(page.getByTestId("settings-auto-cycle")).toContainText("始める");
});

test("#1736: 幅 360px で、設定の画面はページ全体が横にスクロールせず、表は語の途中で折らずに枠の中で横にスクロールする", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/settings");
  await expect(page.getByTestId("settings-sizes")).toBeVisible();
  await expectNoPageOverflow(page);
  // 偽のデータの値は短く 360px に収まるので、折り返せない長い値を足して、表が画面の幅を超える場合を作る
  for (const id of ["settings-repos", "settings-cost", "settings-sizes"]) {
    const table = page.getByTestId(id);
    await table
      .locator("td")
      .first()
      .evaluate((td) => td.append(` ${"x".repeat(120)}`));
    const frame = await table.evaluate((el) => {
      const p = el.parentElement as Element;
      return {
        overflowX: getComputedStyle(p).overflowX,
        scroll: p.scrollWidth,
        client: p.clientWidth,
      };
    });
    expect(frame.overflowX, id).toBe("auto");
    expect(frame.scroll, id).toBeGreaterThan(frame.client);
  }
  await expectNoPageOverflow(page);
});
