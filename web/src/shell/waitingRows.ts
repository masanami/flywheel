import type {
  Challenge,
  ChallengeImpact,
  OperationQuestion,
  Question,
  StatusNeedsHuman,
  Workspace,
} from "../api/types.gen.ts";
import {
  CYCLE_END_REASON_LABELS,
  DISCREPANCY_LABELS,
  label,
} from "../labels.ts";
import { hrefOf } from "./route.ts";
import {
  WAITING_KINDS,
  type WaitingKind,
  stuckTarget,
  waitingEntries,
} from "./waiting.ts";

// 「あなたを待っている」の 1 行。種類の並びは WAITING_KINDS、同じ種類の中は API の並び。
export interface WaitingRow {
  kind: WaitingKind;
  key: string;
  // 行の主な文（課題の題名・問いの見出し・スロットの ID）
  title: string;
  // 行き先（ハッシュ）。スロットの片付けは行き先が無い。
  href: string | null;
  // 補足（課題の題名・操作の要約・理由など）
  hint?: string;
  // 畳んだ見出しにも出す短い印（失敗の上限で取り消した入れる操作だけ持つ）。理由は hint に入る。
  mark?: string;
  // スロットの片付けの行だけ持つ（スロットの識別。課題との結び付きの照合に使う）。
  slotId?: string;
  // 課題に結び付いた行。スロットの片付けには無い。
  challengeId?: string;
  // 上げる途中の問いの行だけ持つ（core が返した問いそのもの。理由・選択肢・番号は画面で書き換えない）。
  operationQuestion?: OperationQuestion;
  // 問いの行だけ持つ。title / hint と別に各問いの情報を残す。
  questions?: readonly WaitingQuestion[];
  challengeTitle?: string;
  // 課題の出どころ（core が導いた値。計画の承認の行だけ持つ）。
  source?: string;
  proposal?: boolean;
  // 待ち始めた時刻（core が返した値。出せない種類は null）と、停滞中か（core の判定。ここでは境を持たない）。
  waitStartedAt: string | null;
  // 並べるときだけ使う、問いの一覧が読めないときの課題の待ち始めた時刻（問いの行だけ持つ。表示には使わない）。
  sortFallbackAt?: string | null;
  stalled: boolean;
  // 承認したときの影響（core が導いた値。導けない課題は持たない）。
  impact?: ChallengeImpact;
  // 行の先頭に出す課題の番号（C-xxx。Issue の番号の有無によらない）。課題に結び付かない行は持たない。
  idLabel?: string;
}

interface WaitingQuestion {
  hold: Question;
  title: string;
  href: string;
}

// Go の NormalizeQuestionTitle と同じ空白・改行・コードポイントの扱い。
const trimSpace = (s: string) =>
  s.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
function questionTitle(q: Question) {
  // 監督役の説明があるときは、その題名（保存された値をそのまま使う）。
  if (q.explanation?.source === "supervisor" && q.explanation.title !== "")
    return q.explanation.title;
  const raw = q.question_title;
  if (typeof raw === "string" && !/[\r\n\u0085\u2028\u2029]/u.test(raw)) {
    const title = trimSpace(raw);
    if (title && [...title].length <= 60 && title !== trimSpace(q.question))
      return title;
  }
  return q.task_id ? `タスク ${q.task_id} の問い` : "課題への問い";
}

function questionRow(q: Question): WaitingQuestion {
  return {
    hold: q,
    title: questionTitle(q),
    href: q.task_id
      ? hrefOf({
          kind: "task",
          name: q.workspace,
          id: q.challenge_id,
          taskId: q.task_id,
        })
      : challengeHref(q.workspace, q.challenge_id),
  };
}

// core が返した待ち始めた時刻と停滞中かの判定を、行へ写す。
const waitOf = (x: {
  wait_started_at?: string | null;
  stalled?: boolean;
}): Pick<WaitingRow, "waitStartedAt" | "stalled"> => ({
  waitStartedAt: x.wait_started_at ?? null,
  stalled: x.stalled === true,
});

// 課題の行の札の値（core が返した値だけ。無い値は持たせない）。
const marksOf = (c: Challenge): Pick<WaitingRow, "impact"> => ({
  ...(c.impact ? { impact: c.impact } : {}),
});

const challengeHref = (name: string, id: string) =>
  hrefOf({ kind: "challenge", name, id, view: "tree" });

// 失敗の上限で取り消した入れる操作の行の、畳んだ見出しに出す印。
export const LIMIT_REACHED_MARK = "失敗の上限で取り消し";

// 操作の行の補足。失敗の上限（limit_reached）で取り消されて承認待ちへ戻った操作は、課題の題名に続けて、取り消した旨と理由
// （core が記録した詳細。元の結果・操作の ID・元の詳細）を出す。ほかの行は課題の題名のまま。
function operationHint(
  o: {
    last_execution_result?: string | null;
    last_execution_detail?: string | null;
  },
  challengeTitle: string,
): string {
  if (o.last_execution_result !== "limit_reached") return challengeTitle;
  const reason = o.last_execution_detail || "理由は記録されていません";
  return `${challengeTitle}（失敗の上限で取り消した: ${reason}）`;
}

const STUCK_REASONS = {
  verifying: "検証が進んでいない",
  release_checks: "本番反映がチェックを待っている",
  dependency_cycle: "依存の循環で始められない",
};

// 状況の API の needs_human と問いの一覧から、行を作る。件数・区分は core の値で、ここは並べるだけ
// （食い違いは課題ごとに 1 行。循環だけの要素は、いまの人間待ちの数え方と同じく行にしない）。
export function buildWaitingRows(
  agent: Pick<Workspace, "name">,
  nh: StatusNeedsHuman,
  questions: readonly Question[],
  titleOf: (challengeId: string) => string,
): WaitingRow[] {
  const name = agent.name;
  const entries = waitingEntries(nh);
  const rows: Record<WaitingKind, WaitingRow[]> = {
    plan_approval: entries.plan_approval.map((c) => ({
      kind: "plan_approval",
      key: `plan:${c.id}`,
      title: c.title,
      challengeId: c.id,
      source: c.source,
      proposal: c.proposal,
      href: challengeHref(name, c.id),
      ...waitOf(c),
      ...marksOf(c),
    })),
    completion_approval: entries.completion_approval.map((c) => ({
      kind: "completion_approval",
      key: `completion:${c.id}`,
      title: c.title,
      challengeId: c.id,
      href: challengeHref(name, c.id),
      ...waitOf(c),
      ...marksOf(c),
    })),
    operation: entries.operation.map((o) => ({
      kind: "operation",
      key: `operation:${o.id}`,
      title: o.summary,
      challengeId: o.challenge_id,
      href: challengeHref(name, o.challenge_id),
      hint: operationHint(o, titleOf(o.challenge_id)),
      ...(o.last_execution_result === "limit_reached"
        ? { mark: LIMIT_REACHED_MARK }
        : {}),
      ...waitOf(o),
    })),
    operation_question: entries.operation_question.map((q) => ({
      kind: "operation_question",
      key: `operation_question:${q.operation_id}:${q.id}`,
      // 題名は問いが持つ値（完了の課題は needs_human の課題に無く、titleOf は ID を返すことがある）。
      title: q.challenge_title || titleOf(q.challenge_id),
      challengeId: q.challenge_id,
      href: challengeHref(name, q.challenge_id),
      operationQuestion: q,
      // 待ち始めた時刻は、問いを出した時刻。停滞中の判定は core が課題ごとに持つ値が無いので出さない。
      waitStartedAt: q.raised_at,
      stalled: false,
    })),
    answer: entries.answer.map((c): WaitingRow => {
      const qs = questions
        .filter(
          (q) =>
            q.workspace === name &&
            q.challenge_id === c.id &&
            q.awaiting_human === true,
        )
        .map(questionRow);
      const first = qs[0];
      return {
        kind: "answer",
        key: `answer:${c.id}`,
        challengeId: c.id,
        title: first?.title ?? c.title,
        href: first?.href ?? challengeHref(name, c.id),
        ...(first
          ? {
              questions: qs,
              challengeTitle: c.title,
              hint: [c.title, ...qs.slice(1).map((q) => q.title)].join(" / "),
            }
          : {}),
        waitStartedAt: first?.hold.raised_at ?? null,
        sortFallbackAt: c.wait_started_at ?? null,
        stalled: c.stalled === true,
        ...marksOf(c),
      };
    }),
    discrepancy: entries.discrepancy.map((d) => ({
      kind: "discrepancy",
      key: `discrepancy:${d.challenge_id}`,
      title: titleOf(d.challenge_id),
      challengeId: d.challenge_id,
      href: challengeHref(name, d.challenge_id),
      // 同じ課題の要素が複数あれば、種類を重複なく合わせる。
      hint: [
        ...new Set(
          nh.discrepancies
            .filter(
              (x) =>
                x.cycle_only !== true &&
                x.notification_only !== true &&
                x.challenge_id === d.challenge_id,
            )
            .flatMap((x) => x.kinds),
        ),
      ]
        .map((k) => label(DISCREPANCY_LABELS, k))
        .join("・"),
      // 同じ課題の要素のうち、時刻を持つもの（merged_unapproved）があればそれを使う。
      ...waitOf(
        nh.discrepancies.find(
          (x) =>
            x.challenge_id === d.challenge_id &&
            x.wait_started_at !== null &&
            x.cycle_only !== true &&
            x.notification_only !== true,
        ) ?? d,
      ),
    })),
    budget: entries.budget.map((b) => ({
      kind: "budget",
      // core は枠の尽きたタスクごとに 1 件返すので、鍵にタスクも入れる（並びの番号は使わない）。
      key: `budget:${b.challenge_id}:${b.task_id ?? ""}`,
      title: titleOf(b.challenge_id),
      challengeId: b.challenge_id,
      href: challengeHref(name, b.challenge_id),
      ...waitOf(b),
    })),
    triage: entries.triage.map((t) => ({
      kind: "triage",
      key: `triage:${t.challenge_id}:${t.run_id}`,
      title: titleOf(t.challenge_id),
      challengeId: t.challenge_id,
      href: challengeHref(name, t.challenge_id),
      hint: t.reason,
      ...waitOf(t),
    })),
    slot: entries.slot.map((s) => ({
      kind: "slot",
      key: `slot:${s.slot_id}`,
      title: s.slot_id,
      href: null,
      hint: s.repo,
      slotId: s.slot_id,
      ...waitOf(s),
    })),
    // 課題に結び付かない。行き先はそのエージェントのあなた待ち。
    halted_cycle: entries.halted_cycle.map((h) => ({
      kind: "halted_cycle",
      key: `halted_cycle:${h.cycle_id}`,
      title: `サイクル ${h.cycle_id}（${label(CYCLE_END_REASON_LABELS, h.end_reason)}）`,
      href: hrefOf({ kind: "agent", name, screen: "waiting" }),
      ...waitOf(h),
    })),
    stuck: entries.stuck.map((entry) => {
      const { key, challengeId, title } = stuckTarget(name, entry);
      return {
        kind: "stuck",
        key,
        challengeId,
        title: title || titleOf(challengeId),
        hint: label(STUCK_REASONS, entry.reason),
        href: challengeHref(name, challengeId),
        waitStartedAt: entry.wait_started_at,
        stalled: entry.wait_started_at !== null && entry.stalled,
      };
    }),
  };
  return WAITING_KINDS.flatMap((k) => rows[k]).map((r) =>
    r.challengeId === undefined ? r : { ...r, idLabel: r.challengeId },
  );
}

// 承認待ちだが、いま承認できない不可逆操作（理由つき）。承認の条件は core が判定した値で、ここは並べるだけ。
export interface BlockedOperationRow {
  key: string;
  summary: string;
  title: string;
  href: string;
  reason: string;
  idLabel: string;
}

export const APPROVAL_BLOCKED_REASON_TEXT: Record<string, string> = {
  merged_unapproved:
    "承認なしで main へマージされた後のため、承認し直せません。内容を確かめてください。",
  before_completion: "完了確認の後に承認できます。いまは承認を求めません。",
};

export function buildBlockedOperationRows(
  agent: Pick<Workspace, "name">,
  nh: StatusNeedsHuman,
  titleOf: (challengeId: string) => string,
): BlockedOperationRow[] {
  return nh.operations
    .filter((o) => !o.approvable)
    .map((o) => ({
      key: `blocked-operation:${o.id}`,
      summary: o.summary,
      title: titleOf(o.challenge_id),
      href: challengeHref(agent.name, o.challenge_id),
      idLabel: o.challenge_id,
      reason:
        APPROVAL_BLOCKED_REASON_TEXT[o.approval_blocked_reason ?? ""] ??
        "いまは承認できません。",
    }));
}

// 行の問いの出どころ。最新の読み直しが失敗している間は、答えた問いのある行に限り、最後に読めた一覧の問いを使う
// （答えていない問いが残るかを決めるため。見出し・タブ・一覧が同じ問いを見るよう、ここ 1 か所に置く）。
export function questionsForRows(
  live: {
    questions: { questions: readonly Question[] } | null;
    lastQuestions: { questions: readonly Question[] } | null;
  },
  answeredRow: (challengeId: string) => boolean,
): readonly Question[] {
  if (live.questions !== null) return live.questions.questions;
  return (live.lastQuestions?.questions ?? []).filter((q) =>
    answeredRow(q.challenge_id),
  );
}
