import { useState } from "react";
import { Icon } from "./art.tsx";
import { BenchSection } from "./bench.tsx";
import { count, measured, rate, span } from "./format.ts";
import type { Agent, Ctx, Method, MethodStats, Setup } from "./model.ts";
import { Dialog } from "./parts.tsx";

function Stat({ name, value, note }: { name: string; value: string; note?: string }) {
  return (
    <div>
      <span className="sub">{name}</span>
      <strong>{value}</strong>
      {note && <small>{note}</small>}
    </div>
  );
}

function Stats({ m }: { m: MethodStats }) {
  const tokens = measured(m.usage, "tokens");
  const cost = measured(m.usage, "cost");
  return (
    <section className="box" aria-label={`${m.title} の実績`}>
      <div className="spread">
        <h3>{m.title || m.method}</h3>
        <code>{m.version}</code>
      </div>
      <p className="sub">
        開発 {m.develop}・レビュー {m.review}
        {m.mock ? "・試験用の代役による実績（実際の AI の参考になりません）" : ""}
      </p>
      <div className="metrics">
        <Stat name="完了 / 着手" value={`${m.done} / ${m.runs} 件`} note={`${count(m.points)} pt${m.accepted ? `・残存リスクを受け入れた完了 ${m.accepted} 件` : ""}`} />
        <Stat name="差し戻しなし" value={rate(m.firstPass, m.done)} note={`完了 ${m.done} 件のうち ${m.firstPass} 件`} />
        <Stat name="着手後の回答なし" value={rate(m.handsOff, m.done)} note={`完了 ${m.done} 件のうち ${m.handsOff} 件`} />
        <Stat name="所要時間の中央値" value={m.done ? span(m.lead) : "—"} note="着手から完了まで" />
        <Stat name="差し戻し" value={`${m.rework} 回`} />
        <Stat name="着手後の人の回答" value={`${m.answers} 件`} note={m.waited === null ? "待ち時間なし" : `待ち時間の合計 ${span(m.waited)}`} />
        <Stat name="処理の失敗" value={`${m.failures} 件`} />
        <Stat name="消費トークン" value={tokens.text} note={tokens.note} />
        <Stat name="従量費用" value={cost.text} note={cost.note} />
      </div>
      {m.done < 5 && <p className="sub">完了がまだ {m.done} 件です。ほかの方法との差を判断するには少ない件数です。</p>}
    </section>
  );
}

const roles = [
  ["develop", "開発"],
  ["accept", "受入テスト作成"],
  ["review", "レビュー"],
  ["advise", "整理・相談"],
] as const;

export function MethodForm({ m, setup, send, busy, close }: { m: Method; setup: Setup; close: () => void } & Pick<Ctx, "send" | "busy">) {
  const [v, set] = useState({ develop: m.develop, accept: m.accept, review: m.review, advise: m.advise });
  const [verify, setVerify] = useState(m.verify || "");
  const edit = (k: keyof typeof v, a: Partial<Agent>) => set({ ...v, [k]: { ...v[k], ...a } });
  return (
    <Dialog title={`${m.title} の担当を変更`} close={close}>
      <form className="stack" onSubmit={async (e) => { e.preventDefault(); if (await send({ action: "method", id: m.name, ...v, verify })) close(); }}>
        {roles.map(([k, n]) => (
          <fieldset key={k}>
            <legend>{n}</legend>
            <div className="pair">
              <label>
                ハーネス
                <select value={v[k].harness} onChange={(e) => edit(k, { harness: e.target.value })}>
                  {setup.harnesses.map((h) => (
                    <option key={h.name}>{h.name}</option>
                  ))}
                </select>
              </label>
              <label>
                モデル
                <input required value={v[k].model} onChange={(e) => edit(k, { model: e.target.value })} />
              </label>
            </div>
          </fieldset>
        ))}
        <label className="check">
          <input type="checkbox" checked={verify === "sv"} onChange={(e) => setVerify(e.target.checked ? "sv" : "")} />
          性質テストやモデル検査を加えるかを、課題ごとに SV が選ぶ
        </label>
        <p className="sub">受入の確認と独立レビューは、どちらでも必ず行います。選択のための AI の使用量が課題ごとに加わります。</p>
        <p className="sub">保存すると新しい版になります。進行中の実行は、始めたときの版のまま続きます。レビューには開発と違うモデルが必要です。</p>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            新しい版として保存
          </button>
        </div>
      </form>
    </Dialog>
  );
}

export function ImprovePage({ s, send, busy, consult, setup }: Ctx & { setup: Setup | null }) {
  const [edit, setEdit] = useState<Method | null>(null);
  const learned = s.activities.filter((r) => r.kind === "retrospect" && r.status === "done").reverse();
  const full = s.candidates.filter((c) => c.status !== "checking");
  return (
    <>
      <div className="spread">
        <div>
          <h2>実際の仕事の実績</h2>
          <p className="sub">開発方法の版ごとの実績です。依頼の難しさが違うと、数字だけでは比べられません。</p>
        </div>
        <button type="button" onClick={() => consult({ kind: "improve", id: "" })}>
          <Icon name="chat" size={16} />
          改善を相談
        </button>
      </div>
      <div className="grid">
        <div className="stack">
          {s.improve.length ? (
            s.improve.map((m) => <Stats key={m.version} m={m} />)
          ) : (
            <div className="box empty">
              <Icon name="stats" size={28} />
              <h3>まだ実績はありません</h3>
              <p>最初の課題に着手すると、時間・使用量・差し戻しがここに集まります。</p>
            </div>
          )}
          <BenchSection s={s} send={send} busy={busy} setup={setup} />
          <h2>振り返り</h2>
          {!learned.length && <p className="box sub">完了した仕事の画面から、判断と結果をまとめた振り返りを作れます。</p>}
          {learned.map((r) => (
            <section className="box stack" key={r.id}>
              <a className="under" href={`#work/${r.requestId}`}>
                <strong>{s.requests.find((x) => x.id === r.requestId)?.title}</strong>
              </a>
              <p className="pre">{r.summary}</p>
            </section>
          ))}
        </div>
        <aside className="stack">
          <section className="box">
            <h3>
              <Icon name="layers" />
              開発方法
            </h3>
            {setup?.methods.map((m) => (
              <details key={m.name}>
                <summary>
                  {m.title}
                  {m.name === s.settings.method && <span className="status done">既定</span>}
                </summary>
                <div className="stack">
                  <p className="sub">{m.purpose}</p>
                  <dl>
                    {roles.map(([k, n]) => (
                      <div className="pairrow" key={k}>
                        <dt>{n}</dt>
                        <dd>
                          {m[k].model}
                          <small>
                            {m[k].harness}
                            {m[k].effort ? `・${m[k].effort}` : ""}
                          </small>
                        </dd>
                      </div>
                    ))}
                  </dl>
                  <p className="sub">追加の検証: {m.verify === "sv" ? "課題ごとに SV が選ぶ" : "使わない"}</p>
                  <code>{m.version}</code>
                  <button type="button" className="link" onClick={() => setEdit(m)}>
                    <Icon name="edit" size={15} />
                    担当を変更
                  </button>
                  {Object.entries(m.prompts).map(([k, v]) => (
                    <details key={k}>
                      <summary>指示文: {roles.find(([x]) => x === k)?.[1] || k}</summary>
                      <pre>{v}</pre>
                    </details>
                  ))}
                </div>
              </details>
            ))}
          </section>
          <section className="box">
            <h3>
              <Icon name="flag" />
              出荷候補の検査
            </h3>
            <dl>
              <dt>検査した候補</dt>
              <dd>{full.length} 件</dd>
              <dt>合格</dt>
              <dd>{full.filter((c) => c.status === "passed").length} 件</dd>
            </dl>
          </section>
        </aside>
      </div>
      {edit && setup && <MethodForm m={edit} setup={setup} send={send} busy={busy} close={() => setEdit(null)} />}
    </>
  );
}
