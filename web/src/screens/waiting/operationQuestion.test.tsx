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
import { OPERATION_ALREADY_ANSWERED_MARKER } from "../../parts/OperationQuestionPanel.tsx";
import {
  realOperationQuestions,
  realQuestion,
} from "../../testdata/operationQuestions.ts";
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

// 入力は、core が実際に立てた問い（internal/core の TestOperationQuestionsRealGolden → internal/view の TestOperationQuestionsRealWebGolden が固定する
// web/src/testdata/operation-questions.json）。理由・選択肢の名前と効果は書き写さない。題名は場面の名前。
const checks = realQuestion("promotion-failed"); // 検査の失敗の待ち（試験を直す・もう一度検査する・やめる）
const exhausted = realQuestion("promotion-failed-rerun-exhausted"); // やり直す回数を使い切った待ち
const conflict = realQuestion("sync_conflict"); // 衝突を直せずに終わった依頼（回答を付けて上げ直す・やめる）
const checksId = checks.challenge_id;
const conflictId = conflict.challenge_id;

const ok = () =>
  json(200, {
    question: { ...checks, answer: { option: "fix", text: "" } },
    release: { challenge_id: checksId, started: true },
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
    ...Object.fromEntries(
      realOperationQuestions.map((q) => [
        `POST ${BASE}/operations/${q.operation_id}/answer`,
        (r: { body: string | null }) => world.post(r.body ?? ""),
      ]),
    ),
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

const firstLine = (t: string) => t.split("\n")[0] as string;
const optionButtons = (li: HTMLElement) =>
  within(li).getAllByTestId("operation-option-button");
const pick = (li: HTMLElement, i: number) =>
  fireEvent.click(optionButtons(li)[i] as HTMLElement);

it("core が実際に立てた 8 つの問いが、題名・理由・選択肢（名前と効果）つきで 1 行ずつ出る。承認のボタンは出ず、件数に 1 回ずつ数える", async () => {
  await show({ qs: realOperationQuestions, post: ok });
  expect(
    screen.getByRole("heading", { name: /^あなた待ち/ }),
  ).toHaveTextContent(`${realOperationQuestions.length} 件`);
  for (const q of realOperationQuestions) {
    // 承認の行に二重に出ない（同じ課題の行は 1 つだけ）
    const rows = within(screen.getByTestId("waiting-rows"))
      .getAllByRole("listitem")
      .filter((li) => li.getAttribute("data-challenge-id") === q.challenge_id);
    expect(rows).toHaveLength(1);
    const li = rows[0] as HTMLElement;
    expect(li.dataset.kind).toBe("operation_question");
    expect(li).toHaveTextContent(q.challenge_title);
    expect(li).toHaveTextContent("上げる途中の問い");
    open(li);
    expect(within(li).getByTestId("operation-reason")).toHaveTextContent(
      firstLine(q.reason),
    );
    // 選択肢の名前と効果は口の文のまま
    expect(optionButtons(li).map((x) => x.textContent)).toEqual(
      q.options.map((o) => o.label),
    );
    expect(
      within(li)
        .getAllByTestId("operation-option-effect")
        .map((x) => x.textContent),
    ).toEqual(q.options.map((o) => o.effect));
  }
  // 承認のボタンは出さない
  expect(screen.queryByTestId("plan-panel-approve")).toBeNull();
  expect(screen.queryByText(/承認する/)).toBeNull();
});

it("実物の選択肢の名前が出る（試験を直す・もう一度検査する・回答を付けて上げ直す・やめる）", async () => {
  await show({ qs: [checks, conflict], post: ok });
  const a = rowOf(checksId);
  open(a);
  expect(optionButtons(a).map((x) => x.textContent)).toEqual([
    "試験を直す",
    "もう一度検査する",
    "やめる",
  ]);
  const b = rowOf(conflictId);
  open(b);
  expect(optionButtons(b).map((x) => x.textContent)).toEqual([
    "回答を付けて上げ直す",
    "やめる",
  ]);
});

it("回数を使い切った選択肢には、core の文（選ぶと失敗で終わる旨）が出る", async () => {
  await show({ qs: [exhausted], post: ok });
  const a = rowOf(exhausted.challenge_id);
  open(a);
  const rerun = exhausted.options.find((o) => o.id === "rerun");
  expect(rerun?.effect).toContain("選ぶとこの作業は失敗で終わります");
  const effects = within(a)
    .getAllByTestId("operation-option-effect")
    .map((x) => x.textContent);
  expect(effects[exhausted.options.findIndex((o) => o.id === "rerun")]).toBe(
    rerun?.effect,
  );
  // 使い切っていない選択肢には付かない
  expect(effects.filter((e) => e?.includes("失敗で終わります"))).toHaveLength(
    1,
  );
});

it("理由は HTML として解釈しない文字のまま出る", async () => {
  await show({
    qs: [{ ...checks, reason: `${checks.reason}\n<b>x</b>` }],
    post: ok,
  });
  const a = rowOf(checksId);
  open(a);
  expect(within(a).getByTestId("operation-reason")).toHaveTextContent(
    "<b>x</b>",
  );
  expect(a.querySelector("b")).toBeNull();
});

it("「試験を直す」は文が任意で、確かめてから 1 回だけ送る（二度押ししても 1 回）。文を書けば本文に入る", async () => {
  const world: World = { qs: [checks], post: ok };
  const { requests } = await show(world);
  const a = rowOf(checksId);
  open(a);
  pick(a, 0);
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
    question_id: checks.id,
    text: "試験を直して",
  });
  expect(answers(requests)[0]?.url).toBe(
    `${BASE}/operations/${checks.operation_id}/answer`,
  );
  expect(await within(a).findByTestId("decision-accepted")).toHaveTextContent(
    "✓ 「試験を直す」で答えました",
  );
});

it("「もう一度検査する」は文の欄が出ず、文なしで送る", async () => {
  const { requests } = await show({ qs: [checks], post: ok });
  const a = rowOf(checksId);
  open(a);
  pick(a, 1);
  expect(within(a).queryByTestId("operation-text")).toBeNull();
  fireEvent.click(within(a).getByTestId("operation-confirm-send"));
  await waitFor(() => expect(answers(requests)).toHaveLength(1));
  expect(JSON.parse(answers(requests)[0]?.body ?? "{}")).toEqual({
    option: "rerun",
    question_id: checks.id,
  });
});

it("「やめる」は文の欄が出ず、確かめてから、option が abort・問いの番号つき・文なしの要求を 1 回だけ送る", async () => {
  for (const q of [checks, conflict]) {
    cleanup();
    const { requests } = await show({ qs: [q], post: ok });
    const li = rowOf(q.challenge_id);
    open(li);
    pick(
      li,
      q.options.findIndex((o) => o.id === "abort"),
    );
    // 確かめる前は送らない
    expect(answers(requests)).toHaveLength(0);
    expect(within(li).getByTestId("operation-confirm")).toHaveTextContent(
      "「やめる」で答えます",
    );
    expect(within(li).queryByTestId("operation-text")).toBeNull();
    const send = within(li).getByTestId("operation-confirm-send");
    fireEvent.click(send);
    fireEvent.click(send);
    await waitFor(() => expect(answers(requests)).toHaveLength(1));
    const body = JSON.parse(answers(requests)[0]?.body ?? "{}");
    expect(body).toEqual({ option: "abort", question_id: q.id });
    expect("text" in body).toBe(false);
    expect(answers(requests)[0]?.url).toBe(
      `${BASE}/operations/${q.operation_id}/answer`,
    );
  }
});

it("「回答を付けて上げ直す」は文が必須で、空白だけの間は送れない。書けば本文に入る", async () => {
  const { requests } = await show({
    qs: [conflict],
    post: ok,
  });
  const b = rowOf(conflictId);
  open(b);
  pick(b, 0);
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
    question_id: conflict.id,
    text: "main を取り込んで直して",
  });
});

// 実際の口が返す断り方（internal/server の operation_answer_test.go が固定する状態コードと本文）。
const refusals: Record<string, { status: number; body: unknown }> = {
  "先に閉じた（409 conflict）": {
    status: 409,
    body: { error: { code: "conflict", message: "core: conflict" } },
  },
  "問いが無い（404 not_found）": {
    status: 404,
    body: { error: { code: "not_found", message: "core: not found" } },
  },
  "答え済み（400 validation_failed・本文は core の文）": {
    status: 400,
    body: {
      error: {
        code: "validation_failed",
        message: `core: validation failed: the question of ${checks.operation_id} ${OPERATION_ALREADY_ANSWERED_MARKER} (rerun)`,
      },
    },
  },
};

for (const [name, refusal] of Object.entries(refusals)) {
  it(`${name}ときは、「先に閉じたか、別の経路で答え済み」を出して一覧を読み直す`, async () => {
    const world: World = {
      qs: [checks],
      post: () => json(refusal.status, refusal.body),
    };
    const { requests } = await show(world);
    const before = requests.filter(
      (r) => r.url === "/api/v1/needs-human",
    ).length;
    const a = rowOf(checksId);
    open(a);
    pick(a, 1);
    fireEvent.click(within(a).getByTestId("operation-confirm-send"));
    const err = await within(a).findByTestId("operation-answer-error");
    expect(err).toHaveTextContent("先に閉じたか、別の経路で答え済み");
    expect(err).not.toHaveTextContent("validation failed");
    await waitFor(() =>
      expect(
        requests.filter((r) => r.url === "/api/v1/needs-human").length,
      ).toBeGreaterThan(before),
    );
  });
}

it("知らない選択肢・必須の文が空の 400 は、答え済みの案内にせず、口の文を出す", async () => {
  const message = `core: validation failed: "retry" of ${conflict.operation_id} needs the answer text (--answer): it is passed to the AI that fixes the problem`;
  await show({
    qs: [conflict],
    post: () => json(400, { error: { code: "validation_failed", message } }),
  });
  const b = rowOf(conflictId);
  open(b);
  pick(b, 0);
  fireEvent.change(within(b).getByTestId("operation-text"), {
    target: { value: "x" },
  });
  fireEvent.click(within(b).getByTestId("operation-confirm-send"));
  const err = await within(b).findByTestId("operation-answer-error");
  expect(err).toHaveTextContent("needs the answer text");
  expect(err).not.toHaveTextContent("答え済み");
});
