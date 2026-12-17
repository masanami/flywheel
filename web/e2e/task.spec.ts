import { type Page, expect, test } from "@playwright/test";
import { expectNoPageOverflow } from "./overflow.ts";

// タスクの詳細の画面を、偽のデータ（mock モード。alpha の C-28 は 8 列のツリーで、T-43 は実行・問いと回答を持つ）で確かめる。#810

const C28 = "請求データの夜間集計を新しい基盤へ載せ替える";

test("AC-426 #810: 仕事の状態から課題の詳細、タスクの詳細の順に移れる", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/work");
  await page.getByRole("link", { name: "C-28" }).click();
  await expect(page.getByTestId("challenge-detail")).toBeVisible();
  await page
    .getByTestId("task-row")
    .filter({ hasText: "手順 4 を進める" })
    .getByRole("link", { name: "詳細" })
    .click();
  await expect(page.getByTestId("task-detail")).toBeVisible();
  expect(page.url()).toContain("#/a/alpha/challenges/C-28/tasks/T-43");
  await expect(
    page.getByRole("heading", { name: "手順 4 を進める" }),
  ).toBeVisible();
  await expect(page.getByTestId("task-holds")).toBeVisible();
  await expect(page.getByTestId("task-run")).toHaveCount(2);
});

test("AC-432 #810: 幅 360px で、タスクの詳細の画面は、ページ全体が横にスクロールしない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  for (const t of ["T-43", "T-44"]) {
    await page.goto(`/#/a/alpha/challenges/C-28/tasks/${t}`);
    await expect(page.getByTestId("task-detail")).toBeVisible();
    await expect(page.getByTestId("task-runs")).toBeVisible();
    await expectNoPageOverflow(page);
  }
  // 答え待ちのタスクには、問いと「対話の欄で伝える」だけが出る（コマンドの案内は出ない）
  await expect(page.getByTestId("task-waiting")).toBeVisible();
  await expect(page.getByTestId("task-detail")).not.toContainText("flywheel ");
  await expect(page.getByTestId("task-detail")).not.toContainText("ターミナル");
  const buttons = page.getByTestId("task-detail").getByRole("button");
  for (const b of await buttons.all())
    await expect(b).toHaveText("対話の欄で伝える");
});

test("AC-108 #810: その課題に無いタスクを指す URL では、「見つかりません」と「あなた待ち」へのリンクが出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28/tasks/T-999");
  await expect(page.getByRole("alert")).toContainText("見つかりません");
  await expect(
    page.getByRole("link", { name: "「あなた待ち」へ" }),
  ).toBeVisible();
});

test("AC-295〜309 #810: 偽のデータで、問いと回答・実行の記録（新しい順・報告の仮定と確かめていないこと）が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28/tasks/T-43");
  const holds = page.getByTestId("task-hold");
  await expect(holds).toHaveCount(1);
  await expect(page.getByTestId("task-hold-quote")).toContainText(
    "旧基盤とそろえてほしい",
  );
  await expect(page.getByTestId("task-hold-replan")).toBeVisible();
  const runs = page.getByTestId("task-run");
  await expect(runs).toHaveCount(2);
  await expect(runs.first()).toHaveAttribute("data-run-id", "R-16");
  await expect(runs.first().getByTestId("run-ended")).toHaveCount(0);
  await expect(runs.nth(1).getByTestId("run-ended")).toBeVisible();
  await expect(page.getByTestId("run-assumptions")).toBeVisible();
  await expect(page.getByTestId("run-unverified")).toBeVisible();
});

test("AC-310 #810: 偽のデータで、取り込み元の子の題名リンクと上流の状態が出る", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28/tasks/T-40");
  const src = page.getByTestId("task-source");
  await expect(src.getByRole("link")).toBeVisible();
  await expect(page.getByTestId("task-upstream")).toBeVisible();
});

test("#1736: 幅 360px で、タスクの詳細のステップの表は語の途中で折らずに枠の中で横にスクロールし、ページ全体を横にスクロールさせない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/challenges/C-28/tasks/T-44");
  const table = page.getByTestId("delegate-steps").locator("table");
  await expect(table).toBeVisible();
  // 6 列の表は 360px に収まらない。語の途中で折って詰め込まず、表は枠の中で横にスクロールする
  const frame = await table.evaluate((el) => {
    const p = el.parentElement as Element;
    return {
      overflowX: getComputedStyle(p).overflowX,
      scroll: p.scrollWidth,
      client: p.clientWidth,
    };
  });
  expect(frame.overflowX).toBe("auto");
  expect(frame.scroll).toBeGreaterThan(frame.client);
  await expectNoPageOverflow(page);
});
