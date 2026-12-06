import { expect, test } from "@playwright/test";

// 設定の画面（表示だけ）を、偽のデータ（mock モード）で確かめる。値は架空のもの。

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
    "当面は右の対話の欄で伝えてください。",
  );
  // 編集のボタン・フォームは無い
  const screen = page.getByTestId("settings-screen");
  await expect(screen.getByRole("button")).toHaveCount(0);
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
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
