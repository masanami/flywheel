import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../App.tsx";
import { type ApiClient, resetApi, setApi } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type {
  ChatMessage,
  ChatResponse,
  ChatRuntimeInfo,
  Notice,
} from "../api/types.gen.ts";
import { SEND_HINT } from "../labels.ts";
import { createMockApi } from "../mock/api.ts";
import { MockStore } from "../mock/store.ts";
import { setMermaidLoader } from "../parts/loadMermaid.ts";
import { FakeEventSource } from "../testing/fakes.ts";
import { shortTime } from "../when.ts";

// 対話の欄（S4d-1 #1002）。偽のデータ（web/src/mock）の上で、欄の振る舞いを受入基準ごとに確かめる。
// サーバの実装には依存しない（GET …/chat と POST は、ここで差し替えた偽の口が受ける）。

const msg = (o: Partial<ChatMessage> & { id: number }): ChatMessage => ({
  activity: [],
  body: "",
  cost_usd: 0,
  created_at: "2026-11-22T00:00:00.000Z",
  delivery: "",
  kind: "",
  prompts: [],
  role: "orchestrator",
  state: "done",
  viewing: null,
  ...o,
});

let chatBody: ChatResponse;
const calls: string[] = [];
let sendError: ApiError | null = null;
let sendHold: Promise<void> | null = null;
let sendBodies: unknown[] = [];
let compactBodies: unknown[] = [];
let compactError: ApiError | null = null;
let noticesBody: Notice[] = [];
let runtimeBody: ChatRuntimeInfo;
let runtimeCount = 0;
let runtimeFail = false;
let runtimeHold: Promise<void> | null = null;
let chatFail = false;
let chatCount = 0;
// エージェントごとに違う応答・止める・失敗させる（無ければ chatBody・chatFail）。
let chatByAgent: Record<string, ChatResponse> = {};
let chatHoldByAgent: Record<string, Promise<void>> = {};
let chatFailByAgent: Record<string, boolean> = {};
let resumedBody: ChatResponse | null = null;
// 会話のほかの読み取り（一覧・状況・あなた待ちなど）を止める。
let stallOthers: Promise<never> | null = null;

const chatOf = (o: Partial<ChatResponse> = {}): ChatResponse => ({
  additions: [],
  cost_usd: 0,
  messages: [],
  rate_limits: [],
  session_id: null,
  started_at: null,
  state: "idle",
  ...o,
});

beforeEach(() => {
  setMermaidLoader(async () => ({
    initialize: () => {},
    render: async () => ({ svg: "<svg></svg>" }),
  }));
  chatBody = chatOf();
  calls.length = 0;
  sendError = null;
  sendHold = null;
  runtimeCount = 0;
  runtimeFail = false;
  runtimeHold = null;
  chatFail = false;
  chatCount = 0;
  chatByAgent = {};
  chatHoldByAgent = {};
  chatFailByAgent = {};
  resumedBody = null;
  stallOthers = null;
  sendBodies = [];
  compactBodies = [];
  compactError = null;
  noticesBody = [];
  runtimeBody = {
    measured_at: new Date().toISOString(),
    models: [
      { name: "Default", value: "default", efforts: ["low", "high"] },
      { name: "Sonnet", value: "sonnet", efforts: ["medium", "high"] },
    ],
    rate_limits: [],
  };
  vi.stubGlobal("EventSource", FakeEventSource);
  FakeEventSource.instances = [];
  const base = createMockApi(new MockStore(), { latencyMs: 0 });
  const stalled =
    <A extends unknown[], R>(f: (...a: A) => Promise<R>) =>
    async (...a: A) => {
      if (stallOthers) await stallOthers;
      return f(...a);
    };
  const api: ApiClient = {
    ...base,
    workspaces: stalled(base.workspaces),
    needsHuman: stalled(base.needsHuman),
    questions: stalled(base.questions),
    challenges: stalled(base.challenges),
    status: stalled(base.status),
    cycle: stalled(base.cycle),
    chat: async (name) => {
      chatCount++;
      const hold = chatHoldByAgent[name];
      if (hold) await hold;
      if (chatFailByAgent[name] ?? chatFail) throw new Error("down");
      return structuredClone(chatByAgent[name] ?? chatBody);
    },
    chatSessions: async () => ({
      sessions: [
        {
          challenges: [],
          closed_at: "2026-11-24T10:00:00.000Z",
          cost_usd: 0,
          first_message: "閉じた会話",
          id: "s-closed",
          last_message_at: "2026-11-24T09:30:00.000Z",
          name: "",
          open: false,
          started_at: "2026-11-24T09:00:00.000Z",
          transcript_available: true,
        },
      ],
    }),
    chatResume: async () => {
      if (resumedBody) chatBody = resumedBody;
      return {};
    },
    chatRuntime: async () => {
      runtimeCount++;
      if (runtimeFail) throw new Error("down");
      if (runtimeHold) await runtimeHold;
      return structuredClone(runtimeBody);
    },
    notices: async () => ({ notices: structuredClone(noticesBody) }),
    chatSend: async (_n, req) => {
      calls.push("send");
      sendBodies.push(req);
      if (sendHold) await sendHold;
      if (sendError) throw sendError;
      return { id: 1 };
    },
    chatCompact: async (_n, req) => {
      calls.push("compact");
      compactBodies.push(req);
      if (compactError) throw compactError;
      return { id: 2 };
    },
    chatStop: async () => {
      calls.push("stop");
      return {};
    },
    chatCancelAddition: async (_n, id) => {
      calls.push(`cancel ${id}`);
      return {};
    },
    chatNew: async () => {
      calls.push("new");
      // 枠はストアに残るので、新しい会話でも返る。
      // 会話が無いときも、サーバは宣言の実行エンジンを返す。
      chatBody = chatOf({
        rate_limits: chatBody.rate_limits,
        ...(chatBody.engine ? { engine: chatBody.engine } : {}),
      });
      return {};
    },
  };
  setApi(api);
});
afterEach(() => {
  setMermaidLoader();
  window.location.hash = "";
  resetApi();
  vi.unstubAllGlobals();
});

async function open(hash = "#/a/alpha/waiting") {
  window.location.hash = hash;
  const r = render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  await screen.findByTestId("chat-panel");
  return r;
}
const panel = () => within(screen.getByTestId("chat-panel"));
const input = () => screen.getByLabelText("オーケストレーターへの文");
// 欄が会話を読み終えるまで待つ（会話が空のときは何も出さないので、文では待てない）。
const loaded = () =>
  waitFor(() =>
    expect(screen.getByTestId("chat-log")).toHaveAttribute(
      "aria-busy",
      "false",
    ),
  );
// 会話の一覧・新しい会話・費用は見出しの ☰ のメニューの中。契約の利用枠は「使用量」の中。
const openMenu = () => {
  if (!panel().queryByRole("toolbar", { name: "対話のメニュー" }))
    fireEvent.click(panel().getByRole("button", { name: "メニュー" }));
};
const openUsage = () => {
  if (panel().getByRole("button", { name: "使用量" }).ariaExpanded !== "true")
    fireEvent.click(panel().getByRole("button", { name: "使用量" }));
};

// AC-1: 共通の枠を使う画面のルートのそれぞれで、欄の要素が描かれる。
const ROUTES: [string, string][] = [
  ["すべて", "#/all"],
  ["あなた待ち", "#/a/alpha/waiting"],
  ["仕事の状態", "#/a/alpha/work"],
  ["目標と優先度", "#/a/alpha/goals"],
  ["設定", "#/a/alpha/settings"],
  ["その他", "#/a/alpha/other"],
  ["課題の詳細", "#/a/alpha/challenges/C-3"],
  ["旧 history URL", "#/a/alpha/challenges/C-3/history"],
  ["計画の本文", "#/a/alpha/challenges/C-3/plan"],
  ["タスクの詳細", "#/a/alpha/challenges/C-28/tasks/T-40"],
  ["見つかりません", "#/a/alpha/nothing"],
];
for (const [name, hash] of ROUTES) {
  it(`AC-1: ${name}（${hash}）で、対話の欄の要素が描かれる`, async () => {
    await open(hash);
    expect(
      panel().getByRole("button", { name: "対話の欄をたたむ" }),
    ).toBeInTheDocument();
    expect(input()).toBeInTheDocument();
    expect(panel().getByRole("button", { name: "送る" })).toBeInTheDocument();
  });
}

it("AC-2: たたんだ状態で見えるのは、開く操作だけ", async () => {
  await open();
  fireEvent.click(panel().getByRole("button", { name: "対話の欄をたたむ" }));
  const p = within(screen.getByTestId("chat-panel"));
  expect(p.getAllByRole("button").map((b) => b.textContent)).toEqual(["«"]);
  expect(p.getByRole("button", { name: "対話の欄を開く" })).toBeVisible();
  expect(screen.queryByLabelText("オーケストレーターへの文")).toBeNull();
  expect(screen.getByTestId("chat-panel").textContent).toBe("«");
});

it("AC-3: たたんで別の画面へ移ると、たたんだままになっている", async () => {
  await open();
  fireEvent.click(panel().getByRole("button", { name: "対話の欄をたたむ" }));
  act(() => {
    window.location.hash = "#/a/alpha/work";
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await screen
    .findByRole("heading", { level: 2, name: /仕事の状態/ })
    .catch(() => {});
  expect(panel().getByRole("button", { name: "対話の欄を開く" })).toBeVisible();
  expect(screen.queryByLabelText("オーケストレーターへの文")).toBeNull();
});

it("AC-4: 課題の詳細を開いているとき、欄の上に、その課題の題名が「いま見ているもの」として出る", async () => {
  await open("#/a/alpha/challenges/C-3");
  expect(await screen.findByTestId("chat-viewing")).toHaveTextContent(
    "いま見ているもの: 通知メールの再送制御",
  );
});

it("AC-5: タスクの詳細を開いているとき、欄の上に、そのタスクの題名が出る", async () => {
  await open("#/a/alpha/challenges/C-28/tasks/T-40");
  expect(await screen.findByTestId("chat-viewing")).toHaveTextContent(
    "いま見ているもの: 手順 1 を進める",
  );
});

it("AC-6: 課題もタスクも開いていない画面では、「いま見ているもの」が出ない", async () => {
  await open("#/a/alpha/work");
  expect(screen.queryByTestId("chat-viewing")).toBeNull();
  expect(screen.queryByText(/いま見ているもの/)).toBeNull();
});

it("課題詳細でも対話の欄を独立して開閉できる", async () => {
  await open("#/a/alpha/challenges/C-3");
  fireEvent.click(panel().getByRole("button", { name: "対話の欄をたたむ" }));
  expect(screen.queryByLabelText("オーケストレーターへの文")).toBeNull();
  expect(
    screen.queryByRole("button", { name: "この課題について相談する" }),
  ).toBeNull();
  fireEvent.click(panel().getByRole("button", { name: "対話の欄を開く" }));
  await waitFor(() => expect(input()).toBeInTheDocument());
});

// #1771: 冒頭の案内の文は消した（オーナーの決定 2026-12-08。試作は空のとき何も出さない）。
it("#1771: やりとりが 0 件の会話では、案内の文を出さず、欄は空のまま", async () => {
  await open();
  await loaded();
  expect(panel().queryByText(/相談や指示/)).toBeNull();
  expect(screen.getByTestId("chat-log")).toHaveTextContent(/^$/);
});

// 対話の欄の作り替え（docs/features/chat-session.md「許可の正本と宣言」）: 道具の範囲の宣言をやめたので、
// 欄に道具の範囲の表示（やめた文言「すべての道具を許可しています」を含む）は出ない。
it("欄に、道具の範囲の表示が出ない（会話が空のとき）", async () => {
  await open();
  await loaded();
  expect(panel().queryByText(/道具の範囲|すべての道具を許可/)).toBeNull();
});

it("欄に、道具の範囲の表示が出ない（返事があるとき）", async () => {
  chatBody = chatOf({ messages: [msg({ id: 2, body: "返事です" })] });
  await open();
  await panel().findByText("返事です");
  expect(panel().queryByText(/道具の範囲|すべての道具を許可/)).toBeNull();
});

it("AC-25/26: 返事の本文の見出しと箇条書きが、見出し・箇条書きの要素として描かれる", async () => {
  chatBody = chatOf({
    messages: [msg({ id: 2, body: "# 見出しです\n\n- 項目です" })],
  });
  await open();
  expect(
    await panel().findByRole("heading", { name: "見出しです" }),
  ).toBeInTheDocument();
  const md = screen.getByTestId("chat-panel").querySelector(".md");
  expect(md?.querySelector("ul > li")).toHaveTextContent("項目です");
});

it("AC-27/30・#1475: 返事が進行中のとき「返事を待っています…」が出て、送るボタンで追加の指示を送れる（設定は添えない）", async () => {
  chatBody = chatOf({
    state: "replying",
    messages: [
      msg({ id: 1, role: "owner", body: "状況は" }),
      msg({ id: 2, state: "replying" }),
    ],
  });
  await open();
  expect(await panel().findByText("返事を待っています…")).toBeInTheDocument();
  expect(
    panel().getByText(/返事の途中でも送れます。/, { selector: "small" }),
  ).toBeInTheDocument();
  fireEvent.change(input(), { target: { value: "続き" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() => expect(calls).toEqual(["send"]));
  expect(sendBodies).toEqual([{ text: "続き" }]);
});

it("#1475: 返事の途中の /clear は送らない（送るボタンも押せない）", async () => {
  chatBody = chatOf({ state: "replying" });
  await open();
  await panel().findByRole("button", { name: "止める" });
  fireEvent.change(input(), { target: { value: "/clear" } });
  expect(panel().getByRole("button", { name: "送る" })).toBeDisabled();
  expect(calls).toEqual([]);
});

it("#1475: 返事の合間でも、まだ読まれていない指示があれば返事の途中と同じに扱う（/clear を送らない・止められる）", async () => {
  chatBody = chatOf({
    state: "idle",
    additions: [
      {
        id: 8,
        body: "渡した指示",
        state: "sent",
        created_at: "2026-11-22T00:00:02.000Z",
        viewing: null,
      },
    ],
  });
  await open();
  await panel().findByRole("button", { name: "止める" });
  fireEvent.change(input(), { target: { value: "/clear" } });
  expect(panel().getByRole("button", { name: "送る" })).toBeDisabled();
  expect(calls).toEqual([]);
});

it("#1475: まだ読まれていない指示を一覧に出し、送信待ちだけを取り消せる", async () => {
  chatBody = chatOf({
    state: "replying",
    messages: [
      msg({ id: 1, role: "owner", body: "状況は" }),
      msg({ id: 2, state: "replying" }),
    ],
    additions: [
      {
        id: 7,
        body: "待っている指示",
        state: "queued",
        created_at: "2026-11-22T00:00:01.000Z",
        viewing: null,
      },
      {
        id: 8,
        body: "渡した指示",
        state: "sent",
        created_at: "2026-11-22T00:00:02.000Z",
        viewing: null,
      },
    ],
  });
  await open();
  const list = within(await panel().findByTestId("chat-additions"));
  const items = list.getAllByRole("listitem");
  expect(items).toHaveLength(2);
  expect(
    within(items[0] as HTMLElement).getByText(
      "送信待ち（いまの返事が終わったら送ります）",
    ),
  ).toBeInTheDocument();
  expect(
    within(items[1] as HTMLElement).getByText(
      "送信済み（AI が作業の区切りで読みます）",
    ),
  ).toBeInTheDocument();
  expect(
    within(items[1] as HTMLElement).queryByRole("button", { name: "取り消す" }),
  ).toBeNull();
  fireEvent.click(
    within(items[0] as HTMLElement).getByRole("button", { name: "取り消す" }),
  );
  await waitFor(() => expect(calls).toEqual(["cancel 7"]));
});

it("#1475: 読まれ方を自分の発言に添える（返事を始めた発言には出さない）", async () => {
  chatBody = chatOf({
    messages: [
      msg({ id: 1, role: "owner", body: "状況は" }),
      msg({ id: 2, body: "返事" }),
      msg({ id: 3, role: "owner", body: "途中の指示", delivery: "steered" }),
      msg({ id: 4, role: "owner", body: "後の指示", delivery: "next" }),
      msg({ id: 5, body: "次の返事" }),
      msg({ id: 6, role: "owner", body: "止めた指示", delivery: "dropped" }),
      msg({
        id: 7,
        role: "owner",
        body: "分からない指示",
        delivery: "unknown",
      }),
    ],
  });
  await open();
  await panel().findByText("次の返事");
  const notes = panel()
    .getAllByTestId("chat-delivery")
    .map((n) => n.getAttribute("data-delivery"));
  expect(notes).toEqual(["steered", "next", "dropped", "unknown"]);
  expect(panel().getByText("返事の途中で読まれました")).toBeInTheDocument();
});

it("AC-36: 返事の進行中に「止める」を押すと、stop が呼ばれる", async () => {
  chatBody = chatOf({
    state: "replying",
    messages: [msg({ id: 2, state: "replying" })],
  });
  await open();
  fireEvent.click(await panel().findByRole("button", { name: "止める" }));
  await waitFor(() => expect(calls).toEqual(["stop"]));
});

it("返事が進行中でないとき、「止める」は出ない", async () => {
  await open();
  await loaded();
  expect(panel().queryByRole("button", { name: "止める" })).toBeNull();
});

// 返事の終わり方ごとの文（AC-37・62・102・162・165）。done は何も出さない。
const STATE_TEXTS: [string, string][] = [
  ["AC-37", "止めました。"],
  [
    "AC-102",
    "上限に達したので、ここで止まりました。続きは、もう一度送ってください。",
  ],
  ["AC-165", "利用上限に達しました。時間を置いて、もう一度送ってください。"],
  [
    "AC-62",
    "前の会話を続けられませんでした。新しい会話として、もう一度送ってください。",
  ],
  ["AC-162", "返事を作れませんでした。もう一度送れます。"],
];
const STATES = ["stopped", "limit", "rate_limited", "session_lost", "failed"];
STATE_TEXTS.forEach(([ac, text], i) => {
  const state = STATES[i] as string;
  it(`${ac}: state が ${state} の返事には、「${text}」が出る`, async () => {
    chatBody = chatOf({
      messages: [msg({ id: 2, state, body: "途中まで" })],
    });
    await open();
    expect(await panel().findByText(text)).toBeInTheDocument();
    // 出し終えていた分は残る
    expect(panel().getByText("途中まで")).toBeInTheDocument();
  });
});

it("state が done の返事には、状態の文は出ない", async () => {
  chatBody = chatOf({ messages: [msg({ id: 2, body: "おわり" })] });
  await open();
  await panel().findByText("おわり");
  expect(screen.queryByTestId("chat-state")).toBeNull();
});

it("AC-46: 読み込み直すと、いまの会話の発言と返事が、古い順に出る", async () => {
  chatBody = chatOf({
    // 並びを崩して返しても、古い順（id の昇順）に出す
    messages: [
      msg({ id: 3, body: "三番目" }),
      msg({ id: 1, role: "owner", body: "一番目" }),
      msg({ id: 2, body: "二番目" }),
    ],
  });
  await open();
  await panel().findByText("三番目");
  const texts = [...screen.getByTestId("chat-panel").querySelectorAll("li")]
    .map((li) => li.textContent)
    .filter((t) => t && /番目/.test(t));
  expect(texts).toEqual(["一番目", "二番目", "三番目"]);
});

it("AC-59: 「新しい会話」を押すと、chat/new が呼ばれ、欄のやりとりが空になる", async () => {
  chatBody = chatOf({ messages: [msg({ id: 1, role: "owner", body: "前" })] });
  await open();
  await panel().findByText("前");
  openMenu();
  fireEvent.click(panel().getByRole("button", { name: "新しい会話" }));
  await waitFor(() => expect(calls).toEqual(["new"]));
  await waitFor(() => expect(panel().queryByText("前")).toBeNull());
});

it("AC-615301f8・AC-2de0a303・AC-fc5972ef: 「/」で候補に /clear と /compact が並び、/compact を選ぶと入力欄に入るだけで要求は出ない", async () => {
  await open();
  fireEvent.change(input(), { target: { value: "/" } });
  const list = await panel().findByRole("list", { name: "コマンドの候補" });
  const options = within(list).getAllByRole("button");
  expect(options).toHaveLength(2);
  expect(options[0]).toHaveTextContent("/clear");
  expect(options[0]).toHaveTextContent("会話を消して新しく始める");
  expect(options[1]).toHaveTextContent("/compact");
  expect(options[1]).toHaveTextContent("会話を要約して続ける");
  expect(options[1]).toHaveTextContent("残してほしいこと");
  fireEvent.click(options[1] as HTMLElement);
  expect(input()).toHaveValue("/compact");
  expect(panel().queryByRole("list", { name: "コマンドの候補" })).toBeNull();
  expect(calls).toEqual([]);
  fireEvent.change(input(), { target: { value: "/co" } });
  const narrowed = await panel().findByRole("list", {
    name: "コマンドの候補",
  });
  expect(within(narrowed).getAllByRole("button")).toHaveLength(1);
  fireEvent.change(input(), { target: { value: "/compact " } });
  expect(panel().queryByRole("list", { name: "コマンドの候補" })).toBeNull();
});

it("AC-768b1dc1: Codex の会話では「/」の候補が /clear だけ（会話が無いときも engine に従う）", async () => {
  chatBody = chatOf({ engine: "codex" });
  await open();
  await loaded();
  fireEvent.change(input(), { target: { value: "/" } });
  const list = await panel().findByRole("list", { name: "コマンドの候補" });
  expect(within(list).getAllByRole("button")).toHaveLength(1);
  expect(list).not.toHaveTextContent("/compact");
  fireEvent.change(input(), { target: { value: "/co" } });
  expect(panel().queryByRole("list", { name: "コマンドの候補" })).toBeNull();
});

it("Codex の会話に履歴があっても、「/」の候補に /compact は出ない", async () => {
  chatBody = chatOf({
    engine: "codex",
    messages: [msg({ id: 1, role: "owner", body: "前" })],
  });
  await open();
  await panel().findByText("前");
  fireEvent.change(input(), { target: { value: "/" } });
  const list = await panel().findByRole("list", { name: "コマンドの候補" });
  expect(within(list).getAllByRole("button")).toHaveLength(1);
  expect(list).not.toHaveTextContent("/compact");
});

it("先頭が「/」でない文や、文の途中の「/」では候補を出さない", async () => {
  await open();
  fireEvent.change(input(), { target: { value: "a /" } });
  expect(panel().queryByRole("list", { name: "コマンドの候補" })).toBeNull();
  fireEvent.change(input(), { target: { value: "/xyz" } });
  expect(panel().queryByRole("list", { name: "コマンドの候補" })).toBeNull();
});

it("「/clear」を送ると発言としては送らず、chat/new が呼ばれて入力欄が空になる", async () => {
  chatBody = chatOf({ messages: [msg({ id: 1, role: "owner", body: "前" })] });
  await open();
  await panel().findByText("前");
  fireEvent.change(input(), { target: { value: "/clear" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() => expect(calls).toEqual(["new"]));
  expect(sendBodies).toHaveLength(0);
  await waitFor(() => expect(input()).toHaveValue(""));
  expect(panel().queryByText("前")).toBeNull();
});

it("AC-154: その会話の費用が $0.42 の形で出る（小数 2 桁）", async () => {
  chatBody = chatOf({ cost_usd: 0.42, messages: [msg({ id: 1 })] });
  await open();
  openMenu();
  expect(await screen.findByTestId("chat-cost")).toHaveTextContent("$0.42");
});
it("費用 0.4 は $0.40、0 は $0.00 と出る", async () => {
  chatBody = chatOf({ cost_usd: 0.4 });
  await open();
  openMenu();
  expect(await screen.findByTestId("chat-cost")).toHaveTextContent("$0.40");
});

it("AC-159: 文を送って 503 で断られると、「実行エンジンが見つかりません。」が出る", async () => {
  sendError = new ApiError("unavailable", "engine", 503);
  await open();
  fireEvent.change(input(), { target: { value: "こんにちは" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  expect(
    await screen.findByText("実行エンジンが見つかりません。"),
  ).toBeInTheDocument();
  // 送れなかった文は入力に残る
  expect(input()).toHaveValue("こんにちは");
});

it("文を送ると、viewing（見ている課題）を添えた POST になり、入力が空になる。見ていなければ viewing を省く", async () => {
  await open("#/a/alpha/challenges/C-3");
  await screen.findByTestId("chat-viewing");
  fireEvent.change(input(), { target: { value: "  相談  " } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() => expect(sendBodies).toHaveLength(1));
  expect(sendBodies[0]).toEqual({
    text: "相談",
    viewing: { challenge_id: "C-3" },
  });
  await waitFor(() => expect(input()).toHaveValue(""));

  act(() => {
    window.location.hash = "#/a/alpha/work";
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await waitFor(() => expect(screen.queryByTestId("chat-viewing")).toBeNull());
  fireEvent.change(input(), { target: { value: "もう一つ" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() => expect(sendBodies).toHaveLength(2));
  expect(sendBodies[1]).toEqual({ text: "もう一つ" });
});

it("タスクを見ているとき、viewing に challenge_id と task_id を添える", async () => {
  await open("#/a/alpha/challenges/C-28/tasks/T-40");
  await screen.findByTestId("chat-viewing");
  fireEvent.change(input(), { target: { value: "これ" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() => expect(sendBodies).toHaveLength(1));
  expect(sendBodies[0]).toEqual({
    text: "これ",
    viewing: { challenge_id: "C-28", task_id: "T-40" },
  });
});

it("空白だけの文では、送るボタンは押せない", async () => {
  await open();
  fireEvent.change(input(), { target: { value: "   " } });
  expect(panel().getByRole("button", { name: "送る" })).toBeDisabled();
});

it("変化の知らせ（workspace_changed）を受けると、GET …/chat を読み直す（新しい口は作らない）", async () => {
  await open();
  await loaded();
  chatBody = chatOf({ messages: [msg({ id: 2, body: "新しい返事" })] });
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  expect(await panel().findByText("新しい返事")).toBeInTheDocument();
});

it("選んだエージェントが一覧に無いとき、代わりのエージェントの欄は出さない", async () => {
  window.location.hash = "#/a/nothing/waiting";
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  await screen.findByText(/見つかりません/);
  expect(screen.queryByTestId("chat-panel")).toBeNull();
});

it("欄の見出しに、相手のエージェントの名前が出る", async () => {
  await open("#/a/alpha/waiting");
  expect(panel().getByRole("heading", { level: 2 })).toHaveTextContent("alpha");
});

it("送っている間に打ち足した文は、送信の成功で消えない", async () => {
  await open();
  fireEvent.change(input(), { target: { value: "最初" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  fireEvent.change(input(), { target: { value: "最初の続き" } });
  await waitFor(() => expect(sendBodies).toHaveLength(1));
  openMenu();
  await waitFor(() =>
    expect(panel().getByRole("button", { name: "新しい会話" })).toBeEnabled(),
  );
  expect(input()).toHaveValue("最初の続き");
});

// ---- Issue #1184 の対話の欄の知らせ（AC-182〜AC-186）は、#1771 で画面の端のトーストへ移した ----
// オーナーの決定 2026-12-08: 知らせは画面の端に数秒だけ出して消す。会話の欄には積まない。
// （4 種類の知らせの決まり。flywheel の文はこれと別に欄へ出る。docs/features/chat-speaks-first.md）
// トーストの振る舞いは shell/toasts.test.tsx が確かめる。

const notice = (at: string, over: Partial<Notice> = {}): Notice => ({
  added_count: null,
  at,
  challenge_id: "C-1",
  challenge_title: "課題の題名",
  cycle_id: null,
  end_reason: null,
  kind: "released",
  origin: null,
  task_id: null,
  task_title: null,
  ...over,
});

it("#1771: 会話が開いているときも、知らせを欄の発言の間に出さない", async () => {
  chatBody = chatOf({
    started_at: "2026-11-22T00:00:00.000Z",
    session_id: "s",
    messages: [
      msg({
        id: 1,
        role: "owner",
        body: "最初の発言",
        created_at: "2026-11-22T01:00:00.000Z",
      }),
      msg({ id: 2, body: "返事", created_at: "2026-11-22T03:00:00.000Z" }),
    ],
  });
  noticesBody = [
    notice("2026-11-22T02:00:00.000Z", { challenge_title: "間の課題" }),
  ];
  await open();
  await panel().findByText("返事");
  expect(panel().queryByText(/間の課題/)).toBeNull();
  expect(panel().queryByText("知らせ")).toBeNull();
});

it("#1771: 会話が無いときも、直近の知らせを欄に出さない", async () => {
  noticesBody = [1, 2, 3].map((n) =>
    notice(`2026-11-22T0${n}:00:00.000Z`, { challenge_title: `課題 ${n}` }),
  );
  await open();
  await loaded();
  expect(panel().queryByText(/課題 \d/)).toBeNull();
});

it("AC-186: 知らせがあるときも、送る要求の本文は、送った文だけになる", async () => {
  noticesBody = [
    notice("2026-11-22T02:00:00.000Z", { challenge_title: "知らせの課題" }),
  ];
  await open();
  await loaded();
  fireEvent.change(input(), { target: { value: "送る文" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() => expect(sendBodies).toHaveLength(1));
  expect(sendBodies[0]).toEqual({
    text: "送る文",
    viewing: undefined,
  });
  expect(JSON.stringify(sendBodies[0])).not.toContain("知らせの課題");
});

function setPlatform(platform: string) {
  Object.defineProperty(navigator, "platform", {
    value: platform,
    configurable: true,
  });
}

afterEach(() => {
  // biome-ignore lint/performance/noDelete: jsdom の既定の platform へ戻す
  delete (navigator as unknown as Record<string, unknown>).platform;
});

for (const [platform, mac] of [
  ["MacIntel", true],
  ["Win32", false],
] as const) {
  it(`#1476: ${platform} では ${mac ? "Cmd" : "Ctrl"}+Enter だけで送信し、Enter・Shift+Enter・逆の修飾キー・IME・連打では送らない`, async () => {
    setPlatform(platform);
    const send = {
      key: "Enter",
      ...(mac ? { metaKey: true } : { ctrlKey: true }),
    };
    const other = {
      key: "Enter",
      ...(mac ? { ctrlKey: true } : { metaKey: true }),
    };
    await open();
    await loaded();
    fireEvent.change(input(), { target: { value: "日本語" } });
    expect(fireEvent.keyDown(input(), { key: "Enter" })).toBe(true);
    expect(fireEvent.keyDown(input(), { key: "Enter", shiftKey: true })).toBe(
      true,
    );
    expect(fireEvent.keyDown(input(), other)).toBe(true);
    fireEvent.compositionStart(input());
    fireEvent.keyDown(input(), send);
    fireEvent.compositionEnd(input());
    fireEvent.keyDown(input(), { ...send, isComposing: true });
    fireEvent.keyDown(input(), { ...send, keyCode: 229 });
    expect(sendBodies).toHaveLength(0);
    expect(fireEvent.keyDown(input(), send)).toBe(false);
    fireEvent.keyDown(input(), send);
    fireEvent.keyDown(input(), { ...send, repeat: true });
    await waitFor(() => expect(input()).toHaveValue(""));
    expect(sendBodies).toEqual([{ text: "日本語" }]);
    fireEvent.keyDown(input(), send);
    expect(sendBodies).toHaveLength(1);
    // #1759: 案内は OS によらず同じ文（キーの判定は OS ごと）。
    expect(panel().getByText(SEND_HINT)).toBeTruthy();
  });
}

it("#1475: 応答中もショートカットで次の文を送れる", async () => {
  chatBody = chatOf({ state: "replying" });
  await open();
  await panel().findByRole("button", { name: "止める" });
  fireEvent.change(input(), { target: { value: "続き" } });
  setPlatform("Win32");
  fireEvent.keyDown(input(), { key: "Enter", ctrlKey: true });
  await waitFor(() => expect(sendBodies).toEqual([{ text: "続き" }]));
});

it("#1460: 未送信文はエージェントごとに保持し、折りたたみや切り替えで失わない", async () => {
  await open();
  fireEvent.change(input(), { target: { value: "alpha の下書き" } });
  fireEvent.click(panel().getByRole("button", { name: "対話の欄をたたむ" }));
  fireEvent.click(panel().getByRole("button", { name: "対話の欄を開く" }));
  expect(input()).toHaveValue("alpha の下書き");
  const go = async (name: string) => {
    act(() => {
      window.location.hash = `#/a/${name}/waiting`;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await waitFor(() =>
      expect(panel().getByRole("heading", { level: 2 })).toHaveTextContent(
        name,
      ),
    );
  };
  await go("beta");
  expect(input()).toHaveValue("");
  fireEvent.change(input(), { target: { value: "beta の下書き" } });
  await go("alpha");
  expect(input()).toHaveValue("alpha の下書き");
  await go("beta");
  expect(input()).toHaveValue("beta の下書き");
});

it("#1460: コピーするのは各メッセージの本文そのもの（Markdown を保つ）", async () => {
  const previous = Object.getOwnPropertyDescriptor(navigator, "clipboard");
  const writeText = vi.fn(async () => {});
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
  try {
    chatBody = chatOf({
      messages: [
        msg({ id: 1, role: "owner", body: "こんにちは" }),
        msg({ id: 2, body: "# 返事\n\n- 項目", state: "stopped" }),
      ],
    });
    await open();
    const owner = await panel().findByTestId("chat-message-owner");
    const reply = await panel().findByTestId("chat-message-orchestrator");
    fireEvent.click(
      within(owner).getByRole("button", { name: "メッセージをコピー" }),
    );
    await within(owner).findByText("コピーしました");
    fireEvent.click(
      within(reply).getByRole("button", { name: "メッセージをコピー" }),
    );
    await within(reply).findByText("コピーしました");
    expect(writeText.mock.calls).toEqual([
      ["こんにちは"],
      ["# 返事\n\n- 項目"],
    ]);
  } finally {
    if (previous) Object.defineProperty(navigator, "clipboard", previous);
    else Reflect.deleteProperty(navigator, "clipboard");
  }
});

it("#1460: 下端では追従し、過去の履歴を読んでいる間は追従せず最新位置に戻れる", async () => {
  chatBody = chatOf({
    session_id: "s",
    messages: [msg({ id: 1, body: "初回" })],
  });
  await open();
  await panel().findByText("初回");
  const log = panel().getByTestId("chat-log");
  let height = 500;
  let top = 400;
  Object.defineProperties(log, {
    clientHeight: { get: () => 100 },
    scrollHeight: { get: () => height },
    scrollTop: {
      get: () => top,
      set: (v: number) => {
        top = Math.min(height - 100, v);
      },
    },
  });
  const append = async (id: number, body: string) => {
    height += 100;
    chatBody.messages.push(msg({ id, body }));
    act(() =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
    await panel().findByText(body);
  };
  fireEvent.scroll(log);
  await append(2, "新着1");
  expect(top).toBe(500);
  top = 150;
  fireEvent.scroll(log);
  await append(3, "新着2");
  expect(top).toBe(150);
  fireEvent.click(
    panel().getByRole("button", { name: "最新のメッセージへ ↓" }),
  );
  expect(top).toBe(600);
  await append(4, "新着3");
  expect(top).toBe(700);
});

it("#1460: 送信中に別エージェントへ移っても二重送信せず、成功した相手の文だけを消す", async () => {
  setPlatform("Win32");
  let finishSend: () => void = () => {};
  sendHold = new Promise<void>((resolve) => {
    finishSend = resolve;
  });
  const go = async (name: string) => {
    act(() => {
      window.location.hash = `#/a/${name}/waiting`;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await waitFor(() =>
      expect(panel().getByRole("heading", { level: 2 })).toHaveTextContent(
        name,
      ),
    );
  };
  try {
    await open();
    await loaded();
    fireEvent.change(input(), { target: { value: "alpha の送信" } });
    fireEvent.keyDown(input(), {
      key: "Enter",
      ctrlKey: true,
    });
    await waitFor(() => expect(sendBodies).toHaveLength(1));
    await go("beta");
    fireEvent.change(input(), { target: { value: "beta の下書き" } });
    await go("alpha");
    fireEvent.keyDown(input(), {
      key: "Enter",
      ctrlKey: true,
    });
    expect(sendBodies).toHaveLength(1);
    await go("beta");
    await act(async () => finishSend());
    expect(input()).toHaveValue("beta の下書き");
    await go("alpha");
    expect(input()).toHaveValue("");
  } finally {
    finishSend();
  }
});

it("同じ会話の次の発言に選んだモデルと effort を添え、実測値を区別する", async () => {
  chatBody = chatOf({
    session_id: "session1",
    state: "idle",
    settings: { model: "", effort: "" },
    usage: {
      model: "claude-opus-example",
      effort: "low",
      input_tokens: 25000,
      context_window: 100000,
      model_measured_at: new Date().toISOString(),
      effort_measured_at: new Date().toISOString(),
      context_measured_at: new Date().toISOString(),
    },
  });
  runtimeBody.rate_limits = [
    {
      kind: "session",
      used_percent: 30,
      resets_at: new Date(Date.now() + 60 * 60_000).toISOString(),
      measured_at: new Date().toISOString(),
    },
  ];
  await open();
  openUsage();
  const model = panel().getByLabelText("対話モデル");
  await waitFor(() => expect(model).toBeEnabled());
  expect(
    panel().getByText(/^直近の実行モデル: claude-opus-example（取得 /),
  ).toBeVisible();
  expect(panel().getByText(/^実効 effort: low（取得 /)).toBeVisible();
  expect(
    panel().getByTitle(/^会話のコンテキストを使った割合/),
  ).toHaveTextContent("ctx 25%");
  expect(panel().getByText(/5時間: 30%/)).toBeVisible();
  expect(panel().getByText("週間: —")).toBeVisible();
  fireEvent.change(model, { target: { value: "sonnet" } });
  fireEvent.change(panel().getByLabelText("対話 effort"), {
    target: { value: "medium" },
  });
  fireEvent.change(input(), { target: { value: "次の発言" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() =>
    expect(sendBodies).toEqual([
      {
        text: "次の発言",
        settings: { model: "sonnet", effort: "medium" },
      },
    ]),
  );
});

it("返事や確認の進行中にモデルと effort を変更できない", async () => {
  chatBody = chatOf({ session_id: "session1", state: "replying" });
  await open();
  openUsage();
  await waitFor(() =>
    expect(panel().getByLabelText("対話モデル")).toBeDisabled(),
  );
  expect(panel().getByLabelText("対話 effort")).toBeDisabled();
});

it("送信済みの設定は別タブから更新された会話設定を上書きしない", async () => {
  chatBody = chatOf({
    session_id: "session1",
    settings: { model: "", effort: "" },
  });
  await open();
  openUsage();
  const model = panel().getByLabelText("対話モデル");
  await waitFor(() => expect(model).toBeEnabled());
  fireEvent.change(model, { target: { value: "sonnet" } });
  fireEvent.change(input(), { target: { value: "一通目" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() => expect(input()).toHaveValue(""));
  runtimeBody.models.push({ value: "opus", name: "Opus", efforts: ["high"] });
  chatBody = chatOf({
    session_id: "session1",
    settings: { model: "opus", effort: "high" },
  });
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() => expect(model).toHaveValue("opus"));
  fireEvent.change(input(), { target: { value: "二通目" } });
  fireEvent.click(panel().getByRole("button", { name: "送る" }));
  await waitFor(() => expect(sendBodies).toHaveLength(2));
  expect(sendBodies[1]).toEqual({ text: "二通目" });
});

it("会話の一覧・新しい会話・費用・枠は常には出ず、☰ と「使用量」で開く。モデルとコンテキストは常に見える", async () => {
  chatBody = chatOf({
    cost_usd: 0.42,
    messages: [msg({ id: 1 })],
    usage: {
      model: "claude-opus-example",
      effort: "low",
      input_tokens: 25000,
      context_window: 100000,
      model_measured_at: new Date().toISOString(),
      effort_measured_at: new Date().toISOString(),
      context_measured_at: new Date().toISOString(),
    },
  });
  runtimeBody.rate_limits = [
    {
      kind: "session",
      used_percent: 30,
      resets_at: new Date(Date.now() + 60 * 60_000).toISOString(),
      measured_at: new Date().toISOString(),
    },
  ];
  await open();
  await panel().findByTestId("chat-log");
  expect(
    panel().getByRole("heading", { name: "alpha との対話" }),
  ).toBeVisible();
  expect(panel().queryByRole("button", { name: "会話の一覧" })).toBeNull();
  expect(panel().queryByRole("button", { name: "新しい会話" })).toBeNull();
  expect(panel().queryByTestId("chat-cost")).toBeNull();
  expect(panel().queryByText(/5時間/)).toBeNull();
  expect(panel().getByLabelText("対話モデル")).toBeVisible();
  expect(panel().getByLabelText("対話 effort")).toBeVisible();
  expect(
    panel().getByTitle(/^会話のコンテキストを使った割合/),
  ).toHaveTextContent("ctx 25%");
  openMenu();
  expect(panel().getByTestId("chat-cost")).toHaveTextContent("$0.42");
  expect(panel().getByRole("button", { name: "会話の一覧" })).toBeVisible();
  expect(panel().getByRole("button", { name: "新しい会話" })).toBeVisible();
  openUsage();
  const session = panel().getByText(/5時間: 30%.*に戻る/);
  expect(session).toBeVisible();
  // 戻る時刻は時刻・日付だけ（秒・年は出さない）
  expect(session.textContent).not.toMatch(/\d{1,2}:\d{2}:\d{2}/);
  expect(session.textContent).not.toMatch(/\d{4}/);
  expect(panel().getByText("週間: —")).toBeVisible();
});

// #1759: 試作 v8 に寄せる。☰ は枠なし、モデル・effort・コンテキスト・使用量は 1 行。
it("#1759: ☰ は枠なしのボタン、モデル・effort・コンテキスト・使用量は 1 行に並ぶ", async () => {
  await open();
  await panel().findByTestId("chat-log");
  const css = readFileSync(
    join(import.meta.dirname, "../screens/shell/shell.css"),
    "utf8",
  );
  const ruleOf = (selector: string) => {
    const at = css.indexOf(`${selector} {`);
    return at < 0 ? "" : css.slice(at, css.indexOf("}", at));
  };
  const toggle = panel().getByRole("button", { name: "メニュー" });
  expect(toggle).toHaveClass("chat-menu");
  expect(ruleOf(".chat-header .chat-menu")).toMatch(/border: 0/);
  const line = panel()
    .getByLabelText("対話モデル")
    .closest(".chat-runtime-line");
  expect(line).not.toBeNull();
  const row = within(line as HTMLElement);
  expect(row.getByLabelText("対話 effort")).toBeVisible();
  expect(row.getByTitle(/^会話のコンテキストを使った割合/)).toHaveTextContent(
    /^ctx /,
  );
  expect(row.getByRole("button", { name: "使用量" })).toBeVisible();
  expect(ruleOf(".chat-runtime-line")).toMatch(/flex-wrap: nowrap/);
});

it("☰ のメニューは Escape・外側のクリック・たたむで閉じる", async () => {
  await open();
  await panel().findByTestId("chat-log");
  const toggle = panel().getByRole("button", { name: "メニュー" });
  openMenu();
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  // ☰ とメニューの中を押しても閉じない
  fireEvent.pointerDown(toggle);
  fireEvent.pointerDown(panel().getByRole("button", { name: "新しい会話" }));
  expect(
    panel().getByRole("toolbar", { name: "対話のメニュー" }),
  ).toBeInTheDocument();
  panel().getByRole("button", { name: "新しい会話" }).focus();
  fireEvent.keyDown(document, { key: "Escape" });
  expect(panel().queryByRole("toolbar", { name: "対話のメニュー" })).toBeNull();
  expect(toggle).toHaveFocus();
  // 入力欄で打っている途中の Escape は、メニューを閉じてもフォーカスを奪わない
  openMenu();
  input().focus();
  fireEvent.keyDown(input(), { key: "Escape" });
  expect(panel().queryByRole("toolbar", { name: "対話のメニュー" })).toBeNull();
  expect(input()).toHaveFocus();
  openMenu();
  fireEvent.pointerDown(panel().getByTestId("chat-log"));
  expect(panel().queryByRole("toolbar", { name: "対話のメニュー" })).toBeNull();
  openMenu();
  fireEvent.click(panel().getByRole("button", { name: "対話の欄をたたむ" }));
  fireEvent.click(screen.getByRole("button", { name: "対話の欄を開く" }));
  expect(panel().queryByRole("toolbar", { name: "対話のメニュー" })).toBeNull();
});

// #1771: 対話の欄の残りを試作 v8 に寄せる（オーナーの決定 2026-12-08）。
const shellCss = () =>
  readFileSync(join(import.meta.dirname, "../screens/shell/shell.css"), "utf8");
const shellRule = (selector: string) => {
  const css = shellCss();
  const at = css.indexOf(`\n${selector} {`);
  return at < 0 ? "" : css.slice(at, css.indexOf("}", at));
};

it("#1771: effort の選択はモデルと同じ行に小さく出る（語も選択も一段小さい文字）", async () => {
  await open();
  await loaded();
  const effort = panel().getByLabelText("対話 effort");
  const line = effort.closest(".chat-runtime-line");
  expect(line).not.toBeNull();
  expect(
    within(line as HTMLElement).getByLabelText("対話モデル"),
  ).toBeVisible();
  expect(effort.closest("label")).toHaveClass("chat-runtime-effort");
  expect(shellRule(".chat-runtime-line .chat-runtime-effort")).toMatch(
    /font-size:\s*var\(--text-xs\)/,
  );
});

it("#1771: 使用量の詳しい表は既定で閉じ、押すと欄の上に重ねて開く（欄の高さを押し広げない）", async () => {
  await open();
  await loaded();
  const toggle = panel().getByRole("button", { name: "使用量" });
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  expect(panel().queryByText(/契約利用枠/)).toBeNull();
  fireEvent.click(toggle);
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  const table = panel()
    .getByText(/契約利用枠/)
    .closest(".chat-runtime-usage");
  expect(table).not.toBeNull();
  expect(toggle.getAttribute("aria-controls")).toBe(table?.id);
  expect(shellRule(".chat-runtime-usage")).toMatch(/position:\s*absolute/);
  fireEvent.click(toggle);
  expect(panel().queryByText(/契約利用枠/)).toBeNull();
});

it("#1771: 送るボタンは塗らない淡い枠（主のボタンの橙の塗りから外す）", async () => {
  await open();
  await loaded();
  const send = panel().getByRole("button", { name: "送る" });
  expect(send).toHaveClass("chat-send");
  const rule = shellRule('.chat-actions button[type="submit"].chat-send');
  expect(rule).toMatch(/background:\s*var\(--board-card-bg\)/);
  expect(rule).toMatch(/border-color:\s*var\(--board-border\)/);
  expect(rule).toMatch(/color:\s*var\(--board-fg\)/);
  expect(rule).toMatch(/font-weight:\s*400/);
});

it("#1771: 重ねて開いた使用量の表は、Escape と外側のクリックでも閉じる", async () => {
  await open();
  await loaded();
  const toggle = panel().getByRole("button", { name: "使用量" });
  fireEvent.click(toggle);
  fireEvent.pointerDown(panel().getByText(/契約利用枠/));
  expect(toggle).toHaveAttribute("aria-expanded", "true");
  toggle.focus();
  fireEvent.keyDown(document, { key: "Escape" });
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  expect(toggle).toHaveFocus();
  fireEvent.click(toggle);
  fireEvent.pointerDown(screen.getByTestId("chat-log"));
  expect(toggle).toHaveAttribute("aria-expanded", "false");
});

// ---- docs/features/chat-speaks-first.md S1: flywheel の文 ----
// Toasts の知らせ（#1771）は 4 種類の知らせの決まり。flywheel の文はこれと別に、欄へ出る。

const flywheelChat = () =>
  chatOf({
    started_at: "2026-11-22T00:00:00.000Z",
    session_id: "s",
    messages: [
      msg({
        id: 1,
        role: "flywheel",
        body: "仮決めが 1 件あります",
        created_at: "2026-11-22T01:00:00.000Z",
      }),
    ],
  });

// AC-27b839ba・AC-7acaa1e0・AC-b44b2a18
it("flywheel の文は、札「flywheel」つきの専用の要素で出て、状態の文も読まれ方の文も含まない", async () => {
  chatBody = flywheelChat();
  await open();
  const el = await panel().findByTestId("chat-message-flywheel");
  expect(el).toHaveClass("chat-message", "chat-flywheel");
  expect(within(el).getByText("flywheel")).toBeInTheDocument();
  expect(within(el).getByText("仮決めが 1 件あります")).toBeInTheDocument();
  expect(within(el).queryByTestId("chat-state")).toBeNull();
  expect(within(el).queryByTestId("chat-delivery")).toBeNull();
});

const decisionsChat = (role: "flywheel" | "orchestrator") =>
  chatOf({
    started_at: "2026-11-22T00:00:00.000Z",
    session_id: "s",
    messages: [
      msg({
        id: 1,
        role,
        body: "代わりに決めたことが 3 件あります。[任せた判断](#/a/alpha/decisions)で確かめてください。",
        created_at: "2026-11-22T01:00:00.000Z",
      }),
    ],
  });

it("flywheel の文の「任せた判断」のリンクを押すと、一覧の画面へ移る", async () => {
  chatBody = decisionsChat("flywheel");
  await open();
  const link = await within(
    await panel().findByTestId("chat-message-flywheel"),
  ).findByRole("link", { name: "任せた判断" });
  expect(link).toHaveAttribute("href", "#/a/alpha/decisions");
  expect(link).not.toHaveAttribute("target");
  fireEvent.click(link);
  await waitFor(() => expect(window.location.hash).toBe("#/a/alpha/decisions"));
  expect(await screen.findByTestId("decisions-screen")).toBeInTheDocument();
});

it("実行エンジンの返事の中の同じ形のリンクは、リンクにしない", async () => {
  chatBody = decisionsChat("orchestrator");
  await open();
  const el = await panel().findByTestId("chat-message-orchestrator");
  expect(within(el).queryByRole("link")).toBeNull();
});

// AC-af149cf7
it("最後の発言が flywheel の文のとき、入力欄と送るボタンは使える状態のまま", async () => {
  chatBody = flywheelChat();
  await open();
  await panel().findByTestId("chat-message-flywheel");
  expect(input()).toBeEnabled();
  fireEvent.change(input(), { target: { value: "はい" } });
  expect(panel().getByRole("button", { name: "送る" })).toBeEnabled();
});

it.each([
  [
    "会話がない間の選択は最初の発言に添える",
    null,
    { model: "sonnet", effort: "medium" },
  ],
  ["別の会話での選択は引き継がない", "previous", undefined],
] as const)(
  "#1462: flywheel の文で会話が始まったとき、%s",
  async (_, session, settings) => {
    chatBody = chatOf({ session_id: session });
    await open();
    const model = panel().getByLabelText("対話モデル");
    const effort = panel().getByLabelText("対話 effort");
    await waitFor(() => expect(model).toBeEnabled());
    fireEvent.change(model, { target: { value: "sonnet" } });
    fireEvent.change(effort, { target: { value: "medium" } });

    chatBody = flywheelChat();
    act(() =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
    await panel().findByTestId("chat-message-flywheel");
    expect(model).toHaveValue(settings?.model ?? "");
    expect(effort).toHaveValue(settings?.effort ?? "");
    fireEvent.change(input(), { target: { value: "はい" } });
    fireEvent.click(panel().getByRole("button", { name: "送る" }));
    await waitFor(() =>
      expect(sendBodies).toEqual([
        settings ? { text: "はい", settings } : { text: "はい" },
      ]),
    );
  },
);

describe("使った割合と未取得の「—」", () => {
  const withUsage = (input: number | null, window: number | null) =>
    chatOf({
      session_id: "session1",
      state: "idle",
      usage: {
        model: "m",
        effort: "low",
        input_tokens: input,
        context_window: window,
        model_measured_at: new Date().toISOString(),
        effort_measured_at: new Date().toISOString(),
        context_measured_at: new Date().toISOString(),
      },
    });
  const ctx = () => panel().getByTitle(/^会話のコンテキストを使った割合/);

  it.each([
    [25000, 100000, "ctx 25%"],
    [0, 100000, "ctx 0%"],
    [150000, 100000, "ctx 100%"],
    [12345, 100000, "ctx 12.3%"],
  ])("入力 %i・窓 %i は「%s」", async (input, window, text) => {
    chatBody = withUsage(input, window);
    await open();
    await panel().findByTestId("chat-log");
    expect(ctx()).toHaveTextContent(text);
    const title = ctx().getAttribute("title") ?? "";
    expect(title).toContain("使った");
    expect(title).not.toMatch(/残量|残り/);
  });

  it("詳細にコンテキストの行が出て、枠は使った割合・リセット時刻の無い枠は「リセット —」", async () => {
    chatBody = withUsage(25000, 100000);
    runtimeBody.rate_limits = [
      {
        kind: "session",
        used_percent: 30,
        resets_at: new Date(Date.now() + 60 * 60_000).toISOString(),
        measured_at: new Date().toISOString(),
      },
      {
        kind: "weekly_all",
        used_percent: 62,
        resets_at: null,
        measured_at: new Date().toISOString(),
      },
      {
        kind: "extra",
        used_percent: 10,
        resets_at: null,
        measured_at: new Date().toISOString(),
      },
    ];
    await open();
    openUsage();
    await waitFor(() => expect(panel().getByText(/5時間: 30%/)).toBeVisible());
    expect(panel().getByText(/^コンテキスト: 25%（取得 /)).toBeVisible();
    expect(panel().getByText(/^週間: 62%（リセット —・取得 /)).toBeVisible();
    expect(panel().getByText(/^extra: 10%（リセット —・取得 /)).toBeVisible();
  });

  it("5 つとも値の無い会話は「—」で出る", async () => {
    chatBody = chatOf({
      session_id: "session1",
      state: "idle",
      usage: {
        model: null,
        effort: null,
        input_tokens: null,
        context_window: null,
        model_measured_at: null,
        effort_measured_at: null,
        context_measured_at: null,
      },
    });
    runtimeBody.rate_limits = [];
    await open();
    openUsage();
    expect(ctx()).toHaveTextContent("ctx —");
    expect(panel().getByText("直近の実行モデル: —")).toBeVisible();
    expect(panel().getByText("実効 effort: —")).toBeVisible();
    expect(panel().getByText("コンテキスト: —")).toBeVisible();
    expect(panel().getByText("5時間: —")).toBeVisible();
    expect(panel().getByText("週間: —")).toBeVisible();
  });
});

describe("値を出し続ける・リセット済み・自動の取り直し（S4）", () => {
  const iso = (offsetMs: number) =>
    new Date(Date.now() + offsetMs).toISOString();
  const limit = (
    kind: string,
    used: number,
    resetsInMs: number | null,
    agoMs = 0,
  ) => ({
    kind,
    used_percent: used,
    resets_at: resetsInMs === null ? null : iso(resetsInMs),
    measured_at: iso(-agoMs),
  });
  const runtimeCalls = () => runtimeCount;
  const ctx = () => panel().getByTitle(/^会話のコンテキストを使った割合/);

  it("枠の取り直しに失敗しても、残してある枠と会話の値が消えず、「不明」「更新が必要」は出ない", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [
        limit("session", 30, 3_600_000),
        limit("weekly_all", 62, 7_200_000),
      ],
      usage: {
        model: "m1",
        effort: "low",
        input_tokens: 25000,
        context_window: 100000,
        model_measured_at: iso(0),
        effort_measured_at: iso(0),
        context_measured_at: iso(0),
      },
    });
    runtimeFail = true;
    await open();
    openUsage();
    await waitFor(() =>
      expect(panel().getByText("取得できませんでした。")).toBeVisible(),
    );
    expect(panel().getByText(/^5時間: 30%（.*取得 /)).toBeVisible();
    expect(panel().getByText(/^週間: 62%（.*取得 /)).toBeVisible();
    expect(panel().getByText(/^コンテキスト: 25%（取得 /)).toBeVisible();
    expect(panel().getByText(/古い値/)).toBeVisible();
    expect(screen.getByTestId("chat-panel").textContent).not.toMatch(
      /不明|更新が必要/,
    );
  });

  it("枠の取り直しが終わるのを待たずに、残してある枠が先に出る", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [limit("session", 30, 3_600_000)],
    });
    runtimeHold = new Promise<void>(() => {});
    await open();
    openUsage();
    await waitFor(() => expect(panel().getByText(/^5時間: 30%/)).toBeVisible());
  });

  it("リセット時刻を過ぎた枠は前の割合のまま「リセット済み」と出て、1 回だけ自動で取り直し、新しい値で外れる", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      chatBody = chatOf({
        session_id: "s",
        rate_limits: [limit("session", 30, 60_000, 3_000)],
      });
      runtimeBody.rate_limits = [limit("session", 30, 60_000, 3_000)];
      await open();
      openUsage();
      await waitFor(() => expect(runtimeCalls()).toBe(1));
      runtimeBody.rate_limits = [];
      await act(async () => {
        await vi.advanceTimersByTimeAsync(61_000);
      });
      await waitFor(() => expect(runtimeCalls()).toBe(2));
      // リセット後も古い値しか返らない: 前の値と「リセット済み」のまま、5 分の間は取り直さない。
      expect(
        panel().getByText(/^5時間: 30%（リセット済み・取得 /),
      ).toBeVisible();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(4 * 60_000);
      });
      expect(runtimeCalls()).toBe(2);
      runtimeBody.rate_limits = [limit("session", 5, 5 * 3_600_000)];
      await act(async () => {
        await vi.advanceTimersByTimeAsync(61_000);
      });
      await waitFor(() => expect(runtimeCalls()).toBe(3));
      await waitFor(() =>
        expect(panel().getByText(/^5時間: 5%（/)).toBeVisible(),
      );
      expect(panel().queryByText(/リセット済み/)).toBeNull();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10 * 60_000);
      });
      expect(runtimeCalls()).toBe(3);
    } finally {
      vi.useRealTimers();
    }
  });

  it("画面が裏の間は取り直さず、表に戻すと取り直す。変化の知らせでは取り直しが増えない", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [limit("session", 30, -1_000, 60_000)],
    });
    runtimeBody.rate_limits = [limit("session", 30, -1_000, 60_000)];
    const visibility = vi.spyOn(document, "visibilityState", "get");
    visibility.mockReturnValue("hidden");
    try {
      await open();
      await waitFor(() => expect(runtimeCalls()).toBe(1)); // 欄を開いた時の取り直し
      act(() =>
        FakeEventSource.latest.send({
          type: "workspace_changed",
          workspace: "alpha",
        }),
      );
      await new Promise((r) => setTimeout(r, 20));
      expect(runtimeCalls()).toBe(1);
      visibility.mockReturnValue("visible");
      act(() => {
        document.dispatchEvent(new Event("visibilitychange"));
      });
      await waitFor(() => expect(runtimeCalls()).toBe(2));
    } finally {
      visibility.mockRestore();
    }
  });

  const usageOf = (model: string, at: string, input = 25000) => ({
    model,
    effort: "low",
    input_tokens: input,
    context_window: 100000,
    model_measured_at: at,
    effort_measured_at: at,
    context_measured_at: at,
  });
  const goTo = async (name: string) => {
    act(() => {
      window.location.hash = `#/a/${name}/waiting`;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await waitFor(() =>
      expect(panel().getByRole("heading", { level: 2 })).toHaveTextContent(
        name,
      ),
    );
  };
  const never = () => new Promise<void>(() => {});
  const advance = (ms: number) =>
    act(async () => {
      await vi.advanceTimersByTimeAsync(ms);
    });
  const withClock = async (body: () => Promise<void>) => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      await body();
    } finally {
      vi.useRealTimers();
    }
  };

  it("会話の読み直しに失敗しても、実行モデル・effort・コンテキスト・5 時間の枠・週の枠が残り、失敗の文が出る", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [
        limit("session", 30, 3_600_000),
        limit("weekly_all", 62, 7_200_000),
      ],
      usage: usageOf("m1", iso(0)),
    });
    await open();
    openUsage();
    await waitFor(() => expect(panel().getByText(/^5時間: 30%/)).toBeVisible());
    chatFail = true;
    act(() =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
    await panel().findByTestId("chat-load-error");
    expect(panel().getByText(/^直近の実行モデル: m1（取得 /)).toBeVisible();
    expect(panel().getByText(/^実効 effort: low（取得 /)).toBeVisible();
    expect(panel().getByText(/^コンテキスト: 25%（取得 /)).toBeVisible();
    expect(panel().getByText(/^5時間: 30%（/)).toBeVisible();
    expect(panel().getByText(/^週間: 62%（/)).toBeVisible();
  });

  it("枠ごとに 5 分を過ぎると「・古い値」が付く", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [
        limit("session", 30, 3_600_000, 1_000),
        limit("weekly_all", 62, 7_200_000, 6 * 60_000),
      ],
    });
    runtimeBody.rate_limits = [];
    await open();
    openUsage();
    await waitFor(() =>
      expect(panel().getByText(/契約利用枠.*・古い値/)).toBeVisible(),
    );
  });

  it("新しい会話の直後に読み直しが失敗しても、前の会話の値は出ない", async () => {
    chatBody = chatOf({
      session_id: "s",
      usage: {
        model: "m1",
        effort: "low",
        input_tokens: 25000,
        context_window: 100000,
        model_measured_at: iso(0),
        effort_measured_at: iso(0),
        context_measured_at: iso(0),
      },
    });
    await open();
    await waitFor(() =>
      expect(
        panel().getByTitle(/^会話のコンテキストを使った割合/),
      ).toHaveTextContent("ctx 25%"),
    );
    chatFail = true;
    fireEvent.change(input(), { target: { value: "/clear" } });
    fireEvent.click(panel().getByRole("button", { name: "送る" }));
    await waitFor(() => expect(calls).toContain("new"));
    await waitFor(() =>
      expect(
        panel().getByTitle(/^会話のコンテキストを使った割合/),
      ).toHaveTextContent("ctx —"),
    );
  });

  it("リセット済みの枠に、同じ過去のリセット時刻の値が返っても前の値のまま", async () => {
    const past = iso(-60_000);
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [
        {
          kind: "session",
          used_percent: 30,
          resets_at: past,
          measured_at: iso(-120_000),
        },
      ],
    });
    runtimeBody.rate_limits = [
      {
        kind: "session",
        used_percent: 35,
        resets_at: past,
        measured_at: iso(0),
      },
    ];
    await open();
    openUsage();
    await waitFor(() => expect(runtimeCalls()).toBeGreaterThan(0));
    await waitFor(() =>
      expect(panel().getByText(/^5時間: 30%（リセット済み/)).toBeVisible(),
    );
  });

  it("Codex の保存済みの枠は、取り直しの前も Codex の枠として出る", async () => {
    chatBody = chatOf({
      session_id: "s",
      engine: "codex",
      rate_limits: [limit("session", 30, 3_600_000)],
    });
    runtimeFail = true;
    await open();
    openUsage();
    await waitFor(() =>
      expect(panel().getByText(/契約利用枠（Codex アカウント）/)).toBeVisible(),
    );
  });

  it("値のある会話で「新しい会話」を始めると、3 つの値は「—」（取得時刻なし）になり、5 時間の枠と週の枠は残る", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [
        limit("session", 30, 3_600_000),
        limit("weekly_all", 62, 7_200_000),
      ],
      usage: usageOf("m1", iso(0)),
    });
    await open();
    openUsage();
    await waitFor(() =>
      expect(panel().getByText(/^直近の実行モデル: m1（取得 /)).toBeVisible(),
    );
    openMenu();
    fireEvent.click(panel().getByRole("button", { name: "新しい会話" }));
    await waitFor(() => expect(calls).toContain("new"));
    await waitFor(() =>
      expect(panel().getByText("直近の実行モデル: —")).toBeVisible(),
    );
    expect(panel().getByText("実効 effort: —")).toBeVisible();
    expect(panel().getByText("コンテキスト: —")).toBeVisible();
    expect(ctx()).toHaveTextContent("ctx —");
    expect(panel().getByText(/^5時間: 30%（/)).toBeVisible();
    expect(panel().getByText(/^週間: 62%（/)).toBeVisible();
  });

  it("閉じた会話を「続ける」で開くと、3 つの値と取得時刻がその会話のものになり、直前の会話の値は出ない", async () => {
    const past = "2026-12-01T03:04:00.000Z";
    chatBody = chatOf({
      session_id: "s-now",
      rate_limits: [limit("session", 30, 3_600_000)],
      usage: usageOf("m-before", iso(0), 25000),
    });
    resumedBody = chatOf({
      session_id: "s-closed",
      rate_limits: [limit("session", 30, 3_600_000)],
      usage: usageOf("m-resumed", past, 50000),
    });
    await open();
    openUsage();
    await waitFor(() =>
      expect(panel().getByText(/^直近の実行モデル: m-before/)).toBeVisible(),
    );
    openMenu();
    fireEvent.click(panel().getByRole("button", { name: "会話の一覧" }));
    fireEvent.click(await panel().findByRole("button", { name: "続ける" }));
    await waitFor(() => expect(ctx()).toHaveTextContent("ctx 50%"));
    // 一覧を閉じた後の使用量の表で確かめる。
    openUsage();
    const at = shortTime(past);
    expect(
      panel().getByText(`直近の実行モデル: m-resumed（取得 ${at}）`),
    ).toBeVisible();
    expect(panel().getByText(`実効 effort: low（取得 ${at}）`)).toBeVisible();
    expect(panel().getByText(`コンテキスト: 50%（取得 ${at}）`)).toBeVisible();
    expect(screen.getByTestId("chat-panel").textContent).not.toContain(
      "m-before",
    );
  });

  it.each([
    ["移った先の応答が届く前", { hold: true }],
    ["移った先の応答が失敗したとき", { fail: true }],
  ])(
    "別のエージェントへ移ると、%sも、前のエージェントの 5 つの値が出ない",
    async (_, mode) => {
      chatBody = chatOf({
        session_id: "s",
        rate_limits: [
          limit("session", 30, 3_600_000),
          limit("weekly_all", 62, 7_200_000),
        ],
        usage: usageOf("m-alpha", iso(0)),
      });
      await open();
      openUsage();
      await waitFor(() =>
        expect(panel().getByText(/^5時間: 30%/)).toBeVisible(),
      );
      await waitFor(() => expect(runtimeCalls()).toBe(1));
      runtimeFail = true;
      if ("hold" in mode) chatHoldByAgent.beta = never();
      else chatFailByAgent.beta = true;
      await goTo("beta");
      expect(panel().getByRole("heading", { level: 2 })).toHaveTextContent(
        "beta",
      );
      await waitFor(() => expect(runtimeCalls()).toBe(2));
      openUsage();
      expect(ctx()).toHaveTextContent("ctx —");
      expect(panel().getByText("直近の実行モデル: —")).toBeVisible();
      expect(panel().getByText("実効 effort: —")).toBeVisible();
      expect(panel().getByText("コンテキスト: —")).toBeVisible();
      expect(panel().getByText("5時間: —")).toBeVisible();
      expect(panel().getByText("週間: —")).toBeVisible();
      const text = screen.getByTestId("chat-panel").textContent ?? "";
      expect(text).not.toContain("m-alpha");
      expect(text).not.toMatch(/30%|62%/);
    },
  );

  it("実行エンジンが替わると、前の実行エンジンの枠の値（取り直しで得た分を含む）が出ない", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [limit("session", 30, 3_600_000)],
    });
    runtimeBody.rate_limits = [limit("extra", 10, null)];
    await open();
    openUsage();
    await waitFor(() => expect(panel().getByText(/^extra: 10%/)).toBeVisible());
    expect(panel().getByText(/契約利用枠（Claude アカウント）/)).toBeVisible();
    runtimeHold = never();
    chatBody = chatOf({ session_id: "s2", engine: "codex", rate_limits: [] });
    act(() =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
    await waitFor(() =>
      expect(panel().getByText(/契約利用枠（Codex アカウント）/)).toBeVisible(),
    );
    await waitFor(() => expect(runtimeCalls()).toBe(2));
    expect(panel().getByText("5時間: —")).toBeVisible();
    expect(panel().getByText("週間: —")).toBeVisible();
    expect(panel().queryByText(/^extra:/)).toBeNull();
    expect(screen.getByTestId("chat-panel").textContent).not.toMatch(/30%|10%/);
  });

  it("会話が無く engine が codex のとき、見出しは Codex アカウントで、枠・追加の枠・モデルの一覧が出る", async () => {
    chatBody = chatOf({ session_id: null, engine: "codex", rate_limits: [] });
    runtimeBody = {
      measured_at: new Date().toISOString(),
      engine: "codex",
      models: [{ name: "GPT", value: "gpt-x", efforts: ["low", "high"] }],
      rate_limits: [
        limit("session", 20, 3_600_000),
        limit("weekly_all", 40, 7_200_000),
        limit("extra", 10, null),
      ],
    };
    await open();
    openUsage();
    await waitFor(() => expect(panel().getByText(/^extra: 10%/)).toBeVisible());
    expect(panel().getByText(/契約利用枠（Codex アカウント）/)).toBeVisible();
    expect(panel().getByText(/^5時間: 20%/)).toBeVisible();
    expect(panel().getByText(/^週間: 40%/)).toBeVisible();
    expect(
      within(panel().getByLabelText("対話モデル")).getByText("GPT"),
    ).toBeInTheDocument();
  });

  it("Codex の会話で「新しい会話」を始めた後も Codex の枠とモデルの一覧が出て、会話の 3 つの値だけが「—」になる", async () => {
    chatBody = chatOf({
      session_id: "s",
      engine: "codex",
      rate_limits: [],
      usage: usageOf("m1", iso(0)),
    });
    runtimeBody = {
      measured_at: new Date().toISOString(),
      engine: "codex",
      models: [{ name: "GPT", value: "gpt-x", efforts: ["low", "high"] }],
      rate_limits: [limit("session", 20, 3_600_000), limit("extra", 10, null)],
    };
    await open();
    openUsage();
    await waitFor(() => expect(panel().getByText(/^extra: 10%/)).toBeVisible());
    openMenu();
    fireEvent.click(panel().getByRole("button", { name: "新しい会話" }));
    await waitFor(() => expect(calls).toContain("new"));
    await waitFor(() =>
      expect(panel().getByText("直近の実行モデル: —")).toBeVisible(),
    );
    expect(panel().getByText("実効 effort: —")).toBeVisible();
    expect(panel().getByText("コンテキスト: —")).toBeVisible();
    expect(panel().getByText(/契約利用枠（Codex アカウント）/)).toBeVisible();
    expect(panel().getByText(/^extra: 10%/)).toBeVisible();
    expect(
      within(panel().getByLabelText("対話モデル")).getByText("GPT"),
    ).toBeInTheDocument();
  });

  it("Claude の会話を閉じて Codex の宣言に戻ると、Claude の枠とモデルの一覧が出ない", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [limit("session", 30, 3_600_000)],
    });
    runtimeBody.rate_limits = [limit("extra", 10, null)];
    await open();
    openUsage();
    await waitFor(() => expect(panel().getByText(/^extra: 10%/)).toBeVisible());
    runtimeBody = {
      measured_at: new Date().toISOString(),
      engine: "codex",
      models: [{ name: "GPT", value: "gpt-x", efforts: ["low"] }],
      rate_limits: [],
    };
    runtimeHold = never();
    chatBody = chatOf({ session_id: null, engine: "codex", rate_limits: [] });
    act(() =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
    await waitFor(() =>
      expect(panel().getByText(/契約利用枠（Codex アカウント）/)).toBeVisible(),
    );
    expect(panel().queryByText(/^extra:/)).toBeNull();
    expect(screen.getByTestId("chat-panel").textContent).not.toMatch(/30%|10%/);
    expect(panel().queryByText("Sonnet")).toBeNull();
  });

  it("枠が 5 分以内でも取り直しが失敗すると「・古い値」が付き、次の取り直しを始めると、応答が止まったままでも外れる", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [limit("session", 30, 3_600_000, 1_000)],
    });
    runtimeFail = true;
    await open();
    openUsage();
    await waitFor(() =>
      expect(panel().getByText("取得できませんでした。")).toBeVisible(),
    );
    expect(panel().getByText(/契約利用枠.*・古い値/)).toBeVisible();
    runtimeFail = false;
    runtimeHold = never();
    fireEvent.click(panel().getByRole("button", { name: "更新" }));
    await panel().findByRole("button", { name: "取得中…" });
    expect(panel().queryByText(/古い値/)).toBeNull();
    expect(panel().queryByText("取得できませんでした。")).toBeNull();
  });

  it("取り直しが失敗した後に画面を読み直す（作り直す）と、枠が 5 分以内なら「・古い値」は付かない", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [limit("session", 30, 3_600_000, 1_000)],
    });
    runtimeFail = true;
    const first = await open();
    openUsage();
    await waitFor(() =>
      expect(panel().getByText(/契約利用枠.*・古い値/)).toBeVisible(),
    );
    first.unmount();
    FakeEventSource.instances = [];
    runtimeFail = false;
    runtimeHold = never();
    await open();
    openUsage();
    await waitFor(() => expect(panel().getByText(/^5時間: 30%/)).toBeVisible());
    expect(panel().getByText(/契約利用枠/)).toBeVisible();
    expect(panel().queryByText(/古い値/)).toBeNull();
  });

  it("出ている枠がどれも 5 分以内なら「・古い値」は付かず、5 分を過ぎると付く", async () => {
    await withClock(async () => {
      chatBody = chatOf({
        session_id: "s",
        rate_limits: [
          limit("session", 30, 3_600_000, 1_000),
          limit("weekly_all", 62, 7_200_000, 2 * 60_000),
        ],
      });
      runtimeBody.rate_limits = [];
      await open();
      openUsage();
      await waitFor(() => expect(runtimeCalls()).toBe(1));
      await waitFor(() =>
        expect(panel().getByText(/^週間: 62%/)).toBeVisible(),
      );
      expect(panel().queryByText(/古い値/)).toBeNull();
      await advance(2 * 60_000);
      expect(panel().queryByText(/古い値/)).toBeNull();
      await advance(90_000);
      expect(panel().getByText(/契約利用枠.*・古い値/)).toBeVisible();
    });
  });

  it("リセット時刻を過ぎた後の取り直しが失敗しても、前の値と「リセット済み」が残り、5 分の間は要求が出ず、5 分の後に 1 回だけ出る", async () => {
    await withClock(async () => {
      chatBody = chatOf({
        session_id: "s",
        rate_limits: [limit("session", 30, 60_000, 3_000)],
      });
      runtimeBody.rate_limits = [limit("session", 30, 60_000, 3_000)];
      await open();
      openUsage();
      await waitFor(() => expect(runtimeCalls()).toBe(1));
      runtimeFail = true;
      await advance(61_000);
      await waitFor(() => expect(runtimeCalls()).toBe(2));
      await panel().findByText("取得できませんでした。");
      expect(
        panel().getByText(/^5時間: 30%（リセット済み・取得 /),
      ).toBeVisible();
      await advance(4 * 60_000);
      expect(runtimeCalls()).toBe(2);
      await advance(61_000);
      await waitFor(() => expect(runtimeCalls()).toBe(3));
      expect(
        panel().getByText(/^5時間: 30%（リセット済み・取得 /),
      ).toBeVisible();
      await advance(4 * 60_000);
      expect(runtimeCalls()).toBe(3);
    });
  });

  it("リセット時刻を過ぎた古い値が返ったときも、前の値と「リセット済み」のまま、5 分の間は要求が出ず、5 分の後に 1 回だけ出る", async () => {
    await withClock(async () => {
      chatBody = chatOf({
        session_id: "s",
        rate_limits: [limit("session", 30, 60_000, 3_000)],
      });
      runtimeBody.rate_limits = [limit("session", 30, 60_000, 3_000)];
      await open();
      openUsage();
      await waitFor(() => expect(runtimeCalls()).toBe(1));
      // 返るのは、前より古いリセット時刻（過去）の値。
      runtimeBody.rate_limits = [limit("session", 40, 0, 0)];
      await advance(61_000);
      await waitFor(() => expect(runtimeCalls()).toBe(2));
      expect(
        panel().getByText(/^5時間: 30%（リセット済み・取得 /),
      ).toBeVisible();
      await advance(4 * 60_000);
      expect(runtimeCalls()).toBe(2);
      await advance(61_000);
      await waitFor(() => expect(runtimeCalls()).toBe(3));
      await advance(4 * 60_000);
      expect(runtimeCalls()).toBe(3);
    });
  });

  it("取り直しの応答を止めたまま、時計をリセット時刻や 5 分の先へ進めても、要求は重ならない", async () => {
    await withClock(async () => {
      chatBody = chatOf({
        session_id: "s",
        rate_limits: [limit("session", 30, 60_000, 3_000)],
      });
      runtimeHold = never();
      await open();
      await waitFor(() => expect(runtimeCalls()).toBe(1));
      await advance(61_000);
      expect(runtimeCalls()).toBe(1);
      await advance(6 * 60_000);
      expect(runtimeCalls()).toBe(1);
      await advance(30 * 60_000);
      expect(runtimeCalls()).toBe(1);
    });
  });

  it("欄を閉じている間にリセット時刻を過ぎても要求は出ず、開くと出る", async () => {
    await withClock(async () => {
      chatBody = chatOf({
        session_id: "s",
        rate_limits: [limit("session", 30, 60_000, 3_000)],
      });
      runtimeBody.rate_limits = [limit("session", 30, 60_000, 3_000)];
      await open();
      await waitFor(() => expect(runtimeCalls()).toBe(1));
      fireEvent.click(
        panel().getByRole("button", { name: "対話の欄をたたむ" }),
      );
      await advance(61_000);
      await advance(10 * 60_000);
      expect(runtimeCalls()).toBe(1);
      fireEvent.click(panel().getByRole("button", { name: "対話の欄を開く" }));
      await waitFor(() => expect(runtimeCalls()).toBe(2));
    });
  });

  it("一覧・状況・あなた待ちの読み取りが止まっていても、合図で会話の新しい返信が出て、会話の要求は 1 つ", async () => {
    const first = msg({ id: 1, body: "最初の返事" });
    chatBody = chatOf({ session_id: "s", messages: [first] });
    await open();
    await loaded();
    stallOthers = new Promise<never>(() => {});
    const before = chatCount;
    chatBody = chatOf({
      session_id: "s",
      messages: [first, msg({ id: 2, body: "新しい返事" })],
    });
    act(() =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
    await screen.findByText(/新しい返事/);
    await act(async () => {});
    expect(chatCount).toBe(before + 1);
  });

  it("画面が表に出ている間も、変化の知らせでは取り直しが増えない", async () => {
    chatBody = chatOf({
      session_id: "s",
      rate_limits: [limit("session", 30, 3_600_000, 3_000)],
    });
    await open();
    await waitFor(() => expect(runtimeCalls()).toBe(1));
    expect(document.visibilityState).toBe("visible");
    const before = chatCount;
    act(() =>
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      }),
    );
    await waitFor(() => expect(chatCount).toBeGreaterThan(before));
    await waitFor(() =>
      expect(screen.getByTestId("chat-log")).toHaveAttribute(
        "aria-busy",
        "false",
      ),
    );
    expect(runtimeCalls()).toBe(1);
  });
});

// ---- /compact（S5） ----

describe("/compact の送り方", () => {
  const sendText = async (value: string) => {
    fireEvent.change(input(), { target: { value } });
    fireEvent.click(panel().getByRole("button", { name: "送る" }));
  };

  it.each([
    ["/compact", ""],
    ["  /compact  ", ""],
    ["/compact 決めたことは残して", "決めたことは残して"],
    ["/compact\u3000全角の区切り", "全角の区切り"],
    ["/compact\n改行の区切り", "改行の区切り"],
    ["/compact\tタブの区切り", "タブの区切り"],
    ["/compact 1 行目\n2 行目\n", "1 行目\n2 行目"],
  ])(
    "AC-7faff60a・AC-3cd47a15・AC-596340fb: %j は圧縮の口へ instructions=%j で送り、発言の口へは出さない",
    async (value, instructions) => {
      chatBody = chatOf({
        messages: [msg({ id: 1, role: "owner", body: "前" })],
      });
      await open();
      await panel().findByText("前");
      await sendText(value);
      await waitFor(() => expect(calls).toEqual(["compact"]));
      expect(compactBodies).toEqual([{ instructions }]);
      expect(sendBodies).toHaveLength(0);
      await waitFor(() => expect(input()).toHaveValue(""));
    },
  );

  it.each([
    "/compactはできる？",
    "/compaction",
    "/compact。",
    "前置き /compact",
    "/model",
    "/cost",
  ])(
    "AC-97df9744・AC-f72cef05: %j は圧縮にせず、普通の発言の口へ送る",
    async (value) => {
      await open();
      await loaded();
      await sendText(value);
      await waitFor(() => expect(calls).toEqual(["send"]));
      expect(sendBodies).toEqual([{ text: value }]);
      expect(compactBodies).toHaveLength(0);
    },
  );

  it("圧縮を送っている間に打ち足した分は消さない", async () => {
    await open();
    await loaded();
    // 送る操作の直後（口の応答の前）に欄を書き換える。送った文と違うので、送り終えても消えない。
    await sendText("/compact");
    fireEvent.change(input(), { target: { value: "/compact 打ち足し" } });
    await waitFor(() => expect(calls).toEqual(["compact"]));
    await waitFor(() => expect(chatCount).toBeGreaterThan(1));
    expect(input()).toHaveValue("/compact 打ち足し");
  });

  it("AC-05aab580: 返事の進行中は、/compact も残してほしいことを添えた形も送れない（ボタンもキーも）", async () => {
    setPlatform("MacIntel");
    chatBody = chatOf({ state: "replying" });
    await open();
    await panel().findByRole("button", { name: "止める" });
    for (const value of ["/compact", "/compact 残して"]) {
      fireEvent.change(input(), { target: { value } });
      expect(panel().getByRole("button", { name: "送る" })).toBeDisabled();
      fireEvent.keyDown(input(), { key: "Enter", metaKey: true });
    }
    expect(calls).toEqual([]);
    expect(sendBodies).toHaveLength(0);
  });

  it("AC-05aab580: Ctrl+Enter（Mac 以外）でも、返事の進行中は /compact の要求が出ない", async () => {
    setPlatform("Win32");
    chatBody = chatOf({ state: "replying" });
    await open();
    await panel().findByRole("button", { name: "止める" });
    for (const value of ["/compact", "/compact 残して"]) {
      fireEvent.change(input(), { target: { value } });
      fireEvent.keyDown(input(), { key: "Enter", ctrlKey: true });
    }
    expect(calls).toEqual([]);
    expect(sendBodies).toHaveLength(0);
  });

  it("圧縮の進行中は、/compact は送れない", async () => {
    chatBody = chatOf({
      messages: [
        msg({ id: 1, role: "owner", body: "/compact", kind: "compact" }),
        msg({ id: 2, kind: "compact", state: "replying" }),
      ],
    });
    await open();
    await panel().findByRole("button", { name: "止める" });
    fireEvent.change(input(), { target: { value: "/compact" } });
    expect(panel().getByRole("button", { name: "送る" })).toBeDisabled();
    expect(calls).toEqual([]);
  });

  it("読まれていない追加の指示がある間（返事は進行中でない）も、/compact は送れない", async () => {
    setPlatform("MacIntel");
    chatBody = chatOf({
      state: "idle",
      messages: [msg({ id: 1, role: "owner", body: "前" })],
      additions: [
        {
          id: 8,
          body: "渡した指示",
          state: "sent",
          created_at: "2026-11-22T00:00:02.000Z",
          viewing: null,
        },
      ],
    });
    await open();
    await panel().findByRole("button", { name: "止める" });
    for (const value of ["/compact", "/compact 残して"]) {
      fireEvent.change(input(), { target: { value } });
      expect(panel().getByRole("button", { name: "送る" })).toBeDisabled();
      fireEvent.keyDown(input(), { key: "Enter", metaKey: true });
    }
    expect(calls).toEqual([]);
    expect(sendBodies).toHaveLength(0);
  });

  it("AC-f871addc・AC-daa83436・AC-b7fea363: Codex の会話で送ると、どの口にも要求を出さず、使えない旨を出して文を残す", async () => {
    chatBody = chatOf({
      engine: "codex",
      messages: [msg({ id: 1, role: "owner", body: "前" })],
    });
    await open();
    await panel().findByText("前");
    for (const value of ["/compact", "/compact 残して"]) {
      await sendText(value);
      expect(await panel().findByTestId("chat-error")).toHaveTextContent(
        "Codex の会話では /compact を使えません。",
      );
      expect(input()).toHaveValue(value);
    }
    expect(calls).toEqual([]);
  });

  it("Codex の会話でも、会話が無いとき（engine だけが読める）は使えない旨を出し、要求を出さない", async () => {
    chatBody = chatOf({ engine: "codex" });
    await open();
    await loaded();
    await sendText("/compact");
    expect(await panel().findByTestId("chat-error")).toHaveTextContent(
      "Codex の会話では /compact を使えません。",
    );
    expect(input()).toHaveValue("/compact");
    expect(calls).toEqual([]);
  });

  it("Codex の会話でも、/compactはできる？ は普通の発言として送る", async () => {
    chatBody = chatOf({ engine: "codex" });
    await open();
    await loaded();
    await sendText("/compactはできる？");
    await waitFor(() => expect(calls).toEqual(["send"]));
  });

  it("engine がまだ読めていないときは、決めつけずに圧縮の口へ送る", async () => {
    await open();
    await loaded();
    await sendText("/compact");
    await waitFor(() => expect(calls).toEqual(["compact"]));
  });

  it("AC-f225b2f3・AC-02edee94: 要約する会話が無いと断られたら、その文を出し、入力欄の文を残す", async () => {
    compactError = new ApiError(
      "chat_nothing_to_compact",
      "nothing to compact",
      409,
    );
    await open();
    await loaded();
    await sendText("/compact");
    expect(await panel().findByTestId("chat-error")).toHaveTextContent(
      "要約する会話がまだありません。",
    );
    expect(input()).toHaveValue("/compact");
    expect(calls).toEqual(["compact"]);
    expect(sendBodies).toHaveLength(0);
  });

  it("実行エンジンが無い（503）ときは、いまの発言と同じ文を出し、入力欄の文を残す", async () => {
    compactError = new ApiError("engine_unavailable", "x", 503);
    await open();
    await loaded();
    await sendText("/compact 残して");
    expect(await panel().findByTestId("chat-error")).toHaveTextContent(
      "実行エンジンが見つかりません。",
    );
    expect(input()).toHaveValue("/compact 残して");
  });

  it("その他の 409 は、サーバの文を出し、入力欄の文を残す", async () => {
    compactError = new ApiError("conflict", "返事が進行中です", 409);
    await open();
    await loaded();
    await sendText("/compact");
    expect(await panel().findByTestId("chat-error")).toHaveTextContent(
      "返事が進行中です",
    );
    expect(input()).toHaveValue("/compact");
  });

  it("圧縮では、欄で選びかけているモデルと effort を捨てず、次の発言へ持ち越す", async () => {
    chatBody = chatOf({
      session_id: "s1",
      settings: { model: "default", effort: "low" },
      messages: [msg({ id: 1, role: "owner", body: "前" })],
    });
    await open();
    await panel().findByText("前");
    fireEvent.change(await panel().findByLabelText("対話モデル"), {
      target: { value: "sonnet" },
    });
    await sendText("/compact");
    await waitFor(() => expect(calls).toEqual(["compact"]));
    await waitFor(() => expect(input()).toHaveValue(""));
    expect(compactBodies).toEqual([{ instructions: "" }]);
    await sendText("続き");
    await waitFor(() => expect(calls).toEqual(["compact", "send"]));
    expect(
      (sendBodies[0] as { settings?: { model: string } }).settings?.model,
    ).toBe("sonnet");
  });
});

describe("追加の指示と設定の持ち越し", () => {
  it("圧縮中に送った発言（設定を付けない）では、選びかけのモデルを消さず、次の発言へ持ち越す", async () => {
    chatBody = chatOf({
      session_id: "s1",
      state: "replying",
      settings: { model: "default", effort: "low" },
      messages: [
        msg({ id: 1, role: "owner", body: "/compact", kind: "compact" }),
        msg({ id: 2, kind: "compact", state: "replying" }),
      ],
    });
    await open();
    await panel().findByRole("button", { name: "止める" });
    fireEvent.change(await panel().findByLabelText("対話モデル"), {
      target: { value: "sonnet" },
    });
    // 圧縮中の送信が終わる前に、圧縮が終わった状態へ替える。
    let release = () => {};
    sendHold = new Promise<void>((r) => {
      release = r;
    });
    fireEvent.change(input(), { target: { value: "圧縮中の発言" } });
    fireEvent.click(panel().getByRole("button", { name: "送る" }));
    await waitFor(() => expect(calls).toEqual(["send"]));
    expect(sendBodies[0]).toEqual({ text: "圧縮中の発言" });
    chatBody = chatOf({
      session_id: "s1",
      settings: { model: "default", effort: "low" },
      messages: [msg({ id: 1, role: "owner", body: "前" })],
    });
    sendHold = null;
    release();
    await waitFor(() => expect(input()).toHaveValue(""));
    fireEvent.change(input(), { target: { value: "次の発言" } });
    fireEvent.click(panel().getByRole("button", { name: "送る" }));
    await waitFor(() => expect(calls).toEqual(["send", "send"]));
    expect(
      (sendBodies[1] as { settings?: { model: string } }).settings?.model,
    ).toBe("sonnet");
  });
});

describe("圧縮の行の出方", () => {
  const rows = (state: string, body = "", extra: Partial<ChatMessage> = {}) =>
    chatOf({
      state: state === "replying" ? "replying" : "idle",
      messages: [
        msg({ id: 1, role: "owner", body: "前の発言" }),
        msg({ id: 2, body: "前の返事", activity: [] }),
        msg({ id: 3, role: "owner", body: "/compact 残して", kind: "compact" }),
        msg({ id: 4, kind: "compact", state, body, ...extra }),
        msg({ id: 5, role: "owner", body: "後の発言" }),
      ],
    });
  const result = () => screen.getByTestId("chat-compact-state");

  it.each([
    ["replying", "", "会話を要約しています…"],
    [
      "done",
      "",
      "会話を要約しました。このまま同じ会話を続けられます。コンテキストの割合は、次の返事の後に新しくなります。",
    ],
    [
      "failed",
      "上限です",
      "会話を要約できませんでした。理由: 上限です 会話はそのまま続けられます。",
    ],
    [
      "rate_limited",
      "利用上限",
      "会話を要約できませんでした。理由: 利用上限 会話はそのまま続けられます。",
    ],
    [
      "failed",
      "",
      "会話を要約できませんでした。理由: 理由は分かりませんでした。 会話はそのまま続けられます。",
    ],
    ["stopped", "", "要約を止めました。会話はそのまま続けられます。"],
    [
      "session_lost",
      "",
      "前の会話を続けられませんでした。新しい会話として、もう一度送ってください。",
    ],
  ])(
    "AC-dfceae9e・AC-9a45eb68・AC-f584acd7・AC-12cf534d・AC-9db9d30f: 状態 %s（本文 %j）の文が仕様の表のとおり出る",
    async (state, body, text) => {
      chatBody = rows(state, body);
      await open();
      await panel().findByText("/compact 残して");
      expect(result()).toHaveTextContent(text);
      // 普通の返事の文は重ねない
      expect(panel().queryByText("返事を待っています…")).toBeNull();
      expect(panel().queryByText("止めました。")).toBeNull();
      expect(
        panel().queryByText("返事を作れませんでした。もう一度送れます。"),
      ).toBeNull();
    },
  );

  it("AC-b5f3a6cd・AC-620be91b: 読み直しても同じ所に同じ文で出て、圧縮より前のやり取りが同じ順で残る", async () => {
    chatBody = rows("done");
    await open();
    await panel().findByText("/compact 残して");
    const order = () =>
      panel()
        .getAllByRole("listitem")
        .map((li) => li.textContent ?? "")
        .filter((t) => /前の|後の|\/compact|要約/.test(t));
    const first = order();
    expect(first[0]).toContain("前の発言");
    expect(first[1]).toContain("前の返事");
    expect(first[2]).toContain("/compact 残して");
    expect(first[3]).toContain("会話を要約しました。");
    expect(first[4]).toContain("後の発言");
    // 読み直し（画面の読み込みをやり直す）後も同じ
    cleanup();
    await open();
    await panel().findByText("/compact 残して");
    expect(order()).toEqual(first);
  });

  it("AC-ff4f2f10: kind が空の返事（自動の要約を挟んだ返事）には圧縮の文を出さない", async () => {
    chatBody = chatOf({
      messages: [
        msg({ id: 1, role: "owner", body: "長い相談" }),
        msg({ id: 2, body: "自動の要約を挟んで答えました" }),
      ],
    });
    await open();
    await panel().findByText("自動の要約を挟んで答えました");
    expect(panel().queryByTestId("chat-compact-state")).toBeNull();
    expect(panel().queryByText(/会話を要約/)).toBeNull();
  });

  it("結果の行に付いた断った確認は、いまと同じ結果の文で出る", async () => {
    chatBody = rows("done", "", {
      prompts: [
        {
          answer: { answers: null, decision: "deny", message: null },
          answered_at: "2026-11-22T00:00:02.000Z",
          created_at: "2026-11-22T00:00:01.000Z",
          id: 9,
          kind: "permission",
          position: null,
          questions: [],
          state: "denied",
          target: "rm -rf build",
          tool: "Bash",
        },
      ],
    });
    await open();
    await panel().findByText("/compact 残して");
    expect(panel().getByText(/断りました/)).toBeInTheDocument();
  });

  it("AC-0330642d・AC-23fcf10f: 圧縮中の発言は送信待ちに並んで取り消せ、「止める」が出る。止めた後は「送っていない」で残る", async () => {
    chatBody = {
      ...rows("replying"),
      additions: [
        {
          id: 20,
          body: "要約中に送った発言",
          state: "queued",
          created_at: "2026-11-22T00:00:03.000Z",
          viewing: null,
        },
      ],
    };
    chatBody.messages = chatBody.messages.slice(0, 4);
    await open();
    const queue = await panel().findByTestId("chat-additions");
    expect(queue).toHaveTextContent("要約中に送った発言");
    fireEvent.click(within(queue).getByRole("button", { name: "取り消す" }));
    await waitFor(() => expect(calls).toContain("cancel 20"));
    expect(panel().getByRole("button", { name: "止める" })).toBeInTheDocument();
    expect(
      panel().getByRole("button", { name: "メニュー" }),
    ).toBeInTheDocument();
    // 止めた後（サーバが決めた形）: 送らなかった発言は dropped で残る
    chatBody = chatOf({
      messages: [
        ...rows("stopped").messages.slice(0, 4),
        msg({
          id: 6,
          role: "owner",
          body: "要約中に送った発言",
          delivery: "dropped",
        }),
      ],
    });
    fireEvent.click(panel().getByRole("button", { name: "止める" }));
    await waitFor(() => expect(calls).toContain("stop"));
    expect(await panel().findByTestId("chat-delivery")).toHaveTextContent(
      "前の返事が止まったので送っていません",
    );
    expect(result()).toHaveTextContent("要約を止めました。");
  });

  it("圧縮が失敗で終わった後も、圧縮中に送った発言は「送っていない」で残り、失敗の文が出る", async () => {
    chatBody = chatOf({
      messages: [
        ...rows("failed", "上限です").messages.slice(0, 4),
        msg({
          id: 6,
          role: "owner",
          body: "要約中に送った発言",
          delivery: "dropped",
        }),
      ],
    });
    await open();
    expect(await panel().findByTestId("chat-delivery")).toHaveTextContent(
      "送っていません",
    );
    expect(result()).toHaveTextContent(
      "会話を要約できませんでした。理由: 上限です",
    );
  });
});
