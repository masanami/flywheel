import { api } from "../../api/client.ts";
import type { FlowListResponse } from "../../api/types.gen.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import type { ScreenData } from "../../shell/useScreenData.ts";
import { useTargetLoad } from "../../shell/useScreenData.ts";
import { MetricsVersionsTable } from "./metricsTable.tsx";
import { flowHref } from "./parts.tsx";
import { METRICS_NONE_TEXT, METRICS_NO_CURRENT_FLOW_TEXT } from "./words.ts";

// 上のタブの「実績」（内部の値は compare）。実績の API を問い合わせなし（全期間・絞り込みなし）で、タブの中身が描かれるたびに 1 回読む。
// ストアの変化の通し番号では読み直さない。絞り込みの操作は置かない。
export function CompareTab({
  agentName,
  flows,
}: {
  agentName: string;
  flows: ScreenData<FlowListResponse>;
}) {
  const result = useTargetLoad(
    agentName,
    "",
    (signal) => api.flowMetrics(agentName, undefined, signal),
    true,
  );
  if (result.state === "loading") return <Loading />;
  if (result.state === "error")
    return <ErrorText error={result.error} testId="flow-compare-error" />;
  const { versions, definitions } = result.data;
  if (versions.length === 0)
    return <p data-testid="flow-compare-empty">{METRICS_NONE_TEXT}</p>;
  // 一覧は画面がすでに読んでいるものを使う。表に出すのは、一覧に同じ内部の名前があるフローの版だけ（名前だけで照らす）。
  if (flows.state === "error")
    return <ErrorText error={flows.error} testId="flow-compare-flows-error" />;
  if (flows.state === "loading") return <Loading />;
  const known = new Map(flows.data.flows.map((f) => [f.name, f]));
  const shown = versions.filter((v) => known.has(v.flow));
  if (shown.length === 0)
    return (
      <p data-testid="flow-compare-empty">{METRICS_NO_CURRENT_FLOW_TEXT}</p>
    );
  return (
    <div data-testid="flow-compare">
      <MetricsVersionsTable
        testId="flow-compare-table"
        versions={shown}
        definitions={definitions}
        flowCell={(v) => {
          const f = known.get(v.flow);
          return f ? (
            <a href={flowHref(agentName, f.name)}>{f.display_name}</a>
          ) : (
            v.flow
          );
        }}
      />
    </div>
  );
}
