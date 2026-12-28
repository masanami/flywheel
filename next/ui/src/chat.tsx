import { useEffect, useRef, useState } from "react";
import { Icon } from "./art.tsx";
import { ChangeCard } from "./change.tsx";
import { address, answers, condition, conversationOf, type Drafts, type Editing, type Form, follow, fresh, gather, heir, inherit, type Keys, keyFor, type Picks, pick, resend, sent, settled, start, topic, topicKey, topicOf, unanswered, unborn, unsent, type Ways, wayOf, write } from "./conversation.ts";
import { time } from "./format.ts";
import type { Confirm, Conversation, Ctx, Draft, Message, Target } from "./model.ts";
import { Asking, DraftCard, effect, OrderCard, orderKinds, places, ReportCard, sure } from "./order.tsx";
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
  ways: Ways;
  turn: (fn: (w: Ways) => Ways) => void;
};

export function Chat({ s, send, busy, target, close, compose, memo }: Panel & { target: Target; close: () => void; compose: (e: Editing) => void; memo: Memo }) {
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
  const way = wayOf(memo.ways, at);
  const turn = (v: Partial<typeof way>) => memo.turn((w) => new Map(w).set(at, { ...way, ...v }));
  // 登録の前の確認。from は下書きの発言で、空なら入力欄の文章。way は送ったときの種類と保存先。
  // 返事を待つ間も含めて、内容・種類・保存先を変えたら、確認からやり直す。
  const [asking, inquire] = useState<{ at: string; from: string; text: string; way?: string; c: Confirm }>();
  const shape = (w: typeof way) => JSON.stringify([w.order, w.kind, w.kind === "document" ? w.place : ""]);
  const live = asking?.at === at && (asking.from || asking.text === text) ? asking : undefined;
  const moved = !!live?.way && live.way !== shape(way);
  const doubt = moved ? undefined : live;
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
  async function say(id: string, key: string, what: Record<string, unknown>) {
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
  // 入力欄の文章を、仕事の依頼として送る。曖昧なら登録されずに確認が返る。
  // 確かめた後は、選択欄ではなく、確認 c に示した内容そのものを送る。
  async function order(c?: Confirm) {
    const id = at;
    const what = resend(keys, id, { action: "order", ...address(id, on), text, order: c?.order || { kind: way.kind, ...(way.kind === "document" ? { place: way.place } : {}) }, ...(c ? sure(c) : {}) });
    const r = await say(id, keyFor(keys, id, JSON.stringify(what)), what);
    if (!r) return;
    keys.delete(id);
    if (r.confirm) return inquire({ at: id, from: "", text, way: shape(way), c: r.confirm });
    inquire(undefined);
    memo.turn((w) => new Map([...w].filter(([k]) => k !== id)));
    edit((d) => sent(d, id, text, r.conversationId));
  }
  // 下書きを、書き写さずに依頼する。同じ下書きからは 1 件だけ登録される。
  async function accept(m: Message, c?: Confirm) {
    const slot = `draft:${m.id}`;
    const what = { action: "order", draft: m.id, ...(c ? sure(c) : {}) };
    const r = await say(at, keyFor(keys, slot, JSON.stringify(what)), what);
    if (!r) return;
    keys.delete(slot);
    inquire(r.confirm && { at, from: m.id, text: "", c: r.confirm });
  }
  // 終えられなかった調査か記録を、同じ内容でもう一度依頼する。確かめることがあれば、確認 c を読んでから登録する。
  async function repeat(m: Message, d: Draft, c?: Confirm) {
    const { title, body, acceptance, reason, place, kind } = d;
    const what = { action: "order", ...address(at, on), order: { title, body, acceptance, reason, place, kind }, ...(c ? sure(c) : {}) };
    // 1 つの結果からのやり直しは、何度押しても 1 件だけ
    const slot = `repeat-${m.id}`;
    const r = await say(at, c ? keyFor(keys, slot, JSON.stringify(what)) : slot, what);
    if (!r) return;
    if (c && r.confirm) keys.delete(slot);
    inquire(r.confirm && { at, from: m.id, text: "", c: r.confirm });
  }
  const rewrite = (m: Message, d = m.draft) => d && compose({ draft: d, at, on, from: m.id });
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

  const newest = [...messages].reverse().find((m) => m.draft && !m.ordered);
  const again = (m: Message) => {
    const o = messages.find((x) => x.id === m.report?.order)?.order;
    const retried = messages.some((x) => x.at > m.at && x.order?.title === o?.title && x.order?.body === o?.body);
    return o?.runId && !next && !retried && (m.report?.status === "failed" || m.report?.status === "cancelled") ? () => repeat(m, o) : undefined;
  };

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
            {unborn(at) && on.kind === "improve" && <p className="sub plain">開発方法、指示文、スキル、業務知識の改善や整理を相談できます。実績とベンチマークの結果も渡します。示された変更案は、あなたが採用するまで反映されません。</p>}
            {unborn(at) && on.kind !== "improve" && <p className="sub plain">状況、選択肢の違い、次に頼むことなどを聞けます。前の会話の続きは「会話の一覧」から選べます。</p>}
            {messages.map((m) => (
              <div key={m.id} className={m.role}>
                <span className="sub">{m.role === "user" ? "あなた" : s.workspace.demo ? "試験用の代役" : "Flywheel"}</span>
                <p className="pre">{m.text}</p>
                {(m.reason || m.status === "failed") && <span className="sub">{m.reason || "応答を得られませんでした。"}</span>}
                {m.draft && <DraftCard d={m.draft} ordered={!!m.ordered} open={m === newest} usable={!next && doubt?.from !== m.id} busy={busy} go={() => accept(m)} edit={() => rewrite(m)} />}
                {m.change && <ChangeCard m={m} c={m.change} send={send} busy={busy} />}
                {doubt?.from === m.id && <Asking c={doubt.c} busy={busy} go={() => (m.report ? repeat(m, doubt.c.order, doubt.c) : accept(m, doubt.c))} edit={() => { m.report ? compose({ draft: doubt.c.order, at, on }) : rewrite(m, doubt.c.order); inquire(undefined); }} drop={() => inquire(undefined)} />}
                {m.order && <OrderCard s={s} m={m} busy={busy} stop={(id) => send({ action: "stop-order", id })} />}
                {m.report && <ReportCard m={m} busy={busy} again={again(m)} edit={() => { const o = messages.find((x) => x.id === m.report?.order)?.order; if (o) compose({ draft: o, at, on }); }} />}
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
              <form className="compose" onSubmit={(e) => { e.preventDefault(); way.order ? order() : ask(at, text); }}>
                {doubt && !doubt.from && (
                  <Asking
                    c={doubt.c}
                    busy={busy}
                    go={() => order(doubt.c)}
                    edit={() => { compose({ draft: doubt.c.order, at, on, text }); inquire(undefined); }}
                    drop={() => inquire(undefined)}
                    consult={() => { inquire(undefined); turn({ order: false }); }}
                    drafts={messages.filter((m) => doubt.c.drafts?.includes(m.id) && !m.ordered)}
                    pick={(m) => accept(m)}
                  />
                )}
                {moved && way.order && (
                  <p className="note" role="status">
                    送った後に依頼の種類か残す場所を変えたので、まだ依頼していません。いまの選択でよければ、もう一度「依頼する」を押してください。
                  </p>
                )}
                <fieldset className="ways">
                  <legend>送り方</legend>
                  <label className="check">
                    <input type="radio" name="way" checked={!way.order} onChange={() => { turn({ order: false }); inquire(undefined); }} />
                    相談
                  </label>
                  <label className="check">
                    <input type="radio" name="way" checked={way.order} onChange={() => turn({ order: true })} />
                    仕事の依頼
                  </label>
                  <span className="sub">
                    {way.order ? `SV に仕事を頼みます。${effect(way.kind, way.place)}` : "AI と話すだけで、仕事は始まりません。"}
                    {way.order && newest && " 上の下書きどおりでよければ、その「この内容で依頼する」を使えば書き写さずに済みます。"}
                  </span>
                </fieldset>
                {way.order && (
                  <div className="pair">
                    <label>
                      依頼の種類
                      <select value={way.kind} onChange={(e) => { turn({ kind: e.target.value }); inquire(undefined); }}>
                        {orderKinds.map(([k, name]) => (
                          <option key={k} value={k}>
                            {name}
                          </option>
                        ))}
                      </select>
                    </label>
                    {way.kind === "document" && (
                      <label>
                        残す場所
                        <select value={way.place} onChange={(e) => { turn({ place: e.target.value }); inquire(undefined); }}>
                          <option value="">選んでください</option>
                          {places.map(([k, name]) => (
                            <option key={k} value={k}>
                              {name}
                            </option>
                          ))}
                        </select>
                      </label>
                    )}
                  </div>
                )}
                <label>
                  {way.order ? "依頼の内容" : "相談の内容"}
                  <textarea rows={way.order ? 4 : 3} value={text} placeholder={way.order ? examples[way.kind] : ""} onChange={(e) => { const v = e.target.value; memo.edit((d) => write(d, at, v)); }} />
                </label>
                <div className="spread top">
                  <span className="sub">{!way.order && chat ? hint(chat, !!failed) : ""}</span>
                  <button type="submit" className="primary" disabled={busy || !text.trim()}>
                    <Icon name="send" size={16} />
                    {way.order ? "依頼する" : "送る"}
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

// 会話 id への発言。
const consult = (id: string, on: Target, text: string) => ({ action: "consult", ...address(id, on), text });

const examples: Record<string, string> = {
  develop: "1 行目が題名になります\n続けて条件や背景\n受入条件: 何が見えれば完了か",
  research: "1 行目が題名になります\n続けて、調べることと知りたい理由",
  document: "題名\n合意: 決まったこと\n理由: そう決めた理由",
};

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
