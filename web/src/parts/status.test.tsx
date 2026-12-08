import { readFileSync } from "node:fs";
import { join } from "node:path";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ApiError } from "../api/error.ts";
import { LOADING_TEXT } from "../labels.ts";
import { ErrorText } from "./ErrorText.tsx";
import { Loading } from "./Loading.tsx";
import { UNKNOWN_ERROR_TEXT, errorMessage } from "./errorMessage.ts";

// #1731: 読み込み中と誤りの表示の共通の部品と、誤りの文の作り方（1 つだけ）。
describe("errorMessage", () => {
  it("ApiError は型の名前を付けず、本文だけを返す（画面に「ApiError: …」を出さない）", () => {
    const e = new ApiError("not_found", "課題が見つかりません", 404);
    expect(String(e)).toBe("ApiError: 課題が見つかりません");
    expect(errorMessage(e)).toBe("課題が見つかりません");
  });

  it("ふつうの Error も本文だけ、文字列はそのまま返す", () => {
    expect(errorMessage(new TypeError("Failed to fetch"))).toBe(
      "Failed to fetch",
    );
    expect(errorMessage("読めませんでした")).toBe("読めませんでした");
  });

  it("本文の無い誤り・文字列でない値は、決まった文にする", () => {
    expect(errorMessage(new Error(""))).toBe(UNKNOWN_ERROR_TEXT);
    expect(errorMessage({ code: 1 })).toBe(UNKNOWN_ERROR_TEXT);
    expect(errorMessage(undefined)).toBe(UNKNOWN_ERROR_TEXT);
    expect(errorMessage("")).toBe(UNKNOWN_ERROR_TEXT);
  });
});

describe("ErrorText", () => {
  it("誤りの文を role=alert で、誤りの色の印（error-text）を付けて出す", () => {
    render(
      <ErrorText
        error={new ApiError("bad", "読めませんでした", 500)}
        testId="x-error"
      />,
    );
    const el = screen.getByRole("alert");
    expect(el).toHaveTextContent("読めませんでした");
    expect(el).not.toHaveTextContent("ApiError");
    expect(el).toHaveClass("error-text");
    expect(el).toHaveAttribute("data-testid", "x-error");
  });

  it("label があれば「label: 本文」にする", () => {
    render(<ErrorText label="最近の完了を読み込めませんでした" error="x" />);
    expect(screen.getByRole("alert").textContent).toBe(
      "最近の完了を読み込めませんでした: x",
    );
  });
});

describe("Loading", () => {
  it("既定は共通の読み込み中の文、text で差し替えられる", () => {
    const { rerender } = render(<Loading />);
    expect(screen.getByText(LOADING_TEXT)).toHaveClass("loading-text");
    rerender(<Loading text="図を読み込み中..." />);
    expect(screen.getByText("図を読み込み中...")).toBeInTheDocument();
  });
});

it("誤りの印（error-text）は、誤りの色の変数で色を付ける", () => {
  const css = readFileSync(join(import.meta.dirname, "../styles.css"), "utf8");
  expect(css).toMatch(/\.error-text\s*\{[^}]*color:\s*var\(--board-error-fg\)/);
});
