import { Icon, Ridge } from "./art.tsx";
import { DecisionCard, openDecisions } from "./decisions.tsx";
import { count, measured, time } from "./format.ts";
import type { Ctx, State } from "./model.ts";
import { Feed } from "./parts.tsx";
import { WorkList } from "./work.tsx";

export function Measure({ name, m }: { name: string; m: { text: string; note: string } }) {
  return (
    <>
      <dt>{name}</dt>
      <dd>
        {m.text}
        <small>{m.note}</small>
      </dd>
    </>
  );
}

function Remaining({ s }: { s: State }) {
  const h = s.home;
  const most = Math.max(1, ...h.remaining.map((x) => x.points * (x.todo + x.running)));
  return (
    <section className="box" aria-label="残りの仕事">
      <div className="spread">
        <h3>
          <Icon name="layers" />
          残りの仕事
        </h3>
        <strong className="big">{count(h.left)} pt</strong>
      </div>
      <div className="sizes">
        {h.remaining.map((x) => {
          const w = (n: number) => `${((x.points * n) / most) * 100}%`;
          return (
            <div key={x.size}>
              <b>{x.size}</b>
              <span className="sub">{x.points} pt</span>
              <div className="bar" aria-hidden="true">
                <i className="run" style={{ width: w(x.running) }} />
                <i style={{ width: w(x.todo) }} />
              </div>
              <span>{x.todo + x.running} 件</span>
            </div>
          );
        })}
      </div>
      <p className="sub legend">
        <span>
          <i className="key run" />
          実行中 {h.running}
        </span>
        <span>
          <i className="key" />
          未着手 {h.todo}
        </span>
        <span>完了 {h.done}</span>
      </p>
      {(h.added > 0 || h.provisional > 0) && (
        <p className="sub">
          {h.added > 0 && `前回の確認から ${h.added} pt 増えました。`}
          {h.provisional > 0 && `${h.provisional} 件の規模は仮の見積もりです。`}
        </p>
      )}
    </section>
  );
}

export function HomePage(p: Ctx) {
  const { s, send, busy, consult } = p;
  const h = s.home;
  const open = openDecisions(s);
  const slots = Object.fromEntries(s.slots.map((x) => [x.name, x]));
  const fresh = s.events.some((e) => e.seq > s.settings.seen);
  return (
    <div className="grid home">
      <div className="stack">
        <section className="box hero" aria-label="成果">
          <Ridge />
          <div>
            <div className="kicker">{h.first ? "これまでの成果" : `前回の確認（${time(s.settings.seenAt)}）からの成果`}</div>
            <div className="score">
              +{count(h.gained)} <span>pt</span>
              <small>累計 {count(h.total)} pt</small>
            </div>
            <p>{h.headline}</p>
            {h.outlook && <p className="outlook">{h.outlook}</p>}
            {s.requests.length > 0 && (
              <div className="row">
                <button type="button" className="link" disabled={busy || !fresh} title="仕事の承認や公開は行いません" onClick={() => send({ action: "seen", seq: s.seq })}>
                  <Icon name="ok" size={15} />
                  {fresh ? "ここまで確認" : "すべて確認済み"}
                </button>
                <button type="button" className="link" onClick={() => consult({ kind: "", id: "" })}>
                  <Icon name="chat" size={15} />
                  進捗を聞く
                </button>
              </div>
            )}
          </div>
        </section>
        {open.length > 0 && (
          <div className="spread">
            <h2>あなたの判断</h2>
            {open.length > 2 && (
              <a className="link" href="#inbox">
                {open.length} 件すべて見る <Icon name="arrow" size={15} />
              </a>
            )}
          </div>
        )}
        {open.slice(0, 2).map((d) => (
          <DecisionCard key={d.id} d={d} {...p} />
        ))}
        <div className="spread later">
          <h2>最近の仕事</h2>
          <a className="link" href="#work">
            すべて見る <Icon name="arrow" size={15} />
          </a>
        </div>
        <div className="later">
          <WorkList s={s} limit={5} />
        </div>
        <details className="box later">
          <summary>活動の記録</summary>
          <Feed s={s} items={s.events} />
        </details>
      </div>
      <aside className="stack">
        <a href="#inbox" className="box spread inbox">
          <h3>
            <Icon name="bell" />
            あなたの判断待ち
          </h3>
          <strong>
            {open.length} 件 <Icon name="next" size={15} />
          </strong>
        </a>
        <Remaining s={s} />
        <section className="box">
          <h3>
            <Icon name="pulse" />
            リソース
          </h3>
          <dl>
            <dt>稼働中の AI</dt>
            <dd>
              {slots.ai?.holders?.length || 0} / {slots.ai?.limit ?? "—"}
              <small>ワークスペースの間で共有する枠</small>
            </dd>
            <Measure name="消費トークン" m={measured(h.usage, "tokens")} />
            <Measure name="従量費用" m={measured(h.usage, "cost")} />
            <dt>契約枠の利用率</dt>
            <dd>
              取得できません
              <small>CLI から読み取れない値です</small>
            </dd>
          </dl>
          <p className="sub">{h.first ? "これまでに" : "前回の確認から"}終わった処理の集計</p>
          {s.limits.map((l) => (
            <p className="note" key={l.harness}>
              {l.harness} は利用制限中です。{time(Date.parse(l.until))} 頃に試し直します。
            </p>
          ))}
        </section>
      </aside>
    </div>
  );
}
