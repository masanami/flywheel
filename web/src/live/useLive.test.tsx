import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { FakeEventSource, fixtures, installFakes } from "../testing/fakes.ts";
import { useLive } from "./useLive.ts";

afterEach(() => vi.unstubAllGlobals());

function pending() {
  let finish!: (value: Response) => void;
  const response = new Promise<Response>((resolve) => {
    finish = resolve;
  });
  return {
    response,
    send: async (value: unknown) =>
      act(async () =>
        finish(
          value === null
            ? new Response("{}", { status: 500 })
            : Response.json(value),
        ),
      ),
  };
}

// 問いの一覧の読み取りは同時に 2 つ走らない。走っている間の要求は予約 1 つにまとまり、先に始めた読み取りの
// 結果を出した後に、予約の読み取りの結果を出す。
for (const first of ["全体", "問い"]) {
  it.each([
    [true, true],
    [false, true],
    [true, false],
    [false, false],
  ])(
    `${first}を先に要求すると、先の結果を出した後に、予約の結果を出す（先発 %s、後発 %s）`,
    async (oldOk, newOk) => {
      const old = pending();
      const latest = pending();
      const needs = pending();
      const answers = [old, latest];
      const { requests } = installFakes({
        ...fixtures(),
        "/api/v1/questions": () => answers.shift()?.response,
        "/api/v1/needs-human": () => needs.response,
      });
      const { result } = renderHook(() => useLive());
      const fleet = () => act(async () => FakeEventSource.latest.open());
      const reload = () => {
        void result.current.reloadQuestions();
      };
      if (first === "全体") {
        await fleet();
        reload();
      } else {
        reload();
        await fleet();
      }
      const asked = () =>
        requests.filter((r) => r.url === "/api/v1/questions").length;
      expect(asked()).toBe(1);
      const stale = oldOk ? { questions: [{ hold_id: "H-1" }] } : null;
      await old.send(stale);
      expect(result.current.questions).toEqual(stale);
      expect(asked()).toBe(2);
      const fresh = newOk ? { questions: [{ hold_id: "H-2" }] } : null;
      await latest.send(fresh);
      expect(result.current.questions).toEqual(fresh);
      const empty = { workspaces: [], unreadable_workspaces: [] };
      await needs.send(empty);
      expect(result.current.needsHuman).toEqual(empty);
      expect(asked()).toBe(2);
    },
  );
}
