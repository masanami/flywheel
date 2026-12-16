import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type { Goal, PrioritiesResponse } from "../../api/types.gen.ts";
import {
  FakeEventSource,
  type Recorded,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 目標と優先度の画面（表示だけ）。値は架空のもの。

let lastRequests: Recorded[] = [];

async function open(
  body: PrioritiesResponse,
  goals: Goal[] = [],
  extra: Record<string, unknown> = {},
) {
  window.location.hash = "#/a/alpha/goals";
  const fakes = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/priorities": body,
    "/api/v1/workspaces/alpha/goals": { goals },
    ...extra,
  });
  lastRequests = fakes.requests;
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  return screen.findByTestId("goals-screen");
}

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("ポジションのファイルの節の中身が、書かれているとおり（P3 まで）に出て、書かれていない P4 は出ない", async () => {
  const root = await open({
    body: "- **P0**: 壊れているもの\n- **P3**: 放置しても壊れない改善",
    heading: "5. 優先度の判定規則（P0〜P3）",
    state: "ok",
  });
  const sec = await within(root).findByTestId("goals-priorities");
  const items = within(sec).getAllByRole("listitem");
  // #1768: 行の頭の「**P0**:」は札に出し、本文からは外す
  expect(items.map((i) => i.textContent)).toEqual([
    "P0壊れているもの編集",
    "P3放置しても壊れない改善編集",
  ]);
  expect(sec.textContent).not.toContain("P4");
  expect(within(root).getByTestId("goals-source").textContent).toBe(
    "5. 優先度の判定規則（P0〜P3）",
  );
});

it("節が無いときはその旨が出て、画面の見出しと案内は残る", async () => {
  const root = await open({ body: "", heading: "", state: "no_section" });
  expect(await within(root).findByTestId("goals-no-section")).toHaveTextContent(
    "優先度の節",
  );
  expect(
    within(root).getByRole("heading", { name: "目標と優先度" }),
  ).toBeInTheDocument();
  expect(within(root).queryByTestId("goals-priorities")).toBeNull();
});

it("ファイルを読めないときはその旨が出て、画面は壊れない", async () => {
  const root = await open({ body: "", heading: "", state: "unreadable" });
  expect(await within(root).findByTestId("goals-unreadable")).toHaveTextContent(
    "読めません",
  );
  expect(within(root).getByTestId("goals-note")).toBeInTheDocument();
});

it("案内と例があり、優先度の行の編集のボタンがあり、目標のフォームは閉じている（入力の部品は無い）", async () => {
  const root = await open({
    body: "- **P0**: 壊れているもの\n- 補足の行",
    heading: "優先度",
    state: "ok",
  });
  await within(root).findByTestId("goals-priorities");
  // #1768: 案内の枠（.screen-guide）は外し、画面の末尾の 1 つの注記にまとめる
  expect(within(root).queryByTestId("goals-guide")).toBeNull();
  expect(root.querySelector(".screen-guide")).toBeNull();
  expect(within(root).getByTestId("goals-note").textContent).toContain(
    "右の対話の欄で伝えて",
  );
  // 優先度の行の「編集」と、目標の節の「目標を足す」
  expect(within(root).getAllByRole("button")).toHaveLength(2);
  expect(
    within(root).getByRole("button", { name: "P0 を編集" }),
  ).toBeInTheDocument();
  expect(root.querySelectorAll("input, select, textarea")).toHaveLength(0);
});

const box = () =>
  screen.getByRole("textbox", {
    name: "オーケストレーターへの文",
  }) as HTMLTextAreaElement;

it("編集で、書き出しが入力へ入り（P0〜P4 の固定ではなく書かれた行だけ）、フォーカスが移り、送信はされない", async () => {
  const root = await open({
    body: "- **P0**: 壊れているもの\n- **P7**: 独自の行",
    heading: "優先度",
    state: "ok",
  });
  await within(root).findByTestId("goals-priorities");
  expect(within(root).queryByRole("button", { name: "P3 を編集" })).toBeNull();
  const posted = vi.mocked(fetch).mock.calls.length;
  fireEvent.click(within(root).getByRole("button", { name: "P7 を編集" }));
  await waitFor(() => expect(box()).toHaveFocus());
  expect(box().value).toBe("P7 の説明を次のように直して: ");
  const methods = vi
    .mocked(fetch)
    .mock.calls.slice(posted)
    .map(([, init]) => (init as RequestInit | undefined)?.method ?? "GET");
  expect(methods.filter((m) => m !== "GET")).toEqual([]);
});

it("未送信文は残して末尾へ改行して足し、同じ書き出しは重ねず、別の行は足す", async () => {
  const root = await open({
    body: "- **P0**: 壊れているもの\n- **P3**: 改善",
    heading: "優先度",
    state: "ok",
  });
  await within(root).findByTestId("goals-priorities");
  fireEvent.change(box(), { target: { value: "書きかけ" } });
  const edit = (id: string) =>
    fireEvent.click(within(root).getByRole("button", { name: `${id} を編集` }));
  edit("P3");
  expect(box().value).toBe("書きかけ\nP3 の説明を次のように直して: ");
  edit("P3");
  expect(box().value).toBe("書きかけ\nP3 の説明を次のように直して: ");
  edit("P0");
  expect(box().value).toBe(
    "書きかけ\nP3 の説明を次のように直して: \nP0 の説明を次のように直して: ",
  );
});

it("たたんだ対話の欄は、編集で開く", async () => {
  const root = await open({
    body: "- **P3**: 改善",
    heading: "優先度",
    state: "ok",
  });
  await within(root).findByTestId("goals-priorities");
  fireEvent.click(screen.getByRole("button", { name: "対話の欄をたたむ" }));
  fireEvent.click(within(root).getByRole("button", { name: "P3 を編集" }));
  await waitFor(() => expect(box()).toHaveFocus());
  expect(box().value).toBe("P3 の説明を次のように直して: ");
});

it("読み込みに失敗したときは誤りを出す", async () => {
  window.location.hash = "#/a/alpha/goals";
  installFakes({ ...fixtures() });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const root = await screen.findByTestId("goals-screen");
  // #1731: 型の名前（ApiError）を付けず、誤りの色の印を付ける。
  for (const id of ["goals-priorities-error", "goals-list-error"]) {
    const el = await within(root).findByTestId(id);
    expect(el).not.toHaveTextContent("ApiError");
    expect(el).toHaveClass("error-text");
  }
});

const goal = (id: string, statement: string, due: string | null): Goal => ({
  created_at: "2026-11-10T01:00:00.000Z",
  due_date: due,
  id,
  statement,
  status: "active",
  updated_at: "2026-11-10T01:00:00.000Z",
  withdraw_reason: null,
  withdrawn_at: null,
});

const OK = { body: "- **P0**: 架空", heading: "優先度", state: "ok" } as const;

it("目標が返る順のまま全件出て、期限の無いものは「期限なし」", async () => {
  const root = await open(OK, [
    goal("G-2", "架空の目標B", null),
    goal("G-1", "架空の目標A", "2027-03-31"),
  ]);
  const items = await within(root).findAllByTestId("goals-item");
  // #1768: 頭に番号の丸、期限は試作どおり「期限 2027-03-31」
  expect(items.map((i) => i.textContent)).toEqual([
    "1架空の目標B期限なし編集",
    "2架空の目標A期限 2027-03-31編集",
  ]);
});

it("目標が 0 件のときは、対話の欄で足せる旨が出る", async () => {
  const root = await open(OK, []);
  expect(await within(root).findByTestId("goals-empty")).toHaveTextContent(
    "対話の欄で足せます",
  );
  expect(within(root).queryByTestId("goals-list")).toBeNull();
});

it("目標の節に効く 2 点と「後の版」の説明があり、画面の末尾の注記に対話の欄で変える案内と例、同じ記録に残る旨がある", async () => {
  const root = await open(OK, [goal("G-1", "架空の目標A", null)]);
  await within(root).findByTestId("goals-list");
  const eff = within(root).getByTestId("goals-effect").textContent;
  expect(eff).toContain("提案するときの向き");
  expect(eff).toContain("並べ順");
  expect(eff).toContain("後の版");
  // #1768: 対話の欄の案内・例・同じ記録に残る旨は、末尾の 1 つの注記にまとめた
  const note = within(root).getByTestId("goals-note").textContent;
  expect(note).toContain("対話の欄で伝えて");
  expect(note).toContain("例:");
  expect(note).toContain("同じ記録に残ります");
  expect(note).toContain("取り下げた目標も記録には残ります");
  expect(within(root).queryByTestId("goals-list-guide")).toBeNull();
  expect(within(root).queryByTestId("goals-write-note")).toBeNull();
});

const G1 = goal("G-1", "架空の目標A", "2027-03-31");
const EDIT_URL = "POST /api/v1/workspaces/alpha/goals/G-1/edit";
const posts = () => lastRequests.filter((r) => r.method === "POST");
const jsonResp = (status: number, body: unknown) => () =>
  new Response(JSON.stringify(body), { status });

it("「編集」でフォームが開き、保存で文と期限と版（updated_at）を送って、閉じて一覧を読み直す", async () => {
  const root = await open(OK, [G1], {
    [EDIT_URL]: jsonResp(200, { goal: G1 }),
  });
  await within(root).findByTestId("goals-list");
  fireEvent.click(
    within(root).getByRole("button", { name: "架空の目標A を編集" }),
  );
  const form = within(root).getByTestId("goals-form");
  fireEvent.change(within(form).getByLabelText("目標"), {
    target: { value: "直した目標" },
  });
  fireEvent.change(within(form).getByLabelText("期限"), {
    target: { value: "" },
  });
  fireEvent.click(within(form).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(posts()).toHaveLength(1));
  expect(JSON.parse(posts()[0]?.body ?? "{}")).toEqual({
    statement: "直した目標",
    due_date: "",
    expected_updated_at: "2026-11-10T01:00:00.000Z",
  });
  await waitFor(() =>
    expect(within(root).queryByTestId("goals-form")).toBeNull(),
  );
});

it("キャンセルでは何も送らず、フォームが閉じて一覧はそのまま", async () => {
  const root = await open(OK, [G1]);
  await within(root).findByTestId("goals-list");
  fireEvent.click(
    within(root).getByRole("button", { name: "架空の目標A を編集" }),
  );
  fireEvent.change(
    within(within(root).getByTestId("goals-form")).getByLabelText("目標"),
    {
      target: { value: "書きかけ" },
    },
  );
  fireEvent.click(within(root).getByRole("button", { name: "キャンセル" }));
  expect(within(root).queryByTestId("goals-form")).toBeNull();
  expect(posts()).toHaveLength(0);
  expect(within(root).getByTestId("goals-item").textContent).toContain(
    "架空の目標A",
  );
});

it("「目標を足す」で空のフォームが開き（取り下げは無い）、保存で add を送る", async () => {
  const root = await open(OK, [], {
    "POST /api/v1/workspaces/alpha/goals/add": jsonResp(200, { goal: G1 }),
  });
  await within(root).findByTestId("goals-empty");
  fireEvent.click(within(root).getByTestId("goals-add"));
  const form = within(root).getByTestId("goals-form");
  expect(within(form).queryByRole("button", { name: "取り下げ" })).toBeNull();
  fireEvent.change(within(form).getByLabelText("目標"), {
    target: { value: "新しい目標" },
  });
  fireEvent.change(within(form).getByLabelText("期限"), {
    target: { value: "2027-05-01" },
  });
  fireEvent.click(within(form).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(posts()).toHaveLength(1));
  expect(posts()[0]?.url).toBe("/api/v1/workspaces/alpha/goals/add");
  expect(JSON.parse(posts()[0]?.body ?? "{}")).toEqual({
    statement: "新しい目標",
    due_date: "2027-05-01",
  });
});

const openWithdraw = async (root: HTMLElement) => {
  await within(root).findByTestId("goals-list");
  fireEvent.click(
    within(root).getByRole("button", { name: "架空の目標A を編集" }),
  );
  fireEvent.click(within(root).getByRole("button", { name: "取り下げ" }));
};

it("「取り下げ」は理由の欄を開くだけで、「取り下げる」で確定するまで送らない", async () => {
  const root = await open(OK, [G1], {
    "POST /api/v1/workspaces/alpha/goals/G-1/withdraw": jsonResp(200, {
      goal: G1,
    }),
  });
  await openWithdraw(root);
  const box = within(root).getByTestId("goals-withdraw");
  expect(within(box).getByRole("button", { name: "取り下げる" })).toBeEnabled();
  expect(posts()).toHaveLength(0);
});

it("書いた理由が取り下げの口の reason に、版つきで渡る", async () => {
  const root = await open(OK, [G1], {
    "POST /api/v1/workspaces/alpha/goals/G-1/withdraw": jsonResp(200, {
      goal: G1,
    }),
  });
  await openWithdraw(root);
  const box = within(root).getByTestId("goals-withdraw");
  fireEvent.change(within(box).getByRole("textbox"), {
    target: { value: "  方針が変わったため  " },
  });
  fireEvent.click(within(box).getByRole("button", { name: "取り下げる" }));
  await waitFor(() => expect(posts()).toHaveLength(1));
  expect(posts()[0]?.url).toBe("/api/v1/workspaces/alpha/goals/G-1/withdraw");
  expect(JSON.parse(posts()[0]?.body ?? "{}")).toEqual({
    reason: "方針が変わったため",
    expected_updated_at: "2026-11-10T01:00:00.000Z",
  });
});

it("理由が空（空白だけ）のまま確定すると、決まった文が reason に渡る", async () => {
  const root = await open(OK, [G1], {
    "POST /api/v1/workspaces/alpha/goals/G-1/withdraw": jsonResp(200, {
      goal: G1,
    }),
  });
  await openWithdraw(root);
  const box = within(root).getByTestId("goals-withdraw");
  fireEvent.change(within(box).getByRole("textbox"), {
    target: { value: "   " },
  });
  fireEvent.click(within(box).getByRole("button", { name: "取り下げる" }));
  await waitFor(() => expect(posts()).toHaveLength(1));
  expect(JSON.parse(posts()[0]?.body ?? "{}")).toEqual({
    reason: "画面から取り下げた",
    expected_updated_at: "2026-11-10T01:00:00.000Z",
  });
});

it("入力が正しくないときは送らず理由を出し、入力は残る", async () => {
  const root = await open(OK, [G1]);
  await within(root).findByTestId("goals-list");
  fireEvent.click(
    within(root).getByRole("button", { name: "架空の目標A を編集" }),
  );
  fireEvent.change(
    within(within(root).getByTestId("goals-form")).getByLabelText("期限"),
    {
      target: { value: "来月" },
    },
  );
  fireEvent.click(within(root).getByRole("button", { name: "保存" }));
  expect(await within(root).findByTestId("goals-form-error")).toHaveTextContent(
    "期限は",
  );
  expect(
    (
      within(within(root).getByTestId("goals-form")).getByLabelText(
        "期限",
      ) as HTMLInputElement
    ).value,
  ).toBe("来月");
  expect(posts()).toHaveLength(0);
});

it("保存に失敗したら、入力を残したまま理由を出す。版が違う（409）ときは上書きしていない旨を出す", async () => {
  const root = await open(OK, [G1], {
    [EDIT_URL]: jsonResp(409, {
      error: { code: "conflict", message: "ほかの経路で先に変わっている" },
    }),
  });
  await within(root).findByTestId("goals-list");
  fireEvent.click(
    within(root).getByRole("button", { name: "架空の目標A を編集" }),
  );
  fireEvent.change(
    within(within(root).getByTestId("goals-form")).getByLabelText("目標"),
    {
      target: { value: "自分の入力" },
    },
  );
  fireEvent.click(within(root).getByRole("button", { name: "保存" }));
  expect(await within(root).findByTestId("goals-form-error")).toHaveTextContent(
    "上書きしていません",
  );
  expect(
    (
      within(within(root).getByTestId("goals-form")).getByLabelText(
        "目標",
      ) as HTMLInputElement
    ).value,
  ).toBe("自分の入力");
});

it("目標を読めないときはその旨が出て、優先度の節は出る", async () => {
  window.location.hash = "#/a/alpha/goals";
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/priorities": OK,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const root = await screen.findByTestId("goals-screen");
  expect(
    await within(root).findByTestId("goals-list-error"),
  ).toBeInTheDocument();
  expect(
    await within(root).findByTestId("goals-priorities"),
  ).toBeInTheDocument();
});

it("直している目標が一覧から消えたら（別の経路で取り下げられた）、フォームは閉じて、ほかの操作が押せる", async () => {
  let gone = false;
  const root = await open(OK, [], {
    "/api/v1/workspaces/alpha/goals": () =>
      new Response(JSON.stringify({ goals: gone ? [] : [G1] }), {
        status: 200,
      }),
  });
  await within(root).findByTestId("goals-list");
  fireEvent.click(
    within(root).getByRole("button", { name: "架空の目標A を編集" }),
  );
  expect(within(root).getByTestId("goals-form")).toBeInTheDocument();
  gone = true;
  act(() =>
    FakeEventSource.latest.send({
      type: "workspace_changed",
      workspace: "alpha",
    }),
  );
  await waitFor(() =>
    expect(within(root).queryByTestId("goals-form")).toBeNull(),
  );
  // フォームは一覧の行と一緒に先に消え、状態を閉じる効果はその後に走るので、押せるようになるまで待つ。
  await waitFor(() =>
    expect(within(root).getByTestId("goals-add")).toBeEnabled(),
  );
});

// #1761: 優先度の行の「編集」と「目標を足す」は小さな「編集」の形。
it("優先度の行の「編集」と「目標を足す」は小さな「編集」の形の印を持つ", async () => {
  const root = await open({
    body: "- **P0**: 壊れているもの",
    heading: "優先度",
    state: "ok",
  });
  await within(root).findByTestId("goals-priorities");
  expect(within(root).getByRole("button", { name: "P0 を編集" })).toHaveClass(
    "small-button",
  );
  expect(within(root).getByTestId("goals-add")).toHaveClass("small-button");
});

// #1768: 試作 v8 の目標と優先度（goals.html）に寄せる。
describe("試作 v8 の形", () => {
  it("優先度の節が目標の節より前にあり、節の元は優先度の見出しの右に出る", async () => {
    const root = await open(OK, [goal("G-1", "架空の目標A", null)]);
    await within(root).findByTestId("goals-list");
    const prio = within(root).getByRole("heading", { name: "優先度" });
    const goalsHead = within(root).getByRole("heading", { name: "目標" });
    expect(
      prio.compareDocumentPosition(goalsHead) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      within(root).getByTestId("goals-source").closest(".goals-sec-head"),
    ).not.toBeNull();
  });

  it("優先度は 1 行 1 箱で、頭に塗りの札（P の番号）、本文、続きの行は小さな補足、右に「編集」", async () => {
    const root = await open({
      body: "- **P0**: 壊れているもの\n  ほかより先に着手する\n- **P4**: アイデア",
      heading: "優先度",
      state: "ok",
    });
    const sec = await within(root).findByTestId("goals-priorities");
    const rows = within(sec).getAllByTestId("goals-priority");
    expect(rows).toHaveLength(2);
    for (const r of rows) expect(r).toHaveClass("card");
    const tag = within(rows[0] as HTMLElement).getByText("P0");
    expect(tag).toHaveClass("tag");
    expect(tag).toHaveAttribute("data-fill", "true");
    expect(tag).toHaveAttribute("data-priority", "P0");
    expect(
      within(rows[0] as HTMLElement).getByTestId("goals-priority-note"),
    ).toHaveTextContent("ほかより先に着手する");
    expect(
      within(rows[1] as HTMLElement).queryByTestId("goals-priority-note"),
    ).toBeNull();
    expect(
      within(rows[1] as HTMLElement).getByRole("button", { name: "P4 を編集" }),
    ).toHaveClass("small-button");
  });

  it("P で始まらない行も箱で出すが、札と「編集」は付けない。リストの外の文はそのまま出る", async () => {
    const root = await open({
      body: "判定の前置き\n\n- **P0**: 壊れているもの\n- 補足の行",
      heading: "優先度",
      state: "ok",
    });
    const sec = await within(root).findByTestId("goals-priorities");
    expect(sec).not.toHaveTextContent("判定の前置き");
    expect(within(root).getByTestId("goals-preface")).toHaveTextContent(
      "判定の前置き",
    );
    const rows = within(sec).getAllByTestId("goals-priority");
    expect(rows.map((r) => r.textContent)).toEqual([
      "P0壊れているもの編集",
      "補足の行",
    ]);
    expect(within(rows[1] as HTMLElement).queryByRole("button")).toBeNull();
    expect((rows[1] as HTMLElement).querySelector(".tag")).toBeNull();
  });

  it("「?」を閉じた間は前置き・説明文が見えず、開くとポジションのファイルの文と対話の欄の案内が読める", async () => {
    const root = await open({
      body: "判定の前置き\n\n- **P0**: 壊れているもの",
      heading: "優先度",
      state: "ok",
    });
    const help = await within(root).findByTestId("goals-priorities-help");
    expect(help).not.toHaveAttribute("open");
    expect(within(help).getByTestId("goals-preface")).not.toBeVisible();
    fireEvent.click(within(help).getByText("?"));
    expect(help).toHaveAttribute("open");
    const preface = within(help).getByTestId("goals-preface");
    expect(preface).toBeVisible();
    expect(preface).toHaveTextContent(
      "ポジションのファイルに書かれた前置きの文",
    );
    expect(help).toHaveTextContent("対話の欄");
    const goalsHelp = within(root).getByTestId("goals-help");
    expect(within(goalsHelp).getByTestId("goals-effect")).not.toBeVisible();
    fireEvent.click(within(goalsHelp).getByText("?"));
    expect(within(goalsHelp).getByTestId("goals-note")).toBeVisible();
  });

  it("番号を持つ行が無いファイルは、節の本文をそのまま本文に出し、「?」に前置きを重ねない", async () => {
    const root = await open({
      body: "ただの文\n\n- 番号の無い行",
      heading: "優先度",
      state: "ok",
    });
    const sec = await within(root).findByTestId("goals-priorities");
    expect(sec).toHaveTextContent("ただの文");
    expect(sec).toHaveTextContent("番号の無い行");
    expect(within(root).queryByTestId("goals-preface")).toBeNull();
  });

  it("目標は 1 行 1 箱で、頭に番号の丸、本文は太字の印、右に期限と「編集」", async () => {
    const root = await open(OK, [goal("G-1", "架空の目標A", "2027-03-31")]);
    const [item] = await within(root).findAllByTestId("goals-item");
    expect(item).toHaveClass("card");
    expect(item?.querySelector(".goals-num")).toHaveTextContent("1");
    expect(item?.querySelector(".goals-statement")).toHaveTextContent(
      "架空の目標A",
    );
    const due = item?.querySelector(".goals-due");
    expect(due).toHaveTextContent("期限 2027-03-31");
    expect(
      within(due as HTMLElement).getByRole("button", {
        name: "架空の目標A を編集",
      }),
    ).toBeInTheDocument();
  });
});
