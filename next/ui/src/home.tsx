import { Icon, Ridge } from "./art.tsx";
import { BoardView } from "./board-view.tsx";
import { limitNote } from "./board.ts";
import { DecisionCard, openDecisions } from "./decisions.tsx";
import { count, measured, time, used, windowName } from "./format.ts";
import type { Ctx, Quota, State } from "./model.ts";
import { Feed, Status } from "./parts.tsx";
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

const harnessNames: Record<string, string> = { claude: "Claude Code", codex: "Codex", demo: "試験用の代役" };

// 契約枠は、ハーネスが知らせた値だけを計測時点とともに示す。トークンの消費からは推定しない。
export function Quotas({ s }: { s: State }) {
  return (
    <div className="quotas" role="group" aria-label="契約枠の利用率">
      <h4>契約枠の利用率</h4>
      {s.unknown?.includes("quotas") && <p className="note">契約枠の記録を読めません。</p>}
      {(s.quotas || []).map((q) => (
        <div key={q.harness}>
          <div className="spread">
            <strong>{harnessNames[q.harness] || q.harness}</strong>
            {!q.windows.length && <Status value="unknown" text="未取得" />}
          </div>
          {!!q.windows.length && (
            <dl>
              {q.windows.map((w) => (
                <Measure key={w.name} name={windowName(w.name, w.minutes)} m={reading(w)} />
              ))}
            </dl>
          )}
          <details>
            <summary>取得元</summary>
            <p className="sub">{q.how}</p>
          </details>
        </div>
      ))}
    </div>
  );
}

const reading = (w: Quota["windows"][number]) => ({
  text: w.stale ? `前回の値 ${used(w.used)}` : used(w.used),
  note: `${w.stale ? `古い値: ${w.stale}。` : "取得済み。"}計測 ${time(Date.parse(w.at))}・リセット ${w.resetsAt ? time(Date.parse(w.resetsAt)) : "時刻は未取得"}`,
});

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

export function HomePage({ compose, ...p }: Ctx & { compose: () => void }) {
  const { s, send, busy, consult } = p;
  const h = s.home;
  const open = openDecisions(s);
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
        <BoardView s={s} consult={consult} compose={compose} />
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
            <Icon name="stats" />
            使用量
          </h3>
          <dl>
            <Measure name="消費トークン" m={measured(h.usage, "tokens")} />
            <Measure name="従量費用" m={measured(h.usage, "cost")} />
          </dl>
          <p className="sub">{h.first ? "これまでに" : "前回の確認から"}終わった処理の集計</p>
          <Quotas s={s} />
          {s.limits.map((l) => (
            <p className="note" key={l.harness}>
              {l.harness} は利用制限中です。{limitNote(l)}
            </p>
          ))}
        </section>
      </aside>
    </div>
  );
}
