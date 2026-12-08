import { expect, it } from "vitest";
import {
  ARTIFACT_KIND_CODES,
  CHALLENGE_PROGRESS_CODES,
  CONFLICT_FIX_TARGET_CODES,
  DELEGATE_STATE_CODES,
  DISCREPANCY_KIND_CODES,
  EXPECTED_KIND_CODES,
  HOLD_KIND_CODES,
  OPERATION_KIND_CODES,
  OPERATION_STATE_CODES,
  REQUESTED_KIND_CODES,
  STATUS_CODES,
  TASK_LANDING_CODES,
  TASK_PHASE_CODES,
  TASK_PROGRESS_CODES,
  VERDICT_CODES,
} from "./api/types.gen.ts";
import {
  ARTIFACT_KIND_LABELS,
  BUTTON_LABELS,
  CARD_STATES,
  CHALLENGE_PROGRESS_LABELS,
  CONFLICT_FIX_TARGET_LABELS,
  CYCLE_STATES,
  CYCLE_STATE_SHORT_LABELS,
  DELEGATE_STATE_LABELS,
  DISCREPANCY_KINDS,
  DISCREPANCY_LABELS,
  EXPECTED_KIND_LABELS,
  HOLD_KIND_HUMAN,
  HOLD_KIND_PARENT_DIRECT,
  LANDING_LABELS,
  OPERATION_KIND_LABELS,
  OPERATION_STATE_LABELS,
  PHASE_LABELS,
  PROGRESS_CATEGORIES,
  PROGRESS_CATEGORY_LABELS,
  PROGRESS_REASON_LABELS,
  REQUESTED_KIND_LABELS,
  STATE_LABELS,
  STEP_LABELS,
  TASK_PHASES,
  TASK_PROGRESS_LABELS,
  VERDICT_LABELS,
  WHO_ME_TTY,
  artifactKindLabel,
  label,
  otherRunningTasksText,
  progressCategoryLabel,
  stepText,
} from "./labels.ts";
import { emptyStatus } from "./testing/fakes.ts";

it("AC-102: 閉集合のすべてのコードに文言があり、core の定義と一致する", () => {
  expect([...CARD_STATES]).toEqual([...STATUS_CODES]);
  expect([...DISCREPANCY_KINDS]).toEqual([...DISCREPANCY_KIND_CODES]);
  expect([HOLD_KIND_HUMAN, HOLD_KIND_PARENT_DIRECT]).toEqual([
    ...HOLD_KIND_CODES,
  ]);
  expect(HOLD_KIND_PARENT_DIRECT).toBe("parent_direct");
  for (const [codes, table] of [
    [CARD_STATES, STATE_LABELS],
    [DISCREPANCY_KINDS, DISCREPANCY_LABELS],
  ] as const) {
    for (const c of codes) {
      expect((table as Record<string, string>)[c], c).toBeTruthy();
    }
  }
});

it("人に見せる状態の語に「CI」を使わない（#176）", () => {
  for (const v of Object.values(STATE_LABELS)) expect(v).not.toMatch(/\bCI\b/);
});

it("表示の区分（phase）の全部の値に文言があり、core の定義と一致する", () => {
  expect([...TASK_PHASES]).toEqual([...TASK_PHASE_CODES]);
  for (const p of TASK_PHASES) expect(PHASE_LABELS[p], p).toBeTruthy();
});

it("#803: サイクルの状態（state）の全部の値に文言がある（値は core の idle・running・stale）", () => {
  expect([...CYCLE_STATES].sort()).toEqual(["idle", "running", "stale"]);
  for (const c of CYCLE_STATES)
    expect(CYCLE_STATE_SHORT_LABELS[c], c).toBeTruthy();
});

// #814 掃除 5: label() は表の自前のキーだけを引く。継承されたキーの名前の値は、そのまま文字で返る。
it("#814: label() は、constructor・toString・__proto__ のような名前の値を、そのまま文字で返す", () => {
  const table = { a: "あ" };
  expect(label(table, "a")).toBe("あ");
  for (const code of ["constructor", "toString", "hasOwnProperty", "__proto__"])
    expect(label(table, code), code).toBe(code);
  expect(label(table, "未知")).toBe("未知");
});

// 値の集合は core の閉集合（types.gen.ts の *_CODES）で、語の表は全部の値に語を持つ（過不足なし）。
const coversAll = (table: Record<string, string>, codes: readonly string[]) => {
  expect(Object.keys(table).sort()).toEqual([...codes].sort());
  for (const c of codes) expect(table[c], c).toBeTruthy();
};

it("AC-81 #927: verdict の 3 値・landing の 3 値・委譲先の実行の状態の 5 値の語がある", () => {
  coversAll(VERDICT_LABELS, VERDICT_CODES);
  coversAll(LANDING_LABELS, TASK_LANDING_CODES);
  coversAll(DELEGATE_STATE_LABELS, DELEGATE_STATE_CODES);
  expect(VERDICT_LABELS.met).toBe("満たした");
  expect(LANDING_LABELS).toEqual({
    verified: "検証済み",
    sent: "統合中",
    landed: "統合済み",
  });
  expect(DELEGATE_STATE_LABELS).toEqual({
    running: "実行中",
    waiting: "待機中",
    succeeded: "成功",
    failed: "失敗",
    cancelled: "中止",
  });
});

it("AC-101〜104 #927・#1733: phase の札は 着手済み・あなた待ち・次に実行・前提待ち・完了（用語集の語）・取りやめ", () => {
  expect(PHASE_LABELS.running).toBe("着手済み");
  expect(PHASE_LABELS.waiting).toBe("あなた待ち");
  expect(PHASE_LABELS.next).toBe("次に実行");
  expect(PHASE_LABELS.blocked).toBe("前提待ち");
  expect(PHASE_LABELS.done).toBe("完了");
  expect(PHASE_LABELS.cancelled).toBe("取りやめ");
});

it("AC-105 #927: 語の表のどこにも「走っている」の語は無い", () => {
  const tables: Record<string, string>[] = [
    PHASE_LABELS,
    CYCLE_STATE_SHORT_LABELS,
    TASK_PROGRESS_LABELS,
    CHALLENGE_PROGRESS_LABELS,
    DELEGATE_STATE_LABELS,
  ];
  for (const t of tables) {
    for (const v of Object.values(t)) expect(v).not.toContain("走っている");
  }
});

it("AC-108 #927: progress の全部の値（タスクの 4 つ・課題の 2 つ）の語がある", () => {
  coversAll(TASK_PROGRESS_LABELS, TASK_PROGRESS_CODES);
  coversAll(CHALLENGE_PROGRESS_LABELS, CHALLENGE_PROGRESS_CODES);
  expect(TASK_PROGRESS_LABELS).toEqual({
    working: "進行中",
    verifying: "検証待ち",
    verified: "検証済み",
    landing: "統合中",
  });
  expect(CHALLENGE_PROGRESS_LABELS).toEqual({
    reflecting: "main マージ中",
    checking: "全体の確認中",
  });
});

it("AC-122 #927: 不可逆操作の状態の全部の値の語がある", () => {
  coversAll(OPERATION_STATE_LABELS, OPERATION_STATE_CODES);
  expect(OPERATION_STATE_LABELS).toEqual({
    pending: "承認待ち",
    approved: "承認済み",
    rejected: "差し戻し",
    executed: "実行済み",
    closed: "終了",
  });
});

it("AC-123 #927: 不可逆操作の種類の全部の値の語がある", () => {
  coversAll(OPERATION_KIND_LABELS, OPERATION_KIND_CODES);
  expect(OPERATION_KIND_LABELS).toEqual({
    release: "main マージ",
    delete: "削除",
    external_send: "外部送信",
    other: "その他",
  });
});

it("#927: 委譲先が求めていること（requested_kind）の語は、括弧の補足を付けない", () => {
  // core が受け付ける requested_action.kind（answer・approve・observe・review）の全部に語がある。
  expect(Object.keys(REQUESTED_KIND_LABELS).sort()).toEqual([
    "answer",
    "approve",
    "observe",
    "review",
  ]);
  for (const v of Object.values(REQUESTED_KIND_LABELS)) {
    expect(v).not.toMatch(/[（(]/);
  }
});

it("AC-106 #927: 語の表の語に「端末」は無い", () => {
  const all = JSON.stringify([
    WHO_ME_TTY,
    CYCLE_STATE_SHORT_LABELS,
    PHASE_LABELS,
  ]);
  expect(all).not.toContain("端末");
});

it("#963: 成果物の種類の語（プルリクエスト・ブランチ・コミット）と、知らない値の出し方", () => {
  expect(ARTIFACT_KIND_LABELS).toEqual({
    pr: "プルリクエスト",
    branch: "ブランチ",
    commit: "コミット",
  });
  expect(artifactKindLabel("pr")).toBe("プルリクエスト");
  expect(artifactKindLabel("zzz")).toBe("成果物（zzz）");
  expect(artifactKindLabel("constructor")).toBe("成果物（constructor）");
});

it("#964: 委譲先が求めていること・コンフリクトの解消の宛先・予想の種類の全部の値に語がある（core の閉集合から生成した値の一覧で漏れを検出する）", () => {
  coversAll(REQUESTED_KIND_LABELS, REQUESTED_KIND_CODES);
  coversAll(CONFLICT_FIX_TARGET_LABELS, CONFLICT_FIX_TARGET_CODES);
  coversAll(ARTIFACT_KIND_LABELS, ARTIFACT_KIND_CODES);
  coversAll(EXPECTED_KIND_LABELS, EXPECTED_KIND_CODES);
  expect(EXPECTED_KIND_LABELS).toEqual({
    ui: "画面",
    cli: "コマンド",
    behavior: "振る舞い",
  });
});

it("#1549: 状態の名前・ステップの名前・ボタンの語は、用語集の語のとおり", () => {
  expect(STATE_LABELS).toEqual({
    unclassified: "未分類",
    classified: "分類済",
    awaiting_plan_approval: "計画の承認待ち",
    in_progress: "進行中",
    verifying: "検証中",
    awaiting_completion_approval: "完了確認待ち",
    done: "完了",
    awaiting_human: "対応待ち",
    withdrawn: "取り下げ",
  });
  expect(
    ["implement", "quality", "fix", "publish", "ci", "respond"].map(
      (k) => STEP_LABELS[k],
    ),
  ).toEqual(["実装", "品質検査", "修正", "PR作成", "CI", "指摘対応"]);
  expect(BUTTON_LABELS.completion).toEqual({
    approve: "承認",
    approveHold: "完了だけ承認",
    reject: "差し戻す",
  });
  expect(BUTTON_LABELS.plan).toEqual({ approve: "承認", reject: "却下" });
});

it("#1733: 課題の区分の表は 1 つで、仕事の状態の画面の並び順を持ち、知らない区分は不明にする", () => {
  expect(PROGRESS_CATEGORIES).toEqual([
    "in_progress",
    "stopped",
    "awaiting_human",
    "queued",
    "unknown",
  ]);
  expect(PROGRESS_CATEGORY_LABELS).toEqual({
    in_progress: "進行中",
    stopped: "停止",
    awaiting_human: "あなた待ち",
    queued: "順番待ち",
    unknown: "不明",
  });
  expect(progressCategoryLabel("stopped")).toBe("停止");
  for (const code of ["future", "constructor", "__proto__"])
    expect(progressCategoryLabel(code), code).toBe("不明");
});

it("#1733: 停止・順番待ちの理由の表は 1 つで、語は「使用量の上限」の側にそろえる（オーナーの決定 2026-12-08）", () => {
  expect(PROGRESS_REASON_LABELS).toEqual({
    rate_limited: "使用量の上限",
    budget: "予算の上限",
    unmet_dependencies: "前提の課題の完了待ち",
    slots_full: "同時に走らせる枠の空き待ち",
  });
});

it("#1733: ステップの書き方は 1 通り（試行は 2 回目から添える・ほかのタスクは「進行中」）", () => {
  expect(stepText({ id: "quality", attempt: 3 })).toBe("品質検査（3 回目）");
  expect(stepText({ id: "implement", attempt: 1 })).toBe("実装");
  expect(stepText({ id: "new-step", attempt: 2 })).toBe("new-step（2 回目）");
  expect(otherRunningTasksText(2)).toBe("ほかに 2 タスクが進行中");
});

it("#1733: 編集の場面のボタンの語は 1 か所（用語集の「編集」の行）", () => {
  expect(BUTTON_LABELS.edit).toEqual({
    edit: "編集",
    save: "保存",
    cancel: "キャンセル",
    withdraw: "取り下げ",
  });
});
