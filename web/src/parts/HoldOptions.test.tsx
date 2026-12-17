import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { type HoldAnswerState, HoldOptions } from "./HoldOptions.tsx";

afterEach(cleanup);

const state: HoldAnswerState = {
  phaseOf: () => ({ kind: "idle" }),
  failureOf: () => null,
  orphanFailures: [],
  staleChecks: {},
  activeIds: [],
  present: () => () => {},
  answer: async () => {},
};

it("説明が見出しと同じ文の選択肢は、同じ語を 2 回並べない（説明が違えば出す）", () => {
  render(
    <HoldOptions
      hold={{
        hold_id: "H-1",
        check: "c1",
        options: [
          {
            id: "o1",
            label: "やり直す",
            description: "やり直す",
            button: true,
          },
          {
            id: "o2",
            label: "中止する",
            description: "作業を止める",
            button: true,
          },
        ],
      }}
      state={state}
    />,
  );
  const items = screen.getAllByRole("listitem");
  // 名前はボタンの 1 か所だけ。同じ文の説明は出ない。
  expect(items[0]?.textContent?.split("やり直す").length).toBe(2);
  expect(items[1]).toHaveTextContent("作業を止める");
});

it("ボタンで選べる選択肢は名前をボタンのラベルにだけ出し、見出しを重ねない。説明はボタンの下に補足として出る", () => {
  render(
    <HoldOptions
      hold={{
        hold_id: "H-1",
        check: "c1",
        options: [
          {
            id: "o1",
            label: "推奨のまま進める",
            description: "スーパーバイザーの推奨で進める",
            button: true,
          },
        ],
      }}
      state={state}
    />,
  );
  const item = screen.getByRole("listitem");
  expect(item.querySelector("b")).toBeNull();
  expect(screen.getAllByText("推奨のまま進める")).toHaveLength(1);
  const button = screen.getByRole("button", { name: "推奨のまま進める" });
  const note = screen.getByTestId("hold-option-note");
  expect(note).toHaveTextContent("スーパーバイザーの推奨で進める");
  // 補足はボタンの後ろ（下）に出る
  expect(
    button.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
});

it("ボタンで選べない選択肢は、名前と「対話で伝えてください」を今までどおり出す", () => {
  render(
    <HoldOptions
      hold={{
        hold_id: "H-1",
        check: "c1",
        options: [
          {
            id: "o1",
            label: "別の方法で決める",
            description: "",
            button: false,
          },
        ],
      }}
      state={state}
    />,
  );
  const item = screen.getByRole("listitem");
  expect(item.querySelector("b")).toHaveTextContent("別の方法で決める");
  expect(screen.getByTestId("hold-option-conversation")).toHaveTextContent(
    "対話で伝えてください",
  );
  expect(screen.queryByRole("button")).toBeNull();
});

it.each([undefined, null, "", 123])(
  "照合値が無効なら説明と対話の案内だけを表示する（%s）",
  (check) => {
    render(
      <HoldOptions
        hold={{
          hold_id: "H-1",
          check: check as string,
          options: [
            {
              id: "o1",
              label: "はい",
              description: "表示します",
              button: true,
            },
          ],
        }}
        state={state}
      />,
    );
    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByText("はい")).toBeVisible();
    expect(screen.getByText("表示します")).toBeVisible();
    expect(screen.getByText("対話で伝えてください")).toBeVisible();
  },
);
