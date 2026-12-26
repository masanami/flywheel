import { useEffect, useRef, useState } from "react";
import { Icon } from "./art.tsx";
import { answers, condition, conversationOf, latest, topic, unanswered } from "./conversation.ts";
import { time } from "./format.ts";
import type { Conversation, Ctx, Draft, Target } from "./model.ts";
import { Status } from "./parts.tsx";

type Panel = Omit<Ctx, "consult">;

export function Chat({ s, send, busy, target, close, draft }: Panel & { target: Target; close: () => void; draft: (d: Draft) => void }) {
  const [chosen, choose] = useState(() => latest(s, target)); // 空文字は、これから始める会話
  const [listing, list] = useState(false);
  const [text, setText] = useState("");
  const attempt = useRef({ body: "", key: "" });
  const end = useRef<HTMLDivElement>(null);
  const chat = s.conversations.find((c) => c.id === chosen);
  const on: Target = chat ? { kind: chat.kind, id: chat.targetId } : target;
  const messages = chat ? s.messages.filter((m) => conversationOf(m) === chat.id) : [];
  const waiting = messages.find((m) => m.status === "pending");
  const wait = waiting && s.activities.find((r) => r.messageId === waiting.id)?.wait;
  const failed = unanswered(messages);
  const next = chat?.past ? latest(s, on) : "";
  const replaced = !!next && next !== chosen;
  // biome-ignore lint/correctness/useExhaustiveDependencies: 発言や質問が増えたとき、会話を選び直したときに末尾へ動かす
  useEffect(() => {
    end.current?.scrollIntoView({ block: "nearest" });
  }, [messages.length, chosen, listing, chat?.ask?.id]);

  function open(id: string) {
    choose(id);
    list(false);
  }
  async function ask() {
    const where = !chat ? { kind: on.kind, targetId: on.id, new: true } : chat.past ? { kind: on.kind, targetId: on.id } : { conversationId: chat.id };
    const what = { action: "consult", ...where, text };
    // 届いたか分からずに送り直しても、同じ発言は 1 度だけ効く。
    const body = JSON.stringify(what);
    if (attempt.current.body !== body) attempt.current = { body, key: crypto.randomUUID() };
    const r = await send({ key: attempt.current.key, ...what });
    if (!r) return;
    attempt.current = { body: "", key: "" };
    setText("");
    if (r.conversationId) choose(r.conversationId);
  }
  async function redo(fresh: boolean) {
    if (!failed) return;
    const where = fresh ? { kind: on.kind, targetId: on.id, new: true } : { conversationId: chosen };
    const r = await send({ key: `${fresh ? "anew" : "again"}-${failed.id}`, action: "consult", ...where, text: failed.text });
    if (r?.conversationId) choose(r.conversationId);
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
      <div className="spread">
        <button type="button" className="link" aria-expanded={listing} disabled={!s.conversations.length} onClick={() => list(!listing)}>
          <Icon name="layers" size={15} />
          会話の一覧（{s.conversations.length}）
        </button>
        <button type="button" className="link" disabled={!chat && !listing} onClick={() => open("")}>
          <Icon name="plus" size={15} />
          新しい会話
        </button>
      </div>
      {listing ? (
        <div className="threads">
          {s.conversations.map((c) => (
            <button type="button" key={c.id} aria-current={c.id === chosen ? "true" : undefined} onClick={() => open(c.id)}>
              <b>{c.title}</b>
              <span className="sub">
                {topic(s, { kind: c.kind, id: c.targetId })}・{time(c.at)}
              </span>
              <Condition c={c} />
            </button>
          ))}
        </div>
      ) : (
        <>
          <p className="note">
            {chat ? `会話: ${chat.title}` : "新しい会話"}
            {"\n"}話題: {topic(s, on)}
            {"\n"}相談しても、仕事の開始・承認・公開は行われません。
          </p>
          {on.kind === "decision" && (
            <button type="button" className="link" onClick={() => { close(); location.hash = "#inbox"; }}>
              <Icon name="back" size={15} />
              元の判断に戻る
            </button>
          )}
          <div className="messages stack" aria-live="polite">
            {!messages.length && <p className="sub plain">状況、選択肢の違い、次に頼むことなどを聞けます。前の会話の続きは「会話の一覧」から選べます。</p>}
            {messages.map((m) => (
              <div key={m.id} className={m.role}>
                <span className="sub">{m.role === "user" ? "あなた" : s.workspace.demo ? "試験用の代役" : "Flywheel"}</span>
                <p className="pre">{m.text}</p>
                {m.status === "failed" && <span className="sub">{m.reason || "応答を得られませんでした。"}</span>}
                {m.draft && (
                  <button type="button" onClick={() => m.draft && draft(m.draft)}>
                    <Icon name="edit" size={15} />
                    依頼の下書きを開く
                  </button>
                )}
              </div>
            ))}
            {failed && !chat?.past && (
              <div className="actions" role="alert">
                {failed.cause === "session" && <span className="sub">新しい会話には、これまでのやり取りは引き継がれません。</span>}
                <button type="button" className={failed.cause === "session" ? "primary" : ""} disabled={busy} onClick={() => redo(true)}>
                  新しい会話でやり直す
                </button>
                <button type="button" disabled={busy} onClick={() => redo(false)}>
                  {failed.cause === "session" ? "もう一度再開を試す" : "この会話でもう一度送る"}
                </button>
              </div>
            )}
            {waiting && !chat?.ask && <span className="sub">{wait || chat?.wait || "考えています…"}</span>}
            {chat?.ask && <AskForm key={chat.ask.id} chat={chat} send={send} busy={busy} />}
            <div ref={end} />
          </div>
          {replaced ? (
            <div className="actions">
              <span className="sub">会話を分ける前の相談です。続きは新しい会話に引き継いでいます。</span>
              <button type="button" onClick={() => open(next)}>
                続きの会話を開く
              </button>
            </div>
          ) : (
            !chat?.ask && (
              <form onSubmit={(e) => { e.preventDefault(); ask(); }}>
                <label>
                  相談の内容
                  <textarea rows={3} value={text} onChange={(e) => setText(e.target.value)} />
                </label>
                <div className="spread top">
                  <span className="sub">{chat ? hint(chat) : ""}</span>
                  <button type="submit" className="primary" disabled={busy || !text.trim()}>
                    <Icon name="send" size={16} />
                    送る
                  </button>
                </div>
              </form>
            )
          )}
        </>
      )}
    </aside>
  );
}

function hint(c: Conversation): string {
  if (c.past) return "直近のやり取りを引き継いで、新しい会話を始めます。";
  if (c.pending || c.lost || c.alive) return "";
  return "休止中です。次の発言で、同じ会話を再開します。";
}

function Condition({ c }: { c: Conversation }) {
  const { value, text } = condition(c);
  return value ? <Status value={value} text={text} /> : <span className="sub">{text}</span>;
}

function AskForm({ chat, send, busy }: { chat: Conversation } & Pick<Panel, "send" | "busy">) {
  const [picked, pick] = useState(new Map<string, string[]>());
  const [other, setOther] = useState(new Map<string, string>());
  const ask = chat.ask;
  if (!ask) return null;
  const ready = answers(ask.questions, picked, other);
  const reply = (v: Record<string, string> | null) => send({ action: "consult-answer", conversationId: chat.id, id: ask.id, answers: v });
  const choose = (key: string, label: string, multi: boolean) => {
    const now = picked.get(key) || [];
    pick(new Map(picked).set(key, !multi ? [label] : now.includes(label) ? now.filter((x) => x !== label) : [...now, label]));
    if (!multi) setOther(new Map(other).set(key, ""));
  };
  return (
    <form className="ask stack" aria-label="あなたへの質問" onSubmit={(e) => { e.preventDefault(); if (ready) reply(ready); }}>
      {ask.questions.map((q) => (
        <fieldset key={q.key}>
          <legend>{q.text}</legend>
          {q.options.map((o) => (
            <label className="check" key={o.label}>
              <input type={q.multi ? "checkbox" : "radio"} name={q.key} checked={(picked.get(q.key) || []).includes(o.label)} onChange={() => choose(q.key, o.label, q.multi)} />
              <span>
                {o.label}
                {o.description && <span className="sub"> {o.description}</span>}
              </span>
            </label>
          ))}
          <label>
            {q.options.length ? "ほかの答え" : "答え"}
            <input
              type="text"
              value={other.get(q.key) || ""}
              onChange={(e) => {
                setOther(new Map(other).set(q.key, e.target.value));
                if (!q.multi) pick(new Map(picked).set(q.key, []));
              }}
            />
          </label>
        </fieldset>
      ))}
      <span className="sub">答えはこの会話だけに伝わります。仕事の承認にはなりません。</span>
      <div className="actions">
        <button type="submit" className="primary" disabled={busy || !ready}>
          答える
        </button>
        <button type="button" disabled={busy} onClick={() => reply(null)}>
          答えずに続ける
        </button>
      </div>
    </form>
  );
}
