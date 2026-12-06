import { api } from "../../api/client.ts";
import { LOADING_TEXT } from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { Markdown } from "../../markdown/Markdown.tsx";
import { useScreenData } from "../../shell/useScreenData.ts";
import {
  GOALS_CHANGE_EXAMPLE,
  GOALS_CHANGE_GUIDE,
  GOALS_LEAD,
  GOALS_TITLE,
  NO_SECTION_TEXT,
  PRIORITIES_HEADING,
  PRIORITIES_NOTE,
  PRIORITIES_SOURCE,
  UNREADABLE_TEXT,
} from "./words.ts";

// 目標と優先度の画面。いまは優先度の決め方（ポジションのファイルの優先度の節）を表示するだけで、
// 編集の部品は置かない（変更は対話の欄で伝える）。目標の一覧は後の課題でこの画面へ足す。
export function GoalsScreen({
  live,
  agentName,
}: {
  live: LiveState;
  agentName: string;
}) {
  const { result } = useScreenData(live, agentName, () =>
    api.priorities(agentName),
  );
  return (
    <section
      className="goals-screen"
      aria-labelledby="screen-title"
      data-testid="goals-screen"
    >
      <h2 id="screen-title">{GOALS_TITLE}</h2>
      <p className="goals-lead">{GOALS_LEAD}</p>
      <p className="goals-guide" data-testid="goals-guide">
        {GOALS_CHANGE_GUIDE}
        <small>{GOALS_CHANGE_EXAMPLE}</small>
      </p>
      <section className="goals-sec" aria-labelledby="goals-priorities">
        <h3 id="goals-priorities">{PRIORITIES_HEADING}</h3>
        {result.state === "loading" ? <p>{LOADING_TEXT}</p> : null}
        {result.state === "error" ? (
          <p role="alert">{String(result.error)}</p>
        ) : null}
        {result.state === "ready" && result.data.state === "ok" ? (
          <div data-testid="goals-priorities">
            <p className="goals-hint">
              {PRIORITIES_SOURCE}
              <span data-testid="goals-source">{result.data.heading}</span>
            </p>
            <Markdown text={result.data.body} />
            <p className="goals-hint">{PRIORITIES_NOTE}</p>
          </div>
        ) : null}
        {result.state === "ready" && result.data.state === "no_section" ? (
          <p data-testid="goals-no-section">{NO_SECTION_TEXT}</p>
        ) : null}
        {result.state === "ready" &&
        result.data.state !== "ok" &&
        result.data.state !== "no_section" ? (
          <p data-testid="goals-unreadable">{UNREADABLE_TEXT}</p>
        ) : null}
      </section>
    </section>
  );
}
