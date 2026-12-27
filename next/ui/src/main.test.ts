// @vitest-environment jsdom
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, test, vi } from "vitest";

const A = "a".repeat(43);
const B = "b".repeat(43);
const OLD = "c".repeat(43); // 会話を分ける前の版の、結果が分からない相談が残っている
const lost = { id: "M-1", kind: "", targetId: "", role: "user", text: "切れた相談", status: "failed", cause: "unsure", reason: "届いた可能性があります", at: 1 };
const H = "h".repeat(43); // 同じ話題の、新しくないほうの会話が答えを待っている
const question = { id: "K", questions: [{ key: "a", header: "", text: "どちらにしますか", options: [{ id: "1", label: "甲案" }], multi: false }] };
const conversation = (title: string) => ({ id: "M-1", kind: "", targetId: "", title, count: 2, at: 1, harness: "demo", sessionId: "", launches: 1, pending: false, past: false, alive: false, lost: "", wait: "", ask: null });
// 2 つのワークスペースに、同じ ID の会話がある。
const state = (key: string) => ({
  requests: [], issues: [], runs: [], activities: [], decisions: [], events: [], candidates: [], messages: key === OLD ? [lost] : key === F ? [{ ...lost, text: "待っていた話", status: "pending", cause: "", reason: "", ...(adopted ? { conversationId: "M-1", carry: true } : {}) }] : [], improve: [], slots: [], limits: [], seq: 0,
  conversations: key === F && !adopted ? [{ ...conversation("待っていた話"), id: "past::", past: true }] : key === F ? [conversation("待っていた話")] : key === H ? [{ ...conversation("新しい話"), id: "M-3" }, { ...conversation("聞かれた話"), ask: question }] : key === E ? [{ ...conversation("乙"), id: "M-3" }, conversation("甲")] : key === D ? (begun ? [conversation("一つ目")] : []) : [key === OLD ? { ...conversation("切れた相談"), id: "past::", past: true } : key === G ? { ...conversation("失った話"), lost: "別の会話が開きました" } : conversation(key === A ? "甲の話" : "乙の話")],
  settings: { revision: 1, mode: "", paused: false, slots: {}, refs: [], seen: 0 },
  home: { gained: 0, total: 0, headline: "", outlook: "", completed: [], remaining: [], left: 0, todo: 0, running: 0, done: 0, provisional: 0, added: 0, working: [], usage: { tokens: 0, tokensUnknown: 0, cost: 0, costUnknown: 0, calls: 0 } },
  workspace: { name: key === A ? "甲" : "乙", demo: true, repo: "/r", dir: "/d", confined: true },
});
const D = "d".repeat(43); // 状態の読み直しに失敗することがある
const E = "e".repeat(43); // 同じ話題に、M-3 と M-1 が新しい順に並ぶ
const G = "g".repeat(43); // 応答の後で、別の会話が開いていたと分かった
let broken = false;
let hold: Promise<void> | undefined; // 受け付けの返事を待たせる
const F = "f".repeat(43); // 前の版で受けた、まだ渡していない相談が 1 件だけある
let adopted = false; // それが会話に入った
let down = false; // 受け付けられない
let begun = false; // D の一覧に、始めた会話が出る
const used: string[] = [];
const sent: { key: string; conversationId?: string; new?: boolean; text: string }[] = [];

beforeEach(() => {
  Element.prototype.scrollIntoView = () => {};
  window.scrollTo = () => {};
  HTMLElement.prototype.showPopover = () => {};
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", async (path: string, init: { headers: { Authorization: string }; body?: string }) => {
    const key = init.headers.Authorization.slice(7);
    used.push(key);
    if (init.body) sent.push(JSON.parse(init.body));
    if (path === "/api/action") await hold;
    if (path === "/api/action" && down) throw new Error("つながらない");
    if (path === "/api/action" && key === E && !sent.at(-1)?.conversationId) return new Response(JSON.stringify({ ok: true, id: "M-9", conversationId: "M-9" }));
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

test("失敗した発言が無くても、再開できない理由と続け方を示す", async () => {
  await go(`#${G}`);
  fireEvent.click(await screen.findByRole("button", { name: "相談" }));
  await screen.findByText("別の会話が開きました。次の発言で、もう一度同じ会話の再開を試します。");
  expect(screen.queryByText(/休止中です/)).toBeNull();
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

const button = (name: string | RegExp) => fireEvent.click(screen.getByRole("button", { name }));

test.each(["一覧から別の会話を挟む", "そのまま始める"])("受け付けを待つ間に始めた別の会話の発言は、先の会話に混ざらない（%s）", async (how) => {
  await go(`#${A}`);
  await go(`#${E}`);
  await consult();
  button("新しい会話");
  sent.length = 0;
  let answer = () => {};
  hold = new Promise((r) => { answer = r; });
  await say("甲の話");
  if (how !== "そのまま始める") {
    button(/会話の一覧/);
    button(/^乙/);
  }
  button("新しい会話");
  expect(box().value).toBe("");
  fireEvent.change(box(), { target: { value: "乙の話" } });
  await act(async () => answer());
  hold = undefined;
  expect(box().value).toBe("乙の話");
  await say("乙の話");
  expect(sent).toMatchObject([{ new: true, text: "甲の話" }, { new: true, text: "乙の話" }]);
  expect(sent[1]).not.toHaveProperty("conversationId");
  expect(sent[1]?.key).not.toBe(sent[0]?.key);
});

test("受け付けられなかった新しい会話は、別の会話を始めていても一覧から戻り、同じ鍵で送り直せる", async () => {
  await go(`#${A}`);
  await go(`#${E}`);
  await consult();
  button("新しい会話");
  sent.length = 0;
  let answer = () => {};
  hold = new Promise((r) => { answer = r; });
  down = true;
  await say("甲の話");
  button("新しい会話");
  fireEvent.change(box(), { target: { value: "乙の話" } });
  await act(async () => answer());
  hold = undefined;
  down = false;
  button(/会話の一覧/);
  button(/^甲の話/);
  expect(box().value).toBe("甲の話");
  await act(async () => button("送る"));
  expect(sent[1]).toEqual(sent[0]);
  expect(box().value).toBe("");
  button(/会話の一覧/);
  button(/^乙の話/);
  expect(box().value).toBe("乙の話");
});

test("新しい会話でのやり直しを待つ間に元の会話へ戻って書いた文章は、元の会話に残る", async () => {
  await go(`#${A}`);
  await go(`#${OLD}`);
  await consult();
  sent.length = 0;
  let answer = () => {};
  hold = new Promise((r) => { answer = r; });
  await act(async () => button("新しい会話でやり直す"));
  button(/会話の一覧/);
  button(/前の版の相談/);
  fireEvent.change(box(), { target: { value: "元の会話の続き" } });
  await act(async () => answer());
  hold = undefined;
  expect(box().value).toBe("元の会話の続き");
  await act(async () => button("送る"));
  expect(sent).toMatchObject([{ key: "anew-M-1", new: true, text: "切れた相談" }, { conversationId: "past::", text: "元の会話の続き" }]);
});

const poll = () => act(async () => void document.dispatchEvent(new Event("visibilitychange")));

test.each([false, true])("開いていた前の版の相談が会話に入って一覧から消えても、書きかけと送り先は続きの会話へ移る（開き直し %s）", async (reopen) => {
  adopted = false;
  await go(`#${A}`);
  await go(`#${F}`);
  await consult();
  fireEvent.change(box(), { target: { value: "続きの書きかけ" } });
  if (reopen) close();
  adopted = true;
  await poll();
  if (reopen) await consult();
  await screen.findByText(/会話: 待っていた話/);
  expect(box().value).toBe("続きの書きかけ");
  sent.length = 0;
  await act(async () => button("送る"));
  expect(sent).toMatchObject([{ conversationId: "M-1", text: "続きの書きかけ" }]);
  expect(box().value).toBe("");
});

test("前の版の相談へ送った発言の受け付けを待つ間に、その相談が会話に入っても、文章を二重に残さない", async () => {
  adopted = false;
  await go(`#${A}`);
  await go(`#${F}`);
  await consult();
  sent.length = 0;
  let answer = () => {};
  hold = new Promise((r) => { answer = r; });
  await say("続き");
  adopted = true;
  await poll();
  await act(async () => answer());
  hold = undefined;
  expect(box().value).toBe("");
  expect(sent).toMatchObject([{ conversationId: "past::", text: "続き" }]);
  await say("その次");
  expect(sent[1]).toMatchObject({ conversationId: "M-1", text: "その次" });
});

test.each(["待っていた話", "先に確認"])("前の版の相談への送信に失敗した後、引き継がれた発言と同じ文章でも書きかけを消さない（%s）", async (text) => {
  adopted = false;
  await go(`#${A}`);
  await go(`#${F}`);
  await consult();
  sent.length = 0;
  down = true;
  await say("先に確認");
  down = false;
  fireEvent.change(box(), { target: { value: text } });
  adopted = true;
  await poll();
  await screen.findByText(/会話: 待っていた話/);
  expect(box().value).toBe(text);
  await act(async () => button("送る"));
  expect(box().value).toBe("");
  // 送ったときと同じ文章なら同じ操作を送り直し、書き直していれば新しい発言にする。
  if (text === "先に確認") expect(sent[1]).toEqual(sent[0]);
  else expect(sent[1]).toMatchObject({ conversationId: "M-1", text });
  expect(sent[1]?.key === sent[0]?.key).toBe(text === "先に確認");
});

test("ホームの相談の入口は、同じ話題の新しい会話や一覧を開いていても、答えを待つ会話を開く", async () => {
  await go(`#${A}`);
  await go(`#${H}`);
  fireEvent.click(await screen.findByRole("button", { name: /^相談（/ }));
  await screen.findByText(/会話: 新しい話/);
  fireEvent.click(await screen.findByRole("button", { name: /会話の一覧/ }));
  fireEvent.click(await screen.findByRole("button", { name: "相談を開く" }));
  await screen.findByText(/会話: 聞かれた話/);
  expect(screen.getByRole("form", { name: "あなたへの質問" }).textContent).toContain("どちらにしますか");
  close();
  fireEvent.click(screen.getByRole("button", { name: /^相談（/ })); // 閉じて開き直しても、選んだ会話のまま
  await screen.findByText(/会話: 聞かれた話/);
});
