import { useState } from "react";
import type { Question, ReleaseOnlyStart } from "../../api/types.gen.ts";
import {
  ApprovedNote,
  type ApprovedResult,
  CompletionApproval,
} from "../../approve-completion/CompletionApproval.tsx";
import { useChat } from "../../chat/context.ts";
import {
  BUTTON_LABELS,
  CLOSE_LABEL,
  OPEN_LABEL,
  PROPOSAL_ACTION,
} from "../../labels.ts";
import { useFreshQuestions } from "../../live/useFreshQuestions.ts";
import type { LiveState } from "../../live/useLive.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { AnswerHolds } from "../../parts/HoldAnswer.tsx";
import { IssueLifecycleView } from "../../parts/IssueLifecycleView.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { PlanApprovalPanel } from "../../parts/PlanApprovalPanel.tsx";
import { Tag, type TagTone } from "../../parts/Tag.tsx";
import { CycleStartLine } from "../../shell/CycleStartLine.tsx";
import { ReleaseOnlyLine } from "../../shell/ReleaseOnlyLine.tsx";
import { hrefOf } from "../../shell/route.ts";
import { formatWaited } from "../../shell/waited.ts";
import { NO_WAITING_TEXT, fleetWaiting } from "../../shell/waiting.ts";
import {
  type WaitingRow,
  buildBlockedOperationRows,
  buildWaitingRows,
} from "../../shell/waitingRows.ts";
import { WaitingGreeting } from "./Greeting.tsx";
import {
  AI_EMPTY,
  AI_READ_ERROR,
  AI_TITLE,
  BLOCKED_TITLE,
  CATEGORY_LABELS,
  CI_REASON,
  DISPLAY_KINDS,
  OTHER_LABELS,
  PARENT_REASON,
  SLOT_ACTION,
  STALLED_LABEL,
  SUPERVISOR_REASON,
  WAITING_READ_ERROR,
  WAITING_TITLE,
  categoryOf,
  rejectableOf,
} from "./words.ts";

// 区分の札の色の種類。完了確認は「あなたが確かめる番」なので問いと同じ人の番（試作の完了確認の札は人の番の橙）。
// 緑（動いている）は実際に動いているときだけに使うので、ここでは使わない。
const CATEGORY_TONES: Record<ReturnType<typeof categoryOf>, TagTone> = {
  completion: "human",
  question: "human",
  proposal: "plain",
  plan: "ai",
  other: "plain",
};

// 通った承認・却下・回答の知らせ。承認では、承認の口が返したサイクルと main マージの結果も出す。
interface Done {
  text: string;
  cycle?: string;
  releaseOnly?: ReleaseOnlyStart | null;
}

// 行を開くと中身と推奨が出て、そこでだけ押せる。開いている間だけ中身を読む。
function WaitingItem({
  row,
  live,
  agentName,
  questions,
  onQuestionsChanged,
  onDone,
  onResult,
}: {
  row: WaitingRow;
  live: LiveState;
  agentName: string;
  questions: readonly Question[];
  onQuestionsChanged: () => void;
  onDone: (d: Done | null) => void;
  onResult: (title: string, result: ApprovedResult) => void;
}) {
  const chat = useChat();
  // 完了確認の行は、開いたときだけ本文と承認の操作を出す（承認の要約は GitHub を読むので、一覧を出すときには読まない）。
  const [open, setOpen] = useState(false);
  const category = categoryOf(row);
  const other = OTHER_LABELS[row.kind];
  const opensPlan =
    row.kind === "plan_approval" && row.challengeId !== undefined;
  const openable = opensPlan;
  const waited =
    row.kind === "answer" ? null : formatWaited(row.waitStartedAt, Date.now());
  return (
    <li
      className="waiting-row card"
      data-kind={row.kind}
      data-category={category}
    >
      <Tag tone={CATEGORY_TONES[category]} className="waiting-kind">
        {CATEGORY_LABELS[category]}
      </Tag>
      <div className="waiting-content">
        {row.stalled ? (
          <strong className="waiting-stalled" data-testid="stalled-mark">
            {STALLED_LABEL}
          </strong>
        ) : null}
        {other ? <p className="hint">{other}</p> : null}
        {row.questions?.length ? (
          <>
            <p className="hint">{row.challengeTitle}</p>
            <ul className="waiting-questions">
              {row.questions.map((q) => {
                const time = formatWaited(q.raisedAt ?? null, Date.now());
                return (
                  <li key={q.key}>
                    <a href={q.href}>{q.title}</a>
                    {time ? (
                      <span
                        className="hint waiting-time"
                        data-testid="question-waited"
                      >
                        {time}
                      </span>
                    ) : null}
                  </li>
                );
              })}
            </ul>
            <button
              type="button"
              className="waiting-open"
              aria-expanded={open}
              onClick={() => setOpen((o) => !o)}
            >
              {open ? CLOSE_LABEL : OPEN_LABEL}
            </button>
          </>
        ) : (
          <>
            {row.href !== null ? (
              <a href={row.href}>{row.title}</a>
            ) : (
              <b>{row.title}</b>
            )}
            {row.hint ? <p className="hint">{row.hint}</p> : null}
            {openable ? (
              <button
                type="button"
                className="waiting-open"
                aria-expanded={open}
                onClick={() => setOpen((o) => !o)}
              >
                {open ? CLOSE_LABEL : OPEN_LABEL}
              </button>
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
                    heading="h3"
                    onResult={(r) => onResult(row.title, r)}
                  />
                ) : null}
              </>
            ) : null}
          </>
        )}
        {open && row.kind === "answer" && row.challengeId !== undefined ? (
          <AnswerHolds
            agentName={agentName}
            challengeId={row.challengeId}
            holds={questions.filter((q) => q.challenge_id === row.challengeId)}
            onChanged={onQuestionsChanged}
            onAnswered={(a) =>
              onDone(
                a === null
                  ? null
                  : {
                      text: `「${row.challengeTitle ?? row.title}」の問いに「${a.label}」で答えました。`,
                    },
              )
            }
          />
        ) : null}
        {open && opensPlan && row.challengeId !== undefined ? (
          <PlanApprovalPanel
            live={live}
            agentName={agentName}
            id={row.challengeId}
            proposal={category === "proposal"}
            heading="h3"
            rejectable={rejectableOf(row)}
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
      </div>
      {waited ? <span className="hint waiting-time">{waited}</span> : null}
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
  const { questions, reload: reloadQuestions } = useFreshQuestions(live);
  // 通った承認・回答は、行が消えた後も画面に残す。次の操作を始めたら消す。
  const [done, setDone] = useState<Done | null>(null);
  const allQuestions = questions.filter((q) => q.workspace === agentName);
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
          allQuestions,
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
  const blocked =
    waiting.state === "ready"
      ? buildBlockedOperationRows(
          { name: agentName },
          waiting.needsHuman,
          (id) => titles.get(id) ?? id,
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
            <ul className="waiting-list" data-testid="waiting-rows">
              {sorted.map((row) => (
                <WaitingItem
                  key={row.key}
                  row={row}
                  live={live}
                  agentName={agentName}
                  questions={allQuestions}
                  onQuestionsChanged={reloadQuestions}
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
                    <span className="hint">{o.title}</span>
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
