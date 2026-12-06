import { useCallback, useEffect, useState } from "react";
import { NoticeItem } from "../NoticeItem.tsx";
import { api } from "../api/client.ts";
import type { Question } from "../api/types.gen.ts";
import { type Guide, guidesForContext } from "../guidance.ts";
import { LOADING_TEXT } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { NOTICE_SECTION_TITLE, noticeLine } from "../notices.ts";
import { AnswerHolds } from "../parts/HoldAnswer.tsx";
import { hasOptions } from "../parts/HoldOptions.tsx";
import { IngestSection, withIdIfUntitled } from "../parts/IngestSection.tsx";
import { IssueLifecycleView } from "../parts/IssueLifecycleView.tsx";
import { useIngestable } from "../parts/useIngestable.ts";
import { CycleWorkPart } from "../shell/CycleWorkPart.tsx";
import { hrefOf } from "../shell/route.ts";
import { formatWaited } from "../shell/waited.ts";
import {
  NO_WAITING_TEXT,
  WAITING_LABELS,
  waitingKindGroup,
} from "../shell/waiting.ts";
import {
  type WaitingRow,
  buildBlockedOperationRows,
  buildUpdateNoticeRows,
  buildWaitingRows,
} from "../shell/waitingRows.ts";
import { useNotices } from "../useNotices.ts";

export const NOTHING_TO_DO_TEXT = "いま進められるものはありません。";
export const NOW_JUDGMENT_TITLE = "あなたの判断が必要";
export const NOW_PROGRESS_TITLE = "対応が進行中";
export const NOW_NOTIFICATION_TITLE = "確認用の通知";
export const NOW_PROGRESS_EMPTY_TEXT = "進行中の対応はありません。";
export const SOURCE_UPDATED_TEXT = "取り込み元が更新されました";
export const SOURCE_UPDATED_HINT =
  "題名・本文・コメントは、前に読んだ時点から変わっていません。判断は不要です。";

const guideOf = (context: string, path: string): Guide | undefined =>
  guidesForContext(context, path)[0];

// 「いま進められること」: あなたを待っているもの・取り込めるもの・サイクルを回すと進むもの・未のフォローアップ。
// 件数と区分は core の値（状況の API）で、画面は並べるだけ。画面のボタンで受ける書き込みは
// 「サイクルを回す」・取り込み・選択肢で答える回答。

interface Answered {
  challengeId: string;
  title: string;
  label: string;
}

export function NowScreen({
  live,
  agentName,
}: {
  live: LiveState;
  agentName: string;
}) {
  const agent = live.workspaces.find((w) => w.name === agentName);
  const data = live.data[agentName];
  const status = data?.status;
  const { result: ing, reload } = useIngestable(agentName);
  const notices = useNotices(live, agentName);
  // 問いは全体の値を使う。答えた後（問いが変わっていたときを含む）だけ、1 回読み直して、全体の値が次に変わるまで使う。
  const [fresh, setFresh] = useState<readonly Question[] | null>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: 全体の値が変わったら、読み直した値は捨てる
  useEffect(() => setFresh(null), [live.questions]);
  // ボタンの回答が通ると、その行は一覧から消える。押した結果が見えるよう、通った回答を画面に残す。
  // 次の回答を送り始めたら消す（通らなかった回答の脇に、前の「答えました」を残さない）。題名は押した時点のもの。
  const [answered, setAnswered] = useState<Answered | null>(null);
  const reloadQuestions = useCallback(() => {
    api.questions().then(
      (r) => setFresh(r.questions),
      () => {},
    );
  }, []);

  if (!status || !agent) {
    return (
      <section aria-labelledby="screen-title">
        <h2 id="screen-title">いま進められること</h2>
        <p>{LOADING_TEXT}</p>
      </section>
    );
  }

  const titles = new Map<string, string>();
  for (const c of data?.challenges?.challenges ?? []) titles.set(c.id, c.title);
  for (const c of status.needs_human.challenges) titles.set(c.id, c.title);
  const titleOf = (id: string) => titles.get(id) ?? id;

  const questions = (fresh ?? live.questions?.questions ?? []).filter(
    (q) => q.workspace === agentName,
  );
  const rows = buildWaitingRows(agent, status.needs_human, questions, titleOf);

  const work = status.cycle_work;
  const cycleState = data?.cycle?.state ?? "";
  const ingestItems = ing.state === "ready" ? ing.ingestable.items : [];
  const ingestCount = ing.state === "ready" ? ingestItems.length : null;
  const followupsHref = hrefOf({
    kind: "agent",
    name: agentName,
    screen: "followups",
  });
  const slotGuide = guideOf("slot", agent.path);
  const approvalCount = rows.filter(
    (r) => waitingKindGroup(r.kind) === "approval",
  ).length;
  const answerCount = rows.filter((r) => r.kind === "answer").length;
  const blockedOps = buildBlockedOperationRows(
    agent,
    status.needs_human,
    titleOf,
  );
  const updateNotices = buildUpdateNoticeRows(
    agent,
    status.needs_human,
    titleOf,
  );
  const waitingExternal = status.waiting_external.challenges;
  const sortedNotices = [...notices]
    .sort((a, b) => Date.parse(b.at) - Date.parse(a.at))
    .map((n) => noticeLine(n, agentName));
  const nothing =
    rows.length === 0 &&
    ing.state === "ready" &&
    ing.ingestable.error === null &&
    ingestItems.length === 0 &&
    work.total === 0 &&
    blockedOps.length === 0 &&
    waitingExternal.length === 0 &&
    updateNotices.length === 0 &&
    (status.failed_issue_closures?.length ?? 0) === 0;

  return (
    <section aria-labelledby="screen-title" className="now-screen">
      <h2 id="screen-title">いま進められること</h2>
      <div className="now-meta">
        <span data-testid="count-waiting">
          あなたの判断が必要 <b>{rows.length} 件</b>
        </span>
        <span data-testid="count-waiting-split">
          承認 <b>{approvalCount} 件</b>・回答 <b>{answerCount} 件</b>
        </span>
        <span data-testid="count-ingestable">
          取り込めるもの{" "}
          <b>{ingestCount === null ? "—" : `${ingestCount} 件`}</b>
        </span>
        <span data-testid="count-cycle-work">
          サイクルを回すと進むもの <b>{work.total} 件</b>
        </span>
        <a data-testid="count-followups" href={followupsHref}>
          未のフォローアップ <b>{status.followups.open} 件</b>
        </a>
      </div>
      {nothing ? <p data-testid="nothing">{NOTHING_TO_DO_TEXT}</p> : null}
      {status.failed_issue_closures?.map((failure) => (
        <IssueLifecycleView
          key={failure.target}
          agentName={agentName}
          status={failure}
        />
      ))}

      <section aria-labelledby="now-waiting-title" className="now-block">
        <h3 id="now-waiting-title">
          {NOW_JUDGMENT_TITLE}（{rows.length} 件）
        </h3>
        {answered !== null ? (
          <output className="now-answered" data-testid="now-answered">
            <a
              href={hrefOf({
                kind: "challenge",
                name: agentName,
                id: answered.challengeId,
                view: "tree",
              })}
            >
              「{answered.title}」
            </a>
            の問いに「{answered.label}」で答えました。
          </output>
        ) : null}
        {rows.length === 0 ? (
          <p>{NO_WAITING_TEXT}</p>
        ) : (
          <ul className="now-list" data-testid="waiting-list">
            {rows.map((r, i) => (
              <WaitingItem
                key={`${r.key}#${i}`}
                row={r}
                slotGuide={slotGuide}
                agentName={agentName}
                questions={questions}
                onChanged={reloadQuestions}
                onAnswered={(a) =>
                  setAnswered(
                    a === null
                      ? null
                      : {
                          ...a,
                          title: withIdIfUntitled(
                            titleOf(a.challengeId),
                            a.challengeId,
                          ),
                        },
                  )
                }
              />
            ))}
          </ul>
        )}
      </section>

      <IngestSection
        agentName={agentName}
        ing={ing}
        reload={reload}
        titleOf={titleOf}
      />

      <section
        aria-labelledby="now-progress-title"
        className="now-block"
        data-testid="now-progress"
      >
        <h3 id="now-progress-title">{NOW_PROGRESS_TITLE}</h3>
        {blockedOps.length === 0 &&
        waitingExternal.length === 0 &&
        work.total === 0 ? (
          <p className="now-hint">{NOW_PROGRESS_EMPTY_TEXT}</p>
        ) : null}
        {blockedOps.length > 0 ? (
          <ul className="now-list" data-testid="blocked-operations">
            {blockedOps.map((o) => (
              <li key={o.key} className="now-row" data-kind="operation-blocked">
                <span className="now-kind">承認はまだできません</span>{" "}
                <a href={o.href}>
                  <b>{o.summary}</b>
                </a>
                <div className="now-hint">{o.title}</div>
                <div className="now-hint">{o.reason}</div>
              </li>
            ))}
          </ul>
        ) : null}
        {waitingExternal.length > 0 ? (
          <ul className="now-list" data-testid="waiting-external">
            {waitingExternal.map((w) => (
              <li
                key={w.challenge_id}
                className="now-row"
                data-kind="waiting-external"
              >
                <span className="now-kind">CI の完了待ち</span>{" "}
                <a
                  href={hrefOf({
                    kind: "challenge",
                    name: agentName,
                    id: w.challenge_id,
                    view: "tree",
                  })}
                >
                  <b>{titleOf(w.challenge_id)}</b>
                </a>
              </li>
            ))}
          </ul>
        ) : null}
        <CycleWorkPart
          workspace={agentName}
          workspacePath={agent.path}
          work={work}
          cycleState={cycleState}
        />
      </section>

      <section
        aria-labelledby="now-notification-title"
        className="now-block"
        data-testid="now-notification"
      >
        <h3 id="now-notification-title">{NOW_NOTIFICATION_TITLE}</h3>
        {updateNotices.length > 0 ? (
          <ul className="now-list" data-testid="source-updated-list">
            {updateNotices.map((u) => (
              <li key={u.key} className="now-row" data-kind="source-updated">
                <span className="now-kind">{SOURCE_UPDATED_TEXT}</span>{" "}
                <a href={u.href}>
                  <b>{u.title}</b>
                </a>
                <div className="now-hint">{SOURCE_UPDATED_HINT}</div>
              </li>
            ))}
          </ul>
        ) : null}
        {sortedNotices.length > 0 ? (
          <div data-testid="notices">
            <h4>{NOTICE_SECTION_TITLE}</h4>
            <ul className="now-list">
              {sortedNotices.map((l) => (
                <NoticeItem key={l.key} line={l} />
              ))}
            </ul>
          </div>
        ) : null}
        {updateNotices.length === 0 && sortedNotices.length === 0 ? (
          <p className="now-hint">確認用の通知はありません。</p>
        ) : null}
      </section>
    </section>
  );
}

function WaitingItem({
  row,
  slotGuide,
  agentName,
  questions,
  onChanged,
  onAnswered,
}: {
  row: WaitingRow;
  slotGuide: Guide | undefined;
  agentName: string;
  questions: readonly Question[];
  onChanged: () => void;
  onAnswered: (a: Omit<Answered, "title"> | null) => void;
}) {
  const group = waitingKindGroup(row.kind);
  const waited = formatWaited(row.waitStartedAt, Date.now());
  return (
    <li
      className="now-row"
      data-kind={row.kind}
      data-stalled={row.stalled ? "true" : "false"}
    >
      <span
        className="now-kind"
        {...(group ? { "data-kind-group": group } : {})}
      >
        {WAITING_LABELS[row.kind]}
      </span>{" "}
      {row.stalled ? (
        <strong className="now-stalled" data-testid="stalled-mark">
          停滞中
        </strong>
      ) : null}
      {waited !== null ? (
        <span className="now-waited" data-testid="waited">
          {waited}
        </span>
      ) : null}{" "}
      {row.href ? (
        <a href={row.href}>
          <b>{row.title}</b>
        </a>
      ) : (
        <b>{row.title}</b>
      )}
      {row.hint ? <div className="now-hint">{row.hint}</div> : null}
      {row.kind === "answer" && row.challengeId !== undefined ? (
        <AnswerHolds
          agentName={agentName}
          challengeId={row.challengeId}
          // 「いま進められること」では、ボタンで答えられる問い（選択肢と照合の値がある）だけ出す。
          questionCount={
            questions.filter((q) => q.challenge_id === row.challengeId).length
          }
          holds={questions.filter(
            (q) => q.challenge_id === row.challengeId && hasOptions(q),
          )}
          onChanged={onChanged}
          onAnswered={onAnswered}
        />
      ) : null}
      {row.kind === "slot" && slotGuide && row.slotId ? (
        <code className="now-command">
          {slotGuide.command.replaceAll("<SLOT-ID>", () => row.slotId ?? "")}
        </code>
      ) : null}
    </li>
  );
}
