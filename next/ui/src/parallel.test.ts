// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, expect, test } from "vitest";
import { DecisionCard } from "./decisions.tsx";
import type { Ctx, Decision, Request, State } from "./model.ts";
import { RequestPage } from "./work.tsx";

afterEach(cleanup);

const d: Decision = {
  id: "D-1", kind: "conflict", requestId: "R-2", other: "R-1", issueId: "", question: "「乙」と、並行している「甲」の条件は同時に満たせません。どう進めますか？", why: "決める点: どちらを残すか", recommend: "", reason: "", alternative: "", impact: "",
  options: [{ id: "revise", label: "この要求の条件を書いて改める", effect: "" }, { id: "keep", label: "この要求の条件のまま進める", effect: "" }], revision: "", status: "open", answer: "", note: "", createdAt: 1,
};
const request = (id: string, title: string, x: Partial<Request> = {}): Request => ({ id, title, body: "", status: "adopted", priority: 0, plan: true, planned: true, delegation: null, paused: false, conditions: null, assess: false, createdAt: 1, ...x });
const other = request("R-1", "甲");
const own = request("R-2", "乙", { adjusted: [{ requestId: "R-1", note: "同じ追記は任せます。" }] });
const requests = [other, own];
const ctx = (sent: unknown[] = []): Ctx => ({
  s: { requests, issues: [], runs: [], activities: [], decisions: [d], events: [], settings: { mode: "auto" } } as unknown as State,
  send: async (b) => void sent.push(b), busy: false, consult: () => {},
});

test("条件を改める回答は、補足に条件を書くまで送らない", () => {
  const sent: unknown[] = [];
  render(createElement(DecisionCard, { d, ...ctx(sent) }));
  fireEvent.click(screen.getByRole("button", { name: /書いて改める/ }));
  expect(sent).toEqual([]);
  expect(screen.getByRole("alert").textContent).toContain("改める条件");
  fireEvent.change(screen.getByRole("textbox"), { target: { value: "社内だけに限る" } });
  fireEvent.click(screen.getByRole("button", { name: /書いて改める/ }));
  expect(sent).toEqual([{ action: "answer", id: "D-1", answer: "revise", note: "社内だけに限る" }]);
});

test("尋ねた側には判断と調整を、相手の側には進め方を決める先を示す", () => {
  const { unmount } = render(createElement(RequestPage, { r: own, methods: [], ...ctx() }));
  expect(screen.getByRole("region", { name: /判断依頼/ })).toBeTruthy();
  expect(screen.getByRole("region", { name: "並行する仕事との調整" }).textContent).toContain("甲: 同じ追記は任せます。");
  unmount();
  render(createElement(RequestPage, { r: other, methods: [], ...ctx() }));
  expect(screen.queryByRole("region", { name: /判断依頼/ })).toBeNull();
  expect(screen.getByRole("link", { name: /進め方を決める/ }).getAttribute("href")).toBe("#work/R-2");
});
