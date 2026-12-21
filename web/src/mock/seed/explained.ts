// 「あなた待ち」の説明を持つ問いの種（`?mock=explained`）。監督役の説明の問い・用意した文の問い・説明の無い問いを 1 件ずつ持つ。
// 既定の件数・課題の並びは変えない（待ちの種に足すだけ）。
import type { Hold, HoldExplanation, HoldOption } from "../../api/types.gen.ts";
import { type MockWorkspace, iso, mk, taskHold } from "./helpers.ts";
import { specQuestionChallenge } from "./human-wait.ts";
import { waitingSeed } from "./waiting.ts";

const opts = (ids: string[]): HoldOption[] =>
  ids.map((id) => ({ id, label: id, description: "", button: true }));

// 長い検査のログ・実行の番号・ファイルの場所を含む、従来の問いの全文。
export const PROMOTION_LOG = Array.from(
  { length: 200 },
  (_, i) => `検査のログ ${i + 1} 行目`,
).join("\n");
export const PROMOTION_QUESTION = `main に入れる前の検査が落ちました。\n実行 20261218-123456-abcdef の出力: /var/tmp/flywheel/gate.log\n${PROMOTION_LOG}\n操作: fix・rerun・abort のどれかで答えます。`;

const PROMOTION_OPTIONS: HoldExplanation["options"] = [
  { id: "fix", label: "試験を直す", effect: "直してから検査をやり直す" },
  { id: "rerun", label: "もう一度検査する", effect: "直さずに回し直す" },
  { id: "abort", label: "やめる", effect: "main に入れるのを中止する" },
];

export const SUPERVISOR_EXPLANATION: HoldExplanation = {
  version: 1,
  source: "supervisor",
  prepared_reason: "",
  title: "main に入れる前の検査が、同じ試験で 2 回落ちました。どうしますか？",
  happened:
    "5 つの作業は終わっています。211 件の画面の試験のうち、対話の欄の幅を見る 1 件だけが落ちました。「もう一度検査する」を 1 回試しましたが、同じ所で止まりました。",
  assessment:
    "今回の変更が原因ではなさそうです。以前の別の課題でも、同じ数値で落ちています。",
  recommendation: {
    option_id: "fix",
    reason: "一度やり直しても、同じ所で落ちたためです。",
  },
  options: PROMOTION_OPTIONS,
};

export const PREPARED_EXPLANATION: HoldExplanation = {
  version: 1,
  source: "prepared",
  prepared_reason: "監督役を使わない設定のため、用意した文を出しています",
  title: "課題への問い",
  happened:
    "この課題の作業 6 件のうち 5 件は終わっています。変更の品質検査が落ちたため、作業を止めています。",
  assessment: "",
  recommendation: null,
  options: [
    {
      id: "fix",
      label: "試験を直す",
      effect: "落ちた原因を直してから検査をやり直す",
    },
    { id: "rerun", label: "もう一度検査する", effect: "直さずに回し直す" },
    {
      id: "abort",
      label: "やめる",
      effect: "この作業を中止し、失敗として終える",
    },
  ],
};

const explainedHold = (
  id: string,
  minutes: number,
  explanation: HoldExplanation | null,
  question: string,
  extra: Partial<Hold> = {},
): Hold => ({
  ...taskHold("T-1", iso(minutes), {
    scope: "challenge",
    task_id: null,
    hold_id: id,
    question,
    options: opts(["fix", "rerun", "abort"]),
    check: `check-${id}`,
    ...extra,
  }),
  explanation,
});

export function explainedSeed(
  ws: Record<string, MockWorkspace>,
): Record<string, MockWorkspace> {
  const out = waitingSeed(ws);
  const alpha = out.alpha;
  if (!alpha) throw new Error("alpha がありません");
  alpha.items = [
    ...alpha.items,
    mk("C-210", "検査が落ちた課題（監督役の説明）", "awaiting_human", {
      holds: [
        explainedHold("H-210", 25, SUPERVISOR_EXPLANATION, PROMOTION_QUESTION, {
          supervisor_findings: "検査のログを読んだ。落ちたのは 1 件。",
          supervisor_recommendation: "fix を勧める。",
        }),
      ],
    }),
    mk("C-211", "検査が落ちた課題（用意した文）", "awaiting_human", {
      holds: [
        explainedHold(
          "H-211",
          20,
          PREPARED_EXPLANATION,
          "変更の品質検査が落ちました。\nログ: /var/tmp/flywheel/quality.log",
        ),
      ],
    }),
    mk("C-212", "説明の無い問いの課題", "awaiting_human", {
      holds: [
        explainedHold(
          "H-212",
          15,
          null,
          "従来のとおりの問いです。どちらにしますか。",
        ),
      ],
    }),
  ];
  alpha.items.push(specSelectChallenge());
  // タスクに付いた説明つきの問い（タスクの詳細にも出す）。C-28 の T-44 は答え待ちのタスク。
  const c28 = alpha.items.find((i) => i.c.id === "C-28");
  if (!c28) throw new Error("C-28 がありません");
  c28.holds = [
    ...c28.holds,
    {
      ...explainedHold(
        "H-213",
        10,
        PREPARED_EXPLANATION,
        "タスクの品質検査が落ちました。\nログ: /var/tmp/flywheel/task-quality.log",
        { scope: "task", task_id: "T-44" },
      ),
    },
  ];
  return out;
}

// 説明を持つ下書きの問いの保留（問いごとに選んで答える。`?mock=explained` の C-214）。1 件目と 3 件目は読む文あり、2 件目は全文で出す問い。
export function specSelectChallenge() {
  const base = specQuestionChallenge();
  const spec = base.specDraft;
  if (spec === undefined || spec === null)
    throw new Error("下書きの記録がありません");
  const text = (n: number) => ({
    why: `なぜ ${n}: 取り消しの扱いを決めます`,
    now: `いま ${n}: まだ決まっていません`,
    recommended_reason: `おすすめの理由 ${n}`,
    options: [
      { name: `案 ${n}-A`, effect: `結果 ${n}-A`, decision_change: null },
      {
        name: `案 ${n}-B`,
        effect: `結果 ${n}-B`,
        decision_change:
          n === 1 ? "取り消しは待ちだけ、から全部へ変わります" : null,
      },
    ],
  });
  const q = (n: number, owner: boolean) => ({
    title: `題名 ${n}`,
    question: `全文の問い ${n}`,
    options: [{ label: `全文の案 ${n}-A` }, { label: `全文の案 ${n}-B` }],
    recommended: 2,
    reason: `全文の理由 ${n}`,
    owner_text: owner ? text(n) : null,
    owner_text_unused_reason: owner ? null : "なぜ決めるかが長すぎる",
  });
  const explanation: HoldExplanation = {
    version: 1,
    source: "prepared",
    prepared_reason: "用意した文を出しています",
    title: "題名 1（ほか2問）",
    happened: "仕様の下書きに、あなたに決めてほしい点が 3 件残りました。",
    assessment: "",
    recommendation: null,
    options: [
      {
        id: "answer",
        label: "推奨のまま進める",
        effect: "問いに、おすすめのとおり答えます",
      },
      {
        id: "proceed",
        label: "いまの下書きで計画へ進む",
        effect: "問いには答えずに進みます",
      },
      {
        id: "skip",
        label: "仕様の文書なしで計画する",
        effect: "仕様の文書を使いません",
      },
    ],
  };
  return {
    ...base,
    c: { ...base.c, id: "C-214", title: "問いごとに選べる下書き" },
    specDraft: {
      ...spec,
      path: ".flywheel/specs/c-214.md",
      questions: [q(1, true), q(2, false), q(3, true)],
    },
    holds: base.holds.map((h) => ({
      ...h,
      hold_id: "H-1",
      check: "seed-spec-select",
      explanation,
    })),
  };
}
