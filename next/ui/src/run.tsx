import { createContext, useContext, useEffect, useState } from "react";
import { label, measured, money, span, time } from "./format.ts";
import { type Run, type RunDetail, call } from "./model.ts";
import { Rev, Status } from "./parts.tsx";

// Link は、画面がいまつないでいる先の鍵。
export const Link = createContext("");

function Diff({ text }: { text: string }) {
  if (!text) return <p className="sub">開始版からの変更はありません。</p>;
  return (
    <pre className="diff">
      {text.split("\n").map((l, n) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: 固定した差分の行
        <div key={n} className={/^\+(?!\+\+)/.test(l) ? "plus" : /^-(?!--)/.test(l) ? "minus" : ""}>
          {l || " "}
        </div>
      ))}
    </pre>
  );
}

// RunView は、開いたときに詳しい記録を読む。
export function RunView({ run, title }: { run: Run; title: string }) {
  const link = useContext(Link);
  const [open, setOpen] = useState(false);
  const [d, set] = useState<RunDetail>();
  const [fail, setFail] = useState("");
  const version = `${run.status} ${run.stage} ${run.active.join()} ${run.evidence.length} ${run.revision}`;
  // biome-ignore lint/correctness/useExhaustiveDependencies: 進んだときだけ読み直す
  useEffect(() => {
    if (!open) return;
    let on = true;
    call<RunDetail>(link, `/api/run?id=${encodeURIComponent(run.id)}`)
      .then((r) => on && r.value && set(r.value))
      .catch((e) => on && setFail(e.message));
    return () => {
      on = false;
    };
  }, [open, version]);
  const tokens = measured(run.usage, "tokens");
  const cost = measured(run.usage, "cost");
  const release = run.kind === "release";
  return (
    <details onToggle={(e) => setOpen(e.currentTarget.open)}>
      <summary>{title}</summary>
      {fail && <p className="note">{fail}</p>}
      {open && !d && !fail && <p className="sub">読み込んでいます…</p>}
      {d && (
        <div className="stack">
          <dl className="receipt">
            <div>
              <dt>開始版 → {release ? "候補の版" : "提出版"}</dt>
              <dd>
                <Rev v={run.base} /> → <Rev v={run.revision} />
              </dd>
            </div>
            {!release && (
              <>
                <div>
                  <dt>開発方法の版</dt>
                  <dd>
                    {d.method?.title}
                    <br />
                    <code>{run.methodVersion}</code>
                  </dd>
                </div>
                <div>
                  <dt>使用トークン</dt>
                  <dd>
                    {tokens.text}
                    <small> {tokens.note}</small>
                  </dd>
                </div>
                <div>
                  <dt>従量費用</dt>
                  <dd>
                    {cost.text}
                    <small> {cost.note}</small>
                  </dd>
                </div>
                <div>
                  <dt>差し戻し</dt>
                  <dd>{run.rework} 回</dd>
                </div>
              </>
            )}
            {(run.refs || []).map((r) => (
              <div key={r.name}>
                <dt>参照 {r.name}</dt>
                <dd>
                  <Rev v={r.version} />
                </dd>
              </div>
            ))}
          </dl>
          {[...d.evidence].reverse().map((e) => (
            <details key={e.id}>
              <summary>
                {label(e.kind)}
                <Status value={e.kind === "before" && e.verdict === "fail" ? "met" : e.verdict} text={e.kind === "before" && e.verdict === "fail" ? "変更前の失敗を確認" : undefined} />
                <span className="sub">
                  版 <Rev v={e.revision} />
                  {e.model ? `・${e.model}` : ""}
                  {e.revision !== run.revision && e.kind !== "before" ? "・以前の提出版" : ""}
                </span>
              </summary>
              <p className="pre">{e.summary}</p>
              {e.unconfined && <p className="note">この検査は、書き込み先と通信を OS で制限せずに動かしました。</p>}
              {e.findings?.map((f) => (
                <div className="candidate" key={f.title}>
                  <strong>
                    {f.severity === "critical" ? "重要: " : "軽微: "}
                    {f.title}
                  </strong>
                  <span>{f.detail}</span>
                  <code>{f.where}</code>
                </div>
              ))}
              {e.detail && <pre>{e.detail}</pre>}
            </details>
          ))}
          {!release && (
            <details>
              <summary>開始版からの差分</summary>
              <Diff text={d.diff} />
              {d.fetch && (
                <>
                  <p className="sub">手元のリポジトリで見るには、次を自分で実行します（作業中の枝は変わりません）。</p>
                  <pre>{d.fetch}</pre>
                </>
              )}
            </details>
          )}
          {d.tests.length > 0 && (
            <details>
              <summary>固定した受入テスト</summary>
              <ul>
                {(run.suite?.cases || []).map((c) => (
                  <li key={c}>{c}</li>
                ))}
              </ul>
              {d.tests.map((t) => (
                <div key={t.name}>
                  <code>{t.name}</code>
                  <pre>{t.body}</pre>
                </div>
              ))}
            </details>
          )}
          <details>
            <summary>処理の記録 {d.attempts.length} 件</summary>
            {d.attempts.map((a) => (
              <div className="attempt row" key={a.id}>
                <div className="fill">
                  <strong>{label(a.role)}</strong>
                  <p className="sub">
                    {time(a.startedAt)}
                    {a.endedAt ? `・${span(a.endedAt - a.startedAt)}` : ""}
                    {a.harness ? `・${a.harness === "demo" ? "試験用の代役" : a.harness} ${a.modelActual || a.model}` : "・Flywheel が実行"}
                    {a.resumed ? "・会話の続き" : ""}
                    {a.harness && a.endedAt ? `・${a.usage ? `${(a.usage.input + a.usage.output + a.usage.cacheRead + a.usage.cacheWrite).toLocaleString()} トークン` : "トークン未計測"}・費用 ${money(a.costUsd)}` : ""}
                  </p>
                  {a.error && <p className="sub pre">{a.error}</p>}
                </div>
                <Status value={a.status === "cancelled" ? "paused" : a.status} text={a.unsure ? "照合中" : a.status === "cancelled" ? "中断" : undefined} />
              </div>
            ))}
          </details>
        </div>
      )}
    </details>
  );
}
