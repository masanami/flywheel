import type { ShowCardResponse, StageIssue } from "../api/types.gen.ts";
import { IssuesView } from "../parts/StagesDetail.tsx";
import { ISSUES_HEADING } from "../screens/challenge/words.ts";

// 計画の承認待ちのとき、最新版の計画の問いのうち回答の記録が無いものを
// 「決めてほしいこと」に出す。回答つきの論点は課題の詳細の応答の plans[].topics が持つ
// （plans[].spec は J2 の出力そのままで回答を含まない）ので、ほかの API は読まない。
// 同じ問いが旧形式（legacyIssues）にもある場合は構造化計画を優先する。
export function PlanIssues({
  show,
  legacyIssues,
}: {
  show: ShowCardResponse;
  legacyIssues: StageIssue[];
}) {
  const latest = [...show.plans].sort((a, b) => b.version - a.version)[0];
  const questions = latest?.topics.flatMap((t) => t.questions) ?? [];
  const texts = questions.map((q) => q.question);
  const legacy = legacyIssues.filter((q) => !texts.includes(q.question));
  const pending =
    show.challenge.status === "awaiting_plan_approval"
      ? questions.filter((q) => q.answer === null)
      : [];
  const issues = [...legacy, ...pending];
  return issues.length ? (
    <IssuesView issues={issues} detail heading={ISSUES_HEADING} />
  ) : null;
}
