// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { Inbox } from "./decisions.tsx";
import { Quotas } from "./home.tsx";
import type { Decision, State } from "./model.ts";
import { claims, notice, turnOff } from "./notify.ts";
import { SettingsForm } from "./settings.tsx";

const proposal = { title: "実測する", body: "比べる", acceptance: "", size: "S", why: "" };
const decision = (n: number, x: Partial<Decision> = {}): Decision => ({
  id: `D-${n}`, kind: "proposal", requestId: "R-1", issueId: "", question: `提案 ${n} を始めますか？`, why: "", recommend: "approve", reason: "いまも起きる", alternative: "", impact: "",
  options: [{ id: "approve", label: "採用して始める", effect: "" }, { id: "reject", label: "見送る", effect: "始めません。" }], proposal: { ...proposal, standing: "needed", checked: "版 abc で確認済み", skip: "効果が分からないまま" }, origin: "sv", revision: "", status: "open", answer: "", note: "", createdAt: n, ...x,
});
const state = (x: Partial<State> = {}): State =>
  ({ requests: [], decisions: [], slots: [], limits: [], unknown: [], quotas: [], proposals: { paused: false, limit: 5, open: 0, held: [] }, settings: { revision: 1, mode: "auto", method: "m", refs: [], autoProposals: { paused: false, limit: 5 } }, workspace: { name: "app", dir: "/d" }, ...x }) as unknown as State;
const send = vi.fn(async () => undefined);
const inbox = (s: State, at?: string) => render(createElement(Inbox, { s, send, busy: false, consult: vi.fn(), at }));

class Shown {
  static permission = "granted";
  static made: Shown[] = [];
  static requestPermission = vi.fn(async () => Shown.permission);
  onclick = () => {};
  close = vi.fn();
  constructor(public title: string, public options: { body: string; tag: string }) { Shown.made.push(this); }
}

beforeEach(() => {
  Element.prototype.scrollIntoView = () => {};
  Shown.permission = "granted";
  Shown.made = [];
  localStorage.clear();
  vi.stubGlobal("Notification", Shown);
  window.focus = () => {};
});
afterEach(() => {
  cleanup();
  send.mockClear();
  vi.unstubAllGlobals();
});

test("提案のカードに、採用の理由、見送りの影響、確認済みの範囲を示す", () => {
  inbox(state({ decisions: [decision(1)] }));
  const card = within(screen.getByRole("region", { name: /提案 1/ }));
  expect(card.getByText("採用の理由").nextElementSibling?.textContent).toBe("いまも起きる");
  expect(card.getByText("見送りの影響").nextElementSibling?.textContent).toBe("効果が分からないまま");
  expect(card.getByText("確認済みの範囲").nextElementSibling?.textContent).toBe("版 abc で確認済み");
  expect(card.queryByText("必要かは未確認")).toBeNull();
});

test("根拠の足りない提案と、確かめた記録の無い前の提案は、未確認と示して推奨しない", () => {
  inbox(state({ decisions: [decision(1, { recommend: "", proposal: { ...proposal, standing: "unknown", unconfirmed: "記録が無い" } }), decision(2, { proposal })] }));
  const unsure = within(screen.getByRole("region", { name: /提案 1/ }));
  const old = within(screen.getByRole("region", { name: /提案 2/ }));
  expect(unsure.getByText("必要かは未確認")).toBeTruthy();
  expect(unsure.getByText("未確認").nextElementSibling?.textContent).toBe("記録が無い");
  expect(unsure.queryByText("推奨")).toBeNull();
  expect(old.getByText("必要かは未確認")).toBeTruthy();
  expect(old.getByText("確認済みの範囲").nextElementSibling?.textContent).toContain("記録はありません");
});

test("自動提案の休止と再開、保留した候補と待つ理由を示す", () => {
  const held = [{ requestId: "R-1", title: "後の候補", why: "", need: "", revision: "abcdef123456", at: 1, wait: "自動提案を休止中です" }];
  const { unmount } = inbox(state());
  fireEvent.click(screen.getByRole("button", { name: "自動提案を休止" }));
  expect(send).toHaveBeenLastCalledWith({ action: "proposals", paused: true });
  unmount();
  inbox(state({ proposals: { paused: true, limit: 3, open: 4, held } }));
  const box = within(screen.getByRole("region", { name: "自動提案" }));
  expect(box.getByText(/未回答 4 件 \/ 上限 3 件/)).toBeTruthy();
  expect(box.getByText("自動提案を休止中です")).toBeTruthy();
  fireEvent.click(box.getByRole("button", { name: "自動提案を再開" }));
  expect(send).toHaveBeenLastCalledWith({ action: "proposals", paused: false });
});

test("設定で休止と上限を変えられる", async () => {
  HTMLDialogElement.prototype.showModal = () => {};
  render(createElement(SettingsForm, { s: state(), send, busy: false, close: vi.fn(), setup: null }));
  fireEvent.click(screen.getByLabelText("自動提案を休止する"));
  fireEvent.change(screen.getByLabelText(/未回答の自動提案の上限/), { target: { value: "2" } });
  fireEvent.submit(document.querySelector("form") as HTMLFormElement);
  await vi.waitFor(() => expect(send).toHaveBeenCalled());
  expect(send).toHaveBeenLastCalledWith(expect.objectContaining({ action: "settings", settings: expect.objectContaining({ autoProposals: { paused: true, limit: 2 } }) }));
});

test("契約枠は、取得済み・古い・未取得を分け、未取得を 0% と示さない", () => {
  const at = "2026-12-28T00:00:00Z";
  const quotas = [
    { harness: "claude", status: "fresh", how: "知らせ", windows: [{ name: "five_hour", used: 0, resetsAt: at, at }, { name: "seven_day", used: null, resetsAt: at, at }, { name: "seven_day_opus", used: 80, resetsAt: null, at, stale: "計測から時間がたっています" }] },
    { harness: "codex", status: "none", how: "取得できません", windows: [] },
  ];
  render(createElement(Quotas, { s: state({ quotas }) }));
  const value = (name: string) => screen.getByText(name).nextElementSibling?.textContent || "";
  expect(value("5 時間の枠")).toMatch(/^0%取得済み。計測 .+・リセット .+/);
  expect(value("7 日の枠")).toMatch(/^利用率は未取得/);
  expect(value("7 日の枠（Opus）")).toMatch(/^前回の値 80%古い値: 計測から時間がたっています。計測 .+・リセット 時刻は未取得/);
  const codex = screen.getByText("Codex").parentElement?.parentElement?.textContent;
  expect(codex).toContain("未取得");
  expect(codex).not.toContain("%");
});

// サーバと同じく、1 件の受け持ちを 1 度だけ渡す。
function server() {
  const done = new Set<string>();
  const seen = new Map<string, string[]>();
  return vi.fn(async (body: Record<string, unknown>) => {
    const key = body.key as string;
    if (!seen.has(key)) seen.set(key, (body.ids as string[]).filter((id) => !done.has(id) && done.add(id)));
    return { ok: true, claimed: seen.get(key) };
  });
}

test("通知は判断ごとに 1 度だけ。読み直しや別のタブでも重ねず、開くとその判断へ進む", async () => {
  const act = server();
  const open = vi.fn();
  const s = state({ decisions: [decision(1), decision(2, { kind: "question", question: "どちらにしますか？" }), decision(3, { status: "kept" }), decision(4, { notifiedAt: 1 }), decision(5, { status: "answered" })] });
  const [tab, other] = [claims(), claims()];
  await Promise.all([tab(s, act, open), other(s, act, open)]);
  await tab(s, act, open);
  await claims()(s, act, open); // 読み直した画面
  expect(Shown.made.map((n) => n.options.tag).sort()).toEqual(["flywheel-/d-D-1", "flywheel-/d-D-2"]);
  expect(Shown.made.find((n) => n.options.tag.endsWith("D-2"))).toMatchObject({ title: "あなたの判断が必要です", options: { body: "app: どちらにしますか？" } });
  Shown.made.find((n) => n.options.tag.endsWith("D-2"))?.onclick();
  expect(open).toHaveBeenCalledWith("D-2");
  expect(act.mock.calls.every(([b]) => b.action === "notify")).toBe(true); // 知らせるだけで、答えない
});

test("受け持ちの返事が届かなければ、同じ鍵で送り直して知らせる", async () => {
  const real = server();
  let lost = true;
  const act = vi.fn(async (body: Record<string, unknown>) => {
    const r = await real(body);
    if (lost) { lost = false; throw new Error("切れた"); }
    return r;
  });
  const tab = claims();
  const s = state({ decisions: [decision(1)] });
  await tab(s, act, vi.fn());
  expect(Shown.made).toHaveLength(0);
  await tab(s, act, vi.fn());
  expect(Shown.made).toHaveLength(1);
  const keys = act.mock.calls.map(([b]) => b.key);
  expect(keys).toEqual([keys[0], keys[0]]);
});

test("許可していない、止めた、使えないときは、受け持たず、ほかの操作に影響しない", async () => {
  const act = server();
  const s = state({ decisions: [decision(1)] });
  for (const [set, want, text] of [
    [() => { Shown.permission = "default"; }, "ask", "通知を受け取る"],
    [() => { Shown.permission = "denied"; }, "denied", ""],
    [() => { Shown.permission = "granted"; turnOff(); }, "off", "通知を受け取る"],
    [() => { vi.stubGlobal("Notification", undefined); Reflect.deleteProperty(window, "Notification"); }, "unsupported", ""],
  ] as const) {
    set();
    expect(notice()).toBe(want);
    await claims()(s, act, vi.fn());
    const view = inbox(s);
    const box = within(screen.getByRole("region", { name: "通知" }));
    expect(box.queryByRole("button")?.textContent || "").toBe(text);
    fireEvent.click(screen.getByRole("button", { name: "見送る始めません。" }));
    expect(send).toHaveBeenLastCalledWith(expect.objectContaining({ action: "answer", id: "D-1", answer: "reject" }));
    view.unmount();
  }
  expect(act).not.toHaveBeenCalled();
  expect(Shown.requestPermission).not.toHaveBeenCalled(); // 画面を開いただけでは許可を求めない
  expect(Shown.made).toHaveLength(0);
});

test("ボタンを押したときだけ許可を求める", async () => {
  Shown.permission = "default";
  Shown.requestPermission.mockImplementationOnce(async () => (Shown.permission = "granted"));
  inbox(state());
  fireEvent.click(screen.getByRole("button", { name: "通知を受け取る" }));
  await screen.findByRole("button", { name: "通知を止める" });
  expect(Shown.requestPermission).toHaveBeenCalledTimes(1);
});

test("通知を作れない環境では、使えないと示し、続けて受け持たない", async () => {
  vi.stubGlobal("Notification", class { static permission = "granted"; constructor() { throw new TypeError("Illegal constructor"); } });
  const act = server();
  const tab = claims();
  await tab(state({ decisions: [decision(1)] }), act, vi.fn());
  expect(notice()).toBe("unsupported");
  await tab(state({ decisions: [decision(2)] }), act, vi.fn());
  expect(act).toHaveBeenCalledTimes(1);
});

test("通知から来たら、その判断のカードを示す。無ければ、無いと伝える", () => {
  inbox(state({ decisions: [decision(1), decision(2)] }), "D-2");
  expect(document.activeElement?.id).toBe("decision-D-2");
  cleanup();
  inbox(state({ decisions: [decision(1)] }), "D-9");
  expect(screen.getByText("指定された判断は見つかりません。")).toBeTruthy();
});
