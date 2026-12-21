import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ApprovalSummary, Hold } from "../api/types.gen.ts";
import { CompletionApproveControl } from "../approve-completion/CompletionApproveControl.tsx";
import { CLOSE_LABEL, RELOAD_TEXT } from "../labels.ts";
import { Toasts } from "../shell/Toasts.tsx";
import {
  OPERATION_TOAST_MS,
  OperationNoticesProvider,
  useOperationNotices,
} from "../shell/operationNotices.tsx";
import { installFakes, operationNotice } from "../testing/fakes.ts";
import {
  HoldAnswerNotices,
  HoldOptions,
  useHoldAnswer,
} from "./HoldOptions.tsx";
import { PlanApprovalPanel } from "./PlanApprovalPanel.tsx";
import { ACCEPTED_MS, acceptedText, failureText } from "./decision.ts";
import { useKeptList } from "./keptList.ts";

// 押した場所の反応（送っています・✓・失敗）。応答は手元で止め、時間は偽のタイマーで進める。

const BASE = "/api/v1/workspaces/alpha";
const APPROVAL = `${BASE}/challenges/C-1/approval`;
const APPROVE = `POST ${BASE}/challenges/C-1/approve`;
const REJECT = `POST ${BASE}/challenges/C-1/reject`;
const PASS = `POST ${BASE}/challenges/C-1/pass`;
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

// 応答を手元で止める。release で返す。
function gate() {
  let release: (r: Response) => void = () => {};
  const p = new Promise<Response>((res) => {
    release = res;
  });
  return { respond: () => p as unknown as Response, release };
}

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
const summary = {
  approval: {
    challenge_id: "C-1",
    kind: "plan",
    plan,
    spec_draft_answers: [],
    title: "通知の再送",
    version: 7,
  } as unknown as ApprovalSummary,
};
const okApprove = () =>
  json(200, {
    cycle: { started: true, reason: "started" },
    notice: operationNotice(
      "「通知の再送」の計画を承認しました。",
      "実装を始めます。",
    ),
  });
const okReject = () =>
  json(200, {
    cycle: { started: true, reason: "started" },
    notice: operationNotice("「通知の再送」の計画を却下しました。"),
  });

function Items() {
  const { items } = useOperationNotices();
  return (
    <ul>
      {items.map((i) => (
        <li key={i.id} data-testid="op-toast">
          {i.text}
        </li>
      ))}
    </ul>
  );
}

function panelTree(proposal = false, rev = 1) {
  return (
    <OperationNoticesProvider>
      <PlanApprovalPanel
        live={{ revision: { alpha: rev } } as never}
        agentName="alpha"
        id="C-1"
        proposal={proposal}
        rejectable
      />
      <Items />
    </OperationNoticesProvider>
  );
}

const posts = (rs: { method: string }[]) =>
  rs.filter((r) => r.method === "POST").length;

it("計画の承認: 応答が返るまで「送っています」で押せず、2 回押しても要求は 1 回。受け付けたら ✓ を 2 秒見せ、その後ボタンへ戻る", async () => {
  const g = gate();
  const { requests } = installFakes({
    [APPROVAL]: summary,
    [APPROVE]: g.respond,
  });
  render(panelTree());
  const btn = await screen.findByTestId("plan-panel-approve");
  fireEvent.click(btn);
  fireEvent.click(btn);
  expect(btn).toHaveTextContent("送っています");
  expect(btn).toBeDisabled();
  expect(screen.getByRole("button", { name: "却下" })).toBeDisabled();
  expect(posts(requests)).toBe(1);

  vi.useFakeTimers();
  await act(async () => {
    g.release(okApprove());
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(screen.getByTestId("decision-accepted")).toHaveTextContent(
    "✓ 承認しました",
  );
  // ✓ は読み上げの領域ではない（読み上げは右下の知らせ）
  expect(screen.getByTestId("decision-accepted").closest("[role]")).toBeNull();
  expect(screen.queryByTestId("plan-panel-approve")).toBeNull();
  await act(() => vi.advanceTimersByTimeAsync(ACCEPTED_MS - 1));
  expect(screen.getByTestId("decision-accepted")).toBeTruthy();
  await act(() => vi.advanceTimersByTimeAsync(1));
  expect(screen.queryByTestId("decision-accepted")).toBeNull();
  expect(posts(requests)).toBe(1);
});

it.each([
  [
    "提案の採用",
    true,
    "plan-panel-approve",
    APPROVE,
    "✓ 採用しました",
    okApprove,
  ],
  ["計画の却下", false, "reject-control", REJECT, "✓ 却下しました", okReject],
  ["提案の見送り", true, "pass-control", PASS, "✓ 見送りました", okReject],
])(
  "%s: 送っている間はその押したボタンだけ「送っています」になり、受け付けたら操作ごとの ✓ に変わる",
  async (_n, proposal, target, url, accepted, ok) => {
    const g = gate();
    const { requests } = installFakes({
      [APPROVAL]: summary,
      [url]: g.respond,
    });
    render(panelTree(proposal));
    await screen.findByTestId("plan-panel-approve");
    if (target === "plan-panel-approve") {
      fireEvent.click(screen.getByTestId(target));
      fireEvent.click(screen.getByTestId(target));
      expect(screen.getByTestId(target)).toHaveTextContent("送っています");
    } else {
      const box = screen.getByTestId(target);
      fireEvent.change(within(box).getByRole("textbox"), {
        target: { value: "理由" },
      });
      fireEvent.click(within(box).getByRole("button"));
      fireEvent.click(within(box).getByRole("button"));
      expect(within(box).getByRole("button")).toHaveTextContent("送っています");
      expect(within(box).getByRole("button")).toBeDisabled();
      expect(screen.getByTestId("plan-panel-approve")).toBeDisabled();
    }
    expect(posts(requests)).toBe(1);
    await act(async () => {
      g.release(ok());
    });
    expect(await screen.findByTestId("decision-accepted")).toHaveTextContent(
      accepted,
    );
  },
);

it.each([
  ["403", 403, "forbidden_origin", RELOAD_TEXT],
  ["500", 500, "internal", "サーバーの誤り"],
])(
  "失敗 %s: ボタンが元の文字に戻り、理由を押した場所に出す。理由の欄の文は残り、自動では送り直さない",
  async (_n, status, code, text) => {
    const g = gate();
    const { requests } = installFakes({
      [APPROVAL]: summary,
      [REJECT]: g.respond,
    });
    render(panelTree());
    await screen.findByTestId("plan-panel-approve");
    const box = screen.getByTestId("reject-control");
    fireEvent.change(within(box).getByRole("textbox"), {
      target: { value: "書いた理由" },
    });
    fireEvent.click(within(box).getByRole("button"));
    await act(async () => {
      g.release(json(status, { error: { code, message: "サーバーの誤り" } }));
    });
    expect(await screen.findByRole("alert")).toHaveTextContent(text);
    expect(within(box).getByRole("button")).toHaveTextContent("却下");
    expect(within(box).getByRole("button")).toBeEnabled();
    expect(within(box).getByRole("textbox")).toHaveValue("書いた理由");
    expect(screen.queryByTestId("op-toast")).toBeNull();
    expect(posts(requests)).toBe(1);
  },
);

it("通信の失敗でも、元の文字に戻って理由を出す（送り直さない）", async () => {
  const { requests } = installFakes({
    [APPROVAL]: summary,
    [APPROVE]: () => {
      throw new TypeError("network down");
    },
  });
  render(panelTree());
  fireEvent.click(await screen.findByTestId("plan-panel-approve"));
  expect(await screen.findByRole("alert")).toHaveTextContent("network down");
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent("承認");
  expect(screen.getByTestId("plan-panel-approve")).toBeEnabled();
  expect(posts(requests)).toBe(1);
});

it("失敗が分かった時に押した場所が画面に無ければ、操作ごとの文に理由を付けて右下に出す（通信の失敗を含む）", async () => {
  const g = gate();
  installFakes({ [APPROVAL]: summary, [APPROVE]: g.respond });
  const tree = (show: boolean) => (
    <OperationNoticesProvider>
      {show ? (
        <PlanApprovalPanel
          live={{ revision: { alpha: 1 } } as never}
          agentName="alpha"
          id="C-1"
          proposal={false}
          rejectable
        />
      ) : null}
      <Items />
    </OperationNoticesProvider>
  );
  const r = render(tree(true));
  fireEvent.click(await screen.findByTestId("plan-panel-approve"));
  r.rerender(tree(false));
  await act(async () => {
    g.release(json(500, { error: { code: "internal", message: "壊れた" } }));
  });
  expect((await screen.findByTestId("op-toast")).textContent).toBe(
    "「通知の再送」の計画を承認できませんでした。（壊れた）",
  );
});

it("送っている間に要約の読み直しが「承認待ちでない」を返しても、押した場所の表示（送っています・✓）は同じ場所に残り、2 秒の後に読み直した内容へ替わる", async () => {
  const g = gate();
  let gone = false;
  installFakes({
    [APPROVAL]: () =>
      gone
        ? json(409, { error: { code: "invalid_transition", message: "x" } })
        : json(200, summary),
    [APPROVE]: g.respond,
  });
  const r = render(panelTree(false, 1));
  fireEvent.click(await screen.findByTestId("plan-panel-approve"));
  gone = true;
  r.rerender(panelTree(false, 2));
  await act(async () => {});
  expect(screen.getByTestId("plan-panel-approve")).toHaveTextContent(
    "送っています",
  );
  vi.useFakeTimers();
  await act(async () => {
    g.release(okApprove());
    await vi.advanceTimersByTimeAsync(0);
  });
  r.rerender(panelTree(false, 3));
  await act(async () => {
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(screen.getByTestId("decision-accepted")).toBeTruthy();
  await act(() => vi.advanceTimersByTimeAsync(ACCEPTED_MS));
  expect(screen.queryByTestId("decision-accepted")).toBeNull();
  expect(screen.getByTestId("panel-not-awaiting")).toBeTruthy();
});

// ---- 問いへの回答 ----

const hold = (id: string, check: string): Hold =>
  ({
    hold_id: id,
    check,
    options: [
      { id: "yes", label: "作り直す", description: "", button: true },
      { id: "no", label: "そのまま使う", description: "", button: true },
    ],
  }) as unknown as Hold;
const answerUrl = (id: string) =>
  `POST ${BASE}/challenges/C-1/holds/${id}/answer`;

function Holds({
  ids,
  present = true,
  challenge = "C-1",
}: { ids: string[]; present?: boolean; challenge?: string }) {
  const reload = vi.fn();
  const state = useHoldAnswer(
    "alpha",
    challenge,
    reload,
    undefined,
    "通知の再送",
  );
  const shown = useKeptList(
    ids.map((i) => hold(i, `c-${i}`)),
    (h) => h.hold_id,
    state.activeIds,
  );
  return (
    <>
      {present
        ? shown.map((h) => (
            <section key={h.hold_id} data-testid={`q-${h.hold_id}`}>
              <HoldOptions hold={h} state={state} />
            </section>
          ))
        : null}
      {present ? <HoldAnswerNotices state={state} /> : null}
    </>
  );
}

const holdTree = (ids: string[], present = true) => (
  <OperationNoticesProvider>
    <Holds ids={ids} present={present} />
    <Items />
  </OperationNoticesProvider>
);

const okAnswer = () =>
  json(200, {
    cycle: { started: true, reason: "" },
    hold: {},
    notice: operationNotice(
      "「通知の再送」の問いに「そのまま使う」で答えました。",
    ),
  });

it("問いへの回答: 確かめの箱は応答が返るまで開いたまま「送っています」になり、2 回押しても 1 回。答えた問いだけ ✓ になり、残りの問いにはそのまま答えられる。2 秒の後に読み直した内容へ替わる", async () => {
  const g = gate();
  const { requests } = installFakes({ [answerUrl("H-1")]: g.respond });
  const r = render(holdTree(["H-1", "H-2"]));
  const q1 = screen.getByTestId("q-H-1");
  fireEvent.click(
    within(q1).getAllByTestId("hold-option-button")[1] as HTMLElement,
  );
  const send = within(q1).getByTestId("hold-confirm-send");
  fireEvent.click(send);
  fireEvent.click(send);
  expect(within(q1).getByTestId("hold-confirm")).toBeTruthy();
  expect(send).toHaveTextContent("送っています");
  expect(send).toBeDisabled();
  expect(posts(requests)).toBe(1);
  // ほかの問いは押せる
  const q2 = screen.getByTestId("q-H-2");
  for (const b of within(q2).getAllByTestId("hold-option-button"))
    expect(b).toBeEnabled();
  // 応答の前に読み直しで H-1 が消えても、同じ場所に出し続ける
  r.rerender(holdTree(["H-2"]));
  expect(screen.getByTestId("q-H-1")).toBeTruthy();

  vi.useFakeTimers();
  await act(async () => {
    g.release(okAnswer());
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(
    within(screen.getByTestId("q-H-1")).getByTestId("decision-accepted"),
  ).toHaveTextContent(acceptedText("answer", "そのまま使う"));
  expect(
    within(screen.getByTestId("q-H-2")).queryByTestId("decision-accepted"),
  ).toBeNull();
  await act(() => vi.advanceTimersByTimeAsync(ACCEPTED_MS - 1));
  expect(screen.getByTestId("q-H-1")).toBeTruthy();
  await act(() => vi.advanceTimersByTimeAsync(1));
  expect(screen.queryByTestId("q-H-1")).toBeNull();
  expect(screen.getByTestId("q-H-2")).toBeTruthy();
});

it("回答の失敗: 問いを出している場所が画面に無ければ、右下に「「X」の問いに答えられませんでした。（理由）」を出す", async () => {
  const g = gate();
  installFakes({ [answerUrl("H-1")]: g.respond });
  const r = render(holdTree(["H-1"]));
  fireEvent.click(
    screen.getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(screen.getByTestId("hold-confirm-send"));
  r.rerender(holdTree(["H-1"], false));
  await act(async () => {
    g.release(json(500, { error: { code: "internal", message: "壊れた" } }));
  });
  expect((await screen.findByTestId("op-toast")).textContent).toBe(
    "「通知の再送」の問いに答えられませんでした。（壊れた）",
  );
});

it("失敗の文は操作ごとに決まっている（完了の承認・完了だけ承認・差し戻し・提案の見送りを含む）", () => {
  expect(failureText("completion_approve", "X", "r")).toBe(
    "「X」の完了を承認できませんでした。（r）",
  );
  expect(failureText("completion_hold", "X", "r")).toBe(
    "「X」の完了を承認できませんでした。（r）",
  );
  expect(failureText("completion_reject", "X", "r")).toBe(
    "「X」の完了を差し戻せませんでした。（r）",
  );
  expect(failureText("proposal_pass", "X", "r")).toBe(
    "「X」の提案を見送れませんでした。（r）",
  );
  expect(failureText("proposal_adopt", "X", "r")).toBe(
    "「X」の提案を採用できませんでした。（r）",
  );
  expect(failureText("plan_reject", "X", "r")).toBe(
    "「X」の計画を却下できませんでした。（r）",
  );
  expect(acceptedText("completion_hold")).toBe("✓ 完了だけ承認しました");
  expect(acceptedText("completion_reject")).toBe("✓ 差し戻しました");
});

it("計画の 409: 読み直した要約（版が変わる）が届くまで押せず、届いたらもう一度押せる。理由の欄の文は残り、送り直さない", async () => {
  let version = 7;
  const reread = gate();
  let rejected = false;
  const { requests } = installFakes({
    [APPROVAL]: () =>
      rejected
        ? (reread.respond() as unknown as Response)
        : json(200, { approval: { ...summary.approval, version } }),
    [REJECT]: () => {
      version = 8;
      rejected = true;
      return json(409, { error: { code: "conflict", message: "x" } });
    },
  });
  render(panelTree(false, 1));
  await screen.findByTestId("plan-panel-approve");
  const box = screen.getByTestId("reject-control");
  fireEvent.change(within(box).getByRole("textbox"), {
    target: { value: "書いた理由" },
  });
  fireEvent.click(within(box).getByRole("button"));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "計画が変わりました",
  );
  // 読み直しの結果が届くまでは古い版で送れない
  expect(within(box).getByRole("button")).toBeDisabled();
  expect(within(box).getByRole("textbox")).toHaveValue("書いた理由");
  await act(async () => {
    reread.release(json(200, { approval: { ...summary.approval, version } }));
  });
  const again = await screen.findByTestId("reject-control");
  await waitFor(() => expect(within(again).getByRole("button")).toBeEnabled());
  expect(within(again).getByRole("button")).toHaveTextContent("却下");
  expect(posts(requests)).toBe(1);
});

it("送っている間に課題の待ちが消えて操作が失敗したら、押した場所の写しの代わりに右下へ「「X」の計画を承認できませんでした。（理由）」を出す", async () => {
  const g = gate();
  installFakes({ [APPROVAL]: summary, [APPROVE]: g.respond });
  const tree = (listed: boolean) => (
    <OperationNoticesProvider>
      <PlanApprovalPanel
        live={{ revision: { alpha: 1 } } as never}
        agentName="alpha"
        id="C-1"
        proposal={false}
        rejectable
        listed={listed}
      />
      <Items />
    </OperationNoticesProvider>
  );
  const r = render(tree(true));
  fireEvent.click(await screen.findByTestId("plan-panel-approve"));
  r.rerender(tree(false));
  await act(async () => {
    g.release(json(500, { error: { code: "internal", message: "壊れた" } }));
  });
  expect((await screen.findByTestId("op-toast")).textContent).toBe(
    "「通知の再送」の計画を承認できませんでした。（壊れた）",
  );
});

it("送っている間に提案・却下の待ちが消えても、押したボタンと理由の欄は同じ場所に残る", async () => {
  const g = gate();
  installFakes({ [APPROVAL]: summary, [REJECT]: g.respond });
  const tree = (rejectable: boolean) => (
    <OperationNoticesProvider>
      <PlanApprovalPanel
        live={{ revision: { alpha: 1 } } as never}
        agentName="alpha"
        id="C-1"
        proposal={false}
        rejectable={rejectable}
      />
    </OperationNoticesProvider>
  );
  const r = render(tree(true));
  await screen.findByTestId("plan-panel-approve");
  const box = screen.getByTestId("reject-control");
  fireEvent.change(within(box).getByRole("textbox"), {
    target: { value: "理由" },
  });
  fireEvent.click(within(box).getByRole("button"));
  r.rerender(tree(false));
  expect(screen.getByTestId("reject-control")).toBe(box);
  expect(within(box).getByRole("button")).toHaveTextContent("送っています");
});

it("送っている間に計画の箱を閉じて開き直しても、同じ課題の判断を二重に送らない", async () => {
  const g = gate();
  const tree = (show: boolean) => (
    <OperationNoticesProvider>
      {show ? (
        <PlanApprovalPanel
          live={{ revision: { alpha: 1 } } as never}
          agentName="alpha"
          id="C-9"
          proposal={false}
          rejectable
        />
      ) : null}
    </OperationNoticesProvider>
  );
  const { requests } = installFakes({
    "/api/v1/workspaces/alpha/challenges/C-9/approval": summary,
    "POST /api/v1/workspaces/alpha/challenges/C-9/approve": g.respond,
  });
  const r = render(tree(true));
  fireEvent.click(await screen.findByTestId("plan-panel-approve"));
  r.rerender(tree(false));
  r.rerender(tree(true));
  fireEvent.click(await screen.findByTestId("plan-panel-approve"));
  expect(posts(requests)).toBe(1);
  await act(async () => {
    g.release(okApprove());
  });
});

function KeptProbe({ check }: { check: string }) {
  const kept = useKeptList([{ id: "H-1", check }], (h) => h.id, ["H-1"]);
  return <p data-testid="kept">{kept[0]?.check}</p>;
}

it("同じ ID の問いが回答中に更新されても、送った時の写し（確かめの箱の key）は上書きされない", () => {
  const r = render(<KeptProbe check="old" />);
  r.rerender(<KeptProbe check="new" />);
  expect(screen.getByTestId("kept")).toHaveTextContent("old");
});

it("回答の 409: 読み直した問い（照合の値が変わる）が届くまで押せず、届いたら押せる。送り直さない", async () => {
  const { requests } = installFakes({
    [answerUrl("H-1")]: () =>
      json(409, { error: { code: "conflict", message: "変わった" } }),
  });
  const Probe = ({ check }: { check: string }) => {
    const state = useHoldAnswer(
      "alpha",
      "C-1",
      () => {},
      undefined,
      "通知の再送",
    );
    return (
      <>
        <HoldOptions hold={hold("H-1", check)} state={state} />
        <HoldAnswerNotices state={state} />
      </>
    );
  };
  const tree = (check: string) => (
    <OperationNoticesProvider>
      <Probe check={check} />
    </OperationNoticesProvider>
  );
  const r = render(tree("c1"));
  fireEvent.click(
    screen.getAllByTestId("hold-option-button")[0] as HTMLElement,
  );
  fireEvent.click(screen.getByTestId("hold-confirm-send"));
  expect(await screen.findByTestId("hold-changed")).toBeTruthy();
  for (const b of screen.getAllByTestId("hold-option-button"))
    expect(b).toBeDisabled();
  r.rerender(tree("c2"));
  for (const b of screen.getAllByTestId("hold-option-button"))
    expect(b).toBeEnabled();
  expect(posts(requests)).toBe(1);
});

it("複数の問いが失敗したら、それぞれの問いの場所に理由を出す", async () => {
  installFakes({
    [answerUrl("H-1")]: () =>
      json(500, { error: { code: "x", message: "同じ理由" } }),
    [answerUrl("H-2")]: () =>
      json(500, { error: { code: "x", message: "同じ理由" } }),
  });
  render(holdTree(["H-1", "H-2"]));
  for (const id of ["H-1", "H-2"]) {
    const q = screen.getByTestId(`q-${id}`);
    fireEvent.click(
      within(q).getAllByTestId("hold-option-button")[0] as HTMLElement,
    );
    fireEvent.click(within(q).getByTestId("hold-confirm-send"));
    expect(await within(q).findByTestId("hold-answer-error")).toHaveTextContent(
      "同じ理由",
    );
  }
  expect(screen.getAllByTestId("hold-answer-error")).toHaveLength(2);
});

// ---- 操作の結果は読み上げの領域に 1 つだけ（本物の Toasts を描く。AC-e12ff5a3）----
// 右下は本物の Toasts（aria-live="polite" の一覧）。入れ子の領域（一覧の中の role="alert" の項目）は外側の 1 つだけを数える。

// 前の試験で送ったまま止めた判断の鍵（課題ごと・モジュール内）を引き継がないよう、この節は別の課題（C-7）を使う。
const APPROVAL7 = `${BASE}/challenges/C-7/approval`;
const APPROVE7 = `POST ${BASE}/challenges/C-7/approve`;
const answerUrl7 = (id: string) =>
  `POST ${BASE}/challenges/C-7/holds/${id}/answer`;

const LIVE = "[aria-live], [role=status], [role=alert]";
const outerRegions = () =>
  [...document.querySelectorAll(LIVE)].filter(
    (e) => e.parentElement?.closest(LIVE) == null,
  );
// 外側の読み上げの領域の中に、その文が何回出ているか。
const announced = (text: string) =>
  outerRegions().reduce(
    (n, r) => n + ((r.textContent ?? "").split(text).length - 1),
    0,
  );
const inLiveRegion = (el: Element) => el.closest(LIVE) !== null;

const completionApproval = {
  version: 7,
  title: "通知の再送",
  releases: [],
} as unknown as ApprovalSummary;

type Place = "plan" | "completion" | "answer";
const placeTree = (place: Place, show = true) => (
  <OperationNoticesProvider>
    {show && place === "plan" ? (
      <PlanApprovalPanel
        live={{ revision: { alpha: 1 } } as never}
        agentName="alpha"
        id="C-7"
        proposal={false}
        rejectable
      />
    ) : null}
    {show && place === "completion" ? (
      <CompletionApproveControl
        approval={completionApproval}
        provisionalIds={[]}
        blockedBy={null}
        agentName="alpha"
        id="C-7"
        reload={() => {}}
        onGone={() => {}}
        onActive={() => {}}
        present={() => show}
      />
    ) : null}
    {place === "answer" ? (
      <Holds ids={["H-1"]} present={show} challenge="C-7" />
    ) : null}
    <Toasts agentName={null} waitingAdded={null} />
  </OperationNoticesProvider>
);
const placeApi = (place: Place) =>
  place === "answer" ? answerUrl7("H-1") : APPROVE7;
const press = async (place: Place) => {
  if (place === "plan") {
    fireEvent.click(await screen.findByTestId("plan-panel-approve"));
  } else if (place === "completion") {
    fireEvent.click(await screen.findByRole("button", { name: "承認" }));
  } else {
    fireEvent.click(
      screen.getAllByTestId("hold-option-button")[1] as HTMLElement,
    );
    fireEvent.click(screen.getByTestId("hold-confirm-send"));
  }
};
const ACCEPTED_NOTICE: Record<Place, string> = {
  plan: "「通知の再送」の計画を承認しました。実装を始めます。",
  completion: "「通知の再送」の完了を承認しました。サイクルを始めました。",
  answer: "「通知の再送」の問いに「そのまま使う」で答えました。",
};
const okFor = (place: Place) =>
  place === "answer"
    ? okAnswer()
    : json(200, {
        cycle: { started: true, reason: "started" },
        notice: operationNotice(
          place === "plan"
            ? "「通知の再送」の計画を承認しました。"
            : "「通知の再送」の完了を承認しました。",
          place === "plan" ? "実装を始めます。" : "サイクルを始めました。",
        ),
      });

it.each(["plan", "completion", "answer"] as Place[])(
  "受け付けた時（%s）: 操作の結果の文は読み上げの領域に 1 つだけで、押した場所の ✓ はどの読み上げの領域にも入らない",
  async (place) => {
    const g = gate();
    installFakes({ [APPROVAL7]: summary, [placeApi(place)]: g.respond });
    render(placeTree(place));
    await press(place);
    await act(async () => {
      g.release(okFor(place));
    });
    const tick = await screen.findByTestId("decision-accepted");
    expect(inLiveRegion(tick)).toBe(false);
    expect(announced(ACCEPTED_NOTICE[place])).toBe(1);
    // 操作の結果の項目は 1 つで、✓ の文は読み上げの領域の外にしか無い
    expect(screen.getAllByTestId("operation-text")).toHaveLength(1);
    expect(announced(tick.textContent ?? "")).toBe(0);
  },
);

it.each(["plan", "completion", "answer"] as Place[])(
  "失敗した時（%s）: 押した場所が画面にあれば、理由はその場所の alert だけで右下には出ない",
  async (place) => {
    const g = gate();
    installFakes({ [APPROVAL7]: summary, [placeApi(place)]: g.respond });
    render(placeTree(place));
    await press(place);
    await act(async () => {
      g.release(json(500, { error: { code: "internal", message: "壊れた" } }));
    });
    await waitFor(() => expect(announced("壊れた")).toBe(1));
    expect(screen.queryByTestId("operation-text")).toBeNull();
    expect(screen.queryByTestId("toasts")).toBeNull();
    expect(screen.queryByTestId("decision-accepted")).toBeNull();
  },
);

it.each(["plan", "completion", "answer"] as Place[])(
  "失敗した時（%s）: 押した場所が画面に無ければ、右下だけに 1 つ出る",
  async (place) => {
    const g = gate();
    installFakes({ [APPROVAL7]: summary, [placeApi(place)]: g.respond });
    const r = render(placeTree(place));
    await press(place);
    r.rerender(placeTree(place, false));
    await act(async () => {
      g.release(json(500, { error: { code: "internal", message: "壊れた" } }));
    });
    const text = await screen.findByTestId("operation-text");
    expect(text).toHaveTextContent("壊れた");
    expect(screen.getAllByTestId("operation-text")).toHaveLength(1);
    expect(announced("壊れた")).toBe(1);
    expect(screen.queryByTestId("hold-answer-error")).toBeNull();
  },
);

// ---- 押した場所が画面に無いときの失敗は、閉じるまで右下に残る（AC-36ccdda8）----
// 失敗の知らせの口 fail は共通なので、画面を移った後の失敗 1 つで通しで確かめる。

const FAILED_TEXT = "「通知の再送」の計画を承認できませんでした。（壊れた）";

it("押した場所が画面に無いときの失敗は、OPERATION_TOAST_MS を十分に超えても右下に残り、×を押すと消える", async () => {
  const g = gate();
  installFakes({ [APPROVAL7]: summary, [APPROVE7]: g.respond });
  const r = render(placeTree("plan"));
  await press("plan");
  r.rerender(placeTree("plan", false));
  vi.useFakeTimers();
  await act(async () => {
    g.release(json(500, { error: { code: "internal", message: "壊れた" } }));
    await vi.advanceTimersByTimeAsync(0);
  });
  const toast = screen.getByTestId("toast");
  expect(toast).toHaveAttribute("data-sticky", "true");
  expect(screen.getByTestId("operation-text").textContent).toBe(
    "「通知の再送」の計画を承認できませんでした。（壊れた）",
  );
  await act(() => vi.advanceTimersByTimeAsync(OPERATION_TOAST_MS * 5));
  expect(screen.getByTestId("toast")).toHaveAttribute("data-sticky", "true");
  expect(screen.getByTestId("operation-text").textContent).toBe(FAILED_TEXT);
  fireEvent.click(
    within(screen.getByTestId("toast")).getByLabelText(CLOSE_LABEL),
  );
  expect(screen.queryByTestId("toast")).toBeNull();
});

it("対照: 受け付けた時の知らせ（閉じるまで残さないもの）は OPERATION_TOAST_MS で消える", async () => {
  const g = gate();
  installFakes({ [APPROVAL7]: summary, [APPROVE7]: g.respond });
  render(placeTree("plan"));
  await press("plan");
  vi.useFakeTimers();
  await act(async () => {
    g.release(okFor("plan"));
    await vi.advanceTimersByTimeAsync(0);
  });
  expect(screen.getByTestId("toast")).toHaveAttribute("data-sticky", "false");
  await act(() => vi.advanceTimersByTimeAsync(OPERATION_TOAST_MS - 1));
  expect(screen.getByTestId("toast")).toBeTruthy();
  await act(() => vi.advanceTimersByTimeAsync(1));
  expect(screen.queryByTestId("toast")).toBeNull();
});

it("要求そのものが失敗しても（fetch が例外を投げる）、押した場所が画面に無ければ同じ形の文が右下に出る", async () => {
  let fail: (e: unknown) => void = () => {};
  const p = new Promise<Response>((_res, rej) => {
    fail = rej;
  });
  installFakes({
    [APPROVAL7]: summary,
    [APPROVE7]: (() => p) as never,
  });
  const r = render(placeTree("plan"));
  await press("plan");
  r.rerender(placeTree("plan", false));
  await act(async () => {
    fail(new TypeError("network down"));
  });
  expect((await screen.findByTestId("operation-text")).textContent).toBe(
    "「通知の再送」の計画を承認できませんでした。（network down）",
  );
  expect(screen.getByTestId("toast")).toHaveAttribute("data-sticky", "true");
});
