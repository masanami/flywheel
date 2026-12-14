// フローの詳細（GET …/flows/{flow}）の偽の応答の材料。値は架空のもの。
// 「impl-heavy」だけは、実物の組み込みの定義から作った JSON（fixtures/flow-detail-impl-heavy.json。ステップが 30 を超える。
// internal/cli/flow_screen_fixture_test.go が、いまの実物と一致することを確かめる）を使い、ほかは小さな手作りの定義。
// 手作りの定義には、グラフと中身の欄が出し分ける材料（ひし形・戻り・上限が尽きたとき・条件つき・外せない線・複製の控え）を一通り入れる。

import type {
  FlowDetailResponse,
  FlowDetailStep,
  FlowListItem,
  FlowTarget,
  FlowTransition,
} from "../api/types.gen.ts";
import ticketDetail from "./fixtures/flow-detail-impl-heavy.json" with {
  type: "json",
};

const target = (
  to: string,
  to_kind: string,
  reason = "",
  extra: Partial<FlowTarget> = {},
): FlowTarget => ({
  exhausted: null,
  limit: null,
  reason,
  retry: 0,
  to,
  to_kind,
  ...extra,
});

const tr = (
  outcome: string,
  to: string,
  to_kind = "step",
  extra: Partial<FlowTransition> = {},
): FlowTransition => ({
  ...target(to, to_kind),
  outcome,
  ...extra,
});

const failTr = (outcome: string, reason: string): FlowTransition =>
  tr(outcome, "", "fail", { reason });

const step = (
  p: Partial<FlowDetailStep> & { id: string; kind: string },
): FlowDetailStep => ({
  agent: null,
  allow_pr_merge: null,
  budget_usd: null,
  condition: null,
  contract_kind: null,
  description: "",
  engine: "claude",
  locked: false,
  observe: null,
  prompt: null,
  quality_gate: false,
  run: null,
  select_value: "",
  subagents: [],
  timeout: null,
  timeout_seconds: null,
  transitions: [],
  ...p,
});

const prompt = (path: string, origin: string, text: string) => ({
  file: `/cache/${path}`,
  origin,
  path,
  text,
});

// 手作りの定義（分岐・戻り・上限が尽きたとき・条件つき・外せない線を一通り含む）。copied は、複製したフロー（プロンプトの出どころが複製で、控えがある）。
function handmade(
  copied: boolean,
): Pick<FlowDetailResponse, "limits" | "steps"> {
  const origin = copied ? "folder" : "builtin";
  return {
    limits: [{ name: "rework", value: 3 }],
    steps: [
      step({
        id: "prepare",
        kind: "command",
        run: "prepare",
        timeout: "2m0s",
        timeout_seconds: 120,
        transitions: [
          tr("ok", "route"),
          failTr("input_invalid", "input_invalid"),
        ],
      }),
      step({
        id: "route",
        kind: "select",
        select_value: "$steps.prepare.size",
        transitions: [tr("big", "design"), tr("small", "implement")],
      }),
      step({
        id: "design",
        kind: "llm",
        description: "大きな変更のときだけ、設計を書く",
        condition: "route（$steps.prepare.size）が big のとき",
        budget_usd: 3,
        timeout: "20m0s",
        timeout_seconds: 1200,
        agent: {
          file: "/plugin/agents/designer.md",
          name: "claude-harness:designer",
        },
        prompt: prompt(
          "prompts/design.md",
          origin,
          "# 設計\n\n設計を書いて返してください。\n",
        ),
        subagents: [
          {
            copy_file: copied ? "agents/designer.md" : null,
            file: "/plugin/agents/designer.md",
            name: "claude-harness:designer",
            via: "agent",
            with_key: null,
          },
        ],
        transitions: [tr("ok", "implement")],
      }),
      step({
        id: "implement",
        kind: "llm",
        budget_usd: 10,
        timeout: "1h0m0s",
        timeout_seconds: 3600,
        prompt: prompt(
          "prompts/implement.md",
          origin,
          "# 実装\n\n要件を読み、テストから書いて実装してください。\n",
        ),
        subagents: [
          {
            copy_file: null,
            file: null,
            name: "claude-harness:code-reviewer",
            via: "with",
            with_key: "reviewers",
          },
        ],
        transitions: [tr("pass", "quality"), failTr("failure", "quality_gate")],
      }),
      step({
        id: "quality",
        kind: "command",
        run: "quality-gate",
        quality_gate: true,
        timeout: "30m0s",
        timeout_seconds: 1800,
        transitions: [
          tr("pass", "publish"),
          tr("fail", "implement", "goto", {
            limit: { name: "rework", value: 3 },
            exhausted: target("review", "gate"),
          }),
          failTr("undeclared", "quality_gate_undeclared"),
        ],
      }),
      step({
        id: "publish",
        kind: "pull-request",
        locked: true,
        transitions: [tr("opened", "review")],
      }),
      step({
        id: "review",
        kind: "gate",
        locked: true,
        contract_kind: "review",
        transitions: [
          tr("ready", "merge"),
          tr("respond", "respond"),
          failTr("abort", "aborted_by_human"),
        ],
      }),
      step({
        id: "respond",
        kind: "llm",
        allow_pr_merge: true,
        budget_usd: 5,
        timeout: "45m0s",
        timeout_seconds: 2700,
        prompt: prompt(
          "prompts/respond.md",
          origin,
          "# 指摘への対応\n\n指摘を読み、直してください。\n",
        ),
        transitions: [tr("pushed", "quality"), tr("no_change", "review")],
      }),
      step({
        id: "merge",
        kind: "gate",
        locked: true,
        observe: "pr-state",
        transitions: [
          tr("merged", "", "done", { reason: "merged" }),
          failTr("closed", "pr_closed"),
        ],
      }),
    ],
  };
}

// 小さな定義（分岐も戻りも無い）。
const tiny = (): Pick<FlowDetailResponse, "limits" | "steps"> => ({
  limits: [],
  steps: [
    step({
      id: "start",
      kind: "command",
      run: "prepare",
      transitions: [tr("ok", "work")],
    }),
    step({
      id: "work",
      kind: "llm",
      budget_usd: 2,
      timeout: "10m0s",
      timeout_seconds: 600,
      prompt: prompt(
        "prompts/work.md",
        "builtin",
        "# 作業\n\n作業をしてください。\n",
      ),
      transitions: [tr("pass", "wait")],
    }),
    step({
      id: "wait",
      kind: "gate",
      contract_kind: "approval",
      transitions: [tr("approve", "", "done", { reason: "approved" })],
    }),
  ],
});

// 構文として読めない手作りの定義の内部の名前（偽の API の材料。画面はこの名前を知らない）。
export const UNREADABLE_NAME = "broken-syntax";

// 実物の定義から作った JSON の、フローの内部の名前（偽の API が実物の材料を当てる 1 か所だけで使う）。
export const REAL_NAME = ticketDetail.flow.name;

// 一覧の 1 行から詳細を作る。検査の結果と使われ方などの頭の値は、一覧の行と同じ（本物の API と同じく、詳細の flow は一覧の行の形）。
export function detailFor(
  f: FlowListItem,
  flowConnectors: string[] = [],
): FlowDetailResponse {
  if (f.name === UNREADABLE_NAME)
    return {
      check: f.check,
      definition_version: null,
      flow: f,
      flow_connectors: flowConnectors,
      limits: [],
      readable: false,
      steps: [],
    };
  if (f.name === REAL_NAME) {
    const real = structuredClone(ticketDetail) as unknown as FlowDetailResponse;
    return {
      ...real,
      check: f.check,
      flow: f,
      flow_connectors: flowConnectors,
    };
  }
  // 複製したフロー（派生元の記録があるもの）は、プロンプトの出どころが複製で、サブエージェントの控えを持つ。
  const body =
    f.derived !== null ? handmade(true) : f.custom ? tiny() : handmade(false);
  return {
    check: f.check,
    definition_version: null,
    flow: f,
    flow_connectors: flowConnectors,
    readable: true,
    ...body,
  };
}
