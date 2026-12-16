import { useState } from "react";
import type {
  ChallengeImpact,
  Hold,
  ShowCardResponse,
} from "../api/types.gen.ts";
import { CompletionApproval } from "../approve-completion/CompletionApproval.tsx";
import {
  BUTTON_LABELS,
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
import { ImpactTag } from "../parts/ListMarks.tsx";
import { OpenToggle } from "../parts/OpenToggle.tsx";
import { PlanApprovalPanel } from "../parts/PlanApprovalPanel.tsx";
import { SpecDocument } from "../parts/SpecDocument.tsx";
import { Tag } from "../parts/Tag.tsx";
import { useKeptList } from "../parts/keptList.ts";
import { NO_JUDGE_TEXT, WAITING_HEADING } from "../screens/challenge/words.ts";
import {
  CATEGORY_LABELS,
  CATEGORY_TONES,
  categoryOf,
  rejectableOf,
} from "../screens/waiting/words.ts";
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
  onApproved,
  onRejected,
  onPassed,
  onFeedbackActive,
  listed,
}: {
  live: LiveState;
  agentName: string;
  id: string;
  proposal: boolean;
  rejectable: boolean;
  onRejected: () => void;
  onPassed: () => void;
  onApproved: () => void;
  onFeedbackActive: (active: boolean) => void;
  listed: boolean;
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
          onApproved={onApproved}
          onRejected={onRejected}
          onPassed={onPassed}
          onFeedbackActive={onFeedbackActive}
          listed={listed}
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
// 計画の承認は、この場で開いて承認・採用できる。完了確認は、「あなた待ち」の行と同じ承認の部品をここに置く。問いには選択肢のボタンか「対話の欄で答える」を出す。予算の増額などはターミナルのコマンドの案内を出す（この画面で却下・差し戻しできるときは、差し戻しのコマンドを出さない）。
export function Waiting({
  live,
  show,
  agentName,
  workspacePath,
  reload,
  impact,
}: {
  live: LiveState;
  // 承認したときの影響（あなた待ちの一覧と同じ core の値）。計画の承認・完了確認の札の横に出す。
  impact?: ChallengeImpact | null;
  show: ShowCardResponse;
  agentName: string;
  workspacePath: string;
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
  const specDraft = show.challenge.spec_draft;
  const answerState = useHoldAnswer(
    agentName,
    id,
    reload,
    undefined,
    show.challenge.title,
  );
  // 判断を送っている間と ✓ を見せている間は、読み直した内容からその待ちが消えても、同じ場所に写しを出し続ける。
  const [activeActions, setActiveActions] = useState<Record<string, boolean>>(
    {},
  );
  const setActionActive = (a: string) => (on: boolean) =>
    setActiveActions((m) => (m[a] === on ? m : { ...m, [a]: on }));
  const actions = useKeptList(show.card.next_human_actions, (a) => a, [
    ...Object.keys(activeActions).filter((a) => activeActions[a]),
    ...(answerState.activeIds.length > 0 ? ["answer_question"] : []),
  ]);
  const openHolds = show.holds.filter(
    (h) => h.answer === null && h.closed_at === null,
  );
  const questions = useKeptList(
    openQuestionHolds(show),
    (h) => h.hold_id,
    answerState.activeIds,
  );
  const parentDirect =
    !actions.includes("answer_question") &&
    openHolds.some((h) => h.kind === HOLD_KIND_PARENT_DIRECT);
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
      className="detail-judge-waiting"
      aria-label={WAITING_HEADING}
      data-testid="detail-waiting"
    >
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
                  onRejected={reload}
                  onPassed={reload}
                  onApproved={reload}
                  onFeedbackActive={setActionActive(a)}
                  listed={show.card.next_human_actions.includes(a)}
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
                  onFeedbackActive={setActionActive(a)}
                  listed={show.card.next_human_actions.includes(a)}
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
