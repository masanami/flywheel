import { render, waitFor } from "@testing-library/react";
import { expect, it } from "vitest";
import { Markdown } from "../markdown/Markdown.tsx";
import { decisionsHref } from "./flywheelHref.ts";

const SENTENCE =
  "代わりに決めたことが 3 件あります。急ぎではないので、時間のあるときに[任せた判断](#/a/tom/decisions)で確かめてください。";

function chat(text: string, agent = "tom") {
  return render(
    <Markdown text={text} mapHref={(u) => decisionsHref(agent, u)} />,
  ).container;
}

// 対話の欄の文のリンクを押すと「任せた判断」の一覧へ移る（同じタブ・画面内の行き先）
it("flywheel の文の「任せた判断」は、一覧への同じタブのリンクになる", () => {
  const a = chat(SENTENCE).querySelector("a");
  expect(a?.textContent).toBe("任せた判断");
  expect(a?.getAttribute("href")).toBe("#/a/tom/decisions");
  expect(a?.getAttribute("target")).toBeNull();
});

it("リンクを押すとハッシュが一覧の行き先に変わる", async () => {
  window.location.hash = "#/a/tom/waiting";
  chat(SENTENCE).querySelector("a")?.click();
  await waitFor(() => expect(window.location.hash).toBe("#/a/tom/decisions"));
});

it.each([
  "[x](#/a/other/decisions)",
  "[x](#/a/tom/settings)",
  "[x](#/a/tom/decisions/../x)",
  "[x](javascript:alert(1))",
])("%s はリンクにしない", (text) => {
  expect(chat(text).querySelector("a")).toBeNull();
});
