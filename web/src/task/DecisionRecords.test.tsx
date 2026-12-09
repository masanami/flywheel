import { expect, test } from "vitest";
import {
  WHO_ME_RELAYED,
  WHO_ME_TTY,
  WHO_ME_UI,
  WHO_ME_UI_BUTTON,
} from "../labels.ts";
import { answeredBy } from "./DecisionRecords.tsx";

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
