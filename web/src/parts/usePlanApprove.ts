import { useEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError, isNotAwaitingError } from "../api/error.ts";
import type { ReleaseOnlyStart } from "../api/types.gen.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { useOperationNotices } from "../shell/operationNotices.tsx";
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
export function usePlanApprove({
  agentName,
  id,
  title,
  version,
  reload,
  onApproveStart,
  onApproved,
  onRejected,
  onPassed,
}: {
  agentName: string;
  id: string;
  title: string;
  version: number;
  reload: () => void;
  onApproveStart: () => void;
  onApproved: (
    title: string,
    cycle: string,
    releaseOnly?: ReleaseOnlyStart | null,
  ) => void;
  onRejected?: (title: string, cycle: string) => void;
  onPassed?: (title: string) => void;
}) {
  const { report } = useOperationNotices();
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);
  // 押した結果が「終わりの状態」だったとき、承認待ちでない旨の案内に切り替える。
  const [gone, setGone] = useState(false);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const send = async (conflictText: string, request: () => Promise<void>) => {
    setBusy(true);
    setNotice(null);
    onApproveStart();
    try {
      await request();
    } catch (e) {
      if (!alive.current) return;
      if (isNotAwaitingError(e)) {
        setGone(true);
      } else if (e instanceof ApiError && e.code === "conflict") {
        setNotice(conflictText);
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
      if (alive.current) setBusy(false);
    }
  };
  // 承認・却下が通った後は、要約の読み直しが先に着いてこの部品が外れていても、結果を出す（親が持つ）。
  const approve = () =>
    send(CONFLICT_TEXT, async () => {
      const res = await api.approve(agentName, id, version);
      report(agentName, res.notice);
      onApproved(
        title,
        res.cycle?.reason ?? "unavailable",
        res.cycle?.release_only,
      );
    });
  const reject = (reason: string) =>
    send(REJECT_CONFLICT_TEXT, async () => {
      const res = await api.reject(agentName, id, version, reason);
      report(agentName, res.notice);
      onRejected?.(title, res.cycle.reason);
    });
  const pass = (reason: string) =>
    send(PASS_CONFLICT_TEXT, async () => {
      const res = await api.pass(agentName, id, version, reason);
      report(agentName, res.notice);
      onPassed?.(title);
    });
  return { busy, notice, gone, approve, reject, pass };
}
