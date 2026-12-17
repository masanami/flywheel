import { act, cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { App } from "../App.tsx";
import type {
  RequestDocument,
  RequestDocumentPrototype,
  ShowCardResponse,
} from "../api/types.gen.ts";
import { bodies, show } from "../testing/detailFixture.ts";
import { FakeEventSource, installFakes } from "../testing/fakes.ts";

// 課題の詳細の、要求の文書の試作へのリンク（docs/features/request-document.md「試作の記録」。flywheel#2125）。

afterEach(() => {
  vi.unstubAllGlobals();
  cleanup();
});

const doc = (prototype: RequestDocumentPrototype | null): RequestDocument => ({
  body: "要求の本文",
  created_at: "2026-12-16T00:00:00Z",
  external_key: null,
  kind: "challenge",
  prototype,
  requirement_id: null,
  sha256: "0".repeat(64),
  url: null,
});

async function open(detail: ShowCardResponse) {
  window.location.hash = "#/a/alpha/challenges/C-1";
  installFakes(bodies(detail));
  render(<App />);
  act(() => FakeEventSource.latest.open());
  return screen.findByTestId("challenge-detail");
}

const links = (root: HTMLElement) =>
  within(root).queryAllByTestId("detail-prototype-link");

it("開ける先が 1 つなら「試作を開く」が 1 つ出て、新しいタブで開く属性と試作の口の URL を持つ", async () => {
  const root = await open(
    show({ request_document: doc({ files: ["index.html"], name: "notify" }) }),
  );
  const [a, ...rest] = links(root);
  expect(rest).toEqual([]);
  expect(a?.textContent).toBe("試作を開く");
  expect(a?.getAttribute("href")).toBe("/prototypes/alpha/notify/index.html");
  expect(a?.getAttribute("target")).toBe("_blank");
  expect(a?.getAttribute("rel")).toBe("noopener noreferrer");
});

it("開ける先が複数なら、ファイル名を添えて並べる", async () => {
  const root = await open(
    show({
      request_document: doc({
        files: ["a.html", "100%.html", "空 白.css"],
        name: "通知 まとめ",
      }),
    }),
  );
  expect(
    links(root).map((a) => [a.textContent, a.getAttribute("href")]),
  ).toEqual([
    [
      "試作を開く（a.html）",
      `/prototypes/alpha/${encodeURIComponent("通知 まとめ")}/a.html`,
    ],
    [
      "試作を開く（100%.html）",
      `/prototypes/alpha/${encodeURIComponent("通知 まとめ")}/100%25.html`,
    ],
    [
      "試作を開く（空 白.css）",
      `/prototypes/alpha/${encodeURIComponent("通知 まとめ")}/%E7%A9%BA%20%E7%99%BD.css`,
    ],
  ]);
  for (const a of links(root)) {
    expect(a.getAttribute("target")).toBe("_blank");
    expect(a.getAttribute("rel")).toBe("noopener noreferrer");
  }
});

it("記録があってファイルが無ければ、リンクの代わりに「試作のファイルはもうありません」が出て、詳細のほかの区画は読める", async () => {
  const root = await open(
    show({
      challenge: { description: "課題の説明" },
      request_document: doc({ files: [], name: "notify" }),
    }),
  );
  expect(links(root)).toEqual([]);
  expect(within(root).getByTestId("detail-prototype").textContent).toBe(
    "試作のファイルはもうありません",
  );
  expect(within(root).getByTestId("detail-description").textContent).toContain(
    "課題の説明",
  );
  expect(within(root).getByTestId("detail-judgment")).toBeTruthy();
});

it("記録が無ければ（prototype が null）何も出ない", async () => {
  const root = await open(
    show({
      challenge: { description: "課題の説明" },
      request_document: doc(null),
    }),
  );
  expect(within(root).queryByTestId("detail-prototype")).toBeNull();
  expect(root.textContent).not.toContain("試作");
});

it("要求の文書そのものが無い（null）課題にも、何も出ない", async () => {
  const root = await open(
    show({ challenge: { description: "課題の説明" }, request_document: null }),
  );
  expect(within(root).queryByTestId("detail-prototype")).toBeNull();
});

it("説明が空の課題（create --request-file）でも、区画「背景」にリンクが出る", async () => {
  const root = await open(
    show({
      challenge: { description: "" },
      request_document: doc({ files: ["index.html"], name: "notify" }),
    }),
  );
  const background = within(root).getByTestId("detail-background");
  expect(within(background).getByTestId("detail-prototype-link")).toBeTruthy();
});
