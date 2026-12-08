import { useEffect, useState } from "react";
import { api } from "../../api/client.ts";
import type { Goal } from "../../api/types.gen.ts";
import { useChat } from "../../chat/context.ts";
import { BUTTON_LABELS } from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { Markdown } from "../../markdown/Markdown.tsx";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { useScreenData } from "../../shell/useScreenData.ts";
import { GoalForm } from "./GoalForm.tsx";
import {
  GOALS_ADD_LABEL,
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
  GOALS_WRITE_NOTE,
  NO_SECTION_TEXT,
  PRIORITIES_HEADING,
  PRIORITIES_NOTE,
  PRIORITIES_SOURCE,
  UNREADABLE_TEXT,
  priorityEditDraft,
  priorityIdOf,
} from "./words.ts";

// 目標と優先度の画面。目標の一覧（API の既定＝取り下げを除く。返る順のまま全件）と、
// 優先度の決め方（ポジションのファイルの優先度の節）を表示する。目標は「編集」「目標を足す」のフォームで足す・直す・取り下げる
// （対話の欄で変えても同じ記録に残る）。フォームを開けるのは 1 つだけ。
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
  const { result: goals, reload } = useScreenData(live, agentName, () =>
    api.goals(agentName),
  );
  // null: 閉じている。{goal: null}: 足す。{goal}: その目標を直す（開いた時点の目標を版の照合に使う）
  const [form, setForm] = useState<{ goal: Goal | null } | null>(null);
  const close = () => setForm(null);
  // 直している目標が、別の経路で取り下げられるなどして一覧から消えたら、フォームを閉じる（開いたままだと操作できなくなる）
  const editingId = form?.goal?.id;
  const stillShown =
    goals.state !== "ready" ||
    editingId === undefined ||
    goals.data.goals.some((x) => x.id === editingId);
  useEffect(() => {
    if (!stillShown) setForm(null);
  }, [stillShown]);
  const done = () => {
    close();
    reload();
  };
  return (
    <section
      className="goals-screen"
      aria-labelledby="screen-title"
      data-testid="goals-screen"
    >
      <h2 id="screen-title">{GOALS_TITLE}</h2>
      <p className="screen-lead">{GOALS_LEAD}</p>
      <p className="screen-guide" data-testid="goals-guide">
        {GOALS_CHANGE_GUIDE}
        <small>{GOALS_CHANGE_EXAMPLE}</small>
      </p>
      <section className="goals-sec" aria-labelledby="goals-list-heading">
        <div className="goals-sec-head">
          <h3 id="goals-list-heading">{GOALS_HEADING}</h3>
          <button
            type="button"
            className="small-button"
            data-testid="goals-add"
            disabled={form !== null}
            onClick={() => setForm({ goal: null })}
          >
            {GOALS_ADD_LABEL}
          </button>
        </div>
        {form !== null && form.goal === null ? (
          <GoalForm
            workspace={agentName}
            goal={null}
            onDone={done}
            onCancel={close}
          />
        ) : null}
        {goals.state === "loading" ? <Loading /> : null}
        {goals.state === "error" ? (
          <ErrorText error={goals.error} testId="goals-list-error" />
        ) : null}
        {goals.state === "ready" && goals.data.goals.length === 0 ? (
          <p data-testid="goals-empty">{GOALS_EMPTY_TEXT}</p>
        ) : null}
        {goals.state === "ready" && goals.data.goals.length > 0 ? (
          <ul className="goals-list" data-testid="goals-list">
            {goals.data.goals.map((g) => (
              <li key={g.id} data-testid="goals-item">
                {form?.goal?.id === g.id ? (
                  <GoalForm
                    workspace={agentName}
                    goal={form.goal}
                    onDone={done}
                    onCancel={close}
                  />
                ) : (
                  <>
                    <span className="goals-statement">{g.statement}</span>
                    <span className="hint goals-due">
                      {g.due_date === null
                        ? GOALS_NO_DUE
                        : `期限: ${g.due_date}`}
                    </span>
                    <button
                      type="button"
                      className="goals-edit small-button"
                      aria-label={`${g.statement} を編集`}
                      disabled={form !== null}
                      onClick={() => setForm({ goal: g })}
                    >
                      {BUTTON_LABELS.edit.edit}
                    </button>
                  </>
                )}
              </li>
            ))}
          </ul>
        ) : null}
        <p className="hint" data-testid="goals-list-guide">
          {GOALS_LIST_GUIDE}
          <small>{GOALS_LIST_EXAMPLE}</small>
        </p>
        <p className="hint" data-testid="goals-write-note">
          {GOALS_WRITE_NOTE}
        </p>
        <p className="hint" data-testid="goals-effect">
          {GOALS_EFFECT_NOTE}
        </p>
      </section>
      <section className="goals-sec" aria-labelledby="goals-priorities">
        <h3 id="goals-priorities">{PRIORITIES_HEADING}</h3>
        {result.state === "loading" ? <Loading /> : null}
        {result.state === "error" ? (
          <ErrorText error={result.error} testId="goals-priorities-error" />
        ) : null}
        {result.state === "ready" && result.data.state === "ok" ? (
          <div data-testid="goals-priorities">
            <p className="hint">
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
                    className="goals-edit small-button"
                    aria-label={`${id} を編集`}
                    onClick={() => chat.openAndFocus(priorityEditDraft(id))}
                  >
                    {BUTTON_LABELS.edit.edit}
                  </button>
                );
              }}
            />
            <p className="hint">{PRIORITIES_NOTE}</p>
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
