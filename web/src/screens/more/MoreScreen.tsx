import { api } from "../../api/client.ts";
import type { CycleScreen as CycleScreenData } from "../../api/types.gen.ts";
import { CycleScopePanel } from "../../cycle/CycleScopePanel.tsx";
import { CycleStateBadge } from "../../cycle/CycleStateBadge.tsx";
import {
  CycleStopButton,
  STOP_REQUESTED_TEXT,
} from "../../cycle/CycleStopButton.tsx";
import { cycleEndReasonText } from "../../cycle/cycleText.ts";
import { FollowupsSection } from "../../followups/FollowupsScreen.tsx";
import { LOADING_TEXT } from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { IngestSection } from "../../parts/IngestSection.tsx";
import { useIngestable } from "../../parts/useIngestable.ts";
import { CycleWorkPart } from "../../shell/CycleWorkPart.tsx";
import { type Query, type Route, hrefOf } from "../../shell/route.ts";
import { useScreenData } from "../../shell/useScreenData.ts";
import { usd } from "../../usd.ts";
import {
  ALL_LINK_LABEL,
  CYCLE_END_REASON_LABEL,
  CYCLE_HEADING,
  CYCLE_SPENT_LABEL,
  CYCLE_STATE_LABEL,
  CYCLE_UNREADABLE_TEXT,
  LINKS_HEADING,
  MORE_LEAD,
  MORE_TITLE,
  OLD_SCREEN_LINKS,
} from "./words.ts";

// 「その他」: 日常では使わない操作（サイクルの状態と手動の取り込み）・フォローアップ・古い画面への行き先。
// 値の判定は core が持ち、ここは API の値を写す。操作の部品は、いまのサイクルの画面・「いま進められること」と共通。
export function MoreScreen({
  live,
  agentName,
  query,
  go,
}: {
  live: LiveState;
  agentName: string;
  query?: Query;
  go: (r: Route, opts?: { replace?: boolean }) => void;
}) {
  const data = live.data[agentName];
  const { result, reload } = useScreenData<CycleScreenData>(
    live,
    agentName,
    () => api.cycle(agentName),
  );
  const { result: ing, reload: reloadIngest } = useIngestable(agentName);
  const cycle = result.state === "ready" ? result.data : data?.cycle;
  const running = cycle?.state === "running" ? (cycle.running ?? null) : null;
  const spent = running
    ? running.spent_usd
    : result.state === "ready"
      ? (result.data.costs ?? []).reduce((a, c) => a + c.cost_usd, 0)
      : null;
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
      <p className="more-lead" data-testid="more-lead">
        {MORE_LEAD}
      </p>

      <section aria-labelledby="more-cycle-title" className="more-sec">
        <h3 id="more-cycle-title">{CYCLE_HEADING}</h3>
        {cycle ? (
          <dl className="cycle-facts">
            <div>
              <dt>{CYCLE_STATE_LABEL}</dt>
              <dd>
                <CycleStateBadge state={cycle.state} />
              </dd>
            </div>
            <div>
              <dt>{CYCLE_SPENT_LABEL}</dt>
              <dd data-testid="more-cycle-spent">
                {spent === null ? "—" : `${usd(spent)} USD`}
              </dd>
            </div>
            <div>
              <dt>{CYCLE_END_REASON_LABEL}</dt>
              <dd data-testid="more-cycle-end-reason">
                {cycleEndReasonText(cycle.last_end_reason ?? null)}
              </dd>
            </div>
          </dl>
        ) : (
          <p>{data ? CYCLE_UNREADABLE_TEXT : LOADING_TEXT}</p>
        )}
        {running ? (
          running.stop_requested ? (
            <output data-testid="cycle-stop-requested">
              {STOP_REQUESTED_TEXT}
            </output>
          ) : (
            <CycleStopButton workspace={agentName} onDone={reload} />
          )
        ) : null}
        <CycleScopePanel
          workspace={agentName}
          scope={cycle?.scope}
          challenges={data?.challenges?.challenges}
          running={running !== null}
          onSaved={reload}
        />
        <CycleWorkPart
          workspace={agentName}
          workspacePath={workspacePath}
          work={data?.status?.cycle_work}
          cycleState={cycle?.state ?? ""}
          hideStages
        />
      </section>

      <IngestSection
        agentName={agentName}
        ing={ing}
        reload={reloadIngest}
        titleOf={titleOf}
      />

      <FollowupsSection
        live={live}
        agentName={agentName}
        query={query}
        onNavigate={go}
      />

      <nav aria-labelledby="more-links-title" className="more-sec">
        <h3 id="more-links-title">{LINKS_HEADING}</h3>
        <ul className="more-links">
          {OLD_SCREEN_LINKS.map((it) => (
            <li key={it.screen}>
              <a
                href={hrefOf({
                  kind: "agent",
                  name: agentName,
                  screen: it.screen,
                })}
              >
                {it.label}
              </a>
            </li>
          ))}
          <li>
            <a href="#/all">{ALL_LINK_LABEL}</a>
          </li>
        </ul>
      </nav>
    </section>
  );
}
