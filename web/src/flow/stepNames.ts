import { STEP_LABELS } from "../labels.ts";

// フローのステップの識別を、図の節点へ写す対応表（1 つだけ）。
// 名前の表は labels.ts の STEP_LABELS を土台にし、ここは「どの識別がどの節点になるか」だけを持つ。
// 表に無い識別（同期・Linux の CI など細かいもの）は図に出さない。
export const DIAGRAM_STEPS = [
  "implement",
  "quality",
  "fix",
  "publish",
  "ci",
  "review",
  "respond",
  "land",
] as const;

export type DiagramStep = (typeof DIAGRAM_STEPS)[number];

export const STEP_TO_NODE: Readonly<Record<string, DiagramStep>> = {
  implement: "implement",
  quality: "quality",
  // PR の前のセルフレビューは品質検査の位置、その指摘の修正は修正の位置に置く
  "self-review": "quality",
  "self-review-fix": "fix",
  fix: "fix",
  publish: "publish",
  ci: "ci",
  review: "review",
  "review-human": "review",
  respond: "respond",
  land: "land",
  merge: "land",
  "human-merge": "land",
};

// 節点の画面の名前。STEP_LABELS にある名前をそのまま使い、無い 2 つだけここで決める。
const NODE_NAME_OVERRIDES: Partial<Record<DiagramStep, string>> = {
  review: "レビュー",
  land: "完了確認",
};

export function nodeName(node: DiagramStep): string {
  return NODE_NAME_OVERRIDES[node] ?? STEP_LABELS[node] ?? node;
}

// 識別を図の節点へ写す。表に無ければ null。
export function stepNode(step: string): DiagramStep | null {
  return Object.hasOwn(STEP_TO_NODE, step)
    ? (STEP_TO_NODE[step] ?? null)
    : null;
}

// 識別を画面の名前へ写す。表に無ければ null。
export function stepName(step: string): string | null {
  const n = stepNode(step);
  return n === null ? null : nodeName(n);
}

// 図を出すフロー（組み込みの ticket と ticket-light）。
export const DIAGRAM_FLOWS: readonly string[] = ["ticket", "ticket-light"];
