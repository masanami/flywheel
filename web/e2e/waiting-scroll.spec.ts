import { type Page, expect, test } from "@playwright/test";
import type { ApiClient } from "../src/api/client.ts";

const url = "/?mock=waiting#/a/alpha/waiting";
const TOLERANCE = 12; // 見た目の余白（8px）と丸めの許容

const viewports = [
  { name: "広い画面（本文の枠がスクロールする）", width: 1280, height: 600 },
  { name: "狭い画面（ページ全体がスクロールする）", width: 720, height: 600 },
] as const;

const row = (page: Page, id: string) =>
  page.locator(`[data-testid=waiting-rows] > li[data-challenge-id="${id}"]`);

// スクロールする枠: 広い画面は .shell-body、狭い画面はページ全体。
async function scrollTop(page: Page) {
  return page.evaluate(() => {
    const body = document.querySelector(".shell-body") as HTMLElement;
    return body.scrollHeight > body.clientHeight + 1
      ? body.scrollTop
      : (document.scrollingElement?.scrollTop ?? 0);
  });
}
// 見出しの上端と、枠の見えている範囲の上端との差。
async function headOffset(page: Page, id: string) {
  return page.evaluate((rowId) => {
    const head = document.querySelector(
      `[data-testid=waiting-rows] > li[data-challenge-id="${rowId}"] > .waiting-head`,
    ) as HTMLElement;
    const body = document.querySelector(".shell-body") as HTMLElement;
    const narrow = matchMedia("(max-width: 60rem)").matches;
    const top = narrow ? 0 : body.getBoundingClientRect().top;
    return head.getBoundingClientRect().top - top;
  }, id);
}
// 下に十分な長さを足して、上部まで送れる状態にする。
async function padBottom(page: Page) {
  await page.evaluate(() => {
    (
      document.querySelector("[data-testid=waiting-screen]") as HTMLElement
    ).style.paddingBottom = "3000px";
  });
}
async function growBody(page: Page, id: string, px: number) {
  await page.evaluate(
    ([rowId, h]) => {
      const el = document.createElement("div");
      el.style.height = `${h}px`;
      document
        .querySelector(
          `[data-testid=waiting-rows] > li[data-challenge-id="${rowId}"] .waiting-body`,
        )
        ?.append(el);
    },
    [id, px] as const,
  );
}
// ホイールの滑らかなスクロールが止まるまで待つ（画面のフレームで見て、位置が 5 フレーム続けて動かない）。
async function settled(page: Page) {
  await page.evaluate(
    () =>
      new Promise<void>((resolve) => {
        const pos = () => {
          const b = document.querySelector(".shell-body") as HTMLElement;
          return b.scrollTop + (document.scrollingElement?.scrollTop ?? 0);
        };
        let last = pos();
        let still = 0;
        const tick = () => {
          const now = pos();
          still = now === last ? still + 1 : 0;
          last = now;
          if (still >= 5) resolve();
          else requestAnimationFrame(tick);
        };
        requestAnimationFrame(tick);
      }),
  );
}
test.beforeEach(async ({ page }) => {
  await page.clock.install({ time: new Date("2026-10-12T09:00:00Z") });
  await page.clock.setFixedTime(new Date("2026-10-12T09:00:00Z"));
});

for (const vp of viewports) {
  test.describe(vp.name, () => {
    test.beforeEach(async ({ page }) => {
      await page.setViewportSize({ width: vp.width, height: vp.height });
      await page.goto(url);
      await expect(
        page.getByTestId("waiting-rows").locator(":scope > li"),
      ).toHaveCount(9);
      await padBottom(page);
    });

    test("開くと見出しが上部に来て、中身が後から伸びても上部のまま。閉じてもスクロールしない", async ({
      page,
    }) => {
      const target = row(page, "C-3");
      await target.locator(".waiting-head").click();
      await expect
        .poll(async () => Math.abs((await headOffset(page, "C-3")) - 8))
        .toBeLessThan(TOLERANCE);
      await growBody(page, "C-3", 1200);
      await expect
        .poll(async () => Math.abs((await headOffset(page, "C-3")) - 8))
        .toBeLessThan(TOLERANCE);
      const before = await scrollTop(page);
      await target.locator(".waiting-head").click();
      await expect(target.locator(".waiting-head")).toHaveAttribute(
        "aria-expanded",
        "false",
      );
      await expect(
        page.locator(".waiting-head[aria-expanded=true]"),
      ).toHaveCount(0);
      expect(Math.abs((await scrollTop(page)) - before)).toBeLessThan(
        TOLERANCE,
      );
    });

    test("利用者がスクロールした後は、中身が伸びても見出しを合わせ直さない", async ({
      page,
    }) => {
      const target = row(page, "C-3");
      await target.locator(".waiting-head").click();
      await expect
        .poll(async () => Math.abs((await headOffset(page, "C-3")) - 8))
        .toBeLessThan(TOLERANCE);
      await page.mouse.move(vp.width / 2, vp.height / 2);
      await page.mouse.wheel(0, 120);
      await expect
        .poll(async () => (await headOffset(page, "C-3")) < -40)
        .toBe(true);
      await settled(page);
      const moved = await headOffset(page, "C-3");
      await growBody(page, "C-3", 1200);
      await expect(page.locator(".waiting-body >> div").last()).toBeAttached();
      await expect
        .poll(async () => Math.abs((await headOffset(page, "C-3")) - moved))
        .toBeLessThan(TOLERANCE);
    });

    test("本文の文章を押してフォーカスを外し、キーで送った後は、中身が伸びても合わせ直さない", async ({
      page,
    }) => {
      const target = row(page, "C-3");
      await target.locator(".waiting-head").click();
      await expect
        .poll(async () => Math.abs((await headOffset(page, "C-3")) - 8))
        .toBeLessThan(TOLERANCE);
      await target.locator(".waiting-body").click({ position: { x: 4, y: 4 } });
      await page.evaluate(() =>
        (document.activeElement as HTMLElement)?.blur(),
      );
      await page.keyboard.press("PageDown");
      await expect
        .poll(async () => (await headOffset(page, "C-3")) < -40)
        .toBe(true);
      await settled(page);
      const moved = await headOffset(page, "C-3");
      await growBody(page, "C-3", 1200);
      await expect(page.locator(".waiting-body >> div").last()).toBeAttached();
      await expect
        .poll(async () => Math.abs((await headOffset(page, "C-3")) - moved))
        .toBeLessThan(TOLERANCE);
    });

    test("キーで送った後に上へ新しい待ちが増えても、見出しの位置が変わらない", async ({
      page,
    }) => {
      const target = row(page, "C-3");
      await target.locator(".waiting-head").click();
      await target.locator(".waiting-body").click({ position: { x: 4, y: 4 } });
      await page.evaluate(() =>
        (document.activeElement as HTMLElement)?.blur(),
      );
      await page.keyboard.press("PageDown");
      await expect
        .poll(async () => (await headOffset(page, "C-3")) < -40)
        .toBe(true);
      await settled(page);
      const before = await headOffset(page, "C-3");
      await page.evaluate(async () => {
        const path = "/src/api/client.ts";
        const { api } = (await import(path)) as { api: ApiClient };
        const response = await api.needsHuman();
        const alpha = response.workspaces.find((w) => w.name === "alpha");
        const plan = alpha?.needs_human.challenges.find(
          (c) => c.status === "awaiting_plan_approval",
        );
        if (!alpha || !plan) throw new Error("種がありません");
        alpha.needs_human.challenges.push({
          ...plan,
          id: "C-901",
          title: "いま増えた計画",
          wait_started_at: "2026-10-12T08:59:00Z",
        });
        api.needsHuman = async () => response;
      });
      await page.clock.fastForward(60_000);
      await expect(
        page.getByTestId("waiting-rows").locator(":scope > li"),
      ).toHaveCount(10);
      await expect
        .poll(async () => Math.abs((await headOffset(page, "C-3")) - before))
        .toBeLessThan(TOLERANCE / 2);
    });

    test("上へ新しい待ちが増えても、開いた項目の見出しの位置と書きかけの入力が変わらない", async ({
      page,
    }) => {
      const target = row(page, "C-3");
      await target.locator(".waiting-head").click();
      const reason = target.getByLabel("却下の理由");
      await reason.fill("書きかけ");
      await reason.evaluate((el) => {
        (el as HTMLTextAreaElement).focus();
        (el as HTMLTextAreaElement).setSelectionRange(1, 3);
      });
      await page.mouse.move(vp.width / 2, vp.height / 2);
      await page.mouse.wheel(0, 40);
      await expect
        .poll(async () => (await headOffset(page, "C-3")) < -10)
        .toBe(true);
      await settled(page);
      const before = await headOffset(page, "C-3");
      await page.evaluate(async () => {
        const path = "/src/api/client.ts";
        const { api } = (await import(path)) as { api: ApiClient };
        const response = await api.needsHuman();
        const alpha = response.workspaces.find((w) => w.name === "alpha");
        const plan = alpha?.needs_human.challenges.find(
          (c) => c.status === "awaiting_plan_approval",
        );
        if (!alpha || !plan) throw new Error("種がありません");
        alpha.needs_human.challenges.push({
          ...plan,
          id: "C-901",
          title: "いま増えた計画",
          wait_started_at: "2026-10-12T08:59:00Z",
        });
        api.needsHuman = async () => response;
      });
      await page.clock.fastForward(60_000);
      await expect(
        page.getByTestId("waiting-rows").locator(":scope > li"),
      ).toHaveCount(10);
      await expect(
        page.locator("[data-testid=waiting-rows] > li").first(),
      ).toHaveAttribute("data-challenge-id", "C-901");
      await expect
        .poll(async () => Math.abs((await headOffset(page, "C-3")) - before))
        .toBeLessThan(TOLERANCE / 2);
      await expect(reason).toHaveValue("書きかけ");
      await expect(reason).toBeFocused();
      expect(
        await reason.evaluate((el) => [
          (el as HTMLTextAreaElement).selectionStart,
          (el as HTMLTextAreaElement).selectionEnd,
        ]),
      ).toEqual([1, 3]);
      await expect(target.locator(".waiting-head")).toHaveAttribute(
        "aria-expanded",
        "true",
      );
    });
  });
}

// 狭い画面は一覧の後ろに対話の欄などが続き、末尾の項目でも上部まで送れてしまうので、広い画面だけで確かめる。
for (const vp of viewports.slice(0, 1)) {
  test(`${vp.name}: 末尾で上部まで送れないときは送れるところまでにし、後から伸びて送れるようになったら上部へ合わせる`, async ({
    page,
  }) => {
    await page.setViewportSize({ width: vp.width, height: vp.height });
    await page.goto(url);
    const last = page.locator("[data-testid=waiting-rows] > li").last();
    const id = (await last.getAttribute("data-challenge-id")) ?? "";
    await last.locator(".waiting-head").click();
    await expect(last.locator(".waiting-head")).toHaveAttribute(
      "aria-expanded",
      "true",
    );
    // 余白は足していないので、見出しは上部まで届かない。
    await expect
      .poll(async () => (await headOffset(page, id)) > TOLERANCE * 2)
      .toBe(true);
    await growBody(page, id, 1500);
    await expect
      .poll(async () => Math.abs((await headOffset(page, id)) - 8))
      .toBeLessThan(TOLERANCE);
  });
}
