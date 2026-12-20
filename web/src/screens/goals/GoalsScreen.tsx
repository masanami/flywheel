import { type ReactNode, useEffect, useState } from "react";
import { api } from "../../api/client.ts";
import type { Goal } from "../../api/types.gen.ts";
import { useChat } from "../../chat/context.ts";
import { BUTTON_LABELS } from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { Markdown } from "../../markdown/Markdown.tsx";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { Tag } from "../../parts/Tag.tsx";
import { useScreenData } from "../../shell/useScreenData.ts";
import { GoalForm } from "./GoalForm.tsx";
import { type PriorityRow, splitPriorities } from "./priorities.ts";
import {
  GOALS_ADD_LABEL,
  GOALS_EFFECT_NOTE,
  GOALS_EMPTY_TEXT,
  GOALS_HEADING,
  GOALS_LEAD,
  GOALS_NOTE,
  GOALS_TITLE,
  NO_SECTION_TEXT,
  PRIORITIES_CHAT_NOTE,
  PRIORITIES_HEADING,
  PRIORITIES_NOTE,
  PRIORITIES_PREFACE_HEADING,
  PRIORITIES_SOURCE,
  UNREADABLE_TEXT,
  goalsDueText,
  priorityEditDraft,
} from "./words.ts";

// 目標と優先度の画面。優先度の決め方（ポジションのファイルの優先度の節）と、
// 目標の一覧（API の既定＝取り下げを除く。返る順のまま全件）を、この順に表示する（試作 v8 の goals.html。#1768）。
// どちらも 1 行 1 箱。優先度の行は頭に塗りの札（P0〜P4 は番号ごとの色）、目標の行は頭に番号の丸。目標は「編集」「目標を足す」のフォームで足す・直す・取り下げる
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
  const { result } = useScreenData(live, agentName, (signal) =>
    api.priorities(agentName, signal),
  );
  const { result: goals, reload } = useScreenData(live, agentName, (signal) =>
    api.goals(agentName, undefined, signal),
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
  const split =
    result.state === "ready" && result.data.state === "ok"
      ? splitPriorities(result.data.body)
      : null;
  const preface = split?.preface ?? "";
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
      <section className="goals-sec" aria-labelledby="goals-priorities">
        <div className="goals-sec-head">
          <h3 id="goals-priorities">{PRIORITIES_HEADING}</h3>
          <Help
            label={`${PRIORITIES_HEADING}の説明`}
            testId="goals-priorities-help"
          >
            <p>{GOALS_LEAD}</p>
            {result.state === "ready" && result.data.state === "ok" ? (
              <p>
                {PRIORITIES_SOURCE}
                <span data-testid="goals-source">{result.data.heading}</span>
              </p>
            ) : null}
            <p>{PRIORITIES_NOTE}</p>
            <p>{PRIORITIES_CHAT_NOTE}</p>
            {preface !== "" ? (
              <div data-testid="goals-preface">
                <strong>{PRIORITIES_PREFACE_HEADING}</strong>
                <Markdown text={preface} />
              </div>
            ) : null}
          </Help>
        </div>
        {result.state === "loading" ? <Loading /> : null}
        {result.state === "error" ? (
          <ErrorText error={result.error} testId="goals-priorities-error" />
        ) : null}
        {result.state === "ready" && result.data.state === "ok" ? (
          <div data-testid="goals-priorities">
            {split?.plain != null ? <Markdown text={split.plain} /> : null}
            {(split?.blocks ?? []).map((b, i) =>
              b.kind === "text" ? (
                // biome-ignore lint/suspicious/noArrayIndexKey: 本文から作る並びで、順は変わらない
                <Markdown key={i} text={b.text} />
              ) : (
                // biome-ignore lint/suspicious/noArrayIndexKey: 本文から作る並びで、順は変わらない
                <ul key={i} className="goals-prio">
                  {b.rows.map((r, j) => (
                    <PriorityItem
                      // biome-ignore lint/suspicious/noArrayIndexKey: 本文から作る並びで、順は変わらない
                      key={j}
                      row={r}
                      onEdit={(id) => chat.openAndFocus(priorityEditDraft(id))}
                    />
                  ))}
                </ul>
              ),
            )}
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
      <section className="goals-sec" aria-labelledby="goals-list-heading">
        <div className="goals-sec-head">
          <h3 id="goals-list-heading">{GOALS_HEADING}</h3>
          <Help label={`${GOALS_HEADING}の説明`} testId="goals-help">
            <div data-testid="goals-effect">
              <Markdown text={GOALS_EFFECT_NOTE} />
            </div>
            <p data-testid="goals-note">{GOALS_NOTE}</p>
          </Help>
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
          <ol className="goals-list" data-testid="goals-list">
            {goals.data.goals.map((g, i) => (
              <li
                key={g.id}
                // 直している行は箱を外し、フォーム（破線の枠）だけにする
                className={
                  form?.goal?.id === g.id ? undefined : "card goals-row"
                }
                data-testid="goals-item"
              >
                {form?.goal?.id === g.id ? (
                  <GoalForm
                    workspace={agentName}
                    goal={form.goal}
                    onDone={done}
                    onCancel={close}
                  />
                ) : (
                  <>
                    <span className="goals-num" aria-hidden="true">
                      {i + 1}
                    </span>
                    <span className="goals-statement">{g.statement}</span>
                    <span className="goals-due">
                      {goalsDueText(g.due_date)}
                      <button
                        type="button"
                        className="goals-edit small-button"
                        aria-label={`${g.statement} を編集`}
                        disabled={form !== null}
                        onClick={() => setForm({ goal: g })}
                      >
                        {BUTTON_LABELS.edit.edit}
                      </button>
                    </span>
                  </>
                )}
              </li>
            ))}
          </ol>
        ) : null}
      </section>
    </section>
  );
}

// 優先度の 1 行（1 箱）。頭の番号は塗りの札、本文、続きの行は小さな補足。番号のある行だけ右に「編集」を置き、
// 押すと対話の欄の入力へ依頼の書き出しを入れる（ファイルは書き換えず、送信もしない）。
function PriorityItem({
  row,
  onEdit,
}: {
  row: PriorityRow;
  onEdit: (id: string) => void;
}) {
  const { id } = row;
  return (
    <li className="card goals-prio-row" data-testid="goals-priority">
      {id === null ? (
        <span />
      ) : (
        <Tag fill data-priority={id}>
          {id}
        </Tag>
      )}
      <div className="goals-prio-body">
        <Markdown text={row.text} />
        {row.note === "" ? null : (
          <div className="goals-prio-note" data-testid="goals-priority-note">
            <Markdown text={row.note} />
          </div>
        )}
      </div>
      {id === null ? null : (
        <button
          type="button"
          className="goals-edit small-button"
          aria-label={`${id} を編集`}
          onClick={() => onEdit(id)}
        >
          {BUTTON_LABELS.edit.edit}
        </button>
      )}
    </li>
  );
}

// 見出しの「?」（仕事の状態の .work-help と同じ details / summary。押すと説明が開く）。
function Help({
  label,
  testId,
  children,
}: {
  label: string;
  testId: string;
  children: ReactNode;
}) {
  return (
    <details className="goals-help" data-testid={testId}>
      <summary aria-label={label}>?</summary>
      <div className="goals-help-body">{children}</div>
    </details>
  );
}
