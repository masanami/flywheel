import { act, render, screen, within } from "@testing-library/react";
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
    "P0: 壊れているもの",
    "P3: 放置しても壊れない改善",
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

it("編集の部品は無く、対話の欄で変える旨の案内と例がある", async () => {
  const root = await open({
    body: "- **P0**: 壊れているもの",
    heading: "優先度",
    state: "ok",
  });
  await within(root).findByTestId("goals-priorities");
  expect(within(root).getByTestId("goals-guide").textContent).toContain(
    "当面は右の対話の欄で伝えてください。",
  );
  expect(within(root).getByTestId("goals-guide").textContent).toContain("例:");
  expect(within(root).queryAllByRole("button")).toHaveLength(0);
  expect(root.querySelectorAll("input, select, textarea")).toHaveLength(0);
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
  expect(within(root).queryAllByRole("button")).toHaveLength(0);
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
