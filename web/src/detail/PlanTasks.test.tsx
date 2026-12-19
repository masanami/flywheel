import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { App } from "../App.tsx";
import type {
  PlanDetail,
  PlanDetailTask,
  ShowCardResponse,
  TreeTask,
} from "../api/types.gen.ts";
import { bodies, show } from "../testing/detailFixture.ts";
import { FakeEventSource, installFakes } from "../testing/fakes.ts";

afterEach(cleanup);

type Spec = [
  string,
  string[]?,
  {
    flow?: string | null;
    reason?: string | null;
    impl?: number | null;
    review?: number | null;
  }?,
];

// [題名, 前提の番号の並び, 任意の値]。key は番号の文字列（計画に書かれた順に 1 から）
const ptasks = (...rows: Spec[]): PlanDetailTask[] =>
  rows.map(([title, deps = [], o = {}], i) => ({
    budget_impl_usd: o.impl ?? null,
    budget_review_usd: o.review ?? null,
    depends_on: deps,
    flow_reason: o.reason ?? null,
    id: String(i + 1),
    key: String(i + 1),
    planned_flow: o.flow === undefined ? "impl" : o.flow,
    status: null,
    title,
  }));

const plan = (version: number, tasks: PlanDetailTask[]): PlanDetail => ({
  body: "本文",
  brief: null,
  created_at: "2026-11-01T00:00:00Z",
  spec: null,
  tasks,
  topics: [],
  version,
});

async function open(detail: ShowCardResponse) {
  window.location.hash = "#/a/alpha/challenges/C-1";
  installFakes(bodies(detail));
  render(<App />);
  act(() => FakeEventSource.latest.open());
  const root = await screen.findByTestId("challenge-detail");
  return within(root);
}

const awaiting = (
  tasks: PlanDetailTask[],
  over: Parameters<typeof show>[0] = {},
) =>
  show({
    challenge: { status: "awaiting_plan_approval" },
    plans: [plan(1, tasks)],
    ...over,
  });

const PARALLEL = ptasks(
  ["表を作る"],
  ["書き込みを直す", ["1"]],
  ["読み込みを直す", ["1"], { flow: "impl-heavy" }],
  ["古い表を消す", ["3"], { flow: null }],
);

it("AC-a544af46: 承認を待つ計画のタスクの見出しの横に、1 → (2 3) → 4 の番号だけの進行図が出る", async () => {
  const r = await open(awaiting(PARALLEL));
  const d = r.getByTestId("plan-diagram");
  expect(d.textContent?.replace(/\s/g, "")).toBe("1→(23)→4");
  expect(r.getByRole("heading", { name: /計画のタスク/ })).toBeInTheDocument();
});

it("AC-9c2a192c・AC-b6327518: まとまりの見出しは「最初」「1 の後」「2・3 の後」で、2 つ以上のまとまりにだけ並行の添え書きが出る", async () => {
  const r = await open(awaiting(PARALLEL));
  const groups = r.getAllByTestId("plan-group");
  expect(
    groups.map((g) => within(g).getByRole("heading").textContent?.trim()),
  ).toEqual(["最初", "1 の後 2 つを並行して進められる", "2・3 の後"]);
  expect(r.getAllByTestId("plan-group-parallel")).toHaveLength(1);
});

it("AC-1c295e35・AC-558564ab: 行に番号・題名・フローの札が出て、色がつくのは重い実装だけ。フローが無い行に札は無い", async () => {
  const r = await open(
    awaiting(
      ptasks(
        ["a"],
        ["b", [], { flow: "impl-heavy" }],
        ["c", [], { flow: "impl-heavy-codex" }],
        ["d", [], { flow: "impl-minimal" }],
        ["e", [], { flow: null }],
      ),
    ),
  );
  const rows = r.getAllByTestId("plan-task-row");
  const flowOf = (i: number) =>
    within(rows[i] as HTMLElement).queryByTestId("plan-task-flow");
  expect(flowOf(0)).toHaveTextContent("標準の実装（impl）");
  expect(flowOf(0)).not.toHaveAttribute("data-heavy");
  expect(flowOf(1)).toHaveAttribute("data-heavy", "true");
  expect(flowOf(2)).toHaveAttribute("data-heavy", "true");
  expect(flowOf(3)).not.toHaveAttribute("data-heavy");
  expect(flowOf(4)).toBeNull();
  expect(rows[1]).toHaveTextContent("b");
});

it("AC-cd49f87f: 直前のまとまりの全部を待つのではないタスクにだけ「3 だけを待つ」が出る", async () => {
  const only4 = ptasks(["a"], ["b", ["1"]], ["c", ["1"]], ["d", ["3"]]);
  const r = await open(awaiting(only4));
  const waits = r.getAllByTestId("plan-task-waits");
  expect(waits).toHaveLength(1);
  expect(waits[0]).toHaveTextContent("3 だけを待つ");
  expect(waits[0]?.closest("li")).toHaveAttribute("data-number", "4");
});

it("AC-80cbe2f3・AC-d8a16b61: 行を押すと理由と費用の枠が開き、別の行を開くと前の行が閉じる。値の無いものは出ない", async () => {
  const r = await open(
    awaiting(
      ptasks(
        ["a", [], { reason: "理由 A", impl: 8, review: 4 }],
        ["b", [], { impl: 2.5 }],
      ),
    ),
  );
  const toggles = r.getAllByTestId("plan-task-toggle");
  fireEvent.click(toggles[0] as HTMLElement);
  expect(toggles[0]).toHaveAttribute("aria-expanded", "true");
  expect(r.getByTestId("plan-task-reason")).toHaveTextContent("理由 A");
  expect(r.getByTestId("plan-task-budget-impl")).toHaveTextContent("8 USD");
  expect(r.getByTestId("plan-task-budget-review")).toHaveTextContent("4 USD");
  fireEvent.click(toggles[1] as HTMLElement);
  expect(toggles[0]).toHaveAttribute("aria-expanded", "false");
  expect(r.getAllByTestId("plan-task-body")).toHaveLength(1);
  expect(r.queryByTestId("plan-task-reason")).toBeNull();
  expect(r.queryByTestId("plan-task-budget-review")).toBeNull();
  expect(r.getByTestId("plan-task-budget-impl")).toHaveTextContent("2.5 USD");
  fireEvent.click(toggles[1] as HTMLElement);
  expect(r.queryByTestId("plan-task-body")).toBeNull();
});

it("AC-f1778752: 進行図の番号を押すとその行が開き、行の開閉のボタンへフォーカスが移る。読み上げの名前に番号と題名が入る", async () => {
  const r = await open(awaiting(PARALLEL));
  const btn = r.getByRole("button", { name: "3 読み込みを直す" });
  fireEvent.click(btn);
  const row = r.getAllByTestId("plan-task-row")[2] as HTMLElement;
  expect(row).toHaveAttribute("data-open", "true");
  expect(within(row).getByTestId("plan-task-toggle")).toHaveFocus();
});

it("AC-990d6754・AC-e6fd73b7: 4←1・3 の 4 を開くと、1 と 3 が一覧と進行図で青くなり、その行に「4 が待つ作業」が出る", async () => {
  const r = await open(
    awaiting(ptasks(["a"], ["b", ["1"]], ["c", ["1"]], ["d", ["1", "3"]])),
  );
  fireEvent.click(r.getByRole("button", { name: "4 d" }));
  const rows = r.getAllByTestId("plan-task-row");
  expect(rows.map((x) => x.getAttribute("data-awaited"))).toEqual([
    "true",
    null,
    "true",
    null,
  ]);
  const diag = r.getAllByTestId("plan-diagram-number");
  expect(diag.map((x) => x.getAttribute("data-awaited"))).toEqual([
    "true",
    null,
    "true",
    null,
  ]);
  const awaited = r.getAllByTestId("plan-task-awaited");
  expect(awaited).toHaveLength(2);
  expect(awaited[0]).toHaveTextContent("4 が待つ作業");
  fireEvent.click(r.getAllByTestId("plan-task-toggle")[3] as HTMLElement);
  expect(r.queryByTestId("plan-task-awaited")).toBeNull();
});

it("AC-5652bc7b: タスクが 1 つなら、進行図・縦線・まとまりの見出しは出ず、行だけが出る（開閉はできる）", async () => {
  const r = await open(awaiting(ptasks(["a", [], { reason: "理由" }])));
  expect(r.queryByTestId("plan-diagram")).toBeNull();
  expect(r.queryByTestId("plan-groups")).toBeNull();
  expect(r.queryByTestId("plan-group")).toBeNull();
  fireEvent.click(r.getByTestId("plan-task-toggle"));
  expect(r.getByTestId("plan-task-reason")).toBeInTheDocument();
});

it("AC-b0073481: 前提の課題があるときだけ「先に終わる必要がある課題」がリンク付きで出て、終わった前提には状態の言葉が添う", async () => {
  const dep = (id: string, satisfied: boolean) => ({
    challenge_id: id,
    satisfied,
    status: satisfied ? "done" : "in_progress",
    status_label: satisfied ? "完了" : "進行中",
    title: `課題 ${id}`,
  });
  const r = await open(
    awaiting(ptasks(["a"]), {
      tree: { dependencies: [dep("C-5", false), dep("C-12", true)] },
    }),
  );
  const line = r.getByTestId("plan-needs");
  expect(line).toHaveTextContent("先に終わる必要がある課題");
  const links = within(line).getAllByRole("link");
  expect(links.map((a) => a.getAttribute("href"))).toEqual([
    "#/a/alpha/challenges/C-5",
    "#/a/alpha/challenges/C-12",
  ]);
  expect(line).toHaveTextContent("課題 C-12 完了");
  expect(line).not.toHaveTextContent("課題 C-5 進行中");
});

it("前提の課題が 0 件なら「先に終わる必要がある課題」は出ない", async () => {
  const r = await open(awaiting(ptasks(["a"])));
  expect(r.queryByTestId("plan-needs")).toBeNull();
});

it("AC-3af55477・AC-23854184・AC-de3d7084: 統合先・細かい進み・不可逆操作が、いまと同じ条件でこの節の中に出る", async () => {
  const op = {
    id: "OP-1",
    kind: "merge",
    state: "pending",
    summary: "main へ入れる",
    ref: null,
  } as unknown as ShowCardResponse["operations"][number];
  const r = await open(
    awaiting(ptasks(["a"]), {
      tree: { uses_integration: true, progress: "waiting_human" },
      operations: [op],
    }),
  );
  const view = r.getByTestId("detail-tree-view");
  expect(within(view).getByTestId("detail-integration")).toHaveTextContent(
    "使う",
  );
  expect(within(view).getByTestId("challenge-progress")).toBeInTheDocument();
  expect(within(view).getByTestId("detail-operations")).toBeInTheDocument();
});

it("タスクが 1 つも無く不可逆操作だけがある課題では、不可逆操作の一覧だけが出る", async () => {
  const op = {
    id: "OP-1",
    kind: "merge",
    state: "pending",
    summary: "main へ入れる",
    ref: null,
  } as unknown as ShowCardResponse["operations"][number];
  const r = await open(show({ operations: [op] }));
  expect(r.getByTestId("detail-operations")).toBeInTheDocument();
  expect(r.queryByTestId("plan-tasks")).toBeNull();
});

const treeTask = (key: string, id: string, title: string): TreeTask =>
  ({
    activity: null,
    cost_usd: 0,
    depends_on: [],
    id,
    key,
    phase: "done",
    progress: null,
    status: null,
    title,
  }) as TreeTask;

const approvedTasks = ptasks(["古い a"]).map((t) => ({
  ...t,
  status: "done",
}));

it("AC-834cb895・AC-5feb7cf0: 作り直して承認を待つ課題では、新しい版のタスクが出て、前の版の状態が畳んだ「前の計画のタスク」で読める", async () => {
  const r = await open(
    show({
      challenge: { status: "awaiting_plan_approval" },
      approvals: [
        {
          actor: "me",
          channel: "ui",
          decided_at: "2026-11-01T00:00:00Z",
          decision: "approved",
          id: "AP-1",
          kind: "plan",
          merge_in_verified_head: null,
          operation_id: null,
          reason: null,
          rejected_fields: null,
          relay_quote: null,
          relay_session: null,
          superseded_at: null,
          superseded_by: null,
          superseded_reason: null,
          target_version: 3,
          verification: "none",
        },
      ],
      plans: [
        plan(1, approvedTasks),
        plan(2, ptasks(["新しい a"], ["新しい b", ["1"]])),
      ],
      tree: {
        tasks: [
          {
            ...treeTask("a", "T-371", "丸めの計算を直す"),
            progress: "verified",
          },
        ],
      },
    }),
  );
  const rows = r.getAllByTestId("plan-task-row");
  expect(rows.map((x) => x.textContent)).toEqual([
    expect.stringContaining("新しい a"),
    expect.stringContaining("新しい b"),
  ]);
  const prev = r.getByTestId("plan-previous-tasks") as HTMLDetailsElement;
  expect(prev.open).toBe(false);
  expect(within(prev).getByText("前の計画のタスク")).toBeInTheDocument();
  expect(within(prev).getByTestId("task-row")).toHaveTextContent("T-371");
  expect(within(prev).getByTestId("task-row")).toHaveTextContent(
    "丸めの計算を直す",
  );
  // 前の版のタスクの状態（区分の札・細かい進み）が節の中で読める
  expect(within(prev).getByTestId("task-row")).toHaveTextContent("完了");
  expect(within(prev).getByTestId("task-progress")).toHaveTextContent(
    "検証済み",
  );
});

it("承認を待たない課題では、いまの承認済みの版の表示のまま（計画のタスクの新しい節は出ない）", async () => {
  const r = await open(
    show({
      challenge: { status: "in_progress" },
      plans: [plan(1, ptasks(["a"]))],
      tree: { tasks: [treeTask("a", "T-1", "調べる")] },
    }),
  );
  expect(r.queryByTestId("plan-tasks")).toBeNull();
  expect(r.getByTestId("task-row")).toHaveTextContent("調べる");
});

it("承認前に版が増えただけ（承認済みの版が無い）なら、最新のタスクを「前の計画のタスク」に重ねて出さない", async () => {
  const r = await open(
    show({
      challenge: { status: "awaiting_plan_approval" },
      plans: [plan(1, ptasks(["古い a"])), plan(2, ptasks(["新しい a"]))],
      tree: { tasks: [treeTask("a", "T-1", "新しい a")] },
    }),
  );
  expect(r.queryByTestId("plan-previous-tasks")).toBeNull();
});

it("承認した後の課題でも、前提の課題があれば「先に終わる必要がある課題」が出る", async () => {
  const r = await open(
    show({
      challenge: { status: "in_progress" },
      tree: {
        tasks: [treeTask("a", "T-1", "調べる")],
        dependencies: [
          {
            challenge_id: "C-5",
            satisfied: false,
            status: "in_progress",
            status_label: "進行中",
            title: "課題 C-5",
          },
        ],
      },
    }),
  );
  expect(r.getByTestId("plan-needs")).toHaveTextContent("課題 C-5");
});

it("統合先が「使わない」のときに出て、未定（null）のときは出ない", async () => {
  const off = await open(
    awaiting(ptasks(["a"]), { tree: { uses_integration: false } }),
  );
  expect(off.getByTestId("detail-integration")).toHaveTextContent("使わない");
  cleanup();
  const unset = await open(
    awaiting(ptasks(["a"]), { tree: { uses_integration: null } }),
  );
  expect(unset.queryByTestId("detail-integration")).toBeNull();
});

it("細かい進みが無いときは札が出ず、不可逆操作が 0 件なら一覧も出ない", async () => {
  const r = await open(awaiting(ptasks(["a"]), { tree: { progress: null } }));
  expect(r.queryByTestId("challenge-progress")).toBeNull();
  expect(r.queryByTestId("detail-operations")).toBeNull();
});

it("前提の課題が 1 件のとき、1 行とリンク先が正しい", async () => {
  const r = await open(
    awaiting(ptasks(["a"]), {
      tree: {
        dependencies: [
          {
            challenge_id: "C-5",
            satisfied: false,
            status: "in_progress",
            status_label: "進行中",
            title: "課題 C-5",
          },
        ],
      },
    }),
  );
  const line = r.getByTestId("plan-needs");
  const links = within(line).getAllByRole("link");
  expect(links).toHaveLength(1);
  expect(links[0]).toHaveAttribute("href", "#/a/alpha/challenges/C-5");
  expect(line).toHaveTextContent("課題 C-5");
});
