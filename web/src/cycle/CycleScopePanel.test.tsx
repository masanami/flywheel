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

it("消失だけを除いて保存し、完了・取り下げの選択を維持する", async () => {
  const mock = createMockApi(new MockStore(), { latencyMs: 0 });
  const { challenges } = await mock.challenges("beta");
  const base = challenges[0];
  const activeChallenge = challenges[1];
  if (!base || !activeChallenge)
    throw new Error("課題の試験データがありません");
  const items = [
    ...challenges,
    { ...base, id: "C-97", title: "古い課題一覧に残る課題" },
    {
      ...base,
      id: "C-90",
      title: "完了済み",
      status: "done",
      status_label: "完了",
    },
    {
      ...base,
      id: "C-91",
      title: "取り下げ済み",
      status: "withdrawn",
      status_label: "取り下げ",
    },
    {
      ...base,
      id: "C-92",
      title: "未選択の完了",
      status: "done",
      status_label: "完了",
    },
  ];
  const save = vi.spyOn(api, "setCycleScope").mockResolvedValue({
    selected: ["C-98", "C-90", "C-91", "C-2"],
    missing: [],
    descendants: [],
    waiting: [],
  });
  render(
    <CycleScopePanel
      workspace="beta"
      challenges={items}
      scope={{
        selected: ["C-99", "C-98", "C-97", "C-90", "C-91"],
        missing: ["C-99", "C-97"],
        descendants: [],
        waiting: [],
      }}
      running={false}
      onSaved={vi.fn()}
    />,
  );
  fireEvent.click(screen.getByText("対象を選択・変更・解除"));
  expect(
    screen.queryByRole("checkbox", { name: /C-92/ }),
  ).not.toBeInTheDocument();
  expect(screen.getByRole("checkbox", { name: /C-90.*完了/ })).toBeChecked();
  expect(
    screen.getByRole("checkbox", { name: /C-91.*取り下げ/ }),
  ).toBeChecked();
  expect(
    screen.getByRole("checkbox", { name: /^C-99\s*（消失）$/ }),
  ).toBeChecked();
  expect(screen.getByText(/C-98.*選択・一覧に未表示/)).toBeInTheDocument();
  expect(
    screen.getByRole("checkbox", { name: /C-98.*一覧に未表示/ }),
  ).toBeChecked();
  expect(screen.getByRole("checkbox", { name: /C-97.*消失/ })).toBeChecked();
  expect(screen.getByRole("button", { name: "絞り込みを保存" })).toBeEnabled();
  const active = screen.getByRole("checkbox", { name: /C-2 デプロイ/ });
  expect(active.parentElement).toHaveTextContent(activeChallenge.status_label);
  fireEvent.click(active);
  fireEvent.click(screen.getByRole("button", { name: "絞り込みを保存" }));
  expect(save).toHaveBeenCalledWith(
    "beta",
    ["C-98", "C-90", "C-91", "C-2"],
    false,
  );
  expect(await screen.findByRole("status")).toHaveTextContent(
    "消失した課題を除いて保存しました：C-99（消失）、C-97（消失）",
  );
  expect(screen.getByRole("status")).not.toHaveTextContent("C-98");
  expect(screen.getByText(/C-98.*選択・一覧に未表示/)).toBeInTheDocument();
});

it("一覧に未表示の課題だけでも保存でき、拒否されても保存済みの対象を維持する", async () => {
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
        selected: ["C-98", "C-1"],
        missing: [],
        descendants: [],
        waiting: [],
      }}
      running={false}
      onSaved={onSaved}
    />,
  );
  fireEvent.click(screen.getByText("対象を選択・変更・解除"));
  fireEvent.click(screen.getByRole("checkbox", { name: /C-1 / }));
  expect(
    screen.getByRole("checkbox", { name: /C-98.*一覧に未表示/ }),
  ).toBeChecked();
  expect(screen.getByRole("button", { name: "絞り込みを保存" })).toBeEnabled();
  fireEvent.click(screen.getByRole("button", { name: "絞り込みを保存" }));
  expect(save).toHaveBeenCalledWith("beta", ["C-98"], false);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "保存できませんでした",
  );
  expect(screen.getByTestId("cycle-scope-state")).toHaveTextContent(
    "絞り込み中：2件",
  );
  expect(screen.getByText(/C-98.*選択・一覧に未表示/)).toBeInTheDocument();
  expect(screen.getByText(/C-1.*選択/)).toBeInTheDocument();
  expect(onSaved).not.toHaveBeenCalled();
  save.mockResolvedValue({
    selected: ["C-98"],
    missing: [],
    descendants: [],
    waiting: [],
  });
  fireEvent.click(screen.getByRole("button", { name: "絞り込みを保存" }));
  expect(await screen.findByText("絞り込み中：1件")).toBeInTheDocument();
  expect(
    screen.getByRole("checkbox", { name: /C-98.*一覧に未表示/ }),
  ).toBeChecked();
  fireEvent.click(screen.getByRole("checkbox", { name: /C-98.*一覧に未表示/ }));
  expect(screen.getByRole("button", { name: "絞り込みを保存" })).toBeDisabled();
});

it("消失だけの選択は保存できず、明示的な解除では空の配列を送る", async () => {
  const mock = createMockApi(new MockStore(), { latencyMs: 0 });
  const { challenges } = await mock.challenges("beta");
  const save = vi.spyOn(api, "setCycleScope").mockResolvedValue({
    selected: [],
    missing: [],
    descendants: [],
    waiting: [],
  });
  render(
    <CycleScopePanel
      workspace="beta"
      challenges={challenges}
      scope={{
        selected: ["C-99"],
        missing: ["C-99"],
        descendants: [],
        waiting: [],
      }}
      running={false}
      onSaved={vi.fn()}
    />,
  );
  fireEvent.click(screen.getByText("対象を選択・変更・解除"));
  expect(screen.getByRole("button", { name: "絞り込みを保存" })).toBeDisabled();
  expect(save).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: "絞り込みを解除" }));
  expect(save).toHaveBeenCalledWith("beta", [], true);
  expect(await screen.findByText("すべての課題")).toBeInTheDocument();
});
