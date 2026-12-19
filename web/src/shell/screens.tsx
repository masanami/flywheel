import type { ComponentType } from "react";
import type { LiveState } from "../live/useLive.ts";
import { DecisionsScreen } from "../screens/decisions/DecisionsScreen.tsx";
import { FlowsScreen } from "../screens/flows/FlowsScreen.tsx";
import { GoalsScreen } from "../screens/goals/GoalsScreen.tsx";
import { MoreScreen } from "../screens/more/MoreScreen.tsx";
import { SettingsScreen } from "../screens/settings/SettingsScreen.tsx";
import { WaitingScreen } from "../screens/waiting/WaitingScreen.tsx";
import { WorkScreen } from "../screens/work/WorkScreen.tsx";
import type { AgentScreen, Query, Route } from "./route.ts";

export type ScreenProps = {
  live: LiveState;
  agentName: string;
  go: (r: Route, opts?: { replace?: boolean }) => void;
  query?: Query;
  // フローの画面で詳細を開いているフローの内部の名前（URL の #/a/<名前>/flows/<フロー>）。
  flow?: string;
};

// 新しい行き先ごとの画面。後の課題は、自分の行を差し替えるだけで画面を差し込める。
// 画面が自分の状態を持つものは、エージェントごとに作り直す（key）。
export const NEW_SCREENS: Record<AgentScreen, ComponentType<ScreenProps>> = {
  waiting: ({ live, agentName }) => (
    <WaitingScreen key={agentName} live={live} agentName={agentName} />
  ),
  work: ({ live, agentName }) => (
    <WorkScreen key={agentName} live={live} agentName={agentName} />
  ),
  goals: ({ live, agentName }) => (
    <GoalsScreen key={agentName} live={live} agentName={agentName} />
  ),
  flows: ({ live, agentName, go, query, flow }) => (
    <FlowsScreen
      key={agentName}
      live={live}
      agentName={agentName}
      go={go}
      query={query}
      flow={flow}
    />
  ),
  settings: ({ live, agentName }) => (
    <SettingsScreen key={agentName} live={live} agentName={agentName} />
  ),
  decisions: ({ live, agentName }) => (
    <DecisionsScreen key={agentName} live={live} agentName={agentName} />
  ),
  other: ({ live, agentName }) => (
    <MoreScreen key={agentName} live={live} agentName={agentName} />
  ),
};
