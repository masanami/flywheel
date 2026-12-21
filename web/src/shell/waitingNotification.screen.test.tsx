import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { StatusNeedsHuman, Stuck } from "../api/types.gen.ts";
import type { LiveState } from "../live/useLive.ts";
import { nhBase, openAgents } from "../testing/agents.tsx";
import { FakeEventSource, emptyStatus } from "../testing/fakes.ts";
import { installNotification } from "../testing/notification.ts";
import {
  WAITING_LABELS,
  fleetWaitingCount,
  waitingCounts,
  waitingEntries,
} from "./waiting.ts";

// あなた待ちが増えたらブラウザの通知で知らせる（枠を描いて確かめる）。#1823

const challenge = (id: string, status: string, title: string) => ({
  id,
  status,
  status_label: status,
  title,
});
const plan = (id: string, title = `計画の課題 ${id}`) =>
  challenge(id, "awaiting_plan_approval", title);
const completion = (id: string) =>
  challenge(id, "awaiting_completion_approval", `完了の課題 ${id}`);
const answer = (id: string) =>
  challenge(id, "awaiting_human", `回答の課題 ${id}`);
const operation = (
  id: string,
  kind = "release",
  { approvable = true, challengeId = "C-9" } = {},
) => ({
  approvable,
  approval_blocked_reason: approvable ? null : "まだ承認できません",
  challenge_id: challengeId,
  id,
  kind,
  state: "pending",
  summary: `操作 ${id}`,
});
const discrepancy = {
  challenge_id: "C-5",
  kinds: ["source_closed"],
  stalled: false,
  wait_started_at: null,
};
const budget = {
  challenge_id: "C-6",
  impl_remaining_usd: 0,
  plan_version: 1,
  review_remaining_usd: 0,
  stalled: false,
  wait_started_at: null,
};
const triage = {
  challenge_id: "C-7",
  reason: "分類できない",
  run_id: "R-1",
  stalled: false,
  wait_started_at: null,
};
const slot = {
  path: "/w/slot",
  repo: "o/r",
  run_id: null,
  slot_id: "S-1",
  stalled: false,
  wait_started_at: null,
};

type Part = Partial<Record<keyof typeof nhBase, unknown[]>>;
interface Fleet {
  alpha?: Part;
  beta?: Part;
  unreadable?: string[];
}
const AGENTS = ["alpha", "beta"] as const;
const body = (f: Fleet) => {
  const unreadable: string[] = f.unreadable ?? [];
  return {
    unreadable_workspaces: unreadable,
    workspaces: AGENTS.filter((n) => !unreadable.includes(n)).map((name) => ({
      name,
      needs_human: { ...nhBase, ...f[name] },
    })),
  };
};

// タブを開く。reread は、横断のあなた待ちを next（"fail" は取得の失敗）にして読み直させる。
async function openTab(initial: Fleet, hash = "#/a/alpha/waiting") {
  let current: Fleet | "fail" = initial;
  // alpha の status.supervisor_checking（SV が確認中の課題。needs-human には載らない）。
  let checking: unknown[] = [];
  let served = 0;
  await openAgents([{ name: "alpha" }, { name: "beta" }], hash, {
    "/api/v1/workspaces/alpha/status": () =>
      new Response(
        JSON.stringify({
          ...emptyStatus,
          supervisor_checking: { challenges: checking, count: checking.length },
        }),
      ),
    "/api/v1/needs-human": () => {
      served++;
      return current === "fail"
        ? new Response("{}", { status: 500 })
        : new Response(JSON.stringify(body(current)));
    },
  });
  const settle = async (before: number) => {
    await waitFor(() => expect(served).toBeGreaterThan(before));
    await act(() => new Promise((r) => setTimeout(r, 20)));
  };
  await settle(0);
  const reread = async (next: Fleet | "fail", sv: unknown[] = []) => {
    const before = served;
    current = next;
    checking = sv;
    await act(async () => {
      FakeEventSource.latest.send({
        type: "workspace_changed",
        workspace: "alpha",
      });
    });
    await settle(before);
  };
  return { reread };
}

// next への読み直しで通知が出ないことを確かめる。続けて alpha に待ちを 1 件足し、出た通知がその 1 件だけで
// あることまで見る（読み直しが判定に届いていないための「0 回」を通さない）。
async function expectSilent(
  reread: (f: Fleet) => Promise<void>,
  created: { options: NotificationOptions }[],
  next: Fleet,
) {
  await reread(next);
  expect(created).toHaveLength(0);
  await reread({
    ...next,
    alpha: {
      ...next.alpha,
      challenges: [
        ...(next.alpha?.challenges ?? []),
        plan("C-99", "後から足した課題"),
      ],
    },
  });
  expect(created).toHaveLength(1);
  expect(created[0]?.options.body).toContain("後から足した課題");
}

const challenges = (...list: unknown[]): Fleet => ({
  alpha: { challenges: list },
});

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("増えたかの判定", () => {
  it.each(["SV", "親"])(
    "%s の保留が2時間後に回答待ちに移ると1件増え、同じ鍵で1回だけ通知する",
    async (route) => {
      const { created } = installNotification("granted");
      const { reread } = await openTab({});
      const id = route === "SV" ? "C-1" : "C-2";
      const row = {
        ...answer(id),
        stalled: false,
        wait_started_at: "2026-12-01T00:00:00Z",
      };
      await reread({}, route === "SV" ? [row] : []);
      expect(created).toHaveLength(0);
      const waiting = challenges(row);
      const live = (fleet: Fleet) =>
        ({ needsHuman: body(fleet), fleetError: null }) as LiveState;
      const next = live(waiting);
      const nh = next.needsHuman?.workspaces[0]?.needs_human;
      if (!nh) throw new Error("alpha の待ちがありません");
      expect(waitingEntries(nh).answer).toEqual([row]);
      expect(fleetWaitingCount(live({}), "alpha")).toBe(0);
      expect(fleetWaitingCount(next, "alpha")).toBe(1);
      await reread(waiting);
      await reread(waiting);
      expect(created).toHaveLength(1);
      expect(created[0]?.title).toContain("あなた待ち: 回答");
      const key = JSON.stringify(["alpha", "answer", id]);
      expect(created[0]?.options.tag).toBe(
        `flywheel-waiting:${JSON.stringify([key])}`,
      );
    },
  );

  it.each(["rate_limited", "interrupted"])(
    "AC-73cbf050: %s が2時間後に待ちに上がると通知と待ちのトーストが1回ずつ出る",
    async (reason) => {
      const { created } = installNotification("granted");
      const { reread } = await openTab({});
      const cycle = {
        cycle_id: "Y-1",
        end_reason: reason,
        stalled: false,
        wait_started_at: "2026-12-02T00:00:00Z",
      };
      const waiting = { alpha: { halted_cycles: [cycle] } };
      await reread({});
      expect(created).toHaveLength(0);
      expect(screen.queryByTestId("toast")).toBeNull();
      await reread(waiting);
      await reread(waiting);
      expect(created).toHaveLength(1);
      expect(created[0]?.title).toContain(WAITING_LABELS.halted_cycle);
      const toast = screen.getByTestId("toast");
      expect(toast).toHaveAttribute("data-sticky", "false");
      expect(toast).toHaveTextContent(WAITING_LABELS.halted_cycle);
    },
  );

  it("AC-3c7c8900: タブを開いて最初に読めた待ちは通知しない", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1")));
    expect(created).toHaveLength(0);
    await expectSilent(reread, created, challenges(plan("C-1")));
  });

  it.each([
    ["AC-9756d90e: 計画の承認", { challenges: [plan("C-1")] }],
    ["AC-bd2b9072: 完了確認", { challenges: [completion("C-1")] }],
    ["AC-06b98d51: 回答", { challenges: [answer("C-1")] }],
    ["AC-41a1669c: 取り込み元の確認", { discrepancies: [discrepancy] } as Part],
    ["AC-d5b572b6: 予算の増額", { budget_exhausted: [budget] } as Part],
    ["AC-bef7e45c: トリアージ", { triage: [triage] } as Part],
    ["AC-04bc28a5: スロットの片付け", { slots: [slot] } as Part],
  ])("%s の待ちが 1 件増えると、通知が 1 回出る", async (_, part) => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({ alpha: part });
    expect(created).toHaveLength(1);
  });

  it.each(["release", "delete", "external_send", "other"])(
    "AC-711b6fbc: 承認できる不可逆操作（%s）の承認の待ちが 1 件増えると、通知が 1 回出る",
    async (kind) => {
      const { created } = installNotification();
      const { reread } = await openTab({});
      await reread({ alpha: { operations: [operation("OP-1", kind)] } });
      expect(created).toHaveLength(1);
    },
  );

  it("AC-e5874108: 同じ課題の別のタスクの予算の増額の待ちが増えると、通知が 1 回出る", async () => {
    const { created } = installNotification();
    const first = { ...budget, task_id: "T-1" };
    const { reread } = await openTab({ alpha: { budget_exhausted: [first] } });
    await reread({
      alpha: { budget_exhausted: [first, { ...budget, task_id: "T-2" }] },
    });
    expect(created).toHaveLength(1);
  });

  it("AC-240a081f: 承認できない不可逆操作が増えても通知しない", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await expectSilent(reread, created, {
      alpha: {
        operations: [operation("OP-1", "release", { approvable: false })],
      },
    });
  });

  it.each([
    ["cycle_only", { cycle_only: true }],
    ["notification_only", { notification_only: true }],
  ])(
    "AC-4879def2: %s の取り込み元の確認が増えても通知しない",
    async (_, flag) => {
      const { created } = installNotification();
      const { reread } = await openTab({});
      await expectSilent(reread, created, {
        alpha: { discrepancies: [{ ...discrepancy, ...flag }] },
      });
    },
  );

  it("AC-95b47f21: SV が確認中の課題（人の一覧に無い）が増えても通知しない", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    // 確認中の課題は needs-human の課題の一覧に載らない（status.supervisor_checking にだけ在る）。
    const svChecking = answer("C-1");
    await reread({ alpha: {} }, [svChecking]);
    expect(created).toHaveLength(0);
    // 確認中の課題が在る状態で別の待ちが増えたとき、出た通知はその 1 件だけ。
    await reread(
      { alpha: { challenges: [plan("C-99", "後から足した課題")] } },
      [svChecking],
    );
    expect(created).toHaveLength(1);
    expect(created[0]?.options.body).toContain("後から足した課題");
  });

  it("AC-f0344418: SV が確認中だった課題が、上がって回答の待ちに現れると通知が 1 回出る", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    const svChecking = answer("C-1");
    await reread({}, [svChecking]);
    expect(created).toHaveLength(0);
    // SV が上げた: status.supervisor_checking から外れ、needs-human の回答の待ちに現れる。
    await reread(challenges(svChecking));
    expect(created).toHaveLength(1);
    expect(created[0]?.title).toBe(`あなた待ち: ${WAITING_LABELS.answer}`);
  });

  it("AC-a9783eba: 同じ待ちの停滞中の印だけが偽から真へ変わっても通知しない", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({ alpha: { triage: [triage] } });
    await expectSilent(reread, created, {
      alpha: { triage: [{ ...triage, stalled: true }] },
    });
  });

  it("AC-d3ef7923: 同じ課題が計画の承認待ちから完了確認待ちへ移ると、通知が 1 回出る", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1")));
    await reread(challenges(completion("C-1")));
    expect(created).toHaveLength(1);
  });

  it("AC-878a7301: 種類の違う待ちが 3 件増えると、題の件数は 3", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({
      alpha: { challenges: [plan("C-1"), answer("C-2")], slots: [slot] },
    });
    expect(created.map((n) => n.title)).toEqual([
      "あなた待ちが 3 件増えました",
    ]);
  });

  it("AC-fa2a8415: 1 件が片付き別の 1 件が現れると（件数は同じ）、現れた 1 件の通知が 1 回出る", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1")));
    await reread(challenges(plan("C-2")));
    expect(created).toHaveLength(1);
    expect(created[0]?.options.body).toContain("計画の課題 C-2");
  });

  it("AC-2aee93f6: 待ちが減っただけの読み直しでは通知しない", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1"), plan("C-2")));
    await expectSilent(reread, created, challenges(plan("C-1")));
  });

  it("AC-59fd7326: 待ちが変わらない読み直しでは通知しない", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1")));
    await expectSilent(reread, created, challenges(plan("C-1")));
  });

  it("AC-71f40056: 取得に失敗した回の後、失敗の前と同じ待ちを読んでも通知しない", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1")));
    await reread("fail");
    await screen.findByText(/集約の読み込みに失敗/);
    await expectSilent(reread, created, challenges(plan("C-1")));
  });

  it("AC-42964cd6: 読めないワークスペースが読めるようになり、前から在った待ちを読んでも通知しない", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1")));
    await reread({ unreadable: ["alpha"] });
    await expectSilent(reread, created, challenges(plan("C-1")));
  });

  it("AC-a5ad4f66: 一度片付いた待ちが再び現れると、通知が 1 回出る", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1")));
    await reread(challenges());
    expect(created).toHaveLength(0);
    await reread(challenges(plan("C-1")));
    expect(created).toHaveLength(1);
  });
});

describe("通知の中身", () => {
  it.each([
    [WAITING_LABELS.plan_approval, { challenges: [plan("C-1")] }],
    [WAITING_LABELS.completion_approval, { challenges: [completion("C-1")] }],
    [WAITING_LABELS.answer, { challenges: [answer("C-1")] }],
    [WAITING_LABELS.discrepancy, { discrepancies: [discrepancy] }],
    [WAITING_LABELS.budget, { budget_exhausted: [budget] }],
    [WAITING_LABELS.triage, { triage: [triage] }],
    [WAITING_LABELS.slot, { slots: [slot] }],
  ])(
    "AC-b54d1f1b: 1 件の通知の題は種類の言葉「%s」を含む",
    async (word, part) => {
      const { created } = installNotification();
      const { reread } = await openTab({});
      await reread({ alpha: part as Part });
      expect(created[0]?.title).toBe(`あなた待ち: ${word}`);
    },
  );

  it.each([
    ["release", "main マージ"],
    ["delete", "削除"],
    ["external_send", "外部送信"],
    ["other", "その他"],
  ])(
    "AC-b6ab0aea: 不可逆操作（%s）の承認の通知の題は「%s の承認」を含む",
    async (kind, word) => {
      const { created } = installNotification();
      const { reread } = await openTab({});
      await reread({ alpha: { operations: [operation("OP-1", kind)] } });
      expect(created[0]?.title).toBe(`あなた待ち: ${word}の承認`);
    },
  );

  it("AC-c8e2096b: 1 件の通知の本文は課題の題名とエージェントの名前を含む", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({ beta: { challenges: [plan("C-1", "通知を足す")] } });
    expect(created[0]?.options.body).toContain("通知を足す");
    expect(created[0]?.options.body).toContain("beta");
  });

  it("AC-131623bc: 課題の題名を読めないとき、本文は課題の ID を含む", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({
      alpha: {
        operations: [operation("OP-1", "release", { challengeId: "C-42" })],
      },
    });
    expect(created[0]?.options.body).toContain("C-42");
  });

  it("AC-798a6092: スロットの片付けの通知の本文はエージェントの名前を含む", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({ beta: { slots: [slot] } });
    expect(created[0]?.options.body).toContain("beta");
  });

  const three: Fleet = {
    alpha: { challenges: [plan("C-1"), answer("C-2")] },
    beta: { challenges: [completion("C-3")] },
  };

  it("AC-0f2064a4: 2 件以上増えても、通知は 1 回だけ出る", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread(three);
    expect(created).toHaveLength(1);
  });

  it("AC-878a7301: まとめた通知の題は増えた件数を含む", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread(three);
    expect(created[0]?.title).toBe("あなた待ちが 3 件増えました");
  });

  it("AC-d93eef23: まとめた通知の本文は、増えた待ちのすべてのエージェントの名前を含む", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread(three);
    expect(created[0]?.options.body).toContain("alpha");
    expect(created[0]?.options.body).toContain("beta");
  });

  it("AC-ba3525af: タブが隠れていても、通知が 1 回出る", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    await reread(challenges(plan("C-1")));
    expect(created).toHaveLength(1);
  });

  it("AC-34400e15: 同じ待ちを 2 つのタブが知らせると、同じ tag になる（renotify は付けない）", async () => {
    const { created } = installNotification();
    for (let tab = 0; tab < 2; tab++) {
      const { reread } = await openTab({});
      await reread(challenges(plan("C-1"), answer("C-2")));
      cleanup();
    }
    expect(created).toHaveLength(2);
    expect(created[0]?.options.tag).toBeTruthy();
    expect(created[1]?.options.tag).toBe(created[0]?.options.tag);
    expect(created[0]?.options).not.toHaveProperty("renotify");
  });
});

describe("押したときの行き先", () => {
  // 待ちを next にして出た通知を押す。
  async function clickNotification(next: Fleet, from = "#/a/alpha/waiting") {
    const { created } = installNotification();
    const focus = vi.spyOn(window, "focus").mockImplementation(() => {});
    const { reread } = await openTab({}, from);
    await reread(next);
    const [notification] = created;
    if (!notification) throw new Error("通知が出ていない");
    await act(async () => {
      notification.onclick?.();
    });
    return { notification, focus };
  }

  it("AC-c763a3ee: 1 件の通知を押すと、そのエージェントのその課題の詳細が開く", async () => {
    await clickNotification({ beta: { challenges: [plan("C-1")] } });
    expect(window.location.hash).toBe("#/a/beta/challenges/C-1");
  });

  it("AC-d0fab408: 不可逆操作の承認の通知を押すと、操作の challenge_id の課題の詳細が開く", async () => {
    await clickNotification({
      alpha: {
        operations: [operation("OP-1", "release", { challengeId: "C-42" })],
      },
    });
    expect(window.location.hash).toBe("#/a/alpha/challenges/C-42");
  });

  it("AC-e53c93b7: スロットの片付けの通知を押すと、そのエージェントの「あなた待ち」が開く", async () => {
    await clickNotification({ beta: { slots: [slot] } }, "#/all");
    expect(window.location.hash).toBe("#/a/beta/waiting");
  });

  it("AC-4d484e16: 通知を押すと、通知が閉じる", async () => {
    const { notification } = await clickNotification(challenges(plan("C-1")));
    expect(notification.close).toHaveBeenCalledTimes(1);
  });

  it("AC-c74bed48: 通知を押すと window.focus() が呼ばれる", async () => {
    const { focus } = await clickNotification(challenges(plan("C-1")));
    expect(focus).toHaveBeenCalled();
  });

  it("AC-a00b7b6d: 行き先へ移った後、戻る操作で押す前のハッシュに戻る", async () => {
    await clickNotification(challenges(plan("C-1")), "#/a/alpha/work");
    expect(window.location.hash).toBe("#/a/alpha/challenges/C-1");
    await act(async () => {
      window.history.back();
    });
    await waitFor(() => expect(window.location.hash).toBe("#/a/alpha/work"));
  });

  it("AC-2b275ab7: 同じエージェントの 2 件以上の通知を押すと、そのエージェントの「あなた待ち」が開く", async () => {
    await clickNotification(
      { beta: { challenges: [plan("C-1"), answer("C-2")] } },
      "#/all",
    );
    expect(window.location.hash).toBe("#/a/beta/waiting");
  });

  it("AC-71e24632: 複数のエージェントにまたがる通知を押すと「すべて」が開く", async () => {
    await clickNotification({
      alpha: { challenges: [plan("C-1")] },
      beta: { challenges: [answer("C-2")] },
    });
    expect(window.location.hash).toBe("#/all");
  });
});

describe("許可の状態と、判定の場所", () => {
  it.each([
    [
      "AC-e50ab91e: まだ決まっていない（default）",
      "default" as NotificationPermission,
    ],
    ["AC-97a5ba4c: 拒否済み（denied）", "denied" as NotificationPermission],
  ])("%s とき、待ちが増えても通知しない", async (_, permission) => {
    const { created } = installNotification(permission);
    const { reread } = await openTab({});
    await reread(challenges(plan("C-1")));
    expect(created).toHaveLength(0);
  });

  it("AC-19eebbbe: default のまま読んだ後に granted になると、次に増えた待ちで通知が 1 回出る", async () => {
    const { Fake, created } = installNotification("default");
    const { reread } = await openTab({});
    await reread(challenges());
    Fake.permission = "granted";
    await reread(challenges(plan("C-1")));
    expect(created).toHaveLength(1);
  });

  it("AC-030c77c3: 許可の無い間に増えた待ちは、許可した後も通知せず、後から増えた分だけを通知する", async () => {
    const { Fake, created } = installNotification("default");
    const { reread } = await openTab({});
    await reread(challenges(plan("C-1")));
    Fake.permission = "granted";
    await expectSilent(reread, created, challenges(plan("C-1")));
  });

  it("AC-2f194052: Notification が無いブラウザで待ちが増えても、例外を出さない", async () => {
    vi.stubGlobal("Notification", undefined);
    const { reread } = await openTab({});
    await reread(challenges(plan("C-1")));
    // 例外が出れば画面の全体が外れるので、増えた行が出ていることで確かめる。
    expect(await screen.findByText("計画の課題 C-1")).toBeInTheDocument();
  });

  it("通知を作れないブラウザ（生成が例外を投げる）でも、画面は動き続ける", async () => {
    vi.stubGlobal(
      "Notification",
      class {
        static permission = "granted";
        constructor() {
          throw new TypeError("Illegal constructor");
        }
      },
    );
    const { reread } = await openTab({});
    await reread(challenges(plan("C-1")));
    expect(await screen.findByText("計画の課題 C-1")).toBeInTheDocument();
  });

  it("AC-a281bb33: 画面を移っても（あなた待ち → 課題の詳細 → 仕事の状態）、同じ待ちの通知は 1 回だけ", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    const next = challenges(plan("C-1"));
    await reread(next);
    for (const hash of ["#/a/alpha/challenges/C-1", "#/a/alpha/work"]) {
      await act(async () => {
        window.location.hash = hash;
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });
      await reread(next);
    }
    expect(created).toHaveLength(1);
  });
});

describe("止まったまま", () => {
  const verifying: Stuck = {
    reason: "verifying",
    challenge_id: "C-7",
    challenge_title: "検証の課題",
    wait_started_at: "2026-10-01T00:00:00Z",
    stalled: false,
  };
  const release: Stuck = {
    ...verifying,
    reason: "release_checks",
    challenge_id: "C-8",
    operation_id: "O-4",
    challenge_title: "反映の課題",
  };
  const cycle: Stuck = {
    reason: "dependency_cycle",
    challenge_id: "C-2",
    challenge_ids: ["C-2", "C-9", "C-10"],
    wait_started_at: null,
    stalled: false,
  };
  const waiting = (...stuck: Stuck[]) => ({ alpha: { stuck } });
  const cases = [
    {
      entry: verifying,
      reason: "検証が進んでいない",
      id: "C-7",
      subject: "検証の課題",
      target: "C-7",
    },
    {
      entry: release,
      reason: "本番反映がチェックを待っている",
      id: "O-4",
      subject: "反映の課題",
      target: "C-8",
    },
    {
      entry: cycle,
      reason: "依存の循環で始められない",
      id: ["C-2", "C-9", "C-10"],
      subject: "C-2、C-9、C-10",
      target: "C-2",
    },
  ];

  it("3課題の輪を1件とし、ほかの食い違い・予算・止まったサイクルを別に数える", () => {
    const nh: StatusNeedsHuman = {
      ...nhBase,
      discrepancies: [
        {
          ...discrepancy,
          challenge_id: "C-2",
          cycle_only: true,
          kinds: ["dependency_cycle"],
        },
        { ...discrepancy, notification_only: true },
      ],
      budget_exhausted: [{ ...budget, task_id: null }],
      halted_cycles: [
        {
          cycle_id: "Y-1",
          end_reason: "error",
          stalled: false,
          wait_started_at: null,
        },
      ],
    };
    const count = () =>
      fleetWaitingCount(
        {
          connected: true,
          lastUpdated: null,
          workspaces: [],
          listLoaded: true,
          data: {},
          questions: null,
          lastQuestions: null,
          reloadQuestions: async () => {},
          reloadFleet: async () => {},
          loads: () => ({ fleet: 0, questions: 0 }),
          fleetApplied: 0,
          questionsApplied: 0,
          revision: {},
          chatSignal: {},
          loadError: null,
          fleetError: null,
          needsHuman: {
            unreadable_workspaces: [],
            workspaces: [{ name: "alpha", needs_human: nh }],
          },
        },
        "alpha",
      );
    expect(waitingEntries(nh).discrepancy).toEqual([]);
    expect(count()).toBe(2);
    nh.stuck = [cycle];
    expect(count()).toBe(3);
    nh.discrepancies.push({ ...discrepancy, challenge_id: "C-2" });
    nh.stuck.push(verifying, release);
    expect(waitingCounts(nh)).toMatchObject({
      stuck: 3,
      discrepancy: 1,
      budget: 1,
      halted_cycle: 1,
    });
    expect(count()).toBe(6);
  });

  it("理由を要素ごとに表示し、循環には全IDとエージェント名、時刻がある行には経過と停滞印を出す", async () => {
    await openTab(
      waiting(verifying, { ...release, stalled: true }, cycle, {
        ...release,
        operation_id: "O-5",
      }),
    );
    const list = within(screen.getByTestId("waiting-rows"));
    expect(list.getAllByText("止まったまま")).toHaveLength(4);
    for (const { reason, subject, entry } of cases) {
      const reasons = list.getAllByText(reason);
      expect(reasons).toHaveLength(entry === release ? 2 : 1);
      const row = reasons[0]?.closest("li");
      expect(row).toHaveTextContent(subject);
      if (entry === cycle) {
        expect(row).toHaveTextContent("alpha");
        expect(row).not.toHaveTextContent(/待ち|停滞中/);
      } else {
        expect(row).toHaveTextContent(/時間待ち/);
      }
    }
    expect(list.getAllByText("停滞中")).toHaveLength(1);
  });

  it.each(cases)(
    "$entry.reason の行を押すと対象の課題詳細へ直接移る",
    async ({ entry, reason, target }) => {
      await openTab(waiting(entry));
      fireEvent.click(screen.getByRole("link", { name: new RegExp(reason) }));
      await waitFor(() =>
        expect(window.location.hash).toBe(`#/a/alpha/challenges/${target}`),
      );
    },
  );

  it.each(cases)(
    "$entry.reason の追加を1回知らせ、通知を押すと行と同じ詳細へ移る",
    async ({ entry, id, subject, target }) => {
      const { created } = installNotification("granted");
      vi.spyOn(window, "focus").mockImplementation(() => {});
      const { reread } = await openTab({});
      // 時間で上がる待ちは2時間未満の応答から、境界に達した応答へ。
      await reread(waiting());
      expect(created).toHaveLength(0);
      await reread(waiting(entry));
      expect(screen.getByTestId("toast")).toHaveTextContent("止まったまま");
      await reread(waiting(entry));
      await reread(waiting({ ...entry, stalled: true }));
      expect(created).toHaveLength(1);
      const key = JSON.stringify(["alpha", "stuck", entry.reason, id]);
      expect(created[0]).toMatchObject({
        title: "あなた待ち: 止まったまま",
        options: {
          body: `${subject}\nalpha`,
          tag: `flywheel-waiting:${JSON.stringify([key])}`,
        },
      });
      await act(async () => {
        created[0]?.onclick?.();
      });
      expect(window.location.hash).toBe(`#/a/alpha/challenges/${target}`);
    },
  );

  it("初回・取得失敗からの復帰・詳細や時刻の変化では通知せず、再出現と同時追加をまとめて知らせる", async () => {
    const { created } = installNotification("granted");
    const { reread } = await openTab(waiting(release));
    await reread("fail");
    await reread(
      waiting({
        ...release,
        last_execution_detail: "更新",
        wait_started_at: "2026-10-02T00:00:00Z",
      }),
    );
    expect(created).toHaveLength(0);
    await reread(waiting());
    await reread(waiting(release, verifying));
    expect(created).toHaveLength(1);
    expect(created[0]?.title).toBe("あなた待ちが 2 件増えました");
    await reread(
      waiting(release, verifying, {
        ...release,
        operation_id: "O-5",
        challenge_title: "",
      }),
    );
    expect(created).toHaveLength(2);
    expect(created[1]?.options.body).toBe("C-8\nalpha");
  });
});
