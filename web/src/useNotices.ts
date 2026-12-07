import { createContext, useContext } from "react";
import { api } from "./api/client.ts";
import type { Notice, NoticesResponse } from "./api/types.gen.ts";
import type { LiveState } from "./live/useLive.ts";
import { type ScreenData, useScreenData } from "./shell/useScreenData.ts";

// 知らせの口は新しい順に直近この件数までしか返さない（正本は internal/core/notices.go の noticeLimit）。
export const NOTICES_LIMIT = 20;

// 知らせの読み取りは枠（Shell）の 1 か所だけ。使う側（トースト・一覧・対話の欄・おかえり）は同じ結果を受け取る
// （使う側がそれぞれ読むと、1 回の変化で同じ要求が重なる）。
export interface SharedNotices {
  agentName: string | null;
  result: ScreenData<NoticesResponse>;
}

export const NoticesContext = createContext<SharedNotices>({
  agentName: null,
  result: { state: "loading" },
});

// 枠が使う。agentName は、知らせを使う部品が相手にしているエージェント（無ければ null で、読まない）。
export function useNoticesSource(
  live: LiveState,
  agentName: string | null,
): SharedNotices {
  const { result } = useScreenData(live, agentName ?? "", () =>
    agentName === null
      ? Promise.resolve({ notices: [] })
      : api.notices(agentName),
  );
  return { agentName, result };
}

// 相手が違う間は読み込み中（ほかのエージェントの知らせを見せない）。
export function useNoticesResult(
  agentName: string | null,
): ScreenData<NoticesResponse> {
  const shared = useContext(NoticesContext);
  return agentName !== null && shared.agentName === agentName
    ? shared.result
    : { state: "loading" };
}

// 読めなければ 0 件として扱う。
export function useNotices(agentName: string): Notice[] {
  const result = useNoticesResult(agentName);
  return result.state === "ready" ? result.data.notices : [];
}
