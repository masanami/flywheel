import { useCallback, useRef, useState } from "react";
import type { SpecDraftQuestion } from "../api/types.gen.ts";

// 仕様の下書きの問いごとに選んでいる答え（選択肢の番号。1 始まり）。はじめは、どの問いもおすすめ。
// 持つのは、この部品を呼んだ画面が開いている間だけ（行を閉じて開き直しても残り、画面を移る・読み込み直すと消える）。
// 保留の ID ごとに、選んだときの照合の値（問いの全文・選択肢・おすすめ・題名・読む文を含む）を一緒に持ち、
// 読み直した値が違えば（問いの中身が変わった）おすすめへ戻して、戻したことを知らせる。

export const SELECTION_RESET_NOTE =
  "問いが変わったので、選んだ答えをおすすめに戻しました。確かめて、もう一度選んでください。";

export interface SpecSelection {
  // 問いごとの選択肢の番号（問いの並びと同じ）。
  choices: number[];
  // 問いが変わったので、選んだ答えをおすすめへ戻したところか。
  reset: boolean;
}

interface Entry {
  check: string;
  choices: number[];
  // おすすめと違う答えを含むか（戻したことを知らせる要否）。
  custom: boolean;
  // 問いが変わったので、おすすめへ戻したところ。選び直すまで知らせる。
  reset: boolean;
}

export interface SpecSelections {
  of: (
    holdId: string,
    check: string,
    questions: readonly SpecDraftQuestion[],
  ) => SpecSelection;
  choose: (
    holdId: string,
    check: string,
    questions: readonly SpecDraftQuestion[],
    index: number,
    choice: number,
  ) => void;
}

export const recommendedChoices = (
  questions: readonly SpecDraftQuestion[],
): number[] => questions.map((q) => q.recommended);

// おすすめと違う答えがあるか。
export const hasChangedChoice = (
  questions: readonly SpecDraftQuestion[],
  choices: readonly number[],
): boolean => questions.some((q, i) => choices[i] !== q.recommended);

export function useSpecSelections(): SpecSelections {
  // 値は ref に持ち、読むときに古い中身を捨てる（中身が元に戻っても、捨てた選択は戻らない）。
  const store = useRef<Record<string, Entry>>({});
  const [, bump] = useState(0);
  const of = useCallback(
    (
      holdId: string,
      check: string,
      questions: readonly SpecDraftQuestion[],
    ) => {
      const e = store.current[holdId];
      if (e === undefined) {
        return { choices: recommendedChoices(questions), reset: false };
      }
      if (e.check !== check) {
        store.current[holdId] = {
          check,
          choices: recommendedChoices(questions),
          custom: false,
          reset: e.custom || e.reset,
        };
        return {
          choices: store.current[holdId].choices,
          reset: e.custom || e.reset,
        };
      }
      return { choices: e.choices, reset: e.reset };
    },
    [],
  );
  const choose = useCallback(
    (
      holdId: string,
      check: string,
      questions: readonly SpecDraftQuestion[],
      index: number,
      choice: number,
    ) => {
      const e = store.current[holdId];
      const base =
        e !== undefined && e.check === check
          ? e.choices
          : recommendedChoices(questions);
      const choices = base.map((c, i) => (i === index ? choice : c));
      store.current[holdId] = {
        check,
        choices,
        custom: hasChangedChoice(questions, choices),
        reset: false,
      };
      bump((n) => n + 1);
    },
    [],
  );
  return { of, choose };
}
