import { useEffect, useRef, useState } from "react";
import { type CycleSideCode, api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { ErrorText } from "../parts/ErrorText.tsx";
import { errorMessage } from "../parts/errorMessage.ts";
import { CYCLE_SIDE_LABELS } from "./cycleText.ts";

export const STOP_REQUESTED_TEXT =
  "止める指示を出しました。いまの段が終わると止まります";

// 「<側>を止める」のボタン（側を指定して止める口へ送る）。見える字は「止める」（表の行が側を示す）、読み上げの名前は「<側>を止める」。その側が走っていて、止める指示がまだ出ていないときだけ、呼ぶ側が置く。
// 止めるのはサイクルだけで、委譲先の実行は取り消さない。成立したら onDone で画面を読み直す。自動の再送はしない。
export function CycleStopButton({
  workspace,
  side,
  onDone,
}: {
  workspace: string;
  side: CycleSideCode;
  onDone: () => void;
}) {
  const name = CYCLE_SIDE_LABELS[side];
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);

  const stop = async () => {
    setBusy(true);
    setError(null);
    try {
      await api.cycleStop(workspace, side);
      if (alive.current) onDone();
    } catch (e) {
      if (!alive.current) return;
      if (
        e instanceof ApiError &&
        (e.status === 403 || e.code === "forbidden_origin")
      ) {
        setError(RELOAD_TEXT);
      } else {
        setError(`${name}を止められませんでした: ${errorMessage(e)}`);
      }
    } finally {
      if (alive.current) setBusy(false);
    }
  };

  return (
    <div className="cycle-stop-part">
      <button
        type="button"
        className="cycle-stop"
        aria-label={`${name}を止める`}
        disabled={busy}
        onClick={stop}
      >
        止める
      </button>
      {error ? <ErrorText error={error} /> : null}
    </div>
  );
}
