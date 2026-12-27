// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { createElement } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { Inbox } from "./decisions.tsx";
import { HomePage } from "./home.tsx";
import type { Conversation, Decision, Issue, Message, Request, Run, State } from "./model.ts";

afterEach(cleanup);

const usage = { tokens: null, tokensUnknown: 0, cost: null, costUnknown: 0, calls: 0 };
const delegation = { version: 1, scope: "issue", exclusions: "", protected: [], tokenLimit: 0, ask: false, method: "", at: 1 };
const request = (n: string, x: Partial<Request> = {}): Request => ({ id: `Q-${n}`, title: n, body: "", status: "adopted", priority: 0, plan: false, planned: false, delegation, paused: false, conditions: null, assess: false, createdAt: 1, ...x });
const issue = (n: string, dependsOn: string[] = [], x: Partial<Issue> = {}): Issue => ({ id: `I-${n}`, requestId: `Q-${n}`, title: n, body: "", acceptance: "", status: "todo", size: "S", points: 1, sizeBy: "user", dependsOn: dependsOn.map((d) => `I-${d}`), origin: "user", revision: "", wait: "", merged: false, ...x });
const run = (n: string, x: Partial<Run> = {}): Run => ({ id: `R-${n}`, kind: "develop", requestId: `Q-${n}`, issueId: `I-${n}`, status: "running", stage: "work", method: "", methodVersion: "", methodReason: "", base: "", revision: "", refs: null, suite: null, submissions: null, rework: 0, summary: "", choices: null, unconfirmed: null, wait: "", reason: "", startedAt: 1, usage, active: [], evidence: [], mock: false, ...x });
const ask = (n: string, x: Partial<Decision> = {}): Decision => ({ id: `D-${n}`, kind: "question", requestId: `Q-${n}`, issueId: `I-${n}`, runId: `R-${n}`, question: `${n} の扱いは？`, why: "", recommend: "", reason: "", alternative: "", impact: "", options: [], revision: "", status: "open", answer: "", note: "", createdAt: 1, ...x });
const self = (n: string, role: string) => ({ by: "self", runId: `R-${n}`, role });
type Holders = State["slots"][number]["holders"];
const state = (x: Partial<State> = {}, use: { ai?: Holders; chat?: Holders; check?: Holders; heavy?: Holders } = {}): State => ({
  requests: [], issues: [], runs: [], activities: [], decisions: [], events: [], candidates: [], messages: [], conversations: [], improve: [], limits: [], unknown: [], seq: 0,
  slots: [{ name: "ai", limit: 4, holders: use.ai || [] }, { name: "chat", limit: 2, holders: use.chat || [] }, { name: "check", limit: 2, holders: use.check || [] }, { name: "heavy", limit: 1, holders: use.heavy || [] }],
  settings: { revision: 1, mode: "", paused: false, method: "", branch: "", fullCheck: "", checkNetwork: false, allowUnconfined: false, refs: [], seen: 0 },
  home: { gained: 0, total: 0, headline: "", outlook: "", completed: [], accepted: 0, remaining: [], left: 0, todo: 0, running: 0, done: 0, provisional: 0, added: 0, working: [], usage, totalUsage: usage, first: true },
  workspace: { name: "app", demo: true, repo: "/r", dir: "/d", confined: true },
  ...x,
});
const send = vi.fn();
const compose = vi.fn();
const page = (s: State) => createElement(HomePage, { s, send, busy: false, consult: vi.fn(), compose });
const show = (s: State) => {
  const view = render(page(s));
  return { again: (next: State) => view.rerender(page(next)) };
};
const text = () => screen.getByRole("region", { name: "いまの動き" }).textContent || "";
const slot = (name: string) => within(screen.getByLabelText("実行枠")).getByText(name).parentElement?.textContent;
const rows = (name: string) => within(screen.getByRole("list", { name })).getAllByRole("listitem").filter((x) => x.classList.contains("move")).map((x) => x.textContent || "");

const abc = { requests: ["A", "B", "C"].map((n) => request(n)), issues: [issue("A", [], { status: "running", runId: "R-A" }), issue("B", ["A"]), issue("C", ["B"])] };

test("A の修正中に B と C が先行待ちなら、空きがあっても操作は不要だと分かる", () => {
  show(state({ ...abc, runs: [run("A", { stage: "rework", active: ["develop"] })] }, { ai: [self("A", "develop")] }));
  expect(slot("AI同時実行枠")).toBe("AI同時実行枠1 / 4空き 3");
  expect(text()).toContain("現時点で、あなたの操作は不要です。");
  expect(text()).toContain("進行中 1 件・先行待ち 2 件");
  expect(text()).toContain("AI枠は 3 つ空いていますが、待機中の 2 件は枠の空き以外の理由で待っています。");
  expect(rows("進行中")).toEqual(["進行中A修正（AI枠 1）"]);
  const [b, c] = rows("待機中");
  expect(b).toContain("「A」の完了待ち");
  expect(b).not.toContain("まだ始まりません");
  expect(c).toContain("「B」の完了待ち");
  expect(c).toContain("「A」が完了しても、まだ始まりません。");
  expect(c).toContain("A進行中（修正）B先行待ち（「A」の完了待ち）Cこの仕事");
  expect(within(screen.getByRole("list", { name: "進行中" })).getByRole("link", { name: "A" }).getAttribute("href")).toBe("#work/Q-A");
  expect(send).not.toHaveBeenCalled(); // 表示だけでは何も始めない
});

test("判断待ちは、ほかの理由より先に、影響を受ける仕事とカードへの入口と一緒に示す。回答後は残さない", () => {
  const stuck = run("A", { status: "waiting", wait: "あなたの判断を待っています", waits: [{ kind: "decision", text: "あなたの判断を待っています" }, { role: "accept", kind: "slot", on: "ai", text: "" }, { role: "develop", kind: "limit", on: "claude", text: "" }] });
  const { again } = show(state({ ...abc, runs: [stuck], decisions: [ask("A")] }));
  expect(text()).toContain("あなたの対応を待っている仕事があります。");
  expect(text()).toContain("要回答 1 件・先行待ち 2 件");
  const [a] = rows("あなたの対応が必要");
  expect(a).toMatch(/^要回答AA の扱いは？/);
  expect(a).toContain("影響を受ける仕事: 「B」「C」");
  expect(a).toContain("ほかの理由: 利用制限（");
  expect(a).toContain("回答した後も、先行課題・空き枠・利用制限によっては待機が続きます。");
  expect(document.body.textContent).not.toMatch(/すぐに?始ま|まもなく/); // 打ち消しの文でも、流し読みで取り違える言い方は使わない
  expect(screen.getByRole("link", { name: "判断カードを開く" }).getAttribute("href")).toBe("#inbox/D-A");
  again(state({ ...abc, runs: [run("A")], decisions: [ask("A", { status: "answered", answer: "approve" })] }));
  expect(text()).not.toContain("要回答");
  expect(text()).toContain("確認中 1 件・先行待ち 2 件");
  // 回答は反映されたが、古い待ちの記録が残っている間も、回答を求め続けない。
  again(state({ ...abc, runs: [stuck], decisions: [ask("A", { status: "answered" })] }));
  expect(text()).not.toContain("要回答");
});

test("カードへの入口は、その判断のカードを開く", () => {
  Element.prototype.scrollIntoView = vi.fn();
  const s = state({ ...abc, decisions: [ask("B"), ask("A")] });
  render(createElement(Inbox, { s, send, busy: false, consult: vi.fn(), at: "D-A" }));
  expect(document.activeElement?.id).toBe("decision-D-A");
  expect(Element.prototype.scrollIntoView).toHaveBeenCalled();
});

test("追加検証の選択と作成はAI枠、実行はテスト枠を使う", () => {
  const phase = (role: string, slot: "ai" | "check") =>
    state({ ...abc, runs: [run("A", { stage: "probe", active: [role] })] }, { [slot]: [self("A", role)] });
  const { again } = show(phase("pick", "ai"));
  expect(rows("進行中")).toEqual(["進行中A追加検証の選択（AI枠 1）"]);
  again(phase("kit", "ai"));
  expect(rows("進行中")).toEqual(["進行中A追加検証の作成（AI枠 1）"]);
  again(phase("probe", "check"));
  expect(rows("進行中")).toEqual(["進行中A追加検証（テスト枠 1）"]);
  expect(slot("AI同時実行枠")).toBe("AI同時実行枠0 / 4空き 4");
});

test("開発と受入作成は AI 2 枠、受入テストの実行は別の枠と読める。検査だけの間も進行中", () => {
  const one = { requests: [request("A")], issues: [issue("A", [], { status: "running", runId: "R-A" })] };
  const { again } = show(state({ ...one, runs: [run("A", { active: ["develop", "accept"] })] }, { ai: [self("A", "develop"), self("A", "accept"), { by: "other" }] }));
  expect(slot("AI同時実行枠")).toBe("AI同時実行枠3 / 4空き 1うち別のワークスペース 1");
  expect(rows("進行中")).toEqual(["進行中A開発・受入テスト作成（AI枠 2）"]);
  again(state({ ...one, runs: [run("A", { stage: "verify", active: ["after"] })] }, { check: [self("A", "after")] }));
  expect(slot("AI同時実行枠")).toBe("AI同時実行枠0 / 4空き 4");
  expect(slot("テスト枠")).toBe("テスト枠1 / 2空き 1");
  expect(rows("進行中")).toEqual(["進行中A提出版の受入テスト（テスト枠 1）"]);
  expect(text()).not.toContain("仕事はありません");
});

test("別のワークスペースだけが使っていても、自分の仕事にしない", () => {
  show(state({}, { ai: [{ by: "other" }, { by: "unknown" }] }));
  expect(slot("AI同時実行枠")).toBe("AI同時実行枠2 / 4空き 2うち別のワークスペース 1うち使用元を確認できない 1");
  expect(screen.queryByRole("list", { name: "進行中" })).toBeNull();
  expect(text()).toContain("進行中・待機中の仕事はありません。");
  fireEvent.click(screen.getByRole("button", { name: "別の仕事を依頼" }));
  expect(compose).toHaveBeenCalled();
});

test("待つ理由の種類を分けて示し、分からない時刻と理由は作らない", () => {
  const names = ["A", "B", "C", "D", "E", "F", "G"];
  const until = new Date(2026, 0, 2, 3, 4).toISOString();
  const waiting = (n: string, w: NonNullable<Run["waits"]>[number]) => run(n, { status: "waiting", wait: w.text, waits: [w] });
  show(
    state(
      {
        requests: names.map((n) => request(n, { paused: n === "D" })),
        issues: [
          ...["A", "B", "C", "D", "E"].map((n) => issue(n, [], { status: "running", runId: `R-${n}` })),
          issue("F", ["X"]),
          issue("G", [], { wait: "方法を読めません", waitKind: "setup" }),
          issue("X", [], { status: "withdrawn" }),
        ],
        runs: [
          waiting("A", { role: "develop", kind: "limit", on: "claude", text: "制限" }),
          waiting("B", { role: "after", kind: "slot", on: "check", text: "枠" }),
          waiting("C", { role: "develop", kind: "retry", text: "失敗: 長い記録" }),
          waiting("D", { kind: "paused", text: "停止" }),
          run("E"),
        ],
        limits: [{ harness: "claude", until, until_estimated: true }],
      },
      { check: [{ by: "other" }, { by: "other" }] },
    ),
  );
  expect(rows("あなたの対応が必要").map((x) => x.slice(0, 12))).toEqual(["設定の確認が必要G方法を", "先行課題の見直しが必要F"]);
  const held = [...rows("待機中"), ...rows("待機中の続き")];
  expect(held[0]).toContain("停止中Dこの仕事を停止しています。再開するまで進みません。");
  expect(held[1]).toContain("利用制限A開発: claude の利用制限の解除待ち。解除の時刻は分かりません。");
  expect(held[2]).toContain("テスト枠待ちB提出版の受入テスト: テスト枠が空くのを待っています。別のワークスペースが 2 枠を使っています。");
  expect(held[3]).toContain("時間を置いてやり直します");
  expect(held[4]).toContain("確認中E次の処理を確認しています。待機理由の記録はありません。");
  expect(text()).not.toContain("別の仕事を依頼"); // 対応が必要な間は、仕事を足すよう促さない
});

test("仕事が無いこと、任せていないこと、確認できないことを区別する", () => {
  const { again } = show(state());
  expect(text()).toContain("仕事なし");
  again(state({ requests: [request("A", { status: "considering", delegation: null })] }));
  expect(text()).toContain("まだ任せていない要求が 1 件");
  again(state({ requests: [request("A")], issues: [issue("A", [], { status: "done" })] }));
  expect(text()).toContain("始められる課題はありません");
  again(state({ requests: [request("A")], issues: [issue("A")], slots: [], unknown: ["slots", "limits"] }));
  expect(text()).toContain("確認中");
  expect(text()).toContain("次の処理を始められるかは分かりません");
  expect(text()).toContain("利用制限の有無を確認できません");
  expect(text()).not.toContain("仕事なし");
  expect(text()).not.toContain("空き ");
});

test("停止中は、操作不要とも障害とも言わない。提案は急がせない", () => {
  const s = state({ ...abc, runs: [run("A", { status: "paused", waits: [{ kind: "paused", text: "停止中です" }], wait: "停止中です" })], decisions: [ask("C", { kind: "proposal", issueId: "", runId: "" })] });
  show({ ...s, settings: { ...s.settings, paused: true } });
  expect(text()).toContain("再開するまで、新しい処理は始まりません");
  expect(text()).toContain("停止中 3 件");
  expect(rows("待機中")[1]).toContain("ほかの理由: 先行待ち（「A」の完了待ち）");
  expect(text()).toContain("急がない提案が 1 件");
  expect(text()).not.toContain("操作は不要");
});

test("依存が輪になっていても止まらず、枝分かれした先行課題は 1 度だけ示す", () => {
  show(state({ requests: ["A", "B", "C", "D"].map((n) => request(n)), issues: [issue("A"), issue("B", ["A"]), issue("C", ["A"]), issue("D", ["B", "C"])] }));
  expect(rows("待機中の続き").join() + rows("待機中").join()).toContain("「B」「C」の完了待ち「A」が完了しても");
  cleanup();
  show(state({ requests: [request("A"), request("B")], issues: [issue("A", ["B"]), issue("B", ["A"])] }));
  expect(rows("待機中")).toHaveLength(2);
});

test("終わって枠を返した処理は、結果を取り込むまで使用中と数えない", () => {
  show(state({ requests: [request("A")], issues: [issue("A", [], { status: "running", runId: "R-A" })], runs: [run("A", { active: ["after"] })] }, { check: [{ by: "other" }] }));
  expect(slot("テスト枠")).toBe("テスト枠1 / 2空き 1うち別のワークスペース 1");
  expect(rows("進行中")).toEqual(["進行中A提出版の受入テストの結果を確認中"]);
});

const say = (n: string, x: Partial<Message> = {}): Message => ({ id: `M-${n}`, conversationId: `M-${n}`, kind: "", targetId: "", role: "user", text: n, status: "pending", at: 1, ...x }) as Message;
const chat = (n: string, x: Partial<Conversation> = {}): Conversation => ({ id: `M-${n}`, kind: "", targetId: "", title: n, count: 1, at: 1, harness: "claude", sessionId: "", launches: 1, pending: true, past: false, alive: true, lost: "", wait: "", ask: null, ...x }) as Conversation;
const reply = (n: string, x: Partial<Run> = {}): Run => run(n, { kind: "consult", stage: "advise", requestId: "", issueId: "", messageId: `M-${n}`, active: ["advise"], ...x });
const question = { id: "K", questions: [{ key: "a", header: "", text: "どの表を\n残しますか？", options: [], multi: false }] } as unknown as NonNullable<Conversation["ask"]>;

test("要回答には、判断カードを開かなくても分かるよう、回答が要る理由の要点を添える", () => {
  const { again } = show(state({ ...abc, runs: [run("A", { status: "waiting" })], decisions: [ask("A", { why: "同じ指摘が 3 回\n続いています。" })] }));
  expect(rows("あなたの対応が必要")[0]).toContain("A の扱いは？理由: 同じ指摘が 3 回 続いています。影響を受ける仕事");
  again(state({ ...abc, runs: [run("A", { status: "waiting" })], decisions: [ask("A", { why: "長".repeat(500) }), ask("A", { id: "D-2", question: "もう一つは？", why: "別の理由。" })] }));
  const [a] = rows("あなたの対応が必要");
  expect(a).toContain(`理由: ${"長".repeat(120)}…`);
  expect(a).not.toContain("長".repeat(121));
  expect(a).toContain("ほかの理由: 要回答（もう一つは？ 理由: 別の理由）");
});

test("相談だけが動いているときも、仕事なしと言わない。応答中・要回答・待つ理由を分ける", () => {
  const one = { messages: [say("甲")], conversations: [chat("甲")] };
  const { again } = show(state({ ...one, activities: [reply("甲")] }, { chat: [self("甲", "advise")] }));
  expect(rows("進行中")).toEqual(["進行中相談: 甲応答中（チャット枠 1）"]);
  expect(text()).not.toContain("仕事なし");
  again(state({ ...one, activities: [reply("甲")], conversations: [chat("甲", { wait: "枠", waitKind: "slot" })] }, { chat: [{ by: "other" }, { by: "other" }] }));
  expect(screen.queryByRole("list", { name: "進行中" })).toBeNull(); // 起動していても、応答は始まっていない
  expect(rows("待機中")[0]).toContain("チャット枠待ち相談: 甲チャット枠が空くのを待っています。別のワークスペースが 2 枠を使っています。");
  again(state({ ...one, activities: [reply("甲")], conversations: [chat("甲", { harness: "", wait: "制限", waitKind: "limit", waitOn: "claude" })] }));
  expect(rows("待機中")[0]).toContain("利用制限相談: 甲claude の利用制限の解除待ち。");
  again(state({ ...one, activities: [reply("甲")], conversations: [chat("甲", { ask: question })] }));
  expect(rows("あなたの対応が必要")[0]).toContain("要回答相談: 甲どの表を 残しますか？理由: ");
  // 発言を渡す前の待ちは、実行にだけ記録される。
  const before = (w: NonNullable<Run["waits"]>[number]) => state({ ...one, activities: [reply("甲", { status: "waiting", active: [], wait: w.text, waits: [w] })] });
  again(before({ kind: "setup", text: "方法を読めません" }));
  expect(rows("あなたの対応が必要")[0]).toContain("設定の確認が必要相談: 甲方法を読めません");
  again(before({ role: "advise", kind: "limit", on: "claude", text: "制限" }));
  expect(rows("待機中")[0]).toContain("利用制限相談: 甲claude の利用制限の解除待ち。");
  again(before({ role: "advise", kind: "retry", text: "失敗" }));
  expect(rows("待機中")[0]).toContain("再試行待ち");
  again(state({ ...one, activities: [reply("甲", { endedAt: 2, active: [] })] }));
  expect(text()).toContain("仕事なし");
  expect(send).not.toHaveBeenCalled();
});

test("相談は会話ごとに 1 件とし、入口は同じ話題の別の会話ではなく、その会話を開く", () => {
  const consult = vi.fn();
  const s = state({
    messages: [say("甲"), say("甲2", { conversationId: "M-甲" }), say("乙")],
    conversations: [chat("乙"), chat("甲", { ask: question })],
    activities: [reply("甲"), reply("甲2", { status: "waiting", active: [], wait: "前", waits: [{ kind: "other", text: "前の発言への応答を待っています" }] }), reply("乙")],
  });
  render(createElement(HomePage, { s, send, busy: false, consult, compose }));
  expect(rows("あなたの対応が必要")).toHaveLength(1);
  expect(rows("進行中")).toHaveLength(1);
  expect(text()).not.toContain("前の発言");
  fireEvent.click(screen.getByRole("button", { name: "相談を開く" }));
  expect(consult).toHaveBeenLastCalledWith({ kind: "", id: "" }, "M-甲");
  fireEvent.click(screen.getByRole("button", { name: "相談: 乙" }));
  expect(consult).toHaveBeenLastCalledWith({ kind: "", id: "" }, "M-乙");
});

test("先行課題どうしにも依存があるとき、登録の順によらず、先に終わるべきものから並べる", () => {
  for (const deps of [["A", "B"], ["B", "A"]]) {
    show(state({ requests: ["A", "B", "C"].map((n) => request(n)), issues: [issue("A", [], { status: "running", runId: "R-A" }), issue("B", ["A"]), issue("C", deps)], runs: [run("A", { active: ["develop"] })] }, { ai: [self("A", "develop")] }));
    const chain = screen.getByText("依存のつながり").parentElement as HTMLElement;
    expect([...chain.querySelectorAll("li")].map((x) => x.textContent)).toEqual(["A進行中（開発）", "B先行待ち（「A」の完了待ち）", "Cこの仕事"]);
    cleanup();
  }
  // 枝分かれして、また合わさっても同じ。
  show(state({ requests: ["A", "B", "C", "D"].map((n) => request(n)), issues: [issue("A"), issue("B", ["A"]), issue("C", ["B"]), issue("D", ["A", "C", "B"])] }));
  const all = screen.getAllByText("依存のつながり").map((x) => [...(x.parentElement as HTMLElement).querySelectorAll("li > :first-child")].map((y) => y.textContent).join(""));
  expect(all).toContain("ABCD");
});

test("課題が終わっても、答えの無い提案が達成の確認を止めていれば、仕事なしではなく要回答と示す", () => {
  const offer = (n: string) => ask("A", { id: `D-${n}`, kind: "proposal", issueId: "", runId: "", question: `次の課題「${n}」を始めますか？`, proposal: { title: n, body: "", acceptance: "", size: "S", why: "" } });
  const done = { requests: [request("A", { assess: true })], issues: [issue("A", [], { status: "done" })] };
  const { again } = show(state({ ...done, decisions: [offer("甲"), offer("乙"), offer("丙")] }));
  expect(text()).toContain("対応が必要");
  expect(text()).toContain("要回答 1 件");
  expect(text()).not.toMatch(/仕事なし|急がない提案|操作は不要/);
  const [a] = rows("あなたの対応が必要");
  expect(a).toMatch(/^要回答A（要求との照合）要求の達成の確認が、提案「甲」「乙」ほか 1 件への回答を待っています。理由: /);
  expect(screen.getByRole("link", { name: "判断カードを開く" }).getAttribute("href")).toBe("#inbox/D-甲");
  expect(document.body.textContent).toContain("達成の確認が、提案への回答を待っています"); // 最近の仕事の一覧も食い違わない
  expect(document.body.textContent).not.toContain("要求と照合しています");
  // 停止していても、回答が要ることを先に示す。
  again(state({ ...done, requests: [request("A", { assess: true, paused: true })], decisions: [offer("甲")] }));
  expect(rows("あなたの対応が必要")[0]).toContain("ほかの理由: 停止中");
  // 回答した後、照合が始まるまでの間も、仕事なしとは言わない。
  again(state({ ...done, decisions: [{ ...offer("甲"), status: "answered" }] }));
  expect(text()).toContain("確認中 1 件");
  expect(text()).not.toContain("要回答");
  again(state({ ...done, activities: [run("Z", { kind: "assess", requestId: "Q-A", issueId: "", active: ["advise"] })] }, { ai: [self("Z", "advise")] }));
  expect(rows("進行中")).toHaveLength(1);
  expect(screen.queryByRole("list", { name: "待機中" })).toBeNull();
  // 照合を止めていない提案は、これまでどおり急がせない。達成が未確認のまま残ることは知らせる。
  again(state({ ...done, requests: [request("A")], decisions: [offer("甲")] }));
  expect(text()).toContain("急がない提案が 1 件");
  expect(text()).toContain("達成を確認していない要求が 1 件");
  again(state({ ...done, issues: [issue("A", [], { status: "running", runId: "R-A" })], runs: [run("A", { active: ["develop"] })], decisions: [offer("甲")] }));
  expect(text()).toContain("急がない提案が 1 件");
  expect(text()).not.toContain("要回答");
  expect(send).not.toHaveBeenCalled();
});
