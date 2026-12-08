import { useEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError, isNotAwaitingError } from "../api/error.ts";
import type { ApprovalSummary, ReleaseOnlyStart } from "../api/types.gen.ts";
import { COMPLETION_BUTTON_NOTE } from "../guidance.ts";
import { BUTTON_LABELS, RELOAD_TEXT } from "../labels.ts";
import { RejectControl } from "../parts/RejectControl.tsx";
import { errorMessage } from "../parts/errorMessage.ts";
import { HOLD_BUTTON_NOTE } from "./words.ts";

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
  onApproved,
  onRejected,
  onGone,
}: {
  approval: ApprovalSummary;
  agentName: string;
  id: string;
  reload: () => void;
  // held は「完了だけ承認」（main マージを保留した）で通ったとき真。
  onApproved: (
    cycle: string,
    releaseOnly?: ReleaseOnlyStart | null,
    held?: boolean,
  ) => void;
  // runningReleases は止められなかった main マージ。
  onRejected: (cycle: string, runningReleases: string[]) => void;
  // 押した結果が「終わりの状態」（承認待ちでない）だったとき。
  onGone: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  // 開いたあとの読み直しで版が変わったら知らせる（押すまで出したままにする）。
  const [seen, setSeen] = useState(approval.version);
  const updated = approval.version !== seen;
  // 版の食い違いの後、読み直しが終わるまでの間（ボタンは押せないままにする）。
  const [awaitingReload, setAwaitingReload] = useState(false);
  const alive = useRef(true);
  // 読み直しの結果（新しい応答）が届いたら、その版を「見た版」として扱い、食い違いの通知だけを出す。
  // biome-ignore lint/correctness/useExhaustiveDependencies: 合図は新しい応答の到着だけ
  useEffect(() => {
    if (!awaitingReload) return;
    setAwaitingReload(false);
    setSeen(approval.version);
    setNotice(COMPLETION_CONFLICT_TEXT);
    setBusy(false);
  }, [approval]);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const send = async (request: () => Promise<void>) => {
    setBusy(true);
    setNotice(null);
    setSeen(approval.version);
    let reloading = false;
    try {
      await request();
    } catch (e) {
      if (!alive.current) return;
      if (isNotAwaitingError(e)) {
        onGone();
      } else if (e instanceof ApiError && e.code === "conflict") {
        // 読み直しが終わるまでボタンを押せないままにし、通知は読み直しの後に出す。
        reloading = true;
        setAwaitingReload(true);
        reload();
      } else if (
        e instanceof ApiError &&
        (e.status === 403 || e.code === "forbidden_origin")
      ) {
        setNotice(RELOAD_TEXT);
      } else {
        setNotice(errorMessage(e));
      }
    } finally {
      if (alive.current && !reloading) setBusy(false);
    }
  };

  const approve = () =>
    send(async () => {
      // ① で見せた release ごとの head を添える（押した時点の head と食い違えば conflict で読み直す）。
      const heads: Record<string, string | null> = {};
      // 同時に承認されると示した release はその head、示さなかった release は null（判定が変われば conflict）。
      for (const r of approval.releases)
        heads[r.id] = r.approved_with_completion ? r.head_sha : null;
      const res = await api.approve(agentName, id, approval.version, heads);
      onApproved(res.cycle?.reason ?? "unavailable", res.cycle?.release_only);
    });
  // main マージを承認せず、完了だけを承認する。release の head は添えない（release を承認しないので照合が要らない）。
  const approveHold = () =>
    send(async () => {
      const res = await api.approve(
        agentName,
        id,
        approval.version,
        undefined,
        true,
      );
      onApproved(
        res.cycle?.reason ?? "unavailable",
        res.cycle?.release_only,
        true,
      );
    });
  const reject = (reason: string) =>
    send(async () => {
      const res = await api.reject(agentName, id, approval.version, reason);
      onRejected(res.cycle.reason, res.running_releases);
    });

  return (
    <>
      <div className="approval-control">
        <button
          type="button"
          className="approval-control-confirm primary"
          disabled={busy}
          onClick={() => void approve()}
        >
          {APPROVE_BUTTON_TEXT}
        </button>
        <button
          type="button"
          className="approval-control-secondary"
          data-testid="completion-approve-hold"
          disabled={busy}
          onClick={() => void approveHold()}
        >
          {HOLD_APPROVE_BUTTON_TEXT}
        </button>
      </div>
      <p data-testid="completion-button-note">{COMPLETION_BUTTON_NOTE}</p>
      <p data-testid="completion-hold-note">{HOLD_BUTTON_NOTE}</p>
      <RejectControl
        label={BUTTON_LABELS.completion.reject}
        reasonLabel={COMPLETION_REJECT_REASON_LABEL}
        busy={busy}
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
