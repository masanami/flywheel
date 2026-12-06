import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type { Goal, PrioritiesResponse } from "../../api/types.gen.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 目標と優先度の画面（表示だけ）。値は架空のもの。

async function open(body: PrioritiesResponse, goals: Goal[] = []) {
  window.location.hash = "#/a/alpha/goals";
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/priorities": body,
    "/api/v1/workspaces/alpha/goals": { goals },
  });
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
  expect(items.map((i) => i.textContent)).toEqual([
    "P0: 壊れているもの編集",
    "P3: 放置しても壊れない改善編集",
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
  expect(within(root).getByTestId("goals-guide")).toBeInTheDocument();
});

it("案内と例があり、編集のボタンは優先度の行にだけあって、入力の部品は無い", async () => {
  const root = await open({
    body: "- **P0**: 壊れているもの\n- 補足の行",
    heading: "優先度",
    state: "ok",
  });
  await within(root).findByTestId("goals-priorities");
  expect(within(root).getByTestId("goals-guide").textContent).toContain(
    "当面は右の対話の欄で伝えてください。",
  );
  expect(within(root).getAllByRole("button")).toHaveLength(1);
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
  expect(
    await within(root).findByTestId("goals-priorities-error"),
  ).toBeInTheDocument();
  expect(
    await within(root).findByTestId("goals-list-error"),
  ).toBeInTheDocument();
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
  expect(items.map((i) => i.textContent)).toEqual([
    "架空の目標B期限なし",
    "架空の目標A期限: 2027-03-31",
  ]);
});

it("目標が 0 件のときは、対話の欄で足せる旨が出る", async () => {
  const root = await open(OK, []);
  expect(await within(root).findByTestId("goals-empty")).toHaveTextContent(
    "対話の欄で足せます",
  );
  expect(within(root).queryByTestId("goals-list")).toBeNull();
});

it("目標の節に、対話の欄で変える案内と例、効く 2 点と「後の版」の説明があり、編集の部品は無い", async () => {
  const root = await open(OK, [goal("G-1", "架空の目標A", null)]);
  await within(root).findByTestId("goals-list");
  const guide = within(root).getByTestId("goals-list-guide").textContent;
  expect(guide).toContain("対話の欄で伝えてください");
  expect(guide).toContain("例:");
  const eff = within(root).getByTestId("goals-effect").textContent;
  expect(eff).toContain("提案するときの向き");
  expect(eff).toContain("並べ順");
  expect(eff).toContain("後の版");
  // 目標の一覧には編集の部品を置かない（優先度の行の「編集」は #1580）。
  expect(
    within(within(root).getByTestId("goals-list")).queryAllByRole("button"),
  ).toHaveLength(0);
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
