import type { ReactNode } from "react";
import { Icon } from "./art.tsx";
import { type Board, board, type Item, needsYou, primary, type SlotView } from "./board.ts";
import { slotName, slotUnit } from "./format.ts";
import type { State, Target } from "./model.ts";
import { Status } from "./parts.tsx";

const SHOWN = 3; // 一目で読めるよう、それぞれ先頭だけを開いておく

function Slot({ x }: { x: SlotView }) {
  return (
    <div>
      <dt>{slotName(x.name)}</dt>
      <dd>
        <strong>
          {x.used} / {x.limit}
        </strong>
        <span>{x.used > x.limit ? "上限を超えて使用中" : x.free ? `空き ${x.free}` : "空きなし"}</span>
        {x.other > 0 && <small>{`うち別のワークスペース ${x.other}`}</small>}
        {x.unsure > 0 && <small>{`うち使用元を確認できない ${x.unsure}`}</small>}
      </dd>
    </div>
  );
}

// 1 件の待ち方。先に示す理由を文章で、残りは「ほかの理由」に短く添える。
function Held({ i }: { i: Item }) {
  const [why, ...more] = i.reasons;
  if (!why) return null;
  const names = i.affects.map((x) => `「${x.title}」`);
  return (
    <li className="move">
      <Status value={why.kind === "decision" ? "open" : why.kind === "setup" || why.kind === "broken" ? "unknown" : why.kind === "paused" ? "paused" : "waiting"} text={why.label} />
      <div>
        <a className="under" href={i.href}>
          {i.title}
        </a>
        <p>{why.text}</p>
        {i.beyond.length > 0 && why.kind === "depends" && <p className="sub">{`${i.beyond.map((x) => `「${x}」`).join("")}が完了しても、まだ始まりません。`}</p>}
        {more.length > 0 && <p className="sub">ほかの理由: {more.map((x) => `${x.label}（${x.text.replace(/。$/, "")}）`).join("、")}</p>}
        {names.length > 0 && needsYou(why.kind) && <p className="sub">{`影響を受ける仕事: ${names.join("")}`}</p>}
        {why.decision && (
          <>
            <p className="sub">回答しても、すべてがすぐに始まるとは限りません（先行課題・空き枠・利用制限も確かめます）。</p>
            <a className="link" href={`#inbox/${why.decision.id}`}>
              判断カードを開く <Icon name="arrow" size={15} />
            </a>
          </>
        )}
        {i.chain.length > 1 && (
          <details>
            <summary>依存のつながり</summary>
            <ol>
              {[...i.chain].reverse().map((x) => (
                <li key={x.title + x.href}>
                  <a className="under" href={x.href}>
                    {x.title}
                  </a>
                  <span className="sub">{x.text}</span>
                </li>
              ))}
              <li>
                <span>{i.title}</span>
                <span className="sub">この仕事</span>
              </li>
            </ol>
          </details>
        )}
      </div>
    </li>
  );
}

function Moving({ i }: { i: Item }) {
  const used = new Map<string, number>();
  for (const p of i.procs) if (p.slot) used.set(p.slot, (used.get(p.slot) || 0) + 1);
  const why = primary(i);
  return (
    <li className="move">
      <Status value="running" text="進行中" />
      <div>
        <a className="under" href={i.href}>
          {i.title}
        </a>
        <p>
          {i.procs.map((p) => p.text).join("・")}
          {used.size > 0 && <span className="sub">（{[...used].map(([k, n]) => `${slotUnit(k)} ${n}`).join("、")}）</span>}
        </p>
        {why && <p className="sub">{`並行する処理は待機中: ${why.label}（${why.text.replace(/。$/, "")}）`}</p>}
      </div>
    </li>
  );
}

function Rows({ title, items, row }: { title: string; items: Item[]; row: (i: Item) => ReactNode }) {
  if (!items.length) return null;
  return (
    <>
      <ul className="moves" aria-label={title}>
        {items.slice(0, SHOWN).map(row)}
      </ul>
      {items.length > SHOWN && (
        <details>
          <summary>ほか {items.length - SHOWN} 件</summary>
          <ul className="moves" aria-label={`${title}の続き`}>
            {items.slice(SHOWN).map(row)}
          </ul>
        </details>
      )}
    </>
  );
}

// 最初に答えるのは、いま利用者の対応が要るか。
function verdict(s: State, b: Board, asks: number): { value: string; name: string; text: string } {
  if (b.acting.length + asks) return { value: "open", name: "対応が必要", text: "あなたの対応を待っている仕事があります。" };
  if (s.settings.paused) return { value: "paused", name: "停止中", text: "自律実行を停止しています。再開するまで、新しい処理は始まりません。" };
  if (!b.items.length) return { value: "todo", name: "仕事なし", text: "進行中・待機中の仕事はありません。" };
  if (b.held.some((i) => primary(i)?.kind === "paused")) return { value: "paused", name: "停止中あり", text: "回答が必要な判断はありません。停止中の仕事は、再開するまで進みません。" };
  if (b.held.some((i) => primary(i)?.label === "確認中")) return { value: "waiting", name: "確認中", text: "回答が必要な判断はありません。待機理由を確認できない仕事があります。" };
  return { value: "done", name: "操作不要", text: "現時点で、あなたの操作は不要です。" };
}

export function BoardView({ s, consult, compose }: { s: State; consult: (t: Target) => void; compose: () => void }) {
  const b = board(s);
  const asks = s.conversations.filter((c) => c.ask);
  const queued = s.conversations.filter((c) => c.wait && !c.ask).length;
  const v = verdict(s, b, asks.length);
  const free = b.slots?.find((x) => x.name === "ai")?.free || 0;
  const elsewhere = b.held.filter((i) => !i.reasons.some((x) => x.kind === "slot" || x.kind === "none")).length; // 枠が空いても、それだけでは進まない
  return (
    <section className="box board" aria-label="いまの動き">
      <div className="spread">
        <h2>いまの動き</h2>
        <Status value={v.value} text={v.name} />
      </div>
      <p>{v.text}</p>
      {b.counts.length > 0 && <p className="tally">{b.counts.join("・")}</p>}
      {b.slots ? (
        <dl className="slots" aria-label="実行枠">
          {b.slots.map((x) => (
            <Slot key={x.name} x={x} />
          ))}
        </dl>
      ) : (
        <p className="note">実行枠の使用状況を読めません。空いているか、次の処理を始められるかは分かりません。</p>
      )}
      {s.unknown?.includes("limits") && <p className="note">利用制限の有無を確認できません。</p>}
      {free > 0 && elsewhere > 0 && !s.settings.paused && <p className="sub">{`AI枠は ${free} つ空いていますが、待機中の ${elsewhere} 件は枠の空き以外の理由で待っています。`}</p>}
      {asks.map((c) => (
        <div className="move" key={c.id}>
          <Status value="open" text="要回答" />
          <div>
            <p>相談の途中で、あなたへの質問があります。</p>
            <button type="button" className="link" onClick={() => consult({ kind: c.kind, id: c.targetId })}>
              相談を開く <Icon name="arrow" size={15} />
            </button>
          </div>
        </div>
      ))}
      <Rows title="あなたの対応が必要" items={b.acting} row={(i) => <Held key={i.key} i={i} />} />
      <Rows title="進行中" items={b.running} row={(i) => <Moving key={i.key} i={i} />} />
      <Rows title="待機中" items={b.held} row={(i) => <Held key={i.key} i={i} />} />
      {queued > 0 && <p className="sub">{`応答を始める前に待っている相談が ${queued} 件あります。理由は相談の画面で確かめられます。`}</p>}
      {b.proposals > 0 && (
        <p className="sub">
          急がない提案が {b.proposals} 件あります。答えなくても、ほかの仕事は止まりません。
          <a className="under" href="#inbox">
            提案を見る
          </a>
        </p>
      )}
      {(b.unentrusted > 0 || b.idle > 0) && (
        <p className="sub">
          {b.unentrusted > 0 && `記録だけで、まだ任せていない要求が ${b.unentrusted} 件あります。`}
          {b.idle > 0 && `達成を確認していない要求が ${b.idle} 件ありますが、始められる課題はありません。`}
          <a className="under" href="#work">
            仕事を見る
          </a>
        </p>
      )}
      {free > 0 && !b.acting.length && !s.settings.paused && !s.limits.length && (
        <p className="sub">
          AI枠に空きがあります。
          <button type="button" className="link" onClick={compose}>
            <Icon name="plus" size={15} />
            別の仕事を依頼
          </button>
        </p>
      )}
      <p className="sub about">枠は、この PC で共有する同時処理の上限です。AI の内部のエージェント数や、契約枠の利用率とは別です。</p>
    </section>
  );
}
