import { expect, test } from "@playwright/test";

// 区切り S2c の仕上げ（#814）。実際のブラウザで、対話の欄と取り込み対象のチェック・サイクルの対象の絞り込み以外に入力欄が無いこと（AC-118）と、
// 画面の本文に「ワークスペース」「1 周」の語が出ないこと（AC-443・AC-444）を、偽のデータ（mock モード）の全画面で確かめる。
const SCREENS = [
  "#/all",
  "#/a/alpha/waiting",
  "#/a/alpha/work",
  "#/a/alpha/other",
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
      // 取り込みのチェック・サイクルの対象の絞り込み（#1472）以外に入力欄が無いことを確かめる（#1183）。
      await expect(
        page.locator(
          `input${outsideChat}:not(fieldset *):not([aria-label^="取り込む: "]), textarea${outsideChat}, select${outsideChat}`,
        ),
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
