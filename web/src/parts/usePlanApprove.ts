import { useState } from "react";
import { api } from "../api/client.ts";
import { ApiError, isNotAwaitingError } from "../api/error.ts";
import type { ReleaseOnlyStart } from "../api/types.gen.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { useOperationNotices } from "../shell/operationNotices.tsx";
import { type DecisionOp, failureText, useDecisionFlow } from "./decision.ts";
import { errorMessage } from "./errorMessage.ts";

export const CONFLICT_TEXT =
  "計画が変わりました。最新の計画を読み直しました。内容を確かめて、もう一度承認してください。";
export const PLAN_UPDATED_TEXT =
  "計画が更新されました。内容を確かめてから承認してください。";

export const REJECT_CONFLICT_TEXT =
  "計画が変わりました。最新の計画を読み直しました。内容を確かめて、もう一度却下してください。";

export const PASS_CONFLICT_TEXT =
  "計画が変わりました。最新の計画を読み直しました。内容を確かめて、もう一度見送ってください。";

// 開いている間に、読み直しで計画の版が変わったら知らせる。直前に表示していた版と読み直した版を比べる。
// 知らせは、承認を押す（clear）か、部品が作り直されるまで出したままにする。
export function usePlanUpdated(shownVersion: number | null): {
  updated: boolean;
  clear: () => void;
} {
  const [seen, setSeen] = useState<number | null>(null);
  const [updated, setUpdated] = useState(false);
  if (shownVersion !== null && shownVersion !== seen) {
    setSeen(shownVersion);
    if (seen !== null) setUpdated(true);
  }
  return { updated, clear: () => setUpdated(false) };
}

// 計画の承認・提案の採用と見送り・却下の口。見せた中身と同じ応答の版を送る。自動の再送はしない。
// 版が変わっていた（conflict）ときは承認せず、読み直して知らせる。
// 送っている間・✓ の間は phase が持つ（押した場所の反応。parts/decision.ts）。押した場所が画面に無いときの失敗は右下の知らせへ出す。
export function usePlanApprove({
  agentName,
  id,
  title,
  version,
  snapshot,
  proposal,
  reload,
  present,
  onApproveStart,
  onApproved,
  onRejected,
  onPassed,
}: {
  agentName: string;
  id: string;
  title: string;
  version: number;
  // 見せた要約そのもの。読み直しが届くと別の値になる（版が同じでも）。
  snapshot: object;
  // 提案の行か（採用・見送りの語にする）。
  proposal: boolean;
  reload: () => void;
  // この待ちが、いま読み直した内容にもあるか（無ければ、失敗は右下の知らせに出す）。
  present: () => boolean;
  onApproveStart: () => void;
  onApproved: (
    title: string,
    cycle: string,
    releaseOnly?: ReleaseOnlyStart | null,
  ) => void;
  onRejected?: (title: string, cycle: string) => void;
  onPassed?: (title: string) => void;
}) {
  const { report, fail } = useOperationNotices();
  const flow = useDecisionFlow(`${agentName}\n${id}`);
  // 版の食い違いの後、読み直しが届く（読み直した要約が届く）まで押せないままにする。
  const [staleVersion, setStaleVersion] = useState<object | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  // 押した結果が「終わりの状態」だったとき、承認待ちでない旨の案内に切り替える。
  const [gone, setGone] = useState(false);

  const send = async (
    op: DecisionOp,
    conflictText: string,
    request: () => Promise<void>,
  ) => {
    if (!flow.begin(op)) return;
    setNotice(null);
    onApproveStart();
    try {
      await request();
      flow.accept(op);
    } catch (e) {
      flow.fail();
      let reason: string;
      if (isNotAwaitingError(e)) {
        reason = errorMessage(e);
        if (flow.alive.current) setGone(true);
      } else if (e instanceof ApiError && e.code === "conflict") {
        reason = conflictText;
        if (flow.alive.current) {
          setNotice(conflictText);
          setStaleVersion(snapshot);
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
        fail(agentName, failureText(op, title, reason));
    }
  };
  // 承認・却下が通った後は、要約の読み直しが先に着いてこの部品が外れていても、結果を出す（親が持つ）。
  const approve = () =>
    send(
      proposal ? "proposal_adopt" : "plan_approve",
      CONFLICT_TEXT,
      async () => {
        const res = await api.approve(agentName, id, version);
        report(agentName, res.notice);
        onApproved(
          title,
          res.cycle?.reason ?? "unavailable",
          res.cycle?.release_only,
        );
      },
    );
  const reject = (reason: string) =>
    send("plan_reject", REJECT_CONFLICT_TEXT, async () => {
      const res = await api.reject(agentName, id, version, reason);
      report(agentName, res.notice);
      onRejected?.(title, res.cycle.reason);
    });
  const pass = (reason: string) =>
    send("proposal_pass", PASS_CONFLICT_TEXT, async () => {
      const res = await api.pass(agentName, id, version, reason);
      report(agentName, res.notice);
      onPassed?.(title);
    });
  return {
    busy: flow.phase.kind !== "idle" || staleVersion === snapshot,
    phase: flow.phase,
    notice,
    gone,
    approve,
    reject,
    pass,
  };
}
