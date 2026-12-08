import { useState } from "react";
import { api } from "../api/client.ts";
import type { Run, RunObservationGroup } from "../api/types.gen.ts";
import { NO_COST_LABEL } from "../labels.ts";
import { ErrorText } from "../parts/ErrorText.tsx";
import { Loading } from "../parts/Loading.tsx";
import { errorMessage } from "../parts/errorMessage.ts";
import { usd } from "../usd.ts";
import { shortTime } from "../when.ts";

type Load =
  | { state: "idle" }
  | { state: "loading" }
  | { state: "error"; message: string }
  | { state: "ok"; runs: Run[] };

// 束ねた状態確認の 1 件（時刻・状態・費用）。束ねた確認は状態が変わっていないので、状態は「変化なし」と書く。
function costOf(r: Run): string {
  if (r.cost_usd === null) return NO_COST_LABEL;
  return `${usd(r.cost_usd)} USD${r.cost_source === "estimated" ? "（概算）" : r.cost_source === "unknown" ? "（実費未確定）" : ""}`;
}

// 束を開いて、束ねた確認の一覧（時刻・状態・費用）を見る。開いたときに 1 回だけ API で読む。
export function ObservationGroupDetails({
  agentName,
  challengeId,
  group,
}: {
  agentName: string;
  challengeId: string;
  group: RunObservationGroup;
}) {
  const [load, setLoad] = useState<Load>({ state: "idle" });
  const onToggle = (e: React.SyntheticEvent<HTMLDetailsElement>) => {
    if (!e.currentTarget.open || load.state !== "idle") return;
    setLoad({ state: "loading" });
    api.observedRuns(agentName, challengeId, group).then(
      (r) => setLoad({ state: "ok", runs: r.runs }),
      (err) =>
        setLoad({
          state: "error",
          message: errorMessage(err),
        }),
    );
  };
  return (
    <details
      className="observation-group-details"
      data-testid="observation-group-details"
      onToggle={onToggle}
    >
      <summary>中身を見る</summary>
      {load.state === "loading" ? <Loading /> : null}
      {load.state === "error" ? <ErrorText error={load.message} /> : null}
      {load.state === "ok" ? (
        <ol data-testid="observation-group-items">
          {[...load.runs]
            .sort((a, b) => a.started_at.localeCompare(b.started_at))
            .map((r) => (
              <li key={r.id} data-testid="observation-group-item">
                <time dateTime={r.started_at}>{shortTime(r.started_at)}</time>
                {" ・ 状態 変化なし ・ 費用 "}
                {costOf(r)}
              </li>
            ))}
        </ol>
      ) : null}
    </details>
  );
}
