import { useEffect, useRef, useState } from "react";
import type { ShowCardResponse } from "../api/types.gen.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { ClampedText } from "../parts/ClampedText.tsx";
import {
  PLAN_HEADING,
  PLAN_VERSIONS_LABEL,
} from "../screens/challenge/words.ts";
import { shortTime } from "../when.ts";

// 計画の本文は長いので、畳むときの行数を多めにする。
const PLAN_LINES = 12;

export function Body({ text, lines }: { text: string; lines?: number }) {
  return (
    <ClampedText resetKey={text} lines={lines}>
      <Markdown text={text} />
    </ClampedText>
  );
}

// 計画の本文を末尾に置く。旧 /plan の入口では開いて移動する。
export function PlanView({
  show,
  focusPlan,
}: { show: ShowCardResponse; focusPlan: boolean }) {
  const plans = [...show.plans].sort((a, b) => a.version - b.version);
  const latest = plans.at(-1)?.version ?? null;
  const [picked, setPicked] = useState<number | null>(null);
  const version =
    picked !== null && plans.some((p) => p.version === picked)
      ? picked
      : latest;
  const plan = plans.find((p) => p.version === version);
  const ref = useRef<HTMLDetailsElement>(null);
  const hasPlan = plans.some((p) => p.body.trim());
  useEffect(() => {
    if (!hasPlan || !ref.current) return;
    ref.current.open = focusPlan;
    if (focusPlan) ref.current.scrollIntoView?.({ block: "start" });
  }, [focusPlan, hasPlan]);
  if (!plan || !hasPlan) return null;
  return (
    <div className="detail-plan" data-testid="detail-plan-view">
      <details ref={ref} className="detail-section" data-testid="plan-body">
        <summary>{PLAN_HEADING}</summary>
        {plans.length > 1 ? (
          <div className="plan-versions" aria-label={PLAN_VERSIONS_LABEL}>
            {plans.map((p) => (
              <button
                key={p.version}
                type="button"
                aria-pressed={p.version === version}
                onClick={() => setPicked(p.version)}
              >
                v{p.version}
              </button>
            ))}
          </div>
        ) : null}
        <p className="detail-plan-meta">
          v{plan.version}（
          <time dateTime={plan.created_at}>{shortTime(plan.created_at)}</time>）
        </p>
        {plan.body.trim() && <Body text={plan.body} lines={PLAN_LINES} />}
      </details>
    </div>
  );
}
