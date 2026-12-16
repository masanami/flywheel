import { expect, it } from "vitest";
import { flowSelectableDraft, nameOrId, oneLine } from "./drafts.ts";

it("題名や要約の中の改行は空白にする", () => {
  expect(oneLine("一行目\n二行目\r\n三行目")).toBe("一行目 二行目 三行目");
  expect(oneLine("  前後の空白  ")).toBe("前後の空白");
});

it("題名を読めないときは ID を入れる", () => {
  expect(nameOrId("題名", "C-1")).toBe("題名");
  expect(nameOrId(null, "C-1")).toBe("C-1");
  expect(nameOrId(undefined, "C-1")).toBe("C-1");
  expect(nameOrId(" \n ", "C-1")).toBe("C-1");
});

it("フローを計画で選べるようにする下書きは、表示名（読めなければ内部の名前）を入れる。コマンドは入れない", () => {
  expect(flowSelectableDraft("重い のコピー", "impl-heavy-copy")).toBe(
    "「重い のコピー」を計画で選べるようにして",
  );
  expect(flowSelectableDraft("", "impl-heavy-copy")).toBe(
    "「impl-heavy-copy」を計画で選べるようにして",
  );
  expect(flowSelectableDraft("改行\nあり", "x")).not.toMatch(/\n|flywheel /);
});
