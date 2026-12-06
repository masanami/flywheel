import { expect, test } from "@playwright/test";

// 目標と優先度の画面（表示だけ）を、偽のデータ（mock モード）で確かめる。値は架空のもの。

test("目標と優先度: 優先度の節の中身が P0〜P4 とも出て、編集の部品は無く、対話の欄へ誘導される", async ({
  page,
}) => {
  await page.goto("/");
  await page
    .getByRole("navigation", { name: "画面" })
    .getByRole("link", { name: "目標と優先度" })
    .click();
  await expect(page).toHaveURL(/#\/a\/alpha\/goals$/);
  await expect(
    page.getByRole("heading", { name: "目標と優先度", level: 2 }),
  ).toBeVisible();
  const prio = page.getByTestId("goals-priorities");
  await expect(prio.getByRole("listitem")).toHaveCount(5);
  await expect(prio.getByRole("listitem").nth(0)).toContainText("P0");
  await expect(prio.getByRole("listitem").nth(4)).toContainText(
    "AI からは進めない",
  );
  await expect(page.getByTestId("goals-guide")).toContainText(
    "当面は右の対話の欄で伝えてください。",
  );
  const screen = page.getByTestId("goals-screen");
  await expect(screen.getByRole("button")).toHaveCount(0);
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

test("目標と優先度: 優先度の節が無いエージェントは、その旨が出て画面は壊れない", async ({
  page,
}) => {
  await page.goto("/#/a/beta/goals");
  await expect(page.getByTestId("goals-no-section")).toContainText(
    "優先度の節",
  );
  await expect(page.getByTestId("goals-guide")).toBeVisible();
});
