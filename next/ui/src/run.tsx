import { createContext, useContext, useEffect, useState } from "react";
import { label, measured, money, span, time, verdict } from "./format.ts";
import { type Finding, type Probe, type Run, type RunDetail, type Trial, call } from "./model.ts";
import { Rev, Status } from "./parts.tsx";

// Link は、画面がいまつないでいる先の鍵。
export const Link = createContext("");

export function Diff({ text }: { text: string }) {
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

// Report は、レビューが報告した事実。直す時期は、この下の「指摘への判断」にある。
export function Report({ f }: { f: Finding }) {
  const rows = [
    ["発生条件", f.condition],
    ["利用者への影響", f.impact],
    ["再現性と根拠", f.basis],
    ["受入条件との関係", f.acceptance],
    ["起きると確かめた害", f.touches?.filter((t) => !f.supposed?.includes(t)).map(label).join("、")],
    ["想定した害（通常想定する条件で性質が破れた場合。この版で起きるとは、まだ確かめていない）", f.supposed?.map(label).join("、")],
    [`この版での確認（${f.state === "remains" ? "残っている" : "確かめられない"}）`, f.now],
  ];
  return (
    <div className="candidate">
      <strong>
        {f.severity ? (f.severity === "critical" ? "重要: " : "軽微: ") : ""}
        {f.title}
      </strong>
      {f.detail && <span>{f.detail}</span>}
      {rows.map(([k, v]) => v && <span className="pre" key={k}>{`${k}: ${v}`}</span>)}
      <code>{f.where}</code>
    </div>
  );
}

// ProbeView は、追加検証の内容。通常想定する条件と、耐性試験の仮定を分けて示す。
export function ProbeView({ p }: { p: Probe }) {
  const rows = [
    ["選んだ理由", p.why],
    ["通常想定する条件", p.normal],
    ["耐性試験の仮定（起きると確かめたものではない）", p.assumed || "なし"],
    ["合格しても未確認の範囲", p.uncovered],
    ["性質が破れたときの影響", p.impact],
    ["時間の上限", p.minutes ? `${p.minutes} 分` : ""],
  ];
  return (
    <div className="candidate">
      <strong>
        {label(p.kind)}: {p.aim}
      </strong>
      {rows.map(([k, v]) => v && <span className="pre" key={k}>{`${k}: ${v}`}</span>)}
      {!!p.command?.length && <code>{p.command.join(" ")}</code>}
    </div>
  );
}

// trialRun は、ベンチマークの試行を RunView で開くための形。一覧に無いことは、開いたときに読む。
export const trialRun = (t: Trial): Run => ({
  id: t.id, kind: "trial", requestId: "", issueId: "", status: t.outcome, stage: t.stage, method: "", methodVersion: t.version, methodReason: "", base: "", revision: "", refs: null, suite: null, submissions: null,
  rework: t.rework, summary: "", choices: null, unconfirmed: null, wait: t.wait, reason: t.reason, startedAt: t.startedAt, endedAt: t.endedAt, usage: t.usage, active: t.active, evidence: [], mock: false,
});

// RunView は、開いたときに詳しい記録を読む。
export function RunView({ run: listed, title }: { run: Run; title: string }) {
  const link = useContext(Link);
  const [open, setOpen] = useState(false);
  const [d, set] = useState<RunDetail>();
  const [fail, setFail] = useState("");
  const run = listed.kind === "trial" && d ? d.run : listed;
  const version = `${listed.status} ${listed.stage} ${listed.active.join()} ${listed.evidence.length} ${listed.revision} ${listed.usage.calls}`;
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
                <Status value={e.kind === "before" && e.verdict === "fail" ? "met" : e.verdict} text={e.kind === "before" && e.verdict === "fail" ? "変更前の失敗を確認" : verdict(e.kind, e.verdict)} />
                <span className="sub">
                  版 <Rev v={e.revision} />
                  {e.model ? `・${e.model}` : ""}
                  {e.revision !== run.revision && e.kind !== "before" && e.kind !== "pick" ? "・以前の提出版" : ""}
                </span>
              </summary>
              <p className="pre">{e.summary}</p>
              {e.unconfined && <p className="note">この検査は、書き込み先と通信を OS で制限せずに動かしました。</p>}
              {e.probes?.map((p) => (
                <ProbeView key={p.id} p={p} />
              ))}
              {e.checks?.map((c) => (
                <div className="candidate" key={c.id}>
                  <strong>
                    前回の指摘: {c.title} <Status value={c.state} text={c.state === "unknown" ? "確かめられない" : undefined} />
                  </strong>
                  <span className="pre">{c.basis}</span>
                </div>
              ))}
              {e.suiteBad && <p className="note">受入テストの側の問題: {e.suiteBad}</p>}
              {e.marks?.map((m) => (
                <div className="candidate" key={m.id}>
                  <strong>
                    {m.id} {m.text} <Status value={m.verdict} text={m.replacedBy ? "後の課題が置き換えた" : undefined} />
                  </strong>
                  <span className="pre">
                    {m.must ? "必須" : "参考"}・{label(m.how)}: {m.basis}
                  </span>
                  {m.unconfirmed && <span className="pre">確かめていない範囲: {m.unconfirmed}</span>}
                </div>
              ))}
              {e.findings?.map((f) => (
                <Report key={f.id || f.title} f={f} />
              ))}
              {e.calls?.map((c) => (
                <div className="candidate" key={c.id}>
                  <strong>
                    {c.title} <Status value={c.outcome} />
                  </strong>
                  <span className="pre">
                    {c.by === "user" ? "" : "SV の理由: "}
                    {c.reason}
                  </span>
                  {c.by !== "user" && !!c.touches?.length && <span className="pre">SV が認めた害: {c.touches.map(label).join("、")}</span>}
                  {c.why && (
                    <span className="pre">
                      Flywheel の規則で「{label(c.outcome)}」にした理由: {c.why}
                    </span>
                  )}
                  {c.outcome !== "now" && c.remaining && <span className="pre">残る影響: {c.remaining}</span>}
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
