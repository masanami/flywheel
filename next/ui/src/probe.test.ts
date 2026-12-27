// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, beforeAll, expect, test } from "vitest";
import { verdict } from "./format.ts";
import { MethodForm } from "./improve.tsx";
import type { Method, Setup } from "./model.ts";
import { ProbeView, Report } from "./run.tsx";
import { stepsOf } from "./work.tsx";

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
  expect(verdict("probe", "fail")).toContain("検査自体の失敗か");
  expect(verdict("probe", "pass")).toBeUndefined();
});

test("選んだ追加検証が全部終わるまで、合格と示さない", () => {
  const e = (kind: string, verdict: string, probes: number) => ({ kind, verdict, revision: "r", summary: "", current: true, probes: Array(probes).fill({ kind: "model", aim: "" }) });
  const step = (active: string[], ...done: string[]) => stepsOf({ active, evidence: [e("pick", "chosen", 2), ...done.map((v) => e("probe", v, 1))] }).find((x) => x.k === "probe");
  for (const active of [[], ["probe"]]) {
    expect(step(active, "pass")).toMatchObject({ e: undefined, active: active.length > 0, part: "2 件中 1 件が終了" });
    expect(step(active)?.e).toBeUndefined();
  }
  expect(step([], "fail")?.e?.verdict).toBe("fail");
  expect(step([], "unknown", "pass")?.e?.verdict).toBe("unknown");
  expect(step([], "pass", "pass")).toMatchObject({ e: { verdict: "pass" }, part: "" });
  expect(stepsOf({ active: [], evidence: [e("pick", "plain", 0)] }).some((x) => x.k === "probe")).toBe(false);
});

test("選んだときに想定した害を、起きると確かめた害として示さない", () => {
  render(createElement(Report, { f: { title: "甲", where: "a", touches: ["loss", "secret"], supposed: ["loss"] } }));
  expect(screen.getByText("起きると確かめた害: 情報の混入")).toBeTruthy();
  expect(screen.getByText(/^選んだときに想定した害.*まだ確かめていない）: データの消失$/)).toBeTruthy();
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
