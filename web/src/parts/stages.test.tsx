import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import type { StagePair, Stages } from "../api/types.gen.ts";
import { DetailExpected } from "../detail/DetailStages.tsx";
import { PlanDecide } from "../detail/PlanSections.tsx";
import { show } from "../testing/detailFixture.ts";
import { PairsView } from "./StagesDetail.tsx";
import { ACTUAL_MISSING_MARK, EXPECTED_MISSING_MARK } from "./stage-marks.ts";

// 同じ詳細の段階表示を独立して検査する。
function StagesDetail({
  stages,
  pairs,
}: { stages: Stages; pairs: StagePair[] }) {
  const s = show({ stages, pairs, challenge: { done_criteria: "" } });
  return (
    <>
      <PlanDecide show={s} />
      <DetailExpected show={s} />
    </>
  );
}

afterEach(cleanup);

const EMPTY: Stages = {
  actual: null,
  expected: null,
  figure: null,
  issues: null,
  issues_answer: null,
  non_goals: null,
};

it("段階の欄がすべて null なら何も出さない（AC-380）", () => {
  const { container } = render(<StagesDetail stages={EMPTY} pairs={[]} />);
  expect(container.innerHTML).toBe("");
});

it("未回答の論点・予想と実物・やらないことを出し、ボタンも入力欄も置かない（AC-375〜379）", () => {
  const { container } = render(
    <StagesDetail
      stages={{
        ...EMPTY,
        issues: [
          {
            question: "どちらにする？",
            recommended: 2,
            options: [
              { label: "案A", example: null },
              { label: "案B", example: "例B" },
            ],
          },
        ],
        issues_answer: null,
        expected: [
          { kind: "k", scene: "画面1", before: "前", after: "予想後" },
        ],
        actual: [{ scene: "画面1", after: "実物後" }],
        non_goals: ["やらない1"],
      }}
      pairs={[
        {
          expected: {
            kind: "k",
            scene: "画面1",
            before: "前",
            after: "予想後",
          },
          actual: { scene: "画面1", after: "実物後" },
        },
      ]}
    />,
  );
  expect(screen.getByText("どちらにする？")).toBeTruthy();
  expect(screen.getByText("案A")).toBeTruthy();
  const rec = container.querySelectorAll('[data-recommended="true"]');
  expect(rec.length).toBe(1);
  expect(rec[0]?.textContent).toContain("案B");
  expect(rec[0]?.textContent).toContain("（推奨）");
  const pair = container.querySelector('[data-pair="0"]');
  expect(pair?.textContent).toContain("予想後");
  expect(pair?.textContent).toContain("実物後");
  expect(screen.getByText("やらない1")).toBeTruthy();
  expect(
    container.querySelector(
      '[data-stage="issues"] input, [data-stage="issues"] textarea, [data-stage="issues"] select',
    ),
  ).toBeNull();
  expect(
    [...container.querySelectorAll('[data-stage="issues"] button')].filter(
      (b) => b.textContent !== "全文を開く",
    ),
  ).toEqual([]);
});

it("外部由来の文字列を HTML として解釈しない（M4P10）", () => {
  const { container } = render(
    <StagesDetail
      stages={{ ...EMPTY, non_goals: ["<img src=x onerror=alert(1)>"] }}
      pairs={[]}
    />,
  );
  expect(container.querySelector("img")).toBeNull();
  expect(container.textContent).toContain("<img");
});

it("予想と実物は pairs の結果をそのまま 1 行ずつ出し、片側だけの行に印を出す（AC-388・AC-389）", () => {
  const { container } = render(
    <StagesDetail
      stages={{
        ...EMPTY,
        // pairs と食い違う値を入れて、位置で対を組んでいないことを確かめる
        expected: [{ kind: "k", scene: "x", before: "b", after: "無視される" }],
      }}
      pairs={[
        {
          expected: { kind: "k", scene: "s1", before: "b", after: "予想1" },
          actual: { scene: "s1", after: "実物1" },
        },
        {
          expected: { kind: "k", scene: "s2", before: "b", after: "予想2" },
          actual: null,
        },
        { expected: null, actual: { scene: "s3", after: "実物3" } },
      ]}
    />,
  );
  expect(container.textContent).not.toContain("無視される");
  const p0 = container.querySelector('[data-pair="0"]');
  const p1 = container.querySelector('[data-pair="1"]');
  const p2 = container.querySelector('[data-pair="2"]');
  expect(p0?.textContent).toContain("予想1");
  expect(p0?.textContent).toContain("実物1");
  expect(p0?.textContent).not.toContain(ACTUAL_MISSING_MARK);
  expect(p0?.textContent).not.toContain(EXPECTED_MISSING_MARK);
  expect(p1?.textContent).toContain("予想2");
  expect(p1?.textContent).toContain(ACTUAL_MISSING_MARK);
  expect(p2?.textContent).toContain("実物3");
  expect(p2?.textContent).toContain(EXPECTED_MISSING_MARK);
  expect(ACTUAL_MISSING_MARK).toBe("実物なし");
  expect(EXPECTED_MISSING_MARK).toBe("予想なし");
});

it("実物がどの行にも無い間は「実物なし」の印を出さず、予想の種類・変更前・変更後を出す", () => {
  const { container } = render(
    <StagesDetail
      stages={EMPTY}
      pairs={[
        {
          expected: { kind: "ui", scene: "s1", before: "前1", after: "後1" },
          actual: null,
        },
        {
          expected: { kind: "cli", scene: "s2", before: "前2", after: "後2" },
          actual: null,
        },
      ]}
    />,
  );
  expect(container.textContent).not.toContain(ACTUAL_MISSING_MARK);
  expect(container.querySelector('[data-mark="actual-missing"]')).toBeNull();
  const p0 = container.querySelector('[data-pair="0"]');
  expect(p0?.textContent).toContain("画面");
  expect(p0?.textContent).toContain("s1");
  expect(p0?.querySelector('[data-field="before"]')?.textContent).toContain(
    "前1",
  );
  expect(p0?.querySelector('[data-field="after"]')?.textContent).toContain(
    "後1",
  );
});

it("完了確認の要約では、実物が全行 null でも「実物なし」の印を出す", () => {
  const { container } = render(
    <PairsView
      pairs={[
        {
          expected: { kind: "ui", scene: "s1", before: "前", after: "後" },
          actual: null,
        },
      ]}
    />,
  );
  expect(container.textContent).toContain(ACTUAL_MISSING_MARK);
});
