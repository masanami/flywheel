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
import { App } from "../../App.tsx";
import type { OperationQuestion } from "../../api/types.gen.ts";
import {
  FakeEventSource,
  emptyStatus,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 上げる途中の問い（承認の後に、上げるフローが検査の失敗や衝突を直せずに出した問い）の、あなた待ちの行と回答。
// 入力は、状況の口（needs_human.operation_questions）が返す形。選択肢の名前と「選ぶとどうなるか」は口の文をそのまま出す。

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
  vi.unstubAllGlobals();
  document.head.innerHTML = "";
  cleanup();
});

const checks: OperationQuestion = {
  answer: null,
  answer_command: "flywheel answer OP-7 --option <選択肢> [--answer <文>]",
  challenge_id: "C-20",
  challenge_title: "検査が落ちた課題",
  closed_at: null,
  handed_at: null,
  id: 11,
  note_undelivered: false,
  operation_id: "OP-7",
  options: [
    { effect: "落ちた検査を直してから上げ直す", id: "fix", label: "直す" },
    { effect: "直さずにもう一度検査する", id: "rerun", label: "やり直す" },
    {
      effect: "main に入れるのを中止する（上限なので、選ぶと失敗で終わる）",
      id: "abort",
      label: "やめる",
    },
  ],
  raised_at: "2026-12-01T00:00:00Z",
  reason: "検査が落ちた <b>x</b>\nexit status 1",
};
const conflict: OperationQuestion = {
  ...checks,
  challenge_id: "C-21",
  challenge_title: "衝突の課題",
  id: 12,
  operation_id: "OP-8",
  options: [
    {
      effect: "回答の文を直す AI に渡して上げ直す",
      id: "retry",
      label: "回答を付けて上げ直す",
    },
    { effect: "中止する", id: "abort", label: "やめる" },
  ],
  reason: "衝突を直せずに終わった",
};

const ok = () =>
  json(200, {
    question: { ...checks, answer: { option: "fix", text: "" } },
    release: { challenge_id: "C-20", started: true },
  });

interface World {
  qs: OperationQuestion[];
  post: (body: string) => Response;
}

async function show(world: World) {
  window.location.hash = "#/a/alpha/waiting";
  const { requests } = installFakes({
    ...fixtures(),
    "/api/v1/needs-human": () =>
      json(200, {
        unreadable_workspaces: [],
        workspaces: [
          {
            name: "alpha",
            needs_human: {
              ...emptyStatus.needs_human,
              operation_questions: world.qs,
            },
          },
        ],
      }),
    "/api/v1/questions": { questions: [], unreadable_workspaces: [] },
    [`POST ${BASE}/operations/OP-7/answer`]: (r: { body: string | null }) =>
      world.post(r.body ?? ""),
    [`POST ${BASE}/operations/OP-8/answer`]: (r: { body: string | null }) =>
      world.post(r.body ?? ""),
  });
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  await screen.findByTestId("waiting-rows");
  return { requests };
}

const rowOf = (id: string) =>
  within(screen.getByTestId("waiting-rows"))
    .getAllByRole("listitem")
    .find((li) => li.getAttribute("data-challenge-id") === id) as HTMLElement;
const open = (li: HTMLElement) =>
  fireEvent.click(li.querySelector(":scope > .waiting-head") as HTMLElement);
const answers = (
  requests: { method: string; url: string; body: string | null }[],
) => requests.filter((r) => r.method === "POST" && r.url.includes("/answer"));

it("2 種類の問いが、課題の題名・理由・選択肢つきで、別の種類の行として出る。承認のボタンは出ず、件数に 1 回ずつ数える", async () => {
  await show({ qs: [checks, conflict], post: ok });
  const a = rowOf("C-20");
  const b = rowOf("C-21");
  expect(a.dataset.kind).toBe("operation_question");
  expect(a).toHaveTextContent("検査が落ちた課題");
  expect(a).toHaveTextContent("上げる途中の問い");
  expect(b).toHaveTextContent("衝突の課題");
  expect(
    screen.getByRole("heading", { name: /^あなた待ち/ }),
  ).toHaveTextContent("2 件");
  open(a);
  // 理由は文字のまま（HTML として解釈しない）
  expect(within(a).getByTestId("operation-reason")).toHaveTextContent(
    "検査が落ちた <b>x</b>",
  );
  expect(a.querySelector("b")).toBeNull();
  // 選択肢の名前と効果は口の文のまま
  const buttons = within(a).getAllByTestId("operation-option-button");
  expect(buttons.map((x) => x.textContent)).toEqual([
    "直す",
    "やり直す",
    "やめる",
  ]);
  expect(
    within(a).getAllByTestId("operation-option-effect")[2],
  ).toHaveTextContent("選ぶと失敗で終わる");
  open(b);
  expect(
    within(b)
      .getAllByTestId("operation-option-button")
      .map((x) => x.textContent),
  ).toEqual(["回答を付けて上げ直す", "やめる"]);
  // 承認のボタンは出さない
  expect(screen.queryByTestId("plan-panel-approve")).toBeNull();
  expect(screen.queryByText(/承認する/)).toBeNull();
});

it("「直す」は文が任意で、確かめてから 1 回だけ送る（二度押ししても 1 回）。文を書けば本文に入る", async () => {
  const world: World = { qs: [checks], post: ok };
  const { requests } = await show(world);
  const a = rowOf("C-20");
  open(a);
  fireEvent.click(
    within(a).getAllByTestId("operation-option-button")[0] as HTMLElement,
  );
  // 文の欄は任意。空でも送れる
  const send = within(a).getByTestId("operation-confirm-send");
  expect(send).not.toBeDisabled();
  fireEvent.change(within(a).getByTestId("operation-text"), {
    target: { value: "試験を直して" },
  });
  fireEvent.click(send);
  fireEvent.click(send);
  await waitFor(() => expect(answers(requests)).toHaveLength(1));
  expect(JSON.parse(answers(requests)[0]?.body ?? "{}")).toEqual({
    option: "fix",
    question_id: 11,
    text: "試験を直して",
  });
  expect(answers(requests)[0]?.url).toBe(`${BASE}/operations/OP-7/answer`);
  expect(await within(a).findByTestId("decision-accepted")).toHaveTextContent(
    "✓ 「直す」で答えました",
  );
});

it("「やり直す」は文の欄が出ず、文なしで送る", async () => {
  const { requests } = await show({ qs: [checks], post: ok });
  const a = rowOf("C-20");
  open(a);
  fireEvent.click(
    within(a).getAllByTestId("operation-option-button")[1] as HTMLElement,
  );
  expect(within(a).queryByTestId("operation-text")).toBeNull();
  fireEvent.click(within(a).getByTestId("operation-confirm-send"));
  await waitFor(() => expect(answers(requests)).toHaveLength(1));
  expect(JSON.parse(answers(requests)[0]?.body ?? "{}")).toEqual({
    option: "rerun",
    question_id: 11,
  });
});

it("「回答を付けて上げ直す」は文が必須で、空白だけの間は送れない。書けば本文に入る", async () => {
  const { requests } = await show({
    qs: [conflict],
    post: ok,
  });
  const b = rowOf("C-21");
  open(b);
  fireEvent.click(
    within(b).getAllByTestId("operation-option-button")[0] as HTMLElement,
  );
  const send = within(b).getByTestId("operation-confirm-send");
  expect(send).toBeDisabled();
  fireEvent.change(within(b).getByTestId("operation-text"), {
    target: { value: "   " },
  });
  expect(send).toBeDisabled();
  fireEvent.click(send);
  expect(answers(requests)).toHaveLength(0);
  fireEvent.change(within(b).getByTestId("operation-text"), {
    target: { value: "main を取り込んで直して" },
  });
  expect(send).not.toBeDisabled();
  fireEvent.click(send);
  await waitFor(() => expect(answers(requests)).toHaveLength(1));
  expect(JSON.parse(answers(requests)[0]?.body ?? "{}")).toEqual({
    option: "retry",
    question_id: 12,
    text: "main を取り込んで直して",
  });
});

it("問いが先に閉じていた（409）ときは、その旨を出して一覧を読み直す", async () => {
  const world: World = {
    qs: [checks],
    post: () => json(409, { error: { code: "conflict", message: "x" } }),
  };
  const { requests } = await show(world);
  const before = requests.filter((r) => r.url === "/api/v1/needs-human").length;
  const a = rowOf("C-20");
  open(a);
  fireEvent.click(
    within(a).getAllByTestId("operation-option-button")[1] as HTMLElement,
  );
  fireEvent.click(within(a).getByTestId("operation-confirm-send"));
  expect(
    await within(a).findByTestId("operation-answer-error"),
  ).toHaveTextContent("先に閉じたか、別の経路で答え済み");
  await waitFor(() =>
    expect(
      requests.filter((r) => r.url === "/api/v1/needs-human").length,
    ).toBeGreaterThan(before),
  );
});
