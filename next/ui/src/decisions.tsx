import { useEffect, useState } from "react";
import { Icon } from "./art.tsx";
import { short, time } from "./format.ts";
import type { Ctx, Decision, State } from "./model.ts";
import { type Notice, notice, turnOff, turnOn } from "./notify.ts";
import { Status } from "./parts.tsx";

// 答えるまで仕事が進まない判断を先に、始めなくてもよい提案を後に置く。
export const openDecisions = (s: State) =>
  s.decisions.filter((d) => d.status === "open").sort((a, b) => Number(a.kind === "proposal") - Number(b.kind === "proposal") || a.createdAt - b.createdAt);

// 後で直す指摘の候補。何も待たせないので、判断が必要なものとは分けて示す。
export const keptDecisions = (s: State) => s.decisions.filter((d) => d.status === "kept");

// 採るかどうかを決める材料。確かめた記録が無い提案では、無いことを示す。
function Grounds({ d }: { d: Decision }) {
  const p = d.proposal;
  if (!p || d.findingKey) return null;
  const doubt = p.unconfirmed || (p.standing === "unknown" ? "いまも必要かを決める根拠が足りません。" : "");
  return (
    <>
      <dt>見送りの影響</dt>
      <dd className="pre">{p.skip || d.options.find((o) => o.id === "reject")?.effect || "報告がありません"}</dd>
      <dt>確認済みの範囲</dt>
      <dd className="pre">{p.checked || "ほかの課題や出荷検証と照らした記録はありません。"}</dd>
      {(doubt || !p.standing) && (
        <>
          <dt>未確認</dt>
          <dd className="pre">{doubt || "いまの版でも必要かは、確かめた記録がありません。"}</dd>
        </>
      )}
    </>
  );
}

export function DecisionCard({ d, s, send, busy, consult, compact }: Ctx & { d: Decision; compact?: boolean }) {
  const [note, setNote] = useState("");
  const [adding, add] = useState(false);
  const [lacking, lack] = useState(false); // 補足に条件を書かないと答えられない選択肢を押した
  const request = s.requests.find((r) => r.id === d.requestId);
  const kept = d.status === "kept";
  const risky = d.options.some((o) => o.id === "accept-risk"); // リスクを読んでから選ぶ判断では、続きを枠の中に隠さない
  if (d.status !== "open" && !kept)
    return (
      <div className="box settled" id={`decision-${d.id}`} tabIndex={-1}>
        <div className="spread">
          <strong>{d.question}</strong>
          <Status value={d.status} text={d.status === "answered" ? d.options.find((o) => o.id === d.answer)?.label || d.answer : "取消"} />
        </div>
        <p className="sub">
          {time(d.endedAt)}
          {d.revision ? `・対象の版 ${short(d.revision)}` : ""}
          {d.voidReason ? `・${d.voidReason}` : ""}
          {d.note ? `・補足: ${d.note}` : ""}
        </p>
        <p className="sub pre">理由: {d.why}</p>
      </div>
    );
  return (
    <section id={`decision-${d.id}`} tabIndex={-1} className={kept ? "box stack" : "box waiting-card stack"} aria-label={`${kept ? "後続候補" : "判断依頼"}: ${d.question}`}>
      <div className="row">
        <Status value={d.status} text={kept ? "後で直す候補" : d.kind === "proposal" ? "提案" : "判断が必要"} />
        {!kept && d.kind === "proposal" && d.proposal?.standing !== "needed" && <Status value="unknown" text="必要かは未確認" />}
        {!compact && request && (
          <a className="sub under" href={`#work/${request.id}`}>
            {request.title}
          </a>
        )}
        <span className="sub">{time(d.createdAt)}</span>
      </div>
      <h2>{d.question}</h2>
      <p className={risky ? "pre" : "pre background"}>{d.why}</p>
      {d.proposal && (
        <div className="candidate">
          <p className="pre">{d.proposal.body}</p>
          {d.proposal.acceptance && <p className="sub pre">確かめ方: {d.proposal.acceptance}</p>}
        </div>
      )}
      <dl className="basis">
        <dt>{kept ? "根拠" : d.kind === "proposal" ? "採用の理由" : d.recommend ? "推奨の根拠" : d.kind === "finding" ? "Flywheel の規則" : "これまでの判断"}</dt>
        <dd className="pre">{d.reason}</dd>
        <Grounds d={d} />
        <dt>別の案が向く条件</dt>
        <dd>{d.alternative}</dd>
        <dt>影響</dt>
        <dd>{d.impact}</dd>
        {d.revision && (
          <>
            <dt>対象の版</dt>
            <dd>
              <code>{short(d.revision)}</code>
            </dd>
          </>
        )}
      </dl>
      <div className="choices">
        {d.options.map((o) => (
          <button
            type="button"
            key={o.id}
            disabled={busy}
            className={o.id === d.recommend && !kept ? "primary choice" : "choice"}
            onClick={() => {
              const bare = o.id === "revise" && !note.trim();
              lack(bare);
              if (bare) return add(true);
              return send({ action: "answer", id: d.id, answer: o.id, note });
            }}
          >
            <span>
              {o.label}
              {o.id === d.recommend && !kept && <small>推奨</small>}
            </span>
            <small>
              {d.kind === "question" && o.id !== "reject" && o.id !== "retest" && "開発担当に回答します。"}
              {o.effect}
            </small>
          </button>
        ))}
      </div>
      {lacking && (
        <p className="note" role="alert">
          改める条件を補足に書いてから、もう一度選んでください。
        </p>
      )}
      {adding && (
        <label>
          補足（回答と一緒に担当へ伝わります）
          <textarea rows={3} value={note} onChange={(e) => setNote(e.target.value)} />
        </label>
      )}
      <div className="row">
        {!adding && (
          <button type="button" className="link" onClick={() => add(true)}>
            <Icon name="edit" size={15} />
            補足を付ける
          </button>
        )}
        <button type="button" className="link" onClick={() => consult({ kind: "decision", id: d.id })}>
          <Icon name="chat" size={15} />
          決める前に相談
        </button>
      </div>
    </section>
  );
}

// 自動提案の休止と、保留している候補。必須の判断や頼んだ提案はここに含まない。
function Auto({ s, send, busy }: Ctx) {
  const p = s.proposals;
  if (!p) return null;
  return (
    <section className="box stack" aria-label="自動提案">
      <div className="spread">
        <div>
          <h3>
            自動提案
            <Status value={p.paused ? "paused" : "ok"} text={p.paused ? "休止中" : "有効"} />
          </h3>
          <p className="sub">
            未回答 {p.open} 件 / 上限 {p.limit} 件（上限は設定で変えられます）
          </p>
        </div>
        <button type="button" disabled={busy} onClick={() => send({ action: "proposals", paused: !p.paused })}>
          <Icon name={p.paused ? "play" : "pause"} size={13} />
          {p.paused ? "自動提案を再開" : "自動提案を休止"}
        </button>
      </div>
      <p className="sub">
        {p.paused
          ? "新しい自動提案は出しません。開発、達成の確認、必要な判断、あなたが頼んだ提案、後で直す候補は、これまでどおり進みます。"
          : "SV が自分から挙げる次の課題です。必要な判断、あなたが頼んだ提案、後で直す候補は数に入りません。"}
      </p>
      {p.held.length > 0 && (
        <details>
          <summary>保留した候補 {p.held.length} 件</summary>
          <p className="sub">まだ尋ねていません。空きができたら、いまの版と記録で確かめ直し、まだ必要なものだけを出します。</p>
          <ul className="held-list">
            {p.held.map((h) => (
              <li key={h.requestId + h.title}>
                <strong>{h.title}</strong>
                <small>
                  <a className="under" href={`#work/${h.requestId}`}>
                    {s.requests.find((r) => r.id === h.requestId)?.title || h.requestId}
                  </a>
                  ・{time(h.at)}
                  {h.revision && `・挙げたときの版 ${short(h.revision)}`}
                </small>
                <small>{h.wait}</small>
              </li>
            ))}
          </ul>
        </details>
      )}
    </section>
  );
}

const notices: Record<Notice, string> = {
  on: "新しい判断待ちを、このブラウザの通知で知らせます。同じ判断は 1 度だけ知らせます。",
  off: "通知は止めています。",
  ask: "許可すると、新しい判断待ちをブラウザの通知で知らせ、開くとその判断を示します。",
  denied: "ブラウザがこの画面の通知を許可していません。受け取るには、ブラウザのサイトの設定で通知を許可してください。",
  unsupported: "このブラウザでは通知を使えません。判断待ちはこの画面で確かめられます。",
};

function Notify() {
  const [now, set] = useState(notice);
  useEffect(() => {
    const read = () => set(notice()); // ブラウザの設定や別のタブで変わる
    addEventListener("focus", read);
    addEventListener("storage", read);
    return () => {
      removeEventListener("focus", read);
      removeEventListener("storage", read);
    };
  }, []);
  return (
    <section className="box spread" aria-label="通知">
      <div>
        <h3>判断待ちの通知</h3>
        <p className="sub">{notices[now]}通知だけで仕事が承認されることはありません。</p>
      </div>
      {(now === "ask" || now === "off") && (
        <button type="button" onClick={async () => set(await turnOn())}>
          <Icon name="bell" size={15} />
          通知を受け取る
        </button>
      )}
      {now === "on" && (
        <button type="button" onClick={() => set(turnOff())}>
          通知を止める
        </button>
      )}
    </section>
  );
}

// Inbox は判断の一覧。at があれば、その判断のカードまで進める。答えた後なら、結果のカードになる。
export function Inbox({ at, ...p }: Ctx & { at?: string }) {
  const here = !!at && p.s.decisions.some((d) => d.id === at);
  useEffect(() => {
    const card = here && document.getElementById(`decision-${at}`);
    if (!card) return;
    card.focus({ preventScroll: true });
    card.scrollIntoView();
  }, [at, here]);
  const open = openDecisions(p.s);
  const kept = keptDecisions(p.s);
  const past = p.s.decisions.filter((d) => d.status !== "open" && d.status !== "kept").reverse();
  return (
    <>
      {at && !here && <p className="note">指定された判断は見つかりません。</p>}
      {open.length ? open.map((d) => <DecisionCard key={d.id} d={d} {...p} />) : <p className="box empty">いま回答が必要な判断はありません。</p>}
      <Auto {...p} />
      <Notify />
      {kept.length > 0 && (
        <>
          <h2>後で直す候補</h2>
          <p className="sub">レビューか追加検証で分かり、今回は直さなかった指摘です。急いで答える必要はなく、採るまで始まりません。</p>
        </>
      )}
      {kept.map((d) => (
        <DecisionCard key={d.id} d={d} {...p} />
      ))}
      {past.length > 0 && <h2>これまでの判断</h2>}
      {past.map((d) => (
        <DecisionCard key={d.id} d={d} {...p} />
      ))}
    </>
  );
}
