import { api } from "../../api/client.ts";
import { useChat } from "../../chat/context.ts";
import { LOADING_TEXT } from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { Markdown } from "../../markdown/Markdown.tsx";
import { useScreenData } from "../../shell/useScreenData.ts";
import {
  EDIT_LABEL,
  GOALS_CHANGE_EXAMPLE,
  GOALS_CHANGE_GUIDE,
  GOALS_EFFECT_NOTE,
  GOALS_EMPTY_TEXT,
  GOALS_HEADING,
  GOALS_LEAD,
  GOALS_LIST_EXAMPLE,
  GOALS_LIST_GUIDE,
  GOALS_NO_DUE,
  GOALS_TITLE,
  NO_SECTION_TEXT,
  PRIORITIES_HEADING,
  PRIORITIES_NOTE,
  PRIORITIES_SOURCE,
  UNREADABLE_TEXT,
  priorityEditDraft,
  priorityIdOf,
} from "./words.ts";

// 目標と優先度の画面。目標の一覧（API の既定＝取り下げを除く。返る順のまま全件）と、
// 優先度の決め方（ポジションのファイルの優先度の節）を表示する。目標には編集の部品を置かない（変更は対話の欄で伝える）。
// 優先度の各行の「編集」は、対話の欄の入力へ依頼の書き出しを入れるだけ（ファイルは書き換えず、送信もしない）。
export function GoalsScreen({
  live,
  agentName,
}: {
  live: LiveState;
  agentName: string;
}) {
  const chat = useChat();
  const { result } = useScreenData(live, agentName, () =>
    api.priorities(agentName),
  );
  const { result: goals } = useScreenData(live, agentName, () =>
    api.goals(agentName),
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
      <section className="goals-sec" aria-labelledby="goals-list-heading">
        <h3 id="goals-list-heading">{GOALS_HEADING}</h3>
        {goals.state === "loading" ? <p>{LOADING_TEXT}</p> : null}
        {goals.state === "error" ? (
          <p role="alert" data-testid="goals-list-error">
            {String(goals.error)}
          </p>
        ) : null}
        {goals.state === "ready" && goals.data.goals.length === 0 ? (
          <p data-testid="goals-empty">{GOALS_EMPTY_TEXT}</p>
        ) : null}
        {goals.state === "ready" && goals.data.goals.length > 0 ? (
          <ul className="goals-list" data-testid="goals-list">
            {goals.data.goals.map((g) => (
              <li key={g.id} data-testid="goals-item">
                <span className="goals-statement">{g.statement}</span>
                <span className="goals-due">
                  {g.due_date === null ? GOALS_NO_DUE : `期限: ${g.due_date}`}
                </span>
              </li>
            ))}
          </ul>
        ) : null}
        <p className="goals-hint" data-testid="goals-list-guide">
          {GOALS_LIST_GUIDE}
          <small>{GOALS_LIST_EXAMPLE}</small>
        </p>
        <p className="goals-hint" data-testid="goals-effect">
          {GOALS_EFFECT_NOTE}
        </p>
      </section>
      <section className="goals-sec" aria-labelledby="goals-priorities">
        <h3 id="goals-priorities">{PRIORITIES_HEADING}</h3>
        {result.state === "loading" ? <p>{LOADING_TEXT}</p> : null}
        {result.state === "error" ? (
          <p role="alert" data-testid="goals-priorities-error">
            {String(result.error)}
          </p>
        ) : null}
        {result.state === "ready" && result.data.state === "ok" ? (
          <div data-testid="goals-priorities">
            <p className="goals-hint">
              {PRIORITIES_SOURCE}
              <span data-testid="goals-source">{result.data.heading}</span>
            </p>
            <Markdown
              text={result.data.body}
              itemAction={(itemText) => {
                const id = priorityIdOf(itemText);
                return id === null ? null : (
                  <button
                    type="button"
                    className="goals-edit"
                    aria-label={`${id} を編集`}
                    onClick={() => chat.openAndFocus(priorityEditDraft(id))}
                  >
                    {EDIT_LABEL}
                  </button>
                );
              }}
            />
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
