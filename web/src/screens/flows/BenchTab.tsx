import { useEffect, useState } from "react";
import { api } from "../../api/client.ts";
import type {
  BenchmarkRunStatus,
  BenchmarkStatusResponse,
  FlowListResponse,
} from "../../api/types.gen.ts";
import { POLL_MS } from "../../live/useLive.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import type { ScreenData } from "../../shell/useScreenData.ts";
import { useTargetLoad } from "../../shell/useScreenData.ts";
import { formatSeconds } from "../../task/TaskDetail.tsx";
import { formatUsd } from "../../usd.ts";
import { BenchResultsTables, type KnownFlows } from "./BenchResultsTable.tsx";
import {
  BENCH_LEAD_1,
  BENCH_LEAD_2,
  BENCH_SECTION_PROGRESS,
  BENCH_SECTION_RESULTS,
  BENCH_SECTION_RUN,
  PROGRESS_NONE_TEXT,
  RESULTS_NONE_TEXT,
  SET_CHOICE_LABEL,
  SET_NAMES,
  SHOWN_STATES,
  STATE_LABELS,
  STOP_REASON_LABELS,
  WAIT_REASON_LABELS,
  flowProgressText,
  progressHeading,
  setLabel,
  setSizeText,
} from "./benchWords.ts";

// 「ベンチマーク」のタブ（見るだけ）。頭の文と、「実行する」「進み具合」「成績」の 3 つの節。
export function BenchTab({
  agentName,
  flows,
}: {
  agentName: string;
  flows: ScreenData<FlowListResponse>;
}) {
  const known: KnownFlows = new Map(
    flows.state === "ready" ? flows.data.flows.map((f) => [f.name, f]) : [],
  );
  return (
    <div data-testid="flow-bench">
      <p data-testid="bench-lead-1">{BENCH_LEAD_1}</p>
      <p data-testid="bench-lead-2">{BENCH_LEAD_2}</p>
      <RunSection agentName={agentName} />
      <ProgressSection agentName={agentName} known={known} />
      <ResultsSection agentName={agentName} known={known} />
    </div>
  );
}

function SetChoice({
  group,
  value,
  onChange,
  sizes,
}: {
  group: string;
  value: string;
  onChange: (v: string) => void;
  sizes: Map<string, string>;
}) {
  return (
    <div
      role="radiogroup"
      aria-label={SET_CHOICE_LABEL}
      data-testid={`${group}-sets`}
    >
      {SET_NAMES.map((n) => (
        <label key={n} data-testid={`${group}-set`} data-set={n}>
          <input
            type="radio"
            name={group}
            checked={value === n}
            onChange={() => onChange(n)}
          />{" "}
          {setLabel(n)}
          {sizes.has(n) ? (
            <span data-testid={`${group}-set-size`}> {sizes.get(n)}</span>
          ) : null}
        </label>
      ))}
    </div>
  );
}

function RunSection({ agentName }: { agentName: string }) {
  const [set, setSet] = useState("default");
  const sets = useTargetLoad(
    agentName,
    "",
    (signal) => api.benchmarkSets(agentName, signal),
    true,
  );
  const sizes = new Map(
    sets.state === "ready"
      ? sets.data.sets.map((s) => [s.name, setSizeText(s.cases, s.repeats)])
      : [],
  );
  return (
    <section data-testid="bench-run">
      <h3>{BENCH_SECTION_RUN}</h3>
      {sets.state === "error" ? (
        <ErrorText error={sets.error} testId="bench-sets-error" />
      ) : null}
      <SetChoice
        group="bench-run"
        value={set}
        onChange={setSet}
        sizes={sizes}
      />
    </section>
  );
}

function ProgressSection({
  agentName,
  known,
}: {
  agentName: string;
  known: KnownFlows;
}) {
  // タブを開いている間、読み直す。間隔は、既存の画面の読み直し（live の POLL_MS）と同じ。
  // 読み直しで前の要求を取り消さない（応答が間隔より遅くても反映する）。前の要求が戻るまでは次を始めない。
  const [result, setResult] = useState<ScreenData<BenchmarkStatusResponse>>({
    state: "loading",
  });
  useEffect(() => {
    let cancelled = false;
    let inFlight = false;
    const ctrl = new AbortController();
    const load = () => {
      if (inFlight) return;
      inFlight = true;
      api.benchmarkRuns(agentName, ctrl.signal).then(
        (data) => {
          inFlight = false;
          if (!cancelled) setResult({ state: "ready", data });
        },
        (error) => {
          inFlight = false;
          if (!cancelled) setResult({ state: "error", error });
        },
      );
    };
    load();
    const t = setInterval(load, POLL_MS);
    return () => {
      cancelled = true;
      ctrl.abort();
      clearInterval(t);
    };
  }, [agentName]);
  return (
    <section data-testid="bench-progress">
      <h3>{BENCH_SECTION_PROGRESS}</h3>
      {result.state === "loading" ? (
        <Loading />
      ) : result.state === "error" ? (
        <ErrorText error={result.error} testId="bench-progress-error" />
      ) : (
        <ProgressRuns
          runs={result.data.runs.filter((r) => SHOWN_STATES.includes(r.state))}
          known={known}
        />
      )}
    </section>
  );
}

const flowName = (known: KnownFlows, flow: string): string =>
  known.get(flow)?.display_name ?? flow;

function ProgressRuns({
  runs,
  known,
}: {
  runs: BenchmarkRunStatus[];
  known: KnownFlows;
}) {
  if (runs.length === 0)
    return <p data-testid="bench-progress-none">{PROGRESS_NONE_TEXT}</p>;
  return (
    <ul className="bench-runs">
      {runs.map((r) => (
        <li
          key={r.id}
          data-testid="bench-run-item"
          data-run={r.id}
          data-state={r.state}
        >
          <b data-testid="bench-run-title">{progressHeading(r.id, r.set)}</b>{" "}
          <span data-testid="bench-run-state">
            {STATE_LABELS[r.state] ?? r.state}
          </span>
          {r.stop_reason === null ? null : (
            <span data-testid="bench-run-stop-reason">
              （{STOP_REASON_LABELS[r.stop_reason] ?? r.stop_reason}）
            </span>
          )}
          {r.wait_reason === null ? null : (
            <span data-testid="bench-run-wait-reason">
              （{WAIT_REASON_LABELS[r.wait_reason] ?? r.wait_reason}）
            </span>
          )}
          <div data-testid="bench-run-cost">
            費用 {formatUsd(r.spent_usd).replace(" USD", "")} /{" "}
            {formatUsd(r.budget_usd)}
          </div>
          {r.current === null ? null : (
            <div data-testid="bench-run-current">
              {r.current.case}・{flowName(known, r.current.flow)}・
              {r.current.repeat} 回目・経過{" "}
              {formatSeconds(r.current.elapsed_seconds)}
            </div>
          )}
          <ul>
            {r.flows.map((f) => (
              <li
                key={f.flow}
                data-testid="bench-run-flow"
                data-flow={f.flow}
                data-finished={f.finished}
                data-total={f.total}
              >
                {flowName(known, f.flow)}:{" "}
                <span data-testid="bench-run-flow-count">
                  {flowProgressText(f.finished, f.total)}
                </span>{" "}
                <progress
                  max={f.total}
                  value={f.finished}
                  data-testid="bench-run-flow-bar"
                />
              </li>
            ))}
          </ul>
        </li>
      ))}
    </ul>
  );
}

function ResultsSection({
  agentName,
  known,
}: {
  agentName: string;
  known: KnownFlows;
}) {
  const [set, setSet] = useState("default");
  const result = useTargetLoad(
    `${agentName}/${set}`,
    "",
    (signal) => api.benchmarkResults(agentName, { set }, signal),
    true,
  );
  return (
    <section data-testid="bench-results">
      <h3>{BENCH_SECTION_RESULTS}</h3>
      <SetChoice
        group="bench-results"
        value={set}
        onChange={setSet}
        sizes={new Map()}
      />
      {result.state === "loading" ? (
        <Loading />
      ) : result.state === "error" ? (
        <ErrorText error={result.error} testId="bench-results-error" />
      ) : result.data.tables.length === 0 ? (
        <p data-testid="bench-results-none">{RESULTS_NONE_TEXT}</p>
      ) : (
        <BenchResultsTables
          agentName={agentName}
          tables={result.data.tables}
          note={result.data.note}
          known={known}
        />
      )}
    </section>
  );
}
