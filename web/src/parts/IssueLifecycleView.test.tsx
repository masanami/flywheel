import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { api } from "../api/client.ts";
import type { IssueLifecycle } from "../api/types.gen.ts";
import { IssueLifecycleView } from "./IssueLifecycleView.tsx";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});
const failed: IssueLifecycle = {
  target: "C-1",
  title: "確認済み課題",
  url: "https://github.com/o/r/issues/7",
  repo: "o/r",
  create_state: "done",
  create_failures: 0,
  create_error: "",
  close_state: "commented",
  close_failures: 3,
  close_error: "通信失敗",
};
it("クローズの失敗理由と対象を表示し、再試行を押すと結果を表示する", async () => {
  const request = vi
    .spyOn(api, "closeIssue")
    .mockResolvedValue({
      ...failed,
      close_state: "done",
      close_failures: 0,
      close_error: "",
    });
  render(<IssueLifecycleView agentName="w" status={failed} />);
  expect(screen.getByText(/通信失敗/)).toBeInTheDocument();
  expect(screen.getByRole("link")).toHaveAttribute("href", failed.url);
  fireEvent.click(screen.getByRole("button", { name: "クローズを再試行" }));
  await waitFor(() =>
    expect(
      screen.queryByRole("button", { name: "クローズを再試行" }),
    ).not.toBeInTheDocument(),
  );
  expect(request).toHaveBeenCalledWith("w", "C-1");
  expect(screen.getByText(/クローズ: 完了/)).toBeInTheDocument();
});
