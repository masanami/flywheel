import { expect, test } from "@playwright/test";

// 区切り S2c の仕上げ（#814）。実際のブラウザで、対話の欄と未のフォローアップ・取り込み対象のチェック以外に入力欄が無いこと（AC-118）と、
// 画面の本文に「ワークスペース」「1 周」の語が出ないこと（AC-443・AC-444）を、偽のデータ（mock モード）の全画面で確かめる。
const SCREENS = [
  "#/all",
  "#/a/alpha/old/now",
  "#/a/alpha/old/challenges",
  "#/a/alpha/other",
  "#/a/alpha/old/cycle",
];

for (const hash of SCREENS) {
  test(`AC-118・AC-443・AC-444 #814: ${hash} に、想定外の入力欄と禁止の語が無い`, async ({
    page,
  }) => {
    await page.goto(`/${hash}`);
    await expect(page.getByRole("heading", { level: 2 }).first()).toBeVisible();
    // 対話の欄は入力欄の検査から除く（#1002）。
    const outsideChat = ':not([data-testid="chat-panel"] *)';
    const fields = page.locator(
      `input${outsideChat}, textarea${outsideChat}, select${outsideChat}`,
    );
    if (hash === "#/a/alpha/other") {
      // 見出しは一覧の読み込み前にも出る。未の 3 行がそろってから検査する。
      const rows = page.getByTestId("followup-row");
      await expect(rows).toHaveCount(3);
      for (let i = 0; i < 3; i++) {
        const check = rows
          .nth(i)
          .locator(
            `input[type="checkbox"][data-testid="followup-check"]${outsideChat}`,
          );
        await expect(check).toHaveCount(1);
        await expect(check).toBeVisible();
      }
      // 各行の正規のチェックと、取り込みのチェック・サイクルの対象の絞り込み（#1472）以外に入力欄が無いことも確かめる（#1183）。
      await expect(
        page.locator(
          `input${outsideChat}:not(fieldset *):not([aria-label^="取り込む: "]):not([data-testid="followup-check"]), textarea${outsideChat}, select${outsideChat}`,
        ),
      ).toHaveCount(0);
    } else if (hash === "#/a/alpha/old/now") {
      // 取り込めるものの読み込みを待つ。偽のデータでは取り込み対象は 2 件。
      const rows = page.getByTestId("ingestable-list").locator(":scope > li");
      await expect(rows).toHaveCount(2);
      for (let i = 0; i < 2; i++) {
        const check = rows
          .nth(i)
          .locator(
            `input[type="checkbox"][aria-label^="取り込む: "]${outsideChat}`,
          );
        await expect(check).toHaveCount(1);
        await expect(check).toBeVisible();
      }
      await expect(fields).toHaveCount(2);
    } else if (hash === "#/a/alpha/old/cycle") {
      // サイクルの画面には、対象の絞り込み（#1472）の課題のチェックが閉じた詳細の中にある。
      // 課題一覧の読み込み後に描かれるので、読み込みを待ってから確かめる（待たないと 0 件に見える回と 31 件に見える回が出る）。
      const picker = page.locator("fieldset", {
        has: page.locator("legend", { hasText: "進める課題を選択" }),
      });
      await expect(picker).toBeAttached();
      // 絞り込みの外には入力欄が無く、中は課題のチェックだけ。
      await expect(
        page.locator(
          `input${outsideChat}:not(fieldset *), textarea${outsideChat}, select${outsideChat}`,
        ),
      ).toHaveCount(0);
      await expect(
        picker.locator('input:not([type="checkbox"]), textarea, select'),
      ).toHaveCount(0);
    } else {
      await expect(fields).toHaveCount(0);
    }
    await expect(page.locator(`[contenteditable]${outsideChat}`)).toHaveCount(
      0,
    );
    const text = await page.locator("body").innerText();
    expect(text).not.toContain("ワークスペース");
    expect(text).not.toMatch(/[1１]\s*周/);
  });
}
