import { useLayoutEffect, useRef, useState } from "react";

const MIN_WIDTH = 280;
const RAIL_WIDTH = 64;
const MAIN_WIDTH = 360;
const HANDLE_WIDTH = 8;
const STORAGE_KEY = "flywheel.chat.width";

// 覚えた幅が無い・不正なときは null。そのときの幅は CSS（左の列を除いた領域の半分）が決める。
export function readChatWidth(): number | null {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw === null || raw.trim() === "") return null;
    const value = Number(raw);
    return Number.isFinite(value) && value >= MIN_WIDTH ? value : null;
  } catch {
    return null;
  }
}

// 左の列（64px。親の .shell に含まれる）と本文の操作領域を左側に残す。CSS の幅制限と同じ境界を使う。
export function ChatResizeHandle({
  width,
  onWidth,
}: {
  width: number | null;
  onWidth: (width: number) => void;
}) {
  const handle = useRef<HTMLDivElement>(null);
  const [max, setMax] = useState(MIN_WIDTH);
  const [shell, setShell] = useState(0);
  const drag = useRef<{ x: number; width: number } | null>(null);

  useLayoutEffect(() => {
    const container = handle.current?.parentElement;
    if (!container) return;
    const measure = () => {
      setShell(container.clientWidth);
      setMax(
        Math.max(
          MIN_WIDTH,
          container.clientWidth - RAIL_WIDTH - MAIN_WIDTH - HANDLE_WIDTH,
        ),
      );
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(container);
    return () => observer.disconnect();
  }, []);

  const base = width ?? Math.round((shell - RAIL_WIDTH) / 2);
  const actual = Math.max(MIN_WIDTH, Math.min(base, max));
  const change = (value: number) => {
    const next = Math.round(Math.max(MIN_WIDTH, Math.min(max, value)));
    onWidth(next);
    try {
      localStorage.setItem(STORAGE_KEY, String(next));
    } catch {
      // 保存できなくても、その画面内での調整はできる。
    }
  };

  return (
    <div
      className="chat-resize"
      ref={handle}
      role="separator"
      aria-label="対話欄の横幅"
      aria-orientation="vertical"
      aria-valuemin={MIN_WIDTH}
      aria-valuemax={max}
      aria-valuenow={actual}
      aria-valuetext={`${actual}px`}
      tabIndex={0}
      onPointerDown={(e) => {
        if (e.button !== 0 || !e.isPrimary) return;
        e.preventDefault();
        e.currentTarget.focus();
        e.currentTarget.setPointerCapture(e.pointerId);
        drag.current = { x: e.clientX, width: actual };
      }}
      onPointerMove={(e) => {
        if (drag.current && e.currentTarget.hasPointerCapture(e.pointerId))
          change(drag.current.width + drag.current.x - e.clientX);
      }}
      onLostPointerCapture={() => {
        drag.current = null;
      }}
      onKeyDown={(e) => {
        const step = e.shiftKey ? 80 : 20;
        const next = {
          ArrowLeft: actual + step,
          ArrowRight: actual - step,
          Home: MIN_WIDTH,
          End: max,
        }[e.key];
        if (next === undefined) return;
        e.preventDefault();
        change(next);
      }}
    />
  );
}
