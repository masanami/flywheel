// 「上げる途中の問い」専用の種（`?mock=operation-question`）。既定の件数・課題の並びは変えない。
// 承認の後に、上げるフローが検査の失敗（直す・やり直す・やめる）と、衝突を直せずに終わったこと
// （回答を付けて上げ直す・やめる）を、あなた待ちに出す。選択肢の名前と効果は、本物の core が返す文の形。
import type { OperationQuestion } from "../../api/types.gen.ts";
import { type MockWorkspace, iso, mk } from "./helpers.ts";

const question = (
  id: number,
  challengeId: string,
  title: string,
  reason: string,
  options: OperationQuestion["options"],
): OperationQuestion => ({
  answer: null,
  answer_command: `flywheel answer OP-${id} --option <選択肢> [--answer <文>]`,
  challenge_id: challengeId,
  challenge_title: title,
  closed_at: null,
  handed_at: null,
  id,
  note_undelivered: false,
  operation_id: `OP-${id}`,
  options,
  raised_at: iso(45),
  reason,
});

export function operationQuestionSeed(
  ws: Record<string, MockWorkspace>,
): Record<string, MockWorkspace> {
  const alpha = ws.alpha;
  if (!alpha) throw new Error("alpha がありません");
  alpha.items = [
    mk("C-120", "検査が落ちた上げる依頼", "done", {
      operationQuestions: [
        question(
          7,
          "C-120",
          "検査が落ちた上げる依頼",
          `main に入れる前の検査が落ちたため、取り込みを止めています。\n--- FAIL: TestSomething <b>x</b>\nexit status 1 ${"x".repeat(200)}`,
          [
            {
              id: "fix",
              label: "直す",
              effect: "落ちた検査を AI が直してから、検査をやり直します。",
            },
            {
              id: "rerun",
              label: "やり直す",
              effect: "直さずに、もう一度検査を回します。",
            },
            {
              id: "abort",
              label: "やめる",
              effect: "main に入れるのを中止します。",
            },
          ],
        ),
      ],
    }),
    mk("C-121", "衝突を直せなかった上げる依頼", "done", {
      operationQuestions: [
        question(
          8,
          "C-121",
          "衝突を直せなかった上げる依頼",
          "main との衝突を、AI が直せずに終わりました。どちらを残すか決められませんでした。",
          [
            {
              id: "retry",
              label: "回答を付けて上げ直す",
              effect:
                "回答の文を直す AI に渡して、上げ直します（回答の文が要ります）。",
            },
            {
              id: "abort",
              label: "やめる",
              effect: "main に入れるのを中止します。",
            },
          ],
        ),
      ],
    }),
  ];
  return ws;
}
