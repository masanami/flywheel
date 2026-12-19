import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError, isNotAwaitingError } from "../api/error.ts";
import type { ApprovalSummary } from "../api/types.gen.ts";
import { COMPLETION_BUTTON_NOTE } from "../guidance.ts";
import { BUTTON_LABELS, RELOAD_TEXT } from "../labels.ts";
import { RejectControl } from "../parts/RejectControl.tsx";
import {
  type DecisionOp,
  SENDING_LABEL,
  failureText,
  isActive,
  useDecisionFlow,
} from "../parts/decision.ts";
import { errorMessage } from "../parts/errorMessage.ts";
import { useOperationNotices } from "../shell/operationNotices.tsx";
import {
  CONFIRM_WITH_COMPLETION_NOTE,
  DRAFT_BLOCKS_APPROVE_TEXT,
  HOLD_BUTTON_NOTE,
  REREAD_BLOCKS_APPROVE_TEXT,
} from "./words.ts";

export const COMPLETION_CONFLICT_TEXT =
  "承認の対象が更新されていました。最新の要約を読み直しました。内容を確かめて、もう一度ボタンを押してください。";
export const COMPLETION_UPDATED_TEXT =
  "承認の対象が更新されました。内容を確かめてから承認してください。";
export const APPROVE_BUTTON_TEXT = BUTTON_LABELS.completion.approve;
export const HOLD_APPROVE_BUTTON_TEXT = BUTTON_LABELS.completion.approveHold;
export const COMPLETION_REJECT_REASON_LABEL = "差し戻しの理由";

// 完了確認の承認・差し戻しの操作（ボタン・版の食い違いの知らせ）。あなた待ちの行と課題の詳細の頭が同じ部品を使う。
// 見せた中身と同じ応答の版と release ごとの head を送る。食い違いのときは読み直すだけで、自動では送り直さない。
export function CompletionApproveControl({
  approval,
  agentName,
  id,
  reload,
  onGone,
  onActive,
  onAccepted,
  present,
  provisionalIds,
  blockedBy,
}: {
  approval: ApprovalSummary;
  // 箱に見せている、認めたことになる見てほしいものの組。承認の要求へそのまま添える。
  provisionalIds: string[];
  // 承認を押せない理由。draft は書きかけの直し、unsynced は箱の組と承認の要約の組が違う（読めていないときを含む）。
  blockedBy: "draft" | "unsynced" | null;
  agentName: string;
  id: string;
  reload: () => void;
  // 押した結果が「終わりの状態」（承認待ちでない）だったとき。
  onGone: () => void;
  // 送っている間と ✓ を見せている間を親へ知らせる（その間は読み直しで中身が消えても、写しを出し続ける）。
  onActive: (active: boolean) => void;
  // 受け付けた時（✓ を出す前）。
  onAccepted?: () => void;
  present: () => boolean;
}) {
  const { report, fail } = useOperationNotices();
  const flow = useDecisionFlow(`${agentName}\n${id}`);
  const [notice, setNotice] = useState<string | null>(null);
  // 開いたあとの読み直しで版が変わったら知らせる（押すまで出したままにする）。
  const [seen, setSeen] = useState(approval.version);
  const updated = approval.version !== seen;
  // 版の食い違いの後、読み直しが終わるまでの間（ボタンは押せないままにする）。
  const [awaitingReload, setAwaitingReload] = useState(false);
  // 読み直しの結果（新しい応答）が届いたら、その版を「見た版」として扱い、食い違いの通知だけを出す。
  // biome-ignore lint/correctness/useExhaustiveDependencies: 合図は新しい応答の到着だけ
  useEffect(() => {
    if (!awaitingReload) return;
    setAwaitingReload(false);
    setSeen(approval.version);
    setNotice(COMPLETION_CONFLICT_TEXT);
  }, [approval]);
  const busy = isActive(flow.phase) || awaitingReload;
  const blocked = blockedBy !== null;
  const activeNow = isActive(flow.phase);
  const onActiveRef = useRef(onActive);
  onActiveRef.current = onActive;
  useLayoutEffect(() => {
    onActiveRef.current(activeNow);
  }, [activeNow]);
  useLayoutEffect(() => () => onActiveRef.current(false), []);

  const send = async (op: DecisionOp, request: () => Promise<void>) => {
    if (!flow.begin(op)) return;
    setNotice(null);
    setSeen(approval.version);
    try {
      await request();
      onAccepted?.();
      flow.accept(op);
    } catch (e) {
      flow.fail();
      let reason: string;
      if (isNotAwaitingError(e)) {
        reason = errorMessage(e);
        if (flow.alive.current) onGone();
      } else if (e instanceof ApiError && e.code === "conflict") {
        reason = COMPLETION_CONFLICT_TEXT;
        if (flow.alive.current) {
          // 読み直しが終わるまでボタンを押せないままにし、通知は読み直しの後に出す。
          setAwaitingReload(true);
          reload();
        }
      } else if (
        e instanceof ApiError &&
        (e.status === 403 || e.code === "forbidden_origin")
      ) {
        reason = RELOAD_TEXT;
        if (flow.alive.current) setNotice(RELOAD_TEXT);
      } else {
        reason = errorMessage(e);
        if (flow.alive.current) setNotice(reason);
      }
      if (!flow.alive.current || !present())
        fail(agentName, failureText(op, approval.title, reason));
    }
  };

  const approve = () =>
    send("completion_approve", async () => {
      // ① で見せた release ごとの head を添える（押した時点の head と食い違えば conflict で読み直す）。
      const heads: Record<string, string | null> = {};
      // 同時に承認されると示した release はその head、示さなかった release は null（判定が変われば conflict）。
      for (const r of approval.releases)
        heads[r.id] = r.approved_with_completion ? r.head_sha : null;
      const res = await api.approve(
        agentName,
        id,
        approval.version,
        heads,
        undefined,
        provisionalIds,
      );
      report(agentName, res.notice);
    });
  // main マージを承認せず、完了だけを承認する。release の head は添えない（release を承認しないので照合が要らない）。
  const approveHold = () =>
    send("completion_hold", async () => {
      const res = await api.approve(
        agentName,
        id,
        approval.version,
        undefined,
        true,
        provisionalIds,
      );
      report(agentName, res.notice);
    });
  const reject = (reason: string) =>
    send("completion_reject", async () => {
      const res = await api.reject(agentName, id, approval.version, reason);
      report(agentName, res.notice);
    });

  const sending = flow.phase.kind === "sending" ? flow.phase.op : null;
  if (flow.phase.kind === "accepted") {
    return (
      <p className="decision-accepted" data-testid="decision-accepted">
        {flow.phase.text}
      </p>
    );
  }
  return (
    <>
      <div className="approval-control">
        <button
          type="button"
          className="approval-control-confirm primary"
          disabled={busy || blocked}
          onClick={() => void approve()}
        >
          {sending === "completion_approve"
            ? SENDING_LABEL
            : APPROVE_BUTTON_TEXT}
        </button>
        <button
          type="button"
          className="approval-control-secondary"
          data-testid="completion-approve-hold"
          disabled={busy || blocked}
          onClick={() => void approveHold()}
        >
          {sending === "completion_hold"
            ? SENDING_LABEL
            : HOLD_APPROVE_BUTTON_TEXT}
        </button>
      </div>
      {provisionalIds.length > 0 ? (
        <p data-testid="completion-confirm-note">
          {CONFIRM_WITH_COMPLETION_NOTE(provisionalIds.length)}
        </p>
      ) : null}
      {blockedBy === "draft" ? (
        <p data-testid="completion-blocked-draft">
          {DRAFT_BLOCKS_APPROVE_TEXT}
        </p>
      ) : null}
      {blockedBy === "unsynced" ? (
        <p data-testid="completion-blocked-unsynced">
          {REREAD_BLOCKS_APPROVE_TEXT}
        </p>
      ) : null}
      <p data-testid="completion-button-note">{COMPLETION_BUTTON_NOTE}</p>
      <p data-testid="completion-hold-note">{HOLD_BUTTON_NOTE}</p>
      <RejectControl
        label={BUTTON_LABELS.completion.reject}
        reasonLabel={COMPLETION_REJECT_REASON_LABEL}
        busy={busy}
        sending={sending === "completion_reject"}
        onReject={(reason) => void reject(reason)}
      />
      {updated && <p role="alert">{COMPLETION_UPDATED_TEXT}</p>}
      {notice && (
        <p className="approval-control-error" role="alert">
          {notice}
        </p>
      )}
    </>
  );
}
