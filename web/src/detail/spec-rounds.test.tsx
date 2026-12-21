import { act, cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { App } from "../App.tsx";
import type { ShowCardResponse, SpecDraftRound } from "../api/types.gen.ts";
import { bodies, show } from "../testing/detailFixture.ts";
import { FakeEventSource, installFakes } from "../testing/fakes.ts";

// 課題の詳細の「問いにしなかった点」の節。済んだ後・答え待ち・失敗の後に出て、記録が無ければ出ない。

beforeEach(() => {
  const m = document.createElement("meta");
  m.name = "flywheel-csrf";
  m.content = "tok";
  document.head.append(m);
});
afterEach(() => {
  vi.unstubAllGlobals();
  for (const m of document.head.querySelectorAll("meta[name=flywheel-csrf]"))
    m.remove();
  cleanup();
});

const ROUNDS: SpecDraftRound[] = [
  {
    attempt: 1,
    second_critique: {
      reasons: ["step_error"],
      replaced: 1,
      rounds: 1,
      text: "2 人目の批評は Claude で行った（Codex が使えなかったため）",
    },
    unasked: [
      {
        kind: "writing",
        kind_label: "書き方",
        note: "表記を揃える",
        point: "用語のゆれ",
        section: "背景",
      },
      {
        kind: "minor",
        kind_label: "軽い指摘",
        note: "",
        point: "句読点",
        section: "全体",
      },
    ],
    unasked_unreadable: false,
  },
  {
    attempt: 2,
    second_critique: null,
    unasked: [],
    unasked_unreadable: true,
  },
];

async function open(detail: ShowCardResponse) {
  window.location.hash = "#/a/alpha/challenges/C-1";
  installFakes(bodies(detail, {}));
  render(<App />);
  act(() => FakeEventSource.latest.open());
  return screen.findByTestId("challenge-detail");
}

const detail = (status: string, rounds: SpecDraftRound[]) =>
  show({ challenge: { status, spec_rounds: rounds } });

for (const [name, status] of [
  ["済んだ後", "classified"],
  ["答え待ち", "awaiting_human"],
  ["失敗の後", "awaiting_human"],
] as const) {
  it(`${name}に、問いにしなかった点と 2 人目の批評の記録を、たたんだ節で出す`, async () => {
    const root = await open(detail(status, ROUNDS));
    const section = within(root).getByTestId("detail-spec-rounds");
    expect(section.tagName).toBe("DETAILS");
    expect(section.hasAttribute("open")).toBe(false);
    expect(within(section).getByText("問いにしなかった点")).toBeTruthy();
    const [first, second] = within(section).getAllByTestId("spec-round") as [
      HTMLElement,
      HTMLElement,
    ];
    expect(first.textContent).toContain("1 回目の下書き");
    expect(first.textContent).toContain(
      "2 人目の批評は Claude で行った（Codex が使えなかったため）",
    );
    const [p0, p1] = within(first).getAllByTestId("spec-unasked-point") as [
      HTMLElement,
      HTMLElement,
    ];
    expect(p0.textContent).toContain("書き方");
    expect(p0.textContent).toContain("背景");
    expect(p0.textContent).toContain("用語のゆれ");
    expect(p0.textContent).toContain("補足: 表記を揃える");
    expect(p1.textContent).not.toContain("補足");
    expect(second.textContent).toContain("2 回目の下書き");
    expect(within(second).getByTestId("spec-unasked-unreadable")).toBeTruthy();
  });
}

it("記録が無ければ節を出さない", async () => {
  const root = await open(detail("classified", []));
  expect(within(root).queryByTestId("detail-spec-rounds")).toBeNull();
});
