import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, it } from "vitest";

// #1761: ボタンの形を試作 v8 に寄せる。ボタンは丸く（試作の .st-actions button）、主のボタンは人の番の橙の塗り、
// 小さな「編集」の形（試作の .v3-edit）を共通の印で持つ。行の開閉のボタン（.open-toggle）は形を変えない。
const css = readFileSync(join(import.meta.dirname, "styles.css"), "utf8");
const DARK_AT = css.indexOf("@media (prefers-color-scheme: dark)");

// セレクタの行から始まる最初の規則の中身。
const rule = (selector: string): string => {
  const at = css.indexOf(`\n${selector} {`);
  expect(at, selector).toBeGreaterThanOrEqual(0);
  return css.slice(at, css.indexOf("}", at));
};

it("共通のボタンは丸く、余白と文字は変数を通す（試作: 4px 14px・13px）", () => {
  const base = rule("button");
  expect(base).toMatch(/border-radius:\s*var\(--radius-pill\)/);
  expect(base).toMatch(/padding:\s*var\(--space-1\) var\(--space-3-5\)/);
  expect(base).toMatch(/font-size:\s*var\(--text-md\)/);
});

it("主のボタン（.primary・送信）は人の番の橙で塗り、文字は太字", () => {
  const at = css.indexOf("button.primary,");
  expect(at).toBeGreaterThanOrEqual(0);
  const body = css.slice(at, css.indexOf("}", at));
  expect(body).toContain('button[type="submit"]');
  expect(body).toMatch(/background:\s*var\(--st-human\)/);
  expect(body).toMatch(/border-color:\s*var\(--st-human\)/);
  expect(body).toMatch(/color:\s*var\(--st-human-on\)/);
  expect(body).toMatch(/font-weight:\s*700/);
});

// WCAG の相対輝度とコントラスト比。
const hex = (scope: string, name: string): number[] => {
  const m = new RegExp(`${name}:\\s*#([0-9a-fA-F]{6})`).exec(scope);
  if (!m?.[1]) throw new Error(`${name} が見つからない`);
  const n = Number.parseInt(m[1], 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
};
const lum = (rgb: number[]) => {
  const [r = 0, g = 0, b = 0] = rgb.map((v) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a: number[], b: number[]) => {
  const [hi, lo] = [lum(a), lum(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
};

it("主のボタンの文字は、ライトでもダークでも橙の地に対してコントラスト比 4.5 以上", () => {
  expect(DARK_AT).toBeGreaterThan(0);
  for (const scope of [css.slice(0, DARK_AT), css.slice(DARK_AT)]) {
    expect(
      contrast(hex(scope, "--st-human"), hex(scope, "--st-human-on")),
    ).toBeGreaterThanOrEqual(4.5);
  }
});

it("小さな「編集」の形は丸く、文字は一段小さい（試作: 1px 10px・12px）", () => {
  const small = rule(".small-button");
  expect(small).toMatch(/border-radius:\s*var\(--radius-pill\)/);
  expect(small).toMatch(/padding:[^;]*var\(--space-2-5\)/);
  expect(small).toMatch(/font-size:\s*var\(--text-sm\)/);
});

it("承認の操作の中のボタンは共通の形を上書きしない（角・余白・枠を独自に持たない）", () => {
  for (const [at] of css.matchAll(/\n\.approval-control button \{[^}]*\}/g)) {
    expect(at).not.toMatch(/border-radius|padding|border:/);
  }
});

it("行の開閉のボタン（.open-toggle）の形は変えない", () => {
  const t = rule(".open-toggle");
  expect(t).toMatch(/padding:\s*0 var\(--space-2\)/);
  expect(t).toMatch(/border-radius:\s*var\(--radius-md\)/);
  expect(t).toMatch(/font-size:\s*var\(--text-sm\)/);
});
