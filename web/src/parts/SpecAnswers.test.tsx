import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import type { SpecDraftAnswer } from "../api/types.gen.ts";
import { SpecAnswerList } from "./SpecAnswers.tsx";

// 下書きづくりの答えの一覧（#1383）。名前の AC-<番号> が受入基準の番号。

afterEach(cleanup);

const answer = (p: Partial<SpecDraftAnswer> = {}): SpecDraftAnswer => ({
  kind: "answer",
  attempt: 1,
  question: "記録はどの表に残すか",
  title: null,
  choice_name: null,
  choice_effect: null,
  answer: "いまの作業ログに残す",
  by: "supervisor",
  basis: [{ path: "docs/architecture.md", locator: "作業ログの節" }],
  ...p,
});

function items() {
  const { container } = render(
    <SpecAnswerList
      showBy
      answers={[
        answer(),
        answer({ by: "owner", question: "二つめの問い", basis: [] }),
        answer({
          kind: "note",
          by: "owner",
          question: "",
          answer: "確認の文は短くしてほしい",
          basis: [],
        }),
        answer({ by: "robot", question: "知らない値の問い", basis: [] }),
      ]}
    />,
  );
  return [...container.querySelectorAll("li")].map(
    (li) => li.textContent ?? "",
  );
}

it("AC-328・AC-329・AC-330 #1383: 問いと答えと、答えた者の語が出る", () => {
  const [sv, owner] = items();
  expect(sv).toContain("記録はどの表に残すか");
  expect(sv).toContain("いまの作業ログに残す");
  expect(sv).toContain("答えた者: スーパーバイザー");
  expect(owner).toContain("答えた者: オーナー");
});

it("#1383: 知らない by の値は、値のまま出す", () => {
  expect(items()[3]).toContain("答えた者: robot");
});

it("AC-331 #1383: 根拠を持つ答えに根拠の場所が出て、持たない答えには根拠の行が無い", () => {
  const [sv, owner] = items();
  expect(sv).toContain("docs/architecture.md（作業ログの節）");
  expect(owner).not.toContain("根拠");
});

it("AC-332・AC-333 #1383: kind が note の要素は、「添え書き」の語と文が出る", () => {
  const note = items()[2];
  expect(note).toContain("添え書き");
  expect(note).toContain("確認の文は短くしてほしい");
  expect(note).not.toContain("問い:");
});
