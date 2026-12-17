import { expect, it } from "vitest";
import guidance from "./guidance.json";
import {
  COMPLETION_APPROVED_NOTE,
  COMPLETION_BUTTON_NOTE,
  cycleStartNote,
} from "./guidance.ts";

// 完了確認の承認の案内は、コマンドの例を出さない。
it("完了確認の承認の案内は、ターミナルのコマンドの例（flywheel）を含まない", () => {
  for (const note of [COMPLETION_BUTTON_NOTE, COMPLETION_APPROVED_NOTE]) {
    expect(note.length).toBeGreaterThan(0);
    expect(note).not.toContain("flywheel");
  }
  expect(COMPLETION_BUTTON_NOTE).toContain("同時に main マージ");
  expect(COMPLETION_APPROVED_NOTE).toContain("記録しました");
});

it("サイクルを始めた結果の文は残り、知らない値は始められなかった文になる", () => {
  expect(cycleStartNote("started")).toBe(guidance.cycle_start_notes.started);
  expect(cycleStartNote("no_work")).toBe(guidance.cycle_start_notes.no_work);
  expect(cycleStartNote("???")).toBe(guidance.cycle_start_notes.unavailable);
});

it("案内の文（guidance.json の全文）に「端末」の語は無く、コマンドの雛形・ターミナルの案内も無い", () => {
  const all = JSON.stringify(guidance);
  expect(all).not.toContain("端末");
  expect(all).not.toContain("flywheel ");
  expect(all).not.toContain("ターミナル");
  expect(Object.keys(guidance)).not.toContain("templates");
});
