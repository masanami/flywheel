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
});
