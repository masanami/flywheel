import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { api } from "../api/client.ts";
import { createMockApi } from "../mock/api.ts";
import { MockStore } from "../mock/store.ts";
import { CycleScopePanel } from "./CycleScopePanel.tsx";

afterEach(() => vi.restoreAllMocks());

it("保存に失敗しても保存済みの対象・子孫・依存待ちを維持する", async () => {
  const mock = createMockApi(new MockStore(), { latencyMs: 0 });
  const { challenges } = await mock.challenges("beta");
  const save = vi
    .spyOn(api, "setCycleScope")
    .mockRejectedValue(new Error("失敗"));
  const onSaved = vi.fn();
  render(
    <CycleScopePanel
      workspace="beta"
      challenges={challenges}
      scope={{
        selected: ["C-1"],
        descendants: ["C-2"],
        missing: [],
        waiting: [{ challenge_id: "C-1", dependency_id: "C-3" }],
      }}
      running
      onSaved={onSaved}
    />,
  );
  fireEvent.click(screen.getByText("対象を選択・変更・解除"));
  fireEvent.click(screen.getByRole("checkbox", { name: /C-2 デプロイ/ }));
  fireEvent.click(screen.getByRole("button", { name: "絞り込みを保存" }));
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "保存できませんでした",
  );
  expect(save).toHaveBeenCalledWith("beta", ["C-1", "C-2"], false);
  expect(screen.getByTestId("cycle-scope-state")).toHaveTextContent(
    "絞り込み中：1件",
  );
  expect(screen.getByText(/C-2.*自動追加/)).toBeInTheDocument();
  expect(screen.getByText(/範囲外の依存先 C-3/)).toBeInTheDocument();
  expect(onSaved).not.toHaveBeenCalled();
});
