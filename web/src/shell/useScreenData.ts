import { useEffect, useRef, useState } from "react";
import { markInitial } from "../api/client.ts";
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
  load: (signal: AbortSignal) => Promise<T>,
  deferWhileHidden: boolean,
): ScreenData<T> {
  const [held, setHeld] = useState<{
    target: string;
    result: ScreenData<T>;
  } | null>(null);
  const loadRef = useRef(load);
  loadRef.current = load;
  const deferRef = useRef(deferWhileHidden);
  deferRef.current = deferWhileHidden;
  // 対象ごとの読み込みの状態。走っている間のきっかけは予約 1 つにまとめ、終わったら結果を反映して、
  // 予約があれば続けて 1 回だけ読む（失敗でも）。対象が変わったら前の対象は終わりを待たずに捨てる。
  const ctl = useRef<Control | null>(null);

  // 部品が外れたら、走っている要求を中止し、予約は捨てる（開発時の二重の mount では、戻ったときに読み直す）。
  useEffect(() => {
    if (ctl.current) ctl.current.dead = false;
    return () => {
      const c = ctl.current;
      if (!c) return;
      c.dead = true;
      c.pending = false;
      abortRunning(c);
    };
  }, []);

  // biome-ignore lint/correctness/useExhaustiveDependencies: 読み直しの合図は target・signal だけ
  useEffect(() => {
    if (ctl.current === null || ctl.current.target !== target) {
      // 対象が変わったら、前の対象の走っている要求を中止し、待っている要求は始めずに捨てる。
      if (ctl.current) {
        ctl.current.dead = true;
        ctl.current.pending = false;
        abortRunning(ctl.current);
      }
      ctl.current = {
        target,
        dead: false,
        running: false,
        pending: false,
        stale: false,
        loaded: false,
        abort: null,
      };
    }
    const c = ctl.current;
    const hiddenNow = () =>
      deferRef.current && document.visibilityState === "hidden";
    const start = () => {
      if (c.dead) return;
      if (c.running) {
        c.pending = true;
        return;
      }
      c.running = true;
      c.pending = false;
      const ctrl = new AbortController();
      // 最初の読み込みは、待っている合図の読み直しより先に出す。
      if (!c.loaded) markInitial(ctrl.signal);
      c.abort = ctrl;
      const done = (result: ScreenData<T>) => {
        // 中止した要求（abortRunning が枠と running を戻し済み）の結果は、失敗も含めて見せない。
        if (c.abort !== ctrl) return;
        c.abort = null;
        c.running = false;
        // 1 つの load が出した複数の GET の一部が失敗で先に終わっても、残りを走らせたり待たせたりしない。
        ctrl.abort();
        if (c.dead) return;
        c.loaded = true;
        setHeld({ target: c.target, result });
        if (c.pending) {
          c.pending = false;
          if (hiddenNow()) c.stale = true;
          else start();
        }
      };
      let p: Promise<T>;
      try {
        p = loadRef.current(ctrl.signal);
      } catch (e) {
        p = Promise.reject(e);
      }
      p.then(
        (data) => done({ state: "ready", data }),
        (e) => done({ state: "error", error: e }),
      );
    };
    if (!deferWhileHidden) {
      start();
      return;
    }
    if (hiddenNow()) {
      c.stale = true;
    } else {
      c.stale = false;
      start();
    }
    const onVisible = () => {
      if (document.visibilityState !== "hidden" && c.stale) {
        c.stale = false;
        start();
      }
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [target, signal]);

  return held && held.target === target ? held.result : { state: "loading" };
}

// 走っている要求を中止する。結果は見せず、次の読み込みをすぐ始められる状態に戻す。
function abortRunning(c: Control): void {
  if (c.abort) {
    c.abort.abort();
    c.abort = null;
  }
  c.running = false;
}

interface Control {
  target: string;
  // 最初の読み込みが済んだか（済むまでは、待っている合図の読み直しより先に出す）。
  loaded: boolean;
  // 走っている要求の中止の口。
  abort: AbortController | null;
  dead: boolean;
  running: boolean;
  pending: boolean;
  stale: boolean;
}

// 画面ごとの読み込みの形。その画面を開いている間だけ読み、そのエージェントの変化の通し番号が進んだら読み直す。
// ほかのエージェントの合図では読み直さず、画面が裏に回っている間は読み直さない（表に戻ったときに 1 回だけ読む）。
// 通し番号・手動の読み直しでは、いまの値を残す。
export function useScreenData<T>(
  live: Pick<LiveState, "revision"> & Partial<Pick<LiveState, "chatSignal">>,
  workspace: string,
  load: (signal: AbortSignal) => Promise<T>,
  deps: readonly unknown[] = [],
  extraRevision = 0,
  // 対話の欄の会話だけ true。一覧などの反映（revision）ではなく、合図を受けた時点の番号（chatSignal）で読む。
  bySignal = false,
): { result: ScreenData<T>; reload: () => void } {
  const rev = bySignal
    ? (live.chatSignal?.[workspace] ?? 0)
    : (live.revision[workspace] ?? 0);
  const [manual, setManual] = useState(0);
  const result = useTargetLoad(
    JSON.stringify([workspace, ...deps]),
    `${rev}#${manual}#${extraRevision}`,
    load,
    true,
  );
  return { result, reload: () => setManual((n) => n + 1) };
}
