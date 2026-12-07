import { type Page, expect, test } from "@playwright/test";

// 古い URL の移行表（docs/features/screen-cleanup/url-migration.md）を、偽のデータ（mock モード）で確かめる（#1582）。

const title = (page: Page, name: RegExp) =>
  expect(page.getByRole("heading", { level: 2, name })).toBeVisible();

const SCREENS: [string, string, RegExp][] = [
  ["now", "waiting", /^あなた待ち/],
  ["challenges", "work", /^仕事の状態$/],
  ["cycle", "other", /^その他$/],
  ["followups", "other", /^その他$/],
];
for (const [from, to, name] of SCREENS) {
  test(`#1582: #/a/alpha/${from} は ${to} へ移る`, async ({ page }) => {
    await page.goto(`/#/a/alpha/${from}`);
    await title(page, name);
    await expect(page).toHaveURL(new RegExp(`#/a/alpha/${to}$`));
  });
}

const DETAILS: [string, string][] = [
  ["C-3", "approve-plan"],
  ["C-7", "approve-completion"],
  ["C-28", "history"],
];
for (const [id, view] of DETAILS) {
  test(`#1582: 課題の ${view} は、その課題の詳細へ移る`, async ({ page }) => {
    await page.goto(`/#/a/alpha/challenges/${id}/${view}`);
    await expect(page.getByTestId("challenge-detail")).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`#/a/alpha/challenges/${id}$`));
  });
}

test("#1582: フォローアップの ?status= を保って「その他」の節を開く", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/followups?status=done");
  await expect(page).toHaveURL(/#\/a\/alpha\/other\?status=done$/);
  await expect(page.getByRole("button", { name: /^済み（/ })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await expect(page.getByTestId("followup-row")).toHaveCount(2);
});

test("#1582: フォローアップの ?challenge= を保って、その課題で絞る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/followups?challenge=C-28&status=open");
  await expect(page).toHaveURL(
    /#\/a\/alpha\/other\?challenge=C-28&status=open$/,
  );
  await expect(page.getByTestId("followup-filter")).toBeInViewport();
});

test("#1582: 古い URL から移った後の「戻る」は、移る前の画面へ戻る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/goals");
  await title(page, /^目標と優先度/);
  await page.evaluate(() => {
    window.location.hash = "#/a/alpha/now";
  });
  await expect(page).toHaveURL(/#\/a\/alpha\/waiting$/);
  await page.goBack();
  await expect(page).toHaveURL(/#\/a\/alpha\/goals$/);
});

test("#1582: 表に無い古い URL は「見つかりません」と、あなた待ちへの行き先を出す", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/board");
  await expect(page.getByText("見つかりません。")).toBeVisible();
  await page.getByRole("link", { name: "「あなた待ち」へ" }).click();
  await expect(page).toHaveURL(/#\/a\/alpha\/waiting$/);
});

test("#1582: #/all はそのまま開き、名前から「あなた待ち」へ移る", async ({
  page,
}) => {
  await page.goto("/#/all");
  await expect(
    page.getByRole("heading", { name: "すべてのエージェント" }),
  ).toBeVisible();
  await page
    .getByTestId("all-agents")
    .getByRole("link", { name: "alpha" })
    .click();
  await expect(page).toHaveURL(/#\/a\/alpha\/waiting$/);
});

const REMOVED = [
  "old/now",
  "old/challenges",
  "old/cycle",
  "old/challenges/C-3/approve-plan",
  "old/challenges/C-7/approve-completion",
];
for (const path of REMOVED) {
  test(`#1583: 消した古い画面の #/a/alpha/${path} は「見つかりません」になる`, async ({
    page,
  }) => {
    await page.goto(`/#/a/alpha/${path}`);
    await expect(page.getByText("見つかりません。")).toBeVisible();
  });
}
