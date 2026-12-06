import type { ComponentType } from "react";
import { ChallengesScreen } from "../challenges/ChallengesScreen.tsx";
import { CYCLE_STATES, type CycleState } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { GoalsScreen } from "../screens/goals/GoalsScreen.tsx";
import { SettingsScreen } from "../screens/settings/SettingsScreen.tsx";
import { CYCLE_STATE_LABELS } from "../screens/shell/words.ts";
import { WaitingScreen } from "../screens/waiting/WaitingScreen.tsx";
import { type AgentScreen, type Route, hrefOf } from "./route.ts";

export type ScreenProps = {
  live: LiveState;
  agentName: string;
  go: (r: Route, opts?: { replace?: boolean }) => void;
};

// 「その他」: 古い画面への行き先の一覧。サイクルの状態は当面ここの見出しの横に出す。
const OLD_SCREENS: { screen: AgentScreen; label: string }[] = [
  { screen: "now", label: "いま進められること" },
  { screen: "challenges", label: "課題" },
  { screen: "followups", label: "フォローアップ" },
  { screen: "cycle", label: "サイクル" },
];

function OtherScreen({ live, agentName }: ScreenProps) {
  const cycleState = live.data[agentName]?.cycle?.state;
  const cycleText =
    cycleState && CYCLE_STATES.some((c) => c === cycleState)
      ? CYCLE_STATE_LABELS[cycleState as CycleState]
      : undefined;
  return (
    <section aria-labelledby="screen-title">
      <h2 id="screen-title">
        その他
        {cycleText ? (
          <span
            className="other-cycle-state"
            data-testid="cycle-state"
            data-cycle-state={cycleState}
          >
            {cycleText}
          </span>
        ) : null}
      </h2>
      <ul className="other-links">
        {OLD_SCREENS.map((it) => (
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
          <a href="#/all">すべて</a>
        </li>
      </ul>
    </section>
  );
}

// 新しい行き先ごとの画面。後の課題は、自分の行を差し替えるだけで画面を差し込める。
// 画面が自分の状態を持つものは、エージェントごとに作り直す（key）。
export const NEW_SCREENS: Record<
  "waiting" | "work" | "goals" | "settings" | "other",
  ComponentType<ScreenProps>
> = {
  waiting: ({ live, agentName }) => (
    <WaitingScreen key={agentName} live={live} agentName={agentName} />
  ),
  work: ({ live, agentName }) => (
    <ChallengesScreen key={agentName} live={live} agentName={agentName} />
  ),
  goals: ({ live, agentName }) => (
    <GoalsScreen key={agentName} live={live} agentName={agentName} />
  ),
  settings: ({ live, agentName }) => (
    <SettingsScreen key={agentName} live={live} agentName={agentName} />
  ),
  other: OtherScreen,
};
