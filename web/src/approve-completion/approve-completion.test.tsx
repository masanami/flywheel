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
import {
  type ApprovalSummary,
  CONDITIONS_AFTER_RELEASE_HEADINGS,
} from "../api/types.gen.ts";
import { COMPLETION_BUTTON_NOTE } from "../guidance.ts";
import {
  FakeEventSource,
  type FakeResponder,
  type Recorded,
  fixtures,
  installFakes,
  operationNotice,
} from "../testing/fakes.ts";
import { COMPLETION_CONFLICT_TEXT } from "./CompletionApproveControl.tsx";
import {
  HEAD_UNREADABLE_TEXT,
  HOLD_BUTTON_NOTE,
  NOT_AWAITING_COMPLETION_TEXT,
  usedText,
} from "./words.ts";

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok-123";
  document.head.append(m);
});
afterEach(() => {
  vi.unstubAllGlobals();
  document.head.innerHTML = "";
  window.location.hash = "";
  cleanup();
});

const BASE = "/api/v1/workspaces/alpha";
const APPROVAL = `${BASE}/challenges/C-1/approval`;
const APPROVE = `POST ${BASE}/challenges/C-1/approve`;

const STAGES = {
  actual: null,
  expected: null,
  figure: null,
  issues: null,
  issues_answer: null,
  non_goals: null,
};

function summary(over: Partial<ApprovalSummary> = {}): {
  approval: ApprovalSummary;
} {
  return {
    approval: {
      challenge_id: "C-1",
      completion_brief: null,
      conditions_after_release: [],
      conditions_after_release_heading: "",
      conflict_fixes: [],
      direct_completion: null,
      done_criteria: "完了条件の本文",
      kind: "completion",
      mergeability_note: "",
      other_pending_operations: [],
      pairs: [],
      provisional_ids: [],
      plan: null,
      spec_draft_answers: [],
      spec_path: null,
      releases: [],
      stages: STAGES,
      tasks: [],
      title: "題名",
      uses_integration: null,
      version: 3,
      ...over,
    },
  };
}

function task(id: string, over: Record<string, unknown> = {}) {
  return {
    artifacts: [],
    body: "",
    budget_impl_usd: 10,
    budget_review_usd: 2,
    delegate: null,
    depends_on: [],
    done_criteria: "",
    facts: {},
    id,
    landing: null,
    non_goals: [],
    operation: "",
    plan_version: 1,
    repo: "r",
    source_key: null,
    spent_usd: 3.5,
    status: "done",
    title: `タスク ${id}`,
    verification: null,
    ...over,
  };
}

interface Over {
  status?: string;
  actions?: string[];
  tasks?: ReturnType<typeof task>[];
  // 木（最新の版）に載せるタスクの ID。省略すると tasks の全部。
  treeTaskIds?: string[];
  challenge?: Record<string, unknown>;
  conflictFixes?: Record<string, unknown>[];
}

function showBody(o: Over = {}) {
  const status = o.status ?? "awaiting_completion_approval";
  const card = {
    context: null,
    headline: null,
    modifiers: [],
    next_human_actions: o.actions ?? ["approve_completion"],
    state: status,
  };
  const challenge = {
    created_at: "",
    dependencies: [],
    dependents: [],
    description: "説明",
    done_criteria: "完了条件",
    followup_of: null,
    headline: null,
    id: "C-1",
    improvement: null,
    integration_ref: null,
    priority: null,
    reporter: "me",
    chat_sessions: [],
    spec_cost_usd: 0,
    spec_rounds: [],
    spec_draft: null,
    status,
    status_label: "",
    title: "題名",
    updated_at: "",
    urgency: null,
    uses_integration: null,
    version: 3,
    ...o.challenge,
  };
  const tasks = o.tasks ?? [];
  return {
    card,
    challenge,
    body: {
      approvals: [],
      budget: { estimate_usd: null, limit_reason: null, limit_usd: null },
      card,
      challenge,
      conflict_fixes: o.conflictFixes ?? [],
      direct_completions: [],
      holds: [],
      observation_groups: [],
      operations: [],
      pairs: [],
      plans: [],
      runs: [],
      source_binding: null,
      request_document: null,
      requirement: null,
      slice_split: null,
      source_children: [],
      supervisor_actions: [],
      supervisor_hands_taken: {},
      survey: null,
      stages: STAGES,
      tasks,
      tree: {
        budget_usd: null,
        children: [],
        cost_usd: 0,
        dependencies: [],
        id: "C-1",
        next_human_actions: [],
        parent: null,
        status: "in_progress",
        status_label: "進行中",
        tasks: tasks
          .filter((t) => (o.treeTaskIds ?? [t.id]).includes(t.id))
          .map((t) => ({
            cost_usd: 0,
            depends_on: [],
            id: t.id,
            key: t.id,
            phase: "done",
            progress: null,
            status: "done",
            title: t.title,
          })),
        tasks_done: 0,
        tasks_total: tasks.filter((t) =>
          (o.treeTaskIds ?? [t.id]).includes(t.id),
        ).length,
        title: "題名",
        updated_at: "2026-11-01T00:00:00.000Z",
        uses_integration: null,
      },
      waiting: { prerequisites: [] },
    },
  };
}

// Over の値を、要約の応答に入る形（完了確認の値は要約 1 つで返る）へ写す。
// 木（最新の版）にあるタスクは木の状態、木に無い前の版の済みのタスクだけを並べる（core.CompletionTask と同じ規則）。
function approvalFromOver(o: Over): Partial<ApprovalSummary> {
  const inTree = (id: string) =>
    (o.treeTaskIds ?? (o.tasks ?? []).map((t) => t.id)).includes(id);
  return {
    conflict_fixes: (o.conflictFixes ??
      []) as unknown as ApprovalSummary["conflict_fixes"],
    tasks: (o.tasks ?? []).flatMap((t) =>
      inTree(t.id) || t.status === "done"
        ? [
            {
              budget_usd: t.budget_impl_usd + t.budget_review_usd,
              id: t.id,
              phase: "done",
              spent_usd: t.spent_usd,
              title: t.title,
            },
          ]
        : [],
    ),
    uses_integration:
      (o.challenge?.uses_integration as boolean | null | undefined) ?? null,
  };
}

function setup(o: Over = {}, extra: Record<string, unknown> = {}) {
  const f = fixtures();
  const s = showBody(o);
  f[`${BASE}/challenges`] = {
    challenges: [{ ...s.challenge, card: s.card }],
  };
  f[`${BASE}/challenges/C-1`] = s.body;
  return installFakes({
    ...f,
    [APPROVAL]: summary(approvalFromOver(o)),
    ...extra,
  });
}

async function open(): Promise<HTMLElement> {
  window.location.hash = "#/a/alpha/challenges/C-1";
  render(<App />);
  act(() => FakeEventSource.latest.open());
  return await screen.findByTestId("completion-approval");
}

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status });
// 箱の組と承認の要約の組がそろうまで承認は押せない。押せるようになるまで待って返す。
const button = async (m: HTMLElement) => {
  const b = await within(m).findByRole("button", { name: "承認" });
  await waitFor(() => expect((b as HTMLButtonElement).disabled).toBe(false));
  return b;
};

it("AC-5: 完了したら見えるものと実物の対が pairs の件数だけ出る", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({
        pairs: [
          {
            expected: { kind: "ui", scene: "s1", before: "b", after: "予想1" },
            actual: { scene: "s1", after: "実物1" },
          },
          {
            expected: { kind: "ui", scene: "s2", before: "b", after: "予想2" },
            actual: null,
          },
        ],
      }),
    },
  );
  const m = await open();
  const checks = within(m).getByTestId("completion-expected");
  expect(checks.textContent).toContain("期待する結果");
  expect(checks.querySelectorAll("[data-pair]")).toHaveLength(2);
  expect(checks.textContent).toContain("実物1");
});

it("AC-6: main マージの後に確かめる条件が出る。無ければ出さない", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({
        conditions_after_release: ["本番で画面に出る"],
        conditions_after_release_heading: "反映で満たされる条件:",
      }),
    },
  );
  const m = await open();
  const box = within(m).getByTestId("approval-conditions-after-release");
  expect(within(box).getByText("本番で画面に出る")).toBeTruthy();
  cleanup();
  setup();
  const m2 = await open();
  expect(
    within(m2).queryByTestId("approval-conditions-after-release"),
  ).toBeNull();
});

it("AC-7: main マージの操作ごとに対象とリンクが出る（http・https だけがリンク）", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({
        releases: [
          {
            approved_with_completion: true,
            excluded_note: null,
            excluded_reason: null,
            head_sha: "abc123",
            id: "O-1",
            merge_in: null,
            ref: "https://example.com/r/9",
            summary: "v1.0 を出す",
          },
          {
            approved_with_completion: false,
            excluded_note: null,
            excluded_reason: "head_unavailable",
            head_sha: null,
            id: "O-3",
            merge_in: null,
            ref: "javascript:alert(1)",
            summary: "別の反映",
          },
        ],
      }),
    },
  );
  const m = await open();
  const r1 = m.querySelector('[data-release="O-1"]') as HTMLElement;
  expect(r1.textContent).not.toContain("abc123");
  expect(within(r1).getByRole("link")).toHaveAttribute(
    "href",
    "https://example.com/r/9",
  );
  const r3 = m.querySelector('[data-release="O-3"]') as HTMLElement;
  expect(r3.textContent).toContain("javascript:alert(1)");
  expect(within(r3).queryByRole("link")).toBeNull();
});

it("main マージの操作の head（head_sha）が null のときは「先頭を読めません」が出て、あるときは出ない", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({
        releases: [
          {
            approved_with_completion: true,
            excluded_note: null,
            excluded_reason: null,
            head_sha: "abc123",
            id: "O-1",
            merge_in: null,
            ref: null,
            summary: "あり",
          },
          {
            approved_with_completion: false,
            excluded_note:
              "参照の PR の head を GitHub から取得できませんでした",
            excluded_reason: "head_unavailable",
            head_sha: null,
            id: "O-3",
            merge_in: null,
            ref: null,
            summary: "なし",
          },
        ],
      }),
    },
  );
  const m = await open();
  const r1 = m.querySelector('[data-release="O-1"]') as HTMLElement;
  const r3 = m.querySelector('[data-release="O-3"]') as HTMLElement;
  expect(r1.textContent).not.toContain("abc123");
  expect(r1.textContent).not.toContain(HEAD_UNREADABLE_TEXT);
  expect(r3.textContent).toContain(HEAD_UNREADABLE_TEXT);
  // 同時に承認されるかは、サーバの判定（approved_with_completion・excluded_note）のとおりに示す。
  expect(r1.textContent).toContain("承認すると");
  expect(r3.textContent).toContain("同時には承認されません");
  expect(r3.textContent).toContain("GitHub から取得できませんでした");
});

it("AC-10・AC-11: 同時には承認されない不可逆操作が出て、種類は語で、内部の値は出ない", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({
        other_pending_operations: [
          { id: "O-2", kind: "delete", summary: "古いデータ" },
        ],
      }),
    },
  );
  const m = await open();
  const row = within(m).getByTestId("completion-other-operations");
  expect(row.textContent).toContain("古いデータ");
  expect(row.textContent).toContain("削除");
  expect(row.textContent).not.toContain("delete");
});

it("AC-18・AC-19・AC-23 #927: 承認のボタンと、その説明の文が出て、コマンドの例は無い", async () => {
  setup();
  const m = await open();
  expect(await button(m)).toBeTruthy();
  expect(within(m).getByTestId("completion-button-note").textContent).toBe(
    COMPLETION_BUTTON_NOTE,
  );
  expect(m.textContent).not.toContain("flywheel");
});

it("AC-180 #995: 承認の応答の cycle.reason が no_work → 「いま進められるものが無いので、サイクルは始めていません。」が出る", async () => {
  setup(
    { challenge: { version: 7 } },
    {
      [APPROVAL]: summary({ version: 7 }),
      [APPROVE]: () =>
        json(200, {
          cycle: { reason: "no_work", started: false },
          notice: operationNotice(
            "「課題」の完了を承認しました。",
            "いま進められるものが無いので、サイクルは始めていません。",
          ),
        }),
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  const line = await screen.findByTestId("operation-text");
  expect(line.textContent).toBe(
    "「課題」の完了を承認しました。いま進められるものが無いので、サイクルは始めていません。",
  );
});

it("AC-20・AC-21・AC-24・AC-25・AC-33: ボタンは読んだ版を CSRF つきで 1 回だけ POST し、成功すると記録した旨と対話で行う旨が出る", async () => {
  const { requests } = setup(
    { challenge: { version: 7 } },
    {
      [APPROVAL]: summary({ version: 7 }),
      [APPROVE]: () =>
        json(200, {
          cycle: { reason: "started", started: true },
          notice: operationNotice(
            "「課題」の完了を承認しました。",
            "サイクルを始めました。",
          ),
        }),
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  const out = await screen.findByTestId("operation-text");
  expect(out.textContent).toBe(
    "「課題」の完了を承認しました。サイクルを始めました。",
  );
  const posts = requests.filter((r) => r.method === "POST");
  expect(posts).toHaveLength(1);
  expect(posts[0]?.url).toBe(`${BASE}/challenges/C-1/approve`);
  expect(posts[0]?.body).toBe(
    '{"version":7,"release_heads":{},"provisional_ids":[]}',
  );
  expect(posts[0]?.headers["X-Flywheel-CSRF"]).toBe("tok-123");
  // AC-33: GET と …/approve の POST だけ
  for (const r of requests) {
    if (r.method === "GET") continue;
    expect(r.method).toBe("POST");
    expect(r.url).toMatch(/\/challenges\/C-1\/approve$/);
  }
});

it("AC-26: 版の食い違いのとき、要約を読み直し、承認の要求は送り直さない。押し直すと新しい版を送る", async () => {
  let call = 0;
  const responder: FakeResponder = () => {
    call++;
    return call === 1
      ? json(409, { error: { code: "conflict", message: "版が違う" } })
      : json(200, {
          cycle: { reason: "started", started: true },
          notice: operationNotice(
            "「課題」の完了を承認しました。",
            "サイクルを始めました。",
          ),
        });
  };
  const reads = 0;
  const { requests } = setup();
  const s = showBody();
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const method = (init?.method ?? "GET").toUpperCase();
      const rec: Recorded = {
        url: String(input),
        method,
        headers: {},
        body: typeof init?.body === "string" ? init.body : null,
      };
      requests.push(rec);
      if (rec.url === APPROVAL) {
        // 版は、承認を 1 回送った後に変わる（読み直しの回数に頼らない）。
        const posted = requests.some((r) => r.method === "POST");
        return json(
          200,
          summary({
            version: posted ? 4 : 3,
            mergeability_note: posted ? "新しい条件" : "古い条件",
          }),
        );
      }
      if (method === "POST") return responder(rec);
      if (rec.url.includes("/provisional-decisions"))
        return json(200, { provisional_decisions: [] });
      const f = fixtures() as Record<string, unknown>;
      f[`${BASE}/challenges`] = {
        challenges: [{ ...s.challenge, card: s.card }],
      };
      f[`${BASE}/challenges/C-1`] = s.body;
      const b = f[rec.url];
      return b === undefined ? json(404, {}) : json(200, b);
    }),
  );
  const m = await open();
  fireEvent.click(await button(m));
  await within(m).findByText(/最新の要約を読み直しました/);
  await within(m).findByText(/新しい条件/);
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
  fireEvent.click(await button(m));
  await screen.findByTestId("operation-text");
  expect(
    requests.filter((r) => r.method === "POST").map((p) => p.body),
  ).toEqual([
    '{"version":3,"release_heads":{},"provisional_ids":[]}',
    '{"version":4,"release_heads":{},"provisional_ids":[]}',
  ]);
});

it("版の食い違いのとき、読み直しが終わるまでボタンは押せず、通知は読み直しの後に 1 つだけ出る", async () => {
  let release: () => void = () => {};
  const gate = new Promise<void>((r) => {
    release = r;
  });
  let reloading = false;
  const { requests } = setup();
  const s = showBody();
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init?: RequestInit) => {
      const method = (init?.method ?? "GET").toUpperCase();
      requests.push({
        url: String(input),
        method,
        headers: {},
        body: typeof init?.body === "string" ? init.body : null,
      });
      if (String(input) === APPROVAL) {
        // 承認を送った後の読み直しを止める。版はそこから変わる。
        const posted = requests.some((r) => r.method === "POST");
        if (posted) {
          reloading = true;
          await gate;
        }
        return json(
          200,
          summary({
            version: posted ? 4 : 3,
            mergeability_note: posted ? "新しい条件" : "古い条件",
          }),
        );
      }
      if (method === "POST") {
        return json(409, { error: { code: "conflict", message: "版が違う" } });
      }
      if (String(input).includes("/provisional-decisions"))
        return json(200, { provisional_decisions: [] });
      const f = fixtures() as Record<string, unknown>;
      f[`${BASE}/challenges`] = {
        challenges: [{ ...s.challenge, card: s.card }],
      };
      f[`${BASE}/challenges/C-1`] = s.body;
      const b = f[String(input)];
      return b === undefined ? json(404, {}) : json(200, b);
    }),
  );
  const m = await open();
  fireEvent.click(await button(m));
  // 読み直しが終わるまで: ボタンは押せず、どの通知も出ない
  await waitFor(() => expect(reloading).toBe(true));
  const b = await within(m).findByRole("button", { name: "承認" });
  expect((b as HTMLButtonElement).disabled).toBe(true);
  expect(within(m).queryByText(/最新の要約を読み直しました/)).toBeNull();
  expect(within(m).queryByText(/承認の対象が更新されました/)).toBeNull();
  release();
  // 読み直しが終わったら: 食い違いの通知だけが出て、ボタンは押せる
  await within(m).findByText(/新しい条件/);
  await within(m).findByText(/最新の要約を読み直しました/);
  expect((await button(m)) as HTMLButtonElement).toHaveProperty(
    "disabled",
    false,
  );
  expect(within(m).queryByText(/承認の対象が更新されました/)).toBeNull();
});

it("確定ボタンは、効くセレクタのある .approval-control で包まれている", async () => {
  setup();
  const m = await open();
  const b = await button(m);
  expect(b.parentElement?.classList.contains("approval-control")).toBe(true);
  expect(b.classList.contains("approval-control-confirm")).toBe(true);
});

it.each([
  ["403 forbidden_origin", 403, "forbidden_origin"],
  ["403 だけ", 403, "something"],
  ["forbidden_origin だけ", 400, "forbidden_origin"],
])(
  "403・forbidden_origin（%s）では再読み込みを促し、再送しない",
  async (_n, status, code) => {
    const { requests } = setup(
      {},
      { [APPROVE]: () => json(status, { error: { code, message: "拒否" } }) },
    );
    const m = await open();
    fireEvent.click(await button(m));
    await within(m).findByText(/再読み込み/);
    await new Promise((r) => setTimeout(r, 50));
    expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
  },
);

it.each([
  ["AC-27: 計画の承認待ち", { kind: "plan" }],
  ["AC-28: 何も待っていない", { kind: "none" }],
])("%s のとき、ボタンが出ず、完了確認待ちでない旨が出る", async (_n, over) => {
  setup({}, { [APPROVAL]: summary(over) });
  const m = await openNot();
  expect(within(m).queryByRole("button", { name: "承認" })).toBeNull();
});

async function openNot(): Promise<HTMLElement> {
  window.location.hash = "#/a/alpha/challenges/C-1";
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const d = await screen.findByTestId("challenge-detail");
  await within(d).findByText(NOT_AWAITING_COMPLETION_TEXT);
  return d;
}

it("要約の API が invalid_transition を返したときも、完了確認待ちでない旨を出す", async () => {
  setup(
    {},
    {
      [APPROVAL]: () =>
        json(409, { error: { code: "invalid_transition", message: "x" } }),
    },
  );
  const m = await openNot();
  expect(within(m).queryByRole("button", { name: "承認" })).toBeNull();
  await waitFor(() =>
    expect(m.textContent).toContain(NOT_AWAITING_COMPLETION_TEXT),
  );
});

it("要約の API が terminal_state を返したとき（完了した課題）も、完了確認待ちでない旨を出し、内部の英語の文は出ない", async () => {
  setup(
    {},
    {
      [APPROVAL]: () =>
        json(409, {
          error: {
            code: "terminal_state",
            message: "core: challenge is in a terminal state",
          },
        }),
    },
  );
  const m = await openNot();
  expect(within(m).queryByRole("button", { name: "承認" })).toBeNull();
  await waitFor(() =>
    expect(m.textContent).toContain(NOT_AWAITING_COMPLETION_TEXT),
  );
  expect(document.body.textContent).not.toContain("terminal state");
});

it("承認の口が terminal_state を返したとき、完了確認待ちでない旨を出し、内部の英語の文は出ない", async () => {
  setup(
    {},
    {
      [APPROVE]: () =>
        json(409, {
          error: {
            code: "terminal_state",
            message: "core: challenge is in a terminal state",
          },
        }),
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  await screen.findByText(NOT_AWAITING_COMPLETION_TEXT);
  expect(screen.queryByTestId("completion-approval")).toBeNull();
  expect(document.body.textContent).not.toContain("terminal state");
});

it("承認の口が invalid_transition を返したとき、完了確認待ちでない旨を出し、内部の英語の文は出ない", async () => {
  setup(
    {},
    {
      [APPROVE]: () =>
        json(409, {
          error: {
            code: "invalid_transition",
            message: "core: invalid transition",
          },
        }),
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  await screen.findByText(NOT_AWAITING_COMPLETION_TEXT);
  expect(screen.queryByTestId("completion-approval")).toBeNull();
  expect(document.body.textContent).not.toContain("invalid transition");
});

it("#1558: 課題の詳細の「あなたを待っているもの」には同じ部品の承認のボタンが出る（古い承認の画面へのリンクは出さない）", async () => {
  const { requests } = setup();
  window.location.hash = "#/a/alpha/challenges/C-1";
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const d = await screen.findByTestId("challenge-detail");
  expect(await within(d).findByRole("button", { name: "承認" })).toBeTruthy();
  expect(
    within(d).queryByRole("link", {
      name: "完了確認の画面を開く",
      hidden: true,
    }),
  ).toBeNull();
  expect(requests.some((r) => r.url === APPROVAL)).toBe(true);
});

it("#1582: 課題の詳細の完了確認の部品に、取り込みの可否・検証の後に入ったコミット・通したコンフリクトの解消が出る", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({
        mergeability_note: "競合はありません",
        conflict_fixes: [
          {
            at: "2026-11-01T00:00:00Z",
            files: ["a.go"],
            run_id: "R-1",
            target: "default_branch",
            task_id: null,
          },
        ],
        releases: [
          {
            approved_with_completion: true,
            excluded_note: null,
            excluded_reason: null,
            head_sha: "def456",
            id: "O-1",
            merge_in: {
              verified_head: "abc123",
              head: "def456",
              commits: ["def456"],
            },
            ref: null,
            summary: "出す",
          },
        ],
      } as unknown as Partial<ApprovalSummary>),
    },
  );
  window.location.hash = "#/a/alpha/challenges/C-1";
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const part = await screen.findByTestId("completion-approval");
  expect(within(part).getByTestId("approval-mergeability")).toHaveTextContent(
    "競合はありません",
  );
  const mergeIn = within(part).getByTestId("release-merge-in");
  expect(mergeIn).toHaveTextContent("検証の後にコミットが 1 件足されました");
  expect(mergeIn.textContent).not.toContain("abc123");
  expect(mergeIn.textContent).not.toContain("def456");
  expect(
    within(part).getByTestId("completion-targets").textContent,
  ).not.toContain("def456");
  expect(within(part).getByTestId("conflict-fixes")).toHaveTextContent("a.go");
});

it("親が直接行った完了: 成果物は http・https だけがリンクで、完了の検証を通っていない旨が出る。通常の完了では欄を出さない", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({
        direct_completion: {
          artifacts: [
            "https://example.com/a#1",
            "o/r#12",
            "javascript:alert(1)",
          ],
          created_at: "2026-11-05T01:02:03.004Z",
          note: "案 B を動かして確かめた",
        },
      }),
    },
  );
  const m = await open();
  const block = within(m).getByTestId("direct-completion");
  const link = within(block).getByRole("link");
  expect(link).toHaveAttribute("href", "https://example.com/a#1");
  expect(link).toHaveAttribute("rel", "noopener noreferrer");
  expect(within(block).getAllByRole("link")).toHaveLength(1);
  expect(within(block).getByText("javascript:alert(1)")).toBeTruthy();
  expect(block.textContent).toContain("完了の検証");
  cleanup();
  setup();
  const m2 = await open();
  expect(within(m2).queryByTestId("direct-completion")).toBeNull();
});

it("取り込みの可否の注記は、あるときだけ出す", async () => {
  setup({}, { [APPROVAL]: summary({ mergeability_note: "未確認" }) });
  const m = await open();
  expect(within(m).getByTestId("approval-mergeability").textContent).toContain(
    "未確認",
  );
  cleanup();
  setup();
  const m2 = await open();
  expect(within(m2).queryByTestId("approval-mergeability")).toBeNull();
});

it("main マージの後に確かめる条件の見出しは、サーバが返す見出しをそのまま出す", async () => {
  const [heading] = CONDITIONS_AFTER_RELEASE_HEADINGS;
  setup(
    {},
    {
      [APPROVAL]: summary({
        conditions_after_release: ["通知が届く"],
        conditions_after_release_heading: heading,
      }),
    },
  );
  const m = await open();
  const box = within(m).getByTestId("approval-conditions-after-release");
  expect(within(box).getByText(heading)).toBeTruthy();
});

it("開いた後の読み直しで版が変わると、更新された旨が出る", async () => {
  // n 回目の読み取りの版は n + 2 にする（呼び出しの順に頼らない）。
  let n = 0;
  setup({}, { [APPROVAL]: () => json(200, summary({ version: 2 + ++n })) });
  const m = await open();
  await button(m);
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await within(m).findByText(/承認の対象が更新されました/);
});

const fix = (over: Record<string, unknown> = {}) => ({
  at: "2026-11-20T14:12:00Z",
  files: ["runtime/internal/cli/ticket.go"],
  from_ref: "a",
  operation_id: null,
  run_id: "R-1",
  target: "integration",
  task_id: "T-1",
  to_ref: "b",
  ...over,
});

it("AC-126: 完了確認の部品に、通したコンフリクトの解消の件数と、宛先・直したファイルの名前が出る", async () => {
  setup({
    tasks: [task("T-1")],
    conflictFixes: [
      fix(),
      fix({
        run_id: "R-2",
        target: "release",
        task_id: null,
        operation_id: "O-1",
        files: ["a.go", "<b>.go"],
      }),
    ],
  });
  const m = await open();
  const box = within(m).getByTestId("conflict-fixes");
  // 承認の対象より前に出す
  expect(
    box.compareDocumentPosition(within(m).getByTestId("completion-targets")) &
      Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  expect(
    within(box).getByRole("heading", {
      level: 4,
      name: /通したコンフリクトの解消/,
    }).tagName,
  ).toBe("H4");
  expect(within(box).getByTestId("conflict-fixes-count").textContent).toBe("2");
  const rows = within(box).getAllByTestId("conflict-fix");
  expect(rows[0]?.textContent).toContain("統合先（タスク T-1）");
  expect(rows[0]?.textContent).toContain("runtime/internal/cli/ticket.go");
  expect(rows[1]?.textContent).toContain("マージ先");
  // 文字として出す（HTML として解釈しない）
  expect(rows[1]?.textContent).toContain("<b>.go");
  expect(rows[1]?.querySelector("b")).toBeNull();
});

it("AC-128: 通したコンフリクトの解消が 0 件なら、完了確認の部品に区画を出さない", async () => {
  setup();
  const m = await open();
  expect(within(m).queryByTestId("conflict-fixes")).toBeNull();
});

it("完了確認待ちでない要約は、読み直さず、承認待ちでない旨を出す", async () => {
  let reads = 0;
  setup(
    {},
    {
      [APPROVAL]: () => {
        reads++;
        return json(200, summary({ kind: "plan", version: 3 }));
      },
    },
  );
  window.location.hash = "#/a/alpha/challenges/C-1";
  render(<App />);
  act(() => FakeEventSource.latest.open());
  await screen.findByText(NOT_AWAITING_COMPLETION_TEXT);
  // 開いた時点の読み込みが落ち着いた後は、読み直しを繰り返さない。
  await act(() => new Promise((r) => setTimeout(r, 50)));
  const settled = reads;
  await act(() => new Promise((r) => setTimeout(r, 100)));
  expect(reads).toBe(settled);
});

it("② の本文に、① で見せた release ごとの head（取れなかったものは null）を添える", async () => {
  const { requests } = setup(
    { challenge: { version: 5 } },
    {
      [APPROVAL]: summary({
        version: 5,
        releases: [
          {
            approved_with_completion: true,
            excluded_note: null,
            excluded_reason: null,
            head_sha: "abc123",
            id: "O-1",
            merge_in: null,
            ref: null,
            summary: "あり",
          },
          {
            approved_with_completion: false,
            excluded_note: "x",
            excluded_reason: "head_unavailable",
            head_sha: null,
            id: "O-3",
            merge_in: null,
            ref: null,
            summary: "なし",
          },
        ],
      }),
      [APPROVE]: () =>
        json(200, {
          cycle: { reason: "started", started: true },
          notice: operationNotice(
            "「課題」の完了を承認しました。",
            "サイクルを始めました。",
          ),
        }),
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  await screen.findByTestId("operation-text");
  const posts = requests.filter((r) => r.method === "POST");
  expect(posts.map((p) => JSON.parse(p.body ?? ""))).toEqual([
    {
      version: 5,
      release_heads: { "O-1": "abc123", "O-3": null },
      provisional_ids: [],
    },
  ]);
});

it("#1546: 承認の応答に cycle.release_only があれば、main マージを始めた／始められなかったを 1 行で出す", async () => {
  setup(
    { challenge: { version: 7 } },
    {
      [APPROVAL]: summary({ version: 7 }),
      [APPROVE]: () =>
        json(200, {
          cycle: {
            reason: "disabled",
            started: false,
            release_only: { challenge_id: "C-1", started: true },
          },
          notice: operationNotice(
            "「課題」の完了を承認しました。",
            "承認した main マージを始めました。",
          ),
        }),
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  const line = await screen.findByTestId("operation-text");
  expect(line.textContent).toBe(
    "「課題」の完了を承認しました。承認した main マージを始めました。",
  );
  expect(line.textContent).not.toMatch(/反映/);
});

it("#1546: cycle.release_only.error があれば、main マージを始められなかった理由を出す", async () => {
  setup(
    { challenge: { version: 7 } },
    {
      [APPROVAL]: summary({ version: 7 }),
      [APPROVE]: () =>
        json(200, {
          cycle: {
            reason: "disabled",
            started: false,
            release_only: {
              challenge_id: "C-1",
              started: false,
              error: "config_invalid",
            },
          },
          notice: operationNotice("「課題」の完了を承認しました。", "", {
            warnings: [
              "承認した main マージを始められませんでした。（config_invalid）",
            ],
          }),
        }),
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  const warning = await screen.findByTestId("operation-warning");
  expect(warning.textContent).toBe(
    "承認した main マージを始められませんでした。（config_invalid）",
  );
  // 閉じるまで残す
  expect(screen.getByTestId("toast")).toHaveAttribute("data-sticky", "true");
});

// ---- #1558: 完了確認の本文・推奨・承認の対象（課題の詳細の頭で確かめる。あなた待ちの行も同じ部品） ----

const SHOW = `${BASE}/challenges/C-1`;
const verified = (id: string, verdict: string, reason: string) =>
  task(id, {
    verification: { at: "2026-11-01T00:00:00Z", reason, verdict },
  });
const release = (id: string, ref: string | null, head: string | null) => ({
  approved_with_completion: true,
  excluded_note: null,
  excluded_reason: null,
  head_sha: head,
  id,
  merge_in: null,
  ref,
  summary: `release ${id}`,
});

async function openBody(
  o: Over,
  sum: Partial<ApprovalSummary>,
  showOver: Record<string, unknown> = {},
  extra: Record<string, FakeResponder | unknown> = {},
) {
  const s = showBody(o);
  const r = setup(o, {
    [SHOW]: { ...s.body, ...showOver },
    [APPROVAL]: summary(sum),
    ...extra,
  });
  window.location.hash = "#/a/alpha/challenges/C-1";
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const d = await screen.findByTestId("challenge-detail");
  const body = await within(d).findByTestId("completion-approval");
  return { ...r, body };
}

it("#1558: 要旨・期待する結果・タスクごとの完了の検証の判定と理由・推奨・使った額と上限が出る", async () => {
  const { body } = await openBody(
    {
      tasks: [
        verified("T-1", "met", "全件一致した"),
        verified("T-2", "met", "差分は 0 件"),
      ],
      challenge: { headline: "x" },
    },
    {
      pairs: [
        {
          expected: {
            kind: "ui",
            scene: "料金表",
            before: "ずれる",
            after: "そろう",
          },
          actual: { scene: "料金表", after: "そろった" },
        },
      ],
      tasks: [
        {
          budget_usd: 12,
          id: "T-1",
          phase: "done",
          spent_usd: 3.5,
          title: "タスク T-1",
        },
        {
          budget_usd: 12,
          id: "T-2",
          phase: "done",
          spent_usd: 1.5,
          title: "タスク T-2",
        },
      ],
    },
    {
      card: { ...showBody({}).card, headline: "料金表を請求書とそろえる" },
      budget: { estimate_usd: null, limit_reason: null, limit_usd: 30 },
    },
  );
  expect(within(body).getByTestId("completion-headline").textContent).toBe(
    "料金表を請求書とそろえる",
  );
  expect(within(body).getByTestId("completion-expected").textContent).toContain(
    "そろった",
  );
  const v = within(body).getByTestId("completion-verification");
  expect(v.textContent).toContain("タスク T-1: 満たした（全件一致した）");
  expect(v.textContent).toContain("タスク T-2: 満たした（差分は 0 件）");
  expect(
    within(body).getByTestId("completion-recommendation").textContent,
  ).toContain("承認");
  // 課題の詳細の頭では、判断の箱の下端に課題全体の使った額を出すので、部品の中の使った額は出さない（#1777）。
  expect(within(body).queryByTestId("completion-budget")).toBeNull();
  expect(usedText(5, 30)).toBe("使った額 5 USD／上限 30 USD");
  expect(usedText(5, null)).toBe("使った額 5 USD");
});

it("#1558: 満たしていない検証が 1 つでもあれば推奨は「詳細を確かめる」。値の無い項目（検証・額・要旨）は出さない", async () => {
  const { body } = await openBody(
    {
      tasks: [
        verified("T-1", "met", "ok"),
        verified("T-2", "not_met", "足りない"),
      ],
    },
    {},
  );
  expect(
    within(body).getByTestId("completion-recommendation").textContent,
  ).toContain("詳細を確かめる");
  const { body: empty } = await (async () => {
    cleanup();
    return openBody({}, {});
  })();
  expect(within(empty).queryByTestId("completion-verification")).toBeNull();
  expect(within(empty).queryByTestId("completion-budget")).toBeNull();
  expect(within(empty).queryByTestId("completion-headline")).toBeNull();
  expect(within(empty).queryByTestId("completion-expected")).toBeNull();
});

it("#1558: PR が 1 つなら「承認すると PR #<番号> を main マージする」、2 つ以上なら全件、先頭を読めない PR は「先頭を読めません」", async () => {
  const { body } = await openBody(
    {},
    {
      releases: [
        release("O-1", "https://github.com/o/r/pull/412", "3f9c2ab7d41e"),
        release("O-2", "https://github.com/o/r/pull/413", null),
      ],
    },
  );
  const items = within(body)
    .getByTestId("completion-targets")
    .querySelectorAll("li");
  expect(items).toHaveLength(2);
  expect(items[0]?.textContent).toBe("承認すると PR #412 を main マージする");
  expect(items[1]?.textContent).toBe(
    "承認すると PR #413 を main マージする（先頭を読めません）",
  );
  expect(within(body).queryByTestId("completion-no-merge")).toBeNull();
});

it("#1558: PR の無い課題は「main マージはありません」。main に入って初めて満たす条件があれば見出しと一覧が出る", async () => {
  const { body } = await openBody(
    {},
    {
      conditions_after_release: ["本番の画面で確かめる"],
      conditions_after_release_heading: "main に入った後に確かめる条件",
    },
  );
  expect(within(body).getByTestId("completion-no-merge").textContent).toBe(
    "main マージはありません",
  );
  const c = within(body).getByTestId("approval-conditions-after-release");
  expect(c.textContent).toContain("main に入った後に確かめる条件");
  expect(c.textContent).toContain("本番の画面で確かめる");
});

it("#1558: 「承認」の 1 回で、読んだ版と release の先頭を添えて承認を POST し、承認した旨が出る（完了の承認と main マージの承認は 1 回）", async () => {
  const { requests, body } = await openBody(
    { challenge: { version: 7 } },
    {
      version: 7,
      releases: [release("O-1", "https://github.com/o/r/pull/412", "abc")],
    },
    {},
    {
      [APPROVE]: () =>
        json(200, {
          cycle: { reason: "started", started: true },
          notice: operationNotice(
            "「課題」の完了を承認しました。",
            "サイクルを始めました。",
          ),
        }),
    },
  );
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(0);
  fireEvent.click(within(body).getByRole("button", { name: "承認" }));
  const out = await screen.findByTestId("operation-text");
  expect(out.textContent).toContain("完了を承認しました。");
  const posts = requests.filter((r) => r.method === "POST");
  expect(posts).toHaveLength(1);
  expect(posts[0]?.body).toBe(
    '{"version":7,"release_heads":{"O-1":"abc"},"provisional_ids":[]}',
  );
});

it("#1558: 行を開いた後に版が変わっていて承認が conflict で拒まれたら、承認せずに最新の要約を読み直して知らせる", async () => {
  const { requests, body } = await openBody(
    {},
    { version: 3 },
    {},
    {
      [APPROVE]: () =>
        json(409, { error: { code: "conflict", message: "版が違う" } }),
    },
  );
  fireEvent.click(within(body).getByRole("button", { name: "承認" }));
  const alert = await screen.findByText(COMPLETION_CONFLICT_TEXT);
  expect(alert).toBeTruthy();
  expect(screen.queryByRole("status")).toBeNull();
  expect(requests.filter((r) => r.url === APPROVAL).length).toBeGreaterThan(1);
});

it("#1558: 承認の後に先頭が動いてもう一度完了確認に出た課題には「先頭が動いたため確かめ直しました」が出る。動いていなければ出ない", async () => {
  const { body } = await openBody(
    {},
    {},
    {
      approvals: [
        {
          actor: "a",
          channel: "ui",
          decided_at: "2026-11-01T00:00:00Z",
          decision: "approved",
          id: "A-1",
          kind: "completion",
          operation_id: null,
          reason: null,
          rejected_fields: null,
          relay_quote: null,
          relay_session: null,
          superseded_at: "2026-11-02T00:00:00Z",
          superseded_by: null,
          superseded_reason: "content_changed",
          target_version: 3,
          verification: "none",
          merge_in_verified_head: null,
        },
      ],
    },
  );
  expect(within(body).getByTestId("completion-head-moved").textContent).toBe(
    "先頭が動いたため確かめ直しました",
  );
  cleanup();
  const { body: plain } = await openBody({}, {});
  expect(within(plain).queryByTestId("completion-head-moved")).toBeNull();
});

it("#1574: 課題の詳細の頭の「差し戻す」は理由が空の間は押せず、版と理由を送り、止めなかった main マージを知らせる", async () => {
  const { body, requests } = await openBody(
    {},
    { version: 7 },
    {},
    {
      [`POST ${BASE}/challenges/C-1/reject`]: {
        cycle: { reason: "started", started: true },
        running_releases: ["OP-3"],
        withdrawn_releases: [],
        notice: operationNotice("「課題」の完了を差し戻しました。", "", {
          warnings: [
            "実行中の main マージ（OP-3）は止めていないため、マージされることがあります。",
          ],
        }),
      },
    },
  );
  const button = within(body).getByRole("button", { name: "差し戻す" });
  expect(button).toBeDisabled();
  fireEvent.change(
    within(body).getByRole("textbox", { name: "差し戻しの理由" }),
    { target: { value: "検証が足りない" } },
  );
  fireEvent.click(button);
  const note = await screen.findByTestId("operation-text");
  expect(note).toHaveTextContent("完了を差し戻しました。");
  expect(screen.getByTestId("operation-warning")).toHaveTextContent("OP-3");
  expect(screen.getByTestId("toast")).toHaveAttribute("data-sticky", "true");
  const post = requests.find((r) => r.method === "POST");
  expect(post?.url).toBe(`${BASE}/challenges/C-1/reject`);
  expect(JSON.parse(post?.body ?? "")).toEqual({
    version: 7,
    reason: "検証が足りない",
  });
});

const BRIEF = {
  changes: "料金表の丸めを直した。",
  verification: "[手順](https://example.com/x) のとおりに突き合わせた。",
  remaining: "# 過去の請求書は確かめていない。",
  recommendation: "check",
  recommendation_reason: "過去の請求書を確かめてほしい。",
};

it("#1576: 本文があれば本文 → 推奨（理由つき）→ 承認の対象 → ボタンの順に出て、規則の本文は「詳しく」に畳まれる", async () => {
  const { body } = await openBody(
    { tasks: [verified("T-1", "met", "全件一致した")] },
    { completion_brief: BRIEF },
    { card: { ...showBody({}).card, headline: "料金表をそろえる" } },
  );
  const brief = within(body).getByTestId("completion-brief");
  expect(brief.textContent).toContain(BRIEF.changes);
  const rec = within(body).getByTestId("completion-recommendation");
  expect(rec.textContent).toContain("確かめてから");
  expect(rec.textContent).toContain(BRIEF.recommendation_reason);
  const order = [
    brief,
    rec,
    within(body).getByTestId("completion-targets"),
    within(body).getByRole("button", { name: "承認" }),
  ];
  for (let i = 1; i < order.length; i++) {
    expect(
      (order[i - 1] as Node).compareDocumentPosition(order[i] as Node) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  }
  const details = within(body).getByTestId(
    "completion-details",
  ) as HTMLDetailsElement;
  expect(details.open).toBe(false);
  for (const id of ["completion-headline", "completion-verification"]) {
    expect(details.contains(within(body).getByTestId(id))).toBe(true);
  }
});

it("#1576: 本文は文字のまま出す（Markdown のリンク・見出しにしない）。残した点が無ければその欄を出さない", async () => {
  const { body } = await openBody({}, { completion_brief: BRIEF });
  const brief = within(body).getByTestId("completion-brief");
  expect(brief.textContent).toContain(BRIEF.verification);
  expect(brief.textContent).toContain(BRIEF.remaining);
  expect(within(brief).queryByRole("link")).toBeNull();
  expect(within(brief).queryAllByRole("heading", { level: 1 })).toHaveLength(0);
  cleanup();
  const { body: none } = await openBody(
    {},
    {
      completion_brief: {
        ...BRIEF,
        remaining: null,
        recommendation: "approve",
      },
    },
  );
  expect(
    within(none).getByTestId("completion-brief").textContent,
  ).not.toContain("残した点");
  expect(
    within(none).getByTestId("completion-recommendation").textContent,
  ).toContain("承認");
});

it("#1576: 本文が無ければ規則の本文と推奨がそのまま出て、畳まない", async () => {
  const { body } = await openBody(
    { tasks: [verified("T-1", "met", "全件一致した")] },
    {},
  );
  expect(within(body).queryByTestId("completion-brief")).toBeNull();
  expect(within(body).queryByTestId("completion-details")).toBeNull();
  expect(within(body).getByTestId("completion-verification")).toBeTruthy();
});

it("#1635: 取り消したタスクには「満たした」を求めず、残りがすべて満たしていれば推奨は「承認」", async () => {
  const { body } = await openBody(
    {
      tasks: [
        verified("T-1", "met", "ok"),
        task("T-2", { status: "cancelled" }),
      ],
    },
    {},
  );
  expect(
    within(body).getByTestId("completion-recommendation").textContent,
  ).toBe("推奨承認");
});

it("#1635: タスクがすべて取り消しなら、推奨は「詳細を確かめる」", async () => {
  const { body } = await openBody(
    { tasks: [task("T-1", { status: "cancelled" })] },
    {},
  );
  expect(
    within(body).getByTestId("completion-recommendation").textContent,
  ).toContain("詳細を確かめる");
});

it("#1635: 「先頭が動いた」はいちばん新しい置き換えの理由だけで決める（古い置き換えは見ない）", async () => {
  const superseded = (id: string, at: string, reason: string) => ({
    id,
    kind: "completion",
    superseded_at: at,
    superseded_reason: reason,
  });
  const { body } = await openBody(
    {},
    {},
    {
      approvals: [
        superseded("A-2", "2026-11-03T00:00:00Z", "not_mergeable"),
        superseded("A-1", "2026-11-02T00:00:00Z", "content_changed"),
      ],
    },
  );
  expect(within(body).queryByTestId("completion-head-moved")).toBeNull();
});

it("#1635: 課題の詳細の頭の完了確認は、課題の詳細をもう一度読まない", async () => {
  const { requests } = await openBody({}, {});
  const reads = (url: string) => requests.filter((r) => r.url === url).length;
  // 変化の合図で読み直す回数は同じ。完了確認の部品が課題の詳細を読めば、SHOW が APPROVAL より多くなる。
  expect(reads(APPROVAL)).toBeGreaterThan(0);
  expect(reads(SHOW)).toBe(reads(APPROVAL));
});

it("#1654: 「承認」の横に控えめな「完了だけ承認」が出て、押すと hold_release だけを添えて POST し、main マージが保留のままの旨が出る", async () => {
  const { requests, body } = await openBody(
    { challenge: { version: 7 } },
    {
      version: 7,
      releases: [release("O-1", "https://github.com/o/r/pull/412", "abc")],
    },
    {},
    {
      [APPROVE]: () =>
        json(200, {
          cycle: { reason: "started", started: true },
          notice: operationNotice(
            "「課題」の完了を承認しました。main マージは承認していないので、保留のまま残っています。",
            "サイクルを始めました。",
          ),
        }),
    },
  );
  expect(within(body).getByRole("button", { name: "承認" })).toBeTruthy();
  expect(within(body).getByTestId("completion-hold-note").textContent).toBe(
    HOLD_BUTTON_NOTE,
  );
  fireEvent.click(within(body).getByRole("button", { name: "完了だけ承認" }));
  const out = await screen.findByTestId("operation-text");
  expect(out.textContent).toContain("保留のまま残っています。");
  const posts = requests.filter((r) => r.method === "POST");
  expect(posts).toHaveLength(1);
  expect(posts[0]?.body).toBe(
    '{"version":7,"hold_release":true,"provisional_ids":[]}',
  );
});

it("#1654: 課題の詳細の頭にも 2 つのボタンが出て、「承認」は従来どおり hold_release を送らない", async () => {
  const { requests } = setup(
    { challenge: { version: 7 } },
    {
      [APPROVAL]: summary({ version: 7 }),
      [APPROVE]: () =>
        json(200, {
          cycle: { reason: "started", started: true },
          notice: operationNotice(
            "「課題」の完了を承認しました。",
            "サイクルを始めました。",
          ),
        }),
    },
  );
  window.location.hash = "#/a/alpha/challenges/C-1";
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const d = await screen.findByTestId("challenge-detail");
  expect(
    await within(d).findByRole("button", { name: "完了だけ承認" }),
  ).toBeTruthy();
  fireEvent.click(within(d).getByRole("button", { name: "承認" }));
  await screen.findByTestId("operation-text");
  const posts = requests.filter((r) => r.method === "POST");
  expect(posts).toHaveLength(1);
  expect(posts[0]?.body).toBe(
    '{"version":7,"release_heads":{},"provisional_ids":[]}',
  );
});

// #1761: 完了確認の「承認」は主のボタン。「完了だけ承認」は主にしない。
it("完了確認の「承認」は主のボタンの印を持ち、「完了だけ承認」は持たない", async () => {
  setup();
  const m = await open();
  expect(await button(m)).toHaveClass("primary");
  expect(within(m).getByTestId("completion-approve-hold")).not.toHaveClass(
    "primary",
  );
});

// ---- 押した場所の反応（送っています・✓・失敗。docs/features/operation-feedback.md 機能要件 2・3・6）----

function held() {
  let release: (r: Response) => void = () => {};
  const p = new Promise<Response>((res) => {
    release = res;
  });
  return { respond: (() => p) as unknown as FakeResponder, release };
}
const okApproved = (done: string) =>
  json(200, {
    cycle: { reason: "started", started: true },
    notice: operationNotice(done, "サイクルを始めました。"),
  });

it.each([
  ["承認", "承認", "✓ 承認しました"],
  ["完了だけ承認", "完了だけ承認", "✓ 完了だけ承認しました"],
])(
  "完了確認の「%s」: 応答が返るまで押したボタンが「送っています」で、2 回押しても要求は 1 回。受け付けたら操作ごとの ✓ に変わる",
  async (_n, name, accepted) => {
    const g = held();
    const { requests } = setup(
      { challenge: { version: 7 } },
      { [APPROVAL]: summary({ version: 7 }), [APPROVE]: g.respond },
    );
    const m = await open();
    const b = await within(m).findByRole("button", { name });
    fireEvent.click(b);
    fireEvent.click(b);
    expect(b).toHaveTextContent("送っています");
    expect(b).toBeDisabled();
    expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
    await act(async () => {
      g.release(okApproved("「課題」の完了を承認しました。"));
    });
    expect(await within(m).findByTestId("decision-accepted")).toHaveTextContent(
      accepted,
    );
    expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
  },
);

it("完了確認の「差し戻し」: 押したボタンが「送っています」になり、失敗したら元の文字に戻り、理由の欄の文は残る", async () => {
  const g = held();
  const { requests } = setup(
    { challenge: { version: 7 } },
    {
      [APPROVAL]: summary({ version: 7 }),
      [`POST ${BASE}/challenges/C-1/reject`]: g.respond,
    },
  );
  const m = await open();
  const box = await within(m).findByTestId("reject-control");
  fireEvent.change(within(box).getByRole("textbox"), {
    target: { value: "直してほしい" },
  });
  fireEvent.click(within(box).getByRole("button"));
  fireEvent.click(within(box).getByRole("button"));
  expect(within(box).getByRole("button")).toHaveTextContent("送っています");
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
  await act(async () => {
    g.release(
      json(500, { error: { code: "internal", message: "失敗しました" } }),
    );
  });
  expect(await within(m).findByRole("alert")).toHaveTextContent("失敗しました");
  expect(within(box).getByRole("button")).toHaveTextContent("差し戻す");
  expect(within(box).getByRole("button")).toBeEnabled();
  expect(within(box).getByRole("textbox")).toHaveValue("直してほしい");
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
});

it("課題の詳細: 送っている間と ✓ の間に読み直した内容から完了確認の待ちが消えても、同じ場所に残り、2 秒の後に読み直した内容へ替わる", async () => {
  const g = held();
  let gone = false;
  const open0 = showBody().body;
  const closed = showBody({ actions: [] }).body;
  setup(
    { challenge: { version: 7 } },
    {
      [APPROVAL]: summary({ version: 7 }),
      [APPROVE]: g.respond,
      [`${BASE}/challenges/C-1`]: () => json(200, gone ? closed : open0),
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  gone = true;
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await act(async () => {});
  // 読み直した内容にこの待ちが無くても、送っている表示は同じ場所に残る
  expect(screen.getByTestId("completion-approval")).toBeTruthy();
  expect(
    within(screen.getByTestId("completion-approval")).getByRole("button", {
      name: "送っています",
    }),
  ).toBeDisabled();
  vi.useFakeTimers();
  try {
    await act(async () => {
      g.release(okApproved("「課題」の完了を承認しました。"));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(screen.getByTestId("decision-accepted")).toHaveTextContent(
      "✓ 承認しました",
    );
    await act(() => vi.advanceTimersByTimeAsync(1999));
    expect(screen.getByTestId("decision-accepted")).toBeTruthy();
    await act(() => vi.advanceTimersByTimeAsync(1));
    expect(screen.queryByTestId("decision-accepted")).toBeNull();
    expect(screen.queryByTestId("completion-approval")).toBeNull();
  } finally {
    vi.useRealTimers();
  }
});

it("完了確認の失敗が分かった時に画面を移っていれば、「「X」の完了を承認できませんでした。（理由）」が右下に出て残る", async () => {
  const g = held();
  setup(
    { challenge: { version: 7 } },
    { [APPROVAL]: summary({ version: 7 }), [APPROVE]: g.respond },
  );
  const m = await open();
  fireEvent.click(await button(m));
  window.location.hash = "#/a/alpha/other";
  await waitFor(() =>
    expect(screen.queryByTestId("completion-approval")).toBeNull(),
  );
  await act(async () => {
    g.release(json(500, { error: { code: "internal", message: "壊れた" } }));
  });
  const t = await screen.findByTestId("operation-text");
  expect(t.textContent).toMatch(
    /^「.+」の完了を承認できませんでした。（壊れた）$/,
  );
});

it("完了確認の「差し戻し」を受け付けたら、「✓ 差し戻しました」になる", async () => {
  const g = held();
  setup(
    { challenge: { version: 7 } },
    {
      [APPROVAL]: summary({ version: 7 }),
      [`POST ${BASE}/challenges/C-1/reject`]: g.respond,
    },
  );
  const m = await open();
  const box = await within(m).findByTestId("reject-control");
  fireEvent.change(within(box).getByRole("textbox"), {
    target: { value: "直してほしい" },
  });
  fireEvent.click(within(box).getByRole("button"));
  await act(async () => {
    g.release(
      json(200, {
        cycle: { reason: "started", started: true },
        notice: operationNotice("「課題」の完了を差し戻しました。"),
      }),
    );
  });
  expect(await within(m).findByTestId("decision-accepted")).toHaveTextContent(
    "✓ 差し戻しました",
  );
});

// ---- 「この課題で代わりに決めたこと」の箱（仕様 §9・決定 15・16・22） ----

const DECISIONS = `${BASE}/provisional-decisions?all=true&challenge_id=C-1`;
const CORRECT = (id: string) =>
  `POST ${BASE}/provisional-decisions/${id}/correct`;

function pd(id: string, over: Record<string, unknown> = {}) {
  return {
    alternatives: [],
    basis: [],
    by_recommendation: false,
    challenge_id: "C-1",
    challenge_status: "awaiting_completion_approval",
    challenge_title: "題名",
    confirmed_at: null,
    confirmed_method: null,
    confirmed_quote: null,
    confirmed_route: null,
    confirmed_session: null,
    correction_challenge_id: null,
    correction_effect: null,
    correction_text: null,
    decision: `${id} の決めたこと`,
    id,
    kind: "answer",
    question_index: 0,
    questions: [`${id} の問い`],
    reason: "",
    recorded_at: `2026-12-1${id.slice(-1)}T00:00:00.000Z`,
    review_class: "review",
    status: "pending",
    summary: `${id} の要約`,
    supervisor_action_id: 1,
    task_id: null,
    ...over,
  };
}

const approveBtn = (m: HTMLElement) =>
  within(m).getByRole("button", { name: "承認" }) as HTMLButtonElement;
const holdBtn = (m: HTMLElement) =>
  within(m).getByRole("button", {
    name: "完了だけ承認",
  }) as HTMLButtonElement;

const REVIEW2 = [
  pd("PD-1", {
    reason: "PD-1 の理由",
    alternatives: ["PD-1 の別案"],
    basis: [{ path: "docs/a.md", locator: "§1" }],
  }),
  pd("PD-2"),
  pd("PD-3", { review_class: "record_only", summary: "記録だけの要約" }),
];

it("箱: 見出しの N・1 件 1 行の要約・記録だけのものの件数が出て、行を開くと理由とほかの案が見え、記録が無い欄は無い旨が出る（AC-d2013ea7・AC-372aae69・AC-465d11ee）", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({ provisional_ids: ["PD-1", "PD-2"] }),
      [DECISIONS]: { provisional_decisions: REVIEW2 },
    },
  );
  const m = await open();
  const box = await within(m).findByTestId("decisions-box");
  expect(within(box).getByTestId("decisions-box-heading").textContent).toBe(
    "この課題で代わりに決めたこと: 2 件",
  );
  const rows = within(box).getAllByTestId("decision-row");
  expect(rows.map((r) => r.getAttribute("data-decision-id"))).toEqual([
    "PD-1",
    "PD-2",
  ]);
  expect(
    within(rows[0] as HTMLElement).getByTestId("decision-summary").textContent,
  ).toBe("PD-1 の要約");
  expect(
    within(box).getByTestId("decision-record-only-count").textContent,
  ).toBe("記録だけのもの: 1 件");
  // 開く前は理由もほかの案も見えない
  expect(within(box).queryByText("PD-1 の理由")).toBeNull();
  fireEvent.click(
    within(rows[0] as HTMLElement).getByRole("button", { name: "PD-1 の中身" }),
  );
  expect(within(box).getByText("PD-1 の理由")).toBeTruthy();
  expect(within(box).getByText("PD-1 の別案")).toBeTruthy();
  // 記録が無い行は、無い旨が出る
  fireEvent.click(
    within(rows[1] as HTMLElement).getByRole("button", { name: "PD-2 の中身" }),
  );
  expect(within(box).getByText("理由の記録はありません")).toBeTruthy();
  expect(within(box).getByText("ほかの案の記録はありません")).toBeTruthy();
  // 記録だけのものは、開くと中身が見え、「直す」は無い
  expect(within(box).queryByText("記録だけの要約")).toBeNull();
  fireEvent.click(
    within(within(box).getByTestId("decision-record-only")).getByRole(
      "button",
      {
        name: "開く",
      },
    ),
  );
  expect(within(box).getByText("記録だけの要約")).toBeTruthy();
  expect(within(box).getAllByRole("button", { name: "直す" })).toHaveLength(2);
});

it("箱: 承認のボタンの近くに「上の N 件も認めたことになります」が出て、承認の要求に箱の組を provisional_ids として添える（AC-d62ab2be）", async () => {
  const { requests } = setup(
    {},
    {
      [APPROVAL]: summary({ provisional_ids: ["PD-1", "PD-2"] }),
      [DECISIONS]: { provisional_decisions: REVIEW2 },
      [APPROVE]: () =>
        json(200, {
          notice: operationNotice("「課題」の完了を承認しました。"),
        }),
    },
  );
  const m = await open();
  const b = await button(m);
  expect(within(m).getByTestId("completion-confirm-note").textContent).toBe(
    "完了を承認すると、上の 2 件も認めたことになります。",
  );
  fireEvent.click(b);
  await screen.findByTestId("operation-text");
  const post = requests.find((r) => r.method === "POST");
  expect(JSON.parse(post?.body ?? "").provisional_ids).toEqual([
    "PD-1",
    "PD-2",
  ]);
});

it("箱: 見てほしいものも記録だけのものも 0 件なら、箱も「認めたことになります」の文も出ない", async () => {
  setup({}, { [APPROVAL]: summary() });
  const m = await open();
  await button(m);
  expect(within(m).queryByTestId("decisions-box")).toBeNull();
  expect(within(m).queryByTestId("completion-confirm-note")).toBeNull();
});

it("箱: 記録だけのものだけがあるときは、見出しは 0 件・件数が出て、「認めたことになります」の文は出ない", async () => {
  setup(
    {},
    {
      [DECISIONS]: {
        provisional_decisions: [pd("PD-3", { review_class: "record_only" })],
      },
    },
  );
  const m = await open();
  const box = await within(m).findByTestId("decisions-box");
  expect(within(box).getByTestId("decisions-box-heading").textContent).toBe(
    "この課題で代わりに決めたこと: 0 件",
  );
  expect(within(m).queryByTestId("completion-confirm-note")).toBeNull();
});

it("箱: 書きかけの直しがある間は承認と「完了だけ承認」が押せず理由が出る。取り消すと解け、空白だけの文は送れない（AC-bdc7763e）", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({ provisional_ids: ["PD-1", "PD-2"] }),
      [DECISIONS]: { provisional_decisions: REVIEW2 },
    },
  );
  const m = await open();
  await button(m);
  const row = within(m)
    .getAllByTestId("decision-row")
    .find((r) => r.getAttribute("data-decision-id") === "PD-1") as HTMLElement;
  fireEvent.click(within(row).getByRole("button", { name: "直す" }));
  // 空の欄を開いただけでは、書きかけではない。空白だけの文は送れない。
  fireEvent.change(within(row).getByLabelText("直しの文"), {
    target: { value: "   " },
  });
  expect(approveBtn(m).disabled).toBe(false);
  expect(
    (
      within(row).getByRole("button", {
        name: "この直しを送る",
      }) as HTMLButtonElement
    ).disabled,
  ).toBe(true);
  fireEvent.change(within(row).getByLabelText("直しの文"), {
    target: { value: "丸めを四捨五入にしたい" },
  });
  expect(approveBtn(m).disabled).toBe(true);
  expect(holdBtn(m).disabled).toBe(true);
  expect(within(m).getByTestId("completion-blocked-draft").textContent).toBe(
    "書きかけの直しがあります。送るか、取り消してください。",
  );
  fireEvent.click(within(row).getByRole("button", { name: "直すのをやめる" }));
  expect(approveBtn(m).disabled).toBe(false);
  expect(within(m).queryByTestId("completion-blocked-draft")).toBeNull();
});

it("箱: 箱の組と承認の要約の組が違う間は承認と「完了だけ承認」が押せず、読み直してそろうと押せる（AC-d9808099 の画面側）", async () => {
  // 要約の組は、test が合図するまで PD-1 だけ（箱は PD-1・PD-2）。
  let fixed = false;
  const { requests } = setup(
    {},
    {
      [APPROVAL]: () =>
        json(
          200,
          summary({ provisional_ids: fixed ? ["PD-1", "PD-2"] : ["PD-1"] }),
        ),
      [DECISIONS]: { provisional_decisions: REVIEW2 },
    },
  );
  const m = await open();
  await within(m).findByTestId("completion-blocked-unsynced");
  expect(approveBtn(m).disabled).toBe(true);
  expect(holdBtn(m).disabled).toBe(true);
  // 違ったまま、読み直しを重ねても押せない
  await new Promise((r) => setTimeout(r, 50));
  expect(approveBtn(m).disabled).toBe(true);
  // 要約の組が箱の組に追いつき、読み直されるとそろって押せる
  fixed = true;
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() => expect(approveBtn(m).disabled).toBe(false));
  expect(holdBtn(m).disabled).toBe(false);
  expect(within(m).queryByTestId("completion-blocked-unsynced")).toBeNull();
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(0);
});

it("箱: 箱を読めていない間は承認が押せない", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({ provisional_ids: ["PD-1"] }),
      [DECISIONS]: () =>
        json(500, { error: { code: "internal", message: "失敗" } }),
    },
  );
  const m = await open();
  await within(m).findByTestId("completion-blocked-unsynced");
  expect(approveBtn(m).disabled).toBe(true);
  expect(holdBtn(m).disabled).toBe(true);
});

it("箱: 承認が 409 になると読み直して増えた分が見え、自動では承認をやり直さない", async () => {
  let grown = false;
  const { requests } = setup(
    {},
    {
      [APPROVAL]: () =>
        json(
          200,
          summary({
            version: grown ? 4 : 3,
            provisional_ids: grown ? ["PD-1", "PD-2"] : ["PD-1"],
          }),
        ),
      [DECISIONS]: () =>
        json(200, {
          provisional_decisions: grown
            ? [REVIEW2[0], REVIEW2[1]]
            : [REVIEW2[0]],
        }),
      [APPROVE]: () => {
        grown = true;
        return json(409, { error: { code: "conflict", message: "変わった" } });
      },
    },
  );
  const m = await open();
  fireEvent.click(await button(m));
  await within(m).findByText("PD-2 の要約");
  expect(within(m).getByTestId("decisions-box-heading").textContent).toBe(
    "この課題で代わりに決めたこと: 2 件",
  );
  await new Promise((r) => setTimeout(r, 50));
  expect(requests.filter((r) => r.method === "POST")).toHaveLength(1);
  // 押し直すと、増えた分を含む組を送る
  expect(requests.filter((r) => r.method === "POST")[0]?.body).toContain(
    '"provisional_ids":["PD-1"]',
  );
});

it("箱: 1 件直した後も箱が残り、残りの行を続けて直せる。承認の要約が誤りになっても読め、最後の 1 件を直した後も箱が残る（AC-86c03bef・AC-4eb68a9d）", async () => {
  const state: Record<string, Record<string, unknown>> = {
    "PD-1": pd("PD-1"),
    "PD-2": pd("PD-2"),
  };
  let dead = false;
  const approvalReads = { dead: 0 };
  const correctOf = (id: string) => () => {
    dead = true;
    state[id] = pd(id, {
      status: "corrected",
      correction_effect: "replan",
      correction_text: "直しの文",
      challenge_status: "classified",
    });
    return json(200, { provisional_decision: state[id] });
  };
  setup(
    {},
    {
      [APPROVAL]: () => {
        if (dead) approvalReads.dead++;
        return dead
          ? json(409, {
              error: {
                code: "invalid_transition",
                message: "承認待ちではない",
              },
            })
          : json(200, summary({ provisional_ids: ["PD-1", "PD-2"] }));
      },
      [DECISIONS]: () =>
        json(200, { provisional_decisions: Object.values(state) }),
      [CORRECT("PD-1")]: correctOf("PD-1"),
      [CORRECT("PD-2")]: correctOf("PD-2"),
    },
  );
  const opened = await open();
  await button(opened);
  // 承認の部分が消えた後も箱を引けるよう、画面全体から探す。
  const m = document.body;
  const rowOf = (id: string) =>
    within(m)
      .getAllByTestId("decision-row")
      .find((r) => r.getAttribute("data-decision-id") === id) as HTMLElement;
  const fix = async (id: string) => {
    const row = rowOf(id);
    fireEvent.click(within(row).getByRole("button", { name: "直す" }));
    fireEvent.change(within(row).getByLabelText("直しの文"), {
      target: { value: "直したい" },
    });
    fireEvent.click(
      within(row).getByRole("button", { name: "この直しを送る" }),
    );
    await within(rowOf(id)).findByTestId("decision-outcome");
  };
  await fix("PD-1");
  // サーバの変更の通知で、承認の要約が読み直される
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  expect(
    within(rowOf("PD-1")).getByTestId("decision-outcome").textContent,
  ).toContain("計画を作り直します");
  // 計画を作り直すので、完了確認には後でもう一度進む旨が出る
  expect(within(m).getByTestId("decisions-box-replan")).toBeTruthy();
  // 承認の要約が実際に誤りを返し、完了確認の承認が消える（古い承認のボタンは残らない）
  await waitFor(() => expect(approvalReads.dead).toBeGreaterThan(0));
  await within(m).findByText(NOT_AWAITING_COMPLETION_TEXT);
  expect(within(m).queryByRole("button", { name: "承認" })).toBeNull();
  // 承認の要約が誤りを返すようになっても、残りの行が読め、続けて直せる
  await waitFor(() =>
    expect(within(m).getByTestId("decisions-box-heading").textContent).toBe(
      "この課題で代わりに決めたこと: 1 件",
    ),
  );
  expect(
    within(rowOf("PD-2")).getByRole("button", { name: "直す" }),
  ).toBeTruthy();
  await fix("PD-2");
  // 最後の 1 件を直した後も、箱と直した行の結果が残る
  expect(within(m).getByTestId("decisions-box")).toBeTruthy();
  expect(within(rowOf("PD-2")).getByTestId("decision-outcome")).toBeTruthy();
  expect(within(m).getByTestId("decisions-box-heading").textContent).toBe(
    "この課題で代わりに決めたこと: 0 件",
  );
});

it("箱: 直せない状態の課題の直しは断られた理由が行に出て、書いた文が残る（AC-7cba367a）", async () => {
  setup(
    {},
    {
      [APPROVAL]: summary({ provisional_ids: ["PD-1", "PD-2"] }),
      [DECISIONS]: { provisional_decisions: REVIEW2 },
      [CORRECT("PD-1")]: () =>
        json(409, {
          error: {
            code: "invalid_transition",
            message: "C-1 は対応待ちです。先に保留へ答えてください",
          },
        }),
    },
  );
  const m = await open();
  await button(m);
  const row = within(m)
    .getAllByTestId("decision-row")
    .find((r) => r.getAttribute("data-decision-id") === "PD-1") as HTMLElement;
  fireEvent.click(within(row).getByRole("button", { name: "直す" }));
  fireEvent.change(within(row).getByLabelText("直しの文"), {
    target: { value: "期限を変えたい" },
  });
  fireEvent.click(within(row).getByRole("button", { name: "この直しを送る" }));
  await within(row).findByTestId("decision-error");
  expect(within(row).getByTestId("decision-error").textContent).toContain(
    "対応待ち",
  );
  expect(
    (within(row).getByLabelText("直しの文") as HTMLTextAreaElement).value,
  ).toBe("期限を変えたい");
});

it("箱: 一度読めた後の読み直しが失敗したら、組が同じでも承認が押せなくなる", async () => {
  let fail = false;
  setup(
    {},
    {
      [APPROVAL]: summary({ provisional_ids: ["PD-1", "PD-2"] }),
      [DECISIONS]: () =>
        fail
          ? json(500, { error: { code: "internal", message: "失敗" } })
          : json(200, { provisional_decisions: REVIEW2 }),
    },
  );
  const m = await open();
  await button(m);
  fail = true;
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() => expect(approveBtn(m).disabled).toBe(true));
});

it("箱: 別の経路で確かめられて消えた行の書きかけでは、承認が詰まらない", async () => {
  let confirmed = false;
  setup(
    {},
    {
      [APPROVAL]: () =>
        json(
          200,
          summary({ provisional_ids: confirmed ? ["PD-2"] : ["PD-1", "PD-2"] }),
        ),
      [DECISIONS]: () =>
        json(200, {
          provisional_decisions: confirmed
            ? [{ ...REVIEW2[0], status: "confirmed" }, REVIEW2[1]]
            : REVIEW2,
        }),
    },
  );
  const m = await open();
  await button(m);
  const row = within(m)
    .getAllByTestId("decision-row")
    .find((r) => r.getAttribute("data-decision-id") === "PD-1") as HTMLElement;
  fireEvent.click(within(row).getByRole("button", { name: "直す" }));
  fireEvent.change(within(row).getByLabelText("直しの文"), {
    target: { value: "直したい" },
  });
  expect(approveBtn(m).disabled).toBe(true);
  confirmed = true;
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() => expect(approveBtn(m).disabled).toBe(false));
});
