import { expect, it } from "vitest";
import guidance from "./guidance.json";
import {
  APPROVAL_REJECT_NOTE,
  COMPLETION_APPROVED_NOTE,
  COMPLETION_BUTTON_NOTE,
  COMPLETION_RELEASE_NOTE,
  CONVERSATION_NOTE,
  OUTSIDE_NOTE,
  type Template,
  guidesFor,
  guidesForContext,
  shellQuote,
} from "./guidance.ts";

// 案内の「出す場面の書き方」を、課題の操作に結び付かない案内（context）へ広げた形の確認。#803
const templates: Template[] = [
  {
    id: "by-action",
    when: { actions: ["approve_plan"] },
    template: "flywheel reject <C-ID> --workspace <パス> --reason <理由>",
  },
  {
    id: "by-context",
    when: { context: "followups" },
    template: "flywheel followup done <F-ID> --workspace <パス> --note <メモ>",
    note: "済みにします",
  },
];

it("#803: context の案内は、その場面だけで出て、パスを引用して差し込む", () => {
  expect(guidesForContext("followups", "/w/a b", templates)).toEqual([
    {
      id: "by-context",
      command:
        "flywheel followup done <F-ID> --workspace '/w/a b' --note <メモ>",
      note: "済みにします",
    },
  ]);
  expect(guidesForContext("ingest", "/w", templates)).toEqual([]);
});

it("#803: 課題の操作の案内は、これまでどおり actions で出て、context の案内は混ざらない", () => {
  const ids = guidesFor("C-1", "/w", ["approve_plan"]).map((g) => g.id);
  expect(ids).toContain("reject");
  expect(ids).not.toContain("by-context");
});

it("S4c-3: 回答の案内は、開いている保留が 2 つ以上なら、保留ごとに --hold <H-ID> つきになる（1 つなら --hold なし）", () => {
  const one = guidesFor("C-1", "/w/a", ["answer_question"], ["H-3"]);
  expect(one.map((g) => g.command)).toEqual([
    "flywheel answer C-1 --workspace '/w/a' --answer <回答>",
  ]);
  const two = guidesFor("C-1", "/w/a", ["answer_question"], ["H-3", "H-4"]);
  expect(two.map((g) => g.command)).toEqual([
    "flywheel answer C-1 --workspace '/w/a' --hold H-3 --answer <回答>",
    "flywheel answer C-1 --workspace '/w/a' --hold H-4 --answer <回答>",
  ]);
});

it("answer・budget の案内は差し込み口 <回答>・<額> のまま、コードで決まる", () => {
  const a = guidesFor("C-1", "/w/a", ["answer_question"]);
  expect(a.map((g) => g.command)).toEqual([
    "flywheel answer C-1 --workspace '/w/a' --answer <回答>",
  ]);
  const b = guidesFor("C-1", "/w/a", ["increase_budget"]);
  expect(b.map((g) => g.command)).toEqual([
    "flywheel budget C-1 --workspace '/w/a' --impl-usd <額>",
  ]);
  expect(guidesFor("C-1", "/w/a", [])).toEqual([]);
});

it("<パス> は単一引用符で囲み、中の単一引用符は '\\'' にする", () => {
  expect(shellQuote("/a b/c")).toBe("'/a b/c'");
  expect(shellQuote('/it\'s "x"')).toBe("'/it'\\''s \"x\"'");
  const [d] = guidesFor("C-1", "/tmp/a$$b$&", ["approve_completion"]);
  expect(d?.command).toBe(
    "flywheel reject C-1 --workspace '/tmp/a$$b$&' --reason <理由>",
  );
});

// AC-445 #814: S2c で足した案内（本番に届く完了確認の案内 approve-with-release 以外）に「本番反映」の文字は入らない。
it("AC-445 #814: guidance.json の S2c で足した案内に「main マージ」の文字は入っていない", async () => {
  const { default: json } = await import("./guidance.json");
  const s2c = json.templates.filter((t) => t.id !== "approve-with-release");
  expect(s2c.length).toBeGreaterThan(0);
  for (const t of s2c) {
    expect(JSON.stringify(t), t.id).not.toContain("main マージ");
  }
});

// #927: 完了承認画面の案内は、対話で伝える方法だけを出す（コマンドの例は出さない）。
it("#927: 完了承認画面の案内は、ターミナルのコマンドの例（flywheel）を含まず、対話で伝える方法を示す", () => {
  for (const note of [
    COMPLETION_BUTTON_NOTE,
    COMPLETION_RELEASE_NOTE,
    APPROVAL_REJECT_NOTE,
    COMPLETION_APPROVED_NOTE,
  ]) {
    expect(note.length).toBeGreaterThan(0);
    expect(note).not.toContain("flywheel");
  }
  expect(COMPLETION_RELEASE_NOTE).toContain("対話");
  expect(APPROVAL_REJECT_NOTE).toContain("対話");
  expect(COMPLETION_BUTTON_NOTE).toContain("同時に main マージ");
  expect(COMPLETION_APPROVED_NOTE).toContain("記録しました");
});

// #927 AC-106: 案内の文に「端末」の語は無い（ターミナルと書く）。
it("#927 AC-106: 案内の文（OUTSIDE_NOTE・CONVERSATION_NOTE・guidance.json の全文）に「端末」は無い", () => {
  expect(OUTSIDE_NOTE).not.toContain("端末");
  expect(CONVERSATION_NOTE).not.toContain("端末");
  expect(JSON.stringify(guidance)).not.toContain("端末");
  expect(OUTSIDE_NOTE).toContain("ターミナル");
});
