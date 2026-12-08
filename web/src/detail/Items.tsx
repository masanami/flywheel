import type { ShowCardResponse } from "../api/types.gen.ts";
import {
  ProgressCategory,
  ProgressDetails,
} from "../parts/ChallengeProgress.tsx";
import { safeHref } from "../safeHref.ts";
import {
  BUDGET_LABEL,
  COST_LABEL,
  SOURCE_HEADING,
  SPEC_COST_NOTE,
} from "../screens/challenge/words.ts";
import { usd } from "../usd.ts";

// 判断の箱の頭の 1 行: 課題の区分とステップ・タスクの進み（試作 v8 の .st-judge.running h3）。
// 人の番の箱では、頭は種類の札（Waiting）なので、区分の「あなた待ち」は重ねて出さない。ステップ・タスクの進みがあればそれだけ出す。
export function JudgeStatus({
  show,
  humanTurn,
}: { show: ShowCardResponse; humanTurn: boolean }) {
  const { card } = show;
  const p = card.progress;
  const hideCategory = humanTurn && p?.category === "awaiting_human";
  if (
    hideCategory &&
    !p?.step?.id &&
    p?.tasks_done == null &&
    p?.tasks_total == null
  )
    return null;
  return (
    <div className="detail-status" data-testid="detail-status">
      {hideCategory ? null : (
        <ProgressCategory progress={card.progress} state={card.state} />
      )}
      {p && <ProgressDetails progress={p} />}
    </div>
  );
}

// 判断の箱の下端の、使った額と上限（試作 v8 の .v3-used）。仕様づくりの額は実装の予算に数えないので、別に添える。
export function JudgeUsed({ show }: { show: ShowCardResponse }) {
  const { tree, challenge } = show;
  return (
    <p className="detail-used" data-testid="detail-used">
      {COST_LABEL} <b data-testid="cost">{usd(tree.cost_usd)}</b> USD
      {tree.budget_usd !== null && (
        <>
          ／{BUDGET_LABEL} <b data-testid="budget">{usd(tree.budget_usd)}</b>{" "}
          USD
        </>
      )}
      <span className="detail-used-spec" data-testid="spec-cost">
        仕様づくり <b>{usd(challenge.spec_cost_usd)}</b> USD{SPEC_COST_NOTE}
      </span>
    </p>
  );
}

export function SourceInfo({ show }: { show: ShowCardResponse }) {
  const { source_binding: binding, source_children: children } = show;
  if (!binding) return null;
  return (
    <dl className="detail-items">
      <div>
        <dt>{SOURCE_HEADING}</dt>
        <dd>
          <a
            href={safeHref(binding.url) ?? "#"}
            target="_blank"
            rel="noopener noreferrer"
          >
            上流を開く
          </a>{" "}
          <span>
            取り込み元の子{" "}
            <b data-testid="source-children-count">{children.length}</b> 件
          </span>
        </dd>
      </div>
    </dl>
  );
}
