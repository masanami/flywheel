import { useCallback, useEffect, useRef, useState } from "react";

// 判断の操作（計画の承認と却下・提案の採用と見送り・完了の承認・完了だけ承認・差し戻し・問いへの回答）を押した場所の反応。
// 送っている間は「送っています」、受け付けたら「✓ …」を 2 秒、失敗したら元の文字に戻して理由を出す
// （docs/features/operation-feedback.md 機能要件 2・3・6）。文はここ 1 か所で作る。

export const SENDING_LABEL = "送っています";
export const ACCEPTED_MS = 2000;

export type DecisionOp =
  | "plan_approve"
  | "plan_reject"
  | "proposal_adopt"
  | "proposal_pass"
  | "completion_approve"
  | "completion_hold"
  | "completion_reject"
  | "answer"
  | "operation_answer";

const ACCEPTED_TEXTS: Record<
  Exclude<DecisionOp, "answer" | "operation_answer">,
  string
> = {
  plan_approve: "✓ 承認しました",
  plan_reject: "✓ 却下しました",
  proposal_adopt: "✓ 採用しました",
  proposal_pass: "✓ 見送りました",
  completion_approve: "✓ 承認しました",
  completion_hold: "✓ 完了だけ承認しました",
  completion_reject: "✓ 差し戻しました",
};

// 「Y」は選んだ選択肢の語。
export const acceptedText = (op: DecisionOp, choice = ""): string =>
  op === "answer" || op === "operation_answer"
    ? `✓ 「${choice}」で答えました`
    : ACCEPTED_TEXTS[op];

const FAILED_TEXTS: Record<DecisionOp, (title: string) => string> = {
  plan_approve: (t) => `「${t}」の計画を承認できませんでした。`,
  plan_reject: (t) => `「${t}」の計画を却下できませんでした。`,
  proposal_adopt: (t) => `「${t}」の提案を採用できませんでした。`,
  proposal_pass: (t) => `「${t}」の提案を見送れませんでした。`,
  completion_approve: (t) => `「${t}」の完了を承認できませんでした。`,
  completion_hold: (t) => `「${t}」の完了を承認できませんでした。`,
  completion_reject: (t) => `「${t}」の完了を差し戻せませんでした。`,
  answer: (t) => `「${t}」の問いに答えられませんでした。`,
  operation_answer: (t) => `「${t}」の上げる途中の問いに答えられませんでした。`,
};

// 押した場所が画面に無いときに右下へ出す失敗の文。理由は押した場所に出すときと同じ出し分けの文。
export const failureText = (
  op: DecisionOp,
  title: string,
  reason: string,
): string => `${FAILED_TEXTS[op](title)}（${reason}）`;

export type DecisionPhase =
  | { kind: "idle" }
  | { kind: "sending"; op: DecisionOp }
  | { kind: "accepted"; op: DecisionOp; text: string };

const IDLE: DecisionPhase = { kind: "idle" };

export interface DecisionFlow {
  phase: DecisionPhase;
  // 押した場所が画面にあるか（外れていれば、失敗は右下の知らせに出す）。
  alive: { current: boolean };
  // 送り始める。送っている間・✓ の間は false（同じ判断を 2 回送らない）。
  begin: (op: DecisionOp) => boolean;
  // 受け付けた。2 秒の後に idle へ戻す。
  accept: (op: DecisionOp, choice?: string) => void;
  // 失敗した。すぐ idle へ戻す（元の文字に戻る）。
  fail: () => void;
}

// 同じ課題への判断を送っている間（部品が閉じられて開き直されても）、同じ判断を二重に送らない鍵。
const inflight = new Set<string>();

// scope は課題ごとの鍵（無ければ部品の中だけで二重送信を防ぐ）。
export function useDecisionFlow(scope?: string): DecisionFlow {
  const [phase, setPhase] = useState<DecisionPhase>(IDLE);
  const lock = useRef(false);
  const alive = useRef(true);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const release = useCallback(() => {
    lock.current = false;
    if (scope !== undefined) inflight.delete(scope);
  }, [scope]);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      // ✓ の待ちで外れたときは、鍵を戻す（送っている間に外れたときは、応答が来るまで持つ）。
      if (timer.current !== null) {
        clearTimeout(timer.current);
        release();
      }
    };
  }, [release]);
  const begin = useCallback(
    (op: DecisionOp) => {
      if (lock.current || (scope !== undefined && inflight.has(scope)))
        return false;
      lock.current = true;
      if (scope !== undefined) inflight.add(scope);
      setPhase({ kind: "sending", op });
      return true;
    },
    [scope],
  );
  const accept = useCallback(
    (op: DecisionOp, choice = "") => {
      if (!alive.current) {
        release();
        return;
      }
      setPhase({ kind: "accepted", op, text: acceptedText(op, choice) });
      timer.current = setTimeout(() => {
        timer.current = null;
        release();
        setPhase(IDLE);
      }, ACCEPTED_MS);
    },
    [release],
  );
  const fail = useCallback(() => {
    release();
    if (alive.current) setPhase(IDLE);
  }, [release]);
  return { phase, alive, begin, accept, fail };
}

// 送っている間と ✓ の間は、親が「この場所をいま消さない」ために知る。
export const isActive = (p: DecisionPhase): boolean => p.kind !== "idle";
