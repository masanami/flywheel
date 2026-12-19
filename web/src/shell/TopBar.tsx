import type { Workspace } from "../api/types.gen.ts";
import { DECISIONS_COUNT_TITLE, WAITING_COUNT_TITLE } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { When } from "../parts/When.tsx";
import { adjustWaitingCount, useJudged } from "./judged.tsx";
import { type AgentScreen, type Route, hrefOf } from "./route.ts";
import { fleetWaiting, fleetWaitingCount } from "./waiting.ts";
import { buildWaitingRows, questionsForRows } from "./waitingRows.ts";

export const TOP_ITEMS: { screen: AgentScreen; label: string }[] = [
  { screen: "waiting", label: "あなた待ち" },
  { screen: "work", label: "仕事の状態" },
  { screen: "goals", label: "目標と優先度" },
  { screen: "flows", label: "フロー" },
  { screen: "settings", label: "設定" },
  { screen: "decisions", label: "任せた判断" },
];

// タスクの詳細では「仕事の状態」を選んでいることにする。課題の詳細はどれも選ばない（試作 v8。戻り先は詳細の頭のパンくず）。
function selectedScreen(r: Route): AgentScreen | null {
  switch (r.kind) {
    case "agent":
      return r.screen;
    case "task":
      return "work";
    default:
      return null;
  }
}

export function TopBar({
  live,
  current,
  agent,
}: {
  live: LiveState;
  current: Route | null;
  agent: Workspace | undefined;
}) {
  const readable = agent !== undefined && agent.state === "ok";
  const sel = current ? selectedScreen(current) : null;
  // 「あなた待ち」の件数は左の列と同じ出どころ。0 件・読めないときは出さない（#1759）。
  // 受け付けた行は数えない（件数の決まりは「あなた待ち」の画面の見出しと同じ）。
  const judged = useJudged(live);
  const fleet = readable && agent ? fleetWaitingCount(live, agent.name) : null;
  let waitingCount = fleet;
  if (fleet !== null && agent) {
    const waiting = fleetWaiting(live, agent.name);
    if (waiting.state === "ready")
      waitingCount = adjustWaitingCount(
        judged,
        agent.name,
        fleet,
        buildWaitingRows(
          { name: agent.name },
          waiting.needsHuman,
          questionsForRows(live, (id) =>
            judged
              .holdStatesOf(agent.name, `answer:${id}`)
              .some((x) => x !== "none"),
          ),
          (id) => id,
        ),
      );
  }
  // 「任せた判断」の件数は、未確認の見てほしいものだけ（status の provisional_pending）。あなた待ちの件数・左の列・通知には入れない。
  const decisionsCount =
    readable && agent
      ? (live.data[agent.name]?.status?.provisional_pending ?? 0)
      : 0;
  return (
    <header className="top-bar">
      {readable && agent ? (
        <nav aria-label="画面">
          <ul className="top-bar-items">
            {TOP_ITEMS.map((it) => (
              <li key={it.screen}>
                <a
                  href={hrefOf({
                    kind: "agent",
                    name: agent.name,
                    screen: it.screen,
                  })}
                  aria-current={sel === it.screen ? "page" : undefined}
                >
                  {it.label}
                  {it.screen === "waiting" &&
                  waitingCount !== null &&
                  waitingCount > 0 ? (
                    // 件数は左の列の札でも読み上げるので、ここは目で見る印にとどめ、リンクの名前を変えない。
                    <span
                      className="top-count"
                      aria-hidden="true"
                      title={WAITING_COUNT_TITLE}
                      data-testid="top-waiting-count"
                    >
                      {waitingCount}
                    </span>
                  ) : null}
                  {it.screen === "decisions" && decisionsCount > 0 ? (
                    <span
                      className="top-count"
                      aria-hidden="true"
                      title={DECISIONS_COUNT_TITLE}
                      data-testid="top-decisions-count"
                    >
                      {decisionsCount}
                    </span>
                  ) : null}
                </a>
              </li>
            ))}
          </ul>
        </nav>
      ) : null}
      <span className="top-bar-status" data-testid="connection">
        {live.connected ? null : (
          <>
            <output>切断中</output>
            {/* 最後に読めた時刻（切れた時刻ではない）。見直し前と同じ。 */}
            <span className="top-bar-updated">
              最終更新:{" "}
              {live.lastUpdated ? <When at={live.lastUpdated} /> : "未取得"}
            </span>
          </>
        )}
      </span>
    </header>
  );
}
