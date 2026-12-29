// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { limits } from "./format.ts";
import { LatestPanel, Marks, reflectNote } from "./latest.tsx";
import type { Candidate, Flaw, Issue, Latest, Run, State } from "./model.ts";
import { stepsOf, WorkPage } from "./work.tsx";

const send = vi.fn(async () => ({ ok: true }));
beforeEach(() => {
  HTMLDialogElement.prototype.showModal = vi.fn();
});
afterEach(() => {
  cleanup();
  send.mockClear();
});

const version = (n: number, x = {}) => ({ n, revision: `${n}`.repeat(12), kind: n === 1 ? "start" : "issue", source: "s", title: `成果${n}`, check: "make unit", tookMs: 2000, files: 1, lines: 3, at: 1, ...x });
const latest = (x: Partial<Latest> = {}): Latest => ({
  on: true, head: version(5), versions: [version(5), version(4)], total: 5, joining: [], accept: [], incoming: null, unsure: [], review: { version: 3, at: 1, running: false, versions: 2, files: 2, lines: 6 }, flaws: [],
  release: { checked: 3, next: 0, holds: [], landed: 0, wait: "" }, landings: [], ...x,
});
const issue = (id: string, x: Partial<Issue> = {}) => ({ id, requestId: `Q-${id}`, title: `課題${id}`, status: "running", merged: false, ...x }) as Issue;
const state = (l: Partial<Latest>, x: Partial<State> = {}, settings = {}) =>
  ({ requests: [], issues: [], runs: [], activities: [], decisions: [], candidates: [], latest: latest(l), settings: { branch: "main", fullCheck: "make test", ...settings }, workspace: { repo: "/repo" }, ...x }) as unknown as State;
const show = (s: State) => render(createElement(LatestPanel, { s, send, busy: false, consult: vi.fn() }));
const text = () => screen.getByRole("region", { name: "最新版と出荷" }).textContent || "";

test("受入待ちの版が先頭にあるとき、待つ理由と、次に検証する版、レビュー後の変更量が分かる", () => {
  show(state({ accept: ["A"], release: { checked: 0, next: 3, holds: [{ version: 4, issueId: "A", kind: "accept", text: "「課題A」が受入の合格を待っています" }], landed: 0, wait: "" } }, { issues: [issue("A")] }));
  expect(text()).toContain("「課題A」が受入の合格を待っています（版 4 から）");
  expect(text()).toContain("次は版 3 を検証します");
  expect(text()).toContain("その後の変更: 2 版・2 ファイル・6 行");
  fireEvent.click(screen.getByRole("button", { name: "いま検証する" }));
  expect(send).toHaveBeenCalledWith({ action: "candidate", retry: false });
});

test("自動反映は、反映先と書き込まない範囲を確かめてから許可し、いつでもやめられる", async () => {
  const s = state({});
  expect(reflectNote(s)).toContain("許可していません");
  const v = show(s);
  fireEvent.click(screen.getByRole("button", { name: "枝への自動反映を許可する" }));
  expect(send).not.toHaveBeenCalled();
  const dialog = screen.getByLabelText("枝への自動反映を許可する");
  expect(dialog.textContent).toContain("リポジトリ: /repo\n枝: main");
  expect(dialog.textContent).toContain("push はあなたが行います");
  fireEvent.click(within(dialog).getByText("枝への自動反映を許可する", { selector: "button" }));
  await waitFor(() => expect(send).toHaveBeenCalledWith({ action: "reflect", answer: "allow" }));
  v.unmount();
  show(state({ release: { checked: 5, next: 0, holds: [], landed: 4, wait: "main に未コミットの変更があります" } }, {}, { reflect: { repo: "/repo", branch: "main", at: 1 } }));
  expect(text()).toContain("待っています: main に未コミットの変更があります");
  fireEvent.click(screen.getByRole("button", { name: "自動反映をやめる" }));
  expect(send).toHaveBeenLastCalledWith({ action: "reflect", answer: "stop" });
});

test("回帰テストを決めるまで、自動反映を許可できない", () => {
  show(state({}, {}, { fullCheck: "" }));
  expect((screen.getByRole("button", { name: "枝への自動反映を許可する" }) as HTMLButtonElement).disabled).toBe(true);
  expect(text()).toContain("先に「設定」");
});

test("出荷を止める問題は、元の課題と修正の状況を示し、理由を書いたときだけ不問にできる", () => {
  const flaw = { id: "F-1", finding: { title: "保存で消える", where: "a.go:1", condition: "二重に保存", impact: "データを失う" }, action: "fix", grave: true, since: 4, seen: 5, issueId: "A", fixId: "B", reason: "確かめた", status: "open", actual: true, at: 1 } as Flaw;
  show(state({ flaws: [flaw] }, { issues: [issue("A", { status: "done" }), issue("B")] }));
  const t = text();
  for (const want of ["出荷を止めている", "発生条件: 二重に保存", "課題A", "課題B", "害が起きると確かめた"]) expect(t).toContain(want);
  fireEvent.click(screen.getByText("出荷を止めないと決める"));
  const go = screen.getByText("この問題では出荷を止めない") as HTMLButtonElement;
  expect(go.disabled).toBe(true);
  fireEvent.change(screen.getByLabelText(/止めないと決めた理由/), { target: { value: "使わない機能" } });
  fireEvent.click(go);
  expect(send).toHaveBeenCalledWith({ action: "flaw", id: "F-1", answer: "dismiss", note: "使わない機能" });
});

test("反映済みか決められない成果と、取り込めない元の枝の変更は、理由と選べる操作を示す", () => {
  show(state({ unsure: ["A"], incoming: { revision: "abcdef123456", state: "unsure", reason: "枝の履歴が書き換わりました" } }, { issues: [issue("A", { status: "done", stand: { state: "unsure", head: "h", basis: "一部だけ一致します", by: "flywheel" } })] }));
  expect(screen.getByRole("group", { name: "反映済みかの確認" }).textContent).toContain("一部だけ一致します");
  fireEvent.click(screen.getByText("まだ反映されていない"));
  expect(send).toHaveBeenLastCalledWith({ action: "stand", id: "A", answer: "absent" });
  expect(screen.queryByText("両立させる課題を加える")).toBeNull();
  fireEvent.click(screen.getByText("いまの枝の内容を Latest に合わせる"));
  expect(send).toHaveBeenLastCalledWith({ action: "incoming", answer: "merge" });
});

test("検証に落ちた版は、同じ版をもう一度検証できる", () => {
  show(state({}, { candidates: [{ id: "C-1", version: 5, status: "failed" } as Candidate] }));
  fireEvent.click(screen.getByRole("button", { name: "同じ版をもう一度検証する" }));
  expect(send).toHaveBeenCalledWith({ action: "candidate", retry: true });
});

test("以前の進め方の保存先では、確かめてから切り替える", () => {
  render(createElement(WorkPage, { s: state({ on: false, head: null }), send, busy: false, consult: vi.fn() }));
  expect(screen.queryByRole("region", { name: "最新版と出荷" })).toBeNull();
  fireEvent.click(screen.getByText("切り替える"));
  expect(send).not.toHaveBeenCalled();
  expect(screen.getByLabelText("進め方を切り替える").textContent).toContain("別に許可するまで行いません");
});

test("新しい進め方の段は、独立レビューではなく受入評価で示す", () => {
  const e = (kind: string) => ({ kind, verdict: "pass", revision: "r", summary: "", current: true });
  expect(stepsOf({ flow: "latest", active: [], evidence: ["before", "after", "light", "evaluate"].map(e) }).map((x) => x.k)).toEqual(["before", "after", "light", "evaluate"]);
  expect(stepsOf({ active: [], evidence: ["before", "after", "review"].map(e) }).map((x) => x.k)).toEqual(["before", "after", "review"]);
  render(createElement(Marks, { run: { criteria: [{ id: "C1", text: "10 を許可する", must: true, how: "suite" }], evidence: [e("evaluate")] } as unknown as Run }));
  expect(screen.getByText(/受入の基準 1 件（評価: 合格）/)).toBeTruthy();
});

test("反映を許可したときだけ、書き込む枝を言葉にする", () => {
  expect(limits({ settings: {} })).toContain("元のリポジトリへの反映や公開は行いません");
  expect(limits({ settings: { reflect: { branch: "main" } } })).toContain("許可した枝 main にだけ反映します。push や公開は行いません");
});

test("軽量検査が決まるまで統合が待つことと、合格が使えなくなった理由が分かる", () => {
  const v = show(state({}));
  expect(text()).toContain("設定で検査のコマンドを決めるまで Latest に入りません");
  v.unmount();
  show(state({ release: { checked: 3, next: 3, holds: [], landed: 0, wait: "", stale: "参照資料が変わりました" } }, {}, { lightCheck: "make unit" }));
  expect(text()).not.toContain("軽量検査が設定されていません");
  expect(text()).toContain("版 3 の合格は、いまは使えません。参照資料が変わりました。");
});
