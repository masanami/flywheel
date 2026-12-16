import { useEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { CycleStarted } from "../api/types.gen.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { errorMessage } from "../parts/errorMessage.ts";

// 「サイクルを回す」のボタン。
// 押せるのは、サイクルを回すと進むものが 1 件以上あり、サイクルの状態が走っていない（idle）か止まっているかもしれない（stale）ときだけ。
export function canStartCycle(total: number, cycleState: string): boolean {
  return total >= 1 && (cycleState === "idle" || cycleState === "stale");
}

export const STALE_CONFIRM_TEXT =
  "サイクルが止まっているかもしれません。止まったサイクルを片付けてから始めます。まだ動いていれば、片付けも開始もしません。始めますか？";
export const CYCLE_STILL_RUNNING_NOTE =
  "サイクルがまだ動いているので、始めませんでした。";

export const CYCLE_STARTED_NOTE = "サイクルを始めました。";
export const CYCLE_NOT_STARTED_NOTE =
  "進められるものが無かったので、始めませんでした。";
export const CYCLE_LOCKED_NOTE =
  "ほかのサイクルが走っているので、始められませんでした。";

// どれかの側を始めたら「始めた」、始めた側が無く走っている側があれば「走っている」、どちらも無ければ「進むものが無い」。
// 確かめを経て始めようとした場合（confirmed）だけ、走っている側がある旨を「まだ動いている」の文で出す。
function startedNote(res: CycleStarted, confirmed: boolean): string {
  if (res.sides.some((s) => s.cycle.started)) return CYCLE_STARTED_NOTE;
  if (res.sides.length === 0) return CYCLE_NOT_STARTED_NOTE;
  return confirmed ? CYCLE_STILL_RUNNING_NOTE : CYCLE_LOCKED_NOTE;
}

export function CycleStartButton({
  workspace,
  total,
  cycleState,
}: {
  workspace: string;
  total: number;
  cycleState: string;
}) {
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<{ failed: boolean; text: string } | null>(
    null,
  );
  const [confirming, setConfirming] = useState(false);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  // 自動の再送はしない。
  const start = async (confirmed: boolean) => {
    setConfirming(false);
    setBusy(true);
    setNote(null);
    try {
      const res = await api.startCycle(workspace);
      if (alive.current)
        setNote({
          failed: false,
          text: startedNote(res, confirmed),
        });
    } catch (e) {
      if (!alive.current) return;
      if (
        e instanceof ApiError &&
        (e.status === 403 || e.code === "forbidden_origin")
      ) {
        setNote({ failed: true, text: RELOAD_TEXT });
      } else {
        const m = errorMessage(e);
        setNote({ failed: true, text: `サイクルを始められませんでした: ${m}` });
      }
    } finally {
      if (alive.current) setBusy(false);
    }
  };

  // 確かめは、状態が stale の間だけ出す（stale でなくなったら閉じる）。
  const showConfirm = confirming && cycleState === "stale" && total >= 1;
  // stale でなくなる・進められるものが 0 件になったら、確かめの状態を捨てる（再び stale になっても勝手に出さない）。
  useEffect(() => {
    if (cycleState !== "stale" || total < 1) setConfirming(false);
  }, [cycleState, total]);
  const onClick = () => {
    if (cycleState === "stale") {
      setNote(null);
      setConfirming(true);
    } else {
      void start(false);
    }
  };

  return (
    <span className="cycle-start-part">
      <button
        type="button"
        className="cycle-start"
        disabled={busy || !canStartCycle(total, cycleState)}
        onClick={onClick}
      >
        サイクルを回す
      </button>
      {showConfirm ? (
        <span role="alertdialog" aria-label="サイクルを始める確かめ">
          <p>{STALE_CONFIRM_TEXT}</p>
          <button
            type="button"
            disabled={busy}
            onClick={() => void start(true)}
          >
            片付けて始める
          </button>
          <button type="button" onClick={() => setConfirming(false)}>
            やめる
          </button>
        </span>
      ) : null}
      {note ? (
        <output
          className="cycle-notice"
          role={note.failed ? "alert" : "status"}
        >
          {note.text}
        </output>
      ) : null}
    </span>
  );
}
