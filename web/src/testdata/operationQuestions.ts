// core が実際に立てた操作の問い（上げるフローの実物の待ちと、実物の失敗の出力が入力）を、状況の口が返す JSON の形で固定したもの。
// 元: internal/core の TestOperationQuestionsRealGolden → internal/view の TestOperationQuestionsRealWebGolden が、
// web/src/testdata/operation-questions.json を固定する（口の出力とずれたら Go の試験が落ちる）。画面の試験・偽のデータはこれを入力にする。
// 理由・選択肢の名前・効果の文を、ここへ書き写さない。
import type { OperationQuestion } from "../api/types.gen.ts";
import raw from "./operation-questions.json" with { type: "json" };

// 題名（challenge_title）は場面の名前:
//   検査の失敗の待ち: promotion-failed / promotion-failed-rerun-exhausted（やり直す回数を使い切った）/ linux-ci-failed
//   直せずに終わった依頼: sync_conflict / promotion_gate_red / promotion_gate_rerun_exhausted / linux_ci_red / linux_ci_rerun_exhausted
export const realOperationQuestions = raw as unknown as OperationQuestion[];

export function realQuestion(scenario: string): OperationQuestion {
  const q = realOperationQuestions.find((x) => x.challenge_title === scenario);
  if (q === undefined) throw new Error(`実物の問いに ${scenario} がありません`);
  return structuredClone(q);
}
