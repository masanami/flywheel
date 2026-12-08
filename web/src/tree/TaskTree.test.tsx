import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import type { TreeTask } from "../api/types.gen.ts";
import { PHASE_LABELS, TASK_PHASES } from "../labels.ts";
import { NO_TASKS_TEXT, TaskTree } from "./TaskTree.tsx";

// タスクのツリーの部品の受入基準。Issue #807。

afterEach(cleanup);

const task = (key: string, p: Partial<TreeTask> = {}): TreeTask => ({
  activity: null,
  cost_usd: 0,
  depends_on: [],
  id: `T-${key}`,
  key,
  phase: "next",
  progress: null,
  status: null,
  title: `タスク ${key}`,
  ...p,
});

const openTasks = (tasks: TreeTask[]) =>
  render(<TaskTree tasks={tasks} taskHref={(id) => `#/task/${id}`} />);

const boxOf = (title: string) =>
  screen.getByText(title).closest('[data-testid="task-box"]') as HTMLElement;

it("AC-198 #807: タスクが無いときは「タスクはまだありません。」が出る", () => {
  openTasks([]);
  expect(screen.getByText(NO_TASKS_TEXT)).toBeInTheDocument();
});

it("タスクの箱に progress の語を出し、無ければ出さない（AC-96〜98）", () => {
  openTasks([
    task("a", { progress: "working", phase: "running" }),
    task("b", { progress: "verifying", phase: "running" }),
    task("c", { progress: "landing", phase: "running" }),
    task("e", { progress: "verified", phase: "running" }),
    task("d"),
  ]);
  const words = screen
    .getAllByTestId("task-box")
    .map((b) => within(b).queryByTestId("task-progress")?.textContent ?? null);
  expect(words).toEqual(["進行中", "検証待ち", "統合中", "検証済み", null]);
});

it("AC-205 #807: 前提の無いタスクの箱は、1 列目に出る", () => {
  openTasks([task("a"), task("b")]);
  expect(boxOf("タスク a")).toHaveAttribute("data-col", "1");
  expect(boxOf("タスク b")).toHaveAttribute("data-col", "1");
});

it("AC-206 #807: A が B の前提、B が C の前提のとき、C の箱は 3 列目に出る", () => {
  openTasks([
    task("c", { depends_on: ["b"] }),
    task("b", { depends_on: ["a"] }),
    task("a"),
  ]);
  expect(boxOf("タスク a")).toHaveAttribute("data-col", "1");
  expect(boxOf("タスク b")).toHaveAttribute("data-col", "2");
  expect(boxOf("タスク c")).toHaveAttribute("data-col", "3");
});

it("AC-207 #807: 1 列目と 2 列目の両方を前提に持つタスクの箱は、3 列目に出る", () => {
  openTasks([
    task("a"),
    task("b", { depends_on: ["a"] }),
    task("c", { depends_on: ["a", "b"] }),
  ]);
  expect(boxOf("タスク c")).toHaveAttribute("data-col", "3");
});

it("AC-208 #807: ツリーの線の数は、depends_on の要素の数の合計と同じである", () => {
  openTasks([
    task("a"),
    task("b", { depends_on: ["a"] }),
    task("c", { depends_on: ["a", "b"] }),
    task("d", { depends_on: ["c"] }),
  ]);
  expect(
    screen.getByTestId("task-tree").querySelectorAll("path[data-edge]"),
  ).toHaveLength(4);
});

it("AC-209 #807: 箱に、タスクの題名が出る", () => {
  openTasks([task("a", { title: "誤りを洗う" })]);
  expect(boxOf("誤りを洗う")).toBeInTheDocument();
});

for (const p of TASK_PHASES) {
  const ac = {
    running: 210,
    waiting: 211,
    next: 212,
    blocked: 213,
    done: 214,
    cancelled: 215,
  }[p];
  it(`AC-${ac} #807: phase が ${p} の箱に、「${PHASE_LABELS[p]}」が出る`, () => {
    openTasks([task("a", { phase: p })]);
    expect(
      within(boxOf("タスク a")).getByText(PHASE_LABELS[p]),
    ).toBeInTheDocument();
  });
}

it("AC-216 #807: 箱は、属性 data-phase に、そのタスクの phase の値を持つ", () => {
  openTasks(TASK_PHASES.map((p) => task(p, { phase: p, title: `箱 ${p}` })));
  for (const p of TASK_PHASES) {
    expect(boxOf(`箱 ${p}`)).toHaveAttribute("data-phase", p);
  }
});

it("AC-218 #807: depends_on に tasks に無い key があるタスクは、その前提が無いものとして列が決まり、線も引かない", () => {
  openTasks([
    task("a", { depends_on: ["nowhere"] }),
    task("b", { depends_on: ["a", "ghost"] }),
  ]);
  expect(boxOf("タスク a")).toHaveAttribute("data-col", "1");
  expect(boxOf("タスク b")).toHaveAttribute("data-col", "2");
  expect(
    screen.getByTestId("task-tree").querySelectorAll("path[data-edge]"),
  ).toHaveLength(1);
});

it("AC-219 #807: id があるタスクの箱は、そのタスクの詳細へのリンクである", () => {
  openTasks([task("a", { id: "T-77" })]);
  const box = boxOf("タスク a");
  expect(box.tagName).toBe("A");
  expect(box).toHaveAttribute("href", "#/task/T-77");
});

it("AC-220 #807: id が null のタスクの箱は、リンクでない", () => {
  openTasks([task("a", { id: null })]);
  const box = boxOf("タスク a");
  expect(box.tagName).not.toBe("A");
  expect(box.hasAttribute("href")).toBe(false);
});

it("#807: depends_on が循環していても、ツリーは崩れず箱が出る", () => {
  openTasks([
    task("a", { depends_on: ["b"] }),
    task("b", { depends_on: ["a"] }),
  ]);
  const canvas = screen.getByTestId("task-tree")
    .firstElementChild as HTMLElement;
  expect(canvas.style.height).not.toBe("");
  expect(Number.parseFloat(canvas.style.height)).toBeGreaterThan(0);
  expect(screen.getAllByTestId("task-box")).toHaveLength(2);
});

it("#1481: 着手済みで再開待ちの箱と、AI が動いている箱を、文言で区別できる（動いていない箱に稼働の語は出ない）", () => {
  openTasks([
    task("a", {
      title: "動いている",
      phase: "running",
      activity: {
        confirmed_at: "2026-12-02T01:23:00Z",
        cycle_running: true,
        kind: "ai_working",
      },
    }),
    task("b", {
      title: "再開待ち",
      phase: "running",
      activity: {
        confirmed_at: null,
        cycle_running: false,
        kind: "awaiting_resume",
      },
    }),
    task("c", {
      title: "途絶えた",
      phase: "running",
      activity: {
        confirmed_at: "2026-12-02T01:00:00Z",
        cycle_running: false,
        kind: "unconfirmed",
      },
    }),
  ]);
  const live = within(boxOf("動いている")).getByTestId("task-box-activity");
  expect(live).toHaveTextContent("AI 稼働中");
  expect(live).toHaveAttribute("data-activity", "ai_working");
  // 緑（動いている）の札は、実際に動いているときだけ
  expect(live).toHaveAttribute("data-tone", "live");
  expect(
    within(boxOf("動いている")).getByText(/最終確認 \d\d:\d\d/),
  ).toBeInTheDocument();
  const waiting = within(boxOf("再開待ち")).getByTestId("task-box-activity");
  expect(waiting).toHaveTextContent("再開待ち（サイクル停止中）");
  expect(waiting.textContent).not.toContain("稼働中");
  expect(waiting).toHaveAttribute("data-tone", "plain");
  const lost = within(boxOf("途絶えた")).getByTestId("task-box-activity");
  expect(lost).toHaveTextContent("確認が途絶えた");
  // 進捗の区分は「着手済み」のまま、動いているかとは別に出る
  for (const t of ["動いている", "再開待ち", "途絶えた"]) {
    expect(boxOf(t)).toHaveTextContent("着手済み");
  }
});
