import { api } from "../../api/client.ts";
import type { CycleScreen as CycleScreenData } from "../../api/types.gen.ts";
import { CycleScopePanel } from "../../cycle/CycleScopePanel.tsx";
import { CycleSharedBudgetLine, CycleSides } from "../../cycle/CycleSides.tsx";
import { LOADING_TEXT } from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { IngestSection } from "../../parts/IngestSection.tsx";
import { useIngestable } from "../../parts/useIngestable.ts";
import { CycleWorkPart } from "../../shell/CycleWorkPart.tsx";
import { useScreenData } from "../../shell/useScreenData.ts";
import {
  ALL_LINK_LABEL,
  CYCLE_HEADING,
  CYCLE_UNREADABLE_TEXT,
  LINKS_HEADING,
  MORE_LEAD,
  MORE_TITLE,
} from "./words.ts";

// 「その他・手動の操作」: 日常では使わない操作（サイクルの状態と手動の取り込み）・「すべて」への行き先。
// 値の判定は core が持ち、ここは API の値を写す。
export function MoreScreen({
  live,
  agentName,
}: {
  live: LiveState;
  agentName: string;
}) {
  const data = live.data[agentName];
  const { result, reload } = useScreenData<CycleScreenData>(
    live,
    agentName,
    () => api.cycle(agentName),
  );
  const {
    result: ing,
    reload: reloadIngest,
    refresh: refreshIngest,
  } = useIngestable(agentName);
  const cycle = result.state === "ready" ? result.data : data?.cycle;
  const sides = cycle?.sides ?? [];
  const workspacePath = live.workspaces.find((w) => w.name === agentName)?.path;

  const titles = new Map<string, string>();
  for (const c of data?.challenges?.challenges ?? []) titles.set(c.id, c.title);
  const titleOf = (id: string) => titles.get(id) ?? id;

  return (
    <section
      className="more-screen"
      aria-labelledby="screen-title"
      data-testid="more-screen"
    >
      <h2 id="screen-title">{MORE_TITLE}</h2>
      <p className="screen-lead" data-testid="more-lead">
        {MORE_LEAD}
      </p>

      <section aria-labelledby="more-cycle-title" className="more-sec">
        <h3 id="more-cycle-title">{CYCLE_HEADING}</h3>
        {cycle ? (
          <>
            <CycleSides
              workspace={agentName}
              sides={sides}
              onStopped={reload}
              labelledBy="more-cycle-title"
            />
            {cycle.shared_budget ? (
              <CycleSharedBudgetLine
                budget={cycle.shared_budget}
                anyRunning={sides.some((s) => s.state === "running")}
              />
            ) : null}
          </>
        ) : (
          <p>{data ? CYCLE_UNREADABLE_TEXT : LOADING_TEXT}</p>
        )}
        <CycleScopePanel
          workspace={agentName}
          scope={cycle?.scope}
          challenges={data?.challenges?.challenges}
          running={cycle?.state === "running"}
          onSaved={reload}
        />
        <CycleWorkPart
          workspace={agentName}
          workspacePath={workspacePath}
          work={data?.status?.cycle_work}
          cycleState={cycle?.state ?? ""}
        />
      </section>

      <IngestSection
        agentName={agentName}
        ing={ing}
        reload={reloadIngest}
        refresh={refreshIngest}
        titleOf={titleOf}
      />

      <nav aria-labelledby="more-links-title" className="more-sec">
        <h3 id="more-links-title">{LINKS_HEADING}</h3>
        <ul className="more-links">
          <li>
            <a href="#/all">{ALL_LINK_LABEL}</a>
          </li>
        </ul>
      </nav>
    </section>
  );
}
