import type { CycleSideCode } from "../api/client.ts";
import type { CycleSharedBudget, CycleSideState } from "../api/types.gen.ts";
import { CYCLE_END_REASON_LABELS, cycleStateText, label } from "../labels.ts";
import { Tag, type TagTone } from "../parts/Tag.tsx";
import { When } from "../parts/When.tsx";
import { formatUsd, usd } from "../usd.ts";
import { CycleStopButton, STOP_REQUESTED_TEXT } from "./CycleStopButton.tsx";
import {
  CYCLE_SIDE_DUTIES,
  CYCLE_SIDE_LABELS,
  CYCLE_TABLE_HEADERS,
  cycleEndReasonText,
} from "./cycleText.ts";

const isSideCode = (s: string): s is CycleSideCode =>
  Object.hasOwn(CYCLE_SIDE_LABELS, s);

// 状態の札の色。走っている側は動いている色、止まっているかもしれない側は誤りの色、ほかは無色。
const stateTone = (state: string): TagTone =>
  state === "running" ? "live" : state === "stale" ? "error" : "plain";

// サイクルの側の表（計画の側・実行の側・振り返りの側。並びと有無は API の sides のまま）。1 側 1 行で、
// 列は 側・状態・受け持つもの・使った額・最後に終わった理由・止める（試作 v8 の more.html の .st-cycle。#1776）。
// 止めるボタンは走っている側の行だけに置く。使った額は、走っていればいまのサイクルの額、走っていなければ
// 最後に終わったサイクルの額。値は API のものを写す。
export function CycleSides({
  workspace,
  sides,
  onStopped,
  labelledBy,
}: {
  workspace: string;
  sides: CycleSideState[];
  onStopped: () => void;
  labelledBy?: string;
}) {
  const h = CYCLE_TABLE_HEADERS;
  return (
    <div className="table-scroll">
      <table className="cycle-table" aria-labelledby={labelledBy}>
        <thead>
          <tr>
            <th scope="col">{h.side}</th>
            <th scope="col">{h.state}</th>
            <th scope="col">{h.duties}</th>
            <th scope="col">{h.spent}</th>
            <th scope="col">{h.endReason}</th>
            <th scope="col">{h.stop}</th>
          </tr>
        </thead>
        <tbody>
          {sides
            .filter((s) => isSideCode(s.side))
            .map((s) => {
              const side = s.side as CycleSideCode;
              const running = s.state === "running" ? s.running : null;
              const spent = running ? running.spent_usd : s.last_spent_usd;
              return (
                <tr key={side} data-testid={`cycle-side-${side}`}>
                  <th scope="row">{CYCLE_SIDE_LABELS[side]}</th>
                  <td>
                    <Tag
                      tone={stateTone(s.state)}
                      data-testid="cycle-side-state"
                    >
                      {cycleStateText(s.state)}
                    </Tag>
                  </td>
                  <td>{CYCLE_SIDE_DUTIES[side]}</td>
                  <td data-testid="cycle-side-spent">
                    {formatUsd(spent ?? 0)}
                  </td>
                  <td data-testid="cycle-side-end-reason">
                    {cycleEndReasonText(s.last_end_reason ?? null)}
                    {s.last_end_reason && s.last_ended_at ? (
                      <>
                        {" "}
                        <When className="hint" at={s.last_ended_at} />
                      </>
                    ) : null}
                  </td>
                  <td>
                    {running ? (
                      running.stop_requested ? (
                        <output
                          className="hint"
                          data-testid="cycle-stop-requested"
                        >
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
                  </td>
                </tr>
              );
            })}
        </tbody>
      </table>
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
    ? `${usd(budget.spent_usd)} / ${limit} USD${budget.reserved_usd > 0 ? `（ほかに予約 ${formatUsd(budget.reserved_usd)}）` : ""}`
    : `${limit} USD`;
  return (
    <>
      <p className="hint cycle-shared-budget">
        費用の上限（すべての側で共有）:{" "}
        <span data-testid="cycle-shared-budget">{value}</span>
      </p>
      {budget.halted_by ? (
        <p className="cycle-halted" data-testid="cycle-halted">
          {`${label(CYCLE_END_REASON_LABELS, budget.halted_by)}ため、どの側も新しい実行を始めません。`}
        </p>
      ) : null}
    </>
  );
}
