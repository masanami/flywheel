import { expect, test } from "vitest";
import { STEP_LABELS } from "../labels.ts";
import { stepName, stepNode } from "./stepNames.ts";

test("組み込みフローのステップの識別が、図の 8 つの名前へ写る", () => {
  expect(stepName("implement")).toBe("実装");
  expect(stepName("quality")).toBe("品質検査");
  expect(stepName("self-review")).toBe("品質検査");
  expect(stepName("fix")).toBe("修正");
  expect(stepName("self-review-fix")).toBe("修正");
  expect(stepName("publish")).toBe("PR作成");
  expect(stepName("ci")).toBe("CI");
  expect(stepName("review")).toBe("レビュー");
  expect(stepName("review-human")).toBe("レビュー");
  expect(stepName("respond")).toBe("指摘対応");
  expect(stepName("land")).toBe("完了確認");
  expect(stepName("merge")).toBe("完了確認");
});

test("表に無い識別は写さない", () => {
  expect(stepNode("sync")).toBeNull();
  expect(stepNode("linux-ci")).toBeNull();
  expect(stepNode("constructor")).toBeNull();
});

test("名前は STEP_LABELS と食い違わない（レビューと完了確認だけ図の名前で上書き）", () => {
  for (const s of ["implement", "quality", "fix", "publish", "ci", "respond"])
    expect(stepName(s)).toBe(STEP_LABELS[s]);
});
