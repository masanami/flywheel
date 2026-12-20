import { useEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import type { Run, RunObservationGroup } from "../api/types.gen.ts";
import { NO_COST_LABEL } from "../labels.ts";
import { ErrorText } from "../parts/ErrorText.tsx";
import { Loading } from "../parts/Loading.tsx";
import { When } from "../parts/When.tsx";
import { errorMessage } from "../parts/errorMessage.ts";
import { costNote, formatUsd } from "../usd.ts";

type Load =
  | { state: "idle" }
  | { state: "loading" }
  | { state: "error"; message: string }
  | { state: "ok"; runs: Run[] };

// 束の行 1 つが表す確認の件数（既存の行・件数を持たない行は 1）。
function countOf(r: Run): number {
  return r.observation_count ?? 1;
}

// 束ねた状態確認の 1 件（時刻・状態・費用）。束ねた確認は状態が変わっていないので、状態は「変化なし」と書く。
function costOf(r: Run): string {
  if (r.cost_usd === null) return NO_COST_LABEL;
  return formatUsd(r.cost_usd, { note: costNote(r.cost_source) });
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
  const ctrl = useRef<AbortController | null>(null);
  // 部品が外れたら、走っている要求を中止する。
  useEffect(() => () => ctrl.current?.abort(), []);
  const onToggle = (e: React.SyntheticEvent<HTMLDetailsElement>) => {
    if (!e.currentTarget.open || load.state !== "idle") return;
    setLoad({ state: "loading" });
    const c = new AbortController();
    ctrl.current = c;
    api.observedRuns(agentName, challengeId, group, c.signal).then(
      (r) => setLoad({ state: "ok", runs: r.runs }),
      (err) =>
        !c.signal.aborted &&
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
                <When at={r.started_at} />
                {countOf(r) >= 2 ? (
                  <>
                    {"〜"}
                    <When at={r.observation_last_started_at ?? r.started_at} />
                    {` ・ ${countOf(r)} 件`}
                  </>
                ) : null}
                {" ・ 状態 変化なし ・ 費用 "}
                {costOf(r)}
              </li>
            ))}
        </ol>
      ) : null}
    </details>
  );
}
