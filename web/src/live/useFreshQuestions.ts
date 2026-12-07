import { useCallback, useRef, useState } from "react";
import { api } from "../api/client.ts";
import type { Question, QuestionsResponse } from "../api/types.gen.ts";
import type { LiveState } from "./useLive.ts";

// 問いは全体の値を使う。答えた後（問いが変わっていたときを含む）だけ 1 回読み直し、全体の値が次に変わるまで使う。
// 遅れて届いた古い応答は使わない: 後から読み直しを始めていれば捨て、始めた後に全体の値が変わっていても使わない。
export function useFreshQuestions(live: Pick<LiveState, "questions">): {
  questions: readonly Question[];
  reload: () => void;
} {
  const [fresh, setFresh] = useState<{
    base: QuestionsResponse | null;
    questions: readonly Question[];
  } | null>(null);
  const latest = useRef(0);
  const base = useRef(live.questions);
  base.current = live.questions;
  const reload = useCallback(() => {
    const token = ++latest.current;
    const from = base.current;
    api.questions().then(
      (r) => {
        if (token === latest.current)
          setFresh({ base: from, questions: r.questions });
      },
      () => {},
    );
  }, []);
  const questions =
    fresh !== null && fresh.base === live.questions
      ? fresh.questions
      : (live.questions?.questions ?? []);
  return { questions, reload };
}
