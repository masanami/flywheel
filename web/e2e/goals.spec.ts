import { expect, test } from "@playwright/test";

// 目標と優先度の画面（表示だけ）を、偽のデータ（mock モード）で確かめる。値は架空のもの。

test("目標と優先度: 優先度の節の中身が P0〜P4 とも出て、各行に編集のボタンがあり、入力の部品は無い", async ({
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
  await expect(screen.getByRole("button")).toHaveCount(5);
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

const draftOf = (p: string) => `${p} の説明を次のように直して: `;

test("目標と優先度: 「編集」で対話の欄が開いて書き出しが入り、未送信文の保持・重複防止・別エージェントへの非混入・自動送信なし", async ({
  page,
}) => {
  const posts: string[] = [];
  page.on("request", (r) => {
    if (r.method() !== "GET") posts.push(`${r.method()} ${r.url()}`);
  });
  await page.goto("/#/a/alpha/goals");
  const prio = page.getByTestId("goals-priorities");
  await expect(prio.getByRole("button", { name: /を編集$/ })).toHaveCount(5);
  // ポジションのファイルに無い行の編集は出ない
  await expect(prio.getByRole("button", { name: "P5 を編集" })).toHaveCount(0);

  const panel = page.getByTestId("chat-panel");
  const input = panel.getByRole("textbox", {
    name: "オーケストレーターへの文",
  });
  // たたんだ欄は編集で開く
  await panel.getByRole("button", { name: "対話の欄をたたむ" }).click();
  await prio.getByRole("button", { name: "P3 を編集" }).click();
  await expect(input).toBeFocused();
  await expect(input).toHaveValue(draftOf("P3"));

  // 同じ行の連続操作は重ねない。別の行は末尾へ追記する
  await prio.getByRole("button", { name: "P3 を編集" }).click();
  await expect(input).toHaveValue(draftOf("P3"));
  await input.pressSequentially("続き");
  await prio.getByRole("button", { name: "P0 を編集" }).click();
  await expect(input).toHaveValue(`${draftOf("P3")}続き\n${draftOf("P0")}`);

  // 別のエージェントの欄へは混ざらない
  await page.goto("/#/a/beta/goals");
  await expect(page.getByTestId("goals-no-section")).toBeVisible();
  await expect(input).toHaveValue("");
  await page.goto("/#/a/alpha/goals");
  await expect(input).toHaveValue(`${draftOf("P3")}続き\n${draftOf("P0")}`);
  expect(posts).toEqual([]);
});
