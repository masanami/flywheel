import { useEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import type { Notice } from "../api/types.gen.ts";
import type { LiveState } from "../live/useLive.ts";
import { type NoticeLine, noticeLine } from "../notices.ts";
import { useScreenData } from "./useScreenData.ts";

export const TOAST_MS = 6000;
export const TOAST_CLOSE_LABEL = "閉じる";
// 自動では消さない終わった理由（エラー・進まなかった・中断）。ほかの知らせは TOAST_MS で消える。
const ABNORMAL_END_REASONS = new Set(["error", "stalled", "interrupted"]);

export const isSticky = (n: Notice): boolean =>
  n.kind === "cycle_ended" && ABNORMAL_END_REASONS.has(n.end_reason ?? "");

interface Toast {
  line: NoticeLine;
  sticky: boolean;
}

// 画面の隅に出す知らせ。開いた時点で既にあった知らせは出さない（見ていなかった間の分は「おかえり」の要約の担当）。
// 最初に読めた一覧を基準にし、以降に増えた知らせだけを出す。エージェントごとに作り直す（key）こと。
export function Toasts({
  live,
  agentName,
}: {
  live: LiveState;
  agentName: string;
}) {
  const { result } = useScreenData(live, agentName, () =>
    api.notices(agentName),
  );
  const seen = useRef<Set<string> | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());

  const dismiss = (key: string) => {
    const t = timers.current.get(key);
    if (t !== undefined) clearTimeout(t);
    timers.current.delete(key);
    setToasts((xs) => xs.filter((x) => x.line.key !== key));
  };

  // biome-ignore lint/correctness/useExhaustiveDependencies: 読めた一覧が変わったときだけ見る
  useEffect(() => {
    if (result.state !== "ready") return;
    const lines = result.data.notices.map((n) => ({
      n,
      line: noticeLine(n, agentName),
    }));
    if (seen.current === null) {
      seen.current = new Set(lines.map((l) => l.line.key));
      return;
    }
    const known = seen.current;
    const fresh = lines.filter((l) => !known.has(l.line.key));
    if (fresh.length === 0) return;
    for (const l of fresh) known.add(l.line.key);
    setToasts((xs) => [
      ...xs,
      ...fresh.map((l) => ({ line: l.line, sticky: isSticky(l.n) })),
    ]);
    for (const l of fresh) {
      if (isSticky(l.n)) continue;
      timers.current.set(
        l.line.key,
        setTimeout(() => dismiss(l.line.key), TOAST_MS),
      );
    }
  }, [result]);

  useEffect(() => {
    const map = timers.current;
    return () => {
      for (const t of map.values()) clearTimeout(t);
      map.clear();
    };
  }, []);

  if (toasts.length === 0) return null;
  return (
    <ul className="toasts" data-testid="toasts" aria-label="知らせ">
      {toasts.map(({ line, sticky }) => (
        <li
          key={line.key}
          className="toast"
          data-testid="toast"
          data-sticky={sticky ? "true" : "false"}
          role={sticky ? "alert" : "status"}
        >
          <div className="toast-text">
            {line.href ? (
              <a href={line.href}>{line.text}</a>
            ) : (
              <span>{line.text}</span>
            )}
            {line.guide ? <div className="now-hint">{line.guide}</div> : null}
          </div>
          <button
            type="button"
            className="toast-close"
            aria-label={TOAST_CLOSE_LABEL}
            onClick={() => dismiss(line.key)}
          >
            ×
          </button>
        </li>
      ))}
    </ul>
  );
}
