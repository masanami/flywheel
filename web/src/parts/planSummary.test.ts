import { expect, it } from "vitest";
import {
  FLOW_LABELS,
  HEAVY_FLOW_NAMES,
  STANDARD_FLOW_NAMES,
} from "../labels.ts";
import { openQuestionsOf, scaleLine, startLine } from "./planSummary.ts";

const tasks = (...flows: (string | null)[]) =>
  flows.map((f, i) => ({
    key: `t${i}`,
    title: `題${i}`,
    depends_on: [],
    flow_reason: null,
    planned_flow: f,
    phase: "next",
    source: null,
    budget_impl_usd: null,
    budget_review_usd: null,
  }));
const line = (limit: number | null, ...flows: (string | null)[]) =>
  startLine({ tasks: tasks(...flows), budget_limit_usd: limit }, false);

// AC-2066ba2c: 1 行の文の規則（仕様 1.2）。
it.each([
  [
    ["impl", "impl", "impl-codex"],
    122.5,
    "承認すると、3 件の作業（すべて標準の実装）を、上限 122.5 USD で始めます。",
  ],
  [
    ["ticket", "ticket-codex"],
    30,
    "承認すると、2 件の作業（すべて標準の実装）を、上限 30 USD で始めます。",
  ],
  [
    ["impl", "impl-heavy", "impl-heavy-codex"],
    10,
    "承認すると、3 件の作業（うち 2 件は重い実装）を、上限 10 USD で始めます。",
  ],
  [
    ["impl-heavy", "impl-heavy-codex"],
    10,
    "承認すると、2 件の作業（すべて重い実装）を、上限 10 USD で始めます。",
  ],
  [
    ["impl", "impl-minimal"],
    10,
    "承認すると、2 件の作業を、上限 10 USD で始めます。",
  ],
  [["impl", null], 10, "承認すると、2 件の作業を、上限 10 USD で始めます。"],
  [
    ["impl-heavy", "impl-minimal"],
    10,
    "承認すると、2 件の作業（うち 1 件は重い実装）を、上限 10 USD で始めます。",
  ],
  [
    ["impl"],
    10,
    "承認すると、1 件の作業（標準の実装）を、上限 10 USD で始めます。",
  ],
  [
    ["impl-heavy"],
    10,
    "承認すると、1 件の作業（重い実装）を、上限 10 USD で始めます。",
  ],
  [["impl-minimal"], 10, "承認すると、1 件の作業を、上限 10 USD で始めます。"],
  [[], 5, "承認すると、作業を、上限 5 USD で始めます。"],
  [
    ["impl", "impl"],
    null,
    "承認すると、2 件の作業（すべて標準の実装）を始めます。費用の上限は未設定です。",
  ],
  [[], null, "承認すると、作業を始めます。費用の上限は未設定です。"],
  [
    ["impl"],
    0.1 + 0.2,
    "承認すると、1 件の作業（標準の実装）を、上限 0.3 USD で始めます。",
  ],
  [
    ["impl"],
    12.345,
    "承認すると、1 件の作業（標準の実装）を、上限 12.35 USD で始めます。",
  ],
  [
    ["impl"],
    7.1,
    "承認すると、1 件の作業（標準の実装）を、上限 7.1 USD で始めます。",
  ],
])("AC-2066ba2c: %j・上限 %j の 1 行の文", (flows, limit, expected) => {
  expect(line(limit, ...flows)).toBe(expected);
});

it("AC-2066ba2c: 提案は「採用すると、」で始まる。計画が無いときは作業の件数を言わない", () => {
  expect(startLine({ tasks: tasks("impl"), budget_limit_usd: 3 }, true)).toBe(
    "採用すると、1 件の作業（標準の実装）を、上限 3 USD で始めます。",
  );
  expect(startLine(null, false)).toBe(
    "承認すると、作業を始めます。費用の上限は未設定です。",
  );
});

it("標準・重いに数えるフローの名前は、フローの名前の表（FLOW_LABELS）と食い違わない", () => {
  for (const n of STANDARD_FLOW_NAMES)
    expect(FLOW_LABELS[n]).toMatch(/^標準の実装/);
  for (const n of HEAVY_FLOW_NAMES) expect(FLOW_LABELS[n]).toMatch(/^重い実装/);
  for (const [n, l] of Object.entries(FLOW_LABELS)) {
    expect(STANDARD_FLOW_NAMES.includes(n)).toBe(
      l.startsWith("標準の実装") && !n.includes("claude-review"),
    );
    expect(HEAVY_FLOW_NAMES.includes(n)).toBe(l.startsWith("重い実装"));
  }
});

it("openQuestionsOf は答えが無い問いだけを論点の順に返す", () => {
  const q = (number: number, answered: boolean) => ({
    number,
    question: `q${number}`,
    recommended: 1,
    options: [],
    answer: answered
      ? { choice: 1, label: "x", recommended: true, text: null }
      : null,
  });
  const got = openQuestionsOf({
    topics: [
      { title: "A", decision: "", questions: [q(1, true), q(2, false)] },
      { title: "B", decision: "", questions: [q(3, false)] },
    ],
  });
  expect(got.map((g) => g.q.number)).toEqual([2, 3]);
  expect(openQuestionsOf(null)).toEqual([]);
});

// AC-249fb59b・AC-b9d1ce7d: 規模の 1 行の規則（仕様 1.8）。
const scale = (
  limit: number | null,
  version: number,
  ...flows: (string | null)[]
) => scaleLine({ tasks: tasks(...flows), budget_limit_usd: limit, version });

it.each([
  [["impl", "impl"], 67.5, 1, "2 件の作業・すべて標準の実装・上限 67.5 USD"],
  [
    ["impl", "impl-codex", "impl"],
    100,
    1,
    "3 件の作業・すべて標準の実装・上限 100 USD",
  ],
  [
    ["impl-heavy", "impl", "impl"],
    30,
    1,
    "3 件の作業・うち 1 件は重い実装・上限 30 USD",
  ],
  [
    ["impl-heavy", "impl-heavy-codex"],
    99.99,
    1,
    "2 件の作業・すべて重い実装・上限 99.99 USD",
  ],
  [["impl"], 10, 1, "1 件の作業・標準の実装・上限 10 USD"],
  [["impl-heavy"], 10, 1, "1 件の作業・重い実装・上限 10 USD"],
  [["impl-minimal", "impl"], 10, 1, "2 件の作業・上限 10 USD"],
  [["impl", null], 10, 1, "2 件の作業・上限 10 USD"],
  [[], 5, 1, "上限 5 USD"],
  [[], null, 1, "費用の上限は未設定"],
  [
    ["impl", "impl"],
    null,
    1,
    "2 件の作業・すべて標準の実装・費用の上限は未設定",
  ],
  [
    ["impl", "impl"],
    190,
    2,
    "残り 2 件の作業・すべて標準の実装・上限 190 USD（済んだ分を含む）",
  ],
  [
    ["impl", "impl"],
    null,
    2,
    "残り 2 件の作業・すべて標準の実装・費用の上限は未設定",
  ],
  [
    ["impl"],
    122.5,
    3,
    "残り 1 件の作業・標準の実装・上限 122.5 USD（済んだ分を含む）",
  ],
])(
  "AC-249fb59b・AC-b9d1ce7d: 規模の 1 行 %j・上限 %j・計画の版 %j",
  (flows, limit, version, expected) => {
    expect(scale(limit, version, ...flows)).toBe(expected);
  },
);

it("規模の 1 行: 計画が無いときは上限の部分だけ", () => {
  expect(scaleLine(null)).toBe("費用の上限は未設定");
});
