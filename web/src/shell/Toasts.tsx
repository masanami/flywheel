import { useEffect, useRef, useState } from "react";
import type { Notice } from "../api/types.gen.ts";
import { CLOSE_LABEL } from "../labels.ts";
import { NOTICE_BADGE, type NoticeLine, noticeLine } from "../notices.ts";
import { Tag } from "../parts/Tag.tsx";
import { TOAST_LIST_LABEL } from "../screens/shell/words.ts";
import { useNoticesResult } from "../useNotices.ts";

export const TOAST_MS = 6000;
// 自動では消さない終わった理由: サイクルが止まった知らせ（費用の上限・利用の上限・進まなくなった・エラー・中断。
// オーナーの決定 2026-12-08・#1776）。ふつうに終わった知らせ（進められるものが無くなった・止めた）とほかの知らせは TOAST_MS で消える。
const HALTED_END_REASONS = new Set([
  "budget",
  "rate_limited",
  "stalled",
  "error",
  "interrupted",
]);

export const isSticky = (n: Notice): boolean =>
  n.kind === "cycle_ended" && HALTED_END_REASONS.has(n.end_reason ?? "");

interface Toast {
  // 知らせの鍵はエージェントをまたぐと重なりうるので、エージェントの名前を足して識別する。
  id: string;
  agentName: string;
  line: NoticeLine;
  sticky: boolean;
}

// 画面の右下（本文の列の隅・対話の欄の手前）に出す知らせ。知らせは対話の欄には積まない（オーナーの決定 2026-12-08）。これは 4 種類の知らせの決まりで、flywheel の文（発言の主 flywheel。docs/features/chat-speaks-first.md）はこれと別に欄へ出る。
// 形は試作 v8 の .st-toast（「知らせ」の札・本文・右上の ×）。読み上げは一覧の aria-live で伝える。
// 開いた時点で既にあった知らせは出さない（見ていなかった間の分は「おかえり」の要約の担当）。
// そのエージェントを見始めて最初に読めた一覧を基準にし、以降に増えた知らせだけを出す。
// 自動で消さないトーストは × を押すまで持ち、別のエージェントを見ている間・状態が ok でない間は隠すだけにする。
export function Toasts({ agentName }: { agentName: string | null }) {
  const result = useNoticesResult(agentName);
  const seen = useRef<Set<string> | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());

  const dismiss = (id: string) => {
    const t = timers.current.get(id);
    if (t !== undefined) clearTimeout(t);
    timers.current.delete(id);
    setToasts((xs) => xs.filter((x) => x.id !== id));
  };

  // 見るエージェントが変わるとき（と部品が外れるとき）は、自動で消える分を捨て、基準を取り直す。
  // biome-ignore lint/correctness/useExhaustiveDependencies: 見るエージェントが変わったときだけ
  useEffect(() => {
    seen.current = null;
    const map = timers.current;
    return () => {
      for (const t of map.values()) clearTimeout(t);
      map.clear();
      setToasts((xs) => xs.filter((x) => x.sticky));
    };
  }, [agentName]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: 読めた一覧が変わったときだけ見る
  useEffect(() => {
    if (agentName === null || result.state !== "ready") return;
    const lines = result.data.notices.map((n) => ({
      n,
      line: noticeLine(n, agentName),
    }));
    if (seen.current === null) {
      seen.current = new Set(lines.map((l) => l.line.key));
      return;
    }
    const known = seen.current;
    const fresh: Toast[] = lines
      .filter((l) => !known.has(l.line.key))
      .map((l) => ({
        id: `${agentName}\n${l.line.key}`,
        agentName,
        line: l.line,
        sticky: isSticky(l.n),
      }));
    if (fresh.length === 0) return;
    for (const t of fresh) known.add(t.line.key);
    setToasts((xs) => [...xs, ...fresh]);
    for (const t of fresh) {
      if (t.sticky) continue;
      timers.current.set(
        t.id,
        setTimeout(() => dismiss(t.id), TOAST_MS),
      );
    }
  }, [agentName, result]);

  const shown = toasts.filter((t) => t.agentName === agentName);
  if (shown.length === 0) return null;
  return (
    <ul
      className="toasts"
      data-testid="toasts"
      aria-label={TOAST_LIST_LABEL}
      aria-live="polite"
    >
      {shown.map(({ id, line, sticky }) => (
        <li
          key={id}
          className="toast"
          data-testid="toast"
          data-sticky={sticky ? "true" : "false"}
          role={sticky ? "alert" : undefined}
        >
          <div className="toast-text">
            <Tag className="notice-badge">{NOTICE_BADGE}</Tag>{" "}
            {line.href ? (
              <a href={line.href}>{line.text}</a>
            ) : (
              <span>{line.text}</span>
            )}
            {line.guide ? <div className="hint">{line.guide}</div> : null}
          </div>
          <button
            type="button"
            className="toast-close"
            aria-label={CLOSE_LABEL}
            onClick={() => dismiss(id)}
          >
            ×
          </button>
        </li>
      ))}
    </ul>
  );
}
