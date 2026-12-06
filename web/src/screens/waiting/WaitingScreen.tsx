import { useState } from "react";
import {
  ApprovedNote,
  type ApprovedResult,
  CompletionApproval,
} from "../../approve-completion/CompletionApproval.tsx";
import { CLOSE_LABEL, OPEN_LABEL } from "../../approve-completion/words.ts";
import { useChat } from "../../chat/context.ts";
import { LOADING_TEXT } from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { hrefOf } from "../../shell/route.ts";
import { formatWaited } from "../../shell/waited.ts";
import { NO_WAITING_TEXT, fleetWaiting } from "../../shell/waiting.ts";
import { type WaitingRow, buildWaitingRows } from "../../shell/waitingRows.ts";
import { WaitingGreeting } from "./Greeting.tsx";
import {
  AI_EMPTY,
  AI_READ_ERROR,
  AI_TITLE,
  CATEGORY_LABELS,
  DISPLAY_KINDS,
  OTHER_LABELS,
  PARENT_REASON,
  PROPOSAL_ACTION,
  SLOT_ACTION,
  SUPERVISOR_REASON,
  WAITING_READ_ERROR,
  WAITING_TITLE,
  categoryOf,
} from "./words.ts";

function WaitingItem({
  row,
  live,
  agentName,
  onApproved,
}: {
  row: WaitingRow;
  live: LiveState;
  agentName: string;
  onApproved: (title: string, result: ApprovedResult) => void;
}) {
  const chat = useChat();
  // 完了確認の行は、開いたときだけ本文と承認の操作を出す（承認の要約は GitHub を読むので、一覧を出すときには読まない）。
  const [open, setOpen] = useState(false);
  const category = categoryOf(row);
  const other = OTHER_LABELS[row.kind];
  const waited =
    row.kind === "answer" ? null : formatWaited(row.waitStartedAt, Date.now());
  return (
    <li className="waiting-row" data-kind={row.kind} data-category={category}>
      <span className="waiting-kind">{CATEGORY_LABELS[category]}</span>
      <div className="waiting-content">
        {other ? <p className="waiting-hint">{other}</p> : null}
        {row.questions?.length ? (
          <>
            <p className="waiting-hint">{row.challengeTitle}</p>
            <ul className="waiting-questions">
              {row.questions.map((q) => {
                const time = formatWaited(q.raisedAt ?? null, Date.now());
                return (
                  <li key={q.key}>
                    <a href={q.href}>{q.title}</a>
                    {time ? (
                      <span
                        className="waiting-time"
                        data-testid="question-waited"
                      >
                        {time}
                      </span>
                    ) : null}
                  </li>
                );
              })}
            </ul>
          </>
        ) : (
          <>
            {row.href !== null ? (
              <a href={row.href}>{row.title}</a>
            ) : (
              <b>{row.title}</b>
            )}
            {row.hint ? <p className="waiting-hint">{row.hint}</p> : null}
            {category === "proposal" && row.href !== null ? (
              <a className="waiting-action" href={row.href}>
                {PROPOSAL_ACTION}
              </a>
            ) : null}
            {row.kind === "slot" ? (
              <button type="button" onClick={() => chat.openAndFocus()}>
                {SLOT_ACTION}
              </button>
            ) : null}
            {row.kind === "completion_approval" && row.challengeId ? (
              <>
                <button
                  type="button"
                  aria-expanded={open}
                  data-testid="completion-toggle"
                  onClick={() => setOpen((v) => !v)}
                >
                  {open ? CLOSE_LABEL : OPEN_LABEL}
                </button>
                {open ? (
                  <CompletionApproval
                    live={live}
                    agentName={agentName}
                    id={row.challengeId}
                    onApproved={(r) => onApproved(row.title, r)}
                  />
                ) : null}
              </>
            ) : null}
          </>
        )}
      </div>
      {waited ? <span className="waiting-time">{waited}</span> : null}
    </li>
  );
}

// 判断待ちの区分は横断 API、AI の区分は状況 API の値を使う。
export function WaitingScreen({
  live,
  agentName,
}: { live: LiveState; agentName: string }) {
  // 承認した結果は、承認した行が一覧から外れても残す。
  const [approvedList, setApprovedList] = useState<
    { title: string; result: ApprovedResult }[]
  >([]);
  const waiting = fleetWaiting(live, agentName);
  const data = live.data[agentName];
  const titles = new Map(
    data?.challenges?.challenges.map((c) => [c.id, c.title]),
  );
  if (waiting.state === "ready") {
    for (const c of waiting.needsHuman.challenges) titles.set(c.id, c.title);
  }
  const rows =
    waiting.state === "ready"
      ? buildWaitingRows(
          { name: agentName },
          waiting.needsHuman,
          live.questions?.questions ?? [],
          (id) => titles.get(id) ?? id,
        )
      : [];
  const sorted = DISPLAY_KINDS.flatMap((kind) =>
    rows.filter((row) => row.kind === kind),
  );
  const seen = new Set(rows.map((row) => row.challengeId));
  // スロット行の課題 ID は横断 API に無い。カードが返した直近の run との結びを使う。
  const slots = new Set(
    rows.flatMap((row) => (row.slotId ? [row.slotId] : [])),
  );
  for (const c of data?.challenges?.challenges ?? []) {
    if (c.card?.slot_ids?.some((id) => slots.has(id))) seen.add(c.id);
  }
  const ai = [
    ...(data?.status?.parent_agent?.challenges ?? []).map((c) => ({
      ...c,
      reason: PARENT_REASON,
    })),
    ...(data?.status?.supervisor_checking?.challenges ?? []).map((c) => ({
      ...c,
      reason: SUPERVISOR_REASON,
    })),
  ].filter((c) => {
    if (seen.has(c.id)) return false;
    seen.add(c.id);
    return true;
  });

  return (
    <section
      className="waiting-screen"
      aria-labelledby="screen-title"
      data-testid="waiting-screen"
    >
      <h2 id="screen-title">
        {WAITING_TITLE}
        {waiting.state === "ready" ? (
          <span className="waiting-count"> {rows.length} 件</span>
        ) : null}
      </h2>
      <WaitingGreeting
        key={agentName}
        live={live}
        agentName={agentName}
        rows={waiting.state === "ready" ? rows : null}
      />
      {approvedList.map((a, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: 追記だけの一覧
        <div key={i}>
          <p className="waiting-hint">{a.title}</p>
          <ApprovedNote result={a.result} />
        </div>
      ))}
      {waiting.state === "loading" ? <p>{LOADING_TEXT}</p> : null}
      {waiting.state === "error" ? (
        <p role="alert">{WAITING_READ_ERROR}</p>
      ) : null}
      {waiting.state === "ready" ? (
        <>
          {rows.length ? (
            <ul className="waiting-list" data-testid="waiting-rows">
              {sorted.map((row, i) => (
                <WaitingItem
                  key={`${row.key}#${i}`}
                  row={row}
                  live={live}
                  agentName={agentName}
                  onApproved={(t, r) =>
                    setApprovedList((l) => [...l, { title: t, result: r }])
                  }
                />
              ))}
            </ul>
          ) : (
            <p>{NO_WAITING_TEXT}</p>
          )}
          <section className="waiting-ai" aria-labelledby="waiting-ai-title">
            <h3 id="waiting-ai-title">
              {AI_TITLE}
              {data?.status ? ` ${ai.length} 件` : ""}
            </h3>
            {data?.error ? (
              <p role="alert">{AI_READ_ERROR}</p>
            ) : !data?.status ? (
              <p>{LOADING_TEXT}</p>
            ) : ai.length === 0 ? (
              <p>{AI_EMPTY}</p>
            ) : (
              <ul className="waiting-list">
                {ai.map((c) => (
                  <li key={c.id} className="waiting-row">
                    <span className="waiting-hint">{c.reason}</span>
                    <a
                      href={hrefOf({
                        kind: "challenge",
                        name: agentName,
                        id: c.id,
                        view: "tree",
                      })}
                    >
                      {c.title}
                    </a>
                  </li>
                ))}
              </ul>
            )}
          </section>
        </>
      ) : null}
    </section>
  );
}
