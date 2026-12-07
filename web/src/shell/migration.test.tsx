import { act, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { App } from "../App.tsx";
import { FakeEventSource, fixtures, installFakes } from "../testing/fakes.ts";
import { hrefOf, parseHash } from "./route.ts";

afterEach(() => {
  vi.unstubAllGlobals();
  window.location.hash = "";
});

const moved = (hash: string) => {
  const r = parseHash(hash);
  return r === null ? null : hrefOf(r);
};

it.each([
  ["#/a/alpha/now", "#/a/alpha/waiting"],
  ["#/a/alpha/challenges", "#/a/alpha/work"],
  ["#/a/alpha/cycle", "#/a/alpha/other"],
  ["#/a/alpha/followups", "#/a/alpha/other"],
  [
    "#/a/alpha/followups?status=done&challenge=C-1",
    "#/a/alpha/other?status=done&challenge=C-1",
  ],
  ["#/a/alpha/challenges/C-1/approve-plan", "#/a/alpha/challenges/C-1"],
  ["#/a/alpha/challenges/C-1/approve-completion", "#/a/alpha/challenges/C-1"],
  ["#/a/alpha/challenges/C-1/history", "#/a/alpha/challenges/C-1"],
  ["#/a/a%20b/now", "#/a/a%20b/waiting"],
])("#1582: 古い URL %s の行き先は %s", (from, to) => {
  expect(moved(from)).toBe(to);
});

it.each([
  "#/all",
  "#/a/alpha/challenges/C-1",
  "#/a/alpha/challenges/C-1/plan",
  "#/a/alpha/challenges/C-1/tasks/T-1",
  "#/a/alpha/chat/s-1",
  "#/a/alpha/old/now",
  "#/a/alpha/old/challenges",
  "#/a/alpha/old/cycle",
  "#/a/alpha/old/challenges/C-1/approve-plan",
  "#/a/alpha/old/challenges/C-1/approve-completion",
])("#1582: %s はそのまま開く", (hash) => {
  expect(moved(hash)).toBe(hash);
});

it.each([
  "#/a/alpha/nope",
  "#/a/alpha/now/x",
  "#/a/alpha/old/followups",
  "#/a/alpha/old/waiting",
  "#/a/alpha/old/challenges/C-1",
  "#/a/alpha/challenges/C-1/nope",
])("#1582: 表に無い URL %s は「見つかりません」", (hash) => {
  expect(parseHash(hash)).toEqual({ kind: "unknown" });
});

it("#1582: 古い URL は履歴を増やさずに書き換える。表に無い URL は、あなた待ちへの行き先を出す", async () => {
  installFakes(fixtures());
  window.location.hash = "#/a/alpha/now";
  const length = window.history.length;
  render(<App />);
  await act(async () => FakeEventSource.latest.open());
  expect(window.location.hash).toBe("#/a/alpha/waiting");
  expect(window.history.length).toBe(length);
  await act(async () => {
    window.history.replaceState(null, "", "#/a/alpha/nope");
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  expect(screen.getByText("見つかりません。")).toBeInTheDocument();
  expect(
    screen.getByRole("link", { name: "「あなた待ち」へ" }),
  ).toHaveAttribute("href", "#/a/alpha/waiting");
});
