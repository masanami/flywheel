import { expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// 課題の詳細の「試作を開く」を、実際のブラウザで押したときの動きを確かめる（#2125）。
// 偽のデータ（mock モード。alpha の C-28 は、index.html の無い試作のファイルを 2 つ持つ）を使い、
// 試作を配る口（/prototypes/…）の応答だけをここで返す。本物の `flywheel serve` の口まで通す試験は
// e2e-real/task-detail-prototype.spec.ts にある。

test("#2125: 課題の詳細の「試作を開く（ファイル名）」を押すと、そのファイルの URL が新しいタブで開き、元の画面は詳細のまま残る", async ({
  page,
  context,
}) => {
  const requested: string[] = [];
  await context.route("**/prototypes/**", async (route) => {
    requested.push(new URL(route.request().url()).pathname);
    await route.fulfill({
      contentType: "text/html; charset=utf-8",
      body: '<!doctype html><p id="m">案 A の試作</p>',
    });
  });
  await page.goto("/#/a/alpha/challenges/C-28");
  const background = page.getByTestId("detail-background");
  // 計画のある課題では、背景は畳んで出る。
  if ((await background.getAttribute("open")) === null)
    await background.locator("summary").click();
  const links = background.getByTestId("detail-prototype-link");
  await expect(links).toHaveCount(2);
  const link = background.getByRole("link", {
    name: "試作を開く（案 A 100%#1.html）",
  });

  const [opened] = await Promise.all([
    context.waitForEvent("page"),
    link.click(),
  ]);
  await expect(opened.locator("#m")).toHaveText("案 A の試作");
  // 名前の中の空白・%・# が、パスの 1 要素として届く（断片や二重の符号化にならない）
  expect(requested.map(decodeURIComponent)).toEqual([
    "/prototypes/alpha/夜間集計/案 A 100%#1.html",
  ]);
  // 開いた側から元の画面へ触れない
  expect(await opened.evaluate(() => window.opener)).toBeNull();
  await expect(page).toHaveURL(/#\/a\/alpha\/challenges\/C-28$/);
  await expect(page.getByTestId("challenge-detail")).toBeVisible();
});

test("#2125: 幅 360px で、長いファイル名の試作のリンクがあっても、ページ全体が横にスクロールせず、リンクが画面に収まる", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-28");
  const links = page.getByTestId("detail-prototype-link");
  await expect(links).toHaveCount(2);
  await expectNoPageOverflow(page);
  const right = await links.evaluateAll((els) =>
    Math.max(...els.map((el) => el.getBoundingClientRect().right)),
  );
  expect(right).toBeLessThanOrEqual(360);
});
