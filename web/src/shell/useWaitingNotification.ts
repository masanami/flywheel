import { useEffect, useRef } from "react";
import type { LiveState } from "../live/useLive.ts";
import {
  type WaitingBaseline,
  type WaitingMessage,
  compareWaiting,
  messageOf,
} from "./waitingNotification.ts";

// いまの通知の許可の状態。ブラウザの設定で画面の外から変わるので、使うたびに読み直す。
export function notificationPermission():
  | NotificationPermission
  | "unsupported" {
  return window.Notification ? window.Notification.permission : "unsupported";
}

function show({ title, body, tag, href }: WaitingMessage) {
  if (notificationPermission() !== "granted") return;
  try {
    const notification = new window.Notification(title, { body, tag });
    notification.onclick = () => {
      window.focus();
      window.location.hash = href;
      notification.close();
    };
  } catch {
    // 許可があっても、ページからの生成で例外を投げるブラウザがある。投げたままにすると画面の全体が外れる。
  }
}

// あなた待ちが増えたら、ブラウザの通知を出す。枠で 1 回だけ使う（画面ごとに使うと、画面を移るたびに
// 基準を取り直し、取りこぼす）。基準はメモリにだけ持つので、再読み込みの時点で在る待ちは知らせない。
export function useWaitingNotification({ needsHuman, fleetError }: LiveState) {
  const baseline = useRef<WaitingBaseline>(new Map());
  useEffect(() => {
    // 許可の無い間も基準は進める（許可した後に、前から在った待ちをまとめて知らせない）。
    const result = compareWaiting(baseline.current, { needsHuman, fleetError });
    baseline.current = result.baseline;
    const message = messageOf(result.added);
    if (message) show(message);
  }, [needsHuman, fleetError]);
}
