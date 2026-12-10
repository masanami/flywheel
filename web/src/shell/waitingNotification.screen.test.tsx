import { act, cleanup, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { nhBase, openAgents } from "../testing/agents.tsx";
import { FakeEventSource } from "../testing/fakes.ts";
import { installNotification } from "../testing/notification.ts";
import { WAITING_LABELS } from "./waiting.ts";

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
  let served = 0;
  await openAgents([{ name: "alpha" }, { name: "beta" }], hash, {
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
  const reread = async (next: Fleet | "fail") => {
    const before = served;
    current = next;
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
    [
      "AC-831d22b9: main マージ（release）の承認",
      { operations: [operation("OP-1")] },
    ],
  ])("%s の待ちが 1 件増えると、通知が 1 回出る", async (_, part) => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({ alpha: part });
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

  it.each(["delete", "external_send", "other"])(
    "AC-2c4ed183: main マージ以外の不可逆操作（%s）の承認が増えても通知しない",
    async (kind) => {
      const { created } = installNotification();
      const { reread } = await openTab({});
      await expectSilent(reread, created, {
        alpha: { operations: [operation("OP-1", kind)] },
      });
    },
  );

  it.each([
    ["AC-8e30005b: 取り込み元の確認", { discrepancies: [discrepancy] } as Part],
    ["AC-13604fe1: 予算の増額", { budget_exhausted: [budget] } as Part],
    ["AC-9b87f467: トリアージ", { triage: [triage] } as Part],
    ["AC-00f664fc: スロットの片付け", { slots: [slot] } as Part],
  ])("%s の待ちが増えても通知しない", async (_, part) => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await expectSilent(reread, created, { alpha: part });
  });

  it("AC-d3ef7923: 同じ課題が計画の承認待ちから完了確認待ちへ移ると、通知が 1 回出る", async () => {
    const { created } = installNotification();
    const { reread } = await openTab(challenges(plan("C-1")));
    await reread(challenges(completion("C-1")));
    expect(created).toHaveLength(1);
  });

  it("AC-dc73a57c: 対象が 2 件と対象外が 1 件増えると、題の件数は 2", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({
      alpha: { challenges: [plan("C-1"), answer("C-2")], slots: [slot] },
    });
    expect(created.map((n) => n.title)).toEqual([
      "あなた待ちが 2 件増えました",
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
    [WAITING_LABELS.plan_approval, plan("C-1")],
    [WAITING_LABELS.completion_approval, completion("C-1")],
    [WAITING_LABELS.answer, answer("C-1")],
  ])(
    "AC-3a8fe878: 1 件の通知の題は種類の言葉「%s」を含む",
    async (word, item) => {
      const { created } = installNotification();
      const { reread } = await openTab({});
      await reread(challenges(item));
      expect(created[0]?.title).toBe(`あなた待ち: ${word}`);
    },
  );

  it("AC-861a9a4e: main マージの承認の通知の題は「main マージの承認」を含む", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({ alpha: { operations: [operation("OP-1")] } });
    expect(created[0]?.title).toBe("あなた待ち: main マージの承認");
  });

  it("AC-a101c730: 1 件の通知の本文は課題の題名とエージェントの名前を含む", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({ beta: { challenges: [plan("C-1", "通知を足す")] } });
    expect(created[0]?.options.body).toContain("通知を足す");
    expect(created[0]?.options.body).toContain("beta");
  });

  it("AC-e4ebb9bc: 課題の題名を読めないとき、本文は課題の ID を含む", async () => {
    const { created } = installNotification();
    const { reread } = await openTab({});
    await reread({
      alpha: {
        operations: [operation("OP-1", "release", { challengeId: "C-42" })],
      },
    });
    expect(created[0]?.options.body).toContain("C-42");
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

  it("AC-405bb4f1: まとめた通知の題は増えた件数を含む", async () => {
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

  it("AC-e992c7a7: 1 件の通知を押すと、そのエージェントのその課題の詳細が開く", async () => {
    await clickNotification({ beta: { challenges: [plan("C-1")] } });
    expect(window.location.hash).toBe("#/a/beta/challenges/C-1");
  });

  it("AC-114e20e2: main マージの承認の通知を押すと、操作の challenge_id の課題の詳細が開く", async () => {
    await clickNotification({
      alpha: {
        operations: [operation("OP-1", "release", { challengeId: "C-42" })],
      },
    });
    expect(window.location.hash).toBe("#/a/alpha/challenges/C-42");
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
