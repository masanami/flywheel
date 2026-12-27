// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, expect, test } from "vitest";
import { DecisionCard } from "./decisions.tsx";
import type { Decision, State } from "./model.ts";
import { RequestPage } from "./work.tsx";

afterEach(cleanup);

const request = { id: "R-1", title: "仕事", body: "", status: "achieved", conditions: [], delegation: null, plan: false, planned: false, paused: false };
const breach = { id: "F1", title: "すぐに着手と出る", condition: "停止中に開く", remaining: "表示だけが食い違う", reported: true, admitted: true, outcome: "later", reason: "起動は止まっている", by: "sv", revision: "abcdef1234567890", judge: "V-1" };
const issue = { id: "I-1", requestId: "R-1", title: "仕事", body: "", acceptance: "", status: "done", size: "S", points: 1, sizeBy: "ai", dependsOn: null, origin: "user", revision: "abcdef1234567890", wait: "", merged: false };
const ctx = (issues: unknown[]) => ({
  s: { settings: {}, requests: [request], issues, runs: [], decisions: [], candidates: [], activities: [], events: [], messages: [], conversations: [] } as unknown as State,
  send: async () => undefined,
  busy: false,
  consult: () => {},
});

test("受入条件の指摘を残した完了は、通常の完了と区別し、出荷の許可ではないと示す", () => {
  const page = (i: unknown) => render(createElement(RequestPage, { r: request as never, methods: [], ...ctx([i]) }));
  page({ ...issue, breaches: [breach] });
  expect(screen.getByText("完了（受入条件の指摘あり）")).toBeTruthy();
  expect(screen.getByText("残る影響: 表示だけが食い違う")).toBeTruthy();
  expect(screen.getByText(/SV も違反と認めた/)).toBeTruthy();
  expect(screen.getByText(/出荷の許可ではありません/)).toBeTruthy();
  cleanup();
  page(issue);
  expect(screen.queryByText(/受入条件の指摘/)).toBeNull();
});

test("判断カードは、規則で止めた指摘を SV の推奨に見せない", () => {
  const d = {
    id: "D-1",
    kind: "finding",
    requestId: "R-1",
    status: "open",
    question: "今回直しますか？",
    why: "Flywheel の規則: 甲\nSV の見解: 後で直す。乙",
    recommend: "",
    reason: "規則の説明",
    alternative: "",
    impact: "",
    options: [
      { id: "approve", label: "今回直す", effect: "" },
      { id: "later", label: "後で直す", effect: "" },
    ],
    revision: "",
    createdAt: 1,
  } as unknown as Decision;
  render(createElement(DecisionCard, { d, ...ctx([issue]) }));
  expect(screen.queryByText("推奨")).toBeNull();
  expect(screen.queryByText("推奨の根拠")).toBeNull();
  expect(screen.getByText("Flywheel の規則")).toBeTruthy();
});
