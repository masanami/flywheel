// 「上げる途中の問い」専用の種（`?mock=operation-question`）。既定の件数・課題の並びは変えない。
// 承認の後に、上げるフローが検査の失敗（試験を直す・もう一度検査する・やめる）と、衝突を直せずに終わったこと
// （回答を付けて上げ直す・やめる）を、あなた待ちに出す。問いの中身（理由・選択肢の名前と効果）は、本物の core が立てた問い
// （web/src/testdata/operation-questions.json）をそのまま使う。ここで書き写さない。
import { realQuestion } from "../../testdata/operationQuestions.ts";
import { type MockWorkspace, mk } from "./helpers.ts";

export function operationQuestionSeed(
  ws: Record<string, MockWorkspace>,
): Record<string, MockWorkspace> {
  const alpha = ws.alpha;
  if (!alpha) throw new Error("alpha がありません");
  const onChallenge = (
    scenario: string,
    challengeId: string,
    title: string,
  ) => ({
    ...realQuestion(scenario),
    challenge_id: challengeId,
    challenge_title: title,
  });
  alpha.items = [
    mk("C-120", "検査が落ちた上げる依頼", "done", {
      operationQuestions: [
        onChallenge("promotion-failed", "C-120", "検査が落ちた上げる依頼"),
      ],
    }),
    mk("C-121", "衝突を直せなかった上げる依頼", "done", {
      operationQuestions: [
        onChallenge("sync_conflict", "C-121", "衝突を直せなかった上げる依頼"),
      ],
    }),
  ];
  return ws;
}
