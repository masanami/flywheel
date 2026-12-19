import { act, screen } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ChatMessage, ChatWaitingRequest } from "../api/types.gen.ts";
import { nhBase, openAgents } from "../testing/agents.tsx";
import {
  FakeEventSource,
  type Recorded,
  emptyStatus,
} from "../testing/fakes.ts";
import { installNotification } from "../testing/notification.ts";

const hour = 3600000;
const stamp = "flywheel.lastChat.alpha";
const chat = "/api/v1/workspaces/alpha/chat";
const plan = (id: string, title = id) => ({
  id,
  title,
  status: "awaiting_plan_approval",
  status_label: "計画の承認",
});
const item = (id: string, agent = "alpha") => ({
  key: JSON.stringify([agent, "plan_approval", id]),
  kind_label: "計画の承認",
  challenge_id: id,
  challenge_title: id,
});
type Fleet =
  | { alpha?: object; beta?: object; unreadable?: readonly string[] }
  | "fail";
async function open(initial: Fleet = {}, extra: Record<string, unknown> = {}) {
  let fleet = initial;
  const agents = [{ name: "alpha" }, { name: "beta" }];
  const { requests } = await openAgents(agents, "#/all", {
    "/api/v1/needs-human": () => {
      if (fleet === "fail") return new Response("{}", { status: 500 });
      const { unreadable = [], alpha, beta } = fleet;
      return Response.json({
        unreadable_workspaces: unreadable,
        workspaces: agents
          .filter((a) => !unreadable.includes(a.name))
          .map(({ name }) => ({
            name,
            needs_human: { ...nhBase, ...(name === "alpha" ? alpha : beta) },
          })),
      });
    },
    [`POST ${chat}/waiting`]: null,
    "POST /api/v1/workspaces/beta/chat/waiting": null,
    ...extra,
  });
  const posts = (agent = "alpha"): ChatWaitingRequest[] =>
    requests
      .filter(
        (r) =>
          r.method === "POST" &&
          r.url === `/api/v1/workspaces/${agent}/chat/waiting`,
      )
      .map((r) => JSON.parse(r.body ?? ""));
  const read = async (next: Fleet) => {
    fleet = next;
    await act(async () => {
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      });
    });
  };
  return { posts, read };
}

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  localStorage.clear();
});

it("初回は相手とそれ以外の全件を送り、同じ鍵の並べ替えは送らず、減少を送る", async () => {
  localStorage.setItem(stamp, String(Date.now() - hour + 1));
  localStorage.setItem("flywheel.lastChat.beta", String(Date.now() - hour));
  const beta = { challenges: [plan("3")] };
  const { posts, read } = await open({
    alpha: { challenges: [plan("1"), plan("2")] },
    beta,
  });
  expect(posts()).toEqual([{ waiting: [item("1"), item("2")] }]);
  expect(posts("beta")).toEqual([{ waiting: [item("3", "beta")] }]);
  await read({ alpha: { challenges: [plan("2"), plan("1")] }, beta });
  expect(posts()).toHaveLength(1);
  await read({ alpha: { challenges: [plan("2")] }, beta });
  expect(posts().slice(1)).toEqual([{ waiting: [item("2")] }]);
  expect(posts("beta")).toHaveLength(1);
});

it.each(["default", "denied"] as const)(
  "通知許可が %s でも空の初回と両者の増加を各1回送る",
  async (permission) => {
    installNotification(permission);
    const { posts, read } = await open();
    await read({
      alpha: { challenges: [plan("1")] },
      beta: { challenges: [plan("2")] },
    });
    expect(posts()).toEqual([{ waiting: [] }, { waiting: [item("1")] }]);
    expect(posts("beta")).toEqual([
      { waiting: [] },
      { waiting: [item("2", "beta")] },
    ]);
  },
);

it("承認不可・循環だけ・確認用通知だけ・SV確認中を除き、題名と種類だけを500文字にする", async () => {
  const long = "🍣".repeat(500);
  const id = `${long}1`;
  const { posts, read } = await open(
    {},
    {
      "/api/v1/workspaces/alpha/status": {
        ...emptyStatus,
        supervisor_checking: { count: 1, challenges: [plan("SV")] },
      },
    },
  );
  await read({
    alpha: {
      challenges: [plan(id, `${long}末`)],
      operations: [
        { id: "no", approvable: false, kind: "release" },
        { id: "yes", approvable: true, kind: `${long}末`, challenge_id: id },
      ],
      discrepancies: [
        { challenge_id: "cycle", cycle_only: true },
        { challenge_id: "notice", notification_only: true },
      ],
    },
  });
  expect(posts().slice(1)).toEqual([
    {
      waiting: [
        { ...item(id), challenge_title: long },
        {
          key: JSON.stringify(["alpha", "operation", "yes"]),
          challenge_id: id,
          challenge_title: long,
          kind_label: long,
        },
      ],
    },
  ]);
});

it("横断失敗・読めない回を空とせず、初めて読めた空を送る", async () => {
  const { posts, read } = await open("fail");
  await read({ unreadable: ["alpha"] });
  expect(posts()).toEqual([]);
  await read({});
  await read("fail");
  await read({ unreadable: ["alpha"] });
  await read({});
  expect(posts()).toEqual([{ waiting: [] }]);
});

it("1時間後の初回は印付きの全件にまとめる", async () => {
  localStorage.setItem(stamp, String(Date.now() - hour));
  const { posts } = await open({ alpha: { challenges: [plan("1")] } });
  expect(posts()).toEqual([{ returned: true, waiting: [item("1")] }]);
});
it.each(["fail", { unreadable: ["alpha"] }] as const)(
  "戻った初回に読めなければ印付きのnullを送る %j",
  async (initial) => {
    localStorage.setItem(stamp, String(Date.now() - hour));
    const { posts, read } = await open(initial);
    expect(posts()).toEqual([{ returned: true, waiting: null }]);
    await read({});
    expect(posts()[1]).toEqual({ waiting: [] });
  },
);

const advance = async (ms: number) => {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
};
it.each([false, true])(
  "409後は返事と追加の指示がなくなるまで待ち最新の集まりを再送する（印 %s）",
  async (returned) => {
    if (returned) localStorage.setItem(stamp, String(Date.now() - hour));
    let state = "replying";
    let additions: object[] = [];
    let calls = 0;
    const { posts, read } = await open(
      {},
      {
        [chat]: () =>
          Response.json({ messages: [], state, additions, cost_usd: 0 }),
        [`POST ${chat}/waiting`]: () =>
          Response.json(null, { status: ++calls === 1 ? 409 : 200 }),
      },
    );
    await advance(5000);
    expect(posts()).toHaveLength(1);
    state = "idle";
    additions = [{ state: "sent", id: 1, body: "追加" }];
    await read({ alpha: { challenges: [plan("2")] } });
    await advance(5000);
    expect(posts()).toHaveLength(1);
    additions = [];
    await advance(5000);
    expect(posts().slice(1)).toEqual([
      { ...(returned ? { returned: true } : {}), waiting: [item("2")] },
    ]);
  },
);

it("待ちが増えると入力なしで欄にflywheelの発言が1つ増える", async () => {
  const messages: ChatMessage[] = [];
  const { read } = await open(
    {},
    {
      [chat]: () =>
        Response.json({ messages, additions: [], state: "idle", cost_usd: 0 }),
      [`POST ${chat}/waiting`]: (r: Recorded) => {
        const req: ChatWaitingRequest = JSON.parse(r.body ?? "");
        const entry = req.waiting?.[0];
        if (!entry) return Response.json(null);
        const m: ChatMessage = {
          id: 1,
          role: "flywheel",
          body: `あなた待ち: ${entry.kind_label}`,
          created_at: new Date().toISOString(),
          state: "done",
          cost_usd: 0,
          delivery: "",
          kind: "",
          activity: [],
          prompts: [],
          viewing: null,
        };
        messages.push(m);
        return Response.json(m);
      },
    },
  );
  expect(screen.queryAllByTestId("chat-message-flywheel")).toHaveLength(0);
  await read({ alpha: { challenges: [plan("1")] } });
  expect(screen.getByTestId("chat-message-flywheel")).toHaveTextContent(
    "計画の承認",
  );
});

async function select(name: string) {
  await act(async () => {
    window.location.hash = `#/a/${name}/waiting`;
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
}
it("相手から外れた時刻で切り替えを判定し、記録なし・1時間未満では印を付けない", async () => {
  const { posts } = await open();
  await select("beta");
  expect(localStorage.getItem(stamp)).toBe(String(Date.now()));
  expect(posts("beta")).toEqual([{ waiting: [] }]);
  vi.setSystemTime(Date.now() + hour - 1);
  await select("alpha");
  expect(posts()).toEqual([{ waiting: [] }]);
  await select("beta");
  vi.setSystemTime(Date.now() + hour);
  await select("alpha");
  expect(posts().slice(1)).toEqual([{ returned: true, waiting: [] }]);
});

it("同じ相手を見続けても保存せず、pagehideでおかえりと別に保存する", async () => {
  await open();
  await advance(hour + 1);
  expect(localStorage.getItem(stamp)).toBeNull();
  const key = "flywheel.lastOpened.alpha";
  const greeting = "保存済み";
  localStorage.setItem(key, greeting);
  window.dispatchEvent(new Event("pagehide"));
  expect(localStorage.getItem(stamp)).toBe(String(Date.now()));
  expect(localStorage.getItem(key)).toBe(greeting);
});

it.each([hour - 1, hour])(
  "隠れた時刻を保存し、再表示までの経過 %i ms で戻りを判定する",
  async (elapsed) => {
    const { posts } = await open();
    const visibility = vi.spyOn(document, "visibilityState", "get");
    visibility.mockReturnValue("hidden");
    document.dispatchEvent(new Event("visibilitychange"));
    expect(localStorage.getItem(stamp)).toBe(String(Date.now()));
    vi.setSystemTime(Date.now() + elapsed);
    visibility.mockReturnValue("visible");
    await act(async () => {
      document.dispatchEvent(new Event("visibilitychange"));
    });
    expect(posts().slice(1)).toEqual(
      elapsed === hour ? [{ returned: true, waiting: [] }] : [],
    );
  },
);
