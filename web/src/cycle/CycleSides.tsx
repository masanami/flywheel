import type { CycleSideCode } from "../api/client.ts";
import type { CycleSharedBudget, CycleSideState } from "../api/types.gen.ts";
import { CYCLE_END_REASON_LABELS, cycleStateText, label } from "../labels.ts";
import { usd } from "../usd.ts";
import { CycleStopButton, STOP_REQUESTED_TEXT } from "./CycleStopButton.tsx";
import { CYCLE_SIDE_LABELS, cycleEndReasonText } from "./cycleText.ts";

const isSideCode = (s: string): s is CycleSideCode =>
  Object.hasOwn(CYCLE_SIDE_LABELS, s);

// サイクルの側ごとの行（計画の側・実行の側・振り返りの側。並びと有無は API の sides のまま）。状態・使った額・最後に終わった理由と、走っている側だけに止めるボタン。
// 使った額は、走っていればいまのサイクルの額、走っていなければ最後に終わったサイクルの額。値は API のものを写す。
export function CycleSides({
  workspace,
  sides,
  onStopped,
}: {
  workspace: string;
  sides: CycleSideState[];
  onStopped: () => void;
}) {
  return (
    <div className="cycle-sides">
      {sides
        .filter((s) => isSideCode(s.side))
        .map((s) => {
          const side = s.side as CycleSideCode;
          const name = CYCLE_SIDE_LABELS[side];
          const running = s.state === "running" ? s.running : null;
          const spent = running ? running.spent_usd : s.last_spent_usd;
          return (
            <section
              key={side}
              className="cycle-side"
              data-testid={`cycle-side-${side}`}
              aria-labelledby={`cycle-side-${side}-title`}
            >
              <h4 id={`cycle-side-${side}-title`}>{name}</h4>
              <dl className="cycle-facts">
                <div>
                  <dt>状態</dt>
                  <dd>
                    <span
                      className="cycle-state-badge"
                      data-testid="cycle-side-state"
                      data-cycle-state={s.state}
                    >
                      {cycleStateText(s.state)}
                    </span>
                  </dd>
                </div>
                <div>
                  <dt>使った額</dt>
                  <dd data-testid="cycle-side-spent">{`${usd(spent ?? 0)} USD`}</dd>
                </div>
                <div>
                  <dt>最後に終わった理由</dt>
                  <dd data-testid="cycle-side-end-reason">
                    {cycleEndReasonText(s.last_end_reason ?? null)}
                  </dd>
                </div>
              </dl>
              {running ? (
                running.stop_requested ? (
                  <output data-testid="cycle-stop-requested">
                    {STOP_REQUESTED_TEXT}
                  </output>
                ) : (
                  <CycleStopButton
                    workspace={workspace}
                    side={side}
                    onDone={onStopped}
                  />
                )
              ) : null}
            </section>
          );
        })}
    </div>
  );
}

// すべての側で共有する費用の上限。走っている側があれば、開いている側の使った額の合計（予約があれば予約も）と上限、
// 無ければ上限だけを出す。合計は API の値。上限か利用上限に当たった印があれば、どの側も新しく始めない旨を出す。
export function CycleSharedBudgetLine({
  budget,
  anyRunning,
}: {
  budget: CycleSharedBudget;
  anyRunning: boolean;
}) {
  const limit = budget.limit_usd === null ? "—" : usd(budget.limit_usd);
  const value = anyRunning
    ? `${usd(budget.spent_usd)} / ${limit} USD${budget.reserved_usd > 0 ? `（ほかに予約 ${usd(budget.reserved_usd)} USD）` : ""}`
    : `${limit} USD`;
  return (
    <>
      <dl className="cycle-facts">
        <div>
          <dt>費用の上限（すべての側で共有）</dt>
          <dd data-testid="cycle-shared-budget">{value}</dd>
        </div>
      </dl>
      {budget.halted_by ? (
        <p className="cycle-notice" data-testid="cycle-halted">
          {`${label(CYCLE_END_REASON_LABELS, budget.halted_by)}ため、どの側も新しい実行を始めません。`}
        </p>
      ) : null}
    </>
  );
}
