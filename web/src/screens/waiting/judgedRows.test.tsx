import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import { ACCEPTED_MS } from "../../parts/decision.ts";
import {
  FakeEventSource,
  emptyStatus,
  fixtures,
  installFakes,
  operationNotice,
} from "../../testing/fakes.ts";

// 「あなた待ち」で押した行の残し方と外し方（読み直しと重なるとき・複数の問い・失敗・件数・フォーカス）。
// 応答は手元で止め、時間は偽のタイマーで進める。docs/features/operation-feedback.md 機能要件 2・3・6。

const BASE = "/api/v1/workspaces/alpha";
const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status });

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.head.innerHTML = "";
  cleanup();
});

const planChallenge = (id: string, title: string) => ({
  id,
  title,
  status: "awaiting_plan_approval",
});
const completionOf = (c: { id: string; title: string }) => ({
  ...c,
  status: "awaiting_completion_approval",
});
const A = planChallenge("C-2", "計画 A");
const B = planChallenge("C-3", "計画 B");

const fleet = (challenges: unknown[]) => ({
  unreadable_workspaces: [],
  workspaces: [
    { name: "alpha", needs_human: { ...emptyStatus.needs_human, challenges } },
  ],
});

const plan = {
  body: "本文",
  brief: null,
  budget_limit_reason: null,
  budget_limit_usd: 30,
  budget_usd: 30,
  has_source_binding: false,
  request_differences: null,
  request_summary: null,
  source_issue_scope: null,
  summary: "方針",
  tasks: [],
  topics: [],
  uses_integration: null,
  version: 1,
};
const summaryOf = (id: string, title: string) => ({
  approval: {
    challenge_id: id,
    kind: "plan",
    plan,
    spec_draft_answers: [],
    title,
    version: 7,
  },
});

// 応答を手元で止める。release で返す。
function gate() {
  let release: (r: Response) => void = () => {};
  const p = new Promise<Response>((res) => {
    release = res;
  });
  return { respond: () => p.then((r) => r.clone()), release };
}
const okApprove = (title: string) =>
  json(200, {
    cycle: { started: true, reason: "started" },
    notice: operationNotice(
      `「${title}」の計画を承認しました。`,
      "実装を始めます。",
    ),
  });

interface World {
  nh: unknown;
  approve: Record<string, () => Response | Promise<Response>>;
  fleetFails: boolean;
  // 止めている間、横断の待ちの読み直しの応答を返さない（release で返す）。
  fleetHold?: ReturnType<typeof gate> | null;
  // true なら、止めるのは次の 1 回の読み直しだけ。
  fleetHoldOnce?: boolean;
  questions: unknown[];
  // 問いへの回答（保留の ID ごと）。
  answers?: Record<string, () => Response | Promise<Response>>;
}

async function show(world: World) {
  window.location.hash = "#/a/alpha/waiting";
  const handlers: Record<string, unknown> = {
    ...fixtures(),
    "/api/v1/needs-human": () => {
      if (world.fleetHold) {
        const h = world.fleetHold;
        if (world.fleetHoldOnce) world.fleetHold = null;
        return h.respond();
      }
      return world.fleetFails ? json(500, {}) : json(200, world.nh);
    },
    "/api/v1/questions": () =>
      json(200, { questions: world.questions, unreadable_workspaces: [] }),
    [`${BASE}/challenges/C-2/approval`]: summaryOf("C-2", "計画 A"),
    [`${BASE}/challenges/C-3/approval`]: summaryOf("C-3", "計画 B"),
  };
  // 応答は押した時に引く（試験の途中で差し替えられる）。
  for (const id of Object.keys(world.approve))
    handlers[`POST ${BASE}/challenges/${id}/approve`] = () =>
      (world.approve[id] as () => Response)();
  for (const id of Object.keys(world.answers ?? {}))
    handlers[`POST ${BASE}/challenges/C-1/holds/${id}/answer`] = () =>
      (world.answers?.[id] as () => Response)();
  const { requests } = installFakes(handlers);
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  await screen.findByTestId("waiting-rows");
  // 時間は、ここから偽のタイマーで進める（最初の読み込みは実時間で待った後）。
  vi.useFakeTimers();
  return { requests };
}

const reread = () =>
  act(async () =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
const advance = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const rowsText = () =>
  screen.queryByTestId("waiting-rows")
    ? within(screen.getByTestId("waiting-rows"))
        .getAllByRole("listitem")
        .filter((li) => li.matches(".waiting-row"))
        .map((li) => li.querySelector(".waiting-title")?.textContent)
    : [];
const rowOf = (title: string) =>
  within(screen.getByTestId("waiting-rows"))
    .getAllByRole("listitem")
    .find(
      (li) => li.querySelector(".waiting-title")?.textContent === title,
    ) as HTMLElement;
const headOf = (li: HTMLElement) =>
  li.querySelector(":scope > .waiting-head") as HTMLElement;
const heading = () => screen.getByRole("heading", { name: /^あなた待ち/ });
const topCount = () => screen.queryByTestId("top-waiting-count");
const railCount = () => screen.queryByTestId("waiting-count");

async function openAndApprove(title: string) {
  const li = rowOf(title);
  if (headOf(li).getAttribute("aria-expanded") !== "true")
    fireEvent.click(headOf(li));
  await advance(0);
  const btn = within(li).getByTestId("plan-panel-approve");
  fireEvent.click(btn);
  return { li, btn };
}

it("(a)(b) 送っている間と ✓ の間に一覧から行が消えても同じ位置に残り、2 秒の直前まで出て、2 秒の後に外れる。件数は送っている間だけ数える", async () => {
  const g = gate();
  const world: World = {
    nh: fleet([A, B]),
    approve: { "C-2": g.respond },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  expect(heading()).toHaveTextContent("2 件");
  expect(topCount()).toHaveTextContent("2");

  const { btn } = await openAndApprove("計画 A");
  expect(btn).toHaveTextContent("送っています");
  // (a) 応答の前に、押した行の無い一覧が届く
  world.nh = fleet([B]);
  await reread();
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  expect(heading()).toHaveTextContent("2 件");
  expect(topCount()).toHaveTextContent("2");
  // 左の列は読み直した一覧のまま
  expect(railCount()).toHaveTextContent("1");

  await act(async () => {
    g.release(okApprove("計画 A"));
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(
    within(rowOf("計画 A")).getByTestId("decision-accepted"),
  ).toHaveTextContent("✓ 承認しました");
  // 受け付けた行は数えない
  expect(heading()).toHaveTextContent("1 件");
  expect(topCount()).toHaveTextContent("1");
  // (b) ✓ の間に、押した行の無い一覧が届く
  world.nh = fleet([B]);
  await reread();
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  await advance(ACCEPTED_MS - 1);
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  await advance(1);
  expect(rowsText()).toEqual(["計画 B"]);
  expect(heading()).toHaveTextContent("1 件");
});

it.each([
  ["同じ課題の待ちがあれば、新しい待ちとして出る（d）", true],
  ["同じ課題の待ちが無ければ、出ない", false],
])(
  "(c) 2 秒の後は、受け付けた後の読み直しが届くまで、古い一覧に行が残っていても出さない。届いたらその内容に従う: %s",
  async (_name, stillWaiting) => {
    const world: World = {
      nh: fleet([A, B]),
      approve: { "C-2": () => okApprove("計画 A") },
      fleetFails: false,
      questions: [],
    };
    await show(world);
    // 受け付けた後に始まる読み直しの応答は、2 秒の後まで届かない（画面が持っている一覧は古く、押した行が残っている）
    world.fleetHold = gate();
    await openAndApprove("計画 A");
    await advance(0);
    expect(
      within(rowOf("計画 A")).getByTestId("decision-accepted"),
    ).toBeVisible();
    await advance(ACCEPTED_MS);
    expect(rowsText()).toEqual(["計画 B"]);
    expect(heading()).toHaveTextContent("1 件");
    expect(topCount()).toHaveTextContent("1");
    // 届いた読み直しの内容に従う
    const hold = world.fleetHold;
    world.fleetHold = null;
    world.nh = fleet(stillWaiting ? [A, B] : [B]);
    await act(async () => {
      hold.release(json(200, world.nh));
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(rowsText()).toEqual(
      stillWaiting ? ["計画 A", "計画 B"] : ["計画 B"],
    );
    expect(heading()).toHaveTextContent(stillWaiting ? "2 件" : "1 件");
    expect(topCount()).toHaveTextContent(stillWaiting ? "2" : "1");
  },
);

it("(c)(d) 合図が続いて予約がある間でも、判断の後に始めた読み直しが同じ課題の待ちを返したら、その行と件数が出る", async () => {
  const world: World = {
    nh: fleet([A, B]),
    approve: { "C-2": () => okApprove("計画 A") },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  // 判断の後に始めた読み直しを止める。
  const first = gate();
  world.fleetHold = first;
  world.fleetHoldOnce = true;
  await openAndApprove("計画 A");
  await advance(0);
  await advance(ACCEPTED_MS);
  expect(rowsText()).toEqual(["計画 B"]);
  // 走っている間に合図が続いて予約ができる。予約の読み直しも止めておく。
  await reread();
  world.fleetHoldOnce = false;
  world.fleetHold = gate();
  await act(async () => {
    first.release(json(200, fleet([A, B])));
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  expect(heading()).toHaveTextContent("2 件");
  expect(topCount()).toHaveTextContent("2");
});

it("受け付けた後に始めた読み直しが成功したら、その内容に従う（同じ課題の待ちが無ければ出ない）", async () => {
  const world: World = {
    nh: fleet([A, B]),
    approve: { "C-2": () => okApprove("計画 A") },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  world.nh = fleet([B]);
  await openAndApprove("計画 A");
  await advance(0);
  await advance(ACCEPTED_MS);
  expect(rowsText()).toEqual(["計画 B"]);
  await reread();
  expect(rowsText()).toEqual(["計画 B"]);
});

it.each(["送っている間", "✓ の間"])(
  "(e) %sに、同じ課題の別の種類の待ちが一覧に現れたら、写しと関係なくすぐ出す",
  async (when) => {
    const g = gate();
    const world: World = {
      nh: fleet([A]),
      approve: { "C-2": g.respond },
      fleetFails: false,
      questions: [],
    };
    await show(world);
    await openAndApprove("計画 A");
    if (when === "✓ の間") {
      await act(async () => {
        g.release(okApprove("計画 A"));
        await vi.advanceTimersByTimeAsync(0);
      });
    }
    world.nh = fleet([completionOf(A)]);
    await reread();
    // 押した行（計画の承認）と、新しい行（完了の承認）が並ぶ。2 秒を待たない
    expect(
      within(screen.getByTestId("waiting-rows"))
        .getAllByRole("listitem")
        .filter((li) => li.matches(".waiting-row"))
        .map((li) => li.getAttribute("data-row-key")),
    ).toEqual(["plan:C-2", "completion:C-2"]);
    expect(heading()).toHaveTextContent(
      when === "送っている間" ? "2 件" : "1 件",
    );
    // 止めた応答を返しておく（送っている間の鍵は、応答が来るまで画面の外に残るので、次の試験へ持ち越さない）
    await act(async () => {
      g.release(okApprove("計画 A"));
      await vi.advanceTimersByTimeAsync(0);
    });
  },
);

it("失敗したとき、読み直した一覧にその待ちがまだあれば行を残して理由を行の中に出す。もう無ければ行を外し、失敗の文を右下に出して閉じるまで残す", async () => {
  const world: World = {
    nh: fleet([A, B]),
    approve: {
      "C-2": () => json(500, { error: { code: "internal", message: "だめ" } }),
      "C-3": () => json(500, { error: { code: "internal", message: "だめ" } }),
    },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  // 待ちがまだある: 行の中に理由が出る。右下には出さない
  const { li } = await openAndApprove("計画 A");
  await advance(0);
  expect(within(li).getAllByRole("alert").length).toBeGreaterThan(0);
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  expect(screen.queryByTestId("operation-text")).toBeNull();
  expect(within(li).getByTestId("plan-panel-approve")).toHaveTextContent(
    "承認",
  );

  // 待ちがもう無い: 応答の前に一覧から消える
  const g = gate();
  world.approve["C-3"] = g.respond;
  await openAndApprove("計画 B");
  world.nh = fleet([A]);
  await reread();
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  await act(async () => {
    g.release(json(500, { error: { code: "internal", message: "だめ" } }));
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(rowsText()).toEqual(["計画 A"]);
  expect(screen.getByTestId("operation-text")).toHaveTextContent(
    "「計画 B」の計画を承認できませんでした。（",
  );
  await advance(60_000);
  expect(screen.getByTestId("operation-text")).toBeVisible();
});

const q = (hold: string) => ({
  awaiting_human: true,
  workspace: "alpha",
  challenge_id: "C-1",
  hold_id: hold,
  question: `問い ${hold}`,
  question_title: `見出し ${hold}`,
  raised_at: "2026-10-12T07:00:00Z",
  task_id: null,
  check: `chk-${hold}`,
  options: [{ id: "a", label: "案A", description: "", button: true }],
  from_status: "awaiting_human",
  run_id: null,
  scope: "challenge",
  supervisor_findings: null,
  supervisor_recommendation: null,
  title: "t",
});
const asker = { id: "C-1", title: "回答待ちの課題", status: "awaiting_human" };

const answerOk = (hold: string) =>
  json(200, {
    cycle: { started: false },
    hold: {},
    notice: operationNotice(
      `「回答待ちの課題」の問いに「案A」で答えました。（${hold}）`,
    ),
  });

async function answerHold(li: HTMLElement, hold: string) {
  const block = li.querySelector(`[data-hold="${hold}"]`) as HTMLElement;
  fireEvent.click(within(block).getByRole("button", { name: "案A" }));
  await act(async () => {
    fireEvent.click(within(block).getByTestId("hold-confirm-send"));
    await vi.advanceTimersByTimeAsync(0);
  });
  return block;
}

it("複数の問い: 1 つに答えると答えた問いだけが ✓ になり、残りには続けて答えられる。2 秒の後に答えた問いだけが外れ、最後の問いに答えると行が外れる", async () => {
  const world: World = {
    nh: fleet([asker]),
    approve: {},
    fleetFails: false,
    questions: [q("H-1"), q("H-2")],
    answers: {
      "H-1": () => {
        world.questions = [q("H-2")];
        return answerOk("H-1");
      },
      "H-2": () => {
        world.questions = [];
        world.nh = fleet([]);
        return answerOk("H-2");
      },
    },
  };
  await show(world);
  const li = within(screen.getByTestId("waiting-rows"))
    .getAllByRole("listitem")
    .find((x) => x.matches(".waiting-row")) as HTMLElement;
  fireEvent.click(headOf(li));
  expect(heading()).toHaveTextContent("1 件");

  const first = await answerHold(li, "H-1");
  expect(within(first).getByTestId("decision-accepted")).toHaveTextContent(
    "✓ 「案A」で答えました",
  );
  // 答えていない問いが残っている行は数える。残りの問いには続けて答えられる
  expect(heading()).toHaveTextContent("1 件");
  expect(topCount()).toHaveTextContent("1");
  const second = li.querySelector('[data-hold="H-2"]') as HTMLElement;
  expect(within(second).getByRole("button", { name: "案A" })).toBeEnabled();
  await advance(ACCEPTED_MS - 1);
  expect(li.querySelector('[data-hold="H-1"]')).not.toBeNull();
  await advance(1);
  // 答えた問いだけが外れ、行は残る
  expect(li.querySelector('[data-hold="H-1"]')).toBeNull();
  expect(li.querySelector('[data-hold="H-2"]')).not.toBeNull();
  expect(screen.getByTestId("waiting-rows")).toContainElement(li);

  // 最後の問いに答える。✓ の間は行を数えず、2 秒の後に行が外れる
  await answerHold(li, "H-2");
  expect(heading()).toHaveTextContent("0 件");
  expect(topCount()).toBeNull();
  expect(screen.getByTestId("waiting-rows")).toContainElement(li);
  await advance(ACCEPTED_MS - 1);
  expect(screen.queryByTestId("waiting-rows")).not.toBeNull();
  await advance(1);
  expect(screen.queryByTestId("waiting-rows")).toBeNull();
});

it("問いに答えた失敗: 読み直した一覧に問いがもう無ければ、失敗の文が右下に出る", async () => {
  const g = gate();
  const world: World = {
    nh: fleet([asker]),
    approve: {},
    fleetFails: false,
    questions: [q("H-1")],
    answers: { "H-1": g.respond },
  };
  await show(world);
  const li = within(screen.getByTestId("waiting-rows"))
    .getAllByRole("listitem")
    .find((x) => x.matches(".waiting-row")) as HTMLElement;
  fireEvent.click(headOf(li));
  const block = li.querySelector('[data-hold="H-1"]') as HTMLElement;
  fireEvent.click(within(block).getByRole("button", { name: "案A" }));
  await act(async () => {
    fireEvent.click(within(block).getByTestId("hold-confirm-send"));
  });
  world.questions = [];
  world.nh = fleet([]);
  await reread();
  expect(screen.getByTestId("waiting-rows")).toContainElement(li);
  await act(async () => {
    g.release(json(500, { error: { code: "internal", message: "だめ" } }));
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(screen.queryByTestId("waiting-rows")).toBeNull();
  expect(screen.getByTestId("operation-text")).toHaveTextContent(
    "「回答待ちの課題」の問いに答えられませんでした。（",
  );
});

it("外した行にフォーカスがあったときは次の行の見出しへ、次の行が無ければ一覧の見出しへ移す。別の場所にあれば動かさない", async () => {
  const world: World = {
    nh: fleet([A, B]),
    approve: {
      "C-2": () => okApprove("計画 A"),
      "C-3": () => okApprove("計画 B"),
    },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  // 次の行があるとき（受け付けた後の読み直しには、押した行が無い）
  world.nh = fleet([B]);
  const a = (await openAndApprove("計画 A")).li;
  await advance(0);
  headOf(a).focus();
  expect(document.activeElement).toBe(headOf(a));
  await advance(ACCEPTED_MS);
  expect(rowsText()).toEqual(["計画 B"]);
  expect(document.activeElement).toBe(headOf(rowOf("計画 B")));

  // 次の行が無いとき
  world.nh = fleet([]);
  const b = (await openAndApprove("計画 B")).li;
  await advance(0);
  headOf(b).focus();
  await advance(ACCEPTED_MS);
  expect(screen.queryByTestId("waiting-rows")).toBeNull();
  expect(document.activeElement).toBe(heading());
});

it("押したボタンにフォーカスがある状態から始めても、2 秒の後に次の行の見出しへ移る", async () => {
  const world: World = {
    nh: fleet([A, B]),
    approve: { "C-2": () => okApprove("計画 A") },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  world.nh = fleet([B]);
  const a = rowOf("計画 A");
  if (headOf(a).getAttribute("aria-expanded") !== "true")
    fireEvent.click(headOf(a));
  await advance(0);
  const btn = within(a).getByTestId("plan-panel-approve");
  btn.focus();
  expect(document.activeElement).toBe(btn);
  fireEvent.click(btn);
  await advance(0);
  // ✓ に替わってボタンが無くなった間も、フォーカスは行の中（見出し）に保つ
  expect(a.contains(document.activeElement)).toBe(true);
  await advance(ACCEPTED_MS);
  expect(rowsText()).toEqual(["計画 B"]);
  expect(document.activeElement).toBe(headOf(rowOf("計画 B")));
});

it("外した行にフォーカスが無ければ、フォーカスを動かさない", async () => {
  const world: World = {
    nh: fleet([A, B]),
    approve: { "C-2": () => okApprove("計画 A") },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  world.nh = fleet([B]);
  await openAndApprove("計画 A");
  await advance(0);
  const other = headOf(rowOf("計画 B"));
  other.focus();
  await advance(ACCEPTED_MS);
  expect(rowsText()).toEqual(["計画 B"]);
  expect(document.activeElement).toBe(other);
});

it("受け付ける前に始めた読み直しが後から届いても、隠した行は戻らない", async () => {
  const world: World = {
    nh: fleet([A, B]),
    approve: { "C-2": () => okApprove("計画 A") },
    fleetFails: false,
    fleetHoldOnce: true,
    questions: [],
  };
  await show(world);
  // 受け付ける前に始めた読み直し（古い一覧 [A, B] を返す）を止めておく
  world.fleetHold = gate();
  const early = world.fleetHold;
  await reread();
  world.nh = fleet([B]);
  await openAndApprove("計画 A");
  await advance(0);
  await advance(ACCEPTED_MS);
  expect(rowsText()).toEqual(["計画 B"]);
  await act(async () => {
    early.release(json(200, fleet([A, B])));
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(rowsText()).toEqual(["計画 B"]);
  expect(heading()).toHaveTextContent("1 件");
});

it("読み直しが失敗しても、送っている間と ✓ の間の行は消えず、2 秒の後は次の成功まで隠したままにする", async () => {
  const g = gate();
  const world: World = {
    nh: fleet([A, B]),
    approve: { "C-2": g.respond },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  await openAndApprove("計画 A");
  world.fleetFails = true;
  await reread();
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  await act(async () => {
    g.release(okApprove("計画 A"));
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  await advance(ACCEPTED_MS);
  expect(rowsText()).toEqual(["計画 B"]);
  world.fleetFails = false;
  await reread();
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
});

it("操作中の行は、読み直しで前後の行が増減しても同じ位置に出る", async () => {
  const g = gate();
  const C = planChallenge("C-4", "計画 C");
  const X = planChallenge("C-5", "計画 X");
  const world: World = {
    nh: fleet([A, B, C]),
    approve: { "C-3": g.respond },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  await openAndApprove("計画 B");
  world.nh = fleet([X, A, C]);
  await reread();
  expect(rowsText().indexOf("計画 B")).toBe(1);
  await act(async () => {
    g.release(okApprove("計画 B"));
    await vi.advanceTimersByTimeAsync(0);
  });
});

it("押した場所が外れた後に成功応答が届いても、受け付けた状態が残り続けず、読み直しの成功で同じ課題の新しい待ちが数えられる", async () => {
  const g = gate();
  const world: World = {
    nh: fleet([A, B]),
    approve: { "C-2": g.respond },
    fleetFails: false,
    questions: [],
  };
  await show(world);
  await openAndApprove("計画 A");
  // 行を閉じて外す（別画面へ移る）
  window.location.hash = "#/a/alpha/work";
  await advance(0);
  await act(async () => {
    g.release(okApprove("計画 A"));
    await vi.advanceTimersByTimeAsync(0);
  });
  window.location.hash = "#/a/alpha/waiting";
  await advance(0);
  await reread();
  expect(rowsText()).toEqual(["計画 A", "計画 B"]);
  expect(heading()).toHaveTextContent("2 件");
});
