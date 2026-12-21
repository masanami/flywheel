import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { CompletionApproval } from "../../approve-completion/CompletionApproval.tsx";
import { ChatTellButton } from "../../chat/ChatTellButton.tsx";
import {
  holdQuestionDraft,
  slotDraft,
  taskHoldQuestionDraft,
} from "../../chat/drafts.ts";

import { SpecAnswerGuide } from "../../detail/SpecDraftHold.tsx";
import type { LiveState } from "../../live/useLive.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { AnswerBlock } from "../../parts/ExplainedHold.tsx";
import {
  HoldAnswerNotices,
  SupervisorNote,
  useHoldAnswer,
} from "../../parts/HoldOptions.tsx";
import { IssueLifecycleView } from "../../parts/IssueLifecycleView.tsx";
import { ImpactTag } from "../../parts/ListMarks.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { OperationQuestionPanel } from "../../parts/OperationQuestionPanel.tsx";
import { PlanApprovalPanel } from "../../parts/PlanApprovalPanel.tsx";
import { SpecDraftHoldBody } from "../../parts/SpecDraftHoldBody.tsx";
import { Tag } from "../../parts/Tag.tsx";
import { hasExplanation } from "../../parts/explanation.ts";
import { useSpecSelections } from "../../parts/specSelection.ts";
import {
  type Judged,
  adjustWaitingCount,
  holdUnit,
  useJudged,
} from "../../shell/judged.tsx";
import { hrefOf } from "../../shell/route.ts";
import { formatWaited } from "../../shell/waited.ts";
import { NO_WAITING_TEXT, fleetWaiting } from "../../shell/waiting.ts";
import {
  type WaitingRow,
  buildBlockedOperationRows,
  buildWaitingRows,
  questionsForRows,
} from "../../shell/waitingRows.ts";
import { WaitingGreeting } from "./Greeting.tsx";
import { NotificationGuide } from "./NotificationGuide.tsx";
import { composeRows } from "./composeRows.ts";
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
  live,
  judged,
  listedHolds,
}: {
  row: WaitingRow;
  challengeTitle?: string;
  agentName: string;
  challengeId: string;
  reload: LiveState["reloadQuestions"];
  now: number;
  open: boolean;
  bodyId: string;
  live: LiveState;
  judged: Judged;
  // 読み直した一覧にいまある問いの保留の ID。
  listedHolds: ReadonlySet<string>;
}) {
  const questions = row.questions ?? [];
  const listedRef = useRef(listedHolds);
  listedRef.current = listedHolds;
  const unitOf = (holdId: string) => holdUnit(row.key, holdId);
  const selections = useSpecSelections();
  const state = useHoldAnswer(
    agentName,
    challengeId,
    reload,
    (holdId) => {
      // 受け付けた。受け付けた後に始めた読み直しが成功するまで、この問いの写しを隠す根拠にする。
      judged.api.accept(agentName, unitOf(holdId), live.loads(), true);
      void live.reloadFleet();
    },
    challengeTitle,
    (holdId) => listedRef.current.has(holdId),
  );
  // 送っている間と ✓ の間の問いを、一覧の組み立てへ知らせる（読み直しで消えても、その問いは同じ位置に出し続ける）。
  const activeIds = state.activeIds.join("\n");
  const reported = useRef<string[]>([]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: 合図は押している問いの集まりの変化だけ
  useLayoutEffect(() => {
    const now = activeIds === "" ? [] : activeIds.split("\n");
    for (const id of now)
      if (!reported.current.includes(id))
        judged.api.activate(agentName, unitOf(id));
    for (const id of reported.current)
      if (!now.includes(id)) judged.api.deactivate(agentName, unitOf(id));
    reported.current = now;
  }, [activeIds]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: 外れるときだけ
  useLayoutEffect(
    () => () => {
      for (const id of reported.current)
        judged.api.deactivate(agentName, unitOf(id));
      reported.current = [];
    },
    [],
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
                    <h3>
                      {Array.isArray(h.spec_questions) && hasExplanation(h)
                        ? q.title
                        : expandedTitle(q, questions)}
                    </h3>
                  ) : null}
                  {time ? (
                    <span
                      className="hint waiting-time"
                      data-testid="question-waited"
                    >
                      {time}
                    </span>
                  ) : null}
                  {Array.isArray(h.spec_questions) && hasExplanation(h) ? (
                    <SpecDraftHoldBody
                      hold={h}
                      questions={h.spec_questions}
                      state={state}
                      selections={selections}
                      hideTell
                      tell={
                        <SpecAnswerGuide
                          challengeId={challengeId}
                          challengeTitle={row.challengeTitle ?? ""}
                          holdId={h.hold_id}
                          questions={h.spec_questions}
                          selected={
                            selections.of(
                              h.hold_id,
                              h.check ?? "",
                              h.spec_questions,
                            ).choices
                          }
                        />
                      }
                      draft={holdQuestionDraft(
                        row.challengeTitle,
                        challengeId,
                        h.hold_id,
                        h.question_title,
                        h.question,
                      )}
                    />
                  ) : (
                    <>
                      {hasExplanation(h) &&
                      typeof h.spec_draft_questions !== "number" ? null : (
                        <p className="waiting-question-body">{h.question}</p>
                      )}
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
                        <AnswerBlock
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
                    </>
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
  challengeTitle,
  judged,
  listedKeys,
  listedHolds,
  onFocusLost,
}: {
  row: WaitingRow;
  live: LiveState;
  agentName: string;
  open: boolean;
  onToggle: () => void;
  challengeTitle?: string;
  judged: Judged;
  // 読み直した一覧にいまある行の鍵（無いときの失敗は右下の知らせに出す）。
  listedKeys: ReadonlySet<string>;
  listedHolds: ReadonlySet<string>;
  // この行が外れるときにフォーカスがこの行の中にあった。
  onFocusLost: (key: string) => void;
}) {
  const rootRef = useRef<HTMLLIElement>(null);
  const keyRef = useRef(row.key);
  keyRef.current = row.key;
  const lostRef = useRef(onFocusLost);
  lostRef.current = onFocusLost;
  // 外れる時は、画面の部品が消える前に、フォーカスがこの行の中にあったかを見る。
  useLayoutEffect(
    () => () => {
      const el = rootRef.current;
      if (el && document.activeElement && el.contains(document.activeElement))
        lostRef.current(keyRef.current);
    },
    [],
  );
  // 押したボタンにフォーカスがあるとき、✓ に替わってボタンが無くなっても、フォーカスを行の見出しに保つ
  // （行が外れる時に、次の行の見出しへ移せるようにするため。操作中の行だけ）。
  const focusInside = useRef(false);
  const operating =
    judged.stateOf(agentName, row.key) !== "none" ||
    judged.holdStatesOf(agentName, row.key).some((x) => x !== "none");
  useLayoutEffect(() => {
    const el = rootRef.current;
    if (!el || !focusInside.current || !operating) return;
    const active = document.activeElement;
    if (active === null || active === document.body)
      el.querySelector<HTMLElement>(":scope > .waiting-head")?.focus();
  });
  const feedbackActive = (active: boolean) =>
    active
      ? judged.api.activate(agentName, row.key)
      : judged.api.deactivate(agentName, row.key);
  const accepted = () => {
    judged.api.accept(agentName, row.key, live.loads(), false);
    void live.reloadFleet();
  };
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
      ref={rootRef}
      onFocus={() => {
        focusInside.current = true;
      }}
      onBlur={(e) => {
        if (
          e.relatedTarget !== null &&
          !e.currentTarget.contains(e.relatedTarget as Node)
        )
          focusInside.current = false;
      }}
      className="waiting-row card"
      data-row-key={row.key}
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
          now={now}
          challengeTitle={challengeTitle}
          live={live}
          judged={judged}
          listedHolds={listedHolds}
        />
      ) : open ? (
        <div className="waiting-body" id={bodyId}>
          {row.hint && !row.questions?.length ? (
            <p className="hint">{row.hint}</p>
          ) : null}
          {row.kind === "slot" ? (
            <ChatTellButton draft={slotDraft(row.title)} testId="slot-tell" />
          ) : null}
          {row.kind === "operation_question" && row.operationQuestion ? (
            <OperationQuestionPanel
              agentName={agentName}
              question={row.operationQuestion}
              title={challengeTitle ?? row.title}
              onFeedbackActive={feedbackActive}
              onAccepted={accepted}
              reload={() => void live.reloadFleet()}
            />
          ) : null}
          {row.kind === "completion_approval" && row.challengeId ? (
            <CompletionApproval
              live={live}
              agentName={agentName}
              id={row.challengeId}
              heading="h3"
              onFeedbackActive={feedbackActive}
              onAccepted={accepted}
              listed={listedKeys.has(row.key)}
            />
          ) : null}
          {row.kind === "plan_approval" && row.challengeId !== undefined ? (
            <PlanApprovalPanel
              live={live}
              agentName={agentName}
              id={row.challengeId}
              proposal={category === "proposal"}
              heading="h3"
              detailHref={detailHref ?? undefined}
              rejectable={rejectableOf(row)}
              rejectInChat={rejectInChatOf(row)}
              onFeedbackActive={feedbackActive}
              onApproved={accepted}
              onRejected={accepted}
              onPassed={accepted}
              listed={listedKeys.has(row.key)}
            />
          ) : null}
          {detailHref !== null && row.kind !== "plan_approval" ? (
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
  const fresh = fleetWaiting(live, agentName);
  // 読み直しが失敗しても、押した行（送っている間・✓ の間・隠している間）は消さない。最後に読めた一覧で組み立てる。
  const lastReady = useRef<{
    agent: string;
    needsHuman: Extract<typeof fresh, { state: "ready" }>["needsHuman"];
  } | null>(null);
  const judged = useJudged(live);
  if (fresh.state === "ready")
    lastReady.current = { agent: agentName, needsHuman: fresh.needsHuman };
  const waiting =
    fresh.state === "error" &&
    lastReady.current?.agent === agentName &&
    judged.hasAny(agentName)
      ? ({ state: "ready", needsHuman: lastReady.current.needsHuman } as const)
      : fresh;
  // 開いている項目・最後に開いた項目・固定した並びの時刻。エージェントを切り替えたら引き継がない。
  const [viewState, setViewState] = useState<ViewState>(EMPTY_VIEW);
  const listRef = useRef<HTMLUListElement>(null);
  // 開いている間に固定した並び（行の順と時刻）。
  const shown = useRef<{ agent: string; order: ShownOrder } | null>(null);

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
          questionsForRows(live, (id) =>
            judged
              .holdStatesOf(agentName, `answer:${id}`)
              .some((x) => x !== "none"),
          ),
          (id) => titles.get(id) ?? id,
        )
      : [];
  // 押した行は、送っている間と ✓ の間は読み直した一覧から消えても残し、2 秒の後は、受け付けた後の読み直しが成功するまで隠す。
  const prevRows = useRef<{ agent: string; rows: WaitingRow[] }>({
    agent: agentName,
    rows: [],
  });
  const ready = waiting.state === "ready";
  const composed = ready
    ? composeRows(
        judged,
        agentName,
        sortWaitingRows(rows),
        prevRows.current.agent === agentName ? prevRows.current.rows : [],
      )
    : [];
  // 開いている間は、表示済みの項目どうしの順を入れ替えない（固定した時刻で並べる）。
  const view0 = viewState.agent === agentName ? viewState : EMPTY_VIEW;
  // 画面から外れた行の開閉は捨てる（同じ課題が再び出ても勝手に開かない）。✓ を見せている間の行は、一覧から消えても開いたまま残す。
  const rowKeys = new Set(composed.map((r) => r.key));
  const openNow = ready
    ? new Set([...view0.open].filter((k) => rowKeys.has(k)))
    : view0.open;
  const view = {
    ...view0,
    open: openNow,
    last: view0.last && openNow.has(view0.last) ? view0.last : null,
  };
  // 送っている間と ✓ の間の行があるときも、閉じた行を含めて同じ位置に残すため、順を固定する。
  const operating = composed.some((r) =>
    [
      judged.stateOf(agentName, r.key),
      ...judged.holdStatesOf(agentName, r.key),
    ].some((x) => x === "sending" || x === "accepted"),
  );
  let shownRows: WaitingRow[];
  if (ready && (openNow.size > 0 || operating)) {
    const merged = mergeShownOrder(
      shown.current?.agent === agentName ? shown.current.order : null,
      composed,
    );
    shown.current = { agent: agentName, order: merged.shown };
    shownRows = merged.rows;
  } else {
    if (ready) shown.current = null;
    shownRows = sortWaitingRows(composed);
  }
  if (ready) prevRows.current = { agent: agentName, rows: shownRows };
  const listedKeys = new Set(rows.map((r) => r.key));
  const listedHolds = new Set(
    rows.flatMap((r) => (r.questions ?? []).map((q) => q.hold.hold_id)),
  );
  const count = adjustWaitingCount(judged, agentName, rows.length, rows);

  // 外した行にフォーカスがあったときは、次の行の見出しへ、次の行が無ければ一覧の見出しへ移す。
  const titleRef = useRef<HTMLHeadingElement>(null);
  const lostFocus = useRef<string | null>(null);
  const lastKeys = useRef<string[]>([]);
  const keysNow = shownRows.map((r) => r.key).join("\n");
  useLayoutEffect(() => {
    const keys = keysNow === "" ? [] : keysNow.split("\n");
    const lost = lostFocus.current;
    lostFocus.current = null;
    if (lost !== null && !keys.includes(lost)) {
      const after = lastKeys.current.slice(lastKeys.current.indexOf(lost) + 1);
      const next = after.find((k) => keys.includes(k));
      const item = [...(listRef.current?.children ?? [])].find(
        (li) => (li as HTMLElement).dataset.rowKey === next,
      );
      const target =
        item?.querySelector<HTMLElement>(":scope > .waiting-head") ??
        titleRef.current;
      target?.focus();
    }
    lastKeys.current = keys;
  }, [keysNow]);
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
      <h2 id="screen-title" ref={titleRef} tabIndex={-1}>
        {WAITING_TITLE}
        {waiting.state === "ready" ? (
          <span className="waiting-count"> {count} 件</span>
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
          {shownRows.length ? (
            <p className="screen-lead">{WAITING_LEAD}</p>
          ) : null}
          {shownRows.length ? (
            <ul
              className="waiting-list"
              data-testid="waiting-rows"
              ref={listRef}
            >
              {shownRows.map((row) => (
                <WaitingItem
                  key={JSON.stringify([agentName, row.key])}
                  row={row}
                  live={live}
                  agentName={agentName}
                  open={view.open.has(row.key)}
                  onToggle={() => toggle(row.key)}
                  challengeTitle={
                    row.challengeId !== undefined
                      ? titles.get(row.challengeId)
                      : undefined
                  }
                  judged={judged}
                  listedKeys={listedKeys}
                  listedHolds={listedHolds}
                  onFocusLost={(key) => {
                    lostFocus.current = key;
                  }}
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
                        {c.id}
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
