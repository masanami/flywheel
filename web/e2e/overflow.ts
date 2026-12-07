import { type Page, expect } from "@playwright/test";

// 幅の試験の共通の道具（#1066）。ページ全体と画面の中身（.shell-body。自前の横スクロールを持つので、はみ出しはここへ隠れうる）が
// 横にはみ出していないかを見て、はみ出していれば、はみ出した要素の名前（タグ・testid・クラス）と右端・幅を失敗の説明に出す。
// 真偽だけを返すと、CI で落ちたときにどの要素かを調べ直すのに一時の出力を足して回すことになる（#1062）。

export interface Overflow {
  doc: number;
  viewport: number;
  // 画面の中身の枠（.shell-body）の中身の幅と枠の幅。枠が無ければ 0
  bodyScroll: number;
  bodyClient: number;
  // 画面の右端（無ければ表示の右端）より右へはみ出した要素。右端の大きい順に最大 10 件
  offenders: string[];
}

export function measureOverflow(page: Page): Promise<Overflow> {
  return page.evaluate(() => {
    const viewport = document.documentElement.clientWidth;
    const shell = document.querySelector(".shell-body");
    const limit = shell
      ? Math.min(viewport, shell.getBoundingClientRect().right)
      : viewport;
    // 自前で横にスクロールする部品（表・コード・ツリーなど。.shell-body は除く）の中身は、その枠の右端で切れて見える。
    const visibleRight = (el: Element) => {
      let right = el.getBoundingClientRect().right;
      for (
        let p = el.parentElement;
        p && p !== document.body;
        p = p.parentElement
      ) {
        if (p !== shell && getComputedStyle(p).overflowX !== "visible") {
          right = Math.min(right, p.getBoundingClientRect().right);
        }
      }
      return right;
    };
    const rows: { right: number; text: string }[] = [];
    for (const el of Array.from(document.body.querySelectorAll("*"))) {
      const r = el.getBoundingClientRect();
      if (r.width === 0 || visibleRight(el) <= limit + 0.5) continue;
      const tag = el.tagName.toLowerCase();
      const id = el.getAttribute("data-testid");
      const cls = el.getAttribute("class");
      const name = `${tag}${id ? `[data-testid=${id}]` : ""}${cls ? `.${cls.trim().split(/\s+/).join(".")}` : ""}`;
      rows.push({
        right: r.right,
        text: `${name} 右端 ${Math.round(r.right)}px・幅 ${Math.round(r.width)}px`,
      });
    }
    rows.sort((a, b) => b.right - a.right);
    return {
      doc: document.documentElement.scrollWidth,
      viewport,
      bodyScroll: shell?.scrollWidth ?? 0,
      bodyClient: shell?.clientWidth ?? 0,
      offenders: rows.slice(0, 10).map((x) => x.text),
    };
  });
}

// ページ全体と画面の中身（.shell-body）が、横にスクロールしないことを確かめる。落ちたときの説明に、はみ出した要素を出す。
export async function expectNoPageOverflow(page: Page) {
  const o = await measureOverflow(page);
  const message = `ページの幅 ${o.doc}px（表示の幅 ${o.viewport}px）・画面の中身の幅 ${o.bodyScroll}px（枠の幅 ${o.bodyClient}px）。はみ出した要素:\n${o.offenders.join("\n")}`;
  expect(o.doc <= o.viewport && o.bodyScroll <= o.bodyClient, message).toBe(
    true,
  );
}
