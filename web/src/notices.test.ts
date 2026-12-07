import { expect, it } from "vitest";
import type { Notice } from "./api/types.gen.ts";
import { noticeLine } from "./notices.ts";

// 知らせの文と行き先（#1184）。対話の欄とトーストが同じ文を出す。

const line = (n: Partial<Notice>) =>
  noticeLine(
    {
      added_count: null,
      at: "2026-11-23T00:00:00Z",
      challenge_id: null,
      challenge_title: null,
      cycle_id: null,
      end_reason: null,
      kind: "task_added",
      origin: null,
      task_id: null,
      task_title: null,
      ...n,
    },
    "alpha",
  );

const added: Partial<Notice> = {
  kind: "task_added",
  challenge_id: "C-1",
  challenge_title: "課題の題名",
  added_count: 2,
};
const ended = (reason: string): Partial<Notice> => ({
  kind: "cycle_ended",
  cycle_id: "Y-1",
  end_reason: reason,
});

it("AC-175 #1184: 「タスクを足した」の文に、課題の題名と件数が入り、リンク先は課題の詳細", () => {
  expect(line(added).text).toBe("「課題の題名」にタスクを 2 件足しました。");
  expect(line(added).href).toBe("#/a/alpha/challenges/C-1");
});

it("#1184: 「タスクを足した」に出どころが付く", () => {
  expect(line({ ...added, origin: "followup" }).text).toContain(
    "件足しました（フォローアップをタスクに上げた）。",
  );
});

it("AC-176 #1184: 「main へマージされた」の文に、課題の題名が入り、リンク先は課題の詳細", () => {
  const l = line({ ...added, kind: "released" });
  expect(l.text).toBe("「課題の題名」が main へマージされました。");
  expect(l.href).toBe("#/a/alpha/challenges/C-1");
});

it("AC-177 #1184: 「サイクルが終わった」の文に、終わった理由の言葉が入り、リンク先は「その他」の画面", () => {
  expect(line(ended("stopped")).text).toBe(
    "サイクルが終わりました（止めた）。",
  );
  expect(line(ended("stopped")).href).toBe("#/a/alpha/other");
});

it("AC-178 #1184: 終わった理由が費用の上限のとき、続け方の案内が付く", () => {
  expect(line(ended("budget")).guide).toBe(
    "「サイクルを回す」を押すと、続きから進みます。費用の上限は、宣言で変えます。",
  );
});

it.each(["rate_limited", "stalled", "error", "interrupted"])(
  "AC-179 #1184: 終わった理由が %s のとき、続け方の案内が付く",
  (reason) => {
    expect(line(ended(reason)).guide).toBeTruthy();
  },
);

it.each(["settled", "stopped"])(
  "AC-180 #1184: 終わった理由が %s のとき、続け方の案内は付かない",
  (reason) => {
    expect(line(ended(reason)).guide).toBeNull();
  },
);

const escalated: Partial<Notice> = {
  kind: "supervisor_escalated",
  challenge_id: "C-1",
  challenge_title: "課題の題名",
  task_id: "T-4",
  task_title: "タスクの題名",
};

it("AC-181 #1184: 「スーパーバイザーがあなたへ上げた」のリンク先は、タスクの詳細", () => {
  expect(line(escalated).text).toContain(
    "スーパーバイザーがあなたへ上げました",
  );
  expect(line(escalated).href).toBe("#/a/alpha/challenges/C-1/tasks/T-4");
});

it("タスクに結び付かない保留を上げた知らせは、タスクの題名を出さず、課題の詳細へ移る", () => {
  const l = line({ ...escalated, task_id: null, task_title: null });
  expect(l.text).toBe("スーパーバイザーがあなたへ上げました（課題の題名）。");
  expect(l.href).toBe("#/a/alpha/challenges/C-1");
});
