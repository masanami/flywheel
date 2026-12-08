import { useEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { CycleStarted } from "../api/types.gen.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { errorMessage } from "../parts/errorMessage.ts";

// 「サイクルを回す」のボタン。
// 押せるのは、サイクルを回すと進むものが 1 件以上あり、サイクルの状態が走っていない（idle）ときだけ。
export function canStartCycle(total: number, cycleState: string): boolean {
  return total >= 1 && cycleState === "idle";
}

export const CYCLE_STARTED_NOTE = "サイクルを始めました。";
export const CYCLE_NOT_STARTED_NOTE =
  "進められるものが無かったので、始めませんでした。";
export const CYCLE_LOCKED_NOTE =
  "ほかのサイクルが走っているので、始められませんでした。";

// どれかの側を始めたら「始めた」、始めた側が無く走っている側があれば「走っている」、どちらも無ければ「進むものが無い」。
function startedNote(res: CycleStarted): string {
  if (res.sides.some((s) => s.cycle.started)) return CYCLE_STARTED_NOTE;
  return res.sides.length > 0 ? CYCLE_LOCKED_NOTE : CYCLE_NOT_STARTED_NOTE;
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
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  // 自動の再送はしない。
  const start = async () => {
    setBusy(true);
    setNote(null);
    try {
      const res = await api.startCycle(workspace);
      if (alive.current)
        setNote({
          failed: false,
          text: startedNote(res),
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

  return (
    <span className="cycle-start-part">
      <button
        type="button"
        className="cycle-start"
        disabled={busy || !canStartCycle(total, cycleState)}
        onClick={start}
      >
        サイクルを回す
      </button>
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
