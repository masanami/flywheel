import { afterEach, describe, expect, it, vi } from "vitest";
import { api, post, resetApi } from "./client.ts";
import { ApiError } from "./error.ts";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("post", () => {
  it("204・中身なしの成功は、エラーにせず undefined を返す", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(null, { status: 204 })),
    );
    await expect(post<unknown>("/api/v1/x/chat/stop")).resolves.toBeUndefined();
  });

  it("中身のある成功は、これまでどおり JSON を読む", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(JSON.stringify({ id: 3 }), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          }),
      ),
    );
    await expect(
      post<{ id: number }>("/api/v1/x/chat/messages"),
    ).resolves.toEqual({
      id: 3,
    });
  });

  it("失敗の応答は ApiError にする", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(
        async () =>
          new Response(
            JSON.stringify({ error: { code: "conflict", message: "進行中" } }),
            { status: 409 },
          ),
      ),
    );
    const err = post<unknown>("/api/v1/x/chat/new");
    await expect(err).rejects.toBeInstanceOf(ApiError);
    await expect(err).rejects.toMatchObject({
      code: "conflict",
      status: 409,
    });
  });
});

// 画面のボタンで受ける操作（区切り S4d-2）の口。URL・本文・CSRF の値の載せ方を固定する。
describe("画面のボタンの口", () => {
  afterEach(() => {
    resetApi();
    document.head.innerHTML = "";
  });

  async function called(run: () => Promise<unknown>) {
    document.head.innerHTML = '<meta name="flywheel-csrf" content="tok">';
    const fetchMock = vi.fn(
      async () =>
        new Response(JSON.stringify({}), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }),
    );
    vi.stubGlobal("fetch", fetchMock);
    await run();
    const [url, init] = fetchMock.mock.calls[0] as unknown as [
      string,
      RequestInit,
    ];
    return { url, init };
  }

  it("回答は保留の ID で指し、選択肢の識別と読んだときの照合の値を送る", async () => {
    const { url, init } = await called(() =>
      api.answerHold("a b", "C-1", "H-2", { option: "o1", check: "abc" }),
    );
    expect(url).toBe(
      "/api/v1/workspaces/a%20b/challenges/C-1/holds/H-2/answer",
    );
    expect(init.method).toBe("POST");
    expect(init.body).toBe(JSON.stringify({ option: "o1", check: "abc" }));
    expect((init.headers as Record<string, string>)["X-Flywheel-CSRF"]).toBe(
      "tok",
    );
  });

  it.each([
    [
      "取り込み",
      () => api.ingest("w", { items: ["1"] }),
      "/ingest",
      { items: ["1"] },
    ],
    ["サイクルを止める", () => api.cycleStop("w"), "/cycle/stop", undefined],
    [
      "側を指定してサイクルを止める",
      () => api.cycleStop("w", "plan"),
      "/cycle/stop",
      { side: "plan" },
    ],
    [
      "Issue クローズ再試行",
      () => api.closeIssue("w", "RQ-1"),
      "/close-issue/RQ-1",
      undefined,
    ],
    [
      "許可の確認への答え",
      () => api.chatAnswer("w", 7, { decision: "allow" }),
      "/chat/prompts/7/answer",
      { decision: "allow" },
    ],
    [
      "閉じた会話の続き",
      () => api.chatResume("w", "s/1"),
      "/chat/sessions/s%2F1/resume",
      undefined,
    ],
    [
      "会話の名前を変える",
      () => api.chatSessionName("w", "s/1", "名前"),
      "/chat/sessions/s%2F1/name",
      { name: "名前" },
    ],
    [
      "発言の前のいまの会話に名前を付ける",
      () => api.chatNewSessionName("w", "名前"),
      "/chat/name",
      { name: "名前" },
    ],
    [
      "目標を足す",
      () => api.goalAdd("w", { statement: "目標", due_date: "" }),
      "/goals/add",
      { statement: "目標", due_date: "" },
    ],
    [
      "目標を直す",
      () =>
        api.goalEdit("w", "G-1", {
          statement: "目標",
          due_date: "",
          expected_updated_at: "t",
        }),
      "/goals/G-1/edit",
      { statement: "目標", due_date: "", expected_updated_at: "t" },
    ],
    [
      "目標を取り下げる",
      () =>
        api.goalWithdraw("w", "G-1", { reason: "r", expected_updated_at: "t" }),
      "/goals/G-1/withdraw",
      { reason: "r", expected_updated_at: "t" },
    ],
  ])("%s は CSRF つきの POST", async (_n, run, path, body) => {
    const { url, init } = await called(run);
    expect(url).toBe(`/api/v1/workspaces/w${path}`);
    expect(init.method).toBe("POST");
    expect(init.body).toBe(
      body === undefined ? undefined : JSON.stringify(body),
    );
    expect((init.headers as Record<string, string>)["X-Flywheel-CSRF"]).toBe(
      "tok",
    );
  });

  it.each([
    ["会話の一覧", () => api.chatSessions("w"), "/chat/sessions"],
    [
      "会話の全文",
      () => api.chatTranscript("w", "s/1"),
      "/chat/sessions/s%2F1/transcript",
    ],
  ])("%s は GET", async (_n, run, path) => {
    const { url, init } = await called(run);
    expect(url).toBe(`/api/v1/workspaces/w${path}`);
    expect(init.method).toBe("GET");
  });

  it("知らせは GET", async () => {
    const { url, init } = await called(() => api.notices("w"));
    expect(url).toBe("/api/v1/workspaces/w/notices");
    expect(init.method).toBe("GET");
  });

  it("目標は GET で、status は付けたときだけ送る", async () => {
    const a = await called(() => api.goals("w"));
    expect(a.url).toBe("/api/v1/workspaces/w/goals");
    expect(a.init.method).toBe("GET");
    const b = await called(() => api.goals("w", "all"));
    expect(b.url).toBe("/api/v1/workspaces/w/goals?status=all");
  });

  it("実績は GET で、絞り込みは付けたものだけを送る（repo・flow は繰り返す）", async () => {
    const a = await called(() => api.flowMetrics("w"));
    expect(a.url).toBe("/api/v1/workspaces/w/flow-metrics");
    expect(a.init.method).toBe("GET");
    const b = await called(() =>
      api.flowMetrics("w", {
        since: "2026-03-01",
        repo: ["a/x", "b/y"],
        flow: ["ticket"],
      }),
    );
    expect(b.url).toBe(
      "/api/v1/workspaces/w/flow-metrics?since=2026-03-01&repo=a%2Fx&repo=b%2Fy&flow=ticket",
    );
  });

  it("ベンチマークの読み取りは GET で、成績の絞り込みは付けたものだけを送る", async () => {
    const a = await called(() => api.benchmarkSets("w"));
    expect(a.url).toBe("/api/v1/workspaces/w/benchmark/sets");
    expect(a.init.method).toBe("GET");
    const b = await called(() => api.benchmarkRuns("w"));
    expect(b.url).toBe("/api/v1/workspaces/w/benchmark/runs");
    const c = await called(() => api.benchmarkResults("w"));
    expect(c.url).toBe("/api/v1/workspaces/w/benchmark/results");
    const d = await called(() =>
      api.benchmarkResults("w", { set: "full", run: "BM-1", flow: "a b" }),
    );
    expect(d.url).toBe(
      "/api/v1/workspaces/w/benchmark/results?set=full&run=BM-1&flow=a+b",
    );
  });
});
