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

for (const first of ["全体", "問い"]) {
  it.each([
    [true, true],
    [false, true],
    [true, false],
    [false, false],
  ])(
    `${first}を先に要求し、逆順の応答でも最新の問いだけを反映する（先発 %s、後発 %s）`,
    async (oldOk, newOk) => {
      const old = pending();
      const latest = pending();
      const needs = pending();
      const answers = [old, latest];
      installFakes({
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
      const fresh = newOk ? { questions: [{ hold_id: "H-2" }] } : null;
      await latest.send(fresh);
      expect(result.current.questions).toEqual(fresh);
      const empty = { workspaces: [], unreadable_workspaces: [] };
      await needs.send(empty);
      expect(result.current.needsHuman).toEqual(empty);
      await old.send(oldOk ? { questions: [{ hold_id: "H-1" }] } : null);
      expect(result.current.questions).toEqual(fresh);
    },
  );
}
