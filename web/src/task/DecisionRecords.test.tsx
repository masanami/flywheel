import { expect, test } from "vitest";
import {
  WHO_ME_RELAYED,
  WHO_ME_TTY,
  WHO_ME_UI,
  WHO_ME_UI_BUTTON,
} from "../labels.ts";
import { answeredBy, decisionRows } from "./DecisionRecords.tsx";

const hold = (channel: string | null, verification: string | null) => ({
  answered_channel: channel,
  answered_verification: verification,
});

test("答えた経路の記録が無いときは null を返す（代わりの文言は呼び出し側が決める）", () => {
  expect(answeredBy(hold(null, null))).toBeNull();
  expect(answeredBy(hold(null, "relayed"))).toBeNull();
});

test("経路 ui は、画面のボタンで答えたと出す", () => {
  expect(answeredBy(hold("ui", null))).toBe(WHO_ME_UI_BUTTON);
  expect(answeredBy(hold("ui", null))).not.toBe(WHO_ME_UI);
});

test("ui 以外の経路は、本人確認の方式と経路から決める", () => {
  expect(answeredBy(hold("cli", "relayed"))).toBe(WHO_ME_RELAYED);
  expect(answeredBy(hold("cli", "tty_confirm"))).toBe(WHO_ME_TTY);
  expect(answeredBy(hold("api", null))).toBe("api");
});

test("意思決定の記録: 説明を持つ問いの回答は表示名で出し、説明の無い問いは元の値のまま", () => {
  const h = (id: string, explanation: unknown) => ({
    hold_id: id,
    task_id: "T-1",
    kind: "human",
    answer: "fix",
    answer_option: "o1",
    answered_at: "2026-12-18T00:00:00Z",
    raised_at: "2026-12-18T00:00:00Z",
    answered_channel: "ui",
    answered_verification: null,
    relay_quote: null,
    options: [{ id: "o1", label: "fix", description: "", button: true }],
    explanation,
  });
  const show = {
    approvals: [],
    supervisor_actions: [],
    holds: [
      h("H-1", {
        options: [{ id: "o1", label: "試験を直す", effect: "e" }],
      }),
      h("H-2", null),
    ],
  };
  const rows = decisionRows(
    show as never,
    { id: "T-1", verification: null, added: null } as never,
  );
  expect(rows.map((r) => r.what)).toEqual([
    "問いに答えた: 試験を直す",
    "問いに答えた: fix",
  ]);
});
