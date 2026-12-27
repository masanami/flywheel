// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, beforeAll, expect, test } from "vitest";
import { verdict } from "./format.ts";
import { MethodForm } from "./improve.tsx";
import type { Method, Setup } from "./model.ts";
import { ProbeView } from "./run.tsx";

beforeAll(() => {
  HTMLDialogElement.prototype.showModal ||= () => {};
});
afterEach(cleanup);

test("追加検証は、通常想定する条件と耐性試験の仮定、未確認の範囲を分けて示す", () => {
  const p = { id: "V1", kind: "model", aim: "上限を超えない", why: "順序で変わる", normal: "2 者の取得", assumed: "途中の強制終了", uncovered: "3 者以上", impact: "二重に動く", minutes: 5, command: ["go", "test"] };
  render(createElement(ProbeView, { p }));
  for (const text of ["モデル検査: 上限を超えない", "通常想定する条件: 2 者の取得", "耐性試験の仮定（起きると確かめたものではない）: 途中の強制終了", "合格しても未確認の範囲: 3 者以上", "go test"]) {
    expect(screen.getByText(text)).toBeTruthy();
  }
});

test("動かせなかった追加検証を、合格と同じ言葉で示さない", () => {
  expect(verdict("probe", "unknown")).toBe("実施できていない");
  expect(verdict("probe", "fail")).toBe("性質が破れた");
  expect(verdict("probe", "pass")).toBeUndefined();
});

test("追加検証の選び方は、担当を変えずに保存できる", () => {
  const agent = { harness: "claude", model: "a", effort: "", minutes: 1 };
  const m: Method = { version: "v", name: "standard", title: "標準", purpose: "", develop: agent, accept: agent, review: agent, advise: agent, rework: 3, prompts: {} };
  const setup = { harnesses: [{ name: "claude" }] } as unknown as Setup;
  const sent: Record<string, unknown>[] = [];
  const send = async (b: Record<string, unknown>) => {
    sent.push(b);
    return undefined;
  };
  render(createElement(MethodForm, { m, setup, busy: false, close: () => {}, send }));
  fireEvent.click(screen.getByLabelText(/課題ごとに SV が選ぶ/, { selector: "input" }));
  fireEvent.submit(screen.getByText("新しい版として保存").closest("form") as HTMLFormElement);
  expect(sent).toEqual([{ action: "method", id: "standard", develop: agent, accept: agent, review: agent, advise: agent, verify: "sv" }]);
});
