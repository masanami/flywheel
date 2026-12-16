import { useId, useState } from "react";
import { CompletionApproval } from "../../approve-completion/CompletionApproval.tsx";
import { useChat } from "../../chat/context.ts";

import type { LiveState } from "../../live/useLive.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { HoldAnswer } from "../../parts/HoldAnswer.tsx";
import {
  HoldAnswerNotices,
  SupervisorNote,
  useHoldAnswer,
} from "../../parts/HoldOptions.tsx";
import { IssueLifecycleView } from "../../parts/IssueLifecycleView.tsx";
import { ImpactTag } from "../../parts/ListMarks.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { PlanApprovalPanel } from "../../parts/PlanApprovalPanel.tsx";
import { Tag } from "../../parts/Tag.tsx";
import { hrefOf } from "../../shell/route.ts";
import { formatWaited } from "../../shell/waited.ts";
import { NO_WAITING_TEXT, fleetWaiting } from "../../shell/waiting.ts";
import {
  type WaitingRow,
  buildBlockedOperationRows,
  buildWaitingRows,
  challengeIdLabel,
} from "../../shell/waitingRows.ts";
import { WaitingGreeting } from "./Greeting.tsx";
import { NotificationGuide } from "./NotificationGuide.tsx";
import {
  AI_EMPTY,
  AI_READ_ERROR,
  AI_TITLE,
  BLOCKED_TITLE,
  CATEGORY_LABELS,
  CATEGORY_TONES,
  CI_REASON,
  DETAIL_LINK,
  DISPLAY_KINDS,
  OTHER_LABELS,
  PARENT_REASON,
  SLOT_ACTION,
  STALLED_LABEL,
  SUPERVISOR_REASON,
  WAITING_LEAD,
  WAITING_READ_ERROR,
  WAITING_TITLE,
  categoryOf,
  moreQuestionsText,
  rejectableOf,
  specDraftPointerText,
} from "./words.ts";

// 区分の札の色の種類（塗りの形。試作 v8）。完了確認は問いと見分けるため専用の青み（confirm）。
// 緑（動いている）は実際に動いているときだけに使うので、ここでは使わない。
type RowQuestion = NonNullable<WaitingRow["questions"]>[number];

function expandedTitle(
  { title, hold }: RowQuestion,
  questions: readonly RowQuestion[],
) {
  const same = questions.filter((q) => q.title === title);
  if (same.length === 1) return title;
  const task = hold.task_id;
  const duplicate = same.some(
    (q) => q.hold.task_id === task && q.hold.hold_id !== hold.hold_id,
  );
  return [
    title,
    title === `タスク ${task} の問い` ? null : task,
    duplicate || !task ? hold.hold_id : null,
  ]
    .filter(Boolean)
    .join(" · ");
}

function QuestionBody({
  open,
  bodyId,
  row,
  agentName,
  challengeId,
  reload,
  now,
  challengeTitle,
}: {
  row: WaitingRow;
  challengeTitle?: string;
  agentName: string;
  challengeId: string;
  reload: LiveState["reloadQuestions"];
  now: number;
  open: boolean;
  bodyId: string;
}) {
  const questions = row.questions ?? [];
  const state = useHoldAnswer(
    agentName,
    challengeId,
    reload,
    undefined,
    challengeTitle,
  );
  // 行を閉じても送信中の状態は保ち、確認操作だけを破棄する。
  if (!open) return null;
  return (
    <div className="waiting-body" id={bodyId}>
      <div data-testid="now-answer">
        {questions.length > 0 ? (
          <ul className="waiting-questions">
            {questions.map((q) => {
              const h = q.hold;
              const time = formatWaited(h.raised_at, now);
              return (
                <li key={h.hold_id} data-hold={h.hold_id}>
                  {questions.length > 1 ? (
                    <h3>{expandedTitle(q, questions)}</h3>
                  ) : null}
                  {time ? (
                    <span
                      className="hint waiting-time"
                      data-testid="question-waited"
                    >
                      {time}
                    </span>
                  ) : null}
                  <p className="waiting-question-body">{h.question}</p>
                  {typeof h.spec_draft_questions === "number" ? (
                    <>
                      <SupervisorNote
                        findings={h.supervisor_findings}
                        recommendation={h.supervisor_recommendation}
                      />
                      <p
                        className="waiting-spec-draft"
                        data-testid="spec-draft-pointer"
                      >
                        {specDraftPointerText(h.spec_draft_questions)}
                      </p>
                    </>
                  ) : (
                    <HoldAnswer hold={h} state={state} />
                  )}
                  {h.task_id ? (
                    <a href={q.href}>タスク {h.task_id} の詳細</a>
                  ) : null}
                </li>
              );
            })}
          </ul>
        ) : null}
        <HoldAnswerNotices state={state} />
      </div>
      <p className="waiting-more">
        <a
          href={hrefOf({
            kind: "challenge",
            name: agentName,
            id: challengeId,
            view: "tree",
          })}
        >
          {DETAIL_LINK}
        </a>
      </p>
    </div>
  );
}

// 行そのもの（見出し）を押すと開閉する（#1770。試作 v8 の turn.html）。見出しはボタンの役割で aria-expanded を持ち、
// 題名はリンクにしない。開くと中身と推奨が出て、そこでだけ押せる。課題の詳細へは開いた中の「詳細」のリンクで行く。
// 開いている間だけ中身を読む（完了確認の要約は GitHub を読むので、一覧を出すときには読まない）。
function WaitingItem({
  row,
  live,
  agentName,
  challengeTitle,
}: {
  row: WaitingRow;
  live: LiveState;
  agentName: string;
  challengeTitle?: string;
}) {
  const chat = useChat();
  const [open, setOpen] = useState(false);
  const bodyId = useId();
  const category = categoryOf(row);
  const other = OTHER_LABELS[row.kind];
  const now = Date.now();
  const waited = formatWaited(row.waitStartedAt, now);
  const detailHref =
    row.challengeId !== undefined
      ? hrefOf({
          kind: "challenge",
          name: agentName,
          id: row.challengeId,
          view: "tree",
        })
      : row.href;
  const heading = (
    <>
      {row.idLabel ? (
        <span className="waiting-id" data-testid="waiting-id">
          {row.idLabel}
        </span>
      ) : null}
      <Tag tone={CATEGORY_TONES[category]} fill className="waiting-kind">
        {CATEGORY_LABELS[category]}
      </Tag>
      {other ? <span className="waiting-sub">{other}</span> : null}
      {row.challengeTitle && row.challengeTitle !== row.title ? (
        <span className="waiting-sub">{row.challengeTitle}</span>
      ) : null}
      {/* 題名が引けず課題の番号がそのまま入っているときは、先頭の番号だけにして二重に出さない。 */}
      {row.title === row.idLabel ? null : (
        <span className="waiting-title">{row.title}</span>
      )}
      {row.questions && row.questions.length > 1 ? (
        <span className="waiting-sub">
          {moreQuestionsText(row.questions.length - 1)}
        </span>
      ) : null}
      <ImpactTag impact={row.impact} />
      {row.mark ? (
        <span className="waiting-stalled" data-testid="row-mark">
          {row.mark}
        </span>
      ) : null}
      {row.stalled ? (
        <span className="waiting-stalled" data-testid="stalled-mark">
          {STALLED_LABEL}
        </span>
      ) : null}
      {waited ? <span className="waiting-time">{waited}</span> : null}
    </>
  );
  return (
    <li
      className="waiting-row card"
      data-kind={row.kind}
      data-category={category}
      data-challenge-id={row.challengeId}
      data-open={open ? "true" : undefined}
    >
      {row.kind === "stuck" && row.href ? (
        <a className="waiting-head" href={row.href}>
          {heading}
          <span className="waiting-sub">{row.hint}</span>
          <span className="waiting-sub">{agentName}</span>
        </a>
      ) : (
        <button
          type="button"
          className="waiting-head"
          aria-expanded={open}
          aria-controls={bodyId}
          data-testid={
            row.kind === "completion_approval" ? "completion-toggle" : undefined
          }
          onClick={() => setOpen((o) => !o)}
        >
          {heading}
        </button>
      )}
      {row.kind === "answer" && row.challengeId ? (
        <QuestionBody
          open={open}
          bodyId={bodyId}
          row={row}
          challengeId={row.challengeId}
          agentName={agentName}
          reload={live.reloadQuestions}
          now={now}
          challengeTitle={challengeTitle}
        />
      ) : open ? (
        <div className="waiting-body" id={bodyId}>
          {row.hint && !row.questions?.length ? (
            <p className="hint">{row.hint}</p>
          ) : null}
          {row.kind === "slot" ? (
            <button type="button" onClick={() => chat.openAndFocus()}>
              {SLOT_ACTION}
            </button>
          ) : null}
          {row.kind === "completion_approval" && row.challengeId ? (
            <CompletionApproval
              live={live}
              agentName={agentName}
              id={row.challengeId}
              heading="h3"
            />
          ) : null}
          {row.kind === "plan_approval" && row.challengeId !== undefined ? (
            <PlanApprovalPanel
              live={live}
              agentName={agentName}
              id={row.challengeId}
              proposal={category === "proposal"}
              heading="h3"
              rejectable={rejectableOf(row)}
            />
          ) : null}
          {detailHref !== null ? (
            <p className="waiting-more">
              <a href={detailHref}>{DETAIL_LINK}</a>
            </p>
          ) : null}
        </div>
      ) : null}
    </li>
  );
}

// 判断待ちの区分は横断 API、AI の区分は状況 API の値を使う。
export function WaitingScreen({
  live,
  agentName,
}: { live: LiveState; agentName: string }) {
  const waiting = fleetWaiting(live, agentName);

  const data = live.data[agentName];
  const titles = new Map(
    data?.challenges?.challenges.map((c) => [c.id, c.title]),
  );
  if (waiting.state === "ready") {
    for (const c of waiting.needsHuman.challenges) titles.set(c.id, c.title);
  }
  const issueNumbers = new Map(
    data?.challenges?.challenges.map((c) => [c.id, c.issue_number]),
  );
  const issueNumberOf = (id: string) => issueNumbers.get(id);
  const rows =
    waiting.state === "ready"
      ? buildWaitingRows(
          { name: agentName },
          waiting.needsHuman,
          live.questions?.questions ?? [],
          (id) => titles.get(id) ?? id,
          issueNumberOf,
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
  const blocked =
    waiting.state === "ready"
      ? buildBlockedOperationRows(
          { name: agentName },
          waiting.needsHuman,
          (id) => titles.get(id) ?? id,
          issueNumberOf,
        )
      : [];
  const ai = [
    ...(data?.status?.parent_agent?.challenges ?? []).map((c) => ({
      ...c,
      reason: PARENT_REASON,
    })),
    ...(data?.status?.supervisor_checking?.challenges ?? []).map((c) => ({
      ...c,
      reason: SUPERVISOR_REASON,
    })),
    ...(data?.status?.waiting_external.challenges ?? []).map((c) => ({
      id: c.challenge_id,
      title: titles.get(c.challenge_id) ?? c.challenge_id,
      reason: CI_REASON,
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
      <NotificationGuide />
      <WaitingGreeting
        key={agentName}
        live={live}
        agentName={agentName}
        rows={waiting.state === "ready" ? rows : null}
      />
      {data?.status?.failed_issue_closures?.map((failure) => (
        <IssueLifecycleView
          key={failure.target}
          agentName={agentName}
          status={failure}
        />
      ))}
      {waiting.state === "loading" ? <Loading /> : null}
      {waiting.state === "error" ? (
        <ErrorText error={WAITING_READ_ERROR} />
      ) : null}
      {waiting.state === "ready" ? (
        <>
          {rows.length ? <p className="screen-lead">{WAITING_LEAD}</p> : null}
          {rows.length ? (
            <ul className="waiting-list" data-testid="waiting-rows">
              {sorted.map((row) => (
                <WaitingItem
                  key={JSON.stringify([agentName, row.key])}
                  row={row}
                  live={live}
                  agentName={agentName}
                  challengeTitle={
                    row.challengeId !== undefined
                      ? titles.get(row.challengeId)
                      : undefined
                  }
                />
              ))}
            </ul>
          ) : (
            <p>{NO_WAITING_TEXT}</p>
          )}
          {blocked.length > 0 ? (
            <section
              className="waiting-ai"
              aria-labelledby="waiting-blocked-title"
              data-testid="blocked-operations"
            >
              <h3 id="waiting-blocked-title">
                {BLOCKED_TITLE} {blocked.length} 件
              </h3>
              <ul className="waiting-list">
                {blocked.map((o) => (
                  <li key={o.key} className="waiting-row card">
                    <span className="waiting-id" data-testid="waiting-id">
                      {o.idLabel}
                    </span>
                    {o.title === o.idLabel ? null : (
                      <span className="hint">{o.title}</span>
                    )}
                    <div className="waiting-content">
                      <a href={o.href}>{o.summary}</a>
                      <p className="hint">{o.reason}</p>
                    </div>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}
          <section className="waiting-ai" aria-labelledby="waiting-ai-title">
            <h3 id="waiting-ai-title">
              {AI_TITLE}
              {data?.status ? ` ${ai.length} 件` : ""}
            </h3>
            {data?.error ? (
              <ErrorText error={AI_READ_ERROR} />
            ) : !data?.status ? (
              <Loading />
            ) : ai.length === 0 ? (
              <p>{AI_EMPTY}</p>
            ) : (
              <ul className="waiting-list">
                {ai.map((c) => (
                  <li key={c.id} className="waiting-row card">
                    {c.title === c.id ? null : (
                      <span className="waiting-id" data-testid="waiting-id">
                        {challengeIdLabel(c.id, undefined, issueNumberOf)}
                      </span>
                    )}
                    <span className="hint">{c.reason}</span>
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
