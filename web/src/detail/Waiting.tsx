import { useState } from "react";
import type {
  ChallengeImpact,
  Hold,
  ReleaseOnlyStart,
  ShowCardResponse,
} from "../api/types.gen.ts";
import {
  ApprovedNote,
  type ApprovedResult,
  CompletionApproval,
} from "../approve-completion/CompletionApproval.tsx";
import { ChatTellButton } from "../chat/ChatTellButton.tsx";
import {
  budgetDraft,
  holdQuestionDraft,
  operationDraft,
  questionTitleOf,
  taskHoldQuestionDraft,
} from "../chat/drafts.ts";
import {
  BUTTON_LABELS,
  HOLD_KIND_PARENT_DIRECT,
  OPERATION_KIND_LABELS,
  PARENT_DIRECT_HOLD_NOTE,
  PROPOSAL_ACTION,
  label,
} from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { ClampedText } from "../parts/ClampedText.tsx";
import { HoldAnswer } from "../parts/HoldAnswer.tsx";
import {
  HoldAnswerNotices,
  SupervisorNote,
  useHoldAnswer,
} from "../parts/HoldOptions.tsx";
import { ImpactTag } from "../parts/ListMarks.tsx";
import { OpenToggle } from "../parts/OpenToggle.tsx";
import { PlanApprovalPanel } from "../parts/PlanApprovalPanel.tsx";
import { SpecDocument } from "../parts/SpecDocument.tsx";
import { Tag } from "../parts/Tag.tsx";
import { NO_JUDGE_TEXT, WAITING_HEADING } from "../screens/challenge/words.ts";
import {
  CATEGORY_LABELS,
  CATEGORY_TONES,
  categoryOf,
  rejectInChatOf,
  rejectableOf,
} from "../screens/waiting/words.ts";
import { CycleStartLine } from "../shell/CycleStartLine.tsx";
import { ReleaseOnlyLine } from "../shell/ReleaseOnlyLine.tsx";
import { hrefOf } from "../shell/route.ts";
import { WAITING_LABELS, waitingKindsOfActions } from "../shell/waiting.ts";
import { SliceSplitHold } from "./SliceSplitHold.tsx";
import { SpecDraftHold } from "./SpecDraftHold.tsx";
import { canOpenSpec, specDocumentKey } from "./specLocation.ts";

// 計画の承認・提案の採用の部品。開いたときだけ承認の要約を読む（詳細を開いただけでは読まない）。
function OpenPlanPanel({
  live,
  agentName,
  id,
  proposal,
  rejectable,
  rejectInChat,
  onApproved,
  onRejected,
  onPassed,
}: {
  live: LiveState;
  agentName: string;
  id: string;
  proposal: boolean;
  rejectable: boolean;
  rejectInChat: boolean;
  onRejected: (title: string, cycle: string) => void;
  onPassed: (title: string) => void;
  onApproved: (
    title: string,
    cycle: string,
    releaseOnly?: ReleaseOnlyStart | null,
  ) => void;
}) {
  const [open, setOpen] = useState(false);
  return (
    <div data-testid="detail-plan-panel">
      <OpenToggle
        data-testid="detail-plan-panel-toggle"
        open={open}
        openLabel="計画を開いて確かめる"
        onToggle={() => setOpen((o) => !o)}
      />
      {open ? (
        <PlanApprovalPanel
          live={live}
          agentName={agentName}
          id={id}
          proposal={proposal}
          rejectable={rejectable}
          rejectInChat={rejectInChat}
          onApproved={onApproved}
          onRejected={onRejected}
          onPassed={onPassed}
        />
      ) : null}
    </div>
  );
}

// 種類の札（あなた待ちの行と同じ塗りの札）。完了確認・問い・計画の承認・提案は 4 区分の語、ほかは種類の語（shell/waiting.ts）。
// 知らないコードは生のコードを無色の札で出す。
function KindTag({ action, proposal }: { action: string; proposal: boolean }) {
  const k = waitingKindsOfActions([action])[0];
  if (!k)
    return (
      <Tag fill className="detail-judge-kind">
        {action}
      </Tag>
    );
  const category = categoryOf({ kind: k, proposal });
  return (
    <Tag fill tone={CATEGORY_TONES[category]} className="detail-judge-kind">
      {category === "other" ? WAITING_LABELS[k] : CATEGORY_LABELS[category]}
    </Tag>
  );
}

// 親の保留は、core がカードに回答操作を出した時点で問いに含める。
const openQuestionHolds = (show: ShowCardResponse): Hold[] =>
  show.holds.filter(
    (h) =>
      h.answer === null &&
      h.closed_at === null &&
      (h.kind !== HOLD_KIND_PARENT_DIRECT ||
        show.card.next_human_actions.includes("answer_question")),
  );

// 保留の理由の値（core の閉集合のうち、仕様の下書きの問いを出し分ける値）。
const HOLD_REASON_QUESTION = "spec_question";

// この区画が下書きづくりの保留の所を出すか。出すなら、仕様の文書を開く口はその所に置く。
export function showsSpecDraftHold(show: ShowCardResponse): boolean {
  const holdId = show.challenge.spec_draft?.hold_id ?? null;
  return (
    holdId !== null &&
    show.card.next_human_actions.includes("answer_question") &&
    openQuestionHolds(show).some((h) => h.hold_id === holdId)
  );
}

// あなたを待っているもの。next_human_actions ごとに出す。課題の詳細の頭の判断の箱（ChallengeDetail）の中に置き、自分では箱を持たない。
// 計画の承認は、この場で開いて承認・採用できる。完了確認は、「あなた待ち」の行と同じ承認の部品をここに置く。問いには選択肢のボタンと、ボタンで答えきれない問いの「対話の欄で伝える」を出す。予算の増額・不可逆操作の承認も「対話の欄で伝える」で渡す（コマンドの案内は出さない）。
export function Waiting({
  live,
  show,
  agentName,
  reload,
  impact,
}: {
  live: LiveState;
  // 承認したときの影響（あなた待ちの一覧と同じ core の値）。計画の承認・完了確認の札の横に出す。
  impact?: ChallengeImpact | null;
  show: ShowCardResponse;
  agentName: string;
  reload: () => void;
}) {
  const id = show.challenge.id;
  // 計画の承認待ちのうち提案（状況の応答の proposal）は、同じ操作を「採用」の語で出す（「あなた待ち」の行と同じ決め方）。
  const entry = live.needsHuman?.workspaces
    .find((w) => w.name === agentName)
    ?.needs_human.challenges.find((c) => c.id === id);
  const proposal =
    categoryOf({ kind: "plan_approval", proposal: entry?.proposal }) ===
    "proposal";
  // 提案かどうかが分からない間は、却下を出さない。提案は出どころが改修の提案のときだけ出す。
  const rejectable =
    entry !== undefined &&
    rejectableOf({
      kind: "plan_approval",
      proposal: entry.proposal,
      source: entry.source,
    });
  // 却下した結果は、却下の後に計画の承認の項目が外れても残す。
  const [rejectedPlan, setRejectedPlan] = useState<{
    title: string;
    cycle: string;
  } | null>(null);
  // 見送った結果も、計画の承認の項目が外れた後に残す。
  const [passedPlan, setPassedPlan] = useState<string | null>(null);
  const [approved, setApproved] = useState<ApprovedResult | null>(null);
  // 承認した結果も、承認の後に項目が外れても残す（語は承認した時点のもの）。
  const [approvedPlan, setApprovedPlan] = useState<{
    action: string;
    title: string;
    cycle: string;
    releaseOnly?: ReleaseOnlyStart | null;
  } | null>(null);
  const specDraft = show.challenge.spec_draft;
  const answerState = useHoldAnswer(agentName, id, reload);
  const actions = show.card.next_human_actions;
  const openHolds = show.holds.filter(
    (h) => h.answer === null && h.closed_at === null,
  );
  const questions = openQuestionHolds(show);
  const parentDirect =
    !actions.includes("answer_question") &&
    openHolds.some((h) => h.kind === HOLD_KIND_PARENT_DIRECT);
  const challengeTitle = show.challenge.title;
  const titleOf = (holdId: string) =>
    questionTitleOf(live.questions, agentName, id, holdId);
  const pendingOperations = show.operations.filter(
    (o) => o.state === "pending" && o.approvable,
  );
  const taskTitle = (taskId: string): string =>
    show.tasks.find((t) => t.id === taskId)?.title ??
    show.tree.tasks.find((t) => t.id === taskId)?.title ??
    taskId;

  return (
    <section
      className="detail-judge-waiting"
      aria-label={WAITING_HEADING}
      data-testid="detail-waiting"
    >
      {approved ? <ApprovedNote result={approved} /> : null}
      {approvedPlan ? (
        <output data-testid="detail-plan-approved">
          「{approvedPlan.title}」を{approvedPlan.action}しました。
          <CycleStartLine reason={approvedPlan.cycle} />
          <ReleaseOnlyLine release={approvedPlan.releaseOnly} />
        </output>
      ) : null}
      {rejectedPlan ? (
        <output data-testid="detail-plan-rejected">
          「{rejectedPlan.title}」の計画を却下しました。
          <CycleStartLine reason={rejectedPlan.cycle} />
        </output>
      ) : null}
      {passedPlan !== null ? (
        <output data-testid="detail-plan-passed">
          「{passedPlan}」を見送りました。
        </output>
      ) : null}
      {actions.length === 0 ? <p>{NO_JUDGE_TEXT}</p> : null}
      {parentDirect ? (
        <p data-testid="parent-direct">{PARENT_DIRECT_HOLD_NOTE}</p>
      ) : null}
      <ul className="detail-judge-items">
        {actions.map((a) => (
          <li key={a} data-action={a}>
            <KindTag action={a} proposal={proposal} />
            {a === "approve_plan" || a === "approve_completion" ? (
              <ImpactTag impact={impact} />
            ) : null}
            {a === "approve_plan" ? (
              <>
                <OpenPlanPanel
                  live={live}
                  agentName={agentName}
                  id={id}
                  proposal={proposal}
                  rejectable={rejectable}
                  rejectInChat={rejectInChatOf({
                    kind: "plan_approval",
                    proposal: entry?.proposal,
                    source: entry?.source,
                  })}
                  onRejected={(title, cycle) => {
                    setRejectedPlan({ title, cycle });
                    reload();
                  }}
                  onPassed={(title) => {
                    setPassedPlan(title);
                    reload();
                  }}
                  onApproved={(title, cycle, releaseOnly) => {
                    setApprovedPlan({
                      action: proposal ? PROPOSAL_ACTION : "承認",
                      title,
                      cycle,
                      releaseOnly,
                    });
                    reload();
                  }}
                />
              </>
            ) : null}
            {a === "approve_completion" ? (
              <>
                <CompletionApproval
                  live={live}
                  agentName={agentName}
                  id={id}
                  show={show}
                  onReload={reload}
                  onResult={setApproved}
                  showBudget={false}
                />
              </>
            ) : null}
            {a === "answer_question"
              ? questions.map((h) => (
                  <div key={h.hold_id} className="detail-question">
                    <p data-testid="hold-id">保留: {h.hold_id}</p>
                    <SupervisorNote
                      findings={h.supervisor_findings}
                      recommendation={h.supervisor_recommendation}
                    />
                    <div data-testid="hold-question">
                      <ClampedText resetKey={h.question}>
                        <Markdown text={h.question} />
                      </ClampedText>
                    </div>
                    {h.task_id !== null ? (
                      <p>
                        タスク:{" "}
                        <a
                          href={hrefOf({
                            kind: "task",
                            name: agentName,
                            id,
                            taskId: h.task_id,
                          })}
                        >
                          {taskTitle(h.task_id)}
                        </a>
                      </p>
                    ) : (
                      <p data-testid="hold-scope">課題全体を止めています</p>
                    )}
                    {specDraft !== null && specDraft.hold_id === h.hold_id ? (
                      <SpecDraftHold
                        draft={specDraft}
                        challengeId={id}
                        challengeTitle={challengeTitle}
                        holdId={h.hold_id}
                        specDocument={
                          canOpenSpec(show.challenge) ? (
                            <SpecDocument
                              key={specDocumentKey(agentName, show.challenge)}
                              agentName={agentName}
                              challengeId={id}
                            />
                          ) : null
                        }
                      />
                    ) : null}
                    {show.slice_split?.hold_id === h.hold_id ? (
                      <SliceSplitHold split={show.slice_split} />
                    ) : null}
                    <HoldAnswer
                      hold={h}
                      state={answerState}
                      showNote={false}
                      draft={
                        h.task_id !== null
                          ? taskHoldQuestionDraft(
                              challengeTitle,
                              id,
                              show.tasks.find((t) => t.id === h.task_id)
                                ?.title ??
                                show.tree.tasks.find((t) => t.id === h.task_id)
                                  ?.title,
                              h.task_id,
                              h.hold_id,
                              titleOf(h.hold_id),
                              h.question,
                            )
                          : holdQuestionDraft(
                              challengeTitle,
                              id,
                              h.hold_id,
                              titleOf(h.hold_id),
                              h.question,
                            )
                      }
                      hideTell={
                        specDraft !== null &&
                        specDraft.hold_id === h.hold_id &&
                        specDraft.hold_reason === HOLD_REASON_QUESTION
                      }
                    />
                  </div>
                ))
              : null}
            {a === "approve_operation"
              ? pendingOperations.map((o) => (
                  <div
                    key={o.id}
                    className="detail-operation"
                    data-testid="detail-operation"
                    data-operation={o.id}
                  >
                    <p>
                      {label(OPERATION_KIND_LABELS, o.kind)}:{" "}
                      <ClampedText text={o.summary} />
                    </p>
                    <ChatTellButton
                      draft={operationDraft(
                        challengeTitle,
                        id,
                        o.summary,
                        o.id,
                      )}
                      subject={o.id}
                      testId="operation-tell"
                    />
                  </div>
                ))
              : null}
            {a === "increase_budget" ? (
              <ChatTellButton
                draft={budgetDraft(challengeTitle, id)}
                testId="budget-tell"
              />
            ) : null}
          </li>
        ))}
      </ul>
      <HoldAnswerNotices state={answerState} />
    </section>
  );
}
