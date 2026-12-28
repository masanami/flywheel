// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { BenchCard, BenchForm, rows, versionsOf } from "./bench.tsx";
import { board } from "./board.ts";
import { ImprovePage } from "./improve.tsx";
import { ScopeForm } from "./forms.tsx";
import { ChangeCard } from "./change.tsx";
import { lines } from "./diff.ts";
import type { Bench, Message, Request, Setup, State, Trial, TrialStats } from "./model.ts";
import { SettingsForm } from "./settings.tsx";

beforeEach(() => {
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true;
  };
});
afterEach(cleanup);

const none = { tokens: null, tokensUnknown: 0, cost: null, costUnknown: 0, calls: 0 };
const agent = (model: string) => ({ harness: "demo", model, effort: "", minutes: 5 });
const stats = (version: string, more: Partial<TrialStats> = {}): TrialStats => ({
  version, name: version, title: `方法 ${version}`, develop: agent(`dev-${version}`), review: agent("rev"), planned: 3, left: 0, live: 0, passed: 0, failed: 0, void: 0, stopped: 0, firstPass: 0, rework: 0, person: 0, graded: 0, findings: 0, harms: 0, span: null, tokens: null, cost: null, usage: none, ...more,
});
const trial = (n: number, version: string, outcome: string, more: Partial<Trial> = {}): Trial => ({ id: `B-1-T${n}`, n, version, nth: 1, outcome, stage: "", halt: "", reason: "", wait: "", rework: 0, person: false, findings: null, harms: 0, span: null, usage: none, active: [], startedAt: 1, endedAt: 2, ...more });
const bench = (more: Partial<Bench> = {}): Bench => ({
  id: "B-1", title: "境界値を直す", status: "ready",
  subject: { requestId: "R-1", issueId: "I-1", title: "境界値を直す", acceptance: "10 を許可する", base: "abcdef0123", refs: [], suite: { hash: "1234567890", cases: ["a", "b"] } },
  each: 2, grader: agent("rev"), tokenLimit: 0, notes: ["限界の説明"], createdAt: 1, total: 4,
  runs: [1, 2, 3, 4].map((n) => trial(n, n % 2 ? "a" : "b", "left")), stats: [stats("a"), stats("b")], usage: none, mock: true, ...more,
});
const method = (name: string) => ({ version: `${name}-1`, name, title: `方法 ${name}`, purpose: "", develop: agent("d"), accept: agent("d"), review: agent("r"), advise: agent("d"), rework: 1, prompts: {} });
const setup: Setup = { methods: [method("a"), method("b")], problems: [], harnesses: [{ name: "demo", ready: "", enforced: [], notEnforced: [] }], knowledge: "", fleet: "", confined: true };
const subject = { issueId: "I-1", title: "境界値", request: "要求", status: "done", why: "", base: "abc", refs: [], tests: 3, probes: 0, guidance: ["いまの動きを保つ"], allowed: [], endedAt: 1, acceptance: "10 を許可する" };
const state = (more: Partial<State> = {}) => ({ requests: [], issues: [], runs: [], activities: [], decisions: [], conversations: [], messages: [], slots: [], limits: [], settings: { revision: 1, mode: "auto", paused: false, method: "a", branch: "main", fullCheck: "", checkNetwork: false, allowUnconfined: false, refs: [], seen: 0 }, workspace: { name: "", demo: true, repo: "", dir: "", confined: true }, ...more }) as unknown as State;

test("題材・版・試行数を選んで固定するまで作れず、合計の試行数を示す", async () => {
  const send = vi.fn(async () => ({ ok: true }));
  const close = vi.fn();
  render(createElement(BenchForm, { s: state({ subjects: [subject, { ...subject, issueId: "I-2", title: "調べもの", why: "固定した受入テストがありません" }], versions: [{ version: "a-0", name: "a", title: "方法 a", develop: "d", review: "r", mock: true }] }), setup, send, busy: false, close }));
  const go = screen.getByRole("button", { name: "内容を固定して確認へ" }) as HTMLButtonElement;
  expect(go.disabled).toBe(true);
  expect(document.body.textContent).toContain("調べもの: 固定した受入テストがありません");
  const boxes = screen.getByRole("group", { name: /比べる開発方法の版/ }).querySelectorAll("input");
  expect(boxes.length).toBe(3); // いまの 2 つと、記録に残る以前の版
  fireEvent.click(boxes[0] as Element);
  expect(go.disabled).toBe(true);
  fireEvent.click(boxes[2] as Element);
  fireEvent.change(screen.getByLabelText("版ごとの試行数"), { target: { value: "3" } });
  expect(screen.getByRole("status").textContent).toContain("合わせて 6 回");
  fireEvent.click(screen.getByLabelText(/途中であなたが答えたこと/));
  fireEvent.click(go);
  await waitFor(() => expect(close).toHaveBeenCalled());
  expect(send).toHaveBeenCalledWith({ action: "bench", bench: { issueId: "I-1", versions: ["a-1", "a-0"], each: 3, tokenLimit: 0, guidance: true } });
});

test("開始の前に、固定した内容と合計を示し、開始と停止は利用者の操作だけで送る", () => {
  const send = vi.fn(async () => undefined);
  const { rerender } = render(createElement(BenchCard, { b: bench(), send, busy: false }));
  const text = () => document.body.textContent || "";
  expect(text()).toContain("まだ始まっていません");
  expect(text()).toContain("2 版 × 2 回の合わせて 4 回");
  expect(text()).toContain("受入条件: 10 を許可する");
  expect(text()).toContain("限界の説明");
  expect(screen.queryByRole("table")).toBeNull();
  expect(send).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "ベンチマークを開始（4 回の試行）" }));
  expect(send).toHaveBeenLastCalledWith({ action: "bench-start", id: "B-1" });
  rerender(createElement(BenchCard, { b: bench({ status: "running", wait: "通常の仕事を先に進めています" }), send, busy: false }));
  expect(text()).toContain("通常の仕事を先に進めています");
  fireEvent.click(screen.getByRole("button", { name: "ベンチマークを停止" }));
  expect(send).toHaveBeenLastCalledWith({ action: "bench-stop", id: "B-1" });
  rerender(createElement(BenchCard, { b: bench({ status: "stopped", reason: "利用者が止めました" }), send, busy: false }));
  expect(screen.queryByRole("button", { name: /開始|停止/ })).toBeNull(); // 止めたベンチマークは再開できない
});

test("見せない場所を塞げないハーネスがあれば、理由を示し、利用者が受け入れるまで開始も続行もできない", () => {
  const send = vi.fn(async () => undefined);
  const open = [{ harness: "codex", why: "効きませんでした" }];
  const { rerender } = render(createElement(BenchCard, { b: bench({ open }), send, busy: false }));
  const go = () => screen.getByRole("button", { name: /ベンチマークを開始/ }) as HTMLButtonElement;
  expect(document.body.textContent).toContain("codex: 効きませんでした");
  expect(go().disabled).toBe(true);
  fireEvent.click(screen.getByLabelText(/制限できないまま進めてよい/));
  fireEvent.click(go());
  expect(send).toHaveBeenLastCalledWith({ action: "bench-start", id: "B-1", exposed: true });
  // 動いている途中で別のハーネスを塞げなくなったら、前の受け入れでは進めない
  rerender(createElement(BenchCard, { b: bench({ status: "running", open: [...open, { harness: "claude", why: "無効" }], accepted: ["codex"] }), send, busy: false }));
  const next = screen.getByRole("button", { name: "受け入れて続ける" }) as HTMLButtonElement;
  expect(next.disabled).toBe(true);
  expect(document.body.textContent).toContain("claude が、元の課題の完成版");
  fireEvent.click(screen.getByLabelText(/制限できないまま進めてよい/));
  fireEvent.click(next);
  expect(send).toHaveBeenLastCalledWith({ action: "bench-start", id: "B-1", exposed: true });
  rerender(createElement(BenchCard, { b: bench({ status: "done", open, accepted: ["codex"], runs: [trial(1, "a", "passed", { exposed: true })] }), send, busy: false }));
  expect(screen.queryByRole("checkbox")).toBeNull();
  expect(document.body.textContent).toContain("あなたが受け入れました");
  expect(document.body.textContent).toContain("制限できないまま動かした処理があります");
});

test("任せる範囲の変更で、開発方法の指定と解除を送る", async () => {
  const send = vi.fn(async (_: Record<string, unknown>) => ({ ok: true }));
  const r = { id: "R-1", delegation: { version: 1, scope: "issue", exclusions: "", protected: [], tokenLimit: 0, ask: false, method: "a" } } as unknown as Request;
  render(createElement(ScopeForm, { s: state(), r, send, busy: false, close: vi.fn(), methods: setup.methods }));
  const box = screen.getByLabelText("開発方法") as HTMLSelectElement;
  expect(box.value).toBe("a");
  for (const method of ["b", ""]) {
    fireEvent.change(box, { target: { value: method } });
    fireEvent.click(screen.getByRole("button", { name: "範囲を変更" }));
    await waitFor(() => expect(send).toHaveBeenLastCalledWith(expect.objectContaining({ action: "scope", id: "R-1", method })));
  }
});

test("改善の画面にベンチマークがあり、終わった課題が無くても作り方が分かる。作る画面はそこから開く", () => {
  const page = (s: State) => createElement(ImprovePage, { s, send: vi.fn(), busy: false, consult: vi.fn(), setup });
  const { rerender } = render(page(state({ improve: [], candidates: [] })));
  expect(screen.getByRole("heading", { name: "ベンチマーク" })).toBeTruthy();
  expect(document.body.textContent).toContain("課題が終わると、その課題を題材に選べます");
  rerender(page(state({ improve: [], candidates: [], subjects: [subject], benches: [bench()] })));
  expect(screen.getByRole("region", { name: "ベンチマーク 境界値を直す" })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "ベンチマークを作る" }));
  expect(screen.getByRole("dialog", { name: "ベンチマークを作る" })).toBeTruthy();
  expect((screen.getByLabelText("題材にする実課題") as HTMLSelectElement).value).toBe("I-1");
});

test("比較は件数を添え、失敗を隠さず、未計測を 0 と示さない", () => {
  const spent = { tokens: null, tokensUnknown: 4, cost: null, costUnknown: 4, calls: 4 };
  const get = (s: TrialStats) => Object.fromEntries(rows(s).map(([k, ...v]) => [k, v.join(" ")]));
  const a = get(stats("a", { planned: 5, passed: 1, failed: 2, void: 1, stopped: 1, person: 2, usage: spent, span: { n: 3, mid: 2000, min: 1000, max: 3000 } }));
  expect(a["成功 / 失敗"]).toBe("1 / 2 件 予定 5 件・判定できず 1・停止 1");
  expect(a["成功の割合"]).toBe("33% 判定できた 3 件のうち 1 件");
  expect(a["トークンの中央値"]).toBe("未計測 ");
  expect(a["トークンの合計"]).toContain("未計測");
  expect(a["共通の評価の指摘"]).toBe("未評価 ");
  expect(a["処理時間の中央値"]).toContain("計測できた 3 件");
  expect(get(stats("b", { left: 3 }))["成功の割合"]).toBe("— 判定できた 0 件のうち 0 件");
  render(createElement(BenchCard, { b: bench({ status: "done", runs: [trial(1, "a", "passed"), trial(2, "b", "failed", { halt: "rework", reason: "直す回数の上限\n詳しい出力" })], stats: [stats("a", { passed: 1 }), stats("b", { failed: 1 })] }), send: vi.fn(), busy: false }));
  expect(document.body.textContent).toContain("差し戻しの上限に達した: 直す回数の上限");
  expect(document.body.textContent).toContain("差があるとは、まだ言い切れません");
});

test("動いているベンチマークを、実際の仕事と分けて示す", () => {
  const b = board(state({ benches: [bench({ status: "running", runs: [trial(1, "a", "live", { active: ["develop"] })] }), bench({ id: "B-2" })] }));
  expect(b.items.map((i) => [i.title, i.href, i.procs.length])).toEqual([["ベンチマーク: 境界値を直す", "#stats", 1]]); // 開始前は、動きではない
  expect(versionsOf(state(), setup).every((v) => v.now)).toBe(true);
});

test("変更案は差分を見せ、採否は利用者の操作だけで送る。決めた後は選べない", () => {
  const send = vi.fn(async () => undefined);
  const c = { path: "methods/a/develop.md", body: "一\n二改\n三\n", before: "一\n二\n三\n", reason: "根拠は 3 件", status: "open" };
  const m = { id: "M-2" } as Message;
  const { rerender } = render(createElement(ChangeCard, { m, c, send, busy: false }));
  expect([...document.querySelectorAll(".minus, .plus")].map((x) => x.textContent)).toEqual(["-二", "+二改"]);
  expect(document.body.textContent).toContain("根拠は 3 件");
  fireEvent.click(screen.getByRole("button", { name: "見送る" }));
  expect(send).toHaveBeenLastCalledWith({ action: "change-decline", id: "M-2" });
  fireEvent.click(screen.getByRole("button", { name: "採用する" }));
  expect(send).toHaveBeenLastCalledWith({ action: "change-adopt", id: "M-2" });
  rerender(createElement(ChangeCard, { m, c: { ...c, status: "adopted" }, send, busy: false }));
  expect(screen.queryByRole("button", { name: "採用する" })).toBeNull();
  expect(document.body.textContent).toContain("採用済み");
});

test("差分は、変わらない行を省き、増減した行をすべて残す", () => {
  const long = Array.from({ length: 20 }, (_, n) => `${n}`);
  const got = lines(`${long.join("\n")}\n`, `${long.map((x) => (x === "10" ? "十" : x)).join("\n")}\n末尾\n`).split("\n");
  expect(got.filter((l) => /^[-+]/.test(l))).toEqual(["-10", "+十", "+末尾"]);
  expect(got.filter((l) => l === " …").length).toBeGreaterThan(0);
  expect(lines("", "新しい\n")).toBe("+新しい");
  expect(lines("同じ\n", "同じ\n").includes("+")).toBe(false);
});

test("設定で、開発方法を SV が選ぶかを切り替えられる", async () => {
  const send = vi.fn(async (_: Record<string, unknown>) => ({ ok: true }));
  render(createElement(SettingsForm, { s: state(), send, busy: false, close: vi.fn(), setup }));
  const box = screen.getByLabelText(/実績とベンチマークの結果から SV が選ぶ/) as HTMLInputElement;
  expect(box.checked).toBe(false);
  fireEvent.click(box);
  fireEvent.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(send).toHaveBeenCalled());
  expect((send.mock.calls[0]?.[0] as { settings: { chooseMethod: boolean } }).settings.chooseMethod).toBe(true);
});
