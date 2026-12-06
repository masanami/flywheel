import { CYCLE_STATES, type CycleState } from "../labels.ts";
import { CYCLE_STATE_LABELS } from "../screens/shell/words.ts";

// サイクルの状態の表示（点つき）。「その他」の画面が使う。状態が未知・未取得のときは何も出さない。
export function CycleStateBadge({ state }: { state: string | undefined }) {
  if (!state || !CYCLE_STATES.some((c) => c === state)) return null;
  return (
    <span
      className="cycle-state-badge"
      data-testid="cycle-state"
      data-cycle-state={state}
    >
      {CYCLE_STATE_LABELS[state as CycleState]}
    </span>
  );
}
