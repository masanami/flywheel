import { type ReactNode, useEffect, useRef } from "react";
import { Icon } from "./art.tsx";
import { eventLabel, label, short, time } from "./format.ts";
import type { EventT, State } from "./model.ts";

export function Status({ value, text }: { value: string; text?: string }) {
  return <span className={`status ${value}`}>{text || label(value)}</span>;
}

export function Dialog({ title, close, children }: { title: string; close: () => void; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const d = ref.current;
    if (d && !d.open) d.showModal();
  }, []);
  return (
    <dialog ref={ref} aria-label={title} onCancel={(e) => { e.preventDefault(); close(); }}>
      <div className="spread">
        <h2>{title}</h2>
        <button type="button" className="icon" aria-label="閉じる" onClick={close}>
          <Icon name="close" />
        </button>
      </div>
      {children}
    </dialog>
  );
}

export function Rev({ v }: { v: string }) {
  return v ? <code title={v}>{short(v)}</code> : <span>—</span>;
}

export function Feed({ s, items }: { s: State; items: EventT[] }) {
  const shown = items.filter((e) => eventLabel(e.kind));
  const actor: Record<string, string> = { user: "あなた", sv: "SV" };
  return (
    <div className="feed">
      {!shown.length && <p className="sub">まだ記録はありません。</p>}
      {[...shown].reverse().slice(0, 40).map((e) => (
        <div key={e.seq}>
          <span className="sub">
            {time(e.at)}
            {actor[e.actor] ? `・${actor[e.actor]}` : ""}・{eventLabel(e.kind)}
          </span>
          {e.requestId && s.requests.some((r) => r.id === e.requestId) ? <a href={`#work/${e.requestId}`}>{e.text}</a> : <span>{e.text}</span>}
        </div>
      ))}
    </div>
  );
}
