import type { StatusNeedsHuman } from "../api/types.gen.ts";
import { OPERATION_KIND_LABELS } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { hrefOf } from "./route.ts";
import {
  WAITING_LABELS,
  type WaitingKind,
  fleetWaiting,
  stuckTarget,
  waitingEntries,
} from "./waiting.ts";

// あなた待ち（人まで上がった待ち）が増えたかの判定と、ブラウザの通知の文面・行き先（docs/features/waiting-browser-notification.md）。

export interface NotifiedWaiting {
  // 同じ待ちかどうかの鍵（エージェント・種類・種類ごとの ID）。stalled・待ち始めた時刻は入れない。
  key: string;
  agent: string;
  kind: WaitingKind;
  // 通知の題に入れる種類の言葉（不可逆操作の承認は操作の種類の言葉に「の承認」を付ける）。
  kindWord: string;
  // 課題に結び付かない待ち（スロットの片付け）は null。
  challengeId: string | null;
  // 課題の題名（循環は全 ID）。読めないときは null。
  challengeTitle: string | null;
}

// エージェントごとの、前に読めた対象の待ちの鍵。載っていないエージェントは、まだ一度も読めていない。
export type WaitingBaseline = ReadonlyMap<string, ReadonlySet<string>>;

// 要素の選び方は waitingEntries をそのまま使う（左の列・上の帯の件数と同じ数え方）。
function notifiedOf(agent: string, nh: StatusNeedsHuman): NotifiedWaiting[] {
  const entries = waitingEntries(nh);
  const titles = new Map(nh.challenges.map((c) => [c.id, c.title]));
  // 上げる途中の問いの課題は完了なので、needs_human の課題には無い。問いが持つ題名を使う。
  for (const q of entries.operation_question)
    if (!titles.has(q.challenge_id))
      titles.set(q.challenge_id, q.challenge_title);
  const item = (
    kind: WaitingKind,
    id: string,
    challengeId: string | null,
    kindWord = WAITING_LABELS[kind],
  ): NotifiedWaiting => ({
    key: JSON.stringify([agent, kind, id]),
    agent,
    kind,
    kindWord,
    challengeId,
    challengeTitle: (challengeId && titles.get(challengeId)) || null,
  });
  const operationWord = (kind: string) =>
    `${(OPERATION_KIND_LABELS as Record<string, string>)[kind] ?? kind}の承認`;
  return [
    ...entries.plan_approval.map((c) => item("plan_approval", c.id, c.id)),
    ...entries.completion_approval.map((c) =>
      item("completion_approval", c.id, c.id),
    ),
    ...entries.operation.map((o) =>
      item("operation", o.id, o.challenge_id, operationWord(o.kind)),
    ),
    // 同じ操作が別の問いを出したときは別の待ち（問いの番号を鍵に入れる）。
    ...entries.operation_question.map((q) =>
      item(
        "operation_question",
        `${q.operation_id}\u0000${q.id}`,
        q.challenge_id,
      ),
    ),
    ...entries.answer.map((c) => item("answer", c.id, c.id)),
    ...entries.discrepancy.map((d) =>
      item("discrepancy", d.challenge_id, d.challenge_id),
    ),
    // 予算の増額は、同じ課題の別のタスクの枠が尽きたときも別の待ち。
    ...entries.budget.map((b) =>
      item(
        "budget",
        `${b.challenge_id}\u0000${b.task_id ?? ""}`,
        b.challenge_id,
      ),
    ),
    ...entries.triage.map((t) =>
      item("triage", t.challenge_id, t.challenge_id),
    ),
    ...entries.slot.map((sl) => item("slot", sl.slot_id, null)),
    ...entries.halted_cycle.map((h) => item("halted_cycle", h.cycle_id, null)),
    ...entries.stuck.map((entry): NotifiedWaiting => {
      const { key, challengeId, title } = stuckTarget(agent, entry);
      return {
        key,
        agent,
        kind: "stuck",
        kindWord: WAITING_LABELS.stuck,
        challengeId,
        challengeTitle: title || titles.get(challengeId) || null,
      };
    }),
  ];
}

// 前に読めた値と要素ごとに比べ、増えた待ちと次の基準を返す。読めないエージェント（取得の失敗・
// unreadable_workspaces・一覧に無い）は比べず、前の値を残す（読めないことを 0 件と扱わない）。
export function compareWaiting(
  baseline: WaitingBaseline,
  live: Pick<LiveState, "needsHuman" | "fleetError">,
): {
  baseline: WaitingBaseline;
  added: NotifiedWaiting[];
  current: Map<string, NotifiedWaiting[]>;
  changed: Set<string>;
} {
  const current = new Map<string, NotifiedWaiting[]>();
  const changed = new Set<string>();
  const next = new Map(baseline);
  const added: NotifiedWaiting[] = [];
  for (const { name } of live.needsHuman?.workspaces ?? []) {
    const waiting = fleetWaiting(live, name);
    if (waiting.state !== "ready") continue;
    const items = notifiedOf(name, waiting.needsHuman);
    const before = baseline.get(name);
    // 初めて読めたエージェントは基準にするだけ（開いた時点で在る待ちは知らせない）。
    if (before) added.push(...items.filter((i) => !before.has(i.key)));
    current.set(name, items);
    const keys = new Set(items.map((i) => i.key));
    if (
      !before ||
      before.size !== keys.size ||
      items.some((i) => !before.has(i.key))
    )
      changed.add(name);
    next.set(name, keys);
  }
  return { baseline: next, added, current, changed };
}

export interface WaitingMessage {
  title: string;
  body: string;
  // 同じ待ちを知らせるタブはどれも同じ値になり、OS の側で 1 つの通知に置き換わる。
  tag: string;
  // 押したときの行き先（URL のハッシュ）。
  href: string;
}

// 1 回の読み直しで増えた待ちを、1 つの通知にする。増えていなければ null。
export function messageOf(
  added: readonly NotifiedWaiting[],
): WaitingMessage | null {
  const [first] = added;
  if (!first) return null;
  const tag = `flywheel-waiting:${JSON.stringify(added.map((a) => a.key).sort())}`;
  if (added.length === 1) {
    return {
      title: `あなた待ち: ${first.kindWord}`,
      body: `${first.challengeTitle ?? first.challengeId ?? ""}${first.challengeId ? "\n" : ""}${first.agent}`,
      tag,
      href: hrefOf(
        first.challengeId
          ? {
              kind: "challenge",
              name: first.agent,
              id: first.challengeId,
              view: "tree",
            }
          : { kind: "agent", name: first.agent, screen: "waiting" },
      ),
    };
  }
  const agents = [...new Set(added.map((a) => a.agent))];
  return {
    title: `あなた待ちが ${added.length} 件増えました`,
    body: agents.join("、"),
    tag,
    href: hrefOf(
      agents.length === 1
        ? { kind: "agent", name: first.agent, screen: "waiting" }
        : { kind: "all" },
    ),
  };
}
