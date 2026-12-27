import { useEffect, useState } from "react";
import { Icon } from "./art.tsx";
import { short, time } from "./format.ts";
import type { Ctx, Decision, State } from "./model.ts";
import { Status } from "./parts.tsx";

// 答えるまで仕事が進まない判断を先に、始めなくてもよい提案を後に置く。
export const openDecisions = (s: State) =>
  s.decisions.filter((d) => d.status === "open").sort((a, b) => Number(a.kind === "proposal") - Number(b.kind === "proposal") || a.createdAt - b.createdAt);

// 後で直す指摘の候補。何も待たせないので、判断が必要なものとは分けて示す。
export const keptDecisions = (s: State) => s.decisions.filter((d) => d.status === "kept");

export function DecisionCard({ d, s, send, busy, consult, compact }: Ctx & { d: Decision; compact?: boolean }) {
  const [note, setNote] = useState("");
  const [adding, add] = useState(false);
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
        <dt>{kept ? "根拠" : d.recommend ? "推奨の根拠" : d.kind === "finding" ? "Flywheel の規則" : "これまでの判断"}</dt>
        <dd className="pre">{d.reason}</dd>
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
            onClick={() => send({ action: "answer", id: d.id, answer: o.id, note })}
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

// Inbox は判断の一覧。at があれば、その判断のカードまで進める。答えた後なら、結果のカードになる。
export function Inbox({ at, ...p }: Ctx & { at?: string }) {
  useEffect(() => {
    const card = at && document.getElementById(`decision-${at}`);
    if (!card) return;
    card.focus({ preventScroll: true });
    card.scrollIntoView();
  }, [at]);
  const open = openDecisions(p.s);
  const kept = keptDecisions(p.s);
  const past = p.s.decisions.filter((d) => d.status !== "open" && d.status !== "kept").reverse();
  return (
    <>
      {open.length ? open.map((d) => <DecisionCard key={d.id} d={d} {...p} />) : <p className="box empty">いま回答が必要な判断はありません。</p>}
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
