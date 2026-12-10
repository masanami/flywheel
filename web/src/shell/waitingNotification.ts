import type { StatusNeedsHuman } from "../api/types.gen.ts";
import { OPERATION_KIND_LABELS } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { hrefOf } from "./route.ts";
import { WAITING_LABELS, fleetWaiting, waitingEntries } from "./waiting.ts";

// あなた待ちが増えたかの判定と、ブラウザの通知の文面・行き先（docs/features/waiting-browser-notification.md）。

// 通知の対象は 4 種類だけ。release は、不可逆操作の承認のうち main マージ。
type NotifiedKind =
  | "plan_approval"
  | "completion_approval"
  | "answer"
  | "release";

const KIND_WORDS: Record<NotifiedKind, string> = {
  plan_approval: WAITING_LABELS.plan_approval,
  completion_approval: WAITING_LABELS.completion_approval,
  answer: WAITING_LABELS.answer,
  release: `${OPERATION_KIND_LABELS.release}の承認`,
};

export interface NotifiedWaiting {
  // 同じ待ちかどうかの鍵（エージェント・種類・課題か操作の ID）。
  key: string;
  agent: string;
  kind: NotifiedKind;
  challengeId: string;
  // 横断のあなた待ちの課題の一覧から読めないときは null。
  challengeTitle: string | null;
}

// エージェントごとの、前に読めた対象の待ちの鍵。載っていないエージェントは、まだ一度も読めていない。
export type WaitingBaseline = ReadonlyMap<string, ReadonlySet<string>>;

function notifiedOf(agent: string, nh: StatusNeedsHuman): NotifiedWaiting[] {
  const entries = waitingEntries(nh);
  const titles = new Map(nh.challenges.map((c) => [c.id, c.title]));
  const item = (
    kind: NotifiedKind,
    id: string,
    challengeId: string,
  ): NotifiedWaiting => ({
    key: JSON.stringify([agent, kind, id]),
    agent,
    kind,
    challengeId,
    challengeTitle: titles.get(challengeId) || null,
  });
  const byChallenge = [
    "plan_approval",
    "completion_approval",
    "answer",
  ] as const;
  return [
    ...byChallenge.flatMap((kind) =>
      entries[kind].map((c) => item(kind, c.id, c.id)),
    ),
    ...entries.operation
      .filter((o) => o.kind === "release")
      .map((o) => item("release", o.id, o.challenge_id)),
  ];
}

// 前に読めた値と要素ごとに比べ、増えた待ちと次の基準を返す。読めないエージェント（取得の失敗・
// unreadable_workspaces・一覧に無い）は比べず、前の値を残す（読めないことを 0 件と扱わない）。
export function compareWaiting(
  baseline: WaitingBaseline,
  live: Pick<LiveState, "needsHuman" | "fleetError">,
): { baseline: WaitingBaseline; added: NotifiedWaiting[] } {
  const next = new Map(baseline);
  const added: NotifiedWaiting[] = [];
  for (const { name } of live.needsHuman?.workspaces ?? []) {
    const waiting = fleetWaiting(live, name);
    if (waiting.state !== "ready") continue;
    const items = notifiedOf(name, waiting.needsHuman);
    const before = baseline.get(name);
    // 初めて読めたエージェントは基準にするだけ（開いた時点で在る待ちは知らせない）。
    if (before) added.push(...items.filter((i) => !before.has(i.key)));
    next.set(name, new Set(items.map((i) => i.key)));
  }
  return { baseline: next, added };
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
      title: `あなた待ち: ${KIND_WORDS[first.kind]}`,
      body: `${first.challengeTitle ?? first.challengeId}\n${first.agent}`,
      tag,
      href: hrefOf({
        kind: "challenge",
        name: first.agent,
        id: first.challengeId,
        view: "tree",
      }),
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
