import { useEffect, useRef, useState } from "react";
import { api } from "../../api/client.ts";
import { CLOSE_LABEL } from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { useScreenData } from "../../shell/useScreenData.ts";
import type { WaitingRow } from "../../shell/waitingRows.ts";
import { formatUsd } from "../../usd.ts";
import { useNoticesResult } from "../../useNotices.ts";
import {
  type OpenedStamp,
  greetingOf,
  mergedSummary,
  readStamp,
  writeStamp,
} from "./greeting.ts";
import { CATEGORY_LABELS, categoryOf } from "./words.ts";

function Summary({
  live,
  agentName,
  rows,
  prev,
}: {
  live: LiveState;
  agentName: string;
  rows: WaitingRow[];
  prev: OpenedStamp;
}) {
  const notices = useNoticesResult(agentName);
  // 保存の値が壊れて日時の範囲を外れていても画面が落ちないように、1970 年より前は 1970 年にする。
  const since = new Date(Math.max(prev.at, 0)).toISOString();
  const runs = useScreenData(live, agentName, (signal) =>
    api.runs(agentName, since, signal),
  ).result;
  const known = new Set(prev.keys);
  const added = new Map<string, number>();
  for (const r of rows) {
    if (known.has(r.key)) continue;
    const label = CATEGORY_LABELS[categoryOf(r)];
    added.set(label, (added.get(label) ?? 0) + 1);
  }
  const addedCount = [...added.values()].reduce((a, b) => a + b, 0);
  const stopped = new Set(
    (live.data[agentName]?.challenges?.challenges ?? [])
      .filter(
        (c) =>
          c.status !== "done" &&
          c.status !== "withdrawn" &&
          c.card.progress?.category === "stopped",
      )
      .map((c) => c.id),
  ).size;
  const items: string[] = [];
  if (addedCount > 0)
    items.push(
      `あなた待ちが ${addedCount} 件増えました: ${[...added]
        .map(([label, n]) => `${label} ${n}`)
        .join("・")}。`,
    );
  if (notices.state === "ready") {
    const m = mergedSummary(notices.data.notices, prev.at);
    items.push(
      m.count === 0
        ? "main マージはまだありません。"
        : `main マージ ${m.count} 件${m.atLeast ? "以上" : ""}。`,
    );
  }
  if (stopped > 0) items.push(`停止中 ${stopped} 件。`);
  if (runs.state === "ready") {
    const cost = runs.data.runs.reduce((a, r) => a + (r.cost_usd ?? 0), 0);
    if (cost > 0) items.push(`この間に使った額 ${formatUsd(cost)}。`);
  }
  if (items.length === 0) return null;
  return (
    <ul>
      {items.map((t) => (
        <li key={t}>{t}</li>
      ))}
    </ul>
  );
}

// 前に開いてから 1 時間以上たっていたら、挨拶の見出しと、その間に起きたことの要約を出す。
// 最後に開いた時刻は、画面を離れたときに更新する（開いた時点では更新しない）。
export function WaitingGreeting({
  live,
  agentName,
  rows,
}: {
  live: LiveState;
  agentName: string;
  rows: WaitingRow[] | null;
}) {
  const [now] = useState(() => new Date());
  const [prev] = useState(() => readStamp(agentName));
  const [closed, setClosed] = useState(false);
  const rowsRef = useRef(rows);
  rowsRef.current = rows;

  useEffect(() => {
    const save = () => {
      const cur = rowsRef.current;
      if (cur === null) return;
      writeStamp(agentName, {
        at: Date.now(),
        keys: cur.map((r) => r.key).sort(),
      });
    };
    const onVisibility = () => {
      if (document.visibilityState === "hidden") save();
    };
    document.addEventListener("visibilitychange", onVisibility);
    window.addEventListener("pagehide", save);
    return () => {
      // 画面を切り替えて離れたときも更新する（戻ったときに古い時刻で見出しが出直さないように）。
      save();
      document.removeEventListener("visibilitychange", onVisibility);
      window.removeEventListener("pagehide", save);
    };
  }, [agentName]);

  if (prev === null || closed || rows === null) return null;
  const greeting = greetingOf(now, prev.at);
  if (greeting === null) return null;
  const close = () => {
    // 閉じたら、次に 1 時間以上空くまで出さない。
    writeStamp(agentName, {
      at: Date.now(),
      keys: rows.map((r) => r.key).sort(),
    });
    setClosed(true);
  };
  return (
    <section
      className="waiting-greeting card"
      aria-label="席を外していた間の要約"
      data-testid="waiting-greeting"
    >
      <header>
        <b>{greeting.hello}</b>{" "}
        <span className="waiting-greeting-since">{greeting.since}</span>
        <button type="button" aria-label={CLOSE_LABEL} onClick={close}>
          ×
        </button>
      </header>
      <Summary live={live} agentName={agentName} rows={rows} prev={prev} />
    </section>
  );
}
