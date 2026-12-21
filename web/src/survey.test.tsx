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
import { App } from "./App.tsx";
import { api } from "./api/client.ts";
import type {
  ApprovalSummary,
  CompletionSurvey,
  ShowCardResponse,
  SurveyResponse,
} from "./api/types.gen.ts";
import {
  CompletionSurveyView,
  SURVEY_FAILED_TEXT,
  SURVEY_QUESTION,
} from "./parts/CompletionSurvey.tsx";
import { bodies, show } from "./testing/detailFixture.ts";
import {
  FakeEventSource,
  type Recorded,
  emptyStatus,
  installFakes,
  operationNotice,
} from "./testing/fakes.ts";

// 完了の承認のアンケート（docs/features/before-start-evaluation.md「1. アンケート」）の画面の試験。

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.head.innerHTML = "";
  window.location.hash = "";
  cleanup();
});

const BASE = "/api/v1/workspaces/alpha";
const SURVEY = `POST ${BASE}/challenges/C-1/survey`;
const APPROVAL = `${BASE}/challenges/C-1/approval`;
const APPROVE = `POST ${BASE}/challenges/C-1/approve`;

const survey = (
  answer: string,
  reason: string | null = null,
): CompletionSurvey => ({
  answer,
  answered_at: "2026-12-20T00:00:00.000Z",
  reason,
  updated_at: "2026-12-20T00:00:00.000Z",
});

const radio = (name: string) =>
  screen.getByRole("radio", { name }) as HTMLInputElement;
const checked = () =>
  screen
    .queryAllByRole("radio")
    .filter((r) => (r as HTMLInputElement).checked)
    .map((r) => r.closest("label")?.textContent);

// ---- 部品そのもの ----

function spySave(
  impl?: (
    a: string,
    r: string | null,
  ) => Promise<SurveyResponse> | SurveyResponse,
) {
  return vi
    .spyOn(api, "saveSurvey")
    .mockImplementation(async (_n, _id, a, r) =>
      impl ? await impl(a, r) : { survey: survey(a, r) },
    );
}

const mount = (saved: CompletionSurvey | null = null) =>
  render(<CompletionSurveyView agentName="alpha" id="C-1" saved={saved} />);

it("問いと「良い・普通・悪い」が出て、理由は「普通」「悪い」を選んでいる間だけ出る。「良い」へ変えると理由は null で送る（AC-db58934c・AC-3cfa8887・AC-5f709400）", async () => {
  const save = spySave();
  mount();
  expect(screen.getByText(SURVEY_QUESTION)).toBeTruthy();
  expect(
    screen.getAllByRole("radio").map((r) => r.closest("label")?.textContent),
  ).toEqual(["良い", "普通", "悪い"]);
  expect(screen.queryByTestId("survey-reasons")).toBeNull();
  // 答えは 1 回押しで保存される（理由は選ばなくてよい）。保存のボタンは無い。
  fireEvent.click(radio("普通"));
  await waitFor(() =>
    expect(save).toHaveBeenCalledWith("alpha", "C-1", "fair", null),
  );
  expect(screen.queryByRole("button")).toBeNull();
  const reasons = await screen.findByTestId("survey-reasons");
  expect(
    within(reasons)
      .getAllByRole("radio")
      .map((r) => r.closest("label")?.textContent),
  ).toEqual(["やりすぎ", "足りない", "方向が違う", "使いにくい"]);
  // 理由は 1 つだけ選べる
  fireEvent.click(radio("足りない"));
  await waitFor(() =>
    expect(save).toHaveBeenLastCalledWith("alpha", "C-1", "fair", "not_enough"),
  );
  fireEvent.click(radio("方向が違う"));
  await waitFor(() =>
    expect(save).toHaveBeenLastCalledWith(
      "alpha",
      "C-1",
      "fair",
      "wrong_direction",
    ),
  );
  await waitFor(() => expect(checked()).toEqual(["普通", "方向が違う"]));
  // 「普通」と「悪い」の間では、選んでいる理由を一緒に送って残す
  fireEvent.click(radio("悪い"));
  await waitFor(() =>
    expect(save).toHaveBeenLastCalledWith(
      "alpha",
      "C-1",
      "poor",
      "wrong_direction",
    ),
  );
  await waitFor(() => expect(checked()).toEqual(["悪い", "方向が違う"]));
  // 「良い」へ変えると理由は null で送り、理由の欄は消える
  fireEvent.click(radio("良い"));
  await waitFor(() =>
    expect(save).toHaveBeenLastCalledWith("alpha", "C-1", "good", null),
  );
  await waitFor(() =>
    expect(screen.queryByTestId("survey-reasons")).toBeNull(),
  );
  expect(checked()).toEqual(["良い"]);
});

it("保存されている答えが選んだ状態で出る。選んでいる答えをもう一度押しても送らず、選んでいる理由をもう一度押すと理由だけ外す（AC-e0f8b0d5）", async () => {
  const save = spySave();
  mount(survey("poor", "hard_to_use"));
  expect(checked()).toEqual(["悪い", "使いにくい"]);
  fireEvent.click(radio("悪い"));
  expect(save).not.toHaveBeenCalled();
  fireEvent.click(radio("使いにくい"));
  await waitFor(() =>
    expect(save).toHaveBeenCalledWith("alpha", "C-1", "poor", null),
  );
  await waitFor(() => expect(checked()).toEqual(["悪い"]));
});

it("保存に失敗すると、問いのそばに失敗が出て、選んだ印は保存されている答えへ戻る（AC-778f5cc0・AC-2f96c05f）", async () => {
  spySave(async () => {
    throw new Error("down");
  });
  mount(survey("fair", "too_much"));
  fireEvent.click(radio("悪い"));
  const alert = await screen.findByTestId("survey-error");
  expect(alert.textContent).toBe(SURVEY_FAILED_TEXT);
  expect(alert.getAttribute("role")).toBe("alert");
  // 問い（見出しの段落）と同じ部品の中にある
  expect(screen.getByTestId("completion-survey")).toContainElement(alert);
  await waitFor(() => expect(checked()).toEqual(["普通", "やりすぎ"]));
  // 次に押すと、失敗の表示は消える
  spySave();
  fireEvent.click(radio("悪い"));
  await waitFor(() => expect(screen.queryByTestId("survey-error")).toBeNull());
  await waitFor(() => expect(checked()).toEqual(["悪い", "やりすぎ"]));
});

it("続けて速く押したときは、保存を順に送り、最後に押したものが残る", async () => {
  const gates: Array<() => void> = [];
  const order: string[] = [];
  spySave((a, r) => {
    order.push(`${a}/${r}`);
    return new Promise<SurveyResponse>((resolve) => {
      gates.push(() => resolve({ survey: survey(a, r) }));
    });
  });
  mount();
  fireEvent.click(radio("悪い"));
  fireEvent.click(radio("普通"));
  fireEvent.click(radio("良い"));
  // 押した印はすぐ出るが、送るのは 1 件ずつ（前の保存が終わるまで次は送らない）
  expect(checked()).toEqual(["良い"]);
  await waitFor(() => expect(order).toEqual(["poor/null"]));
  await act(async () => gates[0]?.());
  await waitFor(() => expect(order).toEqual(["poor/null", "fair/null"]));
  expect(checked()).toEqual(["良い"]);
  await act(async () => gates[1]?.());
  await waitFor(() =>
    expect(order).toEqual(["poor/null", "fair/null", "good/null"]),
  );
  await act(async () => gates[2]?.());
  await waitFor(() => expect(checked()).toEqual(["良い"]));
});

// ---- 画面の中の置き場所 ----

function approvalSummary(
  version: number,
  id = "C-1",
): { approval: ApprovalSummary } {
  return {
    approval: {
      challenge_id: id,
      completion_brief: null,
      conditions_after_release: [],
      conditions_after_release_heading: "",
      conflict_fixes: [],
      direct_completion: null,
      done_criteria: "完了条件の本文",
      kind: "completion",
      mergeability_note: "",
      other_pending_operations: [],
      pairs: [],
      provisional_ids: [],
      plan: null,
      spec_draft_answers: [],
      spec_path: null,
      releases: [],
      stages: {
        actual: null,
        expected: null,
        figure: null,
        issues: null,
        issues_answer: null,
        non_goals: null,
      },
      tasks: [],
      title: "題名",
      uses_integration: null,
      version,
      ...{},
    },
  };
}

const awaiting = (over: Partial<ShowCardResponse> = {}) =>
  show({
    actions: ["approve_completion"],
    challenge: {
      status: "awaiting_completion_approval",
      status_label: "完了確認待ち",
      version: 3,
    },
    tree: { status: "awaiting_completion_approval" },
    ...over,
  });

const surveyReply = (rec: Recorded) =>
  new Response(
    JSON.stringify({
      survey: survey(
        JSON.parse(rec.body ?? "{}").answer,
        JSON.parse(rec.body ?? "{}").reason,
      ),
    }),
  );

async function openDetail(
  detail: ShowCardResponse,
  extra: Record<string, unknown> = {},
) {
  window.location.hash = "#/a/alpha/challenges/C-1";
  const fakes = installFakes(bodies(detail, extra));
  render(<App />);
  act(() => FakeEventSource.latest.open());
  return { ...fakes, root: await screen.findByTestId("challenge-detail") };
}

const posts = (rs: Recorded[]) =>
  rs.filter(
    (r) =>
      r.method === "POST" &&
      !r.url.endsWith("/api/v1/chat/waiting") &&
      /\/challenges\//.test(r.url),
  );

it("課題の詳細の完了を承認する画面では、問いが「承認」のボタンの手前に出て、答えを保存した後も読んだ版のまま承認できる（AC-db58934c・AC-acf64c17・AC-3f8c27f2・AC-0589e4c8）", async () => {
  const { requests, root } = await openDetail(awaiting(), {
    [APPROVAL]: approvalSummary(3),
    [SURVEY]: surveyReply,
    [APPROVE]: {
      cycle: { reason: "started", started: true },
      notice: operationNotice(
        "「課題」の完了を承認しました。",
        "サイクルを始めました。",
      ),
    },
  });
  const box = await within(root).findByTestId("completion-survey");
  const approve = await within(root).findByRole("button", { name: "承認" });
  expect(
    box.compareDocumentPosition(approve) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  // 答えが無くても、承認のボタンの言葉と押せるかどうかは変わらない
  await waitFor(() =>
    expect((approve as HTMLButtonElement).disabled).toBe(false),
  );
  expect(approve.textContent).toBe("承認");
  fireEvent.click(within(box).getByRole("radio", { name: "普通" }));
  await waitFor(() =>
    expect(posts(requests).map((r) => r.body)).toEqual([
      '{"answer":"fair","reason":null}',
    ]),
  );
  // 保存の途中でも後でも、承認のボタンは変わらず押せる
  expect((approve as HTMLButtonElement).disabled).toBe(false);
  expect(approve.textContent).toBe("承認");
  fireEvent.click(approve);
  await waitFor(() => expect(posts(requests)).toHaveLength(2));
  const last = posts(requests).at(-1);
  expect(last?.url).toBe(`${BASE}/challenges/C-1/approve`);
  expect(JSON.parse(last?.body ?? "{}").version).toBe(3);
  expect(posts(requests)[0]?.headers["X-Flywheel-CSRF"]).toBe("tok");
});

it("答えのある課題は選んだ状態で出る（差し戻し後の完了確認も同じ）（AC-5607dbd6）", async () => {
  await openDetail(awaiting({ survey: survey("poor", "too_much") }), {
    [APPROVAL]: approvalSummary(3),
  });
  await screen.findByTestId("completion-survey");
  expect(checked()).toEqual(["悪い", "やりすぎ"]);
});

it("あなた待ちの行を開くと、保存されている答えが選んだ状態で出て、保存してもそのまま承認できる（AC-ae801617 の完了確認待ち側・AC-acf64c17）", async () => {
  const nh = {
    unreadable_workspaces: [],
    workspaces: [
      {
        name: "alpha",
        needs_human: {
          ...emptyStatus.needs_human,
          challenges: [
            {
              id: "C-1",
              title: "完了確認の課題",
              status: "awaiting_completion_approval",
            },
          ],
        },
      },
    ],
  };
  window.location.hash = "#/a/alpha/waiting";
  const detail = awaiting({ survey: survey("fair", "not_enough") });
  const { requests } = installFakes({
    ...bodies(detail),
    "/api/v1/needs-human": () => new Response(JSON.stringify(nh)),
    [APPROVAL]: approvalSummary(3),
    [SURVEY]: surveyReply,
    [APPROVE]: {
      cycle: { reason: "started", started: true },
      notice: operationNotice(
        "「課題」の完了を承認しました。",
        "サイクルを始めました。",
      ),
    },
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  const head = await waitFor(() => {
    const r = within(screen.getByTestId("waiting-rows")).getAllByRole(
      "listitem",
    )[0];
    expect(r).toBeDefined();
    return r?.querySelector(":scope > .waiting-head") as HTMLElement;
  });
  fireEvent.click(head);
  const box = await screen.findByTestId("completion-survey");
  // 答えを読むための、あなた待ちの一覧の API の応答は変えない（行の中身は課題の詳細の応答から読む）
  expect(checked()).toEqual(["普通", "足りない"]);
  const approve = await screen.findByRole("button", { name: "承認" });
  expect(
    box.compareDocumentPosition(approve) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
  fireEvent.click(within(box).getByRole("radio", { name: "悪い" }));
  await waitFor(() =>
    expect(posts(requests).map((r) => r.body)).toEqual([
      '{"answer":"poor","reason":"not_enough"}',
    ]),
  );
  await waitFor(() =>
    expect((approve as HTMLButtonElement).disabled).toBe(false),
  );
  fireEvent.click(approve);
  await waitFor(() => expect(posts(requests)).toHaveLength(2));
  expect(JSON.parse(posts(requests)[1]?.body ?? "{}").version).toBe(3);
});

it("完了した課題の詳細では、判断の箱のすぐ下に同じアンケートが出て、自動で完了した課題（承認の記録なし）でも答えられ、後から変えられる（AC-ae801617・AC-d0e2dbeb）", async () => {
  const done = show({
    challenge: { status: "done", status_label: "完了" },
    tree: { status: "done" },
    approvals: [],
  });
  const { requests, root } = await openDetail(done, { [SURVEY]: surveyReply });
  const box = await within(root).findByTestId("completion-survey");
  const judgment = within(root).getByTestId("detail-judgment");
  // 判断の箱のすぐ下（直後の要素）
  expect(judgment.nextElementSibling).toBe(box);
  expect(checked()).toEqual([]);
  fireEvent.click(within(box).getByRole("radio", { name: "普通" }));
  await waitFor(() =>
    expect(posts(requests).map((r) => r.body)).toEqual([
      '{"answer":"fair","reason":null}',
    ]),
  );
  fireEvent.click(
    await within(box).findByRole("radio", { name: "使いにくい" }),
  );
  await waitFor(() =>
    expect(posts(requests).at(-1)?.body).toBe(
      '{"answer":"fair","reason":"hard_to_use"}',
    ),
  );
  fireEvent.click(within(box).getByRole("radio", { name: "良い" }));
  await waitFor(() =>
    expect(posts(requests).at(-1)?.body).toBe(
      '{"answer":"good","reason":null}',
    ),
  );
  await waitFor(() => expect(checked()).toEqual(["良い"]));
});

it("完了確認待ちでも完了でもない課題の詳細には、アンケートが出ない（AC-f97aeecb）", async () => {
  for (const status of [
    "in_progress",
    "classified",
    "withdrawn",
    "verifying",
  ]) {
    cleanup();
    const { root } = await openDetail(
      show({ challenge: { status, status_label: status }, tree: { status } }),
    );
    expect(within(root).queryByTestId("completion-survey")).toBeNull();
  }
});
