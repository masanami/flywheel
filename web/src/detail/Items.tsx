import type { ShowCardResponse } from "../api/types.gen.ts";
import { chatCost } from "../chat/texts.ts";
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

export function StatusBand({ show }: { show: ShowCardResponse }) {
  const { card, tree, challenge } = show;
  return (
    <div className="detail-status-band">
      <div className="detail-status" data-testid="detail-status">
        <ProgressCategory progress={card.progress} state={card.state} />
        {card.progress && <ProgressDetails progress={card.progress} />}
      </div>
      <dl className="detail-items">
        <div>
          <dt>{COST_LABEL}</dt>
          <dd>
            <b data-testid="cost">{usd(tree.cost_usd)}</b> USD
            <div data-testid="spec-cost">
              仕様づくり <b>{chatCost(challenge.spec_cost_usd)}</b>
              {SPEC_COST_NOTE}
            </div>
          </dd>
        </div>
        {tree.budget_usd !== null && (
          <div>
            <dt>{BUDGET_LABEL}</dt>
            <dd>
              <b data-testid="budget">{usd(tree.budget_usd)}</b> USD
            </dd>
          </div>
        )}
      </dl>
    </div>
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
