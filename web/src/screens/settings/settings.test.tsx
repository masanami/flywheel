import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type { SettingsResponse } from "../../api/types.gen.ts";
import {
  FakeEventSource,
  type FakeResponder,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 設定の画面（表示と、3 欄の編集）。値は架空のもの。

const amount = (usd: number, def = false) => ({ default: def, usd });

const settings = (p: Partial<SettingsResponse> = {}): SettingsResponse => ({
  auto_cycle: { default: false, enabled: true },
  cycle_budget: amount(100),
  max_run_budget: amount(60, true),
  proposal_limit: { count: 3, default: false },
  repos: [
    { name: "app", role: "improve" },
    { name: "example-org/docs", role: "ingest_only" },
  ],
  size_budgets: [
    { impl: amount(30, true), review: amount(25, true), size: "S" },
    { impl: amount(50), review: amount(30, true), size: "M" },
    { impl: amount(100, true), review: amount(40, true), size: "L" },
  ],
  version: "v1",
  ...p,
});

async function open(body: SettingsResponse, post?: FakeResponder) {
  window.location.hash = "#/a/alpha/settings";
  fakes = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/settings": body,
    ...(post ? { "POST /api/v1/workspaces/alpha/settings": post } : {}),
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  return screen.findByTestId("settings-screen");
}

let fakes: ReturnType<typeof installFakes>;

const posts = () => fakes.requests.filter((r) => r.method === "POST");

const saved =
  (outcome = "committed", detail: string | null = null) =>
  () =>
    new Response(
      JSON.stringify({
        changed: ["cycle_budget_usd"],
        commit: { commit: null, detail, outcome },
        version: "v2",
      }),
      { status: 200 },
    );

const failed = (code: string, status: number) => () =>
  new Response(JSON.stringify({ error: { code, message: "誤り" } }), {
    status,
  });

async function editBudgets(value: string) {
  const block = await screen.findByTestId("settings-block-budgets");
  fireEvent.click(within(block).getByRole("button", { name: "編集" }));
  fireEvent.change(screen.getByLabelText("サイクル 1 回の上限（USD）"), {
    target: { value },
  });
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
  });
}

beforeEach(() => {
  window.location.hash = "";
});
afterEach(() => vi.unstubAllGlobals());

it("リポジトリごとの役割（改修する／Issue を取り込むだけ）が出て、「読むだけ」は出ない", async () => {
  const root = await open(settings());
  const repos = await within(root).findByTestId("settings-repos");
  const rows = within(repos).getAllByRole("row");
  expect(rows.map((r) => r.textContent)).toEqual([
    "app改修する",
    "example-org/docsIssue を取り込むだけ",
  ]);
  expect(root.textContent).not.toContain("読むだけ");
});

it("費用の上限（サイクル・1 回の実行・大きさごとの枠）と、宣言に無い値の「既定」の印が出る", async () => {
  const root = await open(settings());
  const cost = await within(root).findByTestId("settings-cost");
  const cycleRow = within(cost).getByText("サイクル 1 回の上限").closest("tr");
  expect(cycleRow?.textContent).toContain("100 USD");
  expect(
    within(cycleRow as HTMLElement).queryByTestId("settings-default"),
  ).toBeNull();
  const runRow = within(cost).getByText("1 回の実行の上限").closest("tr");
  expect(runRow?.textContent).toContain("60 USD");
  expect(
    within(runRow as HTMLElement).getByTestId("settings-default"),
  ).toHaveTextContent("既定");
  const sizes = screen.getByTestId("settings-sizes");
  const m = within(sizes).getByText("M").closest("tr") as HTMLElement;
  expect(m.textContent).toContain("実装 50 USD");
  expect(within(m).getAllByTestId("settings-default")).toHaveLength(1);
});

it("自動でサイクルを始めるかが出る（宣言に無ければ既定の印つき）", async () => {
  await open(settings({ auto_cycle: { default: true, enabled: false } }));
  const line = await screen.findByTestId("settings-auto-cycle");
  expect(line.textContent).toContain("始めない");
  expect(within(line).getByTestId("settings-default")).toBeInTheDocument();
});

it("あなた待ちに並べる提案の数の上限が出る（宣言に無ければ既定の印つき）", async () => {
  await open(settings({ proposal_limit: { count: 5, default: true } }));
  const line = await screen.findByTestId("settings-proposal-limit");
  expect(line.textContent).toContain("同時に 5 件まで");
  expect(within(line).getByTestId("settings-default")).toBeInTheDocument();
});

it("編集できるのは費用の上限 2 つと自動サイクルだけで、ほかは対話の欄の案内。提案の作り方の節は出さない", async () => {
  const root = await open(settings());
  await within(root).findByTestId("settings-repos");
  expect(within(root).getAllByRole("button", { name: "編集" })).toHaveLength(2);
  expect(root.querySelector("input, select, textarea, form")).toBeNull();
  expect(screen.getByTestId("settings-guide")).toHaveTextContent(
    "ほかの設定は右の対話の欄で伝えてください。",
  );
  for (const gone of [
    "提案の作り方",
    "提案上限数",
    "受け入れの度合い",
    "使用量は上の帯",
  ]) {
    expect(root.textContent).not.toContain(gone);
  }
});

it("保存すると、変えた欄だけを読んだ版つきで送り、効く時点を編集中に示す", async () => {
  await open(settings(), saved());
  const block = await screen.findByTestId("settings-block-budgets");
  fireEvent.click(within(block).getByRole("button", { name: "編集" }));
  expect(screen.getByTestId("settings-block-budgets")).toHaveTextContent(
    "走っているサイクルは、前の値のまま終わります。",
  );
  fireEvent.click(screen.getByRole("button", { name: "キャンセル" }));
  await editBudgets("250");
  expect(posts().map((r) => JSON.parse(r.body ?? ""))).toEqual([
    { cycle_budget_usd: 250, expected_version: "v1" },
  ]);
  expect(screen.getByTestId("settings-notice")).toHaveTextContent(
    "保存しました。",
  );
});

it("コミットできなかった結果は、保存の後に知らせる", async () => {
  await open(settings(), saved("failed", "hook refused"));
  await editBudgets("250");
  expect(screen.getByTestId("settings-notice")).toHaveTextContent(
    "コミットできなかった: hook refused",
  );
});

it("自動サイクルを切り替えて保存できる", async () => {
  await open(settings(), saved());
  const block = await screen.findByTestId("settings-block-auto");
  fireEvent.click(within(block).getByRole("button", { name: "編集" }));
  fireEvent.change(
    screen.getByRole("combobox", { name: "自動でサイクルを始めるか" }),
    {
      target: { value: "off" },
    },
  );
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
  });
  expect(JSON.parse(posts()[0]?.body ?? "")).toEqual({
    auto_cycle: false,
    expected_version: "v1",
  });
});

it("数でない入力は送らずに知らせ、サーバの検査の失敗は文を出して編集のまま残る", async () => {
  await open(settings(), failed("validation_failed", 400));
  await editBudgets("abc");
  expect(posts()).toHaveLength(0);
  expect(screen.getByTestId("settings-error")).toHaveTextContent(
    "0 より大きい数",
  );
  fireEvent.change(screen.getByLabelText("サイクル 1 回の上限（USD）"), {
    target: { value: "0" },
  });
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
  });
  expect(screen.getByTestId("settings-error")).toHaveTextContent("誤り");
  expect(screen.getByRole("button", { name: "保存" })).toBeInTheDocument();
});

it("版の食い違いは読み直しを促し、保存は押せなくする", async () => {
  await open(settings(), failed("conflict", 409));
  await editBudgets("250");
  expect(screen.getByTestId("settings-error")).toHaveTextContent("読み直して");
  expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  await act(async () => {
    fireEvent.click(screen.getByRole("button", { name: "読み直す" }));
  });
  expect(screen.queryByTestId("settings-error")).toBeNull();
});

it("リポジトリが無いときは、無い旨の文を出す", async () => {
  const root = await open(settings({ repos: [] }));
  expect(
    await within(root).findByText("リポジトリは宣言されていません。"),
  ).toBeInTheDocument();
});

it("#1731: 設定を読めなかったときは、型の名前（ApiError）を付けずに誤りの色で知らせる", async () => {
  window.location.hash = "#/a/alpha/settings";
  fakes = installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/settings": failed("internal", 500),
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  const root = await screen.findByTestId("settings-screen");
  const alert = await within(root).findByRole("alert");
  expect(alert).toHaveTextContent("誤り");
  expect(alert).not.toHaveTextContent("ApiError");
  expect(alert).toHaveClass("error-text");
});

// #1761: 設定の「編集」は小さな「編集」の形。
it("設定の「編集」は小さな「編集」の形の印を持つ", async () => {
  const root = await open(settings());
  await within(root).findByTestId("settings-repos");
  for (const b of within(root).getAllByRole("button", { name: "編集" })) {
    expect(b).toHaveClass("small-button");
  }
});
