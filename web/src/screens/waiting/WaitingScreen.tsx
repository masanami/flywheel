import { useEffect, useId, useRef, useState } from "react";
import type { ReleaseOnlyStart } from "../../api/types.gen.ts";
import {
  ApprovedNote,
  type ApprovedResult,
  CompletionApproval,
} from "../../approve-completion/CompletionApproval.tsx";
import { ChatTellButton } from "../../chat/ChatTellButton.tsx";
import {
  holdQuestionDraft,
  slotDraft,
  taskHoldQuestionDraft,
} from "../../chat/drafts.ts";
import { BUTTON_LABELS, PROPOSAL_ACTION } from "../../labels.ts";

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
import { CycleStartLine } from "../../shell/CycleStartLine.tsx";
import { ReleaseOnlyLine } from "../../shell/ReleaseOnlyLine.tsx";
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
import { type ShownOrder, mergeShownOrder, sortWaitingRows } from "./order.ts";
import { useReadingPosition } from "./useReadingPosition.ts";
import {
  AI_EMPTY,
  AI_READ_ERROR,
  AI_TITLE,
  BLOCKED_TITLE,
  CATEGORY_LABELS,
  CATEGORY_TONES,
  CI_REASON,
  DETAIL_LINK,
  OTHER_LABELS,
  PARENT_REASON,
  STALLED_LABEL,
  SUPERVISOR_REASON,
  WAITING_LEAD,
  WAITING_READ_ERROR,
  WAITING_TITLE,
  categoryOf,
  moreQuestionsText,
  rejectInChatOf,
  rejectableOf,
  specDraftPointerText,
} from "./words.ts";

// 区分の札の色の種類（塗りの形。試作 v8）。完了確認は問いと見分けるため専用の青み（confirm）。
// 緑（動いている）は実際に動いているときだけに使うので、ここでは使わない。
// 通った承認・却下・回答の知らせ。承認では、承認の口が返したサイクルと main マージの結果も出す。
interface Done {
  text: string;
  cycle?: string;
  releaseOnly?: ReleaseOnlyStart | null;
}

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
  onDone,
  now,
}: {
  row: WaitingRow;
  agentName: string;
  challengeId: string;
  reload: LiveState["reloadQuestions"];
  onDone: (d: Done | null) => void;
  now: number;
  open: boolean;
  bodyId: string;
}) {
  const questions = row.questions ?? [];
  const sent = useHoldAnswer(agentName, challengeId, reload, (id, option) => {
    const label =
      questions
        .find((q) => q.hold.hold_id === id)
        ?.hold.options.find((o) => o.id === option)?.label ?? option;
    onDone({
      text: `「${row.challengeTitle}」の問いに「${label}」で答えました。`,
    });
  });
  // 行を閉じても送信中の状態は保ち、確認操作だけを破棄する。
  if (!open) return null;
  const state = {
    ...sent,
    answer: (id: string, option: string, check: string) => {
      onDone(null);
      return sent.answer(id, option, check);
    },
  };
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
                    <HoldAnswer
                      hold={h}
                      state={state}
                      draft={
                        h.task_id
                          ? taskHoldQuestionDraft(
                              row.challengeTitle,
                              challengeId,
                              null,
                              h.task_id,
                              h.hold_id,
                              h.question_title,
                              h.question,
                            )
                          : holdQuestionDraft(
                              row.challengeTitle,
                              challengeId,
                              h.hold_id,
                              h.question_title,
                              h.question,
                            )
                      }
                    />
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
  open,
  onToggle,
  onDone,
  onResult,
}: {
  row: WaitingRow;
  live: LiveState;
  agentName: string;
  open: boolean;
  onToggle: () => void;
  onDone: (d: Done | null) => void;
  onResult: (title: string, result: ApprovedResult) => void;
}) {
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
      data-row-key={row.key}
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
          onClick={onToggle}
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
          onDone={onDone}
          now={now}
        />
      ) : open ? (
        <div className="waiting-body" id={bodyId}>
          {row.hint && !row.questions?.length ? (
            <p className="hint">{row.hint}</p>
          ) : null}
          {row.kind === "slot" ? (
            <ChatTellButton draft={slotDraft(row.title)} testId="slot-tell" />
          ) : null}
          {row.kind === "completion_approval" && row.challengeId ? (
            <CompletionApproval
              live={live}
              agentName={agentName}
              id={row.challengeId}
              heading="h3"
              onResult={(r) => onResult(row.title, r)}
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
              rejectInChat={rejectInChatOf(row)}
              onStart={() => onDone(null)}
              onRejected={(title, cycle) =>
                onDone({ text: `「${title}」の計画を却下しました。`, cycle })
              }
              onPassed={(title) =>
                onDone({ text: `「${title}」を見送りました。` })
              }
              onApproved={(title, cycle, releaseOnly) =>
                onDone({
                  text: `「${title}」を${category === "proposal" ? PROPOSAL_ACTION : BUTTON_LABELS.plan.approve}しました。`,
                  cycle,
                  releaseOnly,
                })
              }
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

interface ViewState {
  agent: string | null;
  open: ReadonlySet<string>;
  last: string | null;
  token: number;
  // 閉じる操作のたびに増える。閉じたときはスクロールを補正しないため。
  closes: number;
}
const EMPTY_VIEW: ViewState = {
  agent: null,
  open: new Set(),
  last: null,
  token: 0,
  closes: 0,
};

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
  // 開いている項目・最後に開いた項目・固定した並びの時刻。エージェントを切り替えたら引き継がない。
  const [viewState, setViewState] = useState<ViewState>(EMPTY_VIEW);
  const listRef = useRef<HTMLUListElement>(null);
  // 開いている間に固定した並び（行の順と時刻）。
  const shown = useRef<{ agent: string; order: ShownOrder } | null>(null);

  // 通った承認・回答は、行が消えた後も画面に残す。次の操作を始めたら消す。
  const [done, setDone] = useState<Done | null>(null);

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
  // 開いている間は、表示済みの項目どうしの順を入れ替えない（固定した時刻で並べる）。
  const view0 = viewState.agent === agentName ? viewState : EMPTY_VIEW;
  // 一覧から消えた行の開閉は捨てる（同じ課題が再び出ても勝手に開かない）。
  const rowKeys = new Set(rows.map((r) => r.key));
  const ready = waiting.state === "ready";
  const openNow = ready
    ? new Set([...view0.open].filter((k) => rowKeys.has(k)))
    : view0.open;
  const view = {
    ...view0,
    open: openNow,
    last: view0.last && openNow.has(view0.last) ? view0.last : null,
  };
  let sorted: WaitingRow[];
  if (openNow.size > 0 && ready) {
    const merged = mergeShownOrder(
      shown.current?.agent === agentName ? shown.current.order : null,
      rows,
    );
    shown.current = { agent: agentName, order: merged.shown };
    sorted = merged.rows;
  } else {
    if (ready) shown.current = null;
    sorted = sortWaitingRows(rows);
  }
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

  const toggle = (key: string) =>
    setViewState((cur) => {
      const v =
        cur.agent === agentName ? cur : { ...EMPTY_VIEW, agent: agentName };
      const open = new Set(v.open);
      if (open.has(key)) {
        open.delete(key);
        return {
          ...v,
          open,
          last: v.last === key ? null : v.last,
          closes: v.closes + 1,
        };
      }
      open.add(key);
      return {
        ...v,
        open,
        last: key,
        token: v.token + 1,
      };
    });
  // 消えた行の開閉を状態からも外す。
  useEffect(() => {
    if (!ready) return;
    setViewState((cur) =>
      [...cur.open].every((k) => rowKeys.has(k))
        ? cur
        : {
            ...cur,
            open: new Set([...cur.open].filter((k) => rowKeys.has(k))),
            last: cur.last && rowKeys.has(cur.last) ? cur.last : null,
          },
    );
  });
  useReadingPosition(listRef, view.open, {
    key: view.last,
    token: view.token,
    closes: view.closes,
  });

  return (
    <section
      className="waiting-screen"
      data-has-open={view.open.size > 0 ? "true" : undefined}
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
      {approvedList.map((a, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: 追記だけの一覧
        <div key={i}>
          <p className="hint">{a.title}</p>
          <ApprovedNote result={a.result} />
        </div>
      ))}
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
          {done !== null ? (
            <output className="waiting-done" data-testid="waiting-done">
              {done.text}
            </output>
          ) : null}
          {done?.cycle !== undefined ? (
            <>
              <CycleStartLine reason={done.cycle} />
              <ReleaseOnlyLine release={done.releaseOnly} />
            </>
          ) : null}
          {rows.length ? (
            <ul
              className="waiting-list"
              data-testid="waiting-rows"
              ref={listRef}
            >
              {sorted.map((row) => (
                <WaitingItem
                  key={JSON.stringify([agentName, row.key])}
                  row={row}
                  live={live}
                  agentName={agentName}
                  open={view.open.has(row.key)}
                  onToggle={() => toggle(row.key)}
                  onDone={setDone}
                  onResult={(t, r) =>
                    setApprovedList((l) => [...l, { title: t, result: r }])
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
