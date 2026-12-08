import { readFileSync } from "node:fs";
import { join } from "node:path";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { TAG_TONES, Tag } from "./Tag.tsx";

// #1728: 札（小さな印）は 1 つの部品。形は .tag、色は 5 つの種類（data-tone）だけで決める。
describe("Tag", () => {
  it("既定は無色。.tag と、画面ごとの名前のクラスを両方持つ", () => {
    render(<Tag className="status-pill">完了</Tag>);
    const el = screen.getByText("完了");
    expect(el.tagName).toBe("SPAN");
    expect(el).toHaveClass("tag", "status-pill");
    expect(el).toHaveAttribute("data-tone", "plain");
  });

  it("色の種類を選べ、試験の印や title などの属性はそのまま渡る", () => {
    render(
      <Tag tone="human" data-testid="mark" title="説明" data-kind-group="x">
        人の番
      </Tag>,
    );
    const el = screen.getByTestId("mark");
    expect(el).toHaveAttribute("data-tone", "human");
    expect(el).toHaveAttribute("title", "説明");
    expect(el).toHaveAttribute("data-kind-group", "x");
    expect(el).toHaveClass("tag");
  });

  // #1762: 種類の札（あなた待ちの完了確認・問い・計画の承認・提案）は塗りの形。既定は枠の形のまま。
  it("fill を付けると塗りの形の印（data-fill）が付き、付けなければ付かない", () => {
    render(
      <>
        <Tag tone="confirm" fill>
          完了確認
        </Tag>
        <Tag tone="human">人の番</Tag>
      </>,
    );
    expect(screen.getByText("完了確認")).toHaveAttribute("data-fill", "true");
    expect(screen.getByText("人の番")).not.toHaveAttribute("data-fill");
  });
});

describe("札の CSS", () => {
  const css = readFileSync(join(import.meta.dirname, "../styles.css"), "utf8");
  const rule = (selector: string) => {
    const at = css.indexOf(`${selector} {`);
    expect(at, selector).toBeGreaterThanOrEqual(0);
    return css.slice(at, css.indexOf("}", at));
  };

  // #1752: 停止・不明（仕事の状態の区分）と完了確認（あなた待ちの区分）を足した。
  it("色の種類は 無色・人の番・AI・動いている・誤り・停止・不明・完了確認 の 8 つ", () => {
    expect(TAG_TONES).toEqual([
      "plain",
      "human",
      "ai",
      "live",
      "error",
      "stopped",
      "unknown",
      "confirm",
    ]);
  });

  it("どの色の種類も、状態色の変数で色を付ける", () => {
    const vars: Record<string, string> = {
      human: "--st-human",
      ai: "--st-ai",
      live: "--activity-live-",
      error: "--board-error-fg",
      stopped: "--st-stopped",
      unknown: "--st-unknown",
      confirm: "--st-confirm",
    };
    for (const [tone, v] of Object.entries(vars)) {
      expect(rule(`.tag[data-tone="${tone}"]`), tone).toContain(`var(${v}`);
    }
  });

  // 形の規則は「.tag,\n.status-pill {」（まだ Tag にしていない札と共有）
  it("形（余白・文字・角）は変数を通す", () => {
    const base = rule(".status-pill");
    expect(base).toMatch(/padding:[^;]*var\(--space-/);
    expect(base).toMatch(/font-size:\s*var\(--text-/);
    expect(base).toMatch(/border-radius:\s*var\(--radius-/);
  });

  // #1762: 塗りの形（試作 v8 の種類の札）。色の地に白の太字・角 4px。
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
  const FILL_TONES = ["plain", "human", "ai", "confirm"] as const;

  it("塗りの形は 白の太字・角は --radius-sm で、文字の色も変数を通す", () => {
    const base = rule(".tag[data-fill]");
    expect(base).toMatch(/color:\s*var\(--st-fill-fg\)/);
    expect(base).toMatch(/font-weight:\s*700/);
    expect(base).toMatch(/border-radius:\s*var\(--radius-sm\)/);
    expect(base).toMatch(/padding:[^;]*var\(--space-/);
  });

  it("塗りの色は 無色寄り・人の番・AI・完了確認 の 4 つで、塗り用の変数を地に使う", () => {
    for (const tone of FILL_TONES) {
      expect(rule(`.tag[data-fill][data-tone="${tone}"]`), tone).toContain(
        `background: var(--st-${tone}-fill)`,
      );
    }
  });

  it("塗りの地は、明るい配色でも暗い配色でも、白い文字との対比が 4.5 以上", () => {
    expect(DARK_AT).toBeGreaterThan(0);
    for (const [name, scope] of Object.entries({
      light: css.slice(0, DARK_AT),
      dark: css.slice(DARK_AT),
    })) {
      const fg = hex(scope, "--st-fill-fg");
      for (const tone of FILL_TONES) {
        expect(
          contrast(fg, hex(scope, `--st-${tone}-fill`)),
          `${name}: ${tone}`,
        ).toBeGreaterThanOrEqual(4.5);
      }
    }
  });
});
