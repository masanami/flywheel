import { api } from "../../api/client.ts";
import type { FlowStep, FlowVersion } from "../../api/types.gen.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { useTargetLoad } from "../../shell/useScreenData.ts";
import { formatSeconds } from "../../task/TaskDetail.tsx";
import { formatUsd } from "../../usd.ts";
import { MetricsVersionsTable } from "./metricsTable.tsx";
import {
  NO_VALUE_TEXT,
  STATS_NONE_FLOW_TEXT,
  STATS_VERSION_UNKNOWN_HEAD,
  STEP_TABLE_HEADS,
} from "./words.ts";

// 詳細の小さなタブ「実績」。実績の API をこのフローの内部の名前だけで、タブの中身が描かれるたびに 1 回読む（仕様 flow-metrics.md の 4-3）。
// ストアの変化の通し番号では読み直さない。絞り込みの操作は置かない。
export function StatsTab({
  agentName,
  flow,
}: {
  agentName: string;
  flow: string;
}) {
  const result = useTargetLoad(
    `${agentName}/${flow}`,
    "",
    (signal) => api.flowMetrics(agentName, { flow: [flow] }, signal),
    true,
  );
  if (result.state === "loading") return <Loading />;
  if (result.state === "error")
    return <ErrorText error={result.error} testId="flow-stats-error" />;
  const { versions, definitions } = result.data;
  if (versions.length === 0)
    return <p data-testid="flow-stats-empty">{STATS_NONE_FLOW_TEXT}</p>;
  return (
    <div data-testid="flow-stats">
      <MetricsVersionsTable
        testId="flow-stats-table"
        versions={versions}
        definitions={definitions}
      />
      {versions.map((v, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: 同じ版が重なっても順序のまま出す
        <section key={i} data-testid="flow-stats-version">
          <h4 data-testid="flow-stats-version-head">{versionHead(v)}</h4>
          <StepsTable steps={v.steps} />
        </section>
      ))}
    </div>
  );
}

function versionHead(v: FlowVersion): string {
  const who =
    v.hash_kind === "unknown" || v.content_sha256 === null
      ? STATS_VERSION_UNKNOWN_HEAD
      : v.content_sha256.slice(0, 12);
  return `バージョン ${who}（最初に見た日 ${v.first_seen_at}）`;
}

const joined = (a: string[]): string =>
  a.length === 0 ? NO_VALUE_TEXT : a.join("・");

export function outcomesText(o: Record<string, number>): string {
  const keys = Object.keys(o).sort();
  return keys.length === 0
    ? NO_VALUE_TEXT
    : keys.map((k) => `${k} ${o[k]}`).join("・");
}

function StepsTable({ steps }: { steps: FlowStep[] }) {
  return (
    <table className="flow-table" data-testid="flow-stats-steps">
      <thead>
        <tr>
          {STEP_TABLE_HEADS.map((h) => (
            <th key={h}>{h}</th>
          ))}
        </tr>
      </thead>
      <tbody>
        {steps.map((s) => (
          <tr key={s.name} data-testid="flow-stats-step-row">
            <td>{s.name}</td>
            <td>{s.runs}</td>
            <td>{outcomesText(s.outcomes)}</td>
            <td>{formatSeconds(s.duration_total)}</td>
            <td>
              {s.duration_median === null
                ? NO_VALUE_TEXT
                : formatSeconds(s.duration_median)}
            </td>
            <td>{formatUsd(s.cost_total, { dollar: true })}</td>
            <td>{joined(s.models_used)}</td>
            <td>{joined(s.effort)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
