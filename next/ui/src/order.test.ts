// @vitest-environment jsdom
import { act, fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, expect, test, vi } from "vitest";
import { board } from "./board.ts";
import { type Keys, keyFor, resend } from "./conversation.ts";
import type { Message, Result, Run, State } from "./model.ts";

const KEY = "k".repeat(43);
const draft = { kind: "develop", title: "境界を直す", body: "10 件を許可する", acceptance: "9 は拒否する" };
const say = (id: string, x: Partial<Message> = {}): Message => ({ id, kind: "", targetId: "", role: "user", text: id, status: "answered", conversationId: "M-1", at: Number(id.slice(2)), ...x });
const usage = { tokens: null, tokensUnknown: 0, cost: null, costUnknown: 0, calls: 0 };
const run = (x: Partial<Run>) => ({ id: "E-1", kind: "research", requestId: "", issueId: "", messageId: "M-3", status: "running", stage: "advise", wait: "", active: [], evidence: [], usage, startedAt: 1, ...x }) as Run;
let s: State;
let replies: (Partial<Result> | Error)[];
type Sent = { key: string; action: string; text?: string; draft?: string; confirmed?: boolean; checked?: string; conversationId?: string; new?: boolean; order?: Record<string, string>; scope?: string };
let sent: Sent[];

beforeEach(async () => {
  s = {
    requests: [], issues: [], runs: [], activities: [], decisions: [], events: [], candidates: [], improve: [], slots: [], limits: [], seq: 0,
    messages: [say("M-1", { text: "境界の話" }), say("M-2", { role: "ai", text: "下書きです", draft })],
    conversations: [{ id: "M-1", kind: "", targetId: "", title: "境界の話", count: 2, at: 1, harness: "demo", sessionId: "", launches: 1, pending: false, past: false, alive: true, lost: "", wait: "", ask: null }],
    settings: { revision: 1, mode: "", paused: false, method: "", branch: "", fullCheck: "", checkNetwork: false, allowUnconfined: false, refs: [], seen: 0 },
    home: { gained: 0, total: 0, headline: "", outlook: "", completed: [], accepted: 0, remaining: [], left: 0, todo: 0, running: 0, done: 0, provisional: 0, added: 0, working: [], usage, totalUsage: usage, first: false },
    workspace: { name: "app", demo: true, repo: "/r", dir: "/d", confined: true },
  };
  sent = [];
  replies = [];
  Element.prototype.scrollIntoView = () => {};
  window.scrollTo = () => {};
  HTMLElement.prototype.showPopover = () => {};
  HTMLDialogElement.prototype.showModal = function () { this.open = true; };
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", async (path: string, init: { body?: string }) => {
    if (path === "/api/action") {
      sent.push(JSON.parse(init.body || ""));
      const r = replies.shift() || { ok: true, id: "M-3", conversationId: "M-1" };
      if (r instanceof Error) throw r;
      return new Response(JSON.stringify(r));
    }
    return new Response(JSON.stringify(path === "/api/state" ? s : { methods: [], problems: [], harnesses: [] }), { headers: { ETag: "" } });
  });
  // 画面を開き直したのと同じ状態から始める
  document.body.innerHTML = '<div id="root"></div>';
  history.replaceState(null, "", `#${KEY}`);
  vi.resetModules();
  await act(async () => void (await import("./main.tsx")));
  await press("相談");
});

const press = async (name: string | RegExp) => {
  const b = await screen.findByRole("button", { name });
  await act(async () => void fireEvent.click(b));
};
const type = (label: string | RegExp, value: string) => fireEvent.change(screen.getByLabelText(label), { target: { value } });
const turn = (name: string) => fireEvent.click(screen.getByRole("radio", { name }));
const panel = () => within(screen.getByRole("complementary", { name: "相談" }));

test("同じ入力欄で、相談か仕事の依頼かを選ぶ。どちらで送るかは送る前に分かり、依頼した後は相談に戻る", async () => {
  expect((screen.getByRole("radio", { name: "相談" }) as HTMLInputElement).checked).toBe(true);
  expect(panel().getByText(/仕事は始まりません。$/, { selector: ".ways .sub" })).toBeTruthy();
  type("相談の内容", "それでお願いします");
  await press("送る");
  expect(sent).toMatchObject([{ action: "consult", text: "それでお願いします" }]);

  type("相談の内容", "境界を調べて");
  turn("仕事の依頼");
  expect((screen.getByLabelText("依頼の内容") as HTMLTextAreaElement).value).toBe("境界を調べて"); // 書きかけは残る
  expect(screen.queryByRole("button", { name: "送る" })).toBeNull();
  type("依頼の種類", "research");
  expect(panel().getByText(/SV に仕事を頼みます。SV がリポジトリと記録を読んで調べ/)).toBeTruthy();
  await press("依頼する");
  expect(sent[1]).toMatchObject({ action: "order", conversationId: "M-1", text: "境界を調べて", order: { kind: "research" } });
  expect((screen.getByLabelText("相談の内容") as HTMLTextAreaElement).value).toBe("");
});

test("曖昧な依頼は、確認に答えるまで登録しない。文章を変えたら確認からやり直す", async () => {
  turn("仕事の依頼");
  type("依頼の内容", "それで");
  const confirm = { doubts: ["何を指すか分かりません"], order: { kind: "develop", title: "それで", body: "" }, drafts: ["M-2"] };
  replies = [{ ok: false, confirm }, { ok: false, confirm }];
  await press("依頼する");
  const card = () => within(screen.getByRole("alertdialog", { name: "依頼する前の確認" }));
  // 読み上げ用の名前だけでなく、目に見える文字で確認だと分かり、そこへ焦点が移る
  expect(document.activeElement).toBe(card().getByRole("heading", { name: "依頼の前に確認が必要です" }));
  expect(card().getByText(/^まだ依頼していません/)).toBeTruthy();
  expect(card().getByText("何を指すか分かりません")).toBeTruthy();
  type("依頼の内容", "それでよい");
  expect(screen.queryByRole("alertdialog", { name: "依頼する前の確認" })).toBeNull();
  await press("依頼する");
  await press("確かめたので、この内容で依頼する");
  expect(sent.map((x) => x.confirmed)).toEqual([undefined, undefined, true]);
  expect(new Set(sent.map((x) => x.key)).size).toBe(3);
});

test("確認から、合意した下書きをそのまま依頼できる", async () => {
  turn("仕事の依頼");
  type("依頼の内容", "それで");
  replies = [{ ok: false, confirm: { doubts: ["何を指すか"], order: { title: "それで", body: "" }, drafts: ["M-2"] } }];
  await press("依頼する");
  await press("下書き「境界を直す」で依頼する");
  expect(sent[1]).toMatchObject({ action: "order", draft: "M-2" });
});

test("題名が同じ下書きでも、確認に出る内容と新しさで見分けて依頼できる", async () => {
  s.messages.push(say("M-4", { role: "ai", text: "直しました", at: 100_000_000, draft: { ...draft, kind: "research", body: "20 件を許可する", acceptance: "", unclear: ["対象の画面"] } as Message["draft"] }));
  turn("仕事の依頼");
  type("依頼の内容", "それで");
  replies = [{ ok: false, confirm: { doubts: ["何を指すか"], order: { title: "それで", body: "" }, drafts: ["M-4", "M-2"] } }];
  await press("依頼する");
  const card = within(screen.getByRole("alertdialog", { name: "依頼する前の確認" }));
  const cards = card.getAllByRole("group", { name: /・(開発|調査)$/ });
  expect(cards).toHaveLength(2);
  const newer = within(cards[0] as HTMLElement);
  const older = within(cards[1] as HTMLElement);
  expect(newer.getByText(/いちばん新しい下書き.*調査/)).toBeTruthy();
  expect(newer.getByText("20 件を許可する")).toBeTruthy();
  expect(newer.getByText("対象の画面")).toBeTruthy();
  expect(older.queryByText(/いちばん新しい/)).toBeNull();
  expect(older.getByText("10 件を許可する")).toBeTruthy();
  expect(older.getByText("9 は拒否する")).toBeTruthy();
  await act(async () => void fireEvent.click(older.getByRole("button", { name: "下書き「境界を直す」で依頼する" })));
  expect(sent[1]).toMatchObject({ action: "order", draft: "M-2" });
});

test("下書きは、書き写さずに依頼できる。応答が途絶えて押し直しても、同じ操作になる", async () => {
  expect(panel().getByText("9 は拒否する")).toBeTruthy(); // 受入条件まで、依頼する前に見える
  replies = [new Error("途絶")];
  await press("この内容で依頼する");
  await press("この内容で依頼する");
  expect(sent).toHaveLength(2);
  expect(sent[1]).toEqual(sent[0]);
  expect(sent[0]).toMatchObject({ action: "order", draft: "M-2" });
});

test("編集した下書きは編集後の内容で依頼し、会話を続ける。応答が途絶えても 1 つの操作のまま", async () => {
  replies = [new Error("途絶")];
  await press("編集して依頼");
  const form = within(screen.getByRole("dialog"));
  expect((form.getByLabelText(/受入条件/) as HTMLTextAreaElement).value).toBe("9 は拒否する");
  fireEvent.change(form.getByLabelText("何を実現したいですか？"), { target: { value: "編集後" } });
  const go = () => act(async () => void fireEvent.submit(form.getByRole("button", { name: "この内容で依頼する" })));
  await go();
  expect(screen.getByRole("dialog")).toBeTruthy(); // 届いたか分からない間は、閉じない
  await go();
  expect(sent[1]).toEqual(sent[0]);
  expect(sent[0]).toMatchObject({ action: "order", draft: "M-2", order: { ...draft, title: "編集後" }, scope: "issue" });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(location.hash).toBe("#home");
  expect(screen.getByLabelText("相談の内容")).toBeTruthy();
});

test("文書化は、合意・理由・残す場所がそろうまで依頼できない。除かれた個人情報は、確かめてから依頼する", async () => {
  await press("編集して依頼");
  const form = within(screen.getByRole("dialog"));
  fireEvent.change(form.getByLabelText("依頼の種類"), { target: { value: "document" } });
  const button = () => form.getByRole("button", { name: /依頼する$/ }) as HTMLButtonElement;
  expect(button().disabled).toBe(true);
  fireEvent.change(form.getByLabelText("そう決めた理由"), { target: { value: "me@example.com の案内と合わせる" } });
  fireEvent.click(form.getByRole("radio", { name: /業務知識/ }));
  expect(button().disabled).toBe(false);
  replies = [{ ok: false, confirm: { doubts: ["個人情報らしい文字を除きました"], order: { ...draft, kind: "document", reason: "（省略）の案内と合わせる", place: "knowledge" } } }];
  await act(async () => void fireEvent.submit(button()));
  expect((form.getByLabelText("そう決めた理由") as HTMLTextAreaElement).value).toBe("（省略）の案内と合わせる");
  await act(async () => void fireEvent.submit(form.getByRole("button", { name: "確かめたので依頼する" })));
  expect(sent[1]).toMatchObject({ confirmed: true, order: { kind: "document", place: "knowledge", reason: "（省略）の案内と合わせる" } });
  expect(sent[1]?.scope).toBeUndefined();
});

test("調査の下書きを編集しても、合意した受入条件が見えて、そのまま登録される", async () => {
  await press("編集して依頼");
  const form = within(screen.getByRole("dialog"));
  fireEvent.change(form.getByLabelText("依頼の種類"), { target: { value: "research" } });
  expect((form.getByLabelText(/受入条件/) as HTMLTextAreaElement).value).toBe("9 は拒否する");
  await act(async () => void fireEvent.submit(form.getByRole("button", { name: "この内容で依頼する" })));
  expect(sent[0]).toMatchObject({ order: { kind: "research", acceptance: "9 は拒否する" } });
});

test.each([["業務知識からリポジトリへ", "残す場所", "repo"], ["文書から開発へ", "依頼の種類", "develop"]])("返事を待つ間に選択を変えたら、前の確認からは依頼できない（%s）", async (_, label, value) => {
  turn("仕事の依頼");
  type("依頼の種類", "document");
  type("残す場所", "knowledge");
  type("依頼の内容", "決定");
  const order = { kind: "document", title: "決定", body: "合意", reason: "理由", place: "knowledge" };
  replies = [{ ok: false, confirm: { doubts: ["除きました"], order } }, { ok: false, confirm: { doubts: ["除きました"], order } }];
  fireEvent.click(screen.getByRole("button", { name: "依頼する" })); // 返事はまだ届いていない
  type(label, value);
  await screen.findByText(/送った後に依頼の種類か残す場所を変えた/);
  expect(screen.queryByRole("button", { name: /確かめたので/ })).toBeNull();
  // 選び直して送ると、確認に示した内容そのものを送る
  type("依頼の種類", "document");
  type("残す場所", "knowledge");
  await press("依頼する");
  await press("確かめたので、この内容で依頼する");
  expect(sent.at(-1)).toMatchObject({ confirmed: true, order });
});

test.each(["adopted", "declined"])("仕事の判断から頼む文書では、効かない委譲の欄を出さずに、従う範囲を示す（%s）", async (status) => {
  s.requests = [{ id: "R-1", title: "元の仕事", body: "", status, priority: 0, plan: false, planned: false, delegation: null, paused: false, conditions: null, assess: false, createdAt: 1 }];
  s.decisions = [{ id: "D-1", requestId: "R-1", kind: "proposal", status: "answered", question: "採りますか" }] as unknown as State["decisions"];
  s.conversations = s.conversations.map((c) => ({ ...c, kind: "decision", targetId: "D-1" }));
  s.messages = s.messages.map((m) => ({ ...m, kind: "decision", targetId: "D-1", ...(m.draft ? { draft: { ...draft, kind: "document", reason: "理由", place: "repo" } } : {}) }));
  await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
  await press(/会話の一覧/);
  await press(/境界の話/);
  await press("編集して依頼");
  const form = within(screen.getByRole("dialog"));
  expect(form.queryByText("任せる範囲")).toBeNull();
  expect(form.queryByLabelText(/着手の前に/)).toBeNull();
  expect(form.getByText(status === "declined" ? /見送った仕事「元の仕事」.*引き継いだ/ : /仕事「元の仕事」で任せた範囲に従います/)).toBeTruthy();
  await act(async () => void fireEvent.submit(form.getByRole("button", { name: "この内容で依頼する" })));
  expect(sent[0]).toMatchObject({ action: "order", draft: "M-2" });
  expect(sent[0]).not.toHaveProperty("ask");
});

test("ふつうの「仕事を依頼」も、応答が途絶えて送り直したら同じ操作になる", async () => {
  replies = [new Error("途絶")];
  await press("仕事を依頼");
  type("何を実現したいですか？", "新しい仕事");
  await press("任せる");
  await press("任せる");
  expect(sent[1]).toEqual(sent[0]);
  expect(sent[0]).toMatchObject({ action: "delegate", title: "新しい仕事" });
});

test("依頼の様子と結果が会話に出る。調査は止められ、終えられなければ同じ内容で依頼し直せる", async () => {
  const order = { kind: "research", title: "境界を調べる", body: "場所", runId: "E-1" };
  s.messages = [...s.messages, say("M-3", { status: "ordered", order })];
  s.activities = [run({ status: "waiting", wait: "AI枠が空くのを待っています" })];
  await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
  expect(panel().getByText("調査を依頼しました")).toBeTruthy();
  expect(panel().getByText("AI枠が空くのを待っています")).toBeTruthy();
  await press("この依頼を止める");
  expect(sent[0]).toMatchObject({ action: "stop-order", id: "E-1" });

  s.activities = [run({ status: "failed", endedAt: 2 })];
  s.messages = [...s.messages, say("M-4", { role: "ai", text: "終えられませんでした", report: { order: "M-3", status: "failed", basis: ["limit.py:1"], unconfirmed: ["実測していない"] } })];
  await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
  for (const x of ["依頼の結果", "失敗", "limit.py:1", "実測していない"]) expect(panel().getAllByText(x).length).toBeGreaterThan(0);
  expect(screen.queryByRole("button", { name: "この依頼を止める" })).toBeNull();
  await press("同じ内容でもう一度依頼する");
  await press("同じ内容でもう一度依頼する");
  expect(sent[2]).toEqual(sent[1]);
  expect(sent[1]).toMatchObject({ action: "order", conversationId: "M-1", order: { kind: "research", title: "境界を調べる", body: "場所" } });
});

test("終えられなかった記録を頼み直すとき、除外事項の確認を飛ばさない。確かめた除外事項も送る", async () => {
  const order = { kind: "document", title: "決定", body: "10 件を許可する", reason: "案内と合わせる", place: "knowledge" };
  s.messages = [...s.messages, say("M-3", { status: "ordered", order: { ...order, runId: "E-1" } }), say("M-4", { role: "ai", text: "書いていません", report: { order: "M-3", status: "failed" } })];
  s.activities = [run({ kind: "document", status: "done", endedAt: 2 })];
  await act(async () => void document.dispatchEvent(new Event("visibilitychange")));
  const exclusions = "料金には触れない";
  replies = [{ ok: false, confirm: { doubts: [`除外事項: ${exclusions}`], order, exclusions } }];
  await press("同じ内容でもう一度依頼する");
  expect(sent[0]?.confirmed).toBeUndefined();
  expect(within(screen.getByRole("alertdialog", { name: "依頼する前の確認" })).getByText(`除外事項: ${exclusions}`)).toBeTruthy();
  await press("確かめたので、この内容で依頼する");
  expect(sent[1]).toMatchObject({ action: "order", conversationId: "M-1", order, confirmed: true, checked: exclusions });
  expect(sent[1]?.key).not.toBe(sent[0]?.key);
  expect(screen.queryByRole("alertdialog", { name: "依頼する前の確認" })).toBeNull();
});

test("ホームの動きでは、会話から頼んだ調査を題名で示し、その会話へ戻れる", () => {
  s.messages = [...s.messages, say("M-3", { status: "ordered", order: { kind: "research", title: "境界を調べる", body: "", runId: "E-1" } })];
  s.activities = [run({ active: ["advise"] })];
  expect(board(s).running).toMatchObject([{ title: "境界を調べる（調査）", chat: { id: "M-1" }, procs: [{ text: "調査" }] }]);
});

test("同じ文章でも、相談と依頼、確認の前後は別の操作になる", () => {
  const keys: Keys = new Map();
  const consult = { action: "consult", conversationId: "past::", text: "直す" };
  const first = keyFor(keys, "past::", JSON.stringify(consult));
  expect(resend(keys, "past::", { ...consult, conversationId: "M-3" })).toEqual(consult); // 宛先だけの違いは、同じ操作の送り直し
  const order = { ...consult, action: "order", order: { kind: "develop" } };
  expect(resend(keys, "past::", order)).toBe(order);
  expect(keyFor(keys, "past::", JSON.stringify(order))).not.toBe(first);
  expect(resend(keys, "past::", { ...order, confirmed: true })).toHaveProperty("confirmed", true);
});
