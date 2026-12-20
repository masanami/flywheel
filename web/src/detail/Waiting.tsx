import { useRef, useState } from "react";
import type {
  ChallengeImpact,
  Hold,
  ShowCardResponse,
} from "../api/types.gen.ts";
import { CompletionApproval } from "../approve-completion/CompletionApproval.tsx";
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
import { AnswerBlock } from "../parts/ExplainedHold.tsx";
import {
  HoldAnswerNotices,
  SupervisorNote,
  useHoldAnswer,
} from "../parts/HoldOptions.tsx";
import { ImpactTag } from "../parts/ListMarks.tsx";
import { PlanApprovalPanel } from "../parts/PlanApprovalPanel.tsx";
import { SpecDocument } from "../parts/SpecDocument.tsx";
import { SpecDraftHoldBody } from "../parts/SpecDraftHoldBody.tsx";
import { Tag } from "../parts/Tag.tsx";
import { hasExplanation } from "../parts/explanation.ts";
import { useKeptList } from "../parts/keptList.ts";
import { useSpecSelections } from "../parts/specSelection.ts";
import { NO_JUDGE_TEXT, WAITING_HEADING } from "../screens/challenge/words.ts";
import {
  CATEGORY_LABELS,
  CATEGORY_TONES,
  categoryOf,
  rejectInChatOf,
  rejectableOf,
} from "../screens/waiting/words.ts";
import { hrefOf } from "../shell/route.ts";
import { WAITING_LABELS, waitingKindsOfActions } from "../shell/waiting.ts";
import { SliceSplitHold } from "./SliceSplitHold.tsx";
import { SpecAnswerGuide, SpecDraftHold } from "./SpecDraftHold.tsx";
import { canOpenSpec, specDocumentKey } from "./specLocation.ts";

// 計画の承認・提案の採用の箱の中身。「決めてほしいこと N 件」とボタンだけを出す（計画の中身は下の節で読める）。
// 件数を出すので、承認の要約は詳細を開いたときに読む。
function PlanPanelBox({
  live,
  agentName,
  id,
  proposal,
  rejectable,
  rejectInChat,
  onApproved,
  onRejected,
  onPassed,
  onFeedbackActive,
  listed,
  readVersion,
}: {
  live: LiveState;
  agentName: string;
  id: string;
  readVersion: number | null;
  proposal: boolean;
  rejectable: boolean;
  rejectInChat: boolean;
  onRejected: () => void;
  onPassed: () => void;
  onApproved: () => void;
  onFeedbackActive: (active: boolean) => void;
  listed: boolean;
}) {
  return (
    <div data-testid="detail-plan-panel">
      <PlanApprovalPanel
        live={live}
        agentName={agentName}
        id={id}
        variant="box"
        readVersion={readVersion}
        proposal={proposal}
        rejectable={rejectable}
        rejectInChat={rejectInChat}
        onApproved={onApproved}
        onRejected={onRejected}
        onPassed={onPassed}
        onFeedbackActive={onFeedbackActive}
        listed={listed}
      />
    </div>
  );
}

// 種類の札（あなた待ちの行と同じ塗りの札）。完了確認・問い・計画の承認・提案は 4 区分の語、ほかは種類の語（shell/waiting.ts）。
// 知らないコードは生のコードを無色の札で出す。
export function KindTag({
  action,
  proposal,
}: { action: string; proposal: boolean }) {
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

// あなた待ちの一覧の、この課題の行（状況の API の値）。
export function needsHumanEntryOf(
  live: LiveState,
  agentName: string,
  id: string,
) {
  return live.needsHuman?.workspaces
    .find((w) => w.name === agentName)
    ?.needs_human.challenges.find((c) => c.id === id);
}

export function isProposal(entry: { proposal?: boolean | null } | undefined) {
  return (
    categoryOf({
      kind: "plan_approval",
      proposal: entry?.proposal ?? undefined,
    }) === "proposal"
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
  const entry = needsHumanEntryOf(live, agentName, id);
  const proposal = isProposal(entry);
  // 提案かどうかが分からない間は、却下を出さない。提案は出どころが改修の提案のときだけ出す。
  const rejectable =
    entry !== undefined &&
    rejectableOf({
      kind: "plan_approval",
      proposal: entry.proposal,
      source: entry.source,
    });
  const specDraft = show.challenge.spec_draft;
  // 下書きの問いの保留の問い。答えた直後の読み直しで記録が保留を指さなくなっても、残している保留は同じ見せ方を保つ。
  const keptSpecQuestions = useRef(
    new Map<string, NonNullable<typeof specDraft>["questions"]>(),
  );
  for (const h of show.holds)
    if (
      specDraft !== null &&
      specDraft.hold_id === h.hold_id &&
      hasExplanation(h)
    )
      keptSpecQuestions.current.set(h.hold_id, specDraft.questions);
  const selections = useSpecSelections();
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
      {actions.length === 0 ? <p>{NO_JUDGE_TEXT}</p> : null}
      {parentDirect ? (
        <p data-testid="parent-direct">{PARENT_DIRECT_HOLD_NOTE}</p>
      ) : null}
      <ul className="detail-judge-items">
        {actions.map((a) => (
          <li key={a} data-action={a}>
            {/* 計画の承認の種類・影響の札は、題名の下（ChallengeDetail の PlanTags）へ移した */}
            {a === "approve_plan" ? null : (
              <KindTag action={a} proposal={proposal} />
            )}
            {a === "approve_completion" ? <ImpactTag impact={impact} /> : null}
            {a === "approve_plan" ? (
              <>
                <PlanPanelBox
                  readVersion={show.plans.reduce<number | null>(
                    (m, p) => (m === null || p.version > m ? p.version : m),
                    null,
                  )}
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
                    {hasExplanation(h) ? null : (
                      <>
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
                      </>
                    )}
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
                    {hasExplanation(h) &&
                    keptSpecQuestions.current.has(h.hold_id) ? (
                      <>
                        {canOpenSpec(show.challenge) ? (
                          <SpecDocument
                            key={specDocumentKey(agentName, show.challenge)}
                            agentName={agentName}
                            challengeId={id}
                          />
                        ) : null}
                        <h3 data-testid="spec-hold-heading">
                          {h.explanation?.title}
                        </h3>
                        <SpecDraftHoldBody
                          hold={h}
                          questions={
                            keptSpecQuestions.current.get(h.hold_id) ?? []
                          }
                          state={answerState}
                          selections={selections}
                          tell={
                            <SpecAnswerGuide
                              challengeId={id}
                              challengeTitle={challengeTitle}
                              holdId={h.hold_id}
                              questions={
                                keptSpecQuestions.current.get(h.hold_id) ?? []
                              }
                              selected={
                                selections.of(
                                  h.hold_id,
                                  h.check ?? "",
                                  keptSpecQuestions.current.get(h.hold_id) ??
                                    [],
                                ).choices
                              }
                            />
                          }
                          draft={holdQuestionDraft(
                            challengeTitle,
                            id,
                            h.hold_id,
                            titleOf(h.hold_id),
                            h.question,
                          )}
                        />
                      </>
                    ) : specDraft !== null &&
                      specDraft.hold_id === h.hold_id ? (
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
                    {hasExplanation(h) &&
                    keptSpecQuestions.current.has(h.hold_id) ? null : (
                      <AnswerBlock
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
                                  show.tree.tasks.find(
                                    (t) => t.id === h.task_id,
                                  )?.title,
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
                    )}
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
