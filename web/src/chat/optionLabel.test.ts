import { expect, it } from "vitest";
import { splitRecommended } from "./optionLabel.ts";

it("末尾の推奨の印と手前の空白を外す", () => {
  expect(splitRecommended("案A (Recommended)")).toEqual({
    text: "案A",
    recommended: true,
  });
  expect(splitRecommended("案B　（推奨）")).toEqual({
    text: "案B",
    recommended: true,
  });
});

it("末尾でない印・印の無い見出し・印だけの見出しはそのまま", () => {
  for (const l of ["(Recommended) 案", "案", "(Recommended)"])
    expect(splitRecommended(l)).toEqual({ text: l, recommended: false });
});
