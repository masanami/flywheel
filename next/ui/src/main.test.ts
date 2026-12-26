// @vitest-environment jsdom
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, test, vi } from "vitest";

const A = "a".repeat(43);
const B = "b".repeat(43);
const OLD = "c".repeat(43); // 会話を分ける前の版の、結果が分からない相談が残っている
const lost = { id: "M-1", kind: "", targetId: "", role: "user", text: "切れた相談", status: "failed", cause: "unsure", reason: "届いた可能性があります", at: 1 };
const conversation = (title: string) => ({ id: "M-1", kind: "", targetId: "", title, count: 2, at: 1, harness: "demo", sessionId: "", launches: 1, pending: false, past: false, alive: false, lost: "", wait: "", ask: null });
// 2 つのワークスペースに、同じ ID の会話がある。
const state = (key: string) => ({
  requests: [], issues: [], runs: [], activities: [], decisions: [], events: [], candidates: [], messages: key === OLD ? [lost] : [], improve: [], slots: [], limits: [], seq: 0,
  conversations: key === E ? [{ ...conversation("乙"), id: "M-3" }, conversation("甲")] : key === D ? (begun ? [conversation("一つ目")] : []) : [key === OLD ? { ...conversation("切れた相談"), id: "past::", past: true } : conversation(key === A ? "甲の話" : "乙の話")],
  settings: { revision: 1, mode: "", paused: false, slots: {}, refs: [], seen: 0 },
  home: { gained: 0, total: 0, headline: "", outlook: "", completed: [], remaining: [], left: 0, todo: 0, running: 0, done: 0, provisional: 0, added: 0, working: [], usage: { tokens: 0, tokensUnknown: 0, cost: 0, costUnknown: 0, calls: 0 } },
  workspace: { name: key === A ? "甲" : "乙", demo: true, repo: "/r", dir: "/d", confined: true },
});
const D = "d".repeat(43); // 状態の読み直しに失敗することがある
const E = "e".repeat(43); // 同じ話題に、M-3 と M-1 が新しい順に並ぶ
let broken = false;
let hold: Promise<void> | undefined; // 受け付けの返事を待たせる
let begun = false; // D の一覧に、始めた会話が出る
const used: string[] = [];
const sent: unknown[] = [];

beforeEach(() => {
  Element.prototype.scrollIntoView = () => {};
  window.scrollTo = () => {};
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", async (path: string, init: { headers: { Authorization: string }; body?: string }) => {
    const key = init.headers.Authorization.slice(7);
    used.push(key);
    if (init.body) sent.push(JSON.parse(init.body));
    if (path === "/api/action") await hold;
    if (path === "/api/action") return new Response(JSON.stringify({ ok: true, id: "M-1", conversationId: "M-1" }));
    if (path === "/api/state" && broken) return new Response("{"); // 途中で切れた返事
    return new Response(JSON.stringify(path === "/api/state" ? state(key) : { methods: [], problems: [], harnesses: [] }), { headers: { ETag: "" } });
  });
});

const go = (hash: string) =>
  act(async () => {
    history.replaceState(null, "", hash);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
const box = () => screen.getByLabelText("相談の内容") as HTMLTextAreaElement;

test("接続先が変わったら、書きかけと選んだ会話を捨てる。同じ接続先なら残す", async () => {
  document.body.innerHTML = '<div id="root"></div>';
  history.replaceState(null, "", `#${A}`);
  await act(async () => void (await import("./main.tsx")));
  expect(location.hash).toBe("#home");
  fireEvent.click(await screen.findByRole("button", { name: "相談" }));
  await screen.findByText(/会話: 甲の話/);
  fireEvent.change(box(), { target: { value: "甲だけの話" } });

  await go(`#${A}`);
  await go("#work");
  expect(box().value).toBe("甲だけの話");

  used.length = 0;
  await go(`#${B}`);
  await waitFor(() => screen.getByRole("button", { name: "相談" }));
  expect(screen.queryByLabelText("相談の内容")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "相談" }));
  await screen.findByText(/会話: 乙の話/);
  expect(box().value).toBe("");
  expect(new Set(used)).toEqual(new Set([B]));
  expect(location.hash).toBe("#home");

  await go(`#${A}`); // 戻っても、捨てたものは現れない
  fireEvent.click(await screen.findByRole("button", { name: "相談" }));
  await screen.findByText(/会話: 甲の話/);
  expect(box().value).toBe("");
});

test("前の版の相談が失敗していたら、選んで送り直せる", async () => {
  await go(`#${OLD}`);
  fireEvent.click(await screen.findByRole("button", { name: "相談" }));
  fireEvent.click(await screen.findByRole("button", { name: /会話の一覧/ }));
  fireEvent.click(await screen.findByRole("button", { name: /切れた相談/ }));
  await screen.findByText("届いた可能性があります");
  expect(sent).toEqual([]);
  await act(async () => void fireEvent.click(screen.getByRole("button", { name: "この会話でもう一度送る" })));
  expect(sent).toMatchObject([{ action: "consult", conversationId: "past::", text: "切れた相談" }]);
});

const consult = async () => void fireEvent.click(await screen.findByRole("button", { name: "相談" }));
const close = () => fireEvent.click(screen.getByRole("button", { name: "相談を閉じる" }));
const say = async (text: string) => {
  fireEvent.change(box(), { target: { value: text } });
  await act(async () => void fireEvent.click(screen.getByRole("button", { name: "送る" })));
};

test("送った後に状態を読み直せなくても、続きは同じ会話へ送る", async () => {
  await go(`#${D}`);
  await consult();
  sent.length = 0;
  broken = true;
  await say("一つ目");
  expect(box().value).toBe("");
  await say("二つ目");
  close(); // 開き直しても同じ
  await consult();
  await say("三つ目");
  fireEvent.click(screen.getByRole("button", { name: "新しい会話" }));
  await say("別の話");
  broken = false;
  expect(sent).toMatchObject([{ new: true, text: "一つ目" }, { conversationId: "M-1", text: "二つ目" }, { conversationId: "M-1", text: "三つ目" }, { new: true, text: "別の話" }]);
  expect(sent[1]).not.toHaveProperty("new");
});

test("一覧の先頭でない会話へ話した後に、状態を読み直せないまま開き直しても、同じ会話へ送る", async () => {
  await go(`#${E}`);
  await consult();
  fireEvent.click(await screen.findByRole("button", { name: /会話の一覧/ }));
  fireEvent.click(await screen.findByRole("button", { name: /^甲/ }));
  sent.length = 0;
  broken = true;
  await say("一つ目");
  close();
  await consult();
  await screen.findByText(/会話: 甲/);
  await say("続き");
  broken = false;
  expect(sent).toMatchObject([{ conversationId: "M-1", text: "一つ目" }, { conversationId: "M-1", text: "続き" }]);
});

test.each([true, false])("最初の発言の受け付けを待つ間に開き直しても、続きは同じ会話へ送る（読み直し %s）", async (ok) => {
  await go(`#${A}`);
  await go(`#${D}`);
  await consult();
  sent.length = 0;
  let answer = () => {};
  hold = new Promise((r) => { answer = r; });
  await say("一つ目");
  close();
  await consult();
  begun = ok;
  broken = !ok;
  await act(async () => answer());
  hold = undefined;
  expect(box().value).toBe("");
  await say("続き");
  begun = broken = false;
  expect(sent).toMatchObject([{ new: true, text: "一つ目" }, { conversationId: "M-1", text: "続き" }]);
  expect(sent[1]).not.toHaveProperty("new");
});

test("受け付けを待つ間に相談を閉じたままでも、次に開くと始めた会話になる", async () => {
  await go(`#${A}`);
  await go(`#${D}`);
  await consult();
  let answer = () => {};
  hold = new Promise((r) => { answer = r; });
  await say("一つ目");
  close();
  broken = true;
  await act(async () => answer());
  hold = undefined;
  await consult();
  sent.length = 0;
  await say("続き");
  broken = false;
  expect(sent).toMatchObject([{ conversationId: "M-1", text: "続き" }]);
});
