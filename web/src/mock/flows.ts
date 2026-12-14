// フローの一覧（GET …/flows）の偽の応答。値は架空のもの。
// alpha は主の AI が claude、beta は codex（同じ材料でも欄の振り分けが変わる）。それ以外は ctx.wsOf が本物と同じ失敗を返す。
// 欄の振り分け・札・派生元・使われ方・検査・系統樹の線が一通り出るように、システム 5 本とカスタム 5 本を置く。

import type { ApiClient } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type {
  FlowBenchmark,
  FlowCopyResponse,
  FlowDetailResponse,
  FlowListItem,
  FlowListResponse,
} from "../api/types.gen.ts";
import type { MockContext } from "./context.ts";
import { UNREADABLE_NAME, detailFor } from "./flowDetails.ts";

const PASS = {
  error_count: null,
  problems: [],
  status: "pass",
  unchecked_reason: null,
};

const item = (p: Partial<FlowListItem> & { name: string }): FlowListItem => ({
  benchmark: null,
  check: PASS,
  copyable: true,
  custom: false,
  derived: null,
  description: "",
  diff_summary: null,
  display_name: p.name,
  engine: "claude",
  purpose: "implement",
  usage: { state: "none", system_display_name: null },
  version: "0.2.0",
  ...p,
});

// 短い成績（デフォルトの組）。標準は終わった実行・同じ定義、簡略は途中、Tom 用の標準は定義を変える前。ほかは回したことが無い。
const benchmark = (p: Partial<FlowBenchmark> = {}): FlowBenchmark => ({
  before_definition_change: false,
  cost_per_trial_usd: 11.4,
  duration_seconds_per_trial: 3120,
  in_progress: false,
  passed: 8,
  run_id: "BM-2",
  trials: 10,
  ...p,
});

const SYSTEM: FlowListItem[] = [
  item({
    name: "ticket",
    benchmark: benchmark(),
    display_name: "標準",
    description: "分析・設計・実装・E2E・レビュー・品質ゲート・PR・マージ",
    usage: { state: "in_use", system_display_name: "標準" },
  }),
  item({
    name: "ticket-light",
    benchmark: benchmark({ in_progress: true, passed: 3, trials: 5 }),
    display_name: "簡略",
    description: "設計と E2E を省いた形",
  }),
  item({
    name: "ticket-codex",
    display_name: "標準（Codex）",
    description: "実装を Codex に任せる形",
    engine: "codex",
  }),
  item({
    name: "reflect",
    display_name: "既定ブランチへ入れる",
    description: "統合ブランチを既定ブランチへ上げる",
    purpose: "promote",
  }),
  item({
    name: "spec-draft",
    display_name: "仕様の下書き",
    description: "仕様の下書きを作る",
    purpose: "spec_draft",
  }),
];

const CUSTOM: FlowListItem[] = [
  item({
    name: "tom-standard",
    benchmark: benchmark({ before_definition_change: true, passed: 6 }),
    custom: true,
    display_name: "Tom 用の標準",
    description: "CI 待ちのステップを外した形",
    version: null,
    usage: { state: "selectable", system_display_name: null },
    derived: {
      changed_since_copy: false,
      display_name: "標準",
      found: true,
      hash_short: "a1b2c3d4",
      name: "ticket",
      readable: true,
      version: "0.2.0",
    },
    diff_summary: "外した: ci-wait",
  }),
  item({
    name: "tom-standard-2",
    custom: true,
    display_name: "Tom 用の標準 のコピー",
    version: null,
    derived: {
      changed_since_copy: null,
      display_name: "Tom 用の標準",
      found: true,
      hash_short: null,
      name: "tom-standard",
      readable: true,
      version: null,
    },
    diff_summary: "差なし",
  }),
  item({
    name: "tom-draft",
    custom: true,
    display_name: "設計の後に人が見る形（下書き）",
    version: null,
    check: {
      error_count: 2,
      problems: [
        {
          file: "flows/tom-draft/flow.yaml",
          line: 12,
          message: "未定義の行き先",
        },
        {
          file: "flows/tom-draft/flow.yaml",
          line: null,
          message: "上限が無い",
        },
      ],
      status: "errors",
      unchecked_reason: null,
    },
    usage: { state: "unusable", system_display_name: null },
    derived: {
      changed_since_copy: true,
      display_name: "Tom 用の標準",
      found: true,
      hash_short: "0f1e2d3c",
      name: "tom-standard",
      readable: true,
      version: null,
    },
    diff_summary: "足した: human-review／変えた: implement",
  }),
  item({
    name: "hand-made",
    custom: true,
    display_name: "手で置いたフロー",
    description: "複製を使わずに置いたもの",
    version: null,
  }),
  item({
    name: UNREADABLE_NAME,
    custom: true,
    display_name: "壊れた定義",
    version: null,
    purpose: null,
    engine: null,
    copyable: false,
    check: {
      error_count: 1,
      problems: [
        {
          file: "flows/broken-syntax.yaml",
          line: null,
          message: "構文として読めない",
        },
      ],
      status: "errors",
      unchecked_reason: null,
    },
    usage: { state: "unusable", system_display_name: null },
  }),
  item({
    name: "orphan",
    custom: true,
    display_name: "元が消えたフロー",
    version: null,
    derived: {
      changed_since_copy: null,
      display_name: "gone-flow",
      found: false,
      hash_short: null,
      name: "gone-flow",
      readable: false,
      version: null,
    },
    diff_summary: "派生元を読めません",
  }),
];

// 宣言の form: flow の委譲先の ID（alpha は 1 つ、beta は 0）。画面が出すコマンドの --connector の入り方を両方確かめられるようにする。
const CONNECTORS: Record<string, string[]> = { alpha: ["flow-runner"] };

// 複製の口の偽物。複製するたびに、カスタムの行を 1 つ足す（元の表示名 + 「 のコピー」「 のコピー 2」…）。置き場はこの偽のストアの中だけ。
export function flowsMock(
  ctx: MockContext,
): Pick<ApiClient, "flows" | "flowDetail" | "flowCopy"> {
  const copies: Record<string, FlowListItem[]> = {};
  const all = (name: string): FlowListItem[] => [
    ...(copies[name] ?? []),
    ...CUSTOM,
    ...SYSTEM,
  ];
  return {
    async flowDetail(name, flow): Promise<FlowDetailResponse> {
      await ctx.wait();
      ctx.wsOf(name);
      const found = all(name).find((f) => f.name === flow);
      if (!found)
        throw new ApiError("not_found", "そのフローはありません", 404);
      return structuredClone(detailFor(found, CONNECTORS[name] ?? []));
    },
    async flows(name): Promise<FlowListResponse> {
      await ctx.wait();
      ctx.wsOf(name);
      return structuredClone({
        flow_connectors: CONNECTORS[name] ?? [],
        flows: all(name),
        primary_engine: name === "beta" ? "codex" : "claude",
      });
    },
    async flowCopy(name, flow): Promise<FlowCopyResponse> {
      await ctx.wait();
      ctx.wsOf(name);
      const src = all(name).find((f) => f.name === flow);
      if (!src) throw new ApiError("not_found", "そのフローはありません", 404);
      if (!src.copyable)
        throw new ApiError("invalid_input", "このフローは複製できません", 400);
      const same = (copies[name] ?? []).filter(
        (f) => f.derived?.name === flow,
      ).length;
      const suffix = same === 0 ? " のコピー" : ` のコピー ${same + 1}`;
      const made = item({
        name: `${flow}-copy${same === 0 ? "" : `-${same + 1}`}`,
        custom: true,
        display_name: `${src.display_name}${suffix}`,
        version: null,
        purpose: src.purpose,
        engine: src.engine,
        derived: {
          changed_since_copy: false,
          display_name: src.display_name,
          found: true,
          hash_short: "5e6f7a8b",
          name: src.name,
          readable: true,
          version: src.version,
        },
        diff_summary: "差なし",
      });
      copies[name] = [made, ...(copies[name] ?? [])];
      return {
        commit: { commit: "0123abc", detail: null, outcome: "committed" },
        display_name: made.display_name,
        name: made.name,
        prompts_copied: 3,
        source: src.name,
      };
    },
  };
}
