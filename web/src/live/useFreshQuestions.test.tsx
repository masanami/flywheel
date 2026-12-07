import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { Question, QuestionsResponse } from "../api/types.gen.ts";
import { useFreshQuestions } from "./useFreshQuestions.ts";

// #1635: 回答の後の読み直しで、遅れて届いた古い応答が新しい値を上書きしない。

const response = (id: string) =>
  ({
    questions: [{ hold_id: id } as Question],
    unreadable_workspaces: [],
  }) as unknown as QuestionsResponse;

// 応答を、試験が選んだ順に返す。
function deferredFetch() {
  const pending: ((id: string) => Promise<void>)[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(
      () =>
        new Promise<Response>((resolve) => {
          pending.push(async (id) => {
            await act(async () => {
              resolve(new Response(JSON.stringify(response(id))));
              await new Promise((r) => setTimeout(r, 0));
            });
          });
        }),
    ),
  );
  return pending;
}

const ids = (qs: readonly Question[]) => qs.map((q) => q.hold_id);

afterEach(() => vi.unstubAllGlobals());

it("後から始めた読み直しの応答の後に、先の応答が届いても上書きしない", async () => {
  const pending = deferredFetch();
  const live = { questions: response("H-0") };
  const { result } = renderHook(() => useFreshQuestions(live));
  act(() => result.current.reload());
  act(() => result.current.reload());
  await pending[1]?.("H-new");
  expect(ids(result.current.questions)).toEqual(["H-new"]);
  await pending[0]?.("H-old");
  expect(ids(result.current.questions)).toEqual(["H-new"]);
});

it("読み直しの間に全体の値が変わったら、遅れて届いた応答は使わない", async () => {
  const pending = deferredFetch();
  const { result, rerender } = renderHook(
    (questions: QuestionsResponse) => useFreshQuestions({ questions }),
    { initialProps: response("H-0") },
  );
  act(() => result.current.reload());
  rerender(response("H-live"));
  await pending[0]?.("H-old");
  expect(ids(result.current.questions)).toEqual(["H-live"]);
});
