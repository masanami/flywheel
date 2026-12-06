import type { PlanTopic } from "../api/types.gen.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { PlanQuestionView } from "./PlanQuestionView.tsx";

// 計画の論点 1 件（決めたことと、決めてほしい問い・推奨）。計画の承認の画面と「あなた待ち」の行で同じもの。
export function PlanTopicView({ topic }: { topic: PlanTopic }) {
  return (
    <article className="plan-topic" data-testid="plan-topic">
      <h4>{topic.title}</h4>
      <Markdown text={topic.decision} />
      {topic.questions.map((q) => (
        <PlanQuestionView key={q.number} q={q} />
      ))}
    </article>
  );
}
