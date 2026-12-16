import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import {
  PRIORITY_FILL_IDS,
  priorityBlocks,
  splitPriorities,
} from "./priorities.ts";

// #1768: 優先度の節の本文を、1 行 1 箱の行と、リストの外の文に分ける。
describe("priorityBlocks", () => {
  it("リストの行は P の番号・本文・続きの行（補足）に分け、頭の「**P0**:」は本文から外す", () => {
    expect(
      priorityBlocks("- **P0**: 壊れているもの\n  すぐ着手する\n- P2：改善"),
    ).toEqual([
      {
        kind: "rows",
        rows: [
          { id: "P0", text: "壊れているもの", note: "すぐ着手する" },
          { id: "P2", text: "改善", note: "" },
        ],
        raw: expect.any(String),
      },
    ]);
  });

  it("P で始まらない行は番号なし、リストの外の文は書かれたまま、順も保つ", () => {
    expect(
      priorityBlocks("前置き\n\n- **P1**: 重点\n- 補足\n\n後書き"),
    ).toEqual([
      { kind: "text", text: "前置き" },
      {
        kind: "rows",
        rows: [
          { id: "P1", text: "重点", note: "" },
          { id: null, text: "補足", note: "" },
        ],
        raw: expect.any(String),
      },
      { kind: "text", text: "後書き" },
    ]);
  });
});

describe("splitPriorities", () => {
  it("番号を持つ行があれば、リストの外の文と番号の無いリストを書かれた順に前置きへ入れ、番号を持つリストだけ本文に残す", () => {
    const r = splitPriorities(
      "前置き\n\n- 補足だけの一覧\n\n後書き\n\n- **P0**: 重点\n- 補足行",
    );
    expect(r.plain).toBeNull();
    expect(r.blocks).toHaveLength(1);
    expect(r.preface).toBe("前置き\n\n- 補足だけの一覧\n\n後書き");
  });

  it("番号を持つ行が 1 つも無ければ、前置きは空で、本文を Markdown のまま返す", () => {
    const body = "前置き\n\n- 番号の無い行";
    expect(splitPriorities(body)).toEqual({
      blocks: [],
      preface: "",
      plain: body,
    });
  });
});

describe("優先度の札の色", () => {
  const css = readFileSync(
    join(import.meta.dirname, "../../styles.css"),
    "utf8",
  );
  const DARK_AT = css.indexOf("@media (prefers-color-scheme: dark)");
  const hex = (scope: string, name: string) => {
    const m = new RegExp(`${name}:\\s*#([0-9a-fA-F]{6})`).exec(scope);
    if (!m?.[1]) throw new Error(`${name} が見つからない`);
    return m[1];
  };
  const luminance = (h: string) => {
    const [r, g, b] = [0, 2, 4].map((i) => {
      const c = Number.parseInt(h.slice(i, i + 2), 16) / 255;
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * (r ?? 0) + 0.7152 * (g ?? 0) + 0.0722 * (b ?? 0);
  };
  const contrast = (a: string, b: string) => {
    const [x, y] = [luminance(a), luminance(b)].sort((p, q) => q - p);
    return ((x ?? 0) + 0.05) / ((y ?? 0) + 0.05);
  };

  it("P0〜P4 は、それぞれの塗りの変数を地と枠に使う", () => {
    expect(PRIORITY_FILL_IDS).toEqual(["P0", "P1", "P2", "P3", "P4"]);
    for (const id of PRIORITY_FILL_IDS) {
      const sel = `.tag[data-fill][data-priority="${id}"] {`;
      const at = css.indexOf(sel);
      expect(at, id).toBeGreaterThan(0);
      const rule = css.slice(at, css.indexOf("}", at));
      const v = `--prio-${id.toLowerCase()}-fill`;
      expect(rule).toContain(`background: var(${v})`);
      expect(rule).toContain(`border-color: var(${v})`);
    }
  });

  it("塗りの地は、明るい配色でも暗い配色でも、白い文字との対比が 4.5 以上", () => {
    expect(DARK_AT).toBeGreaterThan(0);
    for (const [name, scope] of Object.entries({
      light: css.slice(0, DARK_AT),
      dark: css.slice(DARK_AT),
    })) {
      const fg = hex(scope, "--st-fill-fg");
      for (const id of PRIORITY_FILL_IDS) {
        expect(
          contrast(fg, hex(scope, `--prio-${id.toLowerCase()}-fill`)),
          `${name}: ${id}`,
        ).toBeGreaterThanOrEqual(4.5);
      }
    }
  });
});
