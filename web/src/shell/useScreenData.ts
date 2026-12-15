import { useEffect, useRef, useState } from "react";
import type { LiveState } from "../live/useLive.ts";

export type ScreenData<T> =
  | { state: "loading" }
  // error は例外そのまま（ApiError の code で not_found などを見分けられる）。
  | { state: "error"; error: unknown }
  | { state: "ready"; data: T };

// 読み込みの共通の芯（useScreenData と parts/useIngestable が使う）。
// 結果は、読んだ対象（target）の印を付けて持つ。描画中の対象と違えば、読み込み中として返す
// （対象が変わった直後の描画で、前の対象のデータを見せない）。signal が変わったときは読み直すが、いまの値を残す。
// deferWhileHidden なら、画面が裏に回っている間は読まず、表に戻ったときに 1 回だけ読む。
export function useTargetLoad<T>(
  target: string,
  signal: string,
  load: () => Promise<T>,
  deferWhileHidden: boolean,
): ScreenData<T> {
  const [held, setHeld] = useState<{
    target: string;
    result: ScreenData<T>;
  } | null>(null);
  const loadRef = useRef(load);
  loadRef.current = load;
  const stale = useRef(false);

  // biome-ignore lint/correctness/useExhaustiveDependencies: 読み直しの合図は target・signal だけ
  useEffect(() => {
    let cancelled = false;
    const run = () => {
      loadRef.current().then(
        (data) => {
          if (!cancelled) setHeld({ target, result: { state: "ready", data } });
        },
        (e) => {
          if (!cancelled)
            setHeld({ target, result: { state: "error", error: e } });
        },
      );
    };
    if (!deferWhileHidden) {
      run();
      return () => {
        cancelled = true;
      };
    }
    if (document.visibilityState === "hidden") {
      stale.current = true;
    } else {
      stale.current = false;
      run();
    }
    const onVisible = () => {
      if (document.visibilityState !== "hidden" && stale.current) {
        stale.current = false;
        run();
      }
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      cancelled = true;
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [target, signal]);

  return held && held.target === target ? held.result : { state: "loading" };
}

// 画面ごとの読み込みの形。その画面を開いている間だけ読み、そのエージェントの変化の通し番号が進んだら読み直す。
// ほかのエージェントの合図では読み直さず、画面が裏に回っている間は読み直さない（表に戻ったときに 1 回だけ読む）。
// 通し番号・手動の読み直しでは、いまの値を残す。
export function useScreenData<T>(
  live: Pick<LiveState, "revision">,
  workspace: string,
  load: () => Promise<T>,
  deps: readonly unknown[] = [],
  extraRevision = 0,
): { result: ScreenData<T>; reload: () => void } {
  const rev = live.revision[workspace] ?? 0;
  const [manual, setManual] = useState(0);
  const result = useTargetLoad(
    JSON.stringify([workspace, ...deps]),
    `${rev}#${manual}#${extraRevision}`,
    load,
    true,
  );
  return { result, reload: () => setManual((n) => n + 1) };
}
