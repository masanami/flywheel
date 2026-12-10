import { describe, expect, it } from "vitest";
import type { StatusNeedsHuman } from "../api/types.gen.ts";
import { emptyStatus } from "../testing/fakes.ts";
import {
  type WaitingBaseline,
  compareWaiting,
  messageOf,
} from "./waitingNotification.ts";

// あなた待ちが増えたかの判定と、通知の文面・行き先（純粋な関数）。#1823

const challenge = (id: string, status: string, title = `題名 ${id}`) => ({
  id,
  status,
  title,
});
const plan = (id: string) => challenge(id, "awaiting_plan_approval");
const completion = (id: string) =>
  challenge(id, "awaiting_completion_approval");
const answer = (id: string) => challenge(id, "awaiting_human");
const operation = (id: string, kind: string, approvable = true) => ({
  approvable,
  challenge_id: "C-9",
  id,
  kind,
});

type Part = Partial<Record<keyof StatusNeedsHuman, unknown[]>>;
const read = (
  agents: Record<string, Part>,
  unreadable: string[] = [],
  fleetError: string | null = null,
) => ({
  fleetError,
  needsHuman: {
    unreadable_workspaces: unreadable,
    workspaces: Object.entries(agents).map(([name, part]) => ({
      name,
      needs_human: {
        ...emptyStatus.needs_human,
        ...part,
      } as StatusNeedsHuman,
    })),
  },
});

// 順に読ませ、最後の回の「増えた待ち」を返す。
function addedAfter(...reads: ReturnType<typeof read>[]) {
  let baseline: WaitingBaseline = new Map();
  let added: ReturnType<typeof compareWaiting>["added"] = [];
  for (const r of reads) {
    ({ baseline, added } = compareWaiting(baseline, r));
  }
  return added;
}
const ids = (added: ReturnType<typeof addedAfter>) =>
  added.map((a) => `${a.agent}/${a.kind}/${a.challengeId}`);

describe("compareWaiting", () => {
  it("最初に読めた値は基準にするだけで、増えた待ちは無い", () => {
    expect(addedAfter(read({ alpha: { challenges: [plan("C-1")] } }))).toEqual(
      [],
    );
  });

  it("対象の 4 種類だけを増えた待ちにする", () => {
    const added = addedAfter(
      read({ alpha: {} }),
      read({
        alpha: {
          challenges: [plan("C-1"), completion("C-2"), answer("C-3")],
          operations: [
            operation("OP-1", "release"),
            operation("OP-2", "delete"),
            operation("OP-3", "external_send"),
            operation("OP-4", "other"),
            operation("OP-5", "release", false),
          ],
          budget_exhausted: [{ challenge_id: "C-4" }],
          discrepancies: [{ challenge_id: "C-5", kinds: [] }],
          triage: [{ challenge_id: "C-6" }],
          slots: [{ slot_id: "S-1" }],
        },
      }),
    );
    expect(ids(added)).toEqual([
      "alpha/plan_approval/C-1",
      "alpha/completion_approval/C-2",
      "alpha/answer/C-3",
      "alpha/release/C-9",
    ]);
  });

  it("main マージの承認の鍵は操作の ID（同じ課題の別の操作は増えた待ち）", () => {
    const added = addedAfter(
      read({ alpha: { operations: [operation("OP-1", "release")] } }),
      read({ alpha: { operations: [operation("OP-2", "release")] } }),
    );
    expect(added).toHaveLength(1);
  });

  it("同じ課題の ID でも、エージェントが違えば別の待ち", () => {
    const added = addedAfter(
      read({ alpha: { challenges: [plan("C-1")] }, beta: {} }),
      read({
        alpha: { challenges: [plan("C-1")] },
        beta: { challenges: [plan("C-1")] },
      }),
    );
    expect(ids(added)).toEqual(["beta/plan_approval/C-1"]);
  });

  it("取得に失敗した回は比べず、基準を変えない", () => {
    const same = read({ alpha: { challenges: [plan("C-1")] } });
    expect(
      addedAfter(same, read({ alpha: {} }, [], "Error: 500"), same),
    ).toEqual([]);
  });

  it("読めないワークスペース・一覧に無いワークスペースは前の値を残す", () => {
    const same = read({ alpha: { challenges: [plan("C-1")] } });
    expect(addedAfter(same, read({}, ["alpha"]), same)).toEqual([]);
    expect(addedAfter(same, read({}), same)).toEqual([]);
    expect(addedAfter(same, read({ alpha: {} }, ["alpha"]), same)).toEqual([]);
  });

  it("最初は読めなかったワークスペースは、読めた最初の値を基準にする", () => {
    expect(
      addedAfter(
        read({}, ["alpha"]),
        read({ alpha: { challenges: [plan("C-1")] } }),
      ),
    ).toEqual([]);
  });

  it("無くなった待ちは基準から外し、再び現れたら増えた待ちにする", () => {
    const same = read({ alpha: { challenges: [plan("C-1")] } });
    expect(addedAfter(same, read({ alpha: {} }), same)).toHaveLength(1);
  });
});

describe("messageOf", () => {
  const two = () => [
    read({ alpha: {}, beta: {} }),
    read({
      alpha: { challenges: [plan("C-1")] },
      beta: { challenges: [answer("C-2")] },
    }),
  ];

  it("増えた待ちが無ければ通知しない", () => {
    expect(messageOf([])).toBeNull();
  });

  it("1 件は種類の言葉の題・課題の題名とエージェントの名前の本文・課題の詳細への行き先", () => {
    const m = messageOf(
      addedAfter(
        read({ alpha: {} }),
        read({ alpha: { challenges: [plan("C-1")] } }),
      ),
    );
    expect(m?.title).toBe("あなた待ち: 計画の承認");
    expect(m?.body).toBe("題名 C-1\nalpha");
    expect(m?.href).toBe("#/a/alpha/challenges/C-1");
  });

  it("2 件以上は件数の題・エージェントの名前の本文", () => {
    const m = messageOf(addedAfter(...two()));
    expect(m?.title).toBe("あなた待ちが 2 件増えました");
    expect(m?.body).toBe("alpha、beta");
    expect(m?.href).toBe("#/all");
  });

  it("AC-34400e15: 同じ待ちを知らせる 2 つの判定は、並びが違っても同じ tag になる", () => {
    const first = addedAfter(...two());
    const second = addedAfter(
      read({ beta: {}, alpha: {} }),
      read({
        beta: { challenges: [answer("C-2")] },
        alpha: { challenges: [plan("C-1")] },
      }),
    );
    expect(second.map((a) => a.agent)).toEqual(["beta", "alpha"]);
    expect(messageOf(second)?.tag).toBe(messageOf(first)?.tag);
    expect(messageOf(first.slice(0, 1))?.tag).not.toBe(messageOf(first)?.tag);
  });
});
