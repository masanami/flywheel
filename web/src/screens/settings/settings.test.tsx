import { act, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../../App.tsx";
import type { SettingsResponse } from "../../api/types.gen.ts";
import {
  FakeEventSource,
  fixtures,
  installFakes,
} from "../../testing/fakes.ts";

// 設定の画面（表示だけ）。値は架空のもの。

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
  ...p,
});

async function open(body: SettingsResponse) {
  window.location.hash = "#/a/alpha/settings";
  installFakes({
    ...fixtures(),
    "/api/v1/workspaces/alpha/settings": body,
  });
  render(<App />);
  await act(async () => {
    FakeEventSource.latest.open();
  });
  return screen.findByTestId("settings-screen");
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

it("編集のボタン・フォームは無く、対話の欄で伝える案内がある。提案の作り方の節は出さない", async () => {
  const root = await open(settings());
  await within(root).findByTestId("settings-repos");
  expect(within(root).queryByRole("button")).toBeNull();
  expect(root.querySelector("input, select, textarea, form")).toBeNull();
  expect(screen.getByTestId("settings-guide")).toHaveTextContent(
    "当面は右の対話の欄で伝えてください。",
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

it("リポジトリが無いときは、無い旨の文を出す", async () => {
  const root = await open(settings({ repos: [] }));
  expect(
    await within(root).findByText("リポジトリは宣言されていません。"),
  ).toBeInTheDocument();
});
