import { useEffect, useRef, useState } from "react";
import type { LiveState } from "../live/useLive.ts";
import { ChatWaiting } from "./chatWaiting.ts";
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

// 増えた待ちの 1 回分。画面のトーストが同じ判定の結果を共有して読む（seq は読み直しごとに増える）。
export interface WaitingAdded {
  seq: number;
  message: WaitingMessage;
}

// あなた待ちが増えたら、ブラウザの通知を出し、増えた分を返す（トーストが共有する）。枠で 1 回だけ使う（画面ごとに使うと、画面を移るたびに
// 基準を取り直し、取りこぼす）。基準はメモリにだけ持つので、再読み込みの時点で在る待ちは知らせない。
export function useWaitingNotification(
  { needsHuman, fleetError }: LiveState,
  agent: string | undefined,
) {
  const [waitingRevision, refresh] = useState(0);
  const [chat] = useState(() => new ChatWaiting(() => refresh((n) => n + 1)));
  useEffect(() => chat.listen(), [chat]);
  const baseline = useRef<WaitingBaseline>(new Map());
  const seq = useRef(0);
  const [added, setAdded] = useState<WaitingAdded | null>(null);
  useEffect(() => {
    // 許可の無い間も基準は進める（許可した後に、前から在った待ちをまとめて知らせない）。
    const result = compareWaiting(baseline.current, { needsHuman, fleetError });
    baseline.current = result.baseline;
    chat.update(agent, result, needsHuman !== null || fleetError !== null);
    const message = messageOf(result.added);
    if (message) {
      show(message);
      seq.current += 1;
      setAdded({ seq: seq.current, message });
    }
  }, [needsHuman, fleetError, agent, chat]);
  return { added, waitingRevision };
}
