import type { CycleWork } from "../api/types.gen.ts";
import { CycleStartButton } from "./CycleStartButton.tsx";

export const NO_CYCLE_WORK_TEXT =
  "進められるものが無いので、サイクルは始めません。";

// サイクルを回すと進むものの合計と「サイクルを回す」のボタン。「その他」の画面が使う。件数は API の値をそのまま出す。
// 止まっているかもしれないときは、ボタンが確かめをはさんで片付けてから始める。
export function CycleWorkPart({
  workspace,
  work,
  cycleState,
}: {
  workspace: string;
  work: CycleWork | undefined;
  cycleState: string;
}) {
  return (
    <section
      aria-labelledby="cycle-work-title"
      className="now-block"
      data-testid="cycle-work"
    >
      <h3 id="cycle-work-title">
        サイクルを回すと進むもの（
        <span data-testid="cycle-work-total">{work ? work.total : "—"}</span>{" "}
        件）
      </h3>
      {work && work.total === 0 ? <p>{NO_CYCLE_WORK_TEXT}</p> : null}
      <CycleStartButton
        workspace={workspace}
        total={work?.total ?? 0}
        cycleState={cycleState}
      />
    </section>
  );
}
