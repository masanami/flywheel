import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { type ApiClient, resetApi, setApi } from "../api/client.ts";
import type { Run, RunObservationGroup } from "../api/types.gen.ts";
import { ObservationGroupDetails } from "./ObservationGroupDetails.tsx";

afterEach(() => resetApi());

function run(over: Partial<Run>): Run {
  return {
    challenge_id: "C-1",
    cost_source: null,
    cost_usd: null,
    cycle_budget_usd: null,
    cycle_id: null,
    ended_at: null,
    error: null,
    flywheel_version: null,
    id: "R-1",
    judgment: null,
    kind: "contract",
    max_budget_usd: 1,
    observation_unchanged: true,
    rate_limited: false,
    result: "succeeded",
    session_id: null,
    started_at: "2026-12-17T01:00:00.000Z",
    task_id: null,
    ...over,
  } as Run;
}

const group: RunObservationGroup = {
  contract_run_id: 7,
  count: 121,
  first_at: "2026-12-17T01:00:00.000Z",
  first_run_id: "R-1",
  last_at: "2026-12-17T04:00:00.000Z",
  last_observation_run_id: "R-9",
  last_run_id: "R-9",
  task_id: null,
};

// AC-7b0e1bff: 束を開くと、束の行ごとに 1 行が出る。件数 1 は今どおり時刻だけ、2 以上は最初〜最後の時刻と件数が付く。
it("束を開くと、件数 2 以上の行に最初〜最後の時刻と件数が出る", async () => {
  const observedRuns = vi.fn(async () => ({
    runs: [
      run({
        id: "R-9",
        started_at: "2026-12-17T03:59:00.000Z",
        observation_count: 1,
        observation_last_started_at: "2026-12-17T03:59:00.000Z",
      }),
      run({
        id: "R-1",
        observation_count: 120,
        observation_last_started_at: "2026-12-17T03:00:00.000Z",
      }),
    ],
  }));
  setApi({ observedRuns } as unknown as ApiClient);
  render(
    <ObservationGroupDetails agentName="a" challengeId="C-1" group={group} />,
  );
  fireEvent.click(screen.getByText("中身を見る"));
  await waitFor(() =>
    expect(screen.getAllByTestId("observation-group-item")).toHaveLength(2),
  );
  const [first, second] = screen.getAllByTestId("observation-group-item");
  // 古い順: R-1（120 件。範囲つき）→ R-9（1 件。範囲なし）
  expect(first?.textContent).toContain("120 件");
  expect(first?.textContent).toContain("〜");
  expect(first?.querySelectorAll("time")).toHaveLength(2);
  expect(
    [...(first?.querySelectorAll("time") ?? [])].map((t) =>
      t.getAttribute("datetime"),
    ),
  ).toEqual(["2026-12-17T01:00:00.000Z", "2026-12-17T03:00:00.000Z"]);
  expect(second?.textContent).not.toContain("件");
  expect(second?.textContent).not.toContain("〜");
  expect(second?.querySelectorAll("time")).toHaveLength(1);
  expect(second?.querySelector("time")?.getAttribute("datetime")).toBe(
    "2026-12-17T03:59:00.000Z",
  );
});
