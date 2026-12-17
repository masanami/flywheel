import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../App.tsx";
import {
  FakeEventSource,
  emptyStatus,
  installFakes,
} from "../testing/fakes.ts";

// 画面の枠組み（左の列・上の帯・ハッシュでの行き先）の受入基準を、1 つずつ直接確かめる。Issue #803。

interface Agent {
  name: string;
  state?: string;
  error?: string | null;
  cycle?: string;
  needsHuman?: Record<string, unknown>;
}

const nhBase = {
  budget_exhausted: [],
  halted_cycles: [],
  stuck: [],
  challenges: [],
  discrepancies: [],
  operations: [],
  slots: [],
  triage: [],
};

function bodiesOf(agents: Agent[]): Record<string, unknown> {
  const b: Record<string, unknown> = {
    "/api/v1/workspaces": {
      workspaces: agents.map((a) => ({
        error: a.error ?? null,
        name: a.name,
        path: `/w/${a.name}`,
        state: a.state ?? "ok",
      })),
    },
    "/api/v1/needs-human": {
      unreadable_workspaces: [],
      workspaces: agents
        .filter((a) => (a.state ?? "ok") === "ok")
        .map((a) => ({
          name: a.name,
          needs_human: { ...nhBase, ...(a.needsHuman ?? {}) },
        })),
    },
    "/api/v1/questions": { questions: [], unreadable_workspaces: [] },
  };
  for (const a of agents) {
    if ((a.state ?? "ok") !== "ok") continue;
    const p = `/api/v1/workspaces/${a.name}`;
    b[`${p}/status`] = emptyStatus;
    b[`${p}/challenges`] = { challenges: [] };
    b[`${p}/cycle`] = {
      last_ended_at: null,
      last_result: null,
      last_started_at: null,
      state: a.cycle ?? "idle",
      // 側ごとの値: 計画の側は走っていない形、実行の側はトップと同じ状態。
      sides: ["plan", "exec"].map((side) => ({
        last_end_reason: null,
        last_ended_at: null,
        last_result: null,
        last_spent_usd: 0,
        last_started_at: null,
        running: null,
        side,
        state: side === "exec" ? (a.cycle ?? "idle") : "idle",
      })),
    };
  }
  return b;
}

async function open(agents: Agent[], hash = "") {
  window.location.hash = hash;
  installFakes(bodiesOf(agents));
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
}

const rail = () => screen.getByRole("navigation", { name: "エージェント" });
const topBar = () => document.querySelector(".top-bar") as HTMLElement;
const topNav = () => screen.getByRole("navigation", { name: "画面" });

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("AC-77 #803: エージェントが 1 つも無いとき「エージェントがありません。」が出る", async () => {
  await open([]);
  expect(
    await screen.findByText("エージェントがありません。"),
  ).toBeInTheDocument();
});

it("AC-78 #803: 3 つのエージェントの名前が、一覧の API の順に左の列へ出る", async () => {
  await open([{ name: "zeta" }, { name: "alpha" }, { name: "mid" }]);
  await within(rail()).findByText("zeta");
  const names = within(rail())
    .getAllByRole("link")
    .filter((a) => a.classList.contains("agent-item"))
    .map((a) => a.querySelector(".agent-name")?.textContent);
  expect(names).toEqual(["すべて", "zeta", "alpha", "mid"]);
});

it("AC-79 #803: 名前が tom のエージェントの頭文字は「T」と出る", async () => {
  await open([{ name: "tom" }]);
  const link = await within(rail()).findByRole("link", { name: /tom/ });
  expect(link.querySelector(".agent-initial")?.textContent).toBe("T");
});

const planAndAnswer = {
  challenges: [
    { id: "C-1", status: "awaiting_plan_approval" },
    { id: "C-2", status: "awaiting_human" },
  ],
};

it("AC-80 #803: あなたを待っているものが 2 件のエージェントには数字の 2 が出る", async () => {
  await open([
    {
      name: "alpha",
      needsHuman: {
        challenges: [
          { id: "C-1", status: "awaiting_plan_approval" },
          { id: "C-2", status: "awaiting_completion_approval" },
        ],
      },
    },
  ]);
  const link = await within(rail()).findByRole("link", { name: /alpha/ });
  await waitFor(() =>
    expect(within(link).getByTestId("waiting-count")).toHaveTextContent("2"),
  );
});

// #1734: 左の列の待ちの件数は人の番の橙で塗る（黄の塗りつぶしをやめる）。左の列は配色によらず暗いので、
// 暗い配色の人の番の色を使う。
it("左の列の待ちの件数の塗りは、暗い配色の人の番の色", () => {
  const css = readFileSync(join(import.meta.dirname, "../styles.css"), "utf8");
  const value = (name: string, from = 0) =>
    css.slice(from).match(new RegExp(`${name}:\\s*([^;]+);`))?.[1];
  const dark = css.indexOf("@media (prefers-color-scheme: dark)");
  expect(dark).toBeGreaterThan(0);
  expect(value("--rail-count-bg")).toBe(value("--st-human", dark));
  expect(value("--rail-count-bg")).not.toBe(
    value("--board-needs-human-border"),
  );
});

// #1759: 試作 v8 に寄せる。「その他」は左の列の最下部、上の帯の「あなた待ち」に橙の件数の丸。
const shellCss = () =>
  readFileSync(join(import.meta.dirname, "../screens/shell/shell.css"), "utf8");
const ruleOf = (css: string, selector: string) => {
  const at = css.indexOf(`${selector} {`);
  return at < 0 ? "" : css.slice(at, css.indexOf("}", at));
};

it("#1759: 「その他」は左の列のエージェントの並びの後ろ、最下部の区切りの中に出る", async () => {
  await open([{ name: "alpha" }, { name: "beta" }]);
  const other = await within(rail()).findByRole("link", { name: "その他" });
  const more = other.closest(".rail-more");
  expect(more).not.toBeNull();
  expect(more?.parentElement).toBe(rail());
  expect(rail().lastElementChild).toBe(more);
  expect(other.querySelector(".agent-initial")).not.toBeNull();
  expect(ruleOf(shellCss(), ".agent-rail")).toMatch(/flex-direction: column/);
  expect(ruleOf(shellCss(), ".rail-more")).toMatch(/margin-top: auto/);
});

it("#1759: 上の帯の「あなた待ち」に、左の列と同じ件数が橙の丸で出る。0 件なら出ない", async () => {
  await open(
    [{ name: "alpha", needsHuman: planAndAnswer }, { name: "beta" }],
    "#/a/alpha/work",
  );
  const link = within(topNav()).getByRole("link", { name: "あなた待ち" });
  await waitFor(() =>
    expect(within(link).getByTestId("top-waiting-count")).toHaveTextContent(
      "2",
    ),
  );
  const railLink = within(rail()).getByRole("link", { name: /alpha/ });
  expect(within(railLink).getByTestId("waiting-count")).toHaveTextContent("2");
  expect(ruleOf(shellCss(), ".top-count")).toMatch(
    /background: var\(--st-human\)/,
  );
  window.location.hash = "#/a/beta/work";
  await waitFor(() =>
    expect(within(topNav()).queryByTestId("top-waiting-count")).toBeNull(),
  );
});

it("AC-81 #803: 0 件のエージェントには数字が出ない", async () => {
  await open([{ name: "alpha" }, { name: "beta", needsHuman: planAndAnswer }]);
  await waitFor(() =>
    expect(screen.getAllByTestId("waiting-count")).toHaveLength(1),
  );
  const link = within(rail()).getByRole("link", { name: /alpha/ });
  expect(within(link).queryByTestId("waiting-count")).toBeNull();
});

it("AC-82 #803: 承認待ち 1・未回答の問い 1・不可逆操作の承認 1 のとき件数は 3", async () => {
  await open([
    {
      name: "alpha",
      needsHuman: {
        ...planAndAnswer,
        operations: [{ challenge_id: "C-3", id: "OP-1", approvable: true }],
      },
    },
  ]);
  const link = await within(rail()).findByRole("link", { name: /alpha/ });
  await waitFor(() =>
    expect(within(link).getByTestId("waiting-count")).toHaveTextContent("3"),
  );
});

it("AC-83 #803: 同じ課題に食い違いの要素が 2 つあっても 1 件と数える", async () => {
  await open([
    {
      name: "alpha",
      needsHuman: {
        discrepancies: [
          { challenge_id: "C-1", kinds: ["upstream_closed"] },
          { challenge_id: "C-1", kinds: ["out_of_policy"] },
        ],
      },
    },
  ]);
  const link = await within(rail()).findByRole("link", { name: /alpha/ });
  await waitFor(() =>
    expect(within(link).getByTestId("waiting-count")).toHaveTextContent("1"),
  );
});

it("AC-84 #803: エージェントが 2 つ以上のとき、一番上に「すべて」が出る", async () => {
  await open([{ name: "alpha" }, { name: "beta" }]);
  await within(rail()).findByText("alpha");
  expect(within(rail()).getAllByRole("link")[0]).toHaveTextContent("すべて");
});

it("AC-85 #803: エージェントが 1 つだけのとき「すべて」は出ない", async () => {
  await open([{ name: "alpha" }]);
  await within(rail()).findByText("alpha");
  expect(within(rail()).queryByText("すべて")).toBeNull();
});

it("AC-86 #803: 選んでいるエージェントの要素に aria-current が付く", async () => {
  await open([{ name: "alpha" }, { name: "beta" }], "#/a/beta/work");
  const beta = await within(rail()).findByRole("link", { name: /beta/ });
  expect(beta).toHaveAttribute("aria-current", "page");
  expect(
    within(rail()).getByRole("link", { name: /alpha/ }),
  ).not.toHaveAttribute("aria-current");
});

const unreadable: Agent = {
  name: "gamma",
  state: "store_not_found",
  error: "ストアが見つかりません",
};

it("AC-87 #803: state が ok でないエージェントは、読めない印つきで左の列に出る", async () => {
  await open([{ name: "alpha" }, unreadable]);
  const g = await within(rail()).findByRole("link", { name: /gamma/ });
  expect(g).toHaveAttribute("data-unreadable", "true");
  expect(within(g).getByText("（読めません）")).toBeInTheDocument();
});

it("AC-88 #803: 読めないエージェントを選ぶと、本文に error の文が出る", async () => {
  await open([{ name: "alpha" }, unreadable]);
  fireEvent.click(await within(rail()).findByRole("link", { name: /gamma/ }));
  expect(await screen.findByTestId("agent-error")).toHaveTextContent(
    "ストアが見つかりません",
  );
});

it("AC-89 #803: 上の帯に 5 つの項目がこの順に出る（#1827 でフローを足した）", async () => {
  await open([{ name: "alpha" }]);
  await within(topNav()).findByText("仕事の状態");
  expect(
    within(topNav())
      .getAllByRole("link")
      .map((a) => a.textContent),
  ).toEqual([
    "あなた待ち",
    "仕事の状態",
    "目標と優先度",
    "フロー",
    "設定",
    "任せた判断",
  ]);
});

it("AC-90 #803 #1547: 上の帯にエージェントの名前は出ない（名前は左の列で選ぶ）", async () => {
  await open([{ name: "alpha" }, { name: "beta" }], "#/a/beta/waiting");
  await within(topNav()).findByText("あなた待ち");
  expect(screen.queryByRole("heading", { level: 1 })).toBeNull();
  expect(within(topBar()).queryByText("beta")).toBeNull();
});

it.each([
  ["AC-94", "running", "実行中"],
  ["AC-95", "idle", "走っていない"],
  ["AC-96", "stale", "止まっているかもしれない"],
])(
  "%s #803 S4e-2: 実行の側の state が %s のとき、「その他」の実行の側の行に「%s」が出る（上の帯には出ない）",
  async (_ac, state, text) => {
    await open([{ name: "alpha", cycle: state }], "#/a/alpha/other");
    const exec = await screen.findByTestId("cycle-side-exec");
    await waitFor(() =>
      expect(within(exec).getByTestId("cycle-side-state")).toHaveTextContent(
        text,
      ),
    );
    expect(within(topBar()).queryByTestId("cycle-side-state")).toBeNull();
  },
);

it("AC-97 #803: 接続が切れているとき「切断中」が出る（つながると消える）", async () => {
  await open([{ name: "alpha" }]);
  await waitFor(() => expect(screen.queryByText("切断中")).toBeNull());
  act(() => FakeEventSource.latest.fail());
  expect(await screen.findByText("切断中")).toBeInTheDocument();
});

it("AC-98 #803: 「すべて」を選んでいるとき、上の帯に 4 つの項目は出ない", async () => {
  await open([{ name: "alpha" }, { name: "beta" }], "#/all");
  await screen.findByRole("heading", { name: "すべてのエージェント" });
  expect(screen.queryByRole("navigation", { name: "画面" })).toBeNull();
});

it("#1547: 上の帯にサイクルの状態は出ない", async () => {
  await open([{ name: "alpha", cycle: "running" }]);
  await within(topNav()).findByText("あなた待ち");
  expect(within(topBar()).queryByTestId("cycle-side-state")).toBeNull();
});

it("AC-99 #803: 「すべて」を選んでいるとき、上の帯にサイクルの状態は出ない", async () => {
  await open([{ name: "alpha" }, { name: "beta" }], "#/all");
  await screen.findByRole("heading", { name: "すべてのエージェント" });
  expect(screen.queryByTestId("cycle-side-state")).toBeNull();
});

it("AC-100 #803 #1547: ハッシュが無いとき、先頭のエージェントの「あなた待ち」が出る", async () => {
  await open([{ name: "alpha" }, { name: "beta" }]);
  expect(
    await screen.findByRole("heading", { name: /^あなた待ち/ }),
  ).toBeInTheDocument();
  expect(
    within(topNav()).getByRole("link", { name: "あなた待ち" }),
  ).toHaveAttribute("aria-current", "page");
  expect(within(rail()).getByRole("link", { name: /alpha/ })).toHaveAttribute(
    "aria-current",
    "page",
  );
});

it("AC-101 #803 #1547: ハッシュが #/a/<名前>/work のとき「仕事の状態」が出る", async () => {
  await open([{ name: "alpha" }], "#/a/alpha/work");
  expect(
    await screen.findByRole("heading", { name: "仕事の状態" }),
  ).toBeInTheDocument();
  expect(
    within(topNav()).getByRole("link", { name: "仕事の状態" }),
  ).toHaveAttribute("aria-current", "page");
});

it.each([
  ["now", "waiting", /^あなた待ち/],
  ["challenges", "work", /^仕事の状態$/],
  ["cycle", "other", /^その他・手動の操作$/],
  ["followups", "other", /^その他・手動の操作$/],
])("#1582: 古い URL（%s）は %s へ移る", async (path, to, title) => {
  await open([{ name: "alpha" }], `#/a/alpha/${path}`);
  expect(
    await screen.findByRole("heading", { level: 2, name: title }),
  ).toBeInTheDocument();
  expect(window.location.hash).toBe(`#/a/alpha/${to}`);
});

it("#1547: 目標と優先度・設定は、右の対話の欄で伝える旨の空の画面を出す", async () => {
  await open([{ name: "alpha" }], "#/a/alpha/goals");
  expect(
    await screen.findByRole("heading", { name: "目標と優先度" }),
  ).toBeInTheDocument();
  expect(
    // #1768: 案内は画面の末尾の注記にまとめた
    screen.getByText(/当面は、右の対話の欄で伝えて変えてもかまいません。/),
  ).toBeInTheDocument();
  window.location.hash = "#/a/alpha/settings";
  expect(
    await screen.findByRole("heading", { name: "設定" }),
  ).toBeInTheDocument();
});

it("#1547: 左の列の「その他」は「その他」の画面を開く", async () => {
  await open([{ name: "alpha" }]);
  fireEvent.click(await within(rail()).findByRole("link", { name: "その他" }));
  await waitFor(() => expect(window.location.hash).toBe("#/a/alpha/other"));
  const main = await screen.findByRole("heading", { name: /その他/ });
  const section = main.closest("section") as HTMLElement;
  expect(
    within(section)
      .getAllByRole("link")
      .map((a) => a.getAttribute("href")),
  ).toEqual(["#/all"]);
});

it("#1547: 対話の欄は上の帯の下ではなく、本文の列と並んで置く", async () => {
  await open([{ name: "alpha" }]);
  await within(topNav()).findByText("あなた待ち");
  const bar = topBar();
  const chat = document.querySelector(".chat-panel") as HTMLElement;
  expect(chat).not.toBeNull();
  expect(bar.parentElement?.contains(chat)).toBe(false);
  expect(chat.parentElement).toBe(document.querySelector(".shell"));
});

it("AC-102 #803 #1547: 左の列のエージェントを押すと、ハッシュが #/a/<名前>/waiting になる", async () => {
  await open([{ name: "alpha" }, { name: "beta" }], "#/a/alpha/work");
  fireEvent.click(await within(rail()).findByRole("link", { name: /beta/ }));
  await waitFor(() => expect(window.location.hash).toBe("#/a/beta/waiting"));
  expect(
    await screen.findByRole("heading", { name: /^あなた待ち/ }),
  ).toBeInTheDocument();
});

it("AC-103 #803 #1547: 上の帯の「仕事の状態」を押すと、ハッシュが #/a/<名前>/work になる", async () => {
  await open([{ name: "alpha" }]);
  fireEvent.click(
    await within(topNav()).findByRole("link", { name: "仕事の状態" }),
  );
  await waitFor(() => expect(window.location.hash).toBe("#/a/alpha/work"));
});

it("AC-106 #803: 無いエージェントを指す URL は「見つかりません」と「あなた待ち」へのリンクが出る", async () => {
  await open([{ name: "alpha" }], "#/a/nobody/waiting");
  expect(await screen.findByText("見つかりません。")).toBeInTheDocument();
  expect(
    screen.getByRole("link", { name: "「あなた待ち」へ" }),
  ).toHaveAttribute("href", "#/a/alpha/waiting");
});

it("AC-109 #803: 一覧の応答が返るまで「見つかりません」は出ず「読み込んでいます」が出る", async () => {
  window.location.hash = "#/a/nobody/waiting";
  installFakes({
    ...bodiesOf([{ name: "alpha" }]),
    "/api/v1/workspaces": () =>
      new Response(JSON.stringify({ workspaces: [] }), { status: 200 }),
  });
  render(<App />);
  // EventSource を開く前（一覧を読む前）
  expect(screen.getByText("読み込んでいます")).toBeInTheDocument();
  expect(screen.queryByText("見つかりません。")).toBeNull();
});

it("AC-117 #803: 左の列に、エージェントを足す口は無い", async () => {
  await open([{ name: "alpha" }, { name: "beta" }]);
  await within(rail()).findByText("alpha");
  expect(within(rail()).queryByRole("button")).toBeNull();
  expect(within(rail()).queryByText(/追加|足す|新規/)).toBeNull();
});

it("AC-416 #803: 画面に「グラフ」と「ボード」を切り替える口は無い", async () => {
  await open([{ name: "alpha" }, { name: "beta" }]);
  await within(rail()).findByText("alpha");
  expect(screen.queryByRole("button", { name: /グラフ|ボード/ })).toBeNull();
  expect(screen.queryByRole("link", { name: /グラフ|ボード/ })).toBeNull();
});

it("#803: 課題の詳細は、モーダルではなく通常の本文として出す（課題の詳細の API が not_found なら見つかりません）", async () => {
  window.location.hash = "#/a/alpha/challenges/C-9";
  installFakes({
    ...bodiesOf([{ name: "alpha" }]),
    "/api/v1/workspaces/alpha/challenges": { challenges: [] },
    "/api/v1/workspaces/alpha/challenges/C-9": () =>
      new Response(
        JSON.stringify({ error: { code: "not_found", message: "無い" } }),
        { status: 404 },
      ),
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  expect(await screen.findByText("見つかりません。")).toBeInTheDocument();
  expect(document.querySelector("dialog")).toBeNull();
});
