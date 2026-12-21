import { type Page, expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow";
import { openWaitingRow } from "./waitingIds";

// 仕様の下書きの問いを、問いごとに選んで 1 回で送る（docs/features/spec-draft-questions.md 要件 4・5）。
// 偽のデータ（mock=explained）の C-214: 問い 3 件（1・3 件目は読む文あり、2 件目は全文で出す問い）。
const url = "/?mock=explained#/a/alpha/waiting";

// キーボードだけで、目的の要素へ Tab（shift なら Shift+Tab）で届く。locator.focus()・click() は使わない。
// 目的の要素は CSS セレクタで指す。見つからないまま上限の回数だけ押したら失敗にする。
async function tabTo(
  page: Page,
  selector: string,
  opts: { shift?: boolean; max?: number } = {},
) {
  const key = opts.shift ? "Shift+Tab" : "Tab";
  for (let i = 0; i < (opts.max ?? 400); i++) {
    await page.keyboard.press(key);
    const hit = await page.evaluate(
      (sel) => document.activeElement?.matches(sel) ?? false,
      selector,
    );
    if (hit) return;
  }
  throw new Error(`キーボードで届かない: ${selector}`);
}

const ROW = 'li[data-challenge-id="C-214"]';

test("幅 375px でも横にはみ出さず、キーボードだけで（行を開く所から）選び直して確かめ、1 回で送れる。行を閉じて開き直しても選んだ答えは残り、読み込み直すとおすすめに戻る", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 800 });
  await page.goto(url);
  const row = page.locator(
    `[data-testid=waiting-rows] > li[data-challenge-id="C-214"]`,
  );
  const head = row.locator(":scope > .waiting-head");
  // 行を開く: 見出しへ Tab で届き、Enter で開く
  await tabTo(page, `${ROW} > .waiting-head`);
  await expect(head).toHaveAttribute("aria-expanded", "false");
  await page.keyboard.press("Enter");
  await expect(head).toHaveAttribute("aria-expanded", "true");
  const hold = row.getByTestId("spec-hold");
  await expect(hold.getByTestId("spec-hold-question")).toHaveCount(3);
  await expectNoPageOverflow(page);
  const radios = hold.getByTestId("spec-hold-choice");
  // はじめは、どの問いもおすすめ（2 番目）。選んだ答えで進めるは押せない。
  await expect(radios.nth(1)).toBeChecked();
  await expect(radios.nth(3)).toBeChecked();
  await expect(radios.nth(5)).toBeChecked();
  await expect(hold.getByTestId("spec-answer-selected")).toBeDisabled();
  // 1 問目の選択肢へ Tab で入り（入るのは選ばれている 2 番目）、↑ で 1 番目へ
  await tabTo(
    page,
    `${ROW} [data-testid=spec-hold-question][data-number="1"] input[type=radio]:checked`,
  );
  await page.keyboard.press("ArrowUp");
  await expect(radios.nth(0)).toBeChecked();
  // 2 問目へ Tab で進み、↑ で 1 番目、↓ で 2 番目（おすすめ）へ戻す。矢印キーでも選び直せる
  await tabTo(
    page,
    `${ROW} [data-testid=spec-hold-question][data-number="2"] input[type=radio]:checked`,
  );
  await page.keyboard.press("ArrowUp");
  await expect(radios.nth(2)).toBeChecked();
  await page.keyboard.press("ArrowDown");
  await expect(radios.nth(3)).toBeChecked();
  await expect(hold.getByTestId("spec-answer-selected")).toBeEnabled();
  // 行を閉じて開き直す: Shift+Tab で見出しへ戻り、Space で閉じ、Enter で開く。選んだ答えは残る
  await tabTo(page, `${ROW} > .waiting-head`, { shift: true });
  await page.keyboard.press("Space");
  await expect(head).toHaveAttribute("aria-expanded", "false");
  await page.keyboard.press("Enter");
  await expect(head).toHaveAttribute("aria-expanded", "true");
  await expect(radios.nth(0)).toBeChecked();
  await expect(radios.nth(3)).toBeChecked();
  // 対話の欄へ入る下書きは、いま選んでいる答え。送信はしない
  await tabTo(page, `${ROW} [data-testid=spec-draft-tell]`);
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("textbox", { name: "オーケストレーターへの文" }),
  ).toHaveValue(
    /Q1 題名 1: 選択肢 1 案 1-A\nQ2 題名 2: 選択肢 2 全文の案 2-B\nQ3 題名 3: 選択肢 2 案 3-B/,
  );
  // 「選んだ答えで進める」へ Tab で届き、Space で押すと、確かめに全問の答えが並ぶ
  await tabTo(page, `${ROW} [data-testid=spec-answer-selected]`);
  await page.keyboard.press("Space");
  const lines = hold.getByTestId("spec-confirm-answers").getByRole("listitem");
  await expect(lines).toHaveCount(3);
  await expect(lines.nth(0)).toContainText("おすすめと違う答え");
  await expect(lines.nth(0)).toContainText("案 1-A");
  await expect(lines.nth(1)).not.toContainText("おすすめと違う答え");
  await expect(lines.nth(2)).not.toContainText("おすすめと違う答え");
  await expectNoPageOverflow(page);
  // 確かめの送信へ Tab で届き、Enter で送る
  await tabTo(page, `${ROW} [data-testid=hold-confirm-send]`);
  await page.keyboard.press("Enter");
  await expect(page.getByTestId("operation-text")).toContainText(
    "おすすめと違う答え（Q1）",
  );
  await expect(row.getByTestId("spec-hold")).toHaveCount(0);
});

test("画面を読み込み直すと、選んだ答えはおすすめに戻る。すべておすすめで進めると、確かめに選び直した答えは使わないと出る", async ({
  page,
}) => {
  await page.goto(url);
  const row = page.locator(
    '[data-testid=waiting-rows] > li[data-challenge-id="C-214"]',
  );
  await openWaitingRow(row);
  const hold = row.getByTestId("spec-hold");
  await hold.getByTestId("spec-hold-choice").nth(0).check();
  await page.reload();
  const row2 = page.locator(
    '[data-testid=waiting-rows] > li[data-challenge-id="C-214"]',
  );
  await openWaitingRow(row2);
  await expect(
    row2.getByTestId("spec-hold").getByTestId("spec-hold-choice").nth(1),
  ).toBeChecked();
  const hold2 = row2.getByTestId("spec-hold");
  await hold2.getByTestId("spec-hold-choice").nth(0).check();
  await hold2.getByTestId("spec-answer-all").click();
  await expect(hold2.getByTestId("spec-confirm-discard")).toContainText(
    "選び直した答えは使いません",
  );
  await hold2.getByTestId("hold-confirm-send").click();
  await expect(page.getByTestId("operation-text")).toContainText(
    "推奨のまま進める",
  );
});
