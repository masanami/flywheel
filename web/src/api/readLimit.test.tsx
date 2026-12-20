import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useLive } from "../live/useLive.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { FakeEventSource, fixtures } from "../testing/fakes.ts";
import { api, markInitial, resetReadLimiter } from "./client.ts";

// 画面がサーバへ同時に出す読み取りの数と、要らなくなった読み取りの中止
// （docs/features/screen-refresh.md「ブラウザの同時の接続の数」「5. 要らなくなった読み取りをやめる」）。
// 応答は試験が 1 つずつ返す。実時間では待たない。

interface Pending {
  url: string;
  method: string;
  signal: AbortSignal | undefined;
  aborted: boolean;
  resolve: (r: Response) => void;
}

let pending: Pending[] = [];
let started: string[] = [];

const isChat = (url: string) => url.endsWith("/chat");
// 会話の読み取りを除く GET の、いま止まっている数。
const counted = () =>
  pending.filter((p) => p.method === "GET" && !isChat(p.url));
const urls = (list: Pending[]) => list.map((p) => p.url);

beforeEach(() => {
  pending = [];
  started = [];
  FakeEventSource.instances = [];
  window.location.hash = "#/a/alpha/waiting";
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.stubGlobal(
    "fetch",
    vi.fn((input: string, init?: RequestInit) => {
      const method = (init?.method ?? "GET").toUpperCase();
      return new Promise<Response>((resolve, reject) => {
        const p: Pending = {
          url: String(input),
          method,
          signal: init?.signal ?? undefined,
          aborted: false,
          resolve,
        };
        init?.signal?.addEventListener("abort", () => {
          p.aborted = true;
          pending = pending.filter((x) => x !== p);
          reject(new DOMException("aborted", "AbortError"));
        });
        pending.push(p);
        started.push(`${method} ${p.url}`);
      });
    }),
  );
});
afterEach(() => {
  vi.unstubAllGlobals();
});

const flush = () => act(async () => {});
const reply = (p: Pending, body: unknown = {}, status = 200) =>
  act(async () => {
    pending = pending.filter((x) => x !== p);
    p.resolve(new Response(JSON.stringify(body), { status }));
  });
const noop = () => {};
// 結果を使わずに読み取りを出す。失敗は握る（試験が見るのは要求の出方）。
const fire = (p: Promise<unknown>) => {
  p.catch(noop);
  return p;
};
const readsOf = (...names: string[]) => names.map((n) => fire(api.tree(n)));
const treeUrl = (n: string) => `/api/v1/workspaces/${n}/tree`;
const find = (url: string) => {
  const p = pending.find((x) => x.url === url);
  if (!p) throw new Error(`止まっている要求が無い: ${url}`);
  return p;
};

describe("同時の数（api/client.ts）", () => {
  it("会話を除く GET は同時に 3 本までで、超えた分は来た順に出る", async () => {
    readsOf("a", "b", "c", "d", "e");
    await flush();
    expect(urls(counted())).toEqual([treeUrl("a"), treeUrl("b"), treeUrl("c")]);
    await reply(find(treeUrl("b")));
    expect(urls(counted())).toEqual([treeUrl("a"), treeUrl("c"), treeUrl("d")]);
    await reply(find(treeUrl("a")));
    expect(urls(counted())).toEqual([treeUrl("c"), treeUrl("d"), treeUrl("e")]);
  });

  it("3 本とも埋まっていても、会話の読み取りと書き込みの要求は待たずに出る", async () => {
    readsOf("a", "b", "c", "d");
    await flush();
    expect(counted()).toHaveLength(3);
    fire(api.chat("a"));
    fire(api.chatNew("a"));
    fire(api.answerHold("a", "C-1", "H-1", {} as never));
    await flush();
    expect(started).toContain("GET /api/v1/workspaces/a/chat");
    expect(started).toContain("POST /api/v1/workspaces/a/chat/new");
    expect(started).toContain(
      "POST /api/v1/workspaces/a/challenges/C-1/holds/H-1/answer",
    );
    // 待っている 4 本目はまだ出ていない。
    expect(started).not.toContain(`GET ${treeUrl("d")}`);
  });

  it("最初の読み込みは、待っている普通の読み取りより先に出る。走っている読み取りは追い出さない", async () => {
    readsOf("a", "b", "c");
    await flush();
    fire(api.tree("later"));
    const c = new AbortController();
    markInitial(c.signal);
    fire(api.tree("first", c.signal));
    const c2 = new AbortController();
    markInitial(c2.signal);
    fire(api.tree("first2", c2.signal));
    await flush();
    expect(urls(counted())).toEqual([treeUrl("a"), treeUrl("b"), treeUrl("c")]);
    await reply(find(treeUrl("a")));
    expect(urls(counted())).toContain(treeUrl("first"));
    expect(urls(counted())).not.toContain(treeUrl("later"));
    await reply(find(treeUrl("b")));
    // 最初の読み込みどうしは来た順。
    expect(urls(counted())).toContain(treeUrl("first2"));
    expect(urls(counted())).not.toContain(treeUrl("later"));
    await reply(find(treeUrl("c")));
    expect(urls(counted())).toContain(treeUrl("later"));
  });

  it("待っている間に中止した要求は出ない。中止は AbortError で終わる", async () => {
    readsOf("a", "b", "c");
    const c = new AbortController();
    const waiting = api.tree("w", c.signal);
    const result = waiting.then(
      () => "ok",
      (e: unknown) => (e as Error).name,
    );
    await flush();
    c.abort();
    expect(await result).toBe("AbortError");
    await reply(find(treeUrl("a")));
    expect(started).not.toContain(`GET ${treeUrl("w")}`);
  });

  it("走っている要求を中止すると枠が空き、待っていた要求が出る", async () => {
    const c = new AbortController();
    const running = fire(api.tree("a", c.signal));
    readsOf("b", "c", "d");
    await flush();
    expect(urls(counted())).toEqual([treeUrl("a"), treeUrl("b"), treeUrl("c")]);
    c.abort();
    await running.catch(noop);
    await flush();
    expect(urls(counted())).toEqual([treeUrl("b"), treeUrl("c"), treeUrl("d")]);
  });

  it("失敗（500）で終わった要求も枠を空ける", async () => {
    readsOf("a", "b", "c", "d");
    await flush();
    await reply(
      find(treeUrl("a")),
      { error: { code: "x", message: "m" } },
      500,
    );
    await flush();
    expect(urls(counted())).toContain(treeUrl("d"));
  });
});

// 4 つのエージェントを置いた useLive。
function fourAgents() {
  const ws = (name: string) => ({
    error: null,
    name,
    path: `/w/${name}`,
    state: "ok",
  });
  const names = ["alpha", "beta", "gamma", "delta"];
  const bodies = fixtures();
  bodies["/api/v1/workspaces"] = { workspaces: names.map(ws) };
  for (const n of names) {
    bodies[`/api/v1/workspaces/${n}/status`] =
      bodies["/api/v1/workspaces/alpha/status"];
    bodies[`/api/v1/workspaces/${n}/challenges`] = { challenges: [] };
    bodies[`/api/v1/workspaces/${n}/cycle`] =
      bodies["/api/v1/workspaces/beta/cycle"];
  }
  return { names, bodies };
}

describe("同時の数（エージェントを 4 つ置いた画面）", () => {
  it("会話を除く GET は合わせて 3 本を超えず、1 つのエージェントの状態は 1 本を超えない。会話と書き込みは出る", async () => {
    const { names, bodies } = fourAgents();
    renderHook(() => useLive());
    await act(async () => FakeEventSource.latest.open());
    // 一覧が返ると、4 つのエージェントの状態が出始める。合図も重ねる。
    await reply(find("/api/v1/workspaces"), bodies["/api/v1/workspaces"]);
    for (const n of names)
      await act(async () =>
        FakeEventSource.latest.send({
          type: "workspace_changed",
          workspace: n,
        }),
      );
    let maxAll = 0;
    let maxPerAgent = 0;
    let checkedFree = false;
    for (let i = 0; i < 200 && pending.length > 0; i++) {
      maxAll = Math.max(maxAll, counted().length);
      for (const n of names)
        maxPerAgent = Math.max(
          maxPerAgent,
          counted().filter((p) => p.url.startsWith(`/api/v1/workspaces/${n}/`))
            .length,
        );
      if (!checkedFree && counted().length === 3) {
        checkedFree = true;
        const before = started.length;
        fire(api.chat("alpha"));
        fire(api.chatSend("alpha", { text: "hi" } as never));
        await flush();
        expect(started.slice(before)).toEqual([
          "GET /api/v1/workspaces/alpha/chat",
          "POST /api/v1/workspaces/alpha/chat/messages",
        ]);
        for (const p of pending.filter(
          (x) => isChat(x.url) || x.method === "POST",
        ))
          await reply(p);
      }
      const next = counted()[0];
      if (!next) break;
      await reply(next, bodies[next.url] ?? {});
    }
    expect(checkedFree).toBe(true);
    expect(maxAll).toBeLessThanOrEqual(3);
    expect(maxAll).toBeGreaterThan(0);
    expect(maxPerAgent).toBe(1);
    // 4 つのエージェントすべての状態が読まれた。
    for (const n of names)
      expect(started).toContain(`GET /api/v1/workspaces/${n}/status`);
  });
});

// 画面ごとの読み込み 2 つ（x は合図で読み直すだけ。y は課題・エージェントを移る）。
function screens() {
  return renderHook(
    (p: { id: string; agent: string; rev: number }) => {
      const x = useScreenData({ revision: { alpha: p.rev } }, "alpha", (s) =>
        api.tree("x", s),
      );
      const y = useScreenData(
        { revision: { [p.agent]: p.rev } },
        p.agent,
        (s) => api.challenge(p.agent, p.id, s),
        [p.id],
      );
      return { x: x.result, y: y.result };
    },
    { initialProps: { id: "C-1", agent: "alpha", rev: 0 } },
  );
}
const chUrl = (agent: string, id: string) =>
  `/api/v1/workspaces/${agent}/challenges/${id}`;

describe("画面を移ったときの中止（画面ごとの読み込み）", () => {
  it.each([
    ["別の課題", { id: "C-2", agent: "alpha" }],
    ["別のエージェント", { id: "C-1", agent: "beta" }],
  ] as const)(
    "%sへ移ると、前の要求は中止され、失敗は出ない",
    async (_n, next) => {
      const h = screens();
      await flush();
      const first = find(chUrl("alpha", "C-1"));
      expect(first.aborted).toBe(false);
      h.rerender({ ...next, rev: 0 });
      await flush();
      expect(first.aborted).toBe(true);
      expect(h.result.current.y.state).toBe("loading");
      // 新しい対象は出て、答えると中身が出る。
      const p = find(chUrl(next.agent, next.id));
      await reply(p, { id: next.id });
      expect(h.result.current.y).toEqual({
        state: "ready",
        data: { id: next.id },
      });
    },
  );

  it("画面（部品）が外れると、走っている要求は中止され、失敗は出ない", async () => {
    const h = screens();
    await flush();
    const p = find(chUrl("alpha", "C-1"));
    h.unmount();
    await flush();
    expect(p.aborted).toBe(true);
  });

  it("対象が同じままの合図では中止しない", async () => {
    const h = screens();
    await flush();
    const p = find(chUrl("alpha", "C-1"));
    h.rerender({ id: "C-1", agent: "alpha", rev: 1 });
    await flush();
    expect(p.aborted).toBe(false);
    expect(h.result.current.y.state).toBe("loading");
  });

  it("画面を移っても、エージェントごとの状態・あなた待ち・問いの一覧と、送信中の判断・発言は中止されない", async () => {
    // 課題の詳細・あなた待ち・問いの一覧・エージェントの状態を同時に走らせるため、この試験だけ枠を 4 本にする。
    resetReadLimiter(4);
    const { bodies } = fourAgents();
    const h = renderHook(
      (p: { id: string }) => {
        const live = useLive();
        const y = useScreenData(
          live,
          "alpha",
          (s) => api.challenge("alpha", p.id, s),
          [p.id],
        );
        return y.result;
      },
      { initialProps: { id: "C-1" } },
    );
    await act(async () => FakeEventSource.latest.open());
    await reply(find("/api/v1/workspaces"), bodies["/api/v1/workspaces"]);
    // 送信中の判断と発言（POST）。
    fire(api.answerHold("alpha", "C-1", "H-1", {} as never));
    fire(api.chatSend("alpha", { text: "hi" } as never));
    await flush();
    const live = pending.filter(
      (p) =>
        p.method === "POST" ||
        p.url === "/api/v1/needs-human" ||
        p.url === "/api/v1/questions" ||
        p.url.startsWith("/api/v1/workspaces/alpha/challenges?") ||
        p.url === "/api/v1/workspaces/alpha/challenges",
    );
    expect(live.length).toBeGreaterThanOrEqual(5);
    expect(
      live.some((p) => p.url === "/api/v1/workspaces/alpha/challenges"),
    ).toBe(true);
    const screen = find(chUrl("alpha", "C-1"));
    h.rerender({ id: "C-2" });
    await flush();
    expect(screen.aborted).toBe(true);
    for (const p of live) expect(p.aborted).toBe(false);
    expect(live.some((p) => p.url === "/api/v1/needs-human")).toBe(true);
    expect(live.some((p) => p.url === "/api/v1/questions")).toBe(true);
    expect(live.some((p) => p.method === "POST")).toBe(true);
  });
});

describe("枠が埋まっている間に画面を移る", () => {
  it("新しい画面の最初の読み込みが、待っていた読み直しより先に出て、前の画面の待っていた要求は出ない", async () => {
    const h = screens();
    await flush();
    // 最初の読み込みを返す（x・y）。
    await reply(find(treeUrl("x")), { ok: 1 });
    await reply(find(chUrl("alpha", "C-1")), { id: "C-1" });
    expect(h.result.current.y.state).toBe("ready");
    // 3 本の枠を埋める。
    readsOf("f1", "f2", "f3");
    await flush();
    expect(counted()).toHaveLength(3);
    const before = started.length;
    // 合図: x と y の読み直しが待つ。続けて y が別の課題へ移る。
    h.rerender({ id: "C-1", agent: "alpha", rev: 1 });
    await flush();
    h.rerender({ id: "C-2", agent: "alpha", rev: 1 });
    await flush();
    expect(started.slice(before)).toEqual([]);
    await reply(find(treeUrl("f1")));
    // 新しい画面の最初の読み込み（C-2）が、待っていた x の読み直しより先に出る。
    expect(started.slice(before)).toEqual([`GET ${chUrl("alpha", "C-2")}`]);
    await reply(find(treeUrl("f2")));
    expect(started.slice(before)).toEqual([
      `GET ${chUrl("alpha", "C-2")}`,
      `GET ${treeUrl("x")}`,
    ]);
    // 前の画面（C-1）の待っていた読み直しは、始められなかった。
    await reply(find(treeUrl("f3")));
    await flush();
    expect(
      started.filter((s) => s === `GET ${chUrl("alpha", "C-1")}`),
    ).toHaveLength(1);
  });

  it("中止・失敗の後に枠が空き、待っていた要求が出る", async () => {
    const h = screens();
    await flush();
    // x は読み込み中、y も読み込み中（2 本）。1 本を足して埋める。
    readsOf("f1");
    readsOf("f2");
    await flush();
    expect(counted()).toHaveLength(3);
    expect(started).not.toContain(`GET ${treeUrl("f2")}`);
    // y が別の課題へ移る → C-1 を中止して枠が空き、最初の読み込み（C-2）が出る。
    h.rerender({ id: "C-2", agent: "alpha", rev: 0 });
    await flush();
    expect(started).toContain(`GET ${chUrl("alpha", "C-2")}`);
    expect(started).not.toContain(`GET ${treeUrl("f2")}`);
    // 失敗で終わっても空く。待っていた f2 が出る。
    await reply(find(treeUrl("f1")), {}, 500);
    await flush();
    expect(started).toContain(`GET ${treeUrl("f2")}`);
    expect(counted().length).toBeLessThanOrEqual(3);
  });
});

describe("1 つの load が複数の GET を出すとき", () => {
  it("一方が失敗で先に終わっても、残りの要求は中止される", async () => {
    const h = renderHook(() =>
      useScreenData({ revision: {} }, "alpha", (s) =>
        Promise.all([api.tree("p", s), api.tree("q", s)]),
      ),
    );
    await flush();
    const q = find(treeUrl("q"));
    await reply(
      find(treeUrl("p")),
      { error: { code: "x", message: "m" } },
      500,
    );
    await flush();
    expect(h.result.current.result.state).toBe("error");
    expect(q.aborted).toBe(true);
  });
});
