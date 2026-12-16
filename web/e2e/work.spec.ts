import { expect, test } from "@playwright/test";
import type { ListCardResponse, TreeResponse } from "../src/api/types.gen.ts";
import { waitingRowsWithIds } from "./waitingIds";

test("#1553: 仕事の状態は5区分の1課題1行と件数、短文、対象外、最近の完了を表示する", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/work");
  const root = page.getByTestId("work-screen");
  const groups = root.locator("[data-work-category]");
  await expect(groups).toHaveCount(5);
  expect(await groups.locator("h3 > span").allTextContents()).toEqual([
    expect.stringMatching(/^進行中\d+$/),
    expect.stringMatching(/^停止\d+$/),
    expect.stringMatching(/^あなた待ち\d+$/),
    expect.stringMatching(/^順番待ち\d+$/),
    expect.stringMatching(/^不明\d+$/),
  ]);
  for (const group of await groups.all()) {
    const rows = await group.locator("[data-work-id]").count();
    expect(rows).toBeGreaterThan(0);
    await expect(group.locator(".work-count")).toHaveText(String(rows));
  }
  // 画面に並んだ実際の行を API の区分・順・課題情報と照合する。
  const { challenges } = await page.evaluate(async () => {
    const modulePath = "/src/api/client.ts";
    const { api } = await import(modulePath);
    return api.challenges("alpha") as Promise<ListCardResponse>;
  });
  const visible = challenges.filter(
    (c) =>
      !["done", "withdrawn", "awaiting_completion_approval"].includes(
        c.status,
      ) &&
      !c.card.progress?.planning &&
      !c.card.progress?.ai_blocked,
  );
  for (const category of [
    "in_progress",
    "stopped",
    "awaiting_human",
    "queued",
    "unknown",
  ]) {
    const group = root.locator(`[data-work-category="${category}"]`);
    const expected = visible.filter(
      (c) => c.card.progress?.category === category,
    );
    await expect(group.locator("[data-work-id] .work-id")).toHaveText(
      // 番号は Issue の番号、結び付きの無い課題は課題の番号（#1777）。
      expected.map((c) =>
        c.issue_number != null ? `#${c.issue_number}` : c.id,
      ),
    );
    await expect(group.locator("[data-work-id] .work-title")).toHaveText(
      expected.map((c) => c.title),
    );
    // #1458 V4: 止まっている理由などはひとことの先頭に置くので、ひとことは末尾にある。
    await expect(group.locator("[data-work-id] .work-latest")).toHaveText(
      expected.map((c) =>
        c.card.headline
          ? new RegExp(
              `${c.card.headline.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`,
            )
          : /\S/,
      ),
    );
  }
  const ids = await root
    .locator("[data-work-id]")
    .evaluateAll((rows) => rows.map((r) => r.getAttribute("data-work-id")));
  expect(new Set(ids).size).toBe(ids.length);
  for (const id of ["C-1", "C-7", "C-12", "C-16", "C-21", "C-22", "C-29"])
    expect(ids).not.toContain(id);
  await expect(root).toContainText("AI が計画を作っているもの 10 件");
  await expect(root).toContainText("完了確認を待っているもの 2 件");
  await expect(root).toContainText("AI からは進めないもの 1 件");
  const row = (id: string) => root.locator(`[data-work-id="${id}"]`);
  await expect(row("C-5")).toContainText("品質検査（3 回目）");
  await expect(row("C-5")).toContainText("タスク 2 / 3");
  await expect(row("C-5")).toContainText("ほかに 1 タスクが進行中");
  await expect(row("C-17")).toContainText("custom-check");
  await expect(row("C-14")).toContainText("予算の上限");
  await expect(row("C-14").locator("time")).toHaveCount(0);
  await expect(row("C-34")).toContainText("使用量の上限");
  await expect(row("C-34").locator(".work-latest")).toHaveText(
    /^使用量の上限・/,
  );
  await expect(row("C-34").locator(".work-resume")).toContainText(
    "上限回復（自動再開なし）",
  );
  await expect(row("C-34").locator("time")).toHaveAttribute(
    "datetime",
    "2026-12-06T04:00:00Z",
  );
  await expect(row("C-6")).toContainText("確認が途絶えた");
  await expect(row("C-31")).toContainText("前提の課題の完了待ち");
  for (const name of ["停止", "順番待ち"]) {
    const help = root.getByLabel(`${name}の説明`);
    const heading = help.locator("xpath=../..");
    const helpBox = await help.boundingBox();
    const headingBox = await heading.boundingBox();
    if (!helpBox || !headingBox)
      throw new Error("補足または見出しが見つかりません");
    expect(
      Math.abs(helpBox.x + helpBox.width - (headingBox.x + headingBox.width)),
    ).toBeLessThanOrEqual(1);
    await help.click();
    await expect(help.locator("..")).toHaveAttribute("open", "");
    await expect(help.locator("..")).toContainText(
      name === "停止" ? "自動再開はしません" : "枠が空くのを待っている",
    );
  }
  const recent = root.getByTestId("work-recent");
  await recent.locator("summary").click();
  await expect(recent.getByRole("link")).toHaveText([
    "古い設定の削除",
    "ログ出力の整理",
  ]);
  await expect(
    root.locator("button, input, select, textarea, .work-row details"),
  ).toHaveCount(0);
  // クリックではなくキーボードで行全体のリンクを開ける。
  await row("C-5").focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/a\/alpha\/challenges\/C-5$/);
  await expect(page.getByTestId("detail-title")).toContainText(
    "ビルドの高速化",
  );
});

test("#1553: 狭い本文でもひとことは1行、題名や補足でページが横にはみ出さない", async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto("/#/a/alpha/work");
  const root = page.getByTestId("work-screen");
  const latest = root.locator('[data-work-id="C-31"] .work-latest');
  await expect(latest).toBeVisible();
  const style = await latest.evaluate((el) => ({
    whiteSpace: getComputedStyle(el).whiteSpace,
    textOverflow: getComputedStyle(el).textOverflow,
    truncated: el.scrollWidth > el.clientWidth,
  }));
  expect(style).toEqual({
    whiteSpace: "nowrap",
    textOverflow: "ellipsis",
    truncated: true,
  });
  await root.getByLabel("停止の説明").click();
  expect(
    await page.evaluate(
      () =>
        document.documentElement.scrollWidth -
        document.documentElement.clientWidth,
    ),
  ).toBeLessThanOrEqual(0);
  expect(
    await page.evaluate(
      () => document.body.scrollWidth - document.body.clientWidth,
    ),
  ).toBeLessThanOrEqual(0);
});

test("#1553: 両画面の実際の行の課題集合が一致し、不明と判断待ちの重複は判断の機会を維持する", async ({
  page,
}) => {
  await page.goto("/?mock=work-slots#/a/alpha/work");
  const root = page.getByTestId("work-screen");
  const ids = async (category: string) =>
    root
      .locator(`[data-work-category="${category}"] [data-work-id]`)
      .evaluateAll((rows) =>
        rows.map((r) => r.getAttribute("data-work-id") as string),
      );
  await expect(root.locator("[data-work-category]")).toHaveCount(5);
  const waiting = await ids("awaiting_human");
  const unknown = await ids("unknown");
  expect(unknown).toContain("C-10");
  expect(waiting).not.toContain("C-10");
  expect(waiting).toContain("C-26");
  await page
    .getByRole("navigation", { name: "画面" })
    .getByRole("link", { name: "あなた待ち" })
    .click();
  const list = page.getByTestId("waiting-rows");
  await expect(list).toBeVisible();
  await expect(
    list.locator('[data-kind="slot"] > .waiting-head .waiting-title'),
  ).toHaveText(["SL-1", "SL-2"]);
  // mock モードの API はブラウザ内にある。同じクライアントの読み口でカードを取得する。
  const { challenges } = await page.evaluate(async () => {
    const modulePath = "/src/api/client.ts";
    const { api } = await import(modulePath);
    return api.challenges("alpha") as Promise<ListCardResponse>;
  });
  const rows = await waitingRowsWithIds(list, challenges);
  expect(rows.filter((r) => r.ids.includes("C-28")).length).toBeGreaterThan(1);
  expect(
    rows.some((r) => r.kind === "discrepancy" && r.ids.includes("C-10")),
  ).toBe(true);
  expect(rows.filter((r) => r.kind === "slot")).toEqual([
    { kind: "slot", slotId: "SL-1", ids: ["C-26"] },
    { kind: "slot", slotId: "SL-2", ids: [] },
  ]);
  // C-26 はスロットだけで判断待ち。リンク付きの行だけでは集合比較に合格しない。
  expect(rows.filter((r) => r.ids.includes("C-26")).map((r) => r.kind)).toEqual(
    ["slot"],
  );
  const completion = new Set(
    rows.filter((r) => r.kind === "completion_approval").flatMap((r) => r.ids),
  );
  const actionable = new Set(
    rows
      .flatMap((r) => r.ids)
      .filter((id) => !completion.has(id) && id !== "C-10"),
  );
  expect([...actionable].sort()).toEqual(waiting.sort());
});

test("#1553: エージェントを切り替えると行と最近の完了も切り替わり、取得失敗を0件に見せない", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/work");
  const root = page.getByTestId("work-screen");
  await expect(root.locator('[data-work-id="C-5"]')).toContainText(
    "ビルドの高速化",
  );
  await expect(root.getByTestId("work-recent").locator("summary")).toHaveText(
    "最近の完了 2 件",
  );

  const rail = page.getByRole("navigation", { name: "エージェント" });
  const selectWork = async (name: string) => {
    await rail.getByRole("link", { name: new RegExp(name) }).click();
    await page
      .getByRole("navigation", { name: "画面" })
      .getByRole("link", { name: "仕事の状態" })
      .click();
  };
  await selectWork("beta");
  await expect(page).toHaveURL(/#\/a\/beta\/work$/);
  const beta = root.locator('[data-work-id="C-2"]');
  await expect(beta).toContainText("デプロイ手順の整理");
  await expect(beta).toHaveAttribute("href", "#/a/beta/challenges/C-2");
  await expect(root).not.toContainText("ビルドの高速化");
  const recent = root.getByTestId("work-recent");
  await expect(recent.locator("summary")).toHaveText("最近の完了 1 件");
  await recent.locator("summary").click();
  await expect(recent.getByRole("link")).toHaveText("書き出しの期間を指定する");

  // ブラウザ内の偽 API の tree だけを取得失敗にし、他は元の応答を維持する。
  await page.evaluate(async () => {
    const modulePath = "/src/api/client.ts";
    const { api } = await import(modulePath);
    const readTree = api.tree;
    api.tree = (name: string): Promise<TreeResponse> =>
      name === "beta"
        ? Promise.reject(new Error("試験用 tree 取得失敗"))
        : readTree(name);
  });
  await selectWork("alpha");
  await expect(root.getByTestId("work-recent").locator("summary")).toHaveText(
    "最近の完了 2 件",
  );
  await selectWork("beta");
  await expect(root.getByRole("alert")).toContainText(
    "最近の完了を読み込めませんでした",
  );
  await expect(root.getByTestId("work-recent")).toHaveCount(0);
  await expect(beta).toContainText("デプロイ手順の整理");

  await rail.getByRole("link", { name: /gamma/ }).click();
  await expect(page.getByTestId("agent-error")).toHaveText(
    "ストアが見つかりません",
  );
  await expect(root).toHaveCount(0);
});

test("#2109: 狭い本文では全区分の行が、番号と題名・最新のひとこと・タスク数と札の順に、左ぞろえで縦に並ぶ", async ({
  page,
}) => {
  await page.setViewportSize({ width: 600, height: 900 });
  await page.goto("/#/a/alpha/work");
  const root = page.getByTestId("work-screen");
  const rows = root.locator(".work-row");
  await expect(rows.first()).toBeVisible();
  const count = await rows.count();
  expect(count).toBeGreaterThan(0);
  const categories = new Set<string>();
  for (let i = 0; i < count; i++) {
    const row = rows.nth(i);
    const category = await row
      .locator("xpath=ancestor::*[@data-work-category]")
      .getAttribute("data-work-category");
    categories.add(category ?? "");
    const id = await row.locator(".work-id").boundingBox();
    const title = await row.locator(".work-title").boundingBox();
    const latest = await row.locator(".work-latest").boundingBox();
    const side = await row.locator(".work-side").boundingBox();
    const tasks = await row.locator(".work-tasks").boundingBox();
    if (!id || !title || !latest || !side || !tasks)
      throw new Error("行の要素が見つかりません");
    expect(latest.y).toBeGreaterThanOrEqual(id.y + id.height - 1);
    expect(latest.y).toBeGreaterThanOrEqual(title.y + title.height - 1);
    expect(side.y).toBeGreaterThanOrEqual(latest.y + latest.height - 1);
    // 左端は行の内側の左端にそろう。
    const row0 = await row.boundingBox();
    if (!row0) throw new Error("行が見つかりません");
    expect(Math.abs(id.x - latest.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(latest.x - tasks.x)).toBeLessThanOrEqual(1);
  }
  expect(categories.size).toBeGreaterThan(1);
});
