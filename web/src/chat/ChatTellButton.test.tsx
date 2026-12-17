import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { ChatTellButton } from "./ChatTellButton.tsx";
import { ChatContext } from "./context.ts";

it("押すと、下書きを渡して openAndFocus を 1 回だけ呼ぶ（送信の口は持たない）", () => {
  const openAndFocus = vi.fn();
  render(
    <ChatContext.Provider value={{ openAndFocus, reportTask: () => {} }}>
      <ChatTellButton draft="下書き" />
    </ChatContext.Provider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "対話の欄で伝える" }));
  expect(openAndFocus).toHaveBeenCalledTimes(1);
  expect(openAndFocus).toHaveBeenCalledWith("下書き");
});

it("2 つ並ぶときは、読み上げ用の名前に何についてのボタンかが入る", () => {
  render(
    <>
      <ChatTellButton draft="a" subject="フロー甲" />
      <ChatTellButton draft="b" subject="フロー乙" />
    </>,
  );
  expect(
    screen.getByRole("button", {
      name: "対話の欄で伝える（フロー甲について）",
    }),
  ).toBeInTheDocument();
  expect(
    screen.getByRole("button", {
      name: "対話の欄で伝える（フロー乙について）",
    }),
  ).toBeInTheDocument();
  expect(screen.getAllByRole("button")).toHaveLength(2);
});
