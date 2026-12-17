import { useLayoutEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { isNotAwaitingError } from "../api/error.ts";
import type { ApprovalSummary, ReleaseOnlyStart } from "../api/types.gen.ts";
import { ChatTellButton } from "../chat/ChatTellButton.tsx";
import { planQuestionDraft, proposalRejectDraft } from "../chat/drafts.ts";
import {
  BUDGET_UNSET_TEXT,
  BUTTON_LABELS,
  PROPOSAL_ACTION,
} from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { hrefOf } from "../shell/route.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { TaskTree } from "../tree/TaskTree.tsx";
import { formatUsd } from "../usd.ts";
import { ErrorText } from "./ErrorText.tsx";
import { Loading } from "./Loading.tsx";
import { PlanTaskFlows } from "./PlanTaskFlows.tsx";
import { PlanTopicView } from "./PlanTopicView.tsx";
import { RejectControl } from "./RejectControl.tsx";
import { SpecAnswerList } from "./SpecAnswers.tsx";
import { SENDING_LABEL, isActive } from "./decision.ts";
import {
  CONFLICT_TEXT,
  PASS_CONFLICT_TEXT,
  PLAN_UPDATED_TEXT,
  REJECT_CONFLICT_TEXT,
  usePlanApprove,
  usePlanUpdated,
} from "./usePlanApprove.ts";

export const PLAN_REJECT_REASON_LABEL = "却下の理由";
export const PROPOSAL_PASS_TEXT = "見送り";
export const PASS_REASON_LABEL = "見送りの理由（任意）";
// 取り込み元の対応がある課題に出す、取り込み元の Issue を PR が閉じるかの文（CLI の承認の要約と同じ文。internal/view の SourceIssueScopeLine）。
export const SOURCE_SCOPE_PARTIAL_TEXT =
  "一部だけ（PR は Refs で参照するだけで、Issue を閉じない。閉じるかは人が決める）";
export const SOURCE_SCOPE_WHOLE_TEXT =
  "全部（PR が反映先へ入ると Issue が閉じる）";
export const PANEL_NOT_AWAITING_TEXT =
  "この課題は、計画の承認待ちではありません。";

// 計画の承認・却下・提案の採用と見送りの部品。「あなた待ち」の行と課題の詳細の頭で同じものを使う。
// 要約の API の版を見せた中身と一緒に承認の口へ送る。提案の行では同じ操作を「採用」の語で出す。
// 計画の論点への答えは画面から受けられないので、問いがあるときは「対話の欄で伝える」を出す。
export function PlanApprovalPanel({
  live,
  agentName,
  id,
  proposal,
  rejectable,
  rejectInChat = false,
  onStart,
  onApproved,
  onRejected,
  onPassed,
  onFeedbackActive,
  listed = true,
  heading = "h4",
}: {
  live: LiveState;
  agentName: string;
  id: string;
  proposal: boolean;
  // 却下を出すか。Issue から来た提案の行（と、提案かどうかが分からない間）は出さない。改修の提案の行は出す。
  rejectable: boolean;
  // 画面に却下のボタンが無い提案（出どころが読めていて、改修の提案でないもの）に「対話の欄で伝える」を出すか。
  rejectInChat?: boolean;
  onStart?: () => void;
  onApproved?: (
    title: string,
    cycle: string,
    releaseOnly?: ReleaseOnlyStart | null,
  ) => void;
  onRejected?: (title: string, cycle: string) => void;
  onPassed?: (title: string) => void;
  // 送っている間と ✓ を見せている間（その間は読み直しで中身が消えても、同じ場所に写しを出し続ける）を親へ知らせる。
  onFeedbackActive?: (active: boolean) => void;
  // 親の最新の内容にも、この待ちがあるか（無いときの失敗は右下の知らせに出す）。
  listed?: boolean;
  // 見出しの段。あなた待ちの行は画面の見出し（h2）の直下に並ぶので h3、課題の詳細の節の中では h4。
  heading?: "h3" | "h4";
}) {
  const { result, reload } = useScreenData(
    live,
    agentName,
    () => api.approvalSummary(agentName, id),
    [id],
  );
  const shownVersion =
    result.state === "ready" && result.data.approval.kind === "plan"
      ? result.data.approval.version
      : null;
  const { updated, clear } = usePlanUpdated(shownVersion);
  // 押した判断の部品の写し。送っている間と ✓ の間は、読み直した内容にこの待ちが無くても写しを出し続ける。
  const [active, setActive] = useState(false);
  const kept = useRef<{
    summary: ApprovalSummary;
    proposal: boolean;
    rejectable: boolean;
    rejectInChat: boolean;
  } | null>(null);
  const livePresent =
    result.state === "ready" && result.data.approval.kind === "plan";
  if (!active && livePresent && result.state === "ready")
    kept.current = {
      summary: result.data.approval,
      proposal,
      rejectable,
      rejectInChat,
    };
  const presentRef = useRef(true);
  presentRef.current = livePresent && listed;
  const activeChanged = (a: boolean) => {
    setActive(a);
    onFeedbackActive?.(a);
  };
  if (active && kept.current !== null) {
    return (
      <PanelBody
        summary={kept.current.summary}
        heading={heading}
        agentName={agentName}
        id={id}
        proposal={kept.current.proposal}
        rejectable={kept.current.rejectable}
        rejectInChat={kept.current.rejectInChat}
        present={() => presentRef.current}
        onRejected={onRejected}
        onPassed={onPassed}
        reload={reload}
        updated={updated}
        onApproveStart={() => {
          clear();
          onStart?.();
        }}
        onApproved={onApproved ?? (() => {})}
        onActive={activeChanged}
      />
    );
  }
  if (result.state === "loading") return <Loading />;
  if (result.state === "error") {
    return isNotAwaitingError(result.error) ? (
      <p data-testid="panel-not-awaiting">{PANEL_NOT_AWAITING_TEXT}</p>
    ) : (
      <ErrorText error={result.error} />
    );
  }
  const summary = result.data.approval;
  if (summary.kind !== "plan") {
    return <p data-testid="panel-not-awaiting">{PANEL_NOT_AWAITING_TEXT}</p>;
  }
  return (
    <PanelBody
      summary={summary}
      heading={heading}
      agentName={agentName}
      id={id}
      proposal={proposal}
      rejectable={rejectable}
      rejectInChat={rejectInChat}
      present={() => presentRef.current}
      onRejected={onRejected}
      onPassed={onPassed}
      reload={reload}
      updated={updated}
      onApproveStart={() => {
        clear();
        onStart?.();
      }}
      onApproved={onApproved ?? (() => {})}
      onActive={activeChanged}
    />
  );
}

function PanelBody({
  summary,
  heading: Heading,
  agentName,
  id,
  proposal,
  rejectable,
  rejectInChat,
  present,
  onRejected,
  onPassed,
  reload,
  updated,
  onApproveStart,
  onApproved,
  onActive,
}: {
  summary: ApprovalSummary;
  heading: "h3" | "h4";
  agentName: string;
  id: string;
  proposal: boolean;
  rejectable: boolean;
  rejectInChat: boolean;
  present: () => boolean;
  onRejected?: (title: string, cycle: string) => void;
  onPassed?: (title: string) => void;
  reload: () => void;
  updated: boolean;
  onApproveStart: () => void;
  onApproved: (
    title: string,
    cycle: string,
    releaseOnly?: ReleaseOnlyStart | null,
  ) => void;
  onActive: (active: boolean) => void;
}) {
  const { busy, phase, notice, gone, approve, reject, pass } = usePlanApprove({
    agentName,
    id,
    title: summary.title,
    version: summary.version,
    snapshot: summary,
    proposal,
    reload,
    present,
    onApproveStart,
    onApproved,
    onRejected,
    onPassed,
  });
  const activeNow = isActive(phase);
  // 親が写しを出し続けるかを、描画の前に知らせる（✓ の後に一瞬、ボタンが戻って見えないように）。
  const onActiveRef = useRef(onActive);
  onActiveRef.current = onActive;
  useLayoutEffect(() => {
    onActiveRef.current(activeNow);
  }, [activeNow]);
  useLayoutEffect(() => () => onActiveRef.current(false), []);
  if (gone) {
    return <p data-testid="panel-not-awaiting">{PANEL_NOT_AWAITING_TEXT}</p>;
  }
  const sending = phase.kind === "sending" ? phase.op : null;
  const plan = summary.plan;
  const questionCount =
    plan?.topics.reduce((n, t) => n + t.questions.length, 0) ?? 0;
  const brief = plan?.brief ?? null;
  // 承認の本文が無い計画では、要旨（無ければ計画の本文）を代わりに出す。
  const body = plan?.summary ?? plan?.body ?? null;
  return (
    <div className="plan-panel" data-testid="plan-panel">
      {brief !== null ? (
        <section aria-label="承認の本文" data-testid="plan-panel-brief">
          <Heading>何を・どこまで</Heading>
          <p className="plan-brief-text">{brief.what}</p>
          <Heading>なぜいま</Heading>
          <p className="plan-brief-text">{brief.why}</p>
        </section>
      ) : body !== null ? (
        <section aria-label="計画の要旨" data-testid="plan-panel-summary">
          <Markdown text={body} />
        </section>
      ) : null}
      {plan ? (
        <p data-testid="plan-panel-budget">
          費用の上限{" "}
          {plan.budget_limit_usd !== null
            ? formatUsd(plan.budget_limit_usd)
            : BUDGET_UNSET_TEXT}
        </p>
      ) : null}
      {plan ? (
        <p data-testid="plan-panel-estimate">
          費用の見込み{" "}
          {plan.budget_usd !== null
            ? formatUsd(plan.budget_usd)
            : BUDGET_UNSET_TEXT}
        </p>
      ) : null}
      {plan && plan.budget_limit_reason !== null ? (
        <p data-testid="plan-panel-limit-reason">
          上限の理由: {plan.budget_limit_reason}
        </p>
      ) : null}
      {plan?.issue_repo ? (
        <p data-testid="plan-panel-issue-repo">
          Issue 作成先: {plan.issue_repo}
        </p>
      ) : null}
      {plan?.has_source_binding ? (
        <p data-testid="plan-panel-source-scope">
          取り込み元の Issue:{" "}
          {plan.source_issue_scope === "partial"
            ? SOURCE_SCOPE_PARTIAL_TEXT
            : SOURCE_SCOPE_WHOLE_TEXT}
        </p>
      ) : null}
      {plan && plan.tasks.length > 0 ? (
        <section aria-label="計画のタスク" data-testid="plan-panel-tasks">
          <Heading>計画のタスク（{plan.tasks.length}）</Heading>
          {/* 承認の前はタスクの ID が無いので、箱は押せない */}
          <TaskTree tasks={plan.tasks} />
        </section>
      ) : null}
      {plan ? <PlanTaskFlows tasks={plan.tasks} heading={Heading} /> : null}
      {summary.spec_draft_answers.length > 0 ? (
        <section
          aria-label="下書きづくりで答えた問い"
          data-testid="plan-panel-spec-answers"
        >
          <Heading>下書きづくりで答えた問い</Heading>
          <SpecAnswerList answers={summary.spec_draft_answers} showBy />
        </section>
      ) : null}
      {plan && plan.topics.length > 0 ? (
        <section aria-label="決めてほしいこと" data-testid="plan-panel-topics">
          <Heading>決めてほしいこと</Heading>
          {plan.topics.map((t, i) => (
            <PlanTopicView key={`${i}:${t.title}`} topic={t} />
          ))}
        </section>
      ) : null}
      {phase.kind === "accepted" ? (
        <p className="decision-accepted" data-testid="decision-accepted">
          {phase.text}
        </p>
      ) : (
        <>
          {updated &&
          notice !== CONFLICT_TEXT &&
          notice !== REJECT_CONFLICT_TEXT &&
          notice !== PASS_CONFLICT_TEXT ? (
            <p role="alert" data-testid="plan-updated">
              {PLAN_UPDATED_TEXT}
            </p>
          ) : null}
          <div className="plan-panel-actions">
            <button
              type="button"
              className="primary"
              data-testid="plan-panel-approve"
              disabled={busy}
              onClick={() => void approve()}
            >
              {sending === "plan_approve" || sending === "proposal_adopt"
                ? SENDING_LABEL
                : proposal
                  ? PROPOSAL_ACTION
                  : BUTTON_LABELS.plan.approve}
            </button>{" "}
            {questionCount > 0 ? (
              <ChatTellButton
                draft={planQuestionDraft(summary.title, id)}
                testId="answer-in-chat"
              />
            ) : null}{" "}
            <a
              href={hrefOf({
                kind: "challenge",
                name: agentName,
                id,
                view: "plan",
              })}
            >
              計画を見る
            </a>
          </div>
          {rejectable ? (
            <RejectControl
              label={BUTTON_LABELS.plan.reject}
              reasonLabel={PLAN_REJECT_REASON_LABEL}
              busy={busy}
              sending={sending === "plan_reject"}
              onReject={(reason) => void reject(reason)}
            />
          ) : null}
          {rejectInChat ? (
            <ChatTellButton
              draft={proposalRejectDraft(summary.title, id)}
              subject="この提案"
              testId="reject-in-chat"
            />
          ) : null}
          {proposal ? (
            <RejectControl
              label={PROPOSAL_PASS_TEXT}
              reasonLabel={PASS_REASON_LABEL}
              reasonOptional
              testId="pass-control"
              busy={busy}
              sending={sending === "proposal_pass"}
              onReject={(reason) => void pass(reason)}
            />
          ) : null}
        </>
      )}
      {notice ? <ErrorText error={notice} /> : null}
    </div>
  );
}
