import { NO_OPEN_QUESTIONS_TEXT } from "../labels.ts";
import { PlanQuestionView } from "./PlanQuestionView.tsx";
import type { OpenQuestion } from "./planSummary.ts";

// 「決めてほしいこと」の中身。答えが要る問いだけを、選択肢・おすすめの印・選ぶとどうなるかと一緒に出す。
// 選択肢は押せる形にしない。1 つも無ければ無い旨を出す。あなた待ちの要約と、詳細ページの節で同じものを使う。
export function OpenQuestionList({ items }: { items: OpenQuestion[] }) {
  if (items.length === 0)
    return <p data-testid="open-questions-none">{NO_OPEN_QUESTIONS_TEXT}</p>;
  return (
    <div data-testid="open-questions">
      {items.map(({ q }) => (
        <PlanQuestionView key={q.number} q={q} showExample />
      ))}
    </div>
  );
}
