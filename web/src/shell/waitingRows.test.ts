import { expect, it } from "vitest";
import type { Question, StatusNeedsHuman } from "../api/types.gen.ts";
import { emptyStatus } from "../testing/fakes.ts";
import { WAITING_KINDS } from "./waiting.ts";
import { buildBlockedOperationRows, buildWaitingRows } from "./waitingRows.ts";

// あなたを待っているものの行の組み立て（#805）。

const ch = (id: string, status: string, title = `題名 ${id}`) =>
  ({ id, status, title }) as StatusNeedsHuman["challenges"][number];

const rows = (
  nh: Record<string, unknown>,
  questions: Partial<Question>[] = [],
) =>
  buildWaitingRows(
    { name: "alpha" },
    { ...emptyStatus.needs_human, ...nh } as StatusNeedsHuman,
    questions.map(
      (q) =>
        ({
          awaiting_human: true,
          challenge_id: "C-3",
          hold_id: "H-1",
          question: "問い",
          raised_at: "2026-11-01T00:00:00Z",
          task_id: null,
          workspace: "alpha",
          ...q,
        }) as Question,
    ),
    (id) => `題名 ${id}`,
  );

const answering = { challenges: [ch("C-3", "awaiting_human", "回答の題名")] };

it("AC-124〜AC-127 #805: 計画の承認と完了確認の行は、課題の題名と、課題の詳細への行き先を持つ", () => {
  const r = rows({
    challenges: [
      ch("C-1", "awaiting_plan_approval"),
      ch("C-2", "awaiting_completion_approval"),
    ],
  });
  expect(r.map((x) => [x.kind, x.title, x.href])).toEqual([
    ["plan_approval", "題名 C-1", "#/a/alpha/challenges/C-1"],
    ["completion_approval", "題名 C-2", "#/a/alpha/challenges/C-2"],
  ]);
});

it("AC-128・AC-130・AC-148 #805: 回答の行は課題ごとに 1 行で、問いの見出しを出し、課題の詳細へ向かう", () => {
  const r = rows(answering, [
    {
      question_title: "方針の選択",
      question: "どちらにしますか",
      hold_id: "H-1",
    },
    { question: "二つめ", hold_id: "H-2" },
  ]);
  expect(r).toHaveLength(1);
  expect(r[0]?.title).toBe("方針の選択");
  expect(r[0]?.href).toBe("#/a/alpha/challenges/C-3");
});

it("AC-129 #805: 問いの task_id があるとき、回答の行は、そのタスクの詳細を指す", () => {
  expect(rows(answering, [{ task_id: "T-9" }])[0]?.href).toBe(
    "#/a/alpha/challenges/C-3/tasks/T-9",
  );
});

it("AC-131 #805: 問いが一覧に無いとき、回答の行に課題の題名が出る", () => {
  const r = rows(answering);
  expect(r[0]?.title).toBe("回答の題名");
  expect(r[0]?.href).toBe("#/a/alpha/challenges/C-3");
});

const all = {
  budget_exhausted: [{ challenge_id: "C-6", task_id: null }],
  challenges: [
    ch("C-3", "awaiting_human"),
    ch("C-2", "awaiting_completion_approval"),
    ch("C-1", "awaiting_plan_approval"),
  ],
  discrepancies: [
    { challenge_id: "C-5", kinds: ["upstream_closed"], wait_started_at: null },
    { challenge_id: "C-5", kinds: ["upstream_closed"], wait_started_at: null },
  ],
  operations: [
    { id: "O-1", challenge_id: "C-4", summary: "出す", approvable: true },
  ],
  operation_questions: [
    {
      id: 7,
      operation_id: "OP-7",
      challenge_id: "C-9",
      challenge_title: "完了の課題",
      reason: "検査が落ちた",
      raised_at: "2026-11-01T00:00:00Z",
      answer: null,
      closed_at: null,
      options: [],
    },
  ],
  slots: [{ slot_id: "S-1", repo: "o/r" }],
  triage: [{ challenge_id: "C-7", run_id: "R-1", reason: "分類できない" }],
  stuck: [{ reason: "verifying", challenge_id: "C-8" }],
  halted_cycles: [{ cycle_id: "Y-8", end_reason: "error" }],
};

it("AC-132〜AC-143 #805: 11 種類は決まった順に並び、課題に結び付く行は課題の詳細を指す。食い違いは課題ごとに 1 行", () => {
  const r = rows(all);
  expect(r.map((x) => x.kind)).toEqual([...WAITING_KINDS]);
  expect(Object.fromEntries(r.map((x) => [x.kind, x.href]))).toMatchObject({
    operation: "#/a/alpha/challenges/C-4",
    operation_question: "#/a/alpha/challenges/C-9",
    discrepancy: "#/a/alpha/challenges/C-5",
    budget: "#/a/alpha/challenges/C-6",
    triage: "#/a/alpha/challenges/C-7",
    slot: null,
    halted_cycle: "#/a/alpha/waiting",
    stuck: "#/a/alpha/challenges/C-8",
  });
  expect(r.find((x) => x.kind === "slot")?.title).toBe("S-1");
});

it("上げる途中の問いは承認の行とは別の種類の 1 行で、承認の行に二重に出ない。答え済み・閉じた問いは行にしない", () => {
  const q = (id: number, over: Record<string, unknown> = {}) => ({
    id,
    operation_id: `OP-${id}`,
    challenge_id: "C-9",
    challenge_title: "完了の課題",
    reason: "検査が落ちた",
    raised_at: "2026-11-01T00:00:00Z",
    answer: null,
    closed_at: null,
    options: [],
    ...over,
  });
  const r = rows({
    operation_questions: [
      q(7),
      q(8, { answer: { option: "fix" } }),
      q(9, { closed_at: "2026-11-02T00:00:00Z" }),
    ],
    operations: [],
  });
  expect(r.map((x) => [x.kind, x.key, x.title])).toEqual([
    ["operation_question", "operation_question:OP-7:7", "完了の課題"],
  ]);
  expect(r[0]?.operationQuestion?.reason).toBe("検査が落ちた");
});

it("#1484: 更新日時だけが変わった取り込み元と、いま承認できない不可逆操作は、待ちの行にしない", () => {
  expect(
    rows({
      discrepancies: [
        {
          challenge_id: "C-5",
          kinds: ["upstream_updated"],
          notification_only: true,
          wait_started_at: null,
        },
      ],
      operations: [
        { id: "O-1", challenge_id: "C-4", summary: "出す", approvable: false },
      ],
    }),
  ).toEqual([]);
});

it("#800: タスクに対応する取り込み元の子が上流で閉じた・無くなった課題は、取り込み元の確認の行に、その語で出る", () => {
  const r = rows({
    discrepancies: [
      {
        challenge_id: "C-8",
        kinds: ["source_child_closed"],
        task_id: "T-3",
        source_key: "o/r#12",
        wait_started_at: null,
      },
      {
        challenge_id: "C-8",
        kinds: ["source_child_missing"],
        task_id: "T-4",
        source_key: "o/r#13",
        wait_started_at: null,
      },
    ],
  });
  expect(r.map((x) => [x.kind, x.href])).toEqual([
    ["discrepancy", "#/a/alpha/challenges/C-8"],
  ]);
  expect(r[0]?.hint).toBe(
    "タスクに対応する取り込み元の子が上流で閉じられました（タスクは待たせています）・タスクに対応する取り込み元の子が上流で見つかりません（タスクは待たせています）",
  );
});

it("失敗の上限で取り消した操作の行は、補足に取り消した旨と理由を出す。ほかの結果の行は課題の題名のまま", () => {
  const op = (o: Record<string, unknown>) => ({
    id: "OP-1",
    challenge_id: "C-4",
    summary: "出す",
    approvable: true,
    ...o,
  });
  const hint = (o: Record<string, unknown>) =>
    rows({ operations: [op(o)] })[0]?.hint;
  expect(
    hint({
      last_execution_result: "limit_reached",
      last_execution_detail:
        "checks_failed (OP-1); failed checks: e2e-real (failure)",
    }),
  ).toBe(
    "題名 C-4（失敗の上限で取り消した: checks_failed (OP-1); failed checks: e2e-real (failure)）",
  );
  expect(
    hint({
      last_execution_result: "limit_reached",
      last_execution_detail: null,
    }),
  ).toBe("題名 C-4（失敗の上限で取り消した: 理由は記録されていません）");
  expect(
    hint({ last_execution_result: "head_changed", last_execution_detail: "x" }),
  ).toBe("題名 C-4");
  expect(hint({})).toBe("題名 C-4");
  const mark = (o: Record<string, unknown>) =>
    rows({ operations: [op(o)] })[0]?.mark;
  expect(mark({ last_execution_result: "limit_reached" })).toBe(
    "失敗の上限で取り消し",
  );
  expect(mark({ last_execution_result: "head_changed" })).toBeUndefined();
});

it("件数に入り、行は予算の増額と別に、そのエージェントのあなた待ちへ向かう", async () => {
  const { waitingCounts, waitingTotal } = await import("./waiting.ts");
  const nh = {
    ...emptyStatus.needs_human,
    budget_exhausted: [],
    halted_cycles: [
      {
        cycle_id: "Y-7",
        end_reason: "budget",
        stalled: false,
        wait_started_at: "2026-12-14T00:00:00Z",
      },
    ],
  } as StatusNeedsHuman;
  const counts = waitingCounts(nh);
  expect(counts.halted_cycle).toBe(1);
  expect(counts.budget).toBe(0);
  expect(waitingTotal(counts)).toBe(1);
  const [row] = buildWaitingRows({ name: "alpha" }, nh, [], (id) => id);
  expect(row).toMatchObject({
    kind: "halted_cycle",
    key: "halted_cycle:Y-7",
    href: "#/a/alpha/waiting",
    waitStartedAt: "2026-12-14T00:00:00Z",
  });
});

it("先頭のタイトルをコードポイント数と本文で検査し、後続を繰り上げない", () => {
  const limit = `${"あ".repeat(59)}𠮷`;
  for (const value of [
    undefined,
    null,
    "",
    "　 ",
    "\n題",
    "題\r",
    "題\u0085",
    "題\u2028",
    "題\u2029",
    "　表示するか　",
    "表示するか",
    "表示を\n続けるか",
    123,
    ["題"],
    `あ${limit}`,
    "　表示を続けるか　",
    limit,
  ]) {
    const [row] = rows(answering, [
      {
        task_id: "T-7",
        question: "表示するか",
        question_title: value as string,
      },
      { hold_id: "H-2", question_title: "次" },
    ]);
    expect(row?.title).toBe(
      value === limit
        ? limit
        : value === "　表示を続けるか　"
          ? "表示を続けるか"
          : "タスク T-7 の問い",
    );
  }
  for (const q of [{}, { question_title: null }])
    expect(rows(answering, [q])[0]?.title).toBe("課題への問い");
  expect(
    rows(answering, [
      { question_title: "お知らせを表示するか" },
      { hold_id: "H-2", question_title: "不正\nな題" },
    ])[0]?.title,
  ).toBe("お知らせを表示するか");
});

it("人待ちの先頭だけで見出しと時刻を決める", () => {
  const result = rows(answering, [
    { workspace: "beta" },
    { challenge_id: "C-4" },
    { awaiting_human: false },
    { question_title: "履歴を保存するか", raised_at: "2026-11-01T00:05:00Z" },
    { hold_id: "H-2", question_title: null },
  ]);
  expect(result).toHaveLength(1);
  expect(result[0]).toMatchObject({
    title: "履歴を保存するか",
    waitStartedAt: "2026-11-01T00:05:00Z",
  });
  expect(result[0]?.questions).toHaveLength(2);
});

it("#2109: 課題に結び付く行は Issue の番号の有無によらず課題の番号（C-xxx）を先頭の番号に持ち、結び付かない行は持たない", () => {
  const nh = {
    ...emptyStatus.needs_human,
    challenges: [
      { ...ch("C-1", "awaiting_plan_approval"), issue_number: 1491 },
      ch("C-2", "awaiting_completion_approval"),
    ],
    operations: [
      {
        id: "OP-1",
        challenge_id: "C-3",
        summary: "上げる",
        approvable: true,
        wait_started_at: null,
        stalled: false,
      },
      {
        id: "OP-2",
        challenge_id: "C-4",
        summary: "上げる",
        approvable: true,
        wait_started_at: null,
        stalled: false,
      },
    ],
    slots: [{ slot_id: "SL-1", repo: "r", wait_started_at: null }],
  };
  const r = buildWaitingRows(
    { name: "alpha" },
    nh as unknown as StatusNeedsHuman,
    [],
    (id) => id,
  );
  const label = (kind: string, challengeId?: string) =>
    r.find(
      (x) =>
        x.kind === kind &&
        (challengeId === undefined || x.challengeId === challengeId),
    )?.idLabel;
  expect(label("plan_approval")).toBe("C-1");
  expect(label("completion_approval")).toBe("C-2");
  expect(label("operation", "C-3")).toBe("C-3");
  expect(label("operation", "C-4")).toBe("C-4");
  expect(r.find((x) => x.kind === "slot")?.idLabel).toBeUndefined();
});

it("#2109: いま承認できない操作の行も、Issue の番号の有無によらず課題の番号を持つ", () => {
  const nh = {
    ...emptyStatus.needs_human,
    operations: [
      { id: "OP-1", challenge_id: "C-3", summary: "a", approvable: false },
      { id: "OP-2", challenge_id: "C-4", summary: "b", approvable: false },
    ],
  } as unknown as StatusNeedsHuman;
  const r = buildBlockedOperationRows({ name: "alpha" }, nh, (id) => id);
  expect(r.map((x) => x.idLabel)).toEqual(["C-3", "C-4"]);
});

const explained = (source: string, title: string) => ({
  version: 1,
  source,
  prepared_reason: "",
  title,
  happened: "x",
  assessment: "",
  recommendation: null,
  options: [],
});

it("行の題名: 監督役の説明があればその題名、用意した文や説明の無い問いは今までの題名と代わりの決まり", () => {
  const titleOf = (q: Partial<Question>) => rows(answering, [q])[0]?.title;
  expect(
    titleOf({
      question_title: "旧題名",
      explanation: explained("supervisor", "監督役の題名"),
    }),
  ).toBe("監督役の題名");
  expect(
    titleOf({
      question_title: "旧題名",
      explanation: explained("prepared", "用意した題名"),
    }),
  ).toBe("旧題名");
  expect(titleOf({ question_title: "旧題名" })).toBe("旧題名");
  expect(titleOf({ question_title: null })).toBe("課題への問い");
});
