// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, expect, test } from "vitest";
import { DecisionCard } from "./decisions.tsx";
import type { Ctx, Decision, Issue, Request, State } from "./model.ts";
import { RequestPage } from "./work.tsx";

afterEach(cleanup);

const d: Decision = {
  id: "D-1", kind: "stuck", requestId: "R-1", issueId: "I-1", question: "指摘が 1 件残っています。どう進めますか？", why: "F1 甲", recommend: "approve", reason: "SV の理由", alternative: "", impact: "",
  options: [{ id: "approve", label: "もう一度任せる", effect: "続ける" }, { id: "accept-risk", label: "残存リスクを受け入れて完了", effect: "版を変えない" }, { id: "reject", label: "見送る", effect: "取り下げる" }],
  revision: "abcdef1234567890", status: "open", answer: "", note: "", createdAt: 1,
};
const r: Request = { id: "R-1", title: "仕事", body: "", status: "achieved", priority: 0, plan: false, planned: false, delegation: null, paused: false, conditions: null, assess: false, createdAt: 1 };
const issue: Issue = { id: "I-1", requestId: "R-1", title: "仕事", body: "", acceptance: "", status: "done", size: "S", points: 1, sizeBy: "ai", dependsOn: null, origin: "user", revision: "abcdef1234567890", wait: "", merged: false };
const ctx = (issues: Issue[], sent: unknown[] = []): Ctx => ({
  s: { requests: [r], issues, runs: [], activities: [], decisions: [], events: [], settings: { mode: "auto" } } as unknown as State,
  send: async (b) => void sent.push(b), busy: false, consult: () => {},
});

test("残存リスクの受け入れは推奨と分けて示し、押したときだけその判断に答える", () => {
  const sent: unknown[] = [];
  render(createElement(DecisionCard, { d, ...ctx([], sent) }));
  expect(within(screen.getByRole("button", { name: /残存リスク/ })).queryByText("推奨")).toBeNull();
  expect(screen.getByText("SV の理由")).toBeTruthy();
  expect(screen.getByText("abcdef12")).toBeTruthy();
  expect(screen.getByText("F1 甲").className).toBe("pre"); // 高さを抑えて続きを隠さない
  expect(sent).toEqual([]);
  fireEvent.click(screen.getByRole("button", { name: /残存リスク/ }));
  expect(sent).toEqual([{ action: "answer", id: "D-1", answer: "accept-risk", note: "" }]);
});

test("SV の推奨が無い判断では、どの選択肢も推奨と示さない", () => {
  render(createElement(DecisionCard, { d: { ...d, recommend: "", reason: "SV の推奨はありません。" }, ...ctx([]) }));
  expect(screen.queryByText("推奨")).toBeNull();
  expect(screen.queryByText("推奨の根拠")).toBeNull();
  expect(screen.getByText("SV の推奨はありません。")).toBeTruthy();
});

test("受け入れた完了は、通常の完了と区別して版・指摘・判断を示す", () => {
  const accepted = { decision: "D-1", revision: "abcdef1234567890", by: "user", note: "社内だけ", at: 1, risks: [{ id: "F1", title: "甲", where: "a.py:1", condition: "空の入力", impact: "止まる", reason: "直す方がよい", by: "sv" }] };
  const { unmount } = render(createElement(RequestPage, { r, methods: [], ...ctx([{ ...issue, accepted }]) }));
  const box = within(screen.getByRole("region", { name: "受け入れた残存リスク" }));
  for (const text of [/D-1.*社内だけ/, /空の入力/, /止まる/, /直す方がよい/, "甲", "abcdef12"]) expect(box.getByText(text)).toBeTruthy();
  expect(screen.getByText("完了（残存リスクあり）")).toBeTruthy();
  unmount();
  render(createElement(RequestPage, { r, methods: [], ...ctx([issue]) }));
  expect(screen.queryByText(/残存リスク/)).toBeNull();
});
