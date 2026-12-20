import { useLayoutEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { isNotAwaitingError } from "../api/error.ts";
import type {
  ApprovalRequestDifference,
  ApprovalSummary,
  ReleaseOnlyStart,
} from "../api/types.gen.ts";
import { ChatTellButton } from "../chat/ChatTellButton.tsx";
import { planQuestionDraft, proposalRejectDraft } from "../chat/drafts.ts";
import {
  BUTTON_LABELS,
  NO_OPEN_QUESTIONS_TEXT,
  OPEN_QUESTIONS_HEADING,
  PLAN_ANSWER_IN_CHAT_LABEL,
  PLAN_ANSWER_REPLAN_NOTE,
  PLAN_APPROVE_RECOMMENDED_LABEL,
  PROPOSAL_ACTION,
  REQUEST_AS_ASKED_TEXT,
  REQUEST_DIFFERENCE_KIND_LABELS,
  REQUEST_UNCHECKED_TEXT,
  requestDifferencesHeading,
} from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { DETAIL_LINK } from "../screens/waiting/words.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { ErrorText } from "./ErrorText.tsx";
import { Loading } from "./Loading.tsx";
import { OpenQuestionList } from "./OpenQuestionList.tsx";
import { RejectControl } from "./RejectControl.tsx";
import { SENDING_LABEL, isActive } from "./decision.ts";
import { openQuestionsOf, scaleLine, startLine } from "./planSummary.ts";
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
  variant = "summary",
  detailHref,
  readVersion,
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
  // summary: あなた待ちの行の要約（1 行の文・決めてほしいこと・ボタンと詳細へのリンク）。
  // box: 詳細ページの判断の箱（決めてほしいことの件数とボタンだけ。詳細へのリンクは出さない）。
  variant?: "summary" | "box";
  // 要約に添える詳細ページへのリンク（summary のときだけ出す）。
  detailHref?: string;
  // 詳細ページが読んだ最新の計画の版（box のとき）。承認の要約の版と違えば、読んだ内容と違う版を承認させないよう承認を止める。
  readVersion?: number | null;
}) {
  const { result, reload } = useScreenData(
    live,
    agentName,
    (signal) => api.approvalSummary(agentName, id, signal),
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
        variant={variant}
        detailHref={detailHref}
        readVersion={readVersion}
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
      <>
        <ErrorText error={result.error} />
        {variant === "summary" && detailHref ? (
          <a href={detailHref} data-testid="plan-panel-detail-link">
            {DETAIL_LINK}
          </a>
        ) : null}
      </>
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
      variant={variant}
      detailHref={detailHref}
      readVersion={readVersion}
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

// 依頼どおりか、違う点があるか（仕様 1.7）。null（書かれていない）と [] （0 件と書かれている）を混同しない。
function RequestDifferences({
  differences,
}: {
  differences: ApprovalRequestDifference[] | null;
}) {
  if (differences === null)
    return (
      <div
        className="plan-differences plan-differences-attention"
        data-testid="plan-panel-differences"
        data-state="unchecked"
      >
        <p>{REQUEST_UNCHECKED_TEXT}</p>
      </div>
    );
  if (differences.length === 0)
    return (
      <div
        className="plan-differences plan-differences-calm"
        data-testid="plan-panel-differences"
        data-state="as-asked"
      >
        <p>{REQUEST_AS_ASKED_TEXT}</p>
      </div>
    );
  return (
    <div
      className="plan-differences plan-differences-attention"
      data-testid="plan-panel-differences"
      data-state="differs"
    >
      <p>
        <b>{requestDifferencesHeading(differences.length)}</b>
      </p>
      <ul>
        {differences.map((d, i) => (
          // 一覧は書かれた順のまま全部出す。同じ文が並びうるので、番号も鍵に含める。
          <li
            key={`${i}-${d.kind}-${d.text}`}
            data-testid="plan-panel-difference"
          >
            <span className="plan-difference-kind">
              {REQUEST_DIFFERENCE_KIND_LABELS[d.kind] ?? d.kind}
            </span>
            : {d.text}
          </li>
        ))}
      </ul>
    </div>
  );
}

function PanelBody({
  summary,
  heading: Heading,
  variant,
  detailHref,
  readVersion,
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
  variant: "summary" | "box";
  detailHref?: string;
  readVersion?: number | null;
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
  const openQuestions = openQuestionsOf(plan);
  const openCount = openQuestions.length;
  // 提案の行のボタンは、答えが要る問いの有無によらず、いまのまま（問いが 1 つでも付いていれば「対話の欄で伝える」）。
  const anyQuestion =
    plan?.topics.reduce((n, t) => n + t.questions.length, 0) ?? 0;
  const stale =
    variant === "box" &&
    readVersion != null &&
    summary.plan != null &&
    readVersion !== summary.plan.version;
  const recommendedApprove = !proposal && openCount > 0;
  const brief = plan?.brief ?? null;
  return (
    <div className="plan-panel" data-testid="plan-panel">
      {variant === "summary" && proposal ? (
        <>
          <p className="plan-start-line" data-testid="plan-panel-start-line">
            {startLine(plan, proposal)}
          </p>
          {brief !== null ? (
            <p className="plan-brief-text" data-testid="plan-panel-why">
              <b>なぜいま:</b> {brief.why}
            </p>
          ) : null}
          <section
            aria-label={OPEN_QUESTIONS_HEADING}
            data-testid="plan-panel-topics"
          >
            <Heading>{OPEN_QUESTIONS_HEADING}</Heading>
            <OpenQuestionList items={openQuestions} />
          </section>
        </>
      ) : variant === "summary" ? (
        <>
          {plan?.request_summary != null ? (
            <p
              className="plan-request-summary"
              data-testid="plan-panel-request-summary"
            >
              {plan.request_summary}
            </p>
          ) : null}
          <RequestDifferences differences={plan?.request_differences ?? null} />
          <p className="plan-scale-line" data-testid="plan-panel-scale-line">
            {scaleLine(plan)}
          </p>
          {openCount > 0 ? (
            <section
              aria-label={OPEN_QUESTIONS_HEADING}
              data-testid="plan-panel-topics"
            >
              <Heading>{OPEN_QUESTIONS_HEADING}</Heading>
              <OpenQuestionList items={openQuestions} />
            </section>
          ) : null}
        </>
      ) : (
        <p data-testid="plan-panel-question-count">
          {openCount > 0
            ? `${OPEN_QUESTIONS_HEADING} ${openCount} 件`
            : NO_OPEN_QUESTIONS_TEXT}
        </p>
      )}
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
          {stale ? (
            <p role="alert" data-testid="plan-stale">
              {PLAN_UPDATED_TEXT}
            </p>
          ) : null}
          <div className="plan-panel-actions">
            <button
              type="button"
              className="primary"
              data-testid="plan-panel-approve"
              disabled={busy || stale}
              onClick={() => void approve()}
            >
              {sending === "plan_approve" || sending === "proposal_adopt"
                ? SENDING_LABEL
                : proposal
                  ? PROPOSAL_ACTION
                  : recommendedApprove
                    ? PLAN_APPROVE_RECOMMENDED_LABEL
                    : BUTTON_LABELS.plan.approve}
            </button>{" "}
            {recommendedApprove ? (
              <ChatTellButton
                draft={planQuestionDraft(summary.title, id)}
                testId="answer-in-chat"
                label={PLAN_ANSWER_IN_CHAT_LABEL}
              />
            ) : proposal && anyQuestion > 0 ? (
              <ChatTellButton
                draft={planQuestionDraft(summary.title, id)}
                testId="answer-in-chat"
              />
            ) : null}
            {variant === "summary" && detailHref ? (
              <>
                {" "}
                <a href={detailHref} data-testid="plan-panel-detail-link">
                  {DETAIL_LINK}
                </a>
              </>
            ) : null}
          </div>
          {recommendedApprove ? (
            <p className="hint" data-testid="plan-panel-replan-note">
              {PLAN_ANSWER_REPLAN_NOTE}
            </p>
          ) : null}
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
