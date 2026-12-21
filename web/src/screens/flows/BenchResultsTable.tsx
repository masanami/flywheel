import { useEffect, useState } from "react";
import { api } from "../../api/client.ts";
import type {
  BenchmarkCaseRow,
  BenchmarkMean,
  BenchmarkRow,
  BenchmarkTable,
} from "../../api/types.gen.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { hrefOf } from "../../shell/route.ts";
import { formatSeconds } from "../../task/TaskDetail.tsx";
import { formatUsd } from "../../usd.ts";
import {
  CASES_BUTTON_CLOSE,
  CASES_BUTTON_OPEN,
  CASES_LOADING_TEXT,
  CASES_NONE_TEXT,
  CONDITION_LABELS,
  NO_RESULT_TEXT,
  PER_PASSED_NOTE,
  RANGE_LABEL,
  RANGE_NOTE,
  RESULT_HEADS,
  RESULT_WORDS,
  UNFINISHED_TEXT,
  missingText,
  tableHeading,
} from "./benchWords.ts";
import { sourceText } from "./metricsTable.tsx";
import { NO_VALUE_TEXT } from "./words.ts";

// ベンチマークの成績の表（版ごとに 1 つ）。「ベンチマーク」のタブと、詳細の小さなタブ「ベンチマーク」が使い回す。
// 幅・平均・通過 1 試行あたりは core の値をそのまま出し、画面で計算しない。

// 内部の名前 → 表示名。いまの一覧に無いフローは入れない（内部の名前を出し、リンクにしない）。
export type KnownFlows = ReadonlyMap<string, { display_name: string }>;

// フローの詳細の小さなタブ「ベンチマーク」への行き先。
export const flowBenchHref = (agentName: string, flow: string): string =>
  hrefOf({
    kind: "agent",
    name: agentName,
    screen: "flows",
    flow,
    query: { sub: "bench" },
  });

const num = (n: number): string => String(Number(n.toFixed(2)));
const usd = (n: number): string => formatUsd(n);

function Range({
  low,
  high,
  show,
}: {
  low: number;
  high: number;
  show: (n: number) => string;
}) {
  return (
    <span className="bench-range" data-testid="bench-range">
      {" "}
      （{RANGE_LABEL} {show(low)}〜{show(high)}）
    </span>
  );
}

// 平均の値。記録の無い試行があって平均が無いときは「—」と、記録の無い試行の数。幅は試行が 2 以上のときだけ。
function MeanCell({
  mean,
  show,
  trials,
}: {
  mean: BenchmarkMean;
  show: (n: number) => string;
  trials: number;
}) {
  return (
    <>
      {mean.mean === null ? NO_VALUE_TEXT : show(mean.mean)}
      {mean.missing_trials > 0 ? (
        <span data-testid="bench-missing">
          {missingText(mean.missing_trials)}
        </span>
      ) : null}
      {trials >= 2 && mean.range !== null ? (
        <Range low={mean.range.low} high={mean.range.high} show={show} />
      ) : null}
    </>
  );
}

const conditionText = (m: Record<string, string[]>): string => {
  const parts = Object.entries(m).map(([k, v]) => `${k}: ${v.join("・")}`);
  return parts.length === 0 ? NO_VALUE_TEXT : parts.join(" / ");
};

function CasesPanel({
  agentName,
  runId,
  onlyFlow,
}: { agentName: string; runId: string; onlyFlow?: string }) {
  const [state, setState] = useState<
    | { s: "loading" }
    | { s: "error"; error: unknown }
    | { s: "ready"; cases: BenchmarkCaseRow[] }
  >({ s: "loading" });
  useEffect(() => {
    let cancelled = false;
    const ctrl = new AbortController();
    api
      .benchmarkResults(
        agentName,
        onlyFlow === undefined
          ? { run: runId }
          : { run: runId, flow: onlyFlow },
        ctrl.signal,
      )
      .then(
        (r) => {
          if (!cancelled) setState({ s: "ready", cases: r.cases });
        },
        (error) => {
          if (!cancelled) setState({ s: "error", error });
        },
      );
    return () => {
      cancelled = true;
      ctrl.abort();
    };
  }, [agentName, runId, onlyFlow]);
  if (state.s === "loading") return <p>{CASES_LOADING_TEXT}</p>;
  if (state.s === "error")
    return <ErrorText error={state.error} testId="bench-cases-error" />;
  if (state.cases.length === 0) return <p>{CASES_NONE_TEXT}</p>;
  return (
    <ul className="bench-cases" data-testid="bench-cases" data-run={runId}>
      {state.cases.map((c) => (
        <li
          key={`${c.case_id}#${c.repeat}`}
          data-testid="bench-case"
          data-case={c.case_id}
          data-repeat={c.repeat}
        >
          <b>
            {c.case_id}・{c.repeat} 回目
          </b>
          <ul>
            {c.trials.map((t) => (
              <li
                key={t.flow}
                data-testid="bench-trial"
                data-flow={t.flow}
                data-result={t.result ?? ""}
              >
                {t.flow}:{" "}
                {t.result === null
                  ? NO_RESULT_TEXT
                  : (RESULT_WORDS[t.result] ?? t.result)}
                {t.reason === null ? "" : `（${t.reason}）`}・
                {t.cost_usd === null ? NO_VALUE_TEXT : usd(t.cost_usd)}・
                {t.duration_seconds === null
                  ? NO_VALUE_TEXT
                  : formatSeconds(t.duration_seconds)}
                ・手戻り{" "}
                {t.limit_rework_count === null
                  ? NO_VALUE_TEXT
                  : num(t.limit_rework_count)}
              </li>
            ))}
          </ul>
        </li>
      ))}
    </ul>
  );
}

function ResultRow({
  agentName,
  row,
  known,
  showFlow,
  onlyFlow,
  colSpan,
}: {
  agentName: string;
  row: BenchmarkRow;
  known: KnownFlows;
  showFlow: boolean;
  onlyFlow?: string;
  colSpan: number;
}) {
  const [open, setOpen] = useState(false);
  const f = known.get(row.flow);
  return (
    <>
      <tr
        data-testid="bench-row"
        data-run={row.benchmark_run_id}
        data-flow={row.flow}
      >
        {showFlow ? (
          <td data-testid="bench-flow">
            {f ? (
              <a href={flowBenchHref(agentName, row.flow)}>{f.display_name}</a>
            ) : (
              row.flow
            )}
          </td>
        ) : null}
        <td data-testid="bench-date">
          {row.run_date}
          {row.run_finished ? "" : UNFINISHED_TEXT}
        </td>
        <td data-testid="bench-passed">
          {row.passed} / {row.trials}
          {row.trials >= 2 && row.passed_range !== null ? (
            <Range
              low={row.passed_range.low}
              high={row.passed_range.high}
              show={String}
            />
          ) : null}
        </td>
        <td data-testid="bench-cost">
          <MeanCell mean={row.cost_usd} show={usd} trials={row.trials} />
        </td>
        <td data-testid="bench-duration">
          <MeanCell
            mean={row.duration_seconds}
            show={formatSeconds}
            trials={row.trials}
          />
        </td>
        <td data-testid="bench-rework">
          <MeanCell
            mean={row.limit_rework_count}
            show={num}
            trials={row.trials}
          />
        </td>
        <td data-testid="bench-duration-per-passed">
          {row.duration_seconds_per_passed === null
            ? NO_VALUE_TEXT
            : formatSeconds(row.duration_seconds_per_passed)}
        </td>
        <td data-testid="bench-cost-per-passed">
          {row.cost_usd_per_passed === null
            ? NO_VALUE_TEXT
            : usd(row.cost_usd_per_passed)}
        </td>
        <td data-testid="bench-condition">
          <div data-testid="bench-model">
            {CONDITION_LABELS.model}: {conditionText(row.models)}
          </div>
          <div data-testid="bench-effort">
            {CONDITION_LABELS.effort}: {conditionText(row.efforts)}
          </div>
          <div data-testid="bench-source">
            {CONDITION_LABELS.source}: {sourceText([row.definition_source])}
          </div>
          <div data-testid="bench-hash">
            {CONDITION_LABELS.hash}: {row.definition_sha256.slice(0, 12)}
          </div>
        </td>
        <td>
          <button
            type="button"
            aria-expanded={open}
            data-testid="bench-cases-toggle"
            onClick={() => setOpen((v) => !v)}
          >
            {open ? CASES_BUTTON_CLOSE : CASES_BUTTON_OPEN}
          </button>
        </td>
      </tr>
      {open ? (
        <tr data-testid="bench-cases-row">
          <td colSpan={colSpan}>
            <CasesPanel
              agentName={agentName}
              runId={row.benchmark_run_id}
              onlyFlow={onlyFlow}
            />
          </td>
        </tr>
      ) : null}
    </>
  );
}

// 版ごとの表と、表の下の注記。tables は core が返した並びのまま出す。
export function BenchResultsTables({
  agentName,
  tables,
  note,
  known,
  showFlow = true,
  onlyFlow,
}: {
  agentName: string;
  tables: BenchmarkTable[];
  note: string;
  known: KnownFlows;
  showFlow?: boolean;
  // 詳細の小さなタブ: 題材ごとの試行も、このフローだけに絞って読む。
  onlyFlow?: string;
}) {
  const heads = [
    ...(showFlow ? [RESULT_HEADS.flow] : []),
    RESULT_HEADS.date,
    RESULT_HEADS.passed,
    RESULT_HEADS.cost,
    RESULT_HEADS.duration,
    RESULT_HEADS.rework,
    RESULT_HEADS.durationPerPassed,
    RESULT_HEADS.costPerPassed,
    RESULT_HEADS.condition,
    RESULT_HEADS.cases,
  ];
  return (
    <div data-testid="bench-tables">
      {tables.map((t) => (
        <section
          key={`${t.set_name}/${t.set_version}`}
          data-testid="bench-table"
          data-set={t.set_name}
          data-version={t.set_version}
        >
          <h4 data-testid="bench-table-heading">
            {tableHeading(t.set_name, t.set_version)}
          </h4>
          <table className="flow-table bench-table">
            <thead>
              <tr>
                {heads.map((h) => (
                  <th key={h}>{h}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {t.rows.map((r) => (
                <ResultRow
                  key={`${r.benchmark_run_id}/${r.flow}`}
                  agentName={agentName}
                  row={r}
                  known={known}
                  showFlow={showFlow}
                  onlyFlow={onlyFlow}
                  colSpan={heads.length}
                />
              ))}
            </tbody>
          </table>
        </section>
      ))}
      <div className="screen-note" data-testid="bench-notes">
        <p data-testid="bench-note-cost">{note}</p>
        <p data-testid="bench-note-range">{RANGE_NOTE}</p>
        <p data-testid="bench-note-per-passed">{PER_PASSED_NOTE}</p>
      </div>
    </div>
  );
}
