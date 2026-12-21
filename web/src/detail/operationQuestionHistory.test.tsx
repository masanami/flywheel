import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import type { OperationQuestion } from "../api/types.gen.ts";
import { OperationQuestionHistory } from "./OperationQuestionHistory.tsx";

afterEach(cleanup);

const q = (over: Partial<OperationQuestion>): OperationQuestion => ({
  answer: null,
  challenge_id: "C-1",
  challenge_title: "課題",
  closed_at: null,
  handed_at: null,
  id: 1,
  note_undelivered: false,
  operation_id: "OP-1",
  options: [{ effect: "e", id: "fix", label: "直す" }],
  raised_at: "2026-12-01T00:00:00Z",
  reason: "検査が落ちた <i>x</i>",
  ...over,
});

it("問いが無ければ何も出さない", () => {
  const { container } = render(<OperationQuestionHistory questions={[]} />);
  expect(container).toBeEmptyDOMElement();
});

it("回答待ち・回答済み（選んだ名前と添えた文）を出し、理由と文は HTML として解釈しない", () => {
  render(
    <OperationQuestionHistory
      questions={[
        q({}),
        q({
          id: 2,
          operation_id: "OP-2",
          answer: {
            answered_at: "2026-12-01T01:00:00Z",
            answered_by: "owner",
            channel: "ui",
            option: "fix",
            relay_quote: null,
            relay_session: null,
            text: "直して <b>x</b>",
            verification: "none",
          },
        }),
      ]}
    />,
  );
  const items = screen.getAllByTestId("operation-question-history-item");
  expect(items).toHaveLength(2);
  expect(
    within(items[0] as HTMLElement).getByTestId("operation-question-state"),
  ).toHaveTextContent("回答待ち");
  expect(
    within(items[1] as HTMLElement).getByTestId("operation-question-state"),
  ).toHaveTextContent("回答済み: 直す");
  expect(items[1]).toHaveTextContent("直して <b>x</b>");
  expect([...document.querySelectorAll("b")].map((e) => e.textContent)).toEqual(
    ["OP-1", "OP-2"],
  );
  expect(
    screen.getByTestId("operation-question-history").querySelector("i"),
  ).toBeNull();
});
