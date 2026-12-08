import { useState } from "react";
import { api } from "../api/client.ts";
import { isNotAwaitingError } from "../api/error.ts";
import type {
  ApprovalSummary,
  CompletionBrief,
  ReleaseOnlyStart,
  ShowCardResponse,
} from "../api/types.gen.ts";
import { COMPLETION_APPROVED_NOTE } from "../guidance.ts";
import { OPERATION_KIND_LABELS, VERDICT_LABELS, label } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { ConflictFixesView } from "../parts/ConflictFixesView.tsx";
import { DirectCompletionView } from "../parts/DirectCompletionView.tsx";
import { ErrorText } from "../parts/ErrorText.tsx";
import { Loading } from "../parts/Loading.tsx";
import { PairsView } from "../parts/StagesDetail.tsx";
import { Tag } from "../parts/Tag.tsx";
import { safeHref } from "../safeHref.ts";
import { CycleStartLine } from "../shell/CycleStartLine.tsx";
import { ReleaseOnlyLine } from "../shell/ReleaseOnlyLine.tsx";
import { useScreenData } from "../shell/useScreenData.ts";
import { CompletionApproveControl } from "./CompletionApproveControl.tsx";
import {
  BRIEF_DETAILS_LABEL,
  BRIEF_RECOMMEND_CHECK,
  BRIEF_REMAINING_LABEL,
  COMPLETION_HELD_NOTE,
  HEAD_MOVED_TEXT,
  HEAD_UNREADABLE_TEXT,
  NOT_AWAITING_COMPLETION_TEXT,
  NO_MERGE_TEXT,
  RECOMMEND_APPROVE,
  headMoved,
  prNumberOf,
  recommendationOf,
  releaseMergeInText,
  usedText,
} from "./words.ts";

interface Loaded {
  approval: ApprovalSummary;
  // 親が課題の詳細を渡すときは読まないので null。
  show: ShowCardResponse | null;
}

// 完了確認の本文と承認・差し戻しの操作。あなた待ちの行と課題の詳細の頭が同じ部品を使う。
// 値は、いまの API（課題の詳細・承認の要約）にあるものだけ。完了の検証が書いた本文（completion_brief）があれば先頭に出し、
// 規則で組み立てる本文は「詳しく」に畳む。無ければ規則の本文と推奨を出す。承認の要約は GitHub を読むので、開いたときだけ読む
// （この部品は、開いた行・詳細の頭だけが描画する）。値の無い項目は出さない。
export interface ApprovedResult {
  // 差し戻したときだけ持つ。runningReleases は実行中で止められなかった main マージの ID。
  rejected?: { runningReleases: string[] };
  cycle: string;
  releaseOnly?: ReleaseOnlyStart | null;
  // 「完了だけ承認」で通した（main マージは承認せず、保留のまま）。
  held?: boolean;
}

export const COMPLETION_REJECTED_NOTE = "完了を差し戻しました。";

// 承認・差し戻しした結果の表示。承認の後は課題の状態が進んで行・承認の部品が外れるので、結果は外れない親が持ってこれで出す。
export function ApprovedNote({ result }: { result: ApprovedResult }) {
  if (result.rejected) {
    const running = result.rejected.runningReleases;
    return (
      <div data-testid="completion-rejected">
        <output className="plan-approved-note">
          {COMPLETION_REJECTED_NOTE}
        </output>
        {running.length > 0 ? (
          <p role="alert">
            実行中の main マージ（{running.join(", ")}
            ）は止めていないため、マージされることがあります。
          </p>
        ) : null}
        <CycleStartLine reason={result.cycle} />
      </div>
    );
  }
  return (
    <div data-testid="completion-approved">
      <output className="plan-approved-note">
        {result.held ? COMPLETION_HELD_NOTE : COMPLETION_APPROVED_NOTE}
      </output>
      <CycleStartLine reason={result.cycle} />
      <ReleaseOnlyLine release={result.releaseOnly} />
    </div>
  );
}

// 完了の検証が書いた本文。外から来た文を元に書くので、文字のまま出す（リンクや見出しとして描かない）。
// 試作 v8 の .v4-body: 見出しを立てず、何を変えたか・何をどう確かめたかの段落を続け、残した点だけ語を添える。
function BriefView({ brief }: { brief: CompletionBrief }) {
  return (
    <section
      className="approval-body"
      aria-label="完了確認の本文"
      data-testid="completion-brief"
    >
      <p className="card-detail-multiline">{brief.changes}</p>
      <p className="card-detail-multiline">{brief.verification}</p>
      {brief.remaining !== null && (
        <p className="card-detail-multiline">
          <b>{BRIEF_REMAINING_LABEL}</b>
          {brief.remaining}
        </p>
      )}
    </section>
  );
}

// 推奨の帯（試作 v8 の .v4-rec）。「推奨」の札・太字の結論・理由を 1 つの帯に並べる。
function Recommendation({
  verdict,
  reason,
}: { verdict: string; reason?: string }) {
  return (
    <section
      className="approval-rec"
      aria-label="推奨"
      data-testid="completion-recommendation"
    >
      <Tag fill tone="ai" className="approval-rec-badge">
        推奨
      </Tag>
      <b>{verdict}</b>
      {reason ? <span className="card-detail-multiline">{reason}</span> : null}
    </section>
  );
}

export function CompletionApproval({
  live,
  agentName,
  id,
  show: given,
  onReload,
  onResult,
  heading: Heading = "h4",
  showBudget = true,
}: {
  live: LiveState;
  agentName: string;
  id: string;
  // 親が課題の詳細を読んでいるときは渡す（この部品は二重に読まない）。onReload は親の読み直し。
  show?: ShowCardResponse;
  onReload?: () => void;
  // 承認か差し戻しが通ったとき。結果は、部品が外れても残る親が持つ。
  onResult: (result: ApprovedResult) => void;
  // 見出しの段。あなた待ちの行は画面の見出し（h2）の直下に並ぶので h3、課題の詳細の節の中では h4。
  heading?: "h3" | "h4";
  // 使った額と上限の行を出すか。課題の詳細の頭は判断の箱の下端に課題全体の使った額を出すので、ここでは出さない。
  showBudget?: boolean;
}) {
  const { result, reload } = useScreenData<Loaded>(
    live,
    agentName,
    async () => {
      const [a, show] = await Promise.all([
        api.approvalSummary(agentName, id),
        given === undefined ? api.challenge(agentName, id) : null,
      ]);
      return { approval: a.approval, show };
    },
    [id],
  );
  const [gone, setGone] = useState(false);
  const SubHeading = Heading === "h3" ? "h4" : "h5";

  if (gone) return <p>{NOT_AWAITING_COMPLETION_TEXT}</p>;
  if (result.state === "loading") return <Loading />;
  if (result.state === "error") {
    if (isNotAwaitingError(result.error))
      return <p>{NOT_AWAITING_COMPLETION_TEXT}</p>;
    return <ErrorText error={result.error} />;
  }
  const { approval } = result.data;
  const show = given ?? result.data.show;
  if (show === null) return <Loading />;
  if (approval.kind !== "completion")
    return <p>{NOT_AWAITING_COMPLETION_TEXT}</p>;

  const headline = show.card.headline?.trim() ?? "";
  const verified = show.tasks.filter((t) => t.verification !== null);
  const spent = approval.tasks.reduce((n, t) => n + t.spent_usd, 0);
  const limit = show.budget.limit_usd;
  const brief = approval.completion_brief;
  const ruleBody = (
    <>
      {headline !== "" && <p data-testid="completion-headline">{headline}</p>}
      {approval.pairs.length > 0 && (
        <section aria-label="期待する結果" data-testid="completion-expected">
          <Heading>期待する結果</Heading>
          <PairsView pairs={approval.pairs} />
        </section>
      )}
      {verified.length > 0 && (
        <section aria-label="完了の検証" data-testid="completion-verification">
          <Heading>完了の検証</Heading>
          <ul>
            {verified.map((t) => (
              <li key={t.id} data-task={t.id}>
                {t.title}:{" "}
                <b>{label(VERDICT_LABELS, t.verification?.verdict ?? "")}</b>
                {t.verification?.reason ? `（${t.verification.reason}）` : ""}
              </li>
            ))}
          </ul>
        </section>
      )}
      {approval.direct_completion && (
        <DirectCompletionView
          completion={approval.direct_completion}
          heading={Heading}
          showNote
        />
      )}
    </>
  );
  return (
    <div className="completion-approval" data-testid="completion-approval">
      {headMoved(show.approvals, approval) && (
        <p data-testid="completion-head-moved">{HEAD_MOVED_TEXT}</p>
      )}
      {approval.mergeability_note !== "" && (
        <p data-testid="approval-mergeability">
          取り込みの可否: {approval.mergeability_note}
        </p>
      )}
      <ConflictFixesView
        fixes={approval.conflict_fixes}
        titleOfTask={(tid) => approval.tasks.find((t) => t.id === tid)?.title}
        showAt={false}
        heading={Heading}
      />
      {brief ? (
        <>
          <BriefView brief={brief} />
          <Recommendation
            verdict={
              brief.recommendation === "approve"
                ? RECOMMEND_APPROVE
                : BRIEF_RECOMMEND_CHECK
            }
            reason={brief.recommendation_reason}
          />
          <details data-testid="completion-details">
            <summary>{BRIEF_DETAILS_LABEL}</summary>
            {ruleBody}
          </details>
        </>
      ) : (
        <>
          {ruleBody}
          <Recommendation verdict={recommendationOf(show.tasks)} />
        </>
      )}
      {/* 承認の対象（試作 v8 の .v3-pr）: 見出しを立てず、承認すると何をマージするかを枠の中に 1 行ずつ出す。 */}
      <section
        className="approval-targets"
        aria-label="承認の対象"
        data-testid="completion-targets"
      >
        {approval.releases.length === 0 ? (
          <p data-testid="completion-no-merge">{NO_MERGE_TEXT}</p>
        ) : (
          <ul>
            {approval.releases.map((r) => {
              const pr = prNumberOf(r.ref);
              const name = pr !== null ? `PR #${pr}` : (r.ref ?? r.summary);
              const href = safeHref(r.ref);
              // コミットのハッシュは出さない（押した時点で先頭が動いていればサーバが断る）。読めないときだけ知らせる。
              const headNote =
                r.head_sha === null ? `（${HEAD_UNREADABLE_TEXT}）` : "";
              return (
                <li key={r.id} data-release={r.id}>
                  {r.approved_with_completion ? (
                    <>
                      承認すると{" "}
                      {href ? (
                        <a
                          href={href}
                          target="_blank"
                          rel="noopener noreferrer"
                        >
                          {name}
                        </a>
                      ) : (
                        name
                      )}{" "}
                      を main マージする{headNote}
                      {r.merge_in !== null && (
                        <span data-testid="release-merge-in">
                          {" "}
                          {releaseMergeInText(r.merge_in.commits.length)}
                        </span>
                      )}
                    </>
                  ) : (
                    <>
                      {name} は同時には承認されません
                      {r.excluded_note ? `: ${r.excluded_note}` : ""}
                      {headNote}
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        )}
        {approval.other_pending_operations.length > 0 && (
          <>
            <SubHeading>同時には承認されない不可逆操作</SubHeading>
            <ul data-testid="completion-other-operations">
              {approval.other_pending_operations.map((o) => (
                <li key={o.id}>
                  <b>{label(OPERATION_KIND_LABELS, o.kind)}</b>: {o.summary}
                </li>
              ))}
            </ul>
          </>
        )}
      </section>
      {approval.conditions_after_release.length > 0 && (
        <div data-testid="approval-conditions-after-release">
          <Heading>{approval.conditions_after_release_heading}</Heading>
          <ul>
            {approval.conditions_after_release.map((c) => (
              <li key={c}>{c}</li>
            ))}
          </ul>
        </div>
      )}
      <CompletionApproveControl
        approval={approval}
        agentName={agentName}
        id={id}
        reload={() => {
          reload();
          onReload?.();
        }}
        onApproved={(cycle, releaseOnly, held) =>
          onResult({ cycle, releaseOnly, held })
        }
        onRejected={(cycle, runningReleases) =>
          onResult({ cycle, rejected: { runningReleases } })
        }
        onGone={() => setGone(true)}
      />
      {/* 使った額（試作 v8 の .v3-used）: ボタンの下に小さな灰で出す。 */}
      {showBudget && (limit !== null || spent > 0) && (
        <p className="approval-used" data-testid="completion-budget">
          {usedText(spent, limit)}
        </p>
      )}
    </div>
  );
}
