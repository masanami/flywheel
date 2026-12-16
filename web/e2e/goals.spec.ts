import { expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// 目標と優先度の画面（表示だけ）を、偽のデータ（mock モード）で確かめる。値は架空のもの。

test("目標と優先度: 優先度の節の中身が P0〜P4 とも出て、各行に編集のボタンがあり、目標のフォームは閉じている", async ({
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
  await expect(page.getByTestId("goals-note")).toContainText(
    "右の対話の欄で伝えて",
  );
  const screen = page.getByTestId("goals-screen");
  // 優先度の 5 行の「編集」・目標の 2 行の「編集」・「目標を足す」
  await expect(screen.getByRole("button")).toHaveCount(8);
  await expect(screen.locator("input, select, textarea")).toHaveCount(0);
});

test("目標と優先度: 優先度の節が無いエージェントは、その旨が出て画面は壊れない", async ({
  page,
}) => {
  await page.goto("/#/a/beta/goals");
  await expect(page.getByTestId("goals-no-section")).toContainText(
    "優先度の節",
  );
  // 説明は「?」の中。閉じている間は本文に出ない。
  await expect(page.getByTestId("goals-note")).toBeHidden();
  await page.getByRole("group").filter({ hasText: "?" }).last().click();
  await expect(page.getByTestId("goals-note")).toBeVisible();
});

test("#2109: 「?」の中身が長くても、幅 360px でページ全体が横にスクロールせず、閉じた間は説明が出ない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/goals");
  const screen = page.getByTestId("goals-screen");
  await expect(screen.getByTestId("goals-item")).toHaveCount(2);
  await expect(screen.getByTestId("goals-effect")).toBeHidden();
  await expect(screen.getByTestId("goals-source")).toBeHidden();
  for (const name of ["優先度の説明", "目標の説明"]) {
    await screen.getByLabel(name).click();
    const body = screen.locator("details[open] .goals-help-body").first();
    await expect(body).toBeVisible();
    const box = await body.boundingBox();
    if (!box) throw new Error("「?」の中身が見つかりません");
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(360);
    expect(
      await page.evaluate(
        () =>
          document.documentElement.scrollWidth -
          document.documentElement.clientWidth,
      ),
    ).toBeLessThanOrEqual(0);
    await screen.getByLabel(name).click();
  }
});

test("目標と優先度: 目標の一覧（期限あり・期限なし）と、案内・例・効く範囲の説明が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/goals");
  const items = page.getByTestId("goals-item");
  await expect(items).toHaveCount(2);
  await expect(items.nth(0)).toContainText("外部の依存を減らす");
  await expect(items.nth(0)).toContainText("2027-03-31");
  await expect(items.nth(1)).toContainText("週次の振り返りを定着させる");
  await expect(items.nth(1)).toContainText("期限なし");
  await expect(page.getByText("古い方針の移行")).toHaveCount(0);
  await expect(page.getByTestId("goals-note")).toContainText(
    "対話の欄で伝えて",
  );
  await expect(page.getByTestId("goals-note")).toContainText("例:");
  await expect(page.getByTestId("goals-effect")).toContainText("並べ順");
  await expect(page.getByTestId("goals-effect")).toContainText("後の版");
  await expect(page.getByTestId("goals-list").getByRole("button")).toHaveCount(
    2,
  );
});

test("目標と優先度: 目標が 0 件のエージェントは、対話の欄で足せる旨が出る", async ({
  page,
}) => {
  await page.goto("/#/a/beta/goals");
  await expect(page.getByTestId("goals-empty")).toContainText("足せます");
  await expect(page.getByTestId("goals-item")).toHaveCount(0);
});

test("目標と優先度: 「目標を足す」で足すと一覧に出る。キャンセルでは何も変わらず、入力が正しくないと理由が出て入力が残る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/goals");
  const items = page.getByTestId("goals-item");
  await expect(items).toHaveCount(2);
  await page.getByTestId("goals-add").click();
  const form = page.getByTestId("goals-form");
  await form.getByLabel("目標").fill("書きかけ");
  await form.getByRole("button", { name: "キャンセル" }).click();
  await expect(form).toHaveCount(0);
  await expect(items).toHaveCount(2);

  await page.getByTestId("goals-add").click();
  await form.getByLabel("目標").fill("依存の整理");
  await form.getByLabel("期限").fill("来月");
  await form.getByRole("button", { name: "保存" }).click();
  await expect(page.getByTestId("goals-form-error")).toContainText("期限は");
  await expect(form.getByLabel("目標")).toHaveValue("依存の整理");
  await form.getByLabel("期限").fill("2027-06-30");
  await form.getByRole("button", { name: "保存" }).click();
  await expect(form).toHaveCount(0);
  await expect(items).toHaveCount(3);
  await expect(items.nth(2)).toContainText("依存の整理");
  await expect(items.nth(2)).toContainText("2027-06-30");
});

test("目標と優先度: 「編集」で文と期限を直して保存でき、「取り下げ」で理由の欄を開き「取り下げる」で一覧から外れる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/goals");
  const items = page.getByTestId("goals-item");
  await items
    .nth(0)
    .getByRole("button", { name: /を編集$/ })
    .click();
  const form = page.getByTestId("goals-form");
  await expect(form.getByLabel("目標")).toHaveValue("外部の依存を減らす");
  await expect(form.getByLabel("期限")).toHaveValue("2027-03-31");
  await form.getByLabel("目標").fill("外部の依存を半分にする");
  await form.getByLabel("期限").fill("");
  await form.getByRole("button", { name: "保存" }).click();
  await expect(form).toHaveCount(0);
  await expect(items.nth(0)).toContainText("外部の依存を半分にする");
  await expect(items.nth(0)).toContainText("期限なし");

  await items
    .nth(1)
    .getByRole("button", { name: /を編集$/ })
    .click();
  await page.getByRole("button", { name: "取り下げ", exact: true }).click();
  // 理由の欄が開くだけで、確定するまで取り下げない
  await expect(page.getByTestId("goals-withdraw")).toBeVisible();
  await expect(items).toHaveCount(2);
  await page
    .getByTestId("goals-withdraw")
    .getByRole("textbox")
    .fill("方針が変わったため");
  await page.getByRole("button", { name: "取り下げる", exact: true }).click();
  await expect(page.getByTestId("goals-form")).toHaveCount(0);
  await expect(items).toHaveCount(1);
  await expect(page.getByText("週次の振り返りを定着させる")).toHaveCount(0);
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

test("#1736: 幅 360px で、目標と優先度の画面はページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/goals");
  await expect(page.getByTestId("goals-priorities")).toBeVisible();
  await expectNoPageOverflow(page);
});
