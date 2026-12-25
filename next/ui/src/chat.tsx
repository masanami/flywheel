import { useEffect, useRef, useState } from "react";
import { Icon } from "./art.tsx";
import type { Ctx, Draft, Target } from "./model.ts";

export function Chat({ s, send, busy, target, close, draft }: Omit<Ctx, "consult"> & { target: Target; close: () => void; draft: (d: Draft) => void }) {
  const [text, setText] = useState("");
  const end = useRef<HTMLDivElement>(null);
  const messages = s.messages.filter((m) => m.kind === target.kind && m.targetId === target.id);
  const last = messages[messages.length - 1];
  const subject =
    target.kind === "decision"
      ? s.decisions.find((d) => d.id === target.id)?.question
      : target.kind === "request"
        ? s.requests.find((r) => r.id === target.id)?.title
        : target.kind === "improve"
          ? "開発方法の改善"
          : "ワークスペース全体";
  // biome-ignore lint/correctness/useExhaustiveDependencies: 発言が増えたときに末尾へ動かす
  useEffect(() => {
    end.current?.scrollIntoView({ block: "nearest" });
  }, [messages.length]);
  async function ask() {
    if (await send({ action: "consult", kind: target.kind, targetId: target.id, text })) setText("");
  }
  return (
    <aside className="chat stack" aria-label="相談">
      <div className="spread">
        <h3>
          <Icon name="chat" />
          相談
        </h3>
        <button type="button" className="icon" aria-label="相談を閉じる" onClick={close}>
          <Icon name="close" />
        </button>
      </div>
      <p className="note">
        話題: {subject}
        {"\n"}相談しても、仕事の開始・承認・公開は行われません。
      </p>
      {target.kind === "decision" && (
        <button type="button" className="link" onClick={() => { close(); location.hash = "#inbox"; }}>
          <Icon name="back" size={15} />
          元の判断に戻る
        </button>
      )}
      <div className="messages stack" aria-live="polite">
        {!messages.length && <p className="sub plain">状況、選択肢の違い、次に頼むことなどを聞けます。</p>}
        {messages.map((m) => (
          <div key={m.id} className={m.role}>
            <span className="sub">{m.role === "user" ? "あなた" : s.workspace.demo ? "試験用の代役" : "Flywheel"}</span>
            <p className="pre">{m.text}</p>
            {m.status === "failed" && <span className="sub">応答を得られませんでした。もう一度送ってください。</span>}
            {m.draft && (
              <button type="button" onClick={() => m.draft && draft(m.draft)}>
                <Icon name="edit" size={15} />
                依頼の下書きを開く
              </button>
            )}
          </div>
        ))}
        {last?.status === "pending" && <span className="sub">考えています…</span>}
        <div ref={end} />
      </div>
      <form onSubmit={(e) => { e.preventDefault(); ask(); }}>
        <label>
          相談の内容
          <textarea rows={3} value={text} onChange={(e) => setText(e.target.value)} />
        </label>
        <div className="actions top">
          <button type="submit" className="primary" disabled={busy || !text.trim()}>
            <Icon name="send" size={16} />
            送る
          </button>
        </div>
      </form>
    </aside>
  );
}
