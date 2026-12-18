import type { ChallengeImpact } from "../api/types.gen.ts";
import { IMPACT_MAIN_MERGE_LABEL, IMPACT_MAIN_MERGE_TITLE } from "../labels.ts";
import { formatUsd } from "../usd.ts";

// 取り込み元の Issue の番号の札（試作 v8 の .tag-issue。枠だけの灰の小さな札）。番号が無ければ何も出さない。
// href があれば、別のタブで開くリンクにする（行き先は呼び出し側が safeHref を通した値。無ければ文字だけ）。
export function IssueNumberTag({
  number,
  href,
}: {
  number?: number | null;
  href?: string | null;
}) {
  if (number == null) return null;
  if (href)
    return (
      <a
        className="issue-tag"
        data-testid="issue-number"
        href={href}
        target="_blank"
        rel="noopener noreferrer"
      >
        #{number}
      </a>
    );
  return (
    <span className="issue-tag" data-testid="issue-number">
      #{number}
    </span>
  );
}

// 承認したときの影響の札（試作 v8 の .v3-impact）。main マージは人の番の橙の太字、費用の上限は無色。
// 値が無ければ何も出さない（空を偽の値で埋めない）。
export function ImpactTag({ impact }: { impact?: ChallengeImpact | null }) {
  if (!impact) return null;
  if (impact.main_merge) {
    return (
      <span
        className="impact-tag"
        data-impact="main_merge"
        data-testid="impact"
        title={IMPACT_MAIN_MERGE_TITLE}
      >
        {IMPACT_MAIN_MERGE_LABEL}
      </span>
    );
  }
  if (impact.budget_limit_usd != null) {
    return (
      <span
        className="impact-tag"
        data-impact="budget_limit"
        data-testid="impact"
        title={`承認すると費用の上限が ${formatUsd(impact.budget_limit_usd)} になる`}
      >
        費用 {formatUsd(impact.budget_limit_usd)} まで
      </span>
    );
  }
  return null;
}
