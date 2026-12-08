import { type Page, expect, test } from "@playwright/test";

// #1729: 箱（.card）と、行の下線で区切る一覧（.rows）の見た目をそろえる。
// 同じ役の箱は、角・枠の色・内側の余白が画面によらず同じ値になる。一覧の行は同じ上下の余白と同じ色の下線を持ち、最後の行は線を持たない。
// サイクルの画面（.cycle-facts など）はこの単位の外なので見ない。

test.use({ viewport: { width: 360, height: 800 } });

interface Box {
  name: string;
  radius: string;
  borderColor: string;
  borderWidth: string;
  padding: string;
}

// 箱の候補を集め、変数（--board-card-border など）の値と一緒に返す。
function boxes(page: Page, selector: string) {
  return page.evaluate((sel) => {
    const root = getComputedStyle(document.documentElement);
    const probe = document.createElement("div");
    probe.style.color = root.getPropertyValue("--board-card-border").trim();
    document.body.append(probe);
    const cardBorder = getComputedStyle(probe).color;
    probe.remove();
    const list: Box[] = [...document.querySelectorAll(sel)].map((el) => {
      const s = getComputedStyle(el);
      return {
        name: `${el.tagName.toLowerCase()}.${[...el.classList].join(".")}`,
        radius: s.borderTopLeftRadius,
        borderColor: s.borderTopColor,
        borderWidth: s.borderTopWidth,
        padding: `${s.paddingTop} ${s.paddingRight} ${s.paddingBottom} ${s.paddingLeft}`,
      };
    });
    return { cardBorder, list };
  }, selector);
}

const CARD = {
  radius: "10px",
  borderWidth: "1px",
  padding: "12px 14px 12px 14px",
};

async function expectCards(page: Page, selector: string, min: number) {
  const { cardBorder, list } = await boxes(page, selector);
  expect(list.length, selector).toBeGreaterThanOrEqual(min);
  for (const b of list) {
    expect({ ...b, name: undefined, borderColor: undefined }, b.name).toEqual({
      ...CARD,
      name: undefined,
      borderColor: undefined,
    });
    expect(b.borderColor, b.name).toBe(cardBorder);
  }
}

test("#1729: あなた待ちの行の箱は、ほかの箱と同じ角・枠の色・余白を持つ", async ({
  page,
}) => {
  await page.goto("/?mock=waiting#/a/alpha/waiting");
  await expect(page.getByTestId("waiting-rows")).toBeVisible();
  await expectCards(page, ".waiting-row", 9);
});

test("#1729: 進行中の区分の箱は、ほかの箱と同じ角・枠の色・余白を持つ", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/work");
  await expect(page.locator(".work-group").first()).toBeVisible();
  await expectCards(page, ".work-group, .work-recent", 2);
});

test("#1729: 課題の詳細の節・保留の選択肢は、同じ角・枠の色・余白を持つ（頭の判断の箱は試作 v8 の 2px の枠で別。#1777）", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-8");
  await expect(page.getByTestId("hold-options")).toBeVisible();
  await expectCards(
    page,
    ".detail-section:not(.detail-relation), .hold-options > li",
    2,
  );
});

test("#1729: タスクの詳細の節は、同じ角・枠の色・余白を持ち、行の一覧は同じ下線でそろう", async ({
  page,
}) => {
  await page.goto("/#/a/alpha/challenges/C-28/tasks/T-43");
  await expect(page.getByTestId("task-detail")).toBeVisible();
  await expectCards(page, ".task-detail > section:not(.detail-waiting)", 2);
  await expectRows(page, ".task-runs");
});

test("#1729: すべてのエージェントの一覧は箱に入り、行は同じ下線でそろう", async ({
  page,
}) => {
  await page.goto("/#/all");
  await expect(page.getByTestId("all-agents")).toBeVisible();
  await expectCards(page, ".all-agents", 1);
  await expectRows(page, ".all-agents");
});

// 行の一覧: 各行の上下の余白は 6px、下線は 1px で箱の枠と同じ色、最後の行は線を持たない。
async function expectRows(page: Page, selector: string) {
  const got = await page.evaluate((sel) => {
    const root = getComputedStyle(document.documentElement);
    const probe = document.createElement("div");
    probe.style.color = root.getPropertyValue("--board-card-border").trim();
    document.body.append(probe);
    const line = getComputedStyle(probe).color;
    probe.remove();
    return [...document.querySelectorAll(sel)].map((ul) => {
      const items = [...ul.children];
      return items.map((li, i) => {
        const s = getComputedStyle(li);
        return {
          padding: `${s.paddingTop} ${s.paddingBottom}`,
          border:
            i === items.length - 1
              ? s.borderBottomStyle
              : `${s.borderBottomWidth} ${s.borderBottomStyle} ${s.borderBottomColor === line}`,
        };
      });
    });
  }, selector);
  expect(got.length, selector).toBeGreaterThan(0);
  for (const rows of got) {
    expect(rows.length, selector).toBeGreaterThan(0);
    rows.forEach((r, i) => {
      expect(r.padding, `${selector} の ${i} 行目`).toBe("6px 6px");
      expect(r.border, `${selector} の ${i} 行目`).toBe(
        i === rows.length - 1 ? "none" : "1px solid true",
      );
    });
  }
}
