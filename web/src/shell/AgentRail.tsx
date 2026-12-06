import type { LiveState } from "../live/useLive.ts";
import { type AgentScreen, type Route, hrefOf } from "./route.ts";
import { fleetWaiting, waitingCounts, waitingTotal } from "./waiting.ts";

// 「その他」の下に置く古い画面。
const OTHER_SCREENS: AgentScreen[] = [
  "other",
  "now",
  "challenges",
  "followups",
  "cycle",
];

// 頭文字は名前の先頭の 1 字（英字は大文字）。
export function initialOf(name: string): string {
  const ch = Array.from(name)[0] ?? "";
  return ch.toLocaleUpperCase();
}

// 左の列。エージェントを足す口は置かない。「すべて」はエージェントが 2 つ以上のときだけ一番上に置く。
export function AgentRail({
  live,
  current,
}: {
  live: LiveState;
  current: Route | null;
}) {
  const selected =
    current && current.kind !== "all" && current.kind !== "unknown"
      ? current.name
      : null;
  const agents = live.workspaces;
  const selectedAll = current?.kind === "all";
  // 「その他」は選んでいるエージェント（無ければ先頭の読めるエージェント）の「その他」を開く。
  const otherTarget =
    selected ?? agents.find((w) => w.state === "ok")?.name ?? null;
  const selectedOther =
    current?.kind === "agent" &&
    OTHER_SCREENS.some((s) => s === current.screen);
  return (
    <nav className="agent-rail" aria-label="エージェント">
      <span className="agent-rail-brand">flywheel</span>
      <ul>
        {agents.length >= 2 ? (
          <li>
            <a
              href={hrefOf({ kind: "all" })}
              className="agent-item agent-all"
              aria-current={selectedAll ? "page" : undefined}
            >
              <span className="agent-initial" aria-hidden="true">
                ★
              </span>
              <span className="agent-name">すべて</span>
            </a>
          </li>
        ) : null}
        {agents.map((w) => {
          const waiting = fleetWaiting(live, w.name);
          const count =
            waiting.state === "ready"
              ? waitingTotal(waitingCounts(waiting.needsHuman))
              : null;
          const unreadable = w.state !== "ok";
          return (
            <li key={w.name}>
              <a
                href={hrefOf({
                  kind: "agent",
                  name: w.name,
                  screen: "waiting",
                })}
                className="agent-item"
                data-unreadable={unreadable ? "true" : undefined}
                aria-current={selected === w.name ? "page" : undefined}
              >
                <span className="agent-initial" aria-hidden="true">
                  {initialOf(w.name)}
                </span>
                <span className="agent-name">{w.name}</span>
                {unreadable ? (
                  <span className="agent-unreadable">（読めません）</span>
                ) : null}
                {!unreadable && waiting.state === "error" ? (
                  <span className="agent-unreadable">（待ちを読めません）</span>
                ) : !unreadable && waiting.state === "loading" ? (
                  <span
                    className="agent-unreadable"
                    aria-label="待ちを読み込んでいます"
                  >
                    …
                  </span>
                ) : count !== null && count > 0 && !unreadable ? (
                  <span className="agent-count" data-testid="waiting-count">
                    {count}
                  </span>
                ) : null}
              </a>
            </li>
          );
        })}
      </ul>
      {otherTarget ? (
        <a
          href={hrefOf({
            kind: "agent",
            name: otherTarget,
            screen: "other",
          })}
          className="agent-other"
          aria-current={selectedOther ? "page" : undefined}
        >
          その他
        </a>
      ) : null}
    </nav>
  );
}
