import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type {
  Ingestable,
  IngestableItem,
  Question,
  StatusResponse,
} from "../../api/types.gen.ts";
import { CYCLE_END_REASON_CODES } from "../../api/types.gen.ts";
import { cycleEndReasonText } from "../../cycle/cycleText.ts";
import { RELOAD_TEXT } from "../../labels.ts";
import { POLL_MS } from "../../live/useLive.ts";
import {
  FakeEventSource,
  type FakeResponder,
  emptyStatus,
  installFakes,
} from "../../testing/fakes.ts";

// 「その他」の画面の手動の取り込み（#805・#1184）と、サイクルを回す・止める操作（#805・#806）の受入基準。

const P = "/api/v1/workspaces/alpha";
const AGENT_PATH = "/w/alpha";

// POST …/cycle の応答。reason が無ければ、どちらの側にも進むものが無い形。
function cycleStarted(reason?: string) {
  if (!reason)
    return { cycle: { reason: "no_work", started: false }, sides: [] };
  const cycle = { reason, side: "plan", started: reason === "started" };
  return { cycle, sides: [{ cycle, side: "plan" }] };
}

const ch = (id: string, status: string, title = `題名 ${id}`) => ({
  context: null,
  created_at: "2026-11-01T00:00:00Z",
  description: "",
  done_criteria: "",
  headline: null,
  id,
  priority: null,
  reporter: "x",
  status,
  status_label: status,
  title,
  updated_at: "2026-11-01T00:00:00Z",
  urgency: null,
  version: 1,
});

type NH = Partial<StatusResponse["needs_human"]>;
const stagesZero = { ...emptyStatus.cycle_work.stages };
const item = (
  n: number,
  over: Partial<IngestableItem> = {},
): IngestableItem => ({
  children: [],
  external_key: `o/r#${n}`,
  number: n,
  parent_challenge_id: null,
  parent_external_key: null,
  repo: "o/r",
  title: `取り込み元 ${n}`,
  url: `https://example.invalid/${n}`,
  ...over,
});

interface Setup {
  nh?: NH;
  questions?: Partial<Question>[];
  challenges?: ReturnType<typeof ch>[];
  stages?: Partial<typeof stagesZero>;
  cycle?: string;
  ingestable?: Ingestable | FakeResponder;
  post?: unknown;
  ingestPost?: unknown;
}

function setup(s: Setup = {}) {
  const stages = { ...stagesZero, ...(s.stages ?? {}) };
  const total = Object.values(stages).reduce((a, b) => a + b, 0);
  const status = {
    ...emptyStatus,
    cycle_work: { stages, total },
    needs_human: { ...emptyStatus.needs_human, ...(s.nh ?? {}) },
  };
  const bodies: Record<string, unknown> = {
    "/api/v1/workspaces": {
      workspaces: [
        { error: null, name: "alpha", path: AGENT_PATH, state: "ok" },
      ],
    },
    "/api/v1/needs-human": { unreadable_workspaces: [], workspaces: [] },
    "/api/v1/questions": {
      questions: (s.questions ?? []).map((q) => ({
        challenge_id: "C-1",
        check: "",
        hold_id: "H-1",
        options: [],
        scope: "challenge",
        supervisor_findings: null,
        supervisor_recommendation: null,
        from_status: "in_progress",
        question: "問い",
        raised_at: "2026-11-01T00:00:00Z",
        run_id: null,
        task_id: null,
        title: "t",
        workspace: "alpha",
        ...q,
      })),
      unreadable_workspaces: [],
    },
    [`${P}/status`]: status,
    [`${P}/challenges`]: { challenges: s.challenges ?? [] },
    [`${P}/cycle`]: {
      last_ended_at: null,
      last_result: null,
      last_started_at: null,
      state: s.cycle ?? "idle",
    },
    [`POST ${P}/cycle`]: s.post ?? cycleStarted("started"),
  };
  if (s.ingestPost !== undefined) bodies[`POST ${P}/ingest`] = s.ingestPost;
  const ing = s.ingestable ?? { error: null, items: [] };
  bodies[`${P}/status?ingestable=true`] =
    typeof ing === "function" ? ing : { ...status, ingestable: ing };
  bodies[`${P}/status?ingestable=true&refresh=true`] =
    bodies[`${P}/status?ingestable=true`];
  return bodies;
}

async function openOther(s: Setup = {}) {
  window.location.hash = "#/a/alpha/other";
  const f = installFakes(setup(s));
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  await screen.findByTestId("more-screen");
  return f;
}

const ingestLoaded = () =>
  waitFor(() => {
    expect(
      screen.getByRole("heading", { name: /^取り込めるもの/ }),
    ).toBeInTheDocument();
    expect(screen.queryByText("読んでいます")).toBeNull();
  });
const ingestCalls = (requests: { url: string }[]) =>
  requests.filter((r) => r.url.includes("ingestable=true"));

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const clickStart = async () => {
  const button = screen.getByRole("button", { name: "サイクルを回す" });
  await waitFor(() => expect(button).toBeEnabled());
  fireEvent.click(button);
};

describe("取り込めるものを読むとき", () => {
  it("AC-115 #805: 変化の合図を受けても、ingestable=true の状況の API は呼ばれない", async () => {
    const { requests } = await openOther();
    await ingestLoaded();
    expect(ingestCalls(requests)).toHaveLength(1);
    await act(async () => {
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      });
    });
    await waitFor(() =>
      expect(
        requests.filter((r) => r.url === `${P}/status`).length,
      ).toBeGreaterThan(1),
    );
    expect(ingestCalls(requests)).toHaveLength(1);
  });

  it("AC-116 #805: 60 秒ごとの読み直しでも、ingestable=true の状況の API は呼ばれない", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const { requests } = await openOther();
    await ingestLoaded();
    const before = requests.filter((r) => r.url === `${P}/cycle`).length;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(POLL_MS + 100);
    });
    expect(
      requests.filter((r) => r.url === `${P}/cycle`).length,
    ).toBeGreaterThan(before);
    expect(ingestCalls(requests)).toHaveLength(1);
  });

  it("AC-156 #805: 画面を開くと、ingestable=true の状況の API が 1 回呼ばれる", async () => {
    const { requests } = await openOther();
    await ingestLoaded();
    expect(ingestCalls(requests)).toHaveLength(1);
    // 画面を開いたときは、サーバの短時間の保持を使ってよい（#1471）。
    expect(ingestCalls(requests)[0]?.url).not.toContain("refresh=true");
  });

  it("AC-157 #805: 「読み直す」を押すと、ingestable=true の状況の API が、もう 1 回呼ばれる", async () => {
    const { requests } = await openOther();
    const btn = await screen.findByRole("button", { name: "読み直す" });
    await waitFor(() => expect(btn).toBeEnabled());
    fireEvent.click(btn);
    await waitFor(() => expect(ingestCalls(requests)).toHaveLength(2));
    // 「読み直す」はサーバの保持を使わずに上流を読み直させる（#1471）。
    expect(ingestCalls(requests)[1]?.url).toContain("refresh=true");
    await ingestLoaded();
    expect(screen.queryByTestId("ingestable-error")).toBeNull();
  });

  it("AC-158 #805: 応答が返るまで、取り込めるものの区分に「読んでいます」が出る", async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => {
      release = r;
    });
    const responder = (async () => {
      await gate;
      return new Response(
        JSON.stringify({
          ...emptyStatus,
          ingestable: { error: null, items: [] },
        }),
      );
    }) as unknown as FakeResponder;
    await openOther({ ingestable: responder });
    const block = screen
      .getByRole("heading", { name: /^取り込めるもの/ })
      .closest("section") as HTMLElement;
    expect(within(block).getByText("読んでいます")).toBeInTheDocument();
    await act(async () => {
      release();
    });
    await waitFor(() =>
      expect(within(block).queryByText("読んでいます")).toBeNull(),
    );
  });
});

describe("取り込めるもの", () => {
  const two: Ingestable = {
    error: null,
    items: [
      item(1, {
        children: [1, 2, 3].map((n) => ({
          external_key: `o/r#1${n}`,
          number: 10 + n,
          parent_external_key: "o/r#1",
          title: `子の題名 ${n}`,
          url: `https://example.invalid/1${n}`,
        })),
      }),
      item(2, { parent_challenge_id: "C-9" }),
    ],
  };
  const withTitles = {
    challenges: [ch("C-9", "in_progress", "親の課題の題名")],
  };

  it("AC-150 #805: 取り込めるものが 2 件のとき、2 件の題名が出る", async () => {
    await openOther({ ingestable: two });
    const list = await screen.findByTestId("ingestable-list");
    expect(within(list).getByText("取り込み元 1")).toBeInTheDocument();
    expect(within(list).getByText("取り込み元 2")).toBeInTheDocument();
  });
  it("AC-151 #805: 題名は、その url へのリンク", async () => {
    await openOther({ ingestable: two });
    const a = (await screen.findByText("取り込み元 1")).closest("a");
    expect(a?.getAttribute("href")).toBe("https://example.invalid/1");
  });
  it("#798: 取り込めるものの行と子の行は、行き先が http(s) 以外（javascript: など）なら、リンクにせず文字として出す", async () => {
    await openOther({
      ingestable: {
        error: null,
        items: [
          item(7, {
            title: "危ない行",
            url: "javascript:alert(1)",
            children: [
              {
                external_key: "o/r#71",
                number: 71,
                parent_external_key: "o/r#7",
                title: "危ない子",
                url: "javascript:alert(2)",
              },
            ],
          }),
        ],
      },
    });
    expect((await screen.findByText("危ない行")).closest("a")).toBeNull();
    expect(screen.getByText("危ない子").closest("a")).toBeNull();
    for (const el of document.querySelectorAll("a")) {
      expect(el.getAttribute("href") ?? "").not.toMatch(/^javascript:/i);
    }
  });
  it("AC-152 #805: 子が 3 件ある行に、子の件数の 3 が出る", async () => {
    await openOther({ ingestable: two });
    const row = (await screen.findByText("取り込み元 1")).closest("li");
    expect(within(row as HTMLElement).getByText("子 3 件")).toBeInTheDocument();
  });
  it("AC-153 #805: 子がある行の下に、子の題名が出る", async () => {
    await openOther({ ingestable: two });
    const row = (await screen.findByText("取り込み元 1")).closest("li");
    for (const n of [1, 2, 3]) {
      expect(
        within(row as HTMLElement).getByText(`子の題名 ${n}`),
      ).toBeInTheDocument();
    }
  });
  it("AC-155 #805: parent_challenge_id がある行に、その課題の題名が出る", async () => {
    await openOther({ ingestable: two, ...withTitles });
    const row = (await screen.findByText("取り込み元 2")).closest("li");
    expect(
      within(row as HTMLElement).getByText("親の課題の題名"),
    ).toBeInTheDocument();
  });
  it("AC-159 #805: ingestable.error があるとき、その文が出る", async () => {
    await openOther({
      ingestable: { error: "gh が見つかりません", items: [] },
    });
    expect(await screen.findByText("gh が見つかりません")).toBeInTheDocument();
  });
  it("AC-160 #805: error と items の両方があるとき、読めた分の題名も出る", async () => {
    await openOther({
      ingestable: { error: "一部が読めません", items: [item(1)] },
    });
    expect(await screen.findByText("一部が読めません")).toBeInTheDocument();
    expect(screen.getByText("取り込み元 1")).toBeInTheDocument();
  });
});

describe("サイクルを回すと進むもの", () => {
  it("AC-167 #805: 合計 1 以上で idle のとき、「サイクルを回す」を押すと POST …/cycle が 1 回呼ばれる", async () => {
    const { requests } = await openOther({ stages: { plan: 1 } });
    await clickStart();
    await waitFor(() =>
      expect(
        requests.filter((r) => r.method === "POST" && r.url === `${P}/cycle`),
      ).toHaveLength(1),
    );
  });
  it("AC-168 #805: 合計が 0 のとき、「サイクルを回す」は押せない", async () => {
    await openOther();
    expect(
      screen.getByRole("button", { name: "サイクルを回す" }),
    ).toBeDisabled();
  });
  it("AC-169 #805: 合計が 0 のとき、「進められるものが無いので、サイクルは始めません。」が出る", async () => {
    await openOther();
    expect(
      screen.getByText("進められるものが無いので、サイクルは始めません。"),
    ).toBeInTheDocument();
  });
  it("AC-170 #805: サイクルが走っている（running）とき、「サイクルを回す」は押せない", async () => {
    await openOther({ stages: { plan: 1 }, cycle: "running" });
    expect(
      screen.getByRole("button", { name: "サイクルを回す" }),
    ).toBeDisabled();
  });
  it("AC-171 #805: state が stale のとき、「サイクルを回す」は押せない", async () => {
    await openOther({ stages: { plan: 1 }, cycle: "stale" });
    expect(
      screen.getByRole("button", { name: "サイクルを回す" }),
    ).toBeDisabled();
  });
  it("AC-172 #805: state が stale のとき、ターミナルのコマンド flywheel cycle の案内が出る", async () => {
    await openOther({ stages: { plan: 1 }, cycle: "stale" });
    expect(
      screen.getByText("flywheel cycle --workspace '/w/alpha'"),
    ).toBeInTheDocument();
  });
  it("AC-173 #805: 応答の started が真のとき、「サイクルを始めました。」が出る", async () => {
    await openOther({ stages: { plan: 1 }, post: cycleStarted("started") });
    await clickStart();
    expect(
      await screen.findByText("サイクルを始めました。"),
    ).toBeInTheDocument();
  });
  it("AC-174 #805: 応答の started が偽のとき、「進められるものが無かったので、始めませんでした。」が出る", async () => {
    await openOther({ stages: { plan: 1 }, post: cycleStarted() });
    await clickStart();
    expect(
      await screen.findByText(
        "進められるものが無かったので、始めませんでした。",
      ),
    ).toBeInTheDocument();
  });
  it("AC-175 #805: 走っている側だけのとき（already_running）、ほかのサイクルが走っていて始められなかった旨が出る", async () => {
    await openOther({
      stages: { plan: 1 },
      post: cycleStarted("already_running"),
    });
    await clickStart();
    expect(
      await screen.findByText(/ほかのサイクルが走っている/),
    ).toBeInTheDocument();
  });
});

describe("サイクルを回す: 拒否されたとき", () => {
  it.each([
    ["403 forbidden_origin", 403, "forbidden_origin"],
    ["403 だけ", 403, "something"],
    ["forbidden_origin だけ", 400, "forbidden_origin"],
  ])(
    "#798: 403・forbidden_origin（%s）では再読み込みを促し、再送しない",
    async (_n, status, code) => {
      const denied: FakeResponder = () =>
        new Response(JSON.stringify({ error: { code, message: "拒否" } }), {
          status,
        });
      const { requests } = await openOther({
        stages: { plan: 1 },
        post: denied,
      });
      await clickStart();
      const note = await screen.findByText(/ページを再読み込みして/);
      expect(note).toHaveTextContent(RELOAD_TEXT);
      expect(note.getAttribute("role")).toBe("alert");
      await new Promise((r) => setTimeout(r, 50));
      expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
    },
  );
});

const child = (n: number, parent: number) => ({
  external_key: `o/r#${parent}${n}`,
  number: parent * 10 + n,
  parent_external_key: `o/r#${parent}`,
  title: `子 ${n}`,
  url: `https://example.invalid/${parent}${n}`,
});
const checkOf = (title: string) =>
  screen.getByRole("checkbox", { name: `取り込む: ${title}` });
const ingestBtn = () => screen.getByTestId("ingest-button");
const posts = (
  requests: { method: string; url: string; body: string | null }[],
  suffix: string,
) => requests.filter((r) => r.method === "POST" && r.url === `${P}/${suffix}`);
const apiError = (status: number, code: string, message: string) => () =>
  new Response(JSON.stringify({ error: { code, message } }), { status });

describe("画面: 取り込み（#1184）", () => {
  const rows: Ingestable = {
    error: null,
    items: [
      item(1, { children: [child(1, 1), child(2, 1)] }),
      item(2),
      item(3),
    ],
  };

  it("AC-108 #1184: 取り込めるものの行に、チェックが出る", async () => {
    await openOther({ ingestable: rows });
    await screen.findByTestId("ingestable-list");
    expect(screen.getAllByRole("checkbox")).toHaveLength(3);
  });
  it("AC-109 #1184: チェックが 0 件のとき、取り込みのボタンは押せない", async () => {
    await openOther({ ingestable: rows });
    await screen.findByTestId("ingestable-list");
    expect(ingestBtn()).toBeDisabled();
    expect(ingestBtn()).toHaveTextContent(
      "選んだ 0 件を取り込んで、計画まで進める",
    );
  });
  it("AC-110 #1184: チェックを 2 件付けると、ボタンの文が「選んだ 2 件を取り込んで、計画まで進める」になる", async () => {
    await openOther({ ingestable: rows });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(checkOf("取り込み元 3"));
    expect(ingestBtn()).toHaveTextContent(
      "選んだ 2 件を取り込んで、計画まで進める",
    );
    expect(ingestBtn()).toBeEnabled();
  });
  it("AC-111 #1184: 子を 2 件持つ行を 1 つ選ぶと、脇に「課題 1 件・取り込み元の子として記録 2 件」が出る", async () => {
    await openOther({ ingestable: rows });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 1"));
    expect(screen.getByTestId("ingest-counts")).toHaveTextContent(
      "課題 1 件・取り込み元の子として記録 2 件",
    );
  });
  it("AC-111 #1184: 件数は、選んだ行の数と、選んだ行の子の数の合計（行を足すと増える）", async () => {
    await openOther({ ingestable: rows });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 1"));
    fireEvent.click(checkOf("取り込み元 2"));
    expect(screen.getByTestId("ingest-counts")).toHaveTextContent(
      "課題 2 件・取り込み元の子として記録 2 件",
    );
  });
  it("AC-112 #1184: ボタンの脇に、費用の見込みと、タスクの案の数は出ない", async () => {
    await openOther({ ingestable: rows });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 1"));
    const side = document.querySelector(".now-ingest-actions") as HTMLElement;
    expect(side.textContent).not.toMatch(/費用|見込み|\$|案/);
  });
  it("AC-112 #1184: ボタンの脇に、「計画が出来たら、承認を求めます。」の案内が出る", async () => {
    await openOther({ ingestable: rows });
    await screen.findByTestId("ingestable-list");
    expect(screen.getByTestId("ingest-plan-guide")).toHaveTextContent(
      "計画が出来たら、承認を求めます。",
    );
  });
  it("AC-113 #1184: ボタンを押すと、取り込みの口へ、選んだものの指定を送る", async () => {
    const { requests } = await openOther({
      ingestable: rows,
      ingestPost: {
        cycle: { reason: "started", started: true },
        ingested: [],
        list_failed_repos: [],
        unresolved_sources: [],
      },
    });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(checkOf("取り込み元 3"));
    fireEvent.click(ingestBtn());
    await waitFor(() => expect(posts(requests, "ingest")).toHaveLength(1));
    expect(JSON.parse(posts(requests, "ingest")[0]?.body ?? "null")).toEqual({
      items: ["o/r#2", "o/r#3"],
    });
  });
  it("AC-114 #1184: 成立すると、作った課題へのリンクが出て、取り込めるものの一覧を読み直す", async () => {
    const { requests } = await openOther({
      ingestable: rows,
      ingestPost: {
        cycle: { reason: "started", started: true },
        ingested: [
          { challenge_id: "C-77", children: 0, external_key: "o/r#2" },
        ],
        list_failed_repos: [],
        unresolved_sources: [],
      },
    });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(ingestBtn());
    const done = await screen.findByTestId("ingest-done");
    expect(
      within(done)
        .getByRole("link", { name: "取り込み元 2" })
        .getAttribute("href"),
    ).toBe("#/a/alpha/challenges/C-77");
    await waitFor(() => expect(ingestCalls(requests)).toHaveLength(2));
    // 取り込んだ直後の読み直しは保持を使ってよい（取り込み済みかはサーバが毎回判定し直す。#1471）。
    expect(ingestCalls(requests)[1]?.url).not.toContain("refresh=true");
  });
  it("#799: 子を探せなかったリポジトリ・取り込み元があると、成立した後に、そこにある子が欠けうることを出す", async () => {
    await openOther({
      ingestable: rows,
      ingestPost: {
        cycle: { reason: "started", started: true },
        ingested: [
          { challenge_id: "C-77", children: 0, external_key: "o/r#2" },
        ],
        list_failed_repos: ["o/x"],
        unresolved_sources: ["s2"],
      },
    });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(ingestBtn());
    const done = await screen.findByTestId("ingest-done");
    const note = within(done).getByTestId("ingest-children-unchecked");
    expect(note.textContent).toContain("o/x");
    expect(note.textContent).toContain("s2");
  });
  it("#799: 全部を読めたときは、子が欠けうることを出さない", async () => {
    await openOther({
      ingestable: rows,
      ingestPost: {
        cycle: { reason: "started", started: true },
        ingested: [
          { challenge_id: "C-77", children: 0, external_key: "o/r#2" },
        ],
        list_failed_repos: [],
        unresolved_sources: [],
      },
    });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(ingestBtn());
    const done = await screen.findByTestId("ingest-done");
    expect(within(done).queryByTestId("ingest-children-unchecked")).toBeNull();
  });
  it("#1184: 成立後のリンクの題名が引けないとき、課題の ID を単独で出さない", async () => {
    await openOther({
      ingestable: rows,
      ingestPost: {
        cycle: { reason: "started", started: true },
        ingested: [
          { challenge_id: "C-77", children: 0, external_key: "o/r#unknown" },
        ],
        list_failed_repos: [],
        unresolved_sources: [],
      },
    });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(ingestBtn());
    const done = await screen.findByTestId("ingest-done");
    expect(
      within(done).getByRole("link", { name: "課題（C-77）" }),
    ).toBeTruthy();
  });
  it("AC-115 #1184: 取り込みの口が誤りを返すと、理由が出て、チェックは残る", async () => {
    await openOther({
      ingestable: rows,
      ingestPost: apiError(
        502,
        "upstream_unavailable",
        "上流を読めませんでした",
      ),
    });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(ingestBtn());
    expect(await screen.findByTestId("ingest-error")).toHaveTextContent(
      "上流を読めませんでした",
    );
    expect(checkOf("取り込み元 2")).toBeChecked();
    expect(screen.queryByTestId("ingest-done")).toBeNull();
  });
  it("#1184: 取り込みの口が 403 のとき、再読み込みの案内が出る", async () => {
    await openOther({
      ingestable: rows,
      ingestPost: apiError(403, "forbidden_origin", "拒否"),
    });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(ingestBtn());
    expect(await screen.findByTestId("ingest-error")).toHaveTextContent(
      RELOAD_TEXT,
    );
  });
  it("#1184: 送っている間は、ボタンを押せない（二度押しの防止）", async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => {
      release = r;
    });
    const slow = (async () => {
      await gate;
      return new Response(
        JSON.stringify({
          cycle: { reason: "started", started: true },
          ingested: [],
          list_failed_repos: [],
          unresolved_sources: [],
        }),
      );
    }) as unknown as FakeResponder;
    const { requests } = await openOther({
      ingestable: rows,
      ingestPost: slow,
    });
    await screen.findByTestId("ingestable-list");
    fireEvent.click(checkOf("取り込み元 2"));
    fireEvent.click(ingestBtn());
    await waitFor(() => expect(ingestBtn()).toBeDisabled());
    fireEvent.click(ingestBtn());
    await act(async () => {
      release();
    });
    expect(posts(requests, "ingest")).toHaveLength(1);
  });
});

describe("サイクルを止める・終わった理由（#806）", () => {
  const running = (stopRequested: boolean) => {
    const run = {
      active_runs: 1,
      budget_usd: 20,
      max_parallel_runs: 3,
      rounds: 1,
      spent_usd: 1,
      started_at: "2026-10-17T02:00:00Z",
      stop_requested: stopRequested,
      trigger: "ui",
      watching: [],
    };
    return {
      costs: [],
      last_ended_at: null,
      last_result: null,
      last_started_at: "2026-10-17T02:00:00Z",
      running: run,
      shared_budget: {
        halted_by: null,
        limit_usd: 300,
        reserved_usd: 0,
        spent_usd: 1,
      },
      sides: [
        {
          last_end_reason: null,
          last_ended_at: null,
          last_result: null,
          last_spent_usd: 0,
          last_started_at: "2026-10-17T02:00:00Z",
          running: run,
          side: "exec",
          state: "running",
        },
      ],
      state: "running",
    };
  };

  async function openRunning(extra: Record<string, unknown>) {
    window.location.hash = "#/a/alpha/other";
    installFakes({ ...setup({ cycle: "running" }), ...extra });
    render(<App />);
    await act(async () => {
      FakeEventSource.latest.open();
    });
    await screen.findByTestId("more-screen");
  }

  it("AC-135: 止める指示が出ているときは、ボタンを出さず、案内だけを出す", async () => {
    await openRunning({ [`${P}/cycle`]: running(true) });
    expect(await screen.findByTestId("cycle-stop-requested")).toHaveTextContent(
      "止める指示を出しました。いまの段が終わると止まります",
    );
    expect(
      screen.queryByRole("button", { name: "実行の側を止める" }),
    ).toBeNull();
  });

  it("AC-134: 止める口が誤りを返すと、理由を出す", async () => {
    await openRunning({
      [`${P}/cycle`]: running(false),
      [`POST ${P}/cycle/stop`]: apiError(500, "internal_error", "失敗した"),
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "実行の側を止める" }),
    );
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "実行の側を止められませんでした: 失敗した",
    );
  });

  it("AC-137: 終わった理由は、7 つの値それぞれに言葉がある", () => {
    const expected: Record<string, string> = {
      settled: "進められるものが無くなった",
      budget: "費用の上限に達した",
      stopped: "止めた",
      rate_limited: "利用上限に達した",
      stalled: "進まなくなった",
      error: "エラーで終わった",
      interrupted: "中断された",
    };
    expect(CYCLE_END_REASON_CODES.map((c) => cycleEndReasonText(c))).toEqual(
      CYCLE_END_REASON_CODES.map((c) => expected[c]),
    );
  });

  it("#798: 止まっているかもしれないときの案内は、止まったサイクルを片付けてから始める旨を伝える", async () => {
    await openOther({ stages: { plan: 1 }, cycle: "stale" });
    const note = (
      await screen.findByText("flywheel cycle --workspace '/w/alpha'")
    ).closest("p");
    expect(note).toHaveTextContent("止まったサイクルを片付けてから始めます");
    expect(note).toHaveTextContent("ターミナルで");
    expect(note).toHaveTextContent("この画面からは始められません");
  });
});
