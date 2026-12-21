import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../App.tsx";
import { type ApiClient, resetApi, setApi } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type {
  ChatMessage,
  ChatPrompt,
  ChatPromptAnswerRequest,
  ChatResponse,
  ChatSessionSummary,
  ChatTranscriptResponse,
  ShowCardResponse,
} from "../api/types.gen.ts";
import { createMockApi } from "../mock/api.ts";
import { MockStore } from "../mock/store.ts";
import { FakeEventSource } from "../testing/fakes.ts";

// 対話の欄の作り替え（docs/features/chat-session.md S1。Issue #1288）: 道具の一覧・確認のボタン・
// 会話の一覧・全文の画面・課題の詳細の仕様づくりの費用と会話。口はここで差し替えた偽の口が受ける。

const msg = (o: Partial<ChatMessage> & { id: number }): ChatMessage => ({
  activity: [],
  body: "",
  cost_usd: 0,
  created_at: "2026-11-25T00:00:00.000Z",
  delivery: "",
  kind: "",
  prompts: [],
  role: "orchestrator",
  state: "done",
  viewing: null,
  ...o,
});

const LONG_COMMAND = `printf '%s' ${"abcdefghij".repeat(80)}\n  && echo   "末尾の印"`;

const permission = (o: Partial<ChatPrompt> = {}): ChatPrompt => ({
  answer: null,
  answered_at: null,
  created_at: "2026-11-25T00:00:00.000Z",
  id: 7,
  kind: "permission",
  position: null,
  questions: [],
  state: "pending",
  target: LONG_COMMAND,
  tool: "Bash",
  ...o,
});

const single = {
  multi_select: false,
  options: [
    { label: "案A", description: "小さく直す" },
    { label: "案B", description: "作り直す" },
  ],
  question: "どちらの案にしますか？",
};
const multi = {
  multi_select: true,
  options: [
    { label: "試験", description: "" },
    { label: "文書", description: "" },
    { label: "画面", description: "" },
  ],
  question: "どれを直しますか？",
};
const question = (
  questions: ChatPrompt["questions"],
  o: Partial<ChatPrompt> = {},
): ChatPrompt =>
  permission({
    kind: "question",
    tool: "AskUserQuestion",
    target: null,
    questions,
    ...o,
  });

const session = (o: Partial<ChatSessionSummary> = {}): ChatSessionSummary => ({
  challenges: [],
  closed_at: "2026-11-24T10:00:00.000Z",
  cost_usd: 0,
  first_message: "仕様を作りたい",
  id: "s-closed",
  last_message_at: "2026-11-24T09:12:00.000Z",
  name: "",
  open: false,
  started_at: "2026-11-24T09:00:00.000Z",
  transcript_available: true,
  ...o,
});

let chatBody: ChatResponse;
let sessions: ChatSessionSummary[];
let transcript: ChatTranscriptResponse | ApiError;
let answerError: ApiError | null;
let resumeError: ApiError | null;
let detail: Partial<ShowCardResponse["challenge"]>;
let answers: [number, ChatPromptAnswerRequest][];
let resumed: string[];
let transcriptAsked: string[];
let stops: number;
let nameCalls: [string, string][];
let newNameCalls: string[];
let newNameError: ApiError | null;
let newNameHold: Promise<void> | null;
let sendBodies: unknown[];
let nameError: ApiError | null;
let sessionsFail: boolean;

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
const replyingWith = (m: Partial<ChatMessage>): ChatResponse =>
  chatOf({
    state: "replying",
    messages: [msg({ id: 2, state: "replying", ...m })],
  });

beforeEach(() => {
  chatBody = chatOf();
  sessions = [];
  transcript = { entries: [] };
  answerError = null;
  resumeError = null;
  detail = {};
  answers = [];
  resumed = [];
  transcriptAsked = [];
  stops = 0;
  nameCalls = [];
  newNameCalls = [];
  newNameError = null;
  newNameHold = null;
  sendBodies = [];
  nameError = null;
  sessionsFail = false;
  vi.stubGlobal("EventSource", FakeEventSource);
  FakeEventSource.instances = [];
  const base = createMockApi(new MockStore(), { latencyMs: 0 });
  const api: ApiClient = {
    ...base,
    chat: async () => structuredClone(chatBody),
    notices: async () => ({ notices: [] }),
    chatStop: async () => {
      stops++;
      return {};
    },
    chatAnswer: async (_n, id, req) => {
      answers.push([id, req]);
      if (answerError) throw answerError;
      return {};
    },
    chatSessions: async () => {
      if (sessionsFail) throw new ApiError("internal", "down", 500);
      return { sessions: structuredClone(sessions) };
    },
    chatSessionName: async (_n, id, name) => {
      nameCalls.push([id, name]);
      if (nameError) throw nameError;
      sessions = sessions.map((x) =>
        x.id === id ? { ...x, name: name.trim() } : x,
      );
      return {};
    },
    chatNewSessionName: async (_n, name) => {
      newNameCalls.push(name);
      if (newNameError) throw newNameError;
      if (name.trim() === "") return {};
      sessions = [
        session({
          id: "named",
          open: true,
          closed_at: null,
          first_message: "",
          last_message_at: null,
          name: name.trim(),
          transcript_available: false,
        }),
        ...sessions,
      ];
      chatBody = chatOf({ session_id: "named" });
      if (newNameHold) await newNameHold;
      return {};
    },
    chatSend: async (_n, req) => {
      sendBodies.push(req);
      const at = "2026-12-21T01:02:03.000Z";
      chatBody = chatOf({
        session_id: chatBody.session_id ?? "created",
        messages: [msg({ id: 1, role: "owner", body: req.text })],
      });
      if (!sessions.some((x) => x.open))
        sessions = [
          session({ id: "created", open: true, closed_at: null }),
          ...sessions,
        ];
      sessions = sessions.map((x) =>
        x.open ? { ...x, first_message: req.text, last_message_at: at } : x,
      );
      return { id: 1 };
    },
    chatResume: async (_n, id) => {
      resumed.push(id);
      if (resumeError) throw resumeError;
      chatBody = chatOf({
        session_id: id,
        messages: [msg({ id: 1, role: "owner", body: "続きの会話の発言" })],
      });
      return {};
    },
    chatTranscript: async (_n, id) => {
      transcriptAsked.push(id);
      if (transcript instanceof ApiError) throw transcript;
      return structuredClone(transcript);
    },
    challenge: async (n, id) => {
      const s = await base.challenge(n, id);
      return { ...s, challenge: { ...s.challenge, ...detail } };
    },
  };
  setApi(api);
});
afterEach(() => {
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
const button = (name: string | RegExp) => {
  if (
    name === "会話の一覧" &&
    !panel().queryByRole("toolbar", { name: "対話のメニュー" })
  )
    fireEvent.click(panel().getByRole("button", { name: "メニュー" }));
  return panel().getByRole("button", { name });
};
const noButton = (name: string | RegExp) =>
  expect(panel().queryByRole("button", { name })).toBeNull();
const findPrompt = () => panel().findByTestId("chat-prompt");

// ---- 道具の一覧 ----

it("道具の一覧は畳んで出て、1 行に道具の名前・対象・状態を出す。「実行中」は running の行にだけ出る", async () => {
  chatBody = replyingWith({
    activity: [
      { id: "a", tool: "Read", target: "docs/a.md", state: "ok" },
      { id: "b", tool: "Bash", target: "make gate", state: "error" },
      { id: "c", tool: "Grep", target: "検索の語", state: "running" },
    ],
  });
  await open();
  const d = await panel().findByTestId("chat-activity");
  expect(d.tagName).toBe("DETAILS");
  expect(d).not.toHaveAttribute("open");
  expect(d.querySelector("summary")).toHaveTextContent("使った道具（3 件）");
  const rows = within(d).getAllByRole("listitem");
  expect(rows.map((r) => r.textContent)).toEqual([
    "Read docs/a.md 成功",
    "Bash make gate 失敗",
    "Grep 検索の語 実行中",
  ]);
  expect(within(d).getAllByText("実行中")).toHaveLength(1);
});

// ---- 許可の確認 ----

it("許可の確認は、道具の名前と対象の全文（切らず、改行と空白もそのまま）を出し、「許可する」「断る」と断る理由の欄を持つ", async () => {
  chatBody = replyingWith({ prompts: [permission()] });
  await open();
  const p = await findPrompt();
  expect(p).toHaveTextContent("Bash");
  expect(within(p).getByTestId("chat-prompt-target").textContent).toBe(
    LONG_COMMAND,
  );
  expect(button("許可する")).toBeEnabled();
  expect(button("断る")).toBeEnabled();
  expect(
    within(p).getByRole("textbox", { name: "断る理由（任意）" }),
  ).toBeInTheDocument();
  // 設定へ書き足す答え（以後も許す）は出さない
  expect(
    within(p)
      .getAllByRole("button")
      .map((b) => b.textContent),
  ).toEqual(["許可する", "断る"]);
});

it("「許可する」は decision: allow だけを送る（欄に書いた理由は添えない）", async () => {
  chatBody = replyingWith({ prompts: [permission()] });
  await open();
  await findPrompt();
  fireEvent.change(screen.getByLabelText("断る理由（任意）"), {
    target: { value: "書きかけ" },
  });
  fireEvent.click(button("許可する"));
  await waitFor(() => expect(answers).toEqual([[7, { decision: "allow" }]]));
});

it("理由の欄で Enter を押しても、何も送らない", async () => {
  chatBody = replyingWith({ prompts: [permission()] });
  await open();
  await findPrompt();
  const reason = screen.getByLabelText("断る理由（任意）");
  expect(reason.closest("form")).toBeNull();
  fireEvent.keyDown(reason, { key: "Enter" });
  expect(answers).toEqual([]);
});

it("「断る」は decision: deny を送り、書いた理由は message に添える", async () => {
  chatBody = replyingWith({ prompts: [permission()] });
  await open();
  await findPrompt();
  fireEvent.change(screen.getByLabelText("断る理由（任意）"), {
    target: { value: "  別の手順で  " },
  });
  fireEvent.click(button("断る"));
  await waitFor(() =>
    expect(answers).toEqual([[7, { decision: "deny", message: "別の手順で" }]]),
  );
});

it("理由が空白だけの「断る」は、message を省く", async () => {
  chatBody = replyingWith({ prompts: [permission()] });
  await open();
  await findPrompt();
  fireEvent.change(screen.getByLabelText("断る理由（任意）"), {
    target: { value: "   " },
  });
  fireEvent.click(button("断る"));
  await waitFor(() => expect(answers).toEqual([[7, { decision: "deny" }]]));
});

it("答えを送っている間は答えのボタンを押せず、「止める」は押せる", async () => {
  chatBody = replyingWith({ prompts: [permission()] });
  let release: () => void = () => {};
  const base = createMockApi(new MockStore(), { latencyMs: 0 });
  let calls = 0;
  setApi({
    ...base,
    chat: async () => structuredClone(chatBody),
    notices: async () => ({ notices: [] }),
    chatAnswer: () => {
      calls++;
      return new Promise<void>((r) => {
        release = r;
      });
    },
    chatStop: async () => {
      stops++;
      return {};
    },
  });
  await open();
  await findPrompt();
  expect(button("止める")).toBeEnabled();
  fireEvent.click(button("許可する"));
  await waitFor(() => expect(button("許可する")).toBeDisabled());
  expect(button("断る")).toBeDisabled();
  fireEvent.click(button("許可する"));
  expect(calls).toBe(1);
  expect(button("止める")).toBeEnabled();
  fireEvent.click(button("止める"));
  await waitFor(() => expect(stops).toBe(1));
  await act(async () => release());
});

const ANSWERED: [string, ChatPrompt, string[]][] = [
  [
    "許可した確認",
    permission({
      state: "allowed",
      answer: { decision: "allow", message: null, answers: null },
      answered_at: "2026-11-25T00:01:00.000Z",
    }),
    ["Bash", "許可しました"],
  ],
  [
    "理由を添えて断った確認",
    permission({
      state: "denied",
      answer: { decision: "deny", message: "別の手順で", answers: null },
      answered_at: "2026-11-25T00:01:00.000Z",
    }),
    ["断りました", "別の手順で"],
  ],
  [
    "答えた問い",
    question([single], {
      state: "answered",
      answer: {
        decision: null,
        message: null,
        answers: { [single.question]: "案B" },
      },
      answered_at: "2026-11-25T00:01:00.000Z",
    }),
    [single.question, "案B"],
  ],
  [
    "答えられなかった確認",
    permission({ state: "expired" }),
    ["答えられませんでした"],
  ],
];
for (const [name, prompt, texts] of ANSWERED) {
  it(`${name}は、ボタンも入力の欄も出さず、結果を出す`, async () => {
    chatBody = chatOf({ messages: [msg({ id: 2, prompts: [prompt] })] });
    await open();
    const p = await findPrompt();
    for (const t of texts) expect(p).toHaveTextContent(t);
    expect(within(p).queryAllByRole("button")).toEqual([]);
    expect(p.querySelectorAll("input, textarea")).toHaveLength(0);
    expect(within(p).queryByTestId("chat-prompt-target")).toBeNull();
  });
}

it("答えが 409 で断られると、その旨が確認の中に出て、読み直した結果（答えられなかった）になる", async () => {
  chatBody = replyingWith({ prompts: [permission()] });
  await open();
  await findPrompt();
  answerError = new ApiError("conflict", "not pending", 409);
  chatBody = chatOf({
    messages: [msg({ id: 2, prompts: [permission({ state: "expired" })] })],
  });
  fireEvent.click(button("許可する"));
  const p = await findPrompt();
  await waitFor(() => expect(p).toHaveTextContent("答えられませんでした"));
  expect(within(p).getByRole("alert")).toHaveTextContent(
    "この確認は、もう答えを待っていません。",
  );
});

// ---- 問い ----

const sendBtn = (p: HTMLElement) =>
  within(p).getByRole("button", { name: "送る" });
const other = (p: HTMLElement, q: string) =>
  within(p).getByLabelText(`ほかの答え: ${q}`);
const ownerText = "ほかの答えを書く";

it("AC-f1c92f77・AC-1d3ca01b・AC-6bba7679・AC-86a18594: 問いは選択肢ごとのカード（太字の見出し・下の行の説明）と「回答待ち」で出し、文の欄は選ぶまで出さない", async () => {
  chatBody = replyingWith({ prompts: [question([single])] });
  await open();
  const p = await findPrompt();
  expect(within(p).getByTestId("chat-prompt-waiting")).toHaveTextContent(
    "回答待ち",
  );
  const cards = p.querySelectorAll(".chat-card");
  expect(cards).toHaveLength(3); // 選択肢 2 + ほかの答えを書く
  const first = cards[0] as HTMLElement;
  expect(first.querySelector("b")).toHaveTextContent("案A");
  expect(first.querySelector(".chat-prompt-description")).toHaveTextContent(
    "小さく直す",
  );
  expect(cards[2]).toHaveTextContent(ownerText);
  expect(p.querySelector('input[type="text"]')).toBeNull();
});

it("AC-86a18594: 答えた問いには「回答待ち」を付けない", async () => {
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        prompts: [
          question([single], {
            state: "answered",
            answer: {
              decision: null,
              message: null,
              answers: { [single.question]: "案B" },
            },
          }),
        ],
      }),
    ],
  });
  await open();
  const p = await findPrompt();
  expect(within(p).queryByTestId("chat-prompt-waiting")).toBeNull();
});

it("AC-0fd90944・AC-e92b1749・AC-b9bbb9b1: 1 問で 1 つ選ぶ問いは、カードを選んだ時点では 0 回、「送る」で 1 回送り、選択の状態は radio で伝わる", async () => {
  chatBody = replyingWith({ prompts: [question([single])] });
  await open();
  const p = await findPrompt();
  expect(sendBtn(p)).toBeDisabled();
  const b = within(p).getByRole("radio", { name: /案B/ });
  fireEvent.click(b);
  expect(b).toBeChecked();
  expect(answers).toEqual([]);
  expect(sendBtn(p)).toBeEnabled();
  fireEvent.click(sendBtn(p));
  await waitFor(() =>
    expect(answers).toEqual([[7, { answers: { [single.question]: "案B" } }]]),
  );
});

it("AC-e7cf8082・AC-559360c2: カードの説明の文を押しても選ばれ、選んだカードだけ色の印（data-selected）が付く", async () => {
  chatBody = replyingWith({ prompts: [question([single])] });
  await open();
  const p = await findPrompt();
  fireEvent.click(within(p).getByText("作り直す"));
  const cards = p.querySelectorAll(".chat-card");
  expect(cards[1]).toHaveAttribute("data-selected", "true");
  expect(cards[0]).toHaveAttribute("data-selected", "false");
});

it("AC-4b88c6e3・AC-b823f909: 推奨の印は見出しから外して札にし、答えは印を含む元の見出しで送る。末尾でない同じ文字はそのまま出す", async () => {
  const rec = {
    multi_select: false,
    options: [
      { label: "案A (Recommended)", description: "" },
      { label: "(Recommended) の説明", description: "" },
      { label: "案C（推奨）", description: "" },
    ],
    question: "どれ？",
  };
  chatBody = replyingWith({ prompts: [question([rec])] });
  await open();
  const p = await findPrompt();
  const cards = p.querySelectorAll(".chat-card");
  expect(cards[0]?.querySelector("b")?.textContent).toBe("案A");
  expect(cards[0]?.querySelector(".chat-recommended")).toHaveTextContent(
    "推奨",
  );
  expect(cards[1]?.querySelector("b")?.textContent).toBe(
    "(Recommended) の説明",
  );
  expect(cards[1]?.querySelector(".chat-recommended")).toBeNull();
  expect(cards[2]?.querySelector("b")?.textContent).toBe("案C");
  fireEvent.click(cards[0]?.querySelector("input") as HTMLElement);
  fireEvent.click(sendBtn(p));
  await waitFor(() =>
    expect(answers).toEqual([
      [7, { answers: { "どれ？": "案A (Recommended)" } }],
    ]),
  );
});

it("AC-f9192a2e・AC-82d4b105・AC-39c0430c: 「ほかの答えを書く」を選んだ間だけ入力欄が出て、別のカードを選ぶと前のものが外れる", async () => {
  chatBody = replyingWith({ prompts: [question([single])] });
  await open();
  const p = await findPrompt();
  fireEvent.click(within(p).getByRole("radio", { name: ownerText }));
  fireEvent.change(other(p, single.question), { target: { value: " 案C " } });
  expect(sendBtn(p)).toBeEnabled();
  fireEvent.click(within(p).getByRole("radio", { name: /案A/ }));
  expect(within(p).getByRole("radio", { name: ownerText })).not.toBeChecked();
  expect(p.querySelector('input[type="text"]')).toBeNull();
  // 前に書いた文は答えに入らない
  fireEvent.click(sendBtn(p));
  await waitFor(() =>
    expect(answers).toEqual([[7, { answers: { [single.question]: "案A" } }]]),
  );
});

it("選択肢が 0 個の問いは「ほかの答えを書く」のカードだけを出し、文を書いて送る", async () => {
  const none = { multi_select: false, options: [], question: "自由に？" };
  chatBody = replyingWith({ prompts: [question([none])] });
  await open();
  const p = await findPrompt();
  expect(p.querySelectorAll(".chat-card")).toHaveLength(1);
  fireEvent.click(within(p).getByRole("radio", { name: ownerText }));
  fireEvent.change(other(p, "自由に？"), { target: { value: "これ" } });
  fireEvent.click(sendBtn(p));
  await waitFor(() =>
    expect(answers).toEqual([[7, { answers: { "自由に？": "これ" } }]]),
  );
});

it("AC-97c26af0・AC-a19cef5a・AC-877fda8f: 複数を選べる問いはチェックで選び、選択肢の順の見出しと書いた文を「, 」でつなぐ。選んでいない「ほかの答え」の文は入れない", async () => {
  chatBody = replyingWith({ prompts: [question([multi])] });
  await open();
  const p = await findPrompt();
  expect(within(p).getAllByRole("checkbox")).toHaveLength(4);
  expect(sendBtn(p)).toBeDisabled();
  fireEvent.click(within(p).getByRole("checkbox", { name: ownerText }));
  fireEvent.change(other(p, multi.question), { target: { value: "設定" } });
  fireEvent.click(within(p).getByRole("checkbox", { name: "画面" }));
  fireEvent.click(within(p).getByRole("checkbox", { name: "試験" }));
  fireEvent.click(within(p).getByRole("checkbox", { name: ownerText }));
  expect(answers).toEqual([]);
  fireEvent.click(sendBtn(p));
  await waitFor(() =>
    expect(answers).toEqual([
      [7, { answers: { [multi.question]: "試験, 画面" } }],
    ]),
  );
});

it("複数を選べる問いは、チェックと「ほかの答え」を合わせて送れる", async () => {
  chatBody = replyingWith({ prompts: [question([multi])] });
  await open();
  const p = await findPrompt();
  fireEvent.click(within(p).getByRole("checkbox", { name: "文書" }));
  fireEvent.click(within(p).getByRole("checkbox", { name: ownerText }));
  fireEvent.change(other(p, multi.question), { target: { value: "設定" } });
  fireEvent.click(sendBtn(p));
  await waitFor(() =>
    expect(answers).toEqual([
      [7, { answers: { [multi.question]: "文書, 設定" } }],
    ]),
  );
});

it("AC-e92b1749・AC-7ec1a68b: 問いが複数ある確認は、答えた数を出し、空の「ほかの答え」は数えず、全部に答えるまで「送る」を押せない", async () => {
  chatBody = replyingWith({ prompts: [question([single, multi])] });
  await open();
  const p = await findPrompt();
  const progress = () => within(p).getByTestId("chat-prompt-progress");
  expect(progress()).toHaveTextContent("2 問のうち 0 問");
  fireEvent.click(within(p).getByRole("radio", { name: ownerText }));
  fireEvent.change(other(p, single.question), { target: { value: "  " } });
  expect(progress()).toHaveTextContent("0 問");
  fireEvent.click(within(p).getByRole("radio", { name: /案A/ }));
  expect(progress()).toHaveTextContent("1 問");
  expect(sendBtn(p)).toBeDisabled();
  // 複数を選べる問いで、他を選んでも「ほかの答え」が空なら答えていない
  fireEvent.click(within(p).getByRole("checkbox", { name: "文書" }));
  fireEvent.click(within(p).getByRole("checkbox", { name: ownerText }));
  expect(progress()).toHaveTextContent("1 問");
  expect(sendBtn(p)).toBeDisabled();
  fireEvent.change(other(p, multi.question), { target: { value: "設定" } });
  expect(sendBtn(p)).toBeEnabled();
  fireEvent.click(sendBtn(p));
  await waitFor(() =>
    expect(answers).toEqual([
      [
        7,
        {
          answers: {
            [single.question]: "案A",
            [multi.question]: "文書, 設定",
          },
        },
      ],
    ]),
  );
});

it("AC-3c9b3816: 素早く 2 回押しても、答えは 1 回しか送られない", async () => {
  chatBody = replyingWith({ prompts: [question([single])] });
  await open();
  const p = await findPrompt();
  fireEvent.click(within(p).getByRole("radio", { name: /案A/ }));
  const send = sendBtn(p);
  fireEvent.click(send);
  fireEvent.click(send);
  await waitFor(() => expect(answers).toHaveLength(1));
});

it("AC-c6f6b9f4・AC-69196a13: 返事の進み（ストアの変化通知）で欄が読み直されても、選びかけと書きかけは残り、答えは押した側の確認にだけ届く", async () => {
  const other2 = { ...single, question: "もう一つ？" };
  const mk = () =>
    replyingWith({
      prompts: [question([single]), question([other2], { id: 8 })],
    });
  chatBody = mk();
  await open();
  const ps = await panel().findAllByTestId("chat-prompt");
  const p0 = ps[0] as HTMLElement;
  fireEvent.click(within(p0).getByRole("radio", { name: ownerText }));
  fireEvent.change(other(p0, single.question), {
    target: { value: "書きかけ" },
  });
  // 読み直しで本文が変わったことを見てから確かめる
  chatBody = replyingWith({
    body: "進みました",
    prompts: [question([single]), question([other2], { id: 8 })],
  });
  await act(async () => {
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    });
  });
  await panel().findByText("進みました");
  const again = await panel().findAllByTestId("chat-prompt");
  expect(other(again[0] as HTMLElement, single.question)).toHaveValue(
    "書きかけ",
  );
  expect(
    within(again[1] as HTMLElement).getByRole("radio", { name: ownerText }),
  ).not.toBeChecked();
  expect(sendBtn(again[1] as HTMLElement)).toBeDisabled();
  fireEvent.click(sendBtn(again[0] as HTMLElement));
  await waitFor(() =>
    expect(answers).toEqual([
      [7, { answers: { [single.question]: "書きかけ" } }],
    ]),
  );
});

it("同じ見出しの選択肢が並んでも、選んだ 1 つだけが選択になり、見出しは重複せず送られる", async () => {
  const dup = {
    multi_select: false,
    options: [
      { label: "案A", description: "一つ目" },
      { label: "案A", description: "二つ目" },
    ],
    question: "どれ？",
  };
  chatBody = replyingWith({ prompts: [question([dup])] });
  await open();
  const p = await findPrompt();
  fireEvent.click(within(p).getAllByRole("radio")[1] as HTMLElement);
  const cards = p.querySelectorAll(".chat-card");
  expect(cards[0]).toHaveAttribute("data-selected", "false");
  expect(cards[1]).toHaveAttribute("data-selected", "true");
  fireEvent.click(sendBtn(p));
  await waitFor(() =>
    expect(answers).toEqual([[7, { answers: { "どれ？": "案A" } }]]),
  );
});

it("AC-787b0fd2: カード・入力欄・「送る」はキーボードで届く部品（radio・text・button）で、tabindex を外していない", async () => {
  chatBody = replyingWith({ prompts: [question([single])] });
  await open();
  const p = await findPrompt();
  fireEvent.click(within(p).getByRole("radio", { name: ownerText }));
  for (const el of [
    ...within(p).getAllByRole("radio"),
    other(p, single.question),
    sendBtn(p),
  ])
    expect(el).not.toHaveAttribute("tabindex", "-1");
});

// ---- 会話の一覧と続き ----

async function openList() {
  await open();
  await waitFor(() =>
    expect(screen.getByTestId("chat-log")).toHaveAttribute(
      "aria-busy",
      "false",
    ),
  );
  fireEvent.click(button("会話の一覧"));
  await panel().findByTestId("chat-sessions");
}
const rows = () => panel().getAllByTestId("chat-session");

const toggleButton = (r: HTMLElement) =>
  within(r).getByRole("button", { name: /^課題 \d+ 件/ });
const ch = (id: string, title: string, status: string) => ({
  challenge_id: id,
  title,
  status,
});

it("1 つの会話は枠で囲まれ、1 行目に名前と「続ける」、2 行目に最後の発言・課題 N 件・費用・「全文」が出て、始めた日時は出ない", async () => {
  sessions = [
    session({
      cost_usd: 1.5,
      challenges: [ch("C-3", "通知メールの再送制御", "in_progress")],
    }),
  ];
  await openList();
  const r = within(rows()[0] as HTMLElement);
  const times = rows()[0]?.querySelectorAll("time") ?? [];
  expect(times).toHaveLength(1);
  expect(times[0]).toHaveAttribute("dateTime", "2026-11-24T09:12:00.000Z");
  expect(rows()[0]).toHaveTextContent("最後の発言");
  expect(rows()[0]).not.toHaveTextContent("09:00");
  expect(r.getByText("仕様を作りたい")).toBeInTheDocument();
  expect(r.getByRole("button", { name: "続ける" })).toBeInTheDocument();
  expect(rows()[0]).toHaveTextContent("課題 1 件");
  expect(rows()[0]).toHaveTextContent("$1.50");
  expect(r.getByRole("link", { name: "全文" })).toHaveAttribute(
    "href",
    "#/a/alpha/chat/s-closed",
  );
});

it("費用の注記: Codex の会話は「（概算）」、一部不明の会話は「・一部不明」が付く", async () => {
  sessions = [
    session({ id: "a", cost_usd: 2, engine: "codex", cost_unknown: true }),
  ];
  await openList();
  expect(rows()[0]).toHaveTextContent("概算");
  expect(rows()[0]).toHaveTextContent("一部不明");
});

it("課題はたたまれていて題名が出ず、「課題 N 件」を押すと開き、もう一度押すと閉じる。aria-expanded が開閉を伝える", async () => {
  sessions = [
    session({ challenges: [ch("C-3", "通知メールの再送制御", "in_progress")] }),
  ];
  await openList();
  const row = rows()[0] as HTMLElement;
  expect(within(row).queryByText("通知メールの再送制御")).toBeNull();
  expect(toggleButton(row)).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(toggleButton(row));
  expect(toggleButton(row)).toHaveAttribute("aria-expanded", "true");
  const link = within(row).getByRole("link", { name: "通知メールの再送制御" });
  expect(link).toHaveAttribute("href", "#/a/alpha/challenges/C-3");
  expect(row).toHaveTextContent("C-3");
  expect(row).toHaveTextContent("進行中");
  fireEvent.click(toggleButton(row));
  expect(toggleButton(row)).toHaveAttribute("aria-expanded", "false");
  expect(within(row).queryByText("通知メールの再送制御")).toBeNull();
});

it("「課題 N 件」はふつうのボタンで、キーボードのフォーカスを受け、課題が無い会話には出ない", async () => {
  sessions = [
    session({ id: "a", challenges: [ch("C-1", "課題", "done")] }),
    session({ id: "b", challenges: [] }),
  ];
  await openList();
  const btn = toggleButton(rows()[0] as HTMLElement);
  expect(btn.tagName).toBe("BUTTON");
  expect(btn).toHaveAttribute("type", "button");
  btn.focus();
  expect(btn).toHaveFocus();
  expect(rows()[1]).not.toHaveTextContent("課題");
});

it("開いた課題は、サーバが返した並び（完了・取り下げが後）のまま、状態の言葉つきで出る", async () => {
  sessions = [
    session({
      challenges: [
        ch("C-2", "進行中の課題", "in_progress"),
        ch("C-5", "待ちの課題", "awaiting_human"),
        ch("C-1", "完了の課題", "done"),
        ch("C-4", "取り下げの課題", "withdrawn"),
      ],
    }),
  ];
  await openList();
  fireEvent.click(toggleButton(rows()[0] as HTMLElement));
  const items = rows()[0]?.querySelectorAll(".chat-session-challenges li");
  expect(
    Array.from(items ?? []).map((li) => li.textContent?.split(" ")[0]),
  ).toEqual(["C-2", "C-5", "C-1", "C-4"]);
  expect(items?.[2]).toHaveTextContent("完了");
  expect(items?.[3]).toHaveTextContent("取り下げ");
});

it("課題の開け閉めは会話ごとに別々で、一覧が読み直されても開いたまま。一覧を閉じて開き直すとたたまれる", async () => {
  sessions = [
    session({ id: "a", challenges: [ch("C-1", "課題 A", "in_progress")] }),
    session({ id: "b", challenges: [ch("C-2", "課題 B", "in_progress")] }),
  ];
  await openList();
  fireEvent.click(toggleButton(rows()[0] as HTMLElement));
  expect(screen.queryByText("課題 A")).toBeInTheDocument();
  expect(screen.queryByText("課題 B")).toBeNull();
  fireEvent.click(toggleButton(rows()[1] as HTMLElement));
  fireEvent.click(toggleButton(rows()[1] as HTMLElement));
  expect(screen.queryByText("課題 A")).toBeInTheDocument();
  expect(screen.queryByText("課題 B")).toBeNull();
  // ストアの変化の知らせで一覧が読み直されても、開いたまま。
  sessions = [
    session({ id: "a", challenges: [ch("C-1", "課題 A", "in_progress")] }),
    session({
      id: "b",
      first_message: "読み直し後",
      challenges: [ch("C-2", "課題 B", "in_progress")],
    }),
  ];
  await act(async () => {
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    });
  });
  await panel().findByText("読み直し後");
  expect(screen.queryByText("課題 A")).toBeInTheDocument();
  // 一覧を閉じて開き直すと、たたまれた状態に戻る。
  fireEvent.click(button("会話の一覧を閉じる"));
  fireEvent.click(button("会話の一覧"));
  await panel().findByTestId("chat-sessions");
  expect(screen.queryByText("課題 A")).toBeNull();
  expect(toggleButton(rows()[0] as HTMLElement)).toHaveAttribute(
    "aria-expanded",
    "false",
  );
});

it("開いている会話が応答に無いときは、記録の無い「いまの会話」の枠を一番上に 1 つ足す。「会話はまだありません。」は出ない", async () => {
  sessions = [];
  await openList();
  const ph = panel().getByTestId("chat-session-placeholder");
  expect(ph).toHaveTextContent("新しい会話(まだ発言なし)");
  expect(ph).toHaveTextContent("いまの会話");
  expect(ph).toHaveTextContent("始めたばかり");
  expect(ph).not.toHaveTextContent("全文");
  expect(ph).not.toHaveTextContent("$");
  expect(ph).not.toHaveTextContent("課題");
  expect(panel().queryByText("会話はまだありません。")).toBeNull();
  expect(panel().queryAllByTestId("chat-session")).toHaveLength(0);
});

it("オーナーの発言だけが閉じた会話があっても枠は先頭に出て、開いている会話があれば足さない。名前の無い会話は「新しい会話(まだ発言なし)」・日時の代わりは「始めたばかり」", async () => {
  sessions = [
    session({
      id: "s-open",
      open: true,
      closed_at: null,
      first_message: "",
      last_message_at: null,
      transcript_available: false,
    }),
    session(),
  ];
  await openList();
  expect(panel().queryByTestId("chat-session-placeholder")).toBeNull();
  const openRow = rows()[0] as HTMLElement;
  expect(openRow).toHaveTextContent("新しい会話(まだ発言なし)");
  expect(openRow).toHaveTextContent("いまの会話");
  expect(openRow).toHaveTextContent("始めたばかり");
  expect(openRow.className).toContain("chat-session-current");
  expect(rows()[1]?.className).not.toContain("chat-session-current");
  expect(within(openRow).queryByRole("button", { name: "続ける" })).toBeNull();
});

it("「続ける」は閉じた会話の行に出て、開いている会話の行には出ない", async () => {
  sessions = [
    session({ id: "s-open", open: true, closed_at: null }),
    session(),
  ];
  await openList();
  const [openRow, closedRow] = rows() as [HTMLElement, HTMLElement];
  expect(within(openRow).queryByRole("button", { name: "続ける" })).toBeNull();
  expect(
    within(closedRow).getByRole("button", { name: "続ける" }),
  ).toBeEnabled();
});

it("全文のファイルが無い会話の行には「続ける」も「全文」も出ず、「全文はもう無い」が出る", async () => {
  sessions = [session({ transcript_available: false })];
  await openList();
  const r = within(rows()[0] as HTMLElement);
  expect(r.queryByRole("button", { name: "続ける" })).toBeNull();
  expect(r.queryByRole("link", { name: "全文" })).toBeNull();
  expect(r.getByText("全文はもう無い")).toBeInTheDocument();
  expect(rows()[0]?.querySelector(".chat-session-meta")).toHaveTextContent(
    "全文はもう無い",
  );
});

it("「続ける」を押すと、その会話を続ける口を呼び、一覧を閉じて、その会話の記録を出す", async () => {
  sessions = [session()];
  await openList();
  fireEvent.click(button("続ける"));
  expect(await panel().findByText("続きの会話の発言")).toBeInTheDocument();
  expect(resumed).toEqual(["s-closed"]);
  expect(screen.queryByTestId("chat-sessions")).toBeNull();
});

it("返事が進行中の間は「続ける」を押せない", async () => {
  chatBody = replyingWith({});
  sessions = [session()];
  await open();
  await panel().findByRole("button", { name: "止める" });
  fireEvent.click(button("会話の一覧"));
  expect(await panel().findByRole("button", { name: "続ける" })).toBeDisabled();
  expect(button("止める")).toBeEnabled();
});

it("「続ける」が transcript_unavailable で断られると、一覧のまま理由を出す", async () => {
  sessions = [session()];
  await openList();
  resumeError = new ApiError("transcript_unavailable", "gone", 409);
  fireEvent.click(button("続ける"));
  expect(await panel().findByRole("alert")).toHaveTextContent(
    "この会話は全文のファイルが無いので、続けられません。",
  );
  expect(panel().getByTestId("chat-sessions")).toBeInTheDocument();
});

it("一覧は、もう一度ボタンを押すと閉じて、欄の記録に戻る。会話が無ければ記録の無いいまの会話の枠を出す", async () => {
  await openList();
  expect(await panel().findByTestId("chat-session-placeholder")).toBeVisible();
  fireEvent.click(button("会話の一覧を閉じる"));
  expect(screen.queryByTestId("chat-sessions")).toBeNull();
  expect(screen.getByTestId("chat-log")).toBeVisible();
});

it("一覧を開いたまま文を送ると、欄の記録に戻る", async () => {
  await openList();
  fireEvent.change(screen.getByLabelText("オーケストレーターへの文"), {
    target: { value: "こんにちは" },
  });
  fireEvent.click(button("送る"));
  await waitFor(() => expect(screen.queryByTestId("chat-sessions")).toBeNull());
});

// ---- 全文の画面 ----

it("一覧の「全文」を押すと全文の画面が開き、発言・返事・道具の使用と結果・切った旨を読み取りだけで出す", async () => {
  sessions = [session()];
  transcript = {
    entries: [
      {
        kind: "owner",
        text: "仕様を作りたい",
        tool: null,
        truncated: false,
        at: "2026-11-24T09:00:00.000Z",
      },
      {
        kind: "assistant",
        text: "# 方針です",
        tool: null,
        truncated: false,
        at: null,
      },
      {
        kind: "tool_use",
        text: '{"command":"ls"}',
        tool: "Bash",
        truncated: false,
        at: null,
      },
      {
        kind: "tool_result",
        text: "a.md",
        tool: "Bash",
        truncated: true,
        at: null,
      },
    ],
  };
  await openList();
  const link = panel().getByRole("link", { name: "全文" });
  await act(async () => {
    window.location.hash = link.getAttribute("href") as string;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  const t = await screen.findByTestId("chat-transcript");
  const entries = await within(t).findAllByTestId("transcript-entry");
  expect(transcriptAsked[0]).toBe("s-closed");
  expect(entries).toHaveLength(4);
  expect(entries[0]).toHaveTextContent("オーナー");
  expect(entries[0]).toHaveTextContent("仕様を作りたい");
  expect(
    within(entries[1] as HTMLElement).getByRole("heading", {
      name: "方針です",
    }),
  ).toBeInTheDocument();
  expect(entries[2]).toHaveTextContent("道具の使用: Bash");
  expect(entries[2]).toHaveTextContent('{"command":"ls"}');
  expect(entries[3]).toHaveTextContent("道具の結果: Bash");
  expect(entries[3]).toHaveTextContent("長いので、ここで切りました。");
  expect(entries[2]).not.toHaveTextContent("切りました");
  expect(
    t.querySelectorAll("button, input, textarea, select, form"),
  ).toHaveLength(0);
});

it("AC-53a652e1: 会話の全文の返事の試作のリンクは、その会話のワークスペースの配る口の URL になる", async () => {
  transcript = {
    entries: [
      {
        kind: "assistant",
        text: "[通知の試作](.flywheel/request-inbox/prototypes/notify/) と [外](.flywheel/store.db)",
        tool: null,
        truncated: false,
        at: null,
      },
    ],
  };
  await open("#/a/alpha/chat/s-closed");
  const t = await screen.findByTestId("chat-transcript");
  const link = await within(t).findByRole("link", { name: "通知の試作" });
  expect(link).toHaveAttribute("href", "/prototypes/alpha/notify/");
  expect(link).toHaveAttribute("target", "_blank");
  expect(link).toHaveAttribute("rel", "noopener noreferrer");
  expect(within(t).getAllByRole("link")).toHaveLength(1);
});

it("全文が読めないとき、全文の画面は、その旨と、発言と返事は欄の記録で読めることを出す", async () => {
  transcript = new ApiError("transcript_unavailable", "gone", 404);
  await open("#/a/alpha/chat/s-gone");
  const t = await screen.findByTestId("chat-transcript-unavailable");
  expect(t).toHaveTextContent("全文を読めません。");
  expect(t).toHaveTextContent("Claude Code が古い会話を消した");
  expect(t).toHaveTextContent("発言と返事は、欄の記録で読めます。");
});

it("知らない会話の全文の画面は「見つかりません」になる", async () => {
  transcript = new ApiError("not_found", "no such session", 404);
  await open("#/a/alpha/chat/nothing");
  expect(await screen.findByText("見つかりません。")).toBeInTheDocument();
});

// ---- 課題の詳細 ----

// 全部の試験を並べて走らせる高い負荷では、詳細の描画が既定の待ち上限（要素 1 秒・試験 5 秒）を超える。
const DETAIL_WAIT = { timeout: 15000 };
const DETAIL_TEST_TIMEOUT = 20000;

it(
  "課題の詳細の費用の欄に、仕様づくりの額と、実装の予算に数えない旨が出る",
  async () => {
    detail = { spec_cost_usd: 0.4 };
    await open("#/a/alpha/challenges/C-3");
    const spec = await screen.findByTestId("spec-cost", {}, DETAIL_WAIT);
    expect(spec).toHaveTextContent(/仕様づくり\s*0\.4 USD/);
    expect(spec).toHaveTextContent("実装の予算には数えません");
    expect(spec.closest('[data-testid="detail-cost"]')).toContainElement(
      screen.getByTestId("cost"),
    );
  },
  DETAIL_TEST_TIMEOUT,
);

it(
  "紐づいた会話がある課題の詳細にも独立した会話区画を出さない",
  async () => {
    detail = {
      chat_sessions: [
        {
          id: "s-1",
          started_at: "2026-11-24T09:00:00.000Z",
          first_message: "仕様を作りたい",
          cost_usd: 0.42,
        },
      ],
    };
    await open("#/a/alpha/challenges/C-3");
    await screen.findByTestId("spec-cost", {}, DETAIL_WAIT);
    expect(screen.queryByTestId("detail-chat-sessions")).toBeNull();
  },
  DETAIL_TEST_TIMEOUT,
);
// ---- 新しい確認を見える位置へ送る（flywheel#1303） ----

const changed = () =>
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );

function spyScroll() {
  const scrolled: (string | undefined)[] = [];
  const proto = Element.prototype as { scrollIntoView?: unknown };
  const before = Object.getOwnPropertyDescriptor(proto, "scrollIntoView");
  proto.scrollIntoView = function (this: HTMLElement) {
    scrolled.push(this.dataset.promptId);
  };
  return {
    scrolled,
    restore: () => {
      if (before) Object.defineProperty(proto, "scrollIntoView", before);
      else Reflect.deleteProperty(proto, "scrollIntoView");
    },
  };
}

it("AC-53a652e1: 対話の欄の返事の試作のリンクは配る口の URL になり、置き場の外を指すものは文字のまま出る", async () => {
  chatBody = replyingWith({
    body: "[通知の試作](.flywheel/request-inbox/prototypes/notify/) と [外](.flywheel/request-inbox/prototypes/../x.md)",
  });
  await open();
  const link = await panel().findByRole("link", { name: "通知の試作" });
  expect(link).toHaveAttribute("href", "/prototypes/alpha/notify/");
  expect(link).toHaveAttribute("target", "_blank");
  expect(panel().getAllByRole("link")).toHaveLength(1);
  expect(
    panel().getByText(
      /\[外\]\(\.flywheel\/request-inbox\/prototypes\/\.\.\/x\.md\)/,
    ),
  ).toBeInTheDocument();
});

it("答えを待つ確認が新しく出ると、その確認を欄の見える位置へ送る。読み直しただけでは送り直さない", async () => {
  const spy = spyScroll();
  try {
    chatBody = replyingWith({ body: "調べています" });
    await open();
    await panel().findByText("調べています");
    expect(spy.scrolled).toEqual([]);

    chatBody = replyingWith({ prompts: [permission({ id: 7 })] });
    changed();
    await findPrompt();
    await waitFor(() => expect(spy.scrolled).toEqual(["7"]));

    // 同じ確認のまま読み直しても、送り直さない
    chatBody = replyingWith({
      body: "追記",
      prompts: [permission({ id: 7 })],
    });
    changed();
    await panel().findByText("追記");
    expect(spy.scrolled).toEqual(["7"]);

    // 答え終えた確認へは送らず、次に出た確認へ送る
    chatBody = replyingWith({
      prompts: [permission({ id: 7, state: "denied" }), permission({ id: 9 })],
    });
    changed();
    await waitFor(() => expect(spy.scrolled).toEqual(["7", "9"]));
  } finally {
    spy.restore();
  }
});

it("答えを待つ確認が同時に 2 件出たら古いほうへ送り、それに答え終えたら次の確認へ送る", async () => {
  const spy = spyScroll();
  try {
    chatBody = replyingWith({
      prompts: [permission({ id: 9 }), permission({ id: 7 })],
    });
    await open();
    await waitFor(() => expect(spy.scrolled).toEqual(["7"]));

    chatBody = replyingWith({
      prompts: [permission({ id: 9 }), permission({ id: 7, state: "allowed" })],
    });
    changed();
    await waitFor(() => expect(spy.scrolled).toEqual(["7", "9"]));
  } finally {
    spy.restore();
  }
});

it("欄を開いたときに答えを待つ確認があれば、その確認を見える位置へ送る", async () => {
  const spy = spyScroll();
  try {
    chatBody = replyingWith({ prompts: [permission({ id: 7 })] });
    await open();
    await findPrompt();
    await waitFor(() => expect(spy.scrolled).toEqual(["7"]));
  } finally {
    spy.restore();
  }
});

it("会話の一覧を開いている間に出た確認は、一覧を閉じたときに見える位置へ送る", async () => {
  const spy = spyScroll();
  try {
    chatBody = replyingWith({ body: "調べています" });
    await open();
    await panel().findByText("調べています");
    fireEvent.click(button("会話の一覧"));
    chatBody = replyingWith({
      body: "確認します",
      prompts: [permission({ id: 7 })],
    });
    changed();
    await waitFor(() =>
      expect(
        screen.getByTestId("chat-panel").querySelector('[data-prompt-id="7"]'),
      ).not.toBeNull(),
    );
    expect(spy.scrolled).toEqual([]);
    fireEvent.click(button("会話の一覧を閉じる"));
    await waitFor(() => expect(spy.scrolled).toEqual(["7"]));
  } finally {
    spy.restore();
  }
});

it("#1460: 短い会話で既に見えている確認に答えた後も新着に追従する", async () => {
  // 確認が既に見えている場合、scrollIntoView は移動せず scroll イベントも発生しない。
  const spy = spyScroll();
  try {
    chatBody = replyingWith({ body: "確認の前" });
    await open();
    await panel().findByText("確認の前");
    const log = panel().getByTestId("chat-log");
    let height = 100;
    let top = 0;
    Object.defineProperties(log, {
      clientHeight: { get: () => 100 },
      scrollHeight: { get: () => height },
      scrollTop: {
        get: () => top,
        set: (value: number) => {
          top = Math.min(height - 100, value);
        },
      },
    });
    chatBody = replyingWith({ prompts: [permission({ id: 7 })] });
    changed();
    await findPrompt();
    expect(spy.scrolled).toEqual(["7"]);
    expect(top).toBe(0);
    height = 500;
    chatBody = replyingWith({
      body: "回答後に長い返事",
      prompts: [permission({ id: 7, state: "allowed" })],
    });
    changed();
    await panel().findByText("回答後に長い返事");
    expect(top).toBe(400);
    expect(
      panel().queryByRole("button", { name: "最新のメッセージへ ↓" }),
    ).toBeNull();
  } finally {
    spy.restore();
  }
});

// ---- 答えた後の並び（S3） ----

const answeredQ = (
  id: number,
  q: ChatPrompt["questions"][number],
  answer: string,
  o: Partial<ChatPrompt> = {},
): ChatPrompt =>
  question([q], {
    id,
    state: "answered",
    answer: {
      decision: null,
      message: null,
      answers: { [q.question]: answer },
    },
    answered_at: "2026-11-25T00:01:00.000Z",
    ...o,
  });
const pos = (body_chars: number, activity_count: number) => ({
  body_chars,
  activity_count,
});
const tool = (id: string) => ({
  id,
  state: "ok",
  target: `cmd-${id}`,
  tool: "Bash",
});
// 欄の上から下への、吹き出しと問いの並び
const order = () =>
  Array.from(
    panel()
      .getByTestId("chat-log")
      .querySelectorAll<HTMLElement>(
        "[data-testid='chat-message-orchestrator'], [data-testid='chat-question'], [data-testid='chat-answer']",
      ),
  ).map((el) => `${el.dataset.testid}:${(el.textContent ?? "").slice(0, 40)}`);

it("AC-f6802d9e・AC-e85b6e24・AC-af10913e・AC-0cbc29ad: 文1→道具a→問い→回答→文2→道具b→許可の確認→文3 が、問いの上と回答の下に分かれて出る", async () => {
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        body: "文1\n\n文2\n\n文3",
        activity: [tool("a"), tool("b")],
        prompts: [
          answeredQ(7, single, "案B", { position: pos(2, 1) }),
          permission({ id: 9, state: "allowed" }),
        ],
      }),
    ],
  });
  await open();
  await panel().findByText("文2");
  const els = panel()
    .getByTestId("chat-log")
    .querySelectorAll<HTMLElement>(
      "[data-testid='chat-message-orchestrator'], [data-testid='chat-question'], [data-testid='chat-answer']",
    );
  expect(Array.from(els).map((e) => e.dataset.testid)).toEqual([
    "chat-message-orchestrator",
    "chat-question",
    "chat-answer",
    "chat-message-orchestrator",
  ]);
  const [before, qrow, ans, after] = Array.from(els);
  expect(before).toHaveTextContent("文1");
  expect(before).not.toHaveTextContent("文2");
  expect(
    within(before as HTMLElement).getByTestId("chat-activity"),
  ).toHaveTextContent("1 件");
  // たたんだ行は勝手に開かない
  const details = (qrow as HTMLElement).querySelector("details");
  expect(details).not.toBeNull();
  expect(details?.open).toBe(false);
  expect(qrow).toHaveTextContent("回答済みの問い");
  expect(ans).toHaveTextContent(single.question);
  expect(ans).toHaveTextContent("案B");
  expect(ans).not.toHaveTextContent("回答:");
  expect(after).toHaveTextContent("文2");
  expect(after).toHaveTextContent("文3");
  expect(
    within(after as HTMLElement).getByTestId("chat-activity"),
  ).toHaveTextContent("1 件");
  expect(after).toHaveTextContent("許可しました");
});

it("AC-f640ee1b: 問いの後に文が届いても、問いより前の吹き出しは変わらず、選びかけと書きかけも残る", async () => {
  const waiting = (body: string) =>
    replyingWith({
      body,
      prompts: [question([single], { id: 7, position: pos(2, 0) })],
    });
  chatBody = waiting("前の");
  await open();
  const p = await findPrompt();
  fireEvent.click(within(p).getByRole("radio", { name: ownerText }));
  fireEvent.change(other(p, single.question), {
    target: { value: "書きかけ" },
  });
  const before = panel().getAllByTestId(
    "chat-message-orchestrator",
  )[0] as HTMLElement;
  const html = before.innerHTML;
  chatBody = waiting("前の\n\n続きの文");
  await act(async () => {
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    });
  });
  await panel().findByText("続きの文");
  expect(panel().getAllByTestId("chat-message-orchestrator")[0]).toBe(before);
  expect(before.innerHTML).toBe(html);
  expect(other(await findPrompt(), single.question)).toHaveValue("書きかけ");
});

it("AC-303e793e・AC-1755a317・AC-01475727: 問いと回答が 2 回続く返事は順に並び、終わりの文は最後に 1 回だけ、コピーは吹き出しの文だけ", async () => {
  const writeText = vi.fn(async () => {});
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        state: "stopped",
        body: "一\n\n二\n\n三",
        prompts: [
          answeredQ(7, single, "案A", { position: pos(1, 0) }),
          answeredQ(8, multi, "試験, 画面", { position: pos(4, 0) }),
        ],
      }),
    ],
  });
  await open();
  await panel().findByText("三");
  const flat = order();
  expect(flat.map((s) => s.split(":")[0])).toEqual([
    "chat-message-orchestrator",
    "chat-question",
    "chat-answer",
    "chat-message-orchestrator",
    "chat-question",
    "chat-answer",
    "chat-message-orchestrator",
  ]);
  expect(panel().getAllByTestId("chat-state")).toHaveLength(1);
  expect(flat[6]).toContain("三");
  const bubbles = panel().getAllByTestId("chat-message-orchestrator");
  fireEvent.click(
    within(bubbles[1] as HTMLElement).getByRole("button", {
      name: "メッセージをコピー",
    }),
  );
  await waitFor(() => expect(writeText).toHaveBeenCalledWith("二"));
  Reflect.deleteProperty(navigator, "clipboard");
});

it("AC-bba0155f: 1 件の確認に問いが 2 つあれば、回答は 1 つの吹き出しに、問いの順の引用と答えの組で出る", async () => {
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        prompts: [
          question([single, multi], {
            id: 7,
            state: "answered",
            position: pos(0, 0),
            answer: {
              decision: null,
              message: null,
              answers: {
                [single.question]: "案B",
                [multi.question]: "試験, 画面",
              },
            },
          }),
        ],
      }),
    ],
  });
  await open();
  const ans = await panel().findAllByTestId("chat-answer");
  expect(ans).toHaveLength(1);
  const quotes = within(ans[0] as HTMLElement).getAllByRole("button");
  expect(quotes.map((b) => b.textContent)).toEqual([
    single.question,
    multi.question,
  ]);
  expect(ans[0]).toHaveTextContent("案B");
  expect(ans[0]).toHaveTextContent("試験, 画面");
});

it("AC-c6fe13b0・AC-4e801a62・AC-64d374cd: 引用を押すと問いの行が見える位置まで動いてフォーカスが移り、行は開かず、開くと選択肢と選んだものを読める", async () => {
  const scrolled: Element[] = [];
  const orig = Element.prototype.scrollIntoView;
  Element.prototype.scrollIntoView = function (this: Element) {
    scrolled.push(this);
  };
  try {
    chatBody = chatOf({
      messages: [
        msg({
          id: 2,
          body: "前後",
          prompts: [answeredQ(7, single, "案B", { position: pos(1, 0) })],
        }),
      ],
    });
    await open();
    const quote = await panel().findByRole("button", { name: single.question });
    const summary = screen.getByText("回答済みの問い");
    fireEvent.click(quote);
    expect(scrolled).toContain(summary);
    expect(summary).toHaveFocus();
    expect((summary.closest("details") as HTMLDetailsElement).open).toBe(false);
    const row = summary.closest("details") as HTMLElement;
    expect(row).toHaveTextContent("案A");
    expect(row).toHaveTextContent("小さく直す");
    const chosen = row.querySelectorAll("li[data-selected='true']");
    expect(chosen).toHaveLength(1);
    expect(chosen[0]).toHaveTextContent("案B");
  } finally {
    Element.prototype.scrollIntoView = orig;
  }
});

it("AC-7b196e47・AC-20b8a800・AC-b71c01e3: 答えられなかった問いは回答を出さず、その後の文は下に出て、断った問いは返事の最後に出る", async () => {
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        body: "前後",
        prompts: [
          question([single], { id: 7, state: "expired", position: pos(1, 0) }),
          question([multi], { id: 8, state: "denied" }),
        ],
      }),
    ],
  });
  await open();
  await panel().findByText("後");
  expect(panel().queryAllByTestId("chat-answer")).toHaveLength(0);
  const flat = order();
  expect(flat.map((s) => s.split(":")[0])).toEqual([
    "chat-message-orchestrator",
    "chat-question",
    "chat-message-orchestrator",
  ]);
  expect(flat[1]).toContain("答えられませんでした");
  const last = panel().getAllByTestId(
    "chat-message-orchestrator",
  )[1] as HTMLElement;
  expect(last).toHaveTextContent("後");
  expect(last).toHaveTextContent("断りました");
});

it("AC-8507c1dd・AC-d854627a: 位置が無い答えた問いは区切らず、文の全部・道具・たたんだ問い・回答の順で、終わりの文は 1 回だけ", async () => {
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        state: "stopped",
        body: "文1\n\n文2",
        activity: [tool("a")],
        prompts: [
          answeredQ(7, single, "案A"),
          question([multi], {
            id: 8,
            state: "answered",
            answer: {
              decision: null,
              message: null,
              answers: { [multi.question]: "文書" },
            },
          }),
        ],
      }),
    ],
  });
  await open();
  await panel().findByText("文2");
  const flat = order();
  expect(flat.map((s) => s.split(":")[0])).toEqual([
    "chat-message-orchestrator",
    "chat-question",
    "chat-answer",
    "chat-question",
    "chat-answer",
    "chat-message-orchestrator",
  ]);
  const first = panel().getAllByTestId(
    "chat-message-orchestrator",
  )[0] as HTMLElement;
  expect(first).toHaveTextContent("文1");
  expect(first).toHaveTextContent("文2");
  expect(within(first).getByTestId("chat-activity")).toBeInTheDocument();
  expect(
    panel().getAllByRole("button", { name: single.question }),
  ).toHaveLength(1);
  expect(panel().getAllByText("回答済みの問い")).toHaveLength(2);
  // 終わりの文は、最後の吹き出しにだけ（問いの後に文が無いので、その文だけの吹き出しが付く）
  expect(panel().getAllByTestId("chat-state")).toHaveLength(1);
});

it("「回答済みの問い」の見出しに「, 」を含む選択肢と、ほかの答えは、選んだものを正しく示す", async () => {
  const q2 = {
    multi_select: true,
    options: [
      { label: "a, b", description: "" },
      { label: "c", description: "" },
    ],
    question: "複数？",
  };
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        prompts: [answeredQ(7, q2, "a, b, 設定", { position: pos(0, 0) })],
      }),
    ],
  });
  await open();
  const row = (await findPrompt()) as HTMLElement;
  const chosen = Array.from(row.querySelectorAll("li[data-selected='true']"));
  expect(chosen.map((e) => e.textContent)).toEqual([
    expect.stringContaining("a, b"),
    expect.stringContaining("設定"),
  ]);
});

// ---- 新着への追従と、回答済みの問いの開け閉め ----

function sizedLog(initial: number) {
  const log = panel().getByTestId("chat-log");
  const size = { height: initial, top: 0 };
  Object.defineProperties(log, {
    clientHeight: { get: () => 100 },
    scrollHeight: { get: () => size.height },
    scrollTop: {
      get: () => size.top,
      set: (value: number) => {
        size.top = Math.min(size.height - 100, value);
      },
    },
  });
  return size;
}

it("短い会話で「回答済みの問い」を開いた後も、新着に追従する", async () => {
  chatBody = replyingWith({
    body: "前",
    prompts: [answeredQ(7, single, "案B", { position: pos(1, 0) })],
  });
  await open();
  await panel().findByText("回答済みの問い");
  const size = sizedLog(100);
  fireEvent.click(panel().getByText("回答済みの問い"));
  await waitFor(() =>
    expect(
      (
        panel()
          .getByText("回答済みの問い")
          .closest("details") as HTMLDetailsElement
      ).open,
    ).toBe(true),
  );
  // 開く・閉じる後も下端にいる（scroll イベントは起きない）
  await new Promise((r) => setTimeout(r, 0));
  size.height = 500;
  chatBody = replyingWith({
    body: "前後に新着",
    prompts: [answeredQ(7, single, "案B", { position: pos(1, 0) })],
  });
  changed();
  await panel().findByText(/新着/);
  expect(size.top).toBe(400);
  expect(
    panel().queryByRole("button", { name: "最新のメッセージへ ↓" }),
  ).toBeNull();
});

it("下端で「回答済みの問い」を開いて閉じた後も、新着に追従する", async () => {
  chatBody = replyingWith({
    body: "前",
    prompts: [answeredQ(7, single, "案B", { position: pos(1, 0) })],
  });
  await open();
  await panel().findByText("回答済みの問い");
  const size = sizedLog(500);
  size.top = 400;
  const summary = panel().getByText("回答済みの問い");
  const details = summary.closest("details") as HTMLDetailsElement;
  fireEvent.click(summary);
  await waitFor(() => expect(details.open).toBe(true));
  fireEvent.click(summary);
  await waitFor(() => expect(details.open).toBe(false));
  await new Promise((r) => setTimeout(r, 0));
  size.height = 900;
  chatBody = replyingWith({
    body: "前後に新着",
    prompts: [answeredQ(7, single, "案B", { position: pos(1, 0) })],
  });
  changed();
  await panel().findByText(/新着/);
  expect(size.top).toBe(800);
});

it("「回答済みの問い」を開くと、推奨の印は札になり、選んだものは示され、回答の吹き出しは記録のまま", async () => {
  const rec = {
    multi_select: false,
    options: [
      { label: "案A", description: "" },
      { label: "案B (Recommended)", description: "" },
      { label: "案C（推奨）", description: "" },
    ],
    question: "どれ？",
  };
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        body: "前",
        prompts: [
          answeredQ(7, rec, "案B (Recommended)", { position: pos(1, 0) }),
        ],
      }),
    ],
  });
  await open();
  const summary = await panel().findByText("回答済みの問い");
  fireEvent.click(summary);
  const row = summary.closest("details") as HTMLElement;
  const items = Array.from(row.querySelectorAll("li"));
  expect(items[1]).toHaveTextContent("案B");
  expect(items[1]).not.toHaveTextContent("Recommended");
  expect(items[1]?.querySelector(".chat-recommended")).toHaveTextContent(
    "推奨",
  );
  expect(items[1]?.dataset.selected).toBe("true");
  expect(items[2]).not.toHaveTextContent("（推奨）");
  expect(items[2]?.querySelector(".chat-recommended")).not.toBeNull();
  expect(items[2]?.dataset.selected).toBe("false");
  const answer = panel().getByTestId("chat-answer");
  expect(answer).toHaveTextContent("案B (Recommended)");
});

it("位置が無い返事と位置を持つ返事が続くとき、後の返事だけが問いの所で分かれる", async () => {
  chatBody = chatOf({
    messages: [
      msg({ id: 2, body: "古い返事", prompts: [answeredQ(7, single, "案A")] }),
      msg({
        id: 3,
        body: "新1新2",
        prompts: [answeredQ(8, multi, "試験", { position: pos(2, 0) })],
      }),
    ],
  });
  await open();
  await panel().findByText(/新1/);
  const msgs = panel().getAllByTestId("chat-message-orchestrator");
  // 古い返事は 1 吹き出し（問いの前後で分けない）、後の返事は問いの前後で 2 吹き出し
  expect(msgs).toHaveLength(3);
  expect(msgs[0]).toHaveTextContent("古い返事");
  expect(msgs[1]).toHaveTextContent("新1");
  expect(msgs[1]).not.toHaveTextContent("新2");
  expect(msgs[2]).toHaveTextContent("新2");
});

it("問いの所で分かれた返事が進行中のとき、「返事を待っています…」は最後に 1 回だけ出る", async () => {
  chatBody = replyingWith({
    body: "前後",
    prompts: [answeredQ(7, single, "案B", { position: pos(1, 0) })],
  });
  await open();
  await panel().findByText("後");
  expect(panel().getAllByText("返事を待っています…")).toHaveLength(1);
  const states = panel().getAllByTestId("chat-state");
  expect(states).toHaveLength(1);
  const all = panel().getAllByTestId("chat-message-orchestrator");
  expect(all[all.length - 1]).toContainElement(states[0] as HTMLElement);
});

it("Codex の問い（request_user_input）でも、問いの所で分かれる", async () => {
  chatBody = chatOf({
    messages: [
      msg({
        id: 2,
        body: "前後",
        prompts: [
          answeredQ(7, single, "案A", {
            position: pos(1, 0),
            tool: "request_user_input",
          }),
        ],
      }),
    ],
  });
  await open();
  await panel().findByText("後");
  expect(order().map((s) => s.split(":")[0])).toEqual([
    "chat-message-orchestrator",
    "chat-question",
    "chat-answer",
    "chat-message-orchestrator",
  ]);
});

it("途中経過を受けながら読んだ並びと、初めから読み込んだ並びは同じ", async () => {
  const final = (state: "replying" | "done") =>
    msg({
      id: 2,
      state,
      body: "前後",
      activity: [tool("a")],
      prompts: [answeredQ(7, single, "案B", { position: pos(1, 1) })],
    });
  chatBody = chatOf({
    state: "replying",
    messages: [
      msg({ id: 2, state: "replying", body: "前", activity: [tool("a")] }),
    ],
  });
  await open();
  await panel().findByText("前");
  chatBody = chatOf({ state: "replying", messages: [final("replying")] });
  changed();
  await panel().findByText("後");
  chatBody = chatOf({ messages: [final("done")] });
  changed();
  await waitFor(() =>
    expect(panel().queryByText("返事を待っています…")).toBeNull(),
  );
  const streamed = order();
  cleanup();
  FakeEventSource.instances = [];
  await open();
  await panel().findByText("後");
  expect(order()).toEqual(streamed);
});

// ---- 会話の名前（S6） ----

const nameInput = () =>
  within(rows()[0] as HTMLElement).getByRole("textbox", { name: "会話の名前" });
const rowButton = (name: string) =>
  within(rows()[0] as HTMLElement).getByRole("button", { name });
const reloadList = async () => {
  await act(async () => {
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    });
  });
};

it("1 行目は、名前・最初の発言の先頭・「新しい会話(まだ発言なし)」の順に、あるものを出す", async () => {
  sessions = [
    session({ id: "a", name: "付けた名前", first_message: "最初の発言" }),
    session({ id: "b", name: "", first_message: "最初の発言 b" }),
    session({ id: "c", name: "", first_message: "", open: true }),
  ];
  await openList();
  const lines = rows().map(
    (r) => r.querySelector(".chat-session-name")?.textContent,
  );
  expect(lines).toEqual([
    "付けた名前",
    "最初の発言 b",
    "新しい会話(まだ発言なし)",
  ]);
});

it("記録のある会話の 2 行目に「名前を変える」が出る。押すと 1 行目が入力欄に変わり、「保存」「やめる」が出る。始めの値は付いている名前（無ければ空）", async () => {
  sessions = [
    session({ id: "a", name: "付けた名前" }),
    session({ id: "b", name: "" }),
  ];
  await openList();
  const meta = rows()[0]?.querySelector(".chat-session-meta");
  expect(meta).toHaveTextContent("名前を変える");
  fireEvent.click(rowButton("名前を変える"));
  expect(nameInput()).toHaveValue("付けた名前");
  expect(rowButton("保存")).toBeEnabled();
  expect(rowButton("やめる")).toBeEnabled();
  expect(rows()[0]?.querySelector(".chat-session-name")).toBeNull();
  fireEvent.click(
    within(rows()[1] as HTMLElement).getByRole("button", {
      name: "名前を変える",
    }),
  );
  expect(
    within(rows()[1] as HTMLElement).getByRole("textbox", {
      name: "会話の名前",
    }),
  ).toHaveValue("");
});

it("閉じた会話にも、いまの会話にも、名前を書いて「保存」を押すと、1 行目がその名前になる。口へは書いた文を送り、読み直す", async () => {
  sessions = [
    session({
      id: "cur",
      open: true,
      closed_at: null,
      first_message: "いまの",
    }),
    session({ id: "old", first_message: "閉じた" }),
  ];
  await openList();
  for (const [i, id, text] of [
    [0, "cur", "いまの会話の名前"],
    [1, "old", "通知メールの再送の仕様"],
  ] as const) {
    const r = within(rows()[i] as HTMLElement);
    fireEvent.click(r.getByRole("button", { name: "名前を変える" }));
    fireEvent.change(r.getByRole("textbox", { name: "会話の名前" }), {
      target: { value: text },
    });
    fireEvent.click(r.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(rows()[i]?.querySelector(".chat-session-name")).toHaveTextContent(
        text,
      ),
    );
    expect(nameCalls.at(-1)).toEqual([id, text]);
  }
  expect(panel().queryByRole("textbox", { name: "会話の名前" })).toBeNull();
});

it("「やめる」を押すと、口を呼ばず、元の 1 行目に戻る。書きかけは残らない", async () => {
  sessions = [session({ name: "元の名前" })];
  await openList();
  fireEvent.click(rowButton("名前を変える"));
  fireEvent.change(nameInput(), { target: { value: "書きかけ" } });
  fireEvent.click(rowButton("やめる"));
  expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
    "元の名前",
  );
  expect(nameCalls).toEqual([]);
  fireEvent.click(rowButton("名前を変える"));
  expect(nameInput()).toHaveValue("元の名前");
});

it("名前のある会話で、空（空白だけを含む）にして保存すると、空の文を口へ送り、名前が無い状態の 1 行目に戻る", async () => {
  sessions = [session({ name: "元の名前", first_message: "最初の発言" })];
  await openList();
  for (const text of ["", "  \u3000 "]) {
    fireEvent.click(rowButton("名前を変える"));
    fireEvent.change(nameInput(), { target: { value: text } });
    fireEvent.click(rowButton("保存"));
    await waitFor(() =>
      expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
        "最初の発言",
      ),
    );
    expect(nameCalls.at(-1)).toEqual(["s-closed", text]);
    sessions = [session({ name: "元の名前", first_message: "最初の発言" })];
    await reloadList();
    await waitFor(() =>
      expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
        "元の名前",
      ),
    );
  }
});

it("61 文字以上の間は「60 文字まで」が出て「保存」を押せず、書いた文は切られない。前後の空白を除いて 60 文字なら押せる。絵文字は 1 文字と数える", async () => {
  sessions = [session()];
  await openList();
  fireEvent.click(rowButton("名前を変える"));
  const long = "あ".repeat(61);
  fireEvent.change(nameInput(), { target: { value: long } });
  expect(screen.getByTestId("chat-session-name-limit")).toHaveTextContent(
    "60 文字まで",
  );
  expect(rowButton("保存")).toBeDisabled();
  expect(nameInput()).toHaveValue(long);
  fireEvent.keyDown(nameInput(), { key: "Enter" });
  expect(nameCalls).toEqual([]);
  fireEvent.change(nameInput(), { target: { value: long.slice(1) } });
  expect(screen.queryByTestId("chat-session-name-limit")).toBeNull();
  expect(rowButton("保存")).toBeEnabled();
  fireEvent.change(nameInput(), {
    target: { value: ` \u3000${"あ".repeat(60)} ` },
  });
  expect(rowButton("保存")).toBeEnabled();
  fireEvent.change(nameInput(), { target: { value: "😀".repeat(60) } });
  expect(rowButton("保存")).toBeEnabled();
  fireEvent.change(nameInput(), { target: { value: "😀".repeat(61) } });
  expect(rowButton("保存")).toBeDisabled();
});

it("書きかけは、ストアの変化の知らせで一覧を読み直しても、読み直しが 1 回失敗して次に成功しても、残る", async () => {
  sessions = [session(), session({ id: "b", first_message: "別の会話" })];
  await openList();
  fireEvent.click(rowButton("名前を変える"));
  fireEvent.change(nameInput(), { target: { value: "書きかけの名前" } });
  await reloadList();
  expect(nameInput()).toHaveValue("書きかけの名前");
  sessionsFail = true;
  await reloadList();
  await waitFor(() => expect(panel().queryByTestId("chat-session")).toBeNull());
  sessionsFail = false;
  sessions = [session({ first_message: "読み直し後" }), session({ id: "b" })];
  await reloadList();
  await panel()
    .findByText("別の会話")
    .catch(() => undefined);
  await waitFor(() => expect(nameInput()).toHaveValue("書きかけの名前"));
});

it("保存の口が誤りを返したら、失敗の文が出る。書いた文は入力欄に残り、もう一度保存すると付く", async () => {
  sessions = [session()];
  await openList();
  fireEvent.click(rowButton("名前を変える"));
  fireEvent.change(nameInput(), { target: { value: "書いた名前" } });
  nameError = new ApiError("validation_failed", "名前の形が違います", 400);
  fireEvent.click(rowButton("保存"));
  expect(await panel().findByRole("alert")).toHaveTextContent(
    "名前の形が違います",
  );
  expect(nameInput()).toHaveValue("書いた名前");
  nameError = null;
  fireEvent.click(rowButton("保存"));
  await waitFor(() =>
    expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
      "書いた名前",
    ),
  );
  expect(panel().queryByRole("alert")).toBeNull();
});

it("キーボードだけで、「名前を変える」から入力・Enter での保存と、Escape・「やめる」でのやめる操作ができる。IME の変換を確定する Enter では保存しない", async () => {
  sessions = [session()];
  await openList();
  const start = rowButton("名前を変える");
  start.focus();
  fireEvent.click(start); // Enter・Space はふつうのボタンの押下になる
  expect(nameInput()).toHaveFocus();
  fireEvent.change(nameInput(), { target: { value: "かな" } });
  // IME の変換を確定する Enter（isComposing・keyCode 229）は保存しない。
  fireEvent.keyDown(nameInput(), { key: "Enter", isComposing: true });
  fireEvent.keyDown(nameInput(), { key: "Enter", keyCode: 229 });
  expect(nameCalls).toEqual([]);
  fireEvent.keyDown(nameInput(), { key: "Enter" });
  await waitFor(() => expect(nameCalls).toEqual([["s-closed", "かな"]]));
  await waitFor(() =>
    expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
      "かな",
    ),
  );
  fireEvent.click(rowButton("名前を変える"));
  fireEvent.keyDown(nameInput(), { key: "Escape" });
  expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
    "かな",
  );
  expect(nameCalls).toHaveLength(1);
  // 「保存」「やめる」はふつうのボタン（Tab で届き、Enter・Space で押せる）。
  fireEvent.click(rowButton("名前を変える"));
  expect(rowButton("保存").tagName).toBe("BUTTON");
  expect(rowButton("やめる").tagName).toBe("BUTTON");
});

it("名前は書いた文字のまま出る（Markdown・HTML として解釈しない）。名前 60 文字・課題 33 件でも、たたんだ枠は 1 行目の 1 要素と 2 行目の 1 要素に収まる", async () => {
  const name = `<b>強調</b> **太字** ${"あ".repeat(40)}`.slice(0, 60);
  sessions = [
    session({
      name,
      cost_unknown: true,
      challenges: Array.from({ length: 33 }, (_, i) =>
        ch(`C-${i + 1}`, `課題 ${i + 1}`, "in_progress"),
      ),
    }),
  ];
  await openList();
  const r = rows()[0] as HTMLElement;
  expect(r.querySelector(".chat-session-name")?.textContent).toBe(name);
  expect(r.querySelector("b")).toBeNull();
  expect(r.querySelector("strong")).toBeNull();
  expect(r.querySelectorAll(".chat-session-line")).toHaveLength(2);
  expect(r.querySelector(".chat-session-challenges")).toBeNull();
});

// ---- 発言の前のいまの会話に名前を付ける（S6） ----

const placeholder = () => panel().getByTestId("chat-session-placeholder");
const placeholderInput = () =>
  within(placeholder()).getByRole("textbox", { name: "会話の名前" });
const startNamingNewSession = () =>
  fireEvent.click(
    within(placeholder()).getByRole("button", { name: "名前を変える" }),
  );
const currentFrames = () =>
  panel()
    .queryAllByTestId(/^chat-session(-placeholder)?$/)
    .filter((e) => e.className.includes("chat-session-current"));

it("記録の無いいまの会話の枠にも「名前を変える」が出る。書いて「保存」を押すと、新しい口へ書いた文を送り、枠が 1 つのまま 1 行目が書いた名前・「始めたばかり」・費用・「全文はもう無い」になる", async () => {
  await openList();
  expect(placeholder()).toHaveTextContent("名前を変える");
  startNamingNewSession();
  expect(placeholderInput()).toHaveValue("");
  fireEvent.change(placeholderInput(), {
    target: { value: "通知メールの再送" },
  });
  fireEvent.click(within(placeholder()).getByRole("button", { name: "保存" }));
  await waitFor(() =>
    expect(panel().queryByTestId("chat-session-placeholder")).toBeNull(),
  );
  expect(newNameCalls).toEqual(["通知メールの再送"]);
  expect(currentFrames()).toHaveLength(1);
  const r = rows()[0] as HTMLElement;
  expect(r.querySelector(".chat-session-name")).toHaveTextContent(
    "通知メールの再送",
  );
  expect(r).toHaveTextContent("いまの会話");
  expect(r).toHaveTextContent("始めたばかり");
  expect(r).toHaveTextContent("$");
  expect(r).toHaveTextContent("全文はもう無い");
  expect(within(r).queryByRole("button", { name: "続ける" })).toBeNull();
  expect(within(r).queryByRole("link", { name: "全文" })).toBeNull();
});

it("名前を空（空白だけを含む）にして保存すると、元の 1 行目の枠へ戻る。会話の記録は作られない", async () => {
  await openList();
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "  \u3000 " } });
  fireEvent.click(within(placeholder()).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(newNameCalls).toHaveLength(1));
  await waitFor(() =>
    expect(panel().queryByRole("textbox", { name: "会話の名前" })).toBeNull(),
  );
  expect(placeholder()).toHaveTextContent("新しい会話(まだ発言なし)");
  expect(panel().queryAllByTestId("chat-session")).toHaveLength(0);
});

it("61 文字の名前は「保存」が押せず、口を呼ばない。「やめる」で元の枠へ戻る", async () => {
  await openList();
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "あ".repeat(61) } });
  expect(
    within(placeholder()).getByRole("button", { name: "保存" }),
  ).toBeDisabled();
  expect(newNameCalls).toEqual([]);
  fireEvent.click(
    within(placeholder()).getByRole("button", { name: "やめる" }),
  );
  expect(placeholder()).toHaveTextContent("新しい会話(まだ発言なし)");
});

it("保存の口が誤りを返すと、失敗の文が出て、書いた文は入力欄に残る", async () => {
  await openList();
  newNameError = new ApiError("internal", "保存できません", 500);
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "残る文" } });
  fireEvent.click(within(placeholder()).getByRole("button", { name: "保存" }));
  expect(await within(placeholder()).findByRole("alert")).toBeInTheDocument();
  expect(placeholderInput()).toHaveValue("残る文");
});

it("モデルと effort を選んでから名前を付けて発言すると、送る要求の設定に選んだ値が入る。枠は名前を付けた後も発言の後も 1 つだけ", async () => {
  await open();
  const model = panel().getByLabelText("対話モデル");
  const effort = panel().getByLabelText("対話 effort");
  await waitFor(() => expect(model).toBeEnabled());
  fireEvent.change(model, { target: { value: "sonnet" } });
  fireEvent.change(effort, { target: { value: "medium" } });
  fireEvent.click(button("会話の一覧"));
  await panel().findByTestId("chat-sessions");
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "先に名前" } });
  fireEvent.click(within(placeholder()).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(rows()).toHaveLength(1));
  expect(currentFrames()).toHaveLength(1);
  // 名前を付けた会話（発言 0 件）へ引き継がれて、選んだ値が残る。
  await waitFor(() => expect(model).toHaveValue("sonnet"));
  expect(effort).toHaveValue("medium");

  fireEvent.click(button("会話の一覧を閉じる"));
  fireEvent.change(screen.getByLabelText("オーケストレーターへの文"), {
    target: { value: "最初の発言" },
  });
  fireEvent.click(button("送る"));
  await waitFor(() =>
    expect(sendBodies).toEqual([
      { text: "最初の発言", settings: { model: "sonnet", effort: "medium" } },
    ]),
  );
  fireEvent.click(button("会話の一覧"));
  await panel().findByTestId("chat-sessions");
  await waitFor(() => expect(rows()[0]).toHaveTextContent("最後の発言"));
  expect(currentFrames()).toHaveLength(1);
  expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
    "先に名前",
  );
});

it("書いている間に flywheel の文で会話ができると、書きかけがその会話の入力欄に残り、保存するとその会話に付く", async () => {
  await openList();
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "書きかけ" } });
  sessions = [
    session({
      id: "fw",
      open: true,
      closed_at: null,
      first_message: "",
      last_message_at: null,
      transcript_available: false,
    }),
  ];
  await reloadList();
  await waitFor(() =>
    expect(panel().queryByTestId("chat-session-placeholder")).toBeNull(),
  );
  expect(nameInput()).toHaveValue("書きかけ");
  fireEvent.click(rowButton("保存"));
  await waitFor(() => expect(nameCalls).toEqual([["fw", "書きかけ"]]));
  expect(newNameCalls).toEqual([]);
});

it("書いている間に、前に読んだ一覧にあった会話が「続ける」で開かれると、書きかけは残らず、その会話の名前は変わらない", async () => {
  sessions = [session({ id: "old", name: "元の名前" })];
  await openList();
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "書きかけ" } });
  sessions = [
    session({ id: "old", name: "元の名前", open: true, closed_at: null }),
  ];
  await reloadList();
  await waitFor(() =>
    expect(panel().queryByTestId("chat-session-placeholder")).toBeNull(),
  );
  expect(panel().queryByRole("textbox", { name: "会話の名前" })).toBeNull();
  expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
    "元の名前",
  );
  expect(newNameCalls).toEqual([]);
  expect(nameCalls).toEqual([]);
});

it("保存が 409 で断られたときは、一覧を読み直して同じ決まりで扱う（新しく現れた会話へ書きかけを移す。名前は変わらない）", async () => {
  await openList();
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "書きかけ" } });
  newNameError = new ApiError("conflict", "開いている会話があります", 409);
  sessions = [
    session({
      id: "fw",
      open: true,
      closed_at: null,
      first_message: "",
      last_message_at: null,
      transcript_available: false,
    }),
  ];
  fireEvent.click(within(placeholder()).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(newNameCalls).toEqual(["書きかけ"]));
  await waitFor(() => expect(nameInput()).toHaveValue("書きかけ"));
  expect(panel().queryByRole("alert")).toBeNull();
  expect(nameCalls).toEqual([]);
});

it("保存の応答より先に読み直しが終わっても、保存した名前の入力欄は残らない。保存中に書き足した文は残る", async () => {
  await openList();
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "保存する名前" } });
  let release: () => void = () => {};
  const held = new Promise<void>((r) => {
    release = r;
  });
  newNameHold = held;
  fireEvent.click(within(placeholder()).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(newNameCalls).toEqual(["保存する名前"]));
  await reloadList();
  await waitFor(() => expect(rows()).toHaveLength(1));
  await act(async () => {
    release();
  });
  await waitFor(() =>
    expect(panel().queryByRole("textbox", { name: "会話の名前" })).toBeNull(),
  );
  expect(rows()[0]?.querySelector(".chat-session-name")).toHaveTextContent(
    "保存する名前",
  );
});

it("書き始めた後の読み直しで一覧に増えた閉じた会話が「続ける」で開かれると、書きかけは残らず、その会話の名前は変わらない", async () => {
  await openList();
  startNamingNewSession();
  fireEvent.change(placeholderInput(), { target: { value: "書きかけ" } });
  sessions = [session({ id: "late", name: "後から増えた" })];
  await reloadList();
  await waitFor(() => expect(rows()).toHaveLength(1));
  sessions = [
    session({ id: "late", name: "後から増えた", open: true, closed_at: null }),
  ];
  await reloadList();
  await waitFor(() =>
    expect(panel().queryByTestId("chat-session-placeholder")).toBeNull(),
  );
  expect(panel().queryByRole("textbox", { name: "会話の名前" })).toBeNull();
  expect(nameCalls).toEqual([]);
});
