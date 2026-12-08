import { readFileSync } from "node:fs";
import { join } from "node:path";
import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { OpenToggle } from "./OpenToggle.tsx";

// #1752: 行の中の開く／閉じるのボタンは 1 つの部品。大きさ・余白・位置は .open-toggle の 1 か所で決める。
it("閉じているときは「開く」、開いているときは「閉じる」。開閉の状態を aria-expanded で持つ", () => {
  const onToggle = vi.fn();
  const { rerender } = render(
    <OpenToggle open={false} onToggle={onToggle} data-testid="t" />,
  );
  const el = screen.getByTestId("t");
  expect(el.tagName).toBe("BUTTON");
  expect(el).toHaveAttribute("type", "button");
  expect(el).toHaveClass("open-toggle");
  expect(el).toHaveAttribute("aria-expanded", "false");
  expect(el.textContent).toBe("開く");
  fireEvent.click(el);
  expect(onToggle).toHaveBeenCalledTimes(1);
  rerender(<OpenToggle open onToggle={onToggle} data-testid="t" />);
  expect(screen.getByTestId("t")).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByTestId("t").textContent).toBe("閉じる");
});

it("閉じているときの語は差し替えられる（閉じる語は共通）", () => {
  const { rerender } = render(
    <OpenToggle
      open={false}
      onToggle={() => {}}
      openLabel="計画を開いて確かめる"
    />,
  );
  expect(screen.getByRole("button").textContent).toBe("計画を開いて確かめる");
  rerender(
    <OpenToggle open onToggle={() => {}} openLabel="計画を開いて確かめる" />,
  );
  expect(screen.getByRole("button").textContent).toBe("閉じる");
});

it("形（余白・文字・角）は変数を通し、開閉の印は語の外（::before）に置く", () => {
  const css = readFileSync(join(import.meta.dirname, "../styles.css"), "utf8");
  const at = css.indexOf(".open-toggle {");
  expect(at).toBeGreaterThanOrEqual(0);
  const base = css.slice(at, css.indexOf("}", at));
  expect(base).toMatch(/padding:[^;]*var\(--space-/);
  expect(base).toMatch(/font-size:\s*var\(--text-/);
  expect(base).toMatch(/border-radius:\s*var\(--radius-/);
  expect(css).toContain(".open-toggle::before");
  expect(css).toContain('.open-toggle[aria-expanded="true"]::before');
});
