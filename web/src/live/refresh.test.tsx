import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { api, resetReadLimiter } from "../api/client.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { FakeEventSource, fixtures, installFakes } from "../testing/fakes.ts";
import { POLL_MS, RECONNECT_MS, useLive } from "./useLive.ts";

// 画面の読み直しの決まり（docs/features/screen-refresh.md「1. 読み直しの決まり」「2. 対話の返信を…」）。
// 応答を止められる偽の API・偽の SSE・偽の時計で行い、実時間では待たない。

const ALPHA = "/api/v1/workspaces/alpha";
const URL = {
  list: "/api/v1/workspaces",
  needs: "/api/v1/needs-human",
  questions: "/api/v1/questions",
  challenges: `${ALPHA}/challenges`,
  status: `${ALPHA}/status`,
  cycle: `${ALPHA}/cycle`,
  tree: `${ALPHA}/tree`,
  chat: `${ALPHA}/chat`,
};

// 応答を止められる口。manual のとき、要求は release されるまで止まる。そうでなければ fallback を返す。
class Gate {
  manual = false;
  fallback: unknown;
  total = 0;
  maxInFlight = 0;
  private waiting: Array<(r: Response) => void> = [];
  constructor(fallback: unknown) {
    this.fallback = fallback;
  }
  respond = (): Promise<Response> | Response => {
    this.total++;
    if (!this.manual) return Response.json(this.fallback);
    return new Promise<Response>((resolve) => {
      this.waiting.push(resolve);
      this.maxInFlight = Math.max(this.maxInFlight, this.waiting.length);
    });
  };
  get inFlight() {
    return this.waiting.length;
  }
  // 止めている要求のうち、最も古い 1 つへ返す。null は 500。
  async release(body: unknown) {
    const w = this.waiting.shift();
    if (!w) throw new Error("止めている要求が無い");
    await act(async () =>
      w(
        body === null
          ? new Response("{}", { status: 500 })
          : Response.json(body),
      ),
    );
  }
}

const base = fixtures() as Record<string, unknown>;
const gate = (url: string) => new Gate(base[url] ?? {});

function setup(urls: string[], extra: Record<string, unknown> = {}) {
  const gates: Record<string, Gate> = {};
  const bodies: Record<string, unknown> = { ...fixtures(), ...extra };
  for (const u of urls) {
    gates[u] = gate(u);
    bodies[u] = gates[u].respond;
  }
  const { requests } = installFakes(bodies);
  return {
    gates,
    requests,
    count: (url: string) => requests.filter((r) => r.url === url).length,
  };
}

const open = () => act(async () => FakeEventSource.latest.open());
const signal = (workspace = "alpha") =>
  act(async () =>
    FakeEventSource.latest.send({ type: "workspace_changed", workspace }),
  );
const flush = () => act(async () => {});
const tick = (ms: number) =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });

beforeEach(() => {
  window.location.hash = "#/a/alpha/waiting";
  // この試験は読み直しの決まりだけを見る。同時の数の上限は api/readLimit.test.tsx で見る。
  resetReadLimiter(1000);
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const workspaces = (k: number) => ({
  workspaces: [
    { error: null, name: "alpha", path: `/w/${k}`, state: "ok" },
    { error: null, name: "beta", path: "/w/beta", state: "ok" },
  ],
});
const needsBody = (k: number) => ({
  unreadable_workspaces: [`n${k}`],
  workspaces: [],
});
const questionsBody = (k: number) => ({
  questions: [{ hold_id: `H-${k}` }],
  unreadable_workspaces: [],
});
const challengesBody = (k: number) => ({ challenges: [{ id: `C-${k}` }] });
const statusBody = (k: number) => ({ ...(base[URL.status] as object), k });
const cycleBody = (k: number) => ({ ...(base[URL.cycle] as object), k });

describe("更新され続けること（合図を 3 回送り、1 回分の応答を返すと中身が出て、次の要求が 1 つ出る。3 周）", () => {
  it("エージェントごとの状態は、順に読む 3 つの応答がそろうごとに変わる", async () => {
    const t = setup([URL.challenges, URL.status, URL.cycle]);
    const g = t.gates;
    for (const x of Object.values(g)) x.manual = true;
    const { result } = renderHook(() => useLive());
    await open();
    expect(g[URL.challenges]?.inFlight).toBe(1);
    for (let k = 1; k <= 3; k++) {
      await signal();
      await signal();
      await signal();
      await g[URL.challenges]?.release(challengesBody(k));
      await g[URL.status]?.release(statusBody(k));
      await g[URL.cycle]?.release(cycleBody(k));
      const d = result.current.data.alpha;
      expect(d?.challenges).toEqual(challengesBody(k));
      expect((d?.status as unknown as { k: number }).k).toBe(k);
      expect((d?.cycle as unknown as { k: number }).k).toBe(k);
      // 次の回の要求がちょうど 1 つ（一覧から始まる）。
      expect(g[URL.challenges]?.inFlight).toBe(1);
      expect(t.count(URL.challenges)).toBe(k + 1);
      expect(g[URL.status]?.inFlight).toBe(0);
      expect(g[URL.cycle]?.inFlight).toBe(0);
    }
  });

  it.each([
    ["横断の待ち", URL.needs, needsBody, "needsHuman"],
    ["問いの一覧", URL.questions, questionsBody, "questions"],
    ["エージェントの一覧", URL.list, workspaces, "workspaces"],
  ] as const)("%s", async (_name, url, body, key) => {
    const t = setup([url]);
    const g = t.gates[url] as Gate;
    g.manual = true;
    const { result } = renderHook(() => useLive());
    await open();
    expect(g.inFlight).toBe(1);
    for (let k = 1; k <= 3; k++) {
      await signal();
      await signal();
      await signal();
      await g.release(body(k));
      const shown = result.current[key];
      expect(shown).toEqual(
        key === "workspaces" ? body(k).workspaces : body(k),
      );
      expect(g.inFlight).toBe(1);
      expect(t.count(url)).toBe(k + 1);
    }
  });

  it("画面ごとの読み込み（課題のツリー）", async () => {
    const t = setup([URL.tree]);
    const g = t.gates[URL.tree] as Gate;
    g.manual = true;
    const { result } = renderHook(() => {
      const live = useLive();
      return useScreenData(live, "alpha", () => api.tree("alpha")).result;
    });
    await open();
    expect(g.inFlight).toBe(1);
    for (let k = 1; k <= 3; k++) {
      await signal();
      await signal();
      await signal();
      await g.release({ k });
      expect(result.current).toEqual({ state: "ready", data: { k } });
      expect(g.inFlight).toBe(1);
      expect(t.count(URL.tree)).toBe(k + 1);
    }
  });

  it("対話の欄の会話は、合図の時点で読み、1 回の合図で要求が 1 つ", async () => {
    const t = setup([URL.chat]);
    const g = t.gates[URL.chat] as Gate;
    g.manual = true;
    const { result } = renderHook(() => {
      const live = useLive();
      return useScreenData(live, "alpha", () => api.chat("alpha"), [], 0, true)
        .result;
    });
    await open();
    expect(g.inFlight).toBe(1);
    for (let k = 1; k <= 3; k++) {
      await signal();
      await signal();
      await signal();
      await g.release({ k });
      expect(result.current).toEqual({ state: "ready", data: { k } });
      expect(g.inFlight).toBe(1);
      expect(t.count(URL.chat)).toBe(k + 1);
    }
  });
});

describe("途中に合図が無いとき", () => {
  it("応答の後に、要求が増えない", async () => {
    const t = setup([
      URL.list,
      URL.needs,
      URL.questions,
      URL.challenges,
      URL.status,
      URL.cycle,
    ]);
    for (const g of Object.values(t.gates)) g.manual = true;
    const { result } = renderHook(() => useLive());
    await open();
    await t.gates[URL.list]?.release(workspaces(1));
    await t.gates[URL.needs]?.release(needsBody(1));
    await t.gates[URL.questions]?.release(questionsBody(1));
    for (const u of [URL.challenges, URL.status, URL.cycle])
      await t.gates[u]?.release(base[u]);
    await flush();
    await flush();
    expect(result.current.workspaces).toEqual(workspaces(1).workspaces);
    for (const [u, g] of Object.entries(t.gates)) {
      expect(g.inFlight, u).toBe(0);
      expect(g.total, u).toBe(1);
    }
  });
});

describe("重なり", () => {
  const triggers = {
    "60 秒の経過": async (live: { reloadFleet: () => Promise<void> }) => {
      void live;
      await tick(POLL_MS);
    },
    切断と再接続: async () => {
      await act(async () => FakeEventSource.latest.fail());
      await tick(RECONNECT_MS);
      await open();
    },
    判断の受け付け: async (live: { reloadFleet: () => Promise<void> }) => {
      await act(async () => {
        void live.reloadFleet();
      });
    },
  };

  it.each([...Object.keys(triggers), "全部まとめて"])(
    "%s の間も、同じ読み取りは同時に 2 つ走らない",
    async (name) => {
      vi.useFakeTimers({
        toFake: ["setInterval", "clearInterval", "setTimeout", "clearTimeout"],
      });
      const t = setup([URL.needs, URL.questions, URL.challenges]);
      const { result } = renderHook(() => useLive());
      await open();
      await flush();
      for (const g of Object.values(t.gates)) g.manual = true;
      await signal(); // 走り始める
      const run =
        name === "全部まとめて"
          ? Object.values(triggers)
          : [triggers[name as keyof typeof triggers]];
      for (const f of run) await f(result.current);
      await signal();
      for (const [u, g] of Object.entries(t.gates)) {
        expect(g.maxInFlight, u).toBeLessThanOrEqual(1);
      }
    },
  );

  it("定期と合図の予約が重なったら、開いていないエージェントでも次の 1 回で状況まで読む", async () => {
    vi.useFakeTimers({
      toFake: ["setInterval", "clearInterval", "setTimeout", "clearTimeout"],
    });
    window.location.hash = "#/a/beta/waiting"; // alpha は開いていない
    const t = setup([URL.challenges]);
    const { result } = renderHook(() => useLive());
    await open();
    await flush();
    expect(result.current.data.alpha?.status).toBeDefined();
    const g = t.gates[URL.challenges] as Gate;
    g.manual = true;
    const statusBefore = t.count(URL.status);
    await tick(POLL_MS); // 定期: 一覧とサイクルの状態だけ
    expect(g.inFlight).toBe(1);
    await signal(); // 合図の予約
    await g.release(challengesBody(1));
    expect(t.count(URL.status)).toBe(statusBefore); // 定期は状況を読まない
    expect(g.inFlight).toBe(1); // 予約の分
    await g.release(challengesBody(2));
    expect(t.count(URL.status)).toBe(statusBefore + 1);
  });
});

describe("失敗", () => {
  it.each([
    ["エージェントごとの状態", URL.challenges, challengesBody],
    ["横断の待ち", URL.needs, needsBody],
    ["問いの一覧", URL.questions, questionsBody],
  ] as const)(
    "%s: 途中に合図を受けて 500 で終わっても、次の要求が出て、成功した中身に変わる",
    async (_n, url, body) => {
      const t = setup([url]);
      const g = t.gates[url] as Gate;
      g.manual = true;
      const { result } = renderHook(() => useLive());
      await open();
      await signal();
      await g.release(null);
      expect(g.inFlight).toBe(1);
      expect(t.count(url)).toBe(2);
      await g.release(body(7));
      if (url === URL.challenges)
        expect(result.current.data.alpha?.challenges).toEqual(body(7));
      else if (url === URL.needs)
        expect(result.current.needsHuman).toEqual(body(7));
      else expect(result.current.questions).toEqual(body(7));
    },
  );
});

describe("エージェントの独立と順に読むこと", () => {
  it("片方のエージェントの応答を止めても、もう片方の状態と「あなた待ち」が変わる", async () => {
    let n = 0;
    const t = setup([URL.challenges, URL.status, URL.cycle], {
      "/api/v1/workspaces/beta/challenges": () =>
        Response.json(challengesBody(++n)),
      [URL.needs]: () => Response.json(needsBody(++n)),
    });
    for (const g of Object.values(t.gates)) g.manual = true;
    const { result } = renderHook(() => useLive());
    await open();
    await flush();
    const betaBefore = result.current.data.beta?.challenges;
    const needsBefore = result.current.needsHuman;
    expect(t.gates[URL.challenges]?.inFlight).toBe(1);
    await signal("beta");
    expect(result.current.data.beta?.challenges).not.toEqual(betaBefore);
    expect(result.current.needsHuman).not.toEqual(needsBefore);
    expect(t.gates[URL.challenges]?.inFlight).toBe(1);
  });

  it.each(["合図", "60 秒ごと（開いている）", "60 秒ごと（開いていない）"])(
    "%s: 一覧・状況・サイクルの状態は 1 本ずつ順に出て、そろってから一度に変わる",
    async (mode) => {
      vi.useFakeTimers({
        toFake: ["setInterval", "clearInterval", "setTimeout", "clearTimeout"],
      });
      if (mode.includes("開いていない"))
        window.location.hash = "#/a/beta/waiting";
      const t = setup([URL.challenges, URL.status, URL.cycle]);
      const g = t.gates;
      const { result } = renderHook(() => useLive());
      await open();
      await flush();
      const before = result.current.data.alpha;
      for (const x of Object.values(g)) x.manual = true;
      const skipsStatus = mode === "60 秒ごと（開いていない）";
      if (mode === "合図") await signal();
      else await tick(POLL_MS);
      const sum = () => Object.values(g).reduce((a, x) => a + x.inFlight, 0);
      expect(g[URL.challenges]?.inFlight).toBe(1);
      expect(g[URL.status]?.inFlight).toBe(0);
      expect(g[URL.cycle]?.inFlight).toBe(0);
      await g[URL.challenges]?.release(challengesBody(9));
      expect(sum()).toBe(1);
      expect(result.current.data.alpha).toBe(before);
      if (!skipsStatus) {
        expect(g[URL.status]?.inFlight).toBe(1);
        await g[URL.status]?.release(statusBody(9));
        expect(sum()).toBe(1);
        expect(result.current.data.alpha).toBe(before);
      }
      expect(g[URL.cycle]?.inFlight).toBe(1);
      expect(g[URL.status]?.inFlight).toBe(0);
      await g[URL.cycle]?.release(cycleBody(9));
      const after = result.current.data.alpha;
      expect(after?.challenges).toEqual(challengesBody(9));
      expect((after?.cycle as unknown as { k: number }).k).toBe(9);
      if (!skipsStatus)
        expect((after?.status as unknown as { k: number }).k).toBe(9);
      else expect(after?.status).toBe(before?.status);
    },
  );
});

describe("判断の直後", () => {
  it.each([
    ["横断の待ち", URL.needs, needsBody, "fleet", "fleetApplied"],
    [
      "問いの一覧",
      URL.questions,
      questionsBody,
      "questions",
      "questionsApplied",
    ],
  ] as const)(
    "%s: 判断の前に始めた読み取りの結果は、判断の後に始めた読み取りと見分けられる",
    async (_n, url, body, key, applied) => {
      const t = setup([url]);
      const g = t.gates[url] as Gate;
      const { result } = renderHook(() => useLive());
      await open();
      await flush();
      g.manual = true;
      await signal(); // 判断の前に始めた読み取り
      const mark = result.current.loads(); // 判断を受け付けた
      await act(async () => {
        void result.current.reloadFleet();
      });
      expect(g.inFlight).toBe(1); // 予約にまとまり、同時には走らない
      await g.release(body(1)); // 判断の前に始めた読み取りの結果
      expect(result.current[applied]).toBeLessThanOrEqual(mark[key]);
      await g.release(body(2)); // 判断の後に始めた読み取りの結果
      expect(result.current[applied]).toBeGreaterThan(mark[key]);
    },
  );

  it.each([
    ["横断の待ち", URL.needs, needsBody, "fleet", "fleetApplied"],
    [
      "問いの一覧",
      URL.questions,
      questionsBody,
      "questions",
      "questionsApplied",
    ],
  ] as const)(
    "%s: 合図が続いて予約があっても、判断の後に始めた読み取りが成功すれば番号が進む（3 周続けても毎周）",
    async (_n, url, body, key, applied) => {
      const t = setup([url]);
      const g = t.gates[url] as Gate;
      const { result } = renderHook(() => useLive());
      await open();
      await flush();
      g.manual = true;
      const mark = result.current.loads(); // 判断を受け付けた
      let prev = result.current[applied];
      for (let k = 1; k <= 3; k++) {
        if (k === 1) await signal(); // 判断の後に始めた読み取り（止める）
        await signal(); // 走っている間の合図で予約ができる
        expect(g.inFlight).toBe(1);
        await g.release(body(k)); // 予約の読み取りはまだ返さない
        expect(result.current[applied]).toBeGreaterThan(prev);
        if (k === 1) expect(result.current[applied]).toBeGreaterThan(mark[key]);
        prev = result.current[applied];
      }
    },
  );

  it("読み直しを頼んで待つ呼び出しは、頼んだ後に始めた読み取りが終わったときに終わる", async () => {
    const t = setup([URL.questions]);
    const g = t.gates[URL.questions] as Gate;
    const { result } = renderHook(() => useLive());
    await open();
    await flush();
    g.manual = true;
    await signal(); // 頼む前から走っている読み取り
    let done = false;
    await act(async () => {
      void result.current.reloadQuestions().then(() => {
        done = true;
      });
    });
    await g.release(questionsBody(1));
    expect(done).toBe(false);
    await g.release(questionsBody(2));
    expect(done).toBe(true);
  });
});

describe("対話の欄の会話", () => {
  it("会話のほかの応答をすべて止めたまま合図を送ると新しい返信が出て、会話の要求は 1 つ", async () => {
    const t = setup(
      [
        URL.list,
        URL.needs,
        URL.questions,
        URL.challenges,
        URL.status,
        URL.cycle,
      ],
      { [URL.chat]: () => Response.json({ n: chatCalls++ }) },
    );
    let chatCalls = 0;
    const { result } = renderHook(() => {
      const live = useLive();
      return useScreenData(live, "alpha", () => api.chat("alpha"), [], 0, true)
        .result;
    });
    for (const g of Object.values(t.gates)) g.manual = true;
    await open();
    await flush();
    const first = t.count(URL.chat);
    await signal();
    expect(t.count(URL.chat)).toBe(first + 1);
    expect(result.current).toEqual({
      state: "ready",
      data: { n: chatCalls - 1 },
    });
    // 一覧などの反映では、会話を読み直さない。
    await t.gates[URL.list]?.release(workspaces(1));
    await t.gates[URL.needs]?.release(needsBody(1));
    expect(t.count(URL.chat)).toBe(first + 1);
  });
});

describe("画面ごとの読み込み", () => {
  it("対象が変わったら、前の対象の終わりを待たずに新しい対象を読み、前の結果は出さない", async () => {
    const waiting: Record<string, (v: string) => void> = {};
    const load = vi.fn(
      (name: string) =>
        new Promise<string>((resolve) => {
          waiting[name] = resolve;
        }),
    );
    const { result, rerender } = renderHook(
      ({ ws }: { ws: string }) =>
        useScreenData({ revision: {} }, ws, () => load(ws)).result,
      { initialProps: { ws: "a" } },
    );
    expect(load).toHaveBeenCalledTimes(1);
    rerender({ ws: "b" });
    expect(load).toHaveBeenCalledTimes(2);
    await act(async () => waiting.a?.("A"));
    expect(result.current).toEqual({ state: "loading" });
    await act(async () => waiting.b?.("B"));
    expect(result.current).toEqual({ state: "ready", data: "B" });
  });

  it("読み取りが失敗で終わっても、途中の合図の分を続けて読む", async () => {
    const calls: Array<(r: "ok" | Error) => void> = [];
    const load = vi.fn(
      () =>
        new Promise<string>((resolve, reject) => {
          calls.push((r) => (r === "ok" ? resolve("ok") : reject(r)));
        }),
    );
    const { rerender, result } = renderHook(
      ({ rev }: { rev: number }) =>
        useScreenData({ revision: { a: rev } }, "a", load).result,
      { initialProps: { rev: 0 } },
    );
    rerender({ rev: 1 });
    rerender({ rev: 2 });
    expect(load).toHaveBeenCalledTimes(1);
    await act(async () => calls[0]?.(new Error("down")));
    expect(result.current.state).toBe("error");
    expect(load).toHaveBeenCalledTimes(2);
    await act(async () => calls[1]?.("ok"));
    expect(result.current).toEqual({ state: "ready", data: "ok" });
    await flush();
    expect(load).toHaveBeenCalledTimes(2);
  });
});

describe("読む範囲", () => {
  it("あるエージェントの合図では、別のエージェントが新しく読めるようになっても、その状態は読まない", async () => {
    let betaOk = false;
    const t = setup([], {
      [URL.list]: () =>
        Response.json({
          workspaces: [
            { error: null, name: "alpha", path: "/w/alpha", state: "ok" },
            {
              error: null,
              name: "beta",
              path: "/w/beta",
              state: betaOk ? "ok" : "unreadable",
            },
          ],
        }),
    });
    renderHook(() => useLive());
    await open();
    await flush();
    const before = t.count("/api/v1/workspaces/beta/challenges");
    betaOk = true;
    await signal("alpha");
    expect(t.count("/api/v1/workspaces/beta/challenges")).toBe(before);
  });

  it("定期の予約が入った後に画面が裏へ回ったら、予約の分は読まない", async () => {
    vi.useFakeTimers({
      toFake: ["setInterval", "clearInterval", "setTimeout", "clearTimeout"],
    });
    const t = setup([URL.challenges]);
    renderHook(() => useLive());
    await open();
    await flush();
    const g = t.gates[URL.challenges] as Gate;
    g.manual = true;
    await signal();
    await tick(POLL_MS); // 走っている間に定期の予約が入る
    const visibility = vi
      .spyOn(document, "visibilityState", "get")
      .mockReturnValue("hidden");
    await g.release(challengesBody(1));
    expect(g.inFlight).toBe(0);
    visibility.mockRestore();
  });
});
