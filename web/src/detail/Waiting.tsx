import { useState } from "react";
import type {
  Hold,
  ReleaseOnlyStart,
  ShowCardResponse,
} from "../api/types.gen.ts";
import {
  ApprovedNote,
  type ApprovedResult,
  CompletionApproval,
} from "../approve-completion/CompletionApproval.tsx";
import {
  BUTTON_LABELS,
  CLOSE_LABEL,
  HOLD_KIND_PARENT_DIRECT,
  PARENT_DIRECT_HOLD_NOTE,
  PROPOSAL_ACTION,
} from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { ApprovalGuide } from "../parts/ApprovalGuide.tsx";
import { ClampedText } from "../parts/ClampedText.tsx";
import { HoldAnswer } from "../parts/HoldAnswer.tsx";
import {
  HoldAnswerNotices,
  SupervisorNote,
  hasOptions,
  useHoldAnswer,
} from "../parts/HoldOptions.tsx";
import { PlanApprovalPanel } from "../parts/PlanApprovalPanel.tsx";
import { SpecDocument } from "../parts/SpecDocument.tsx";
import { WAITING_HEADING } from "../screens/challenge/words.ts";
import { categoryOf } from "../screens/waiting/words.ts";
import { CycleStartLine } from "../shell/CycleStartLine.tsx";
import { ReleaseOnlyLine } from "../shell/ReleaseOnlyLine.tsx";
import { hrefOf } from "../shell/route.ts";
import {
  NO_WAITING_TEXT,
  WAITING_LABELS,
  waitingKindsOfActions,
} from "../shell/waiting.ts";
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
  onApproved,
  onRejected,
  onPassed,
}: {
  live: LiveState;
  agentName: string;
  id: string;
  proposal: boolean;
  rejectable: boolean;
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
      <button
        type="button"
        data-testid="detail-plan-panel-toggle"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
      >
        {open ? CLOSE_LABEL : "計画を開いて確かめる"}
      </button>
      {open ? (
        <PlanApprovalPanel
          live={live}
          agentName={agentName}
          id={id}
          proposal={proposal}
          rejectable={rejectable}
          onApproved={onApproved}
          onRejected={onRejected}
          onPassed={onPassed}
        />
      ) : null}
    </div>
  );
}

// 種類の語は課題の画面と同じ（shell/waiting.ts）。知らないコードは生のコードを出す。
const waitingLabel = (a: string): string => {
  const k = waitingKindsOfActions([a])[0];
  return k ? WAITING_LABELS[k] : a;
};

// 答えを待っている問いの保留（種類が親が直接行うの保留は、問いに数えない）。
const openQuestionHolds = (show: ShowCardResponse): Hold[] =>
  show.holds.filter(
    (h) =>
      h.answer === null &&
      h.closed_at === null &&
      h.kind !== HOLD_KIND_PARENT_DIRECT,
  );

// この区画が下書きづくりの保留の所を出すか。出すなら、仕様の文書を開く口はその所に置く。
export function showsSpecDraftHold(show: ShowCardResponse): boolean {
  const holdId = show.challenge.spec_draft?.hold_id ?? null;
  return (
    holdId !== null &&
    show.card.next_human_actions.includes("answer_question") &&
    openQuestionHolds(show).some((h) => h.hold_id === holdId)
  );
}

// あなたを待っているもの。next_human_actions ごとに出す。
// 計画の承認は、この場で開いて承認・採用できる。完了確認は、承認の画面へのリンクに加えて、同じ承認の部品をここに置く。問いには選択肢のボタンか「対話の欄で答える」を出す。予算の増額などはターミナルのコマンドの案内を出す（この画面で却下・差し戻しできるときは、差し戻しのコマンドを出さない）。
export function Waiting({
  live,
  show,
  agentName,
  workspacePath,
  reload,
}: {
  live: LiveState;
  show: ShowCardResponse;
  agentName: string;
  workspacePath: string;
  reload: () => void;
}) {
  const id = show.challenge.id;
  // 計画の承認待ちのうち Issue から取り込んだものは「提案」で、同じ操作を「採用」の語で出す（「あなた待ち」の行と同じ決め方）。
  const entry = live.needsHuman?.workspaces
    .find((w) => w.name === agentName)
    ?.needs_human.challenges.find((c) => c.id === id);
  const proposal =
    categoryOf({ kind: "plan_approval", source: entry?.source }) === "proposal";
  // 提案かどうかが分からない間は、却下を出さない。
  const rejectable = entry !== undefined && !proposal;
  // 却下した結果は、却下の後に計画の承認の項目が外れても残す。
  const [rejectedPlan, setRejectedPlan] = useState<{
    title: string;
    cycle: string;
  } | null>(null);
  // 見送った結果も、計画の承認の項目が外れた後に残す。
  const [passedPlan, setPassedPlan] = useState<string | null>(null);
  const [approved, setApproved] = useState<ApprovedResult | null>(null);
  const [approvedPlan, setApprovedPlan] = useState<{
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
  const parentDirect = openHolds.some(
    (h) => h.kind === HOLD_KIND_PARENT_DIRECT,
  );
  // 開いている問いがすべてボタンで答えられるなら、ターミナルの回答の案内は出さない（タスクの詳細と同じ）。
  const guideActions =
    questions.length > 0 && questions.every((h) => hasOptions(h))
      ? actions.filter((a) => a !== "answer_question")
      : actions;
  const taskTitle = (taskId: string): string =>
    show.tasks.find((t) => t.id === taskId)?.title ??
    show.tree.tasks.find((t) => t.id === taskId)?.title ??
    taskId;

  return (
    <section
      className="detail-waiting"
      aria-label={WAITING_HEADING}
      data-testid="detail-waiting"
    >
      <h3>{WAITING_HEADING}</h3>
      {approved ? <ApprovedNote result={approved} /> : null}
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
      {actions.length === 0 ? <p>{NO_WAITING_TEXT}</p> : null}
      {parentDirect ? (
        <p data-testid="parent-direct">{PARENT_DIRECT_HOLD_NOTE}</p>
      ) : null}
      <ul>
        {actions.map((a) => (
          <li key={a} data-action={a}>
            <b>{waitingLabel(a)}</b>
            {a === "approve_plan" ? (
              <>
                {" "}
                <a
                  href={hrefOf({ kind: "approve_plan", name: agentName, id })}
                  data-testid="plan-approval-link"
                >
                  計画の承認の画面を開く
                </a>
                <OpenPlanPanel
                  live={live}
                  agentName={agentName}
                  id={id}
                  proposal={proposal}
                  rejectable={rejectable}
                  onRejected={(title, cycle) => {
                    setRejectedPlan({ title, cycle });
                    reload();
                  }}
                  onPassed={(title) => {
                    setPassedPlan(title);
                    reload();
                  }}
                  onApproved={(title, cycle, releaseOnly) => {
                    setApprovedPlan({ title, cycle, releaseOnly });
                    reload();
                  }}
                />
                {approvedPlan ? (
                  <output data-testid="detail-plan-approved">
                    「{approvedPlan.title}」を
                    {proposal ? PROPOSAL_ACTION : BUTTON_LABELS.plan.approve}
                    しました。
                    <CycleStartLine reason={approvedPlan.cycle} />
                    <ReleaseOnlyLine release={approvedPlan.releaseOnly} />
                  </output>
                ) : null}
              </>
            ) : null}
            {a === "approve_completion" ? (
              <>
                {" "}
                <a
                  href={hrefOf({
                    kind: "approve_completion",
                    name: agentName,
                    id,
                  })}
                  data-testid="completion-approval-link"
                >
                  完了確認の画面を開く
                </a>
                <CompletionApproval
                  live={live}
                  agentName={agentName}
                  id={id}
                  show={show}
                  onReload={reload}
                  onResult={setApproved}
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
                        workspacePath={workspacePath}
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
                    <HoldAnswer hold={h} state={answerState} showNote={false} />
                  </div>
                ))
              : null}
          </li>
        ))}
      </ul>
      <HoldAnswerNotices state={answerState} />
      <ApprovalGuide
        challengeId={id}
        actions={guideActions}
        workspacePath={workspacePath}
        openHoldIds={questions
          .filter((h) => !hasOptions(h))
          .map((h) => h.hold_id)}
        needsHold={openHolds.length >= 2}
        rejectOnScreen={
          actions.includes("approve_completion") ||
          (actions.includes("approve_plan") && rejectable)
        }
      />
    </section>
  );
}
