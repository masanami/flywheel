import type {
  Question,
  StatusNeedsHuman,
  Workspace,
} from "../api/types.gen.ts";
import { DISCREPANCY_LABELS, label } from "../labels.ts";
import { hrefOf } from "./route.ts";
import { WAITING_KINDS, type WaitingKind, waitingEntries } from "./waiting.ts";

// 「あなたを待っている」の 1 行。種類の並びは WAITING_KINDS、同じ種類の中は API の並び。
export interface WaitingRow {
  kind: WaitingKind;
  key: string;
  // 行の主な文（課題の題名・問いの文・スロットの ID）
  title: string;
  // 行き先（ハッシュ）。スロットの片付けは行き先が無い。
  href: string | null;
  // 補足（課題の題名・操作の要約・理由など）
  hint?: string;
  // スロットの片付けの行だけ持つ。ターミナルのコマンドの案内の差し込み口を埋める値。
  slotId?: string;
  // 課題に結び付いた行。スロットの片付けには無い。
  challengeId?: string;
  // 問いの行だけ持つ。旧画面の title / hint と別に各問いの情報を残す。
  questions?: readonly WaitingQuestion[];
  challengeTitle?: string;
  // 課題の出どころ（core が導いた値。計画の承認の行だけ持つ）。
  source?: string;
  // 待ち始めた時刻（core が返した値。出せない種類は null）と、停滞中か（core の判定。ここでは境を持たない）。
  waitStartedAt: string | null;
  stalled: boolean;
}

interface WaitingQuestion {
  key: string;
  title: string;
  href: string;
  raisedAt: string;
}

function questionRow(q: Question): WaitingQuestion {
  return {
    key: q.hold_id,
    title: q.question,
    href:
      q.task_id !== null
        ? hrefOf({
            kind: "task",
            name: q.workspace,
            id: q.challenge_id,
            taskId: q.task_id,
          })
        : challengeHref(q.workspace, q.challenge_id),
    raisedAt: q.raised_at,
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

const challengeHref = (name: string, id: string) =>
  hrefOf({ kind: "challenge", name, id, view: "tree" });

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
      href: hrefOf({ kind: "approve_plan", name, id: c.id }),
      ...waitOf(c),
    })),
    completion_approval: entries.completion_approval.map((c) => ({
      kind: "completion_approval",
      key: `completion:${c.id}`,
      title: c.title,
      challengeId: c.id,
      href: hrefOf({ kind: "approve_completion", name, id: c.id }),
      ...waitOf(c),
    })),
    operation: entries.operation.map((o) => ({
      kind: "operation",
      key: `operation:${o.id}`,
      title: o.summary,
      challengeId: o.challenge_id,
      href: challengeHref(name, o.challenge_id),
      hint: titleOf(o.challenge_id),
      ...waitOf(o),
    })),
    answer: entries.answer.flatMap((c): WaitingRow[] => {
      const qs = questions
        .filter((q) => q.workspace === name && q.challenge_id === c.id)
        .map(questionRow);
      if (qs.length === 0) {
        return [
          {
            kind: "answer",
            key: `answer:${c.id}`,
            title: c.title,
            href: challengeHref(name, c.id),
            challengeId: c.id,
            ...waitOf(c),
          },
        ];
      }
      // 数え方の 1 件が 1 行: 問いが複数あっても、課題ごとに 1 行（旧画面は先頭の問いの行き先と、残りを補足に並べる）。
      const first = qs[0] as WaitingQuestion;
      return [
        {
          kind: "answer",
          key: `answer:${c.id}`,
          title: first.title,
          href: first.href,
          challengeId: c.id,
          questions: qs,
          challengeTitle: c.title,
          hint: [c.title, ...qs.slice(1).map((q) => q.title)].join(" / "),
          ...waitOf(c),
        },
      ];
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
  };
  return WAITING_KINDS.flatMap((k) => rows[k]);
}

function uniqueByChallenge<T extends { challenge_id: string }>(
  xs: readonly T[],
): T[] {
  const seen = new Set<string>();
  return xs.filter((x) => {
    if (seen.has(x.challenge_id)) return false;
    seen.add(x.challenge_id);
    return true;
  });
}

// 承認待ちだが、いま承認できない不可逆操作（理由つき）。「対応が進行中」に出す。承認の条件は core が判定した値で、ここは並べるだけ。
export interface BlockedOperationRow {
  key: string;
  summary: string;
  title: string;
  href: string;
  reason: string;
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
      reason:
        APPROVAL_BLOCKED_REASON_TEXT[o.approval_blocked_reason ?? ""] ??
        "いまは承認できません。",
    }));
}

// 更新日時だけが変わった取り込み元（確認用の通知）。課題ごとに 1 行。
export interface UpdateNoticeRow {
  key: string;
  challengeId: string;
  title: string;
  href: string;
}

export function buildUpdateNoticeRows(
  agent: Pick<Workspace, "name">,
  nh: StatusNeedsHuman,
  titleOf: (challengeId: string) => string,
): UpdateNoticeRow[] {
  const needsReview = new Set(
    nh.discrepancies
      .filter((d) => d.cycle_only !== true && d.notification_only !== true)
      .map((d) => d.challenge_id),
  );
  return uniqueByChallenge(
    nh.discrepancies.filter(
      (d) => d.notification_only === true && !needsReview.has(d.challenge_id),
    ),
  ).map((d) => ({
    key: `source-updated:${d.challenge_id}`,
    challengeId: d.challenge_id,
    title: titleOf(d.challenge_id),
    href: challengeHref(agent.name, d.challenge_id),
  }));
}
