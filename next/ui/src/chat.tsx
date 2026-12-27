import { useEffect, useRef, useState } from "react";
import { Icon } from "./art.tsx";
import { answers, condition, conversationOf, type Drafts, type Form, follow, fresh, gather, heir, inherit, type Keys, keyFor, type Picks, pick, resend, sent, settled, start, topic, topicKey, topicOf, unanswered, unborn, unsent, write } from "./conversation.ts";
import { time } from "./format.ts";
import type { Conversation, Ctx, Draft, Message, Target } from "./model.ts";
import { Status } from "./parts.tsx";

type Panel = Omit<Ctx, "consult">;

// Memo は、画面を閉じても残す、いまの会話、書きかけの内容、操作の鍵。
export type Memo = {
  picks: Picks;
  choose: (fn: (p: Picks) => Picks) => void;
  drafts: Drafts;
  edit: (fn: (d: Drafts) => Drafts) => void;
  keys: Keys;
  forms: Map<string, Form>;
  flight: { at: string }; // 受け付けを待っている会話
};

export function Chat({ s, send, busy, target, close, draft, memo }: Panel & { target: Target; close: () => void; draft: (d: Draft) => void; memo: Memo }) {
  // いまの会話と、その話題。受け付けられた会話は、一覧に出る前でもそのまま続ける。
  const now = memo.picks.get(topicKey(target)) || { id: "", on: target };
  const at = settled(s, now.id);
  const [listing, list] = useState(false);
  const end = useRef<HTMLDivElement>(null);
  const chat = s.conversations.find((c) => c.id === at);
  const on: Target = chat ? { kind: chat.kind, id: chat.targetId } : now.on;
  const messages = chat ? s.messages.filter((m) => conversationOf(m) === chat.id) : [];
  const waiting = messages.find((m) => m.status === "pending");
  const wait = waiting && s.activities.find((r) => r.messageId === waiting.id)?.wait;
  const failed = unanswered(messages);
  const next = chat ? heir(s, chat.id) : "";
  const text = memo.drafts.get(at) || "";
  const { drafts, edit, keys, flight } = memo;
  const waits = unsent(drafts).filter((id) => id !== at);
  useEffect(() => {
    inherit(keys, s, flight.at);
    if (gather(drafts, s, flight.at) !== drafts) edit((d) => gather(d, s, flight.at));
  }, [s, drafts, edit, keys, flight, busy]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: 発言や質問が増えたとき、会話を選び直したときに末尾へ動かす
  useEffect(() => {
    end.current?.scrollIntoView({ block: "nearest" });
  }, [messages.length, at, listing, chat?.ask?.id]);

  function open(id: string, to: Target) {
    memo.choose((p) => pick(p, target, id, to));
    list(false);
  }
  // 会話 id へ発言を送り、受け付けられた会話を続ける。待つ間に画面を閉じても、開き直しても、続きは同じ会話になる。
  // 待つ間に別の会話を始めても、その会話はそのままにする。
  async function say(id: string, key: string, what: ReturnType<typeof consult>) {
    if (flight.at) return;
    flight.at = id;
    memo.choose((p) => pick(p, target, id, on));
    const r = await send({ key, ...what });
    flight.at = "";
    const to = r?.conversationId;
    if (to) memo.choose((p) => follow(p, id, to));
    return r;
  }
  // 入力欄の文章を送る。
  async function ask(id: string, text: string) {
    const what = resend(keys, id, consult(id, on, text));
    const r = await say(id, keyFor(keys, id, JSON.stringify(what)), what);
    if (!r) return;
    memo.keys.delete(id);
    edit((d) => sent(d, id, text, r.conversationId));
  }
  // 新しい会話でのやり直しは、その文章を入れた新しい会話から送る。受け付けられなければ、そこに残る。
  function anew(m: Message) {
    if (flight.at) return;
    const key = `anew-${m.id}`;
    const again = [...memo.keys].find(([id, v]) => v.key === key && drafts.get(id) === m.text)?.[0];
    const id = again || fresh(on);
    memo.keys.set(id, { body: JSON.stringify(consult(id, on, m.text)), key });
    edit((d) => write(d, id, m.text));
    ask(id, m.text);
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
        <button type="button" className="link" aria-expanded={listing} disabled={!s.conversations.length && !waits.length} onClick={() => list(!listing)}>
          <Icon name="layers" size={15} />
          会話の一覧（{s.conversations.length}）
        </button>
        <button type="button" className="link" disabled={unborn(at) && at !== flight.at && !listing} onClick={() => open(start(drafts, target, flight.at), target)}>
          <Icon name="plus" size={15} />
          新しい会話
        </button>
      </div>
      {listing ? (
        <div className="threads">
          {waits.map((id) => (
            <button type="button" key={id} onClick={() => open(id, topicOf(id))}>
              <b>{drafts.get(id)?.trim().split("\n")[0]}</b>
              <span className="sub">{topic(s, topicOf(id))}</span>
              <span className="sub">{id === flight.at ? "送信中" : "書きかけの新しい会話"}</span>
            </button>
          ))}
          {s.conversations.map((c) => (
            <button type="button" key={c.id} aria-current={c.id === at ? "true" : undefined} onClick={() => open(c.id, { kind: c.kind, id: c.targetId })}>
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
            {chat ? `会話: ${chat.title}` : unborn(at) ? "新しい会話" : "会話: 始めた会話を読み込んでいます…"}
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
            {unborn(at) && <p className="sub plain">状況、選択肢の違い、次に頼むことなどを聞けます。前の会話の続きは「会話の一覧」から選べます。</p>}
            {messages.map((m) => (
              <div key={m.id} className={m.role}>
                <span className="sub">{m.role === "user" ? "あなた" : s.workspace.demo ? "試験用の代役" : "Flywheel"}</span>
                <p className="pre">{m.text}</p>
                {(m.reason || m.status === "failed") && <span className="sub">{m.reason || "応答を得られませんでした。"}</span>}
                {m.draft && (
                  <button type="button" onClick={() => m.draft && draft(m.draft)}>
                    <Icon name="edit" size={15} />
                    依頼の下書きを開く
                  </button>
                )}
              </div>
            ))}
            {failed && !next && (
              <div className="actions" role="alert">
                {failed !== messages.at(-1) && <span className="sub">応答の無い発言: {failed.text}</span>}
                {failed.cause === "session" && <span className="sub">新しい会話には、これまでのやり取りは引き継がれません。</span>}
                <button type="button" className={failed.cause === "session" ? "primary" : ""} disabled={busy} onClick={() => anew(failed)}>
                  新しい会話でやり直す
                </button>
                <button type="button" disabled={busy} onClick={() => say(at, `again-${failed.id}`, consult(at, on, failed.text))}>
                  {failed.cause === "session" ? "もう一度再開を試す" : "この会話でもう一度送る"}
                </button>
              </div>
            )}
            {waiting && !chat?.ask && <span className="sub">{wait || chat?.wait || "考えています…"}</span>}
            {chat?.ask && <AskForm key={chat.ask.id} chat={chat} send={send} busy={busy} memo={memo} />}
            <div ref={end} />
          </div>
          {next ? (
            <div className="actions">
              <span className="sub">会話を分ける前の相談です。続きは新しい会話に引き継いでいます。</span>
              <button type="button" onClick={() => open(next, on)}>
                続きの会話を開く
              </button>
            </div>
          ) : (
            !chat?.ask && (
              <form onSubmit={(e) => { e.preventDefault(); ask(at, text); }}>
                <label>
                  相談の内容
                  <textarea rows={3} value={text} onChange={(e) => { const v = e.target.value; memo.edit((d) => write(d, at, v)); }} />
                </label>
                <div className="spread top">
                  <span className="sub">{chat ? hint(chat, !!failed) : ""}</span>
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

// 会話 id への発言。始めていない会話なら、話題を指定して始める。
const consult = (id: string, on: Target, text: string) => ({ action: "consult", ...(unborn(id) ? { kind: on.kind, targetId: on.id, new: true } : { conversationId: id }), text });

function hint(c: Conversation, told: boolean): string {
  if (c.past) return "直近のやり取りを引き継いで、新しい会話を始めます。";
  if (c.pending || c.alive) return "";
  if (c.lost) return told ? "" : `${c.lost}。次の発言で、もう一度同じ会話の再開を試します。`;
  return "休止中です。次の発言で、同じ会話を再開します。";
}

function Condition({ c }: { c: Conversation }) {
  const { value, text } = condition(c);
  return value ? <Status value={value} text={text} /> : <span className="sub">{text}</span>;
}

function AskForm({ chat, send, busy, memo }: { chat: Conversation; memo: Memo } & Pick<Panel, "send" | "busy">) {
  const kept = memo.forms.get(chat.ask?.id || "");
  const [picked, pick] = useState(kept?.picked || new Map<string, string[]>());
  const [other, setOther] = useState(kept?.other || new Map<string, string>());
  const ask = chat.ask;
  if (!ask) return null;
  memo.forms.set(ask.id, { picked, other });
  const ready = answers(ask.questions, picked, other);
  const reply = (v: Record<string, string> | null) => {
    const what = { action: "consult-answer", conversationId: chat.id, id: ask.id, answers: v };
    return send({ key: keyFor(memo.keys, ask.id, JSON.stringify(what)), ...what });
  };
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
