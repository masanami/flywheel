import { useState } from "react";
import { Icon } from "./art.tsx";
import { label, span, time } from "./format.ts";
import { Confirm } from "./forms.tsx";
import type { Ctx, Flaw, Issue, Run } from "./model.ts";
import { Rev, Status } from "./parts.tsx";

// StartLatest は、以前の進め方の保存先で、新しい進め方への切り替えを選べるようにする。
export function StartLatest({ s, send, busy }: Ctx) {
  const [ask, show] = useState(false);
  if (!s.latest) return null;
  return (
    <section className="box spread" aria-label="進め方">
      <div>
        <h3>完了した成果を、続けて 1 つの版にまとめる</h3>
        <p className="sub">いまは、課題ごとに独立レビューを終えてから完了します。切り替えると、提出版を軽量検査の後で Latest に統合し、独立した受入評価で完了します。</p>
      </div>
      <button type="button" disabled={busy} onClick={() => show(true)}>
        切り替える
      </button>
      {ask && (
        <Confirm title="進め方を切り替える" text="これから始める課題を Latest に統合します。統合には、設定で軽量検査のコマンドを決める必要があります。動いている課題は、いまの進め方のまま終わります。あなたの枝への自動反映は、別に許可するまで行いません。" busy={busy} close={() => show(false)} go={() => send({ action: "start-latest" })} />
      )}
    </section>
  );
}

// Marks は、受入の基準と、いまの提出版での評価の要点。評価の全文は、証拠の一覧にある。
export function Marks({ run }: { run: Run }) {
  if (!run.criteria?.length) return null;
  const now = run.evidence.filter((e) => e.kind === "evaluate" && e.current).at(-1);
  return (
    <details>
      <summary>受入の基準 {run.criteria.length} 件{now ? `（評価: ${label(now.verdict)}）` : "（評価はまだ）"}</summary>
      <p className="sub">実装とは別の担当が、依頼から書き出しました。</p>
      {run.criteria.map((c) => (
        <div className="candidate" key={c.id}>
          <strong>
            {c.id} {c.text}
          </strong>
          <span className="sub">
            {c.must ? "必須" : "参考"}・確かめ方: {label(c.how)}
          </span>
        </div>
      ))}
      {run.weighed?.map((w) => (
        <div className="candidate" key={w.id}>
          <strong>基準への懸念: {w.title || w.id}</strong>
          <span className="pre">SV の扱い: {{ none: "対応しない", note: "補足として伝える", ask: "あなたに尋ねる" }[w.action] || w.action}（{w.reason}）</span>
        </div>
      ))}
    </details>
  );
}

// StandAsk は、元の枝に反映済みか決められない成果を、利用者が確かめて決める。
export function StandAsk({ i, send, busy }: Ctx & { i: Issue }) {
  return (
    <div className="box stack" role="group" aria-label="反映済みかの確認">
      <h3>「{i.title}」は、元の枝に反映済みですか？</h3>
      <p className="pre">{i.stand?.basis}</p>
      <p className="sub">決めるまで、この成果はどちらとも扱わず、続く課題と出荷を待たせます。提出版と証拠は変わりません。</p>
      <div className="row">
        <button type="button" disabled={busy} onClick={() => send({ action: "stand", id: i.id, answer: "reflected" })}>
          反映済み
        </button>
        <button type="button" disabled={busy} onClick={() => send({ action: "stand", id: i.id, answer: "absent" })}>
          まだ反映されていない
        </button>
      </div>
    </div>
  );
}

const kinds: Record<string, string> = { start: "開始", issue: "課題", upstream: "元の枝の変更", legacy: "以前の成果" };

function FlawView({ f, p }: { f: Flaw; p: Ctx }) {
  const { s, send, busy } = p;
  const [note, set] = useState("");
  const [open, show] = useState(false);
  const title = (id?: string) => s.issues.find((i) => i.id === id);
  const fix = title(f.fixId);
  const from = title(f.issueId);
  const holding = f.grave && f.status === "open" && fix?.status !== "done";
  return (
    <div className="candidate">
      <strong>
        {f.finding.title} <Status value={f.status !== "open" ? "answered" : fix?.status === "done" ? "done" : holding ? "fail" : "kept"} text={f.status !== "open" ? "片付いた" : fix?.status === "done" ? "直した" : holding ? "出荷を止めている" : label(f.action)} />
      </strong>
      {f.finding.condition && <span className="pre">発生条件: {f.finding.condition}</span>}
      {f.finding.impact && <span className="pre">影響: {f.finding.impact}</span>}
      <span className="pre">SV の判断: {f.reason || "記録がありません"}</span>
      {f.note && <span className="pre">{f.note}</span>}
      <span className="sub">
        版 {f.since} から・見つけた版 {f.seen}{f.actual ? "・害が起きると確かめた" : f.finding.supposed?.length ? "・害は想定で、起きるとは確かめていない" : ""}
        {from && (
          <>
            ・元の課題 <a className="under" href={`#work/${from.requestId}`}>{from.title}</a>
          </>
        )}
        {fix && (
          <>
            ・直す課題 <a className="under" href={`#work/${fix.requestId}`}>{fix.title}</a>（{label(fix.status)}）
          </>
        )}
      </span>
      {f.status === "open" && fix?.status !== "done" && (
        <div className="row">
          {(!fix || fix.status === "withdrawn") && f.issueId && (
            <button type="button" disabled={busy} onClick={() => send({ action: "flaw", id: f.id, answer: "fix" })}>
              直す課題を加える
            </button>
          )}
          {f.grave && !open && (
            <button type="button" className="link" onClick={() => show(true)}>
              出荷を止めないと決める
            </button>
          )}
        </div>
      )}
      {open && f.status === "open" && (
        <form className="stack" onSubmit={(e) => { e.preventDefault(); send({ action: "flaw", id: f.id, answer: "dismiss", note }); }}>
          <label>
            止めないと決めた理由（記録に残ります）
            <textarea rows={2} required value={note} onChange={(e) => set(e.target.value)} />
          </label>
          <button type="submit" disabled={busy || !note.trim()}>
            この問題では出荷を止めない
          </button>
        </form>
      )}
    </div>
  );
}

// reflectNote は、枝への反映がどこまで進み、なぜ待っているか。
export function reflectNote(s: Ctx["s"]): string {
  const l = s.latest;
  if (!l) return "";
  if (!s.settings.reflect) return "許可していません。検証に合格した版は、Flywheel の中だけにあります。";
  if (l.release.wait) return `待っています: ${l.release.wait}`;
  if (l.release.landed) return `版 ${l.release.landed} まで反映しました。push はしていません。`;
  return "許可済みです。検証に合格した版ができたら反映します。";
}

// LatestPanel は、統合・受入・レビュー・出荷・反映が、どこまで進み、何で止まっているかを示す。
export function LatestPanel(p: Ctx) {
  const { s, send, busy } = p;
  const [form, show] = useState("");
  const l = s.latest;
  if (!l) return null;
  if (!l.head) return <p className="box empty">Latest をまだ用意していません。最初の課題が始まると、元の枝の先頭から作ります。</p>;
  const names = (ids: string[]) => ids.map((id) => s.issues.find((i) => i.id === id)?.title || id).join("、");
  const rel = l.release;
  const failed = [...s.candidates].reverse().find((c) => c.version)?.status === "failed";
  const checking = s.candidates.some((c) => c.version && c.status === "checking");
  const restorable = rel.holds.filter((h) => h.issueId && (h.kind === "accept" || h.kind === "withdrawn") && !s.issues.some((i) => i.restores === h.issueId && i.status !== "withdrawn" && i.status !== "done"));
  const flaws = l.flaws.filter((f) => f.action !== "none" || f.grave);
  const inc = l.incoming && l.incoming.state !== "checking" ? l.incoming : null;
  const r = s.settings.reflect;
  return (
    <section className="stack" aria-label="最新版と出荷">
      <h2>最新版と出荷</h2>
      <div className="box stack">
        <div className="spread">
          <h3>
            <Icon name="layers" />
            Latest の版 {l.head.n} <Rev v={l.head.revision} />
          </h3>
          <span className="sub">{time(l.head.at)}</span>
        </div>
        <dl className="receipt">
          <div>
            <dt>統合を待つ課題</dt>
            <dd>{l.joining.length ? names(l.joining) : "なし"}</dd>
          </div>
          <div>
            <dt>受入の評価を待つ課題</dt>
            <dd>{l.accept.length ? names(l.accept) : "なし"}</dd>
          </div>
          <div>
            <dt>最後の独立レビュー</dt>
            <dd>
              {l.review.at ? `${time(l.review.at)}（版 ${l.review.version} まで）` : "まだありません"}
              <small>
                {l.review.versions ? `その後の変更: ${l.review.versions} 版・${l.review.files} ファイル・${l.review.lines} 行` : "その後の変更はありません"}
                {l.review.running ? "・いまレビュー中" : ""}
              </small>
            </dd>
          </div>
          <div>
            <dt>出荷の検証</dt>
            <dd>
              {rel.checked ? `版 ${rel.checked} が合格` : "合格した版はまだありません"}
              <small>{checking ? "いま検証中" : rel.next ? `次は版 ${rel.next} を検証します` : ""}</small>
            </dd>
          </div>
          <div>
            <dt>枝 {r?.branch || s.settings.branch} への反映</dt>
            <dd>{reflectNote(s)}</dd>
          </div>
        </dl>
        {l.on && !s.settings.lightCheck && <p className="note">軽量検査が設定されていません。提出された変更は、設定で検査のコマンドを決めるまで Latest に入りません。決めると、同じ提出版のまま続きます。</p>}
        {rel.stale && <p className="note">版 {rel.checked} の合格は、いまは使えません。{rel.stale}。</p>}
        {rel.holds.length > 0 && (
          <div className="note">
            <strong>最新の版を出荷できない理由</strong>
            <ul>
              {rel.holds.map((h) => (
                <li key={`${h.kind}${h.issueId}${h.flawId}`}>
                  {h.text}（版 {h.version} から）
                </li>
              ))}
            </ul>
          </div>
        )}
        <div className="row">
          <button type="button" disabled={busy || checking || (!rel.next && !failed)} onClick={() => send({ action: "candidate", retry: failed })}>
            <Icon name="check" />
            {failed ? "同じ版をもう一度検証する" : "いま検証する"}
          </button>
          {r ? (
            <button type="button" disabled={busy} onClick={() => send({ action: "reflect", answer: "stop" })}>
              自動反映をやめる
            </button>
          ) : (
            <button type="button" disabled={busy || !s.settings.fullCheck} title={s.settings.fullCheck ? undefined : "先に、設定で製品の回帰テストを決めてください"} onClick={() => show("reflect")}>
              枝への自動反映を許可する
            </button>
          )}
        </div>
        {!r && !s.settings.fullCheck && <p className="sub">自動反映を許可するには、先に「設定」の「検査と実行枠」で、製品の回帰テストを決めてください。</p>}
        {restorable.length > 0 && (
          <details>
            <summary>直すのに時間がかかるとき</summary>
            <p className="sub">変更だけを取り除いて元の振る舞いへ戻すと、後の成果を先に出荷できます。元の要求は未達のまま残り、やり直します。</p>
            {restorable.map((h) => (
              <div className="row" key={h.issueId}>
                <span>{names([h.issueId || ""])}</span>
                <button type="button" disabled={busy} onClick={() => show(h.issueId || "")}>
                  元の振る舞いに戻す
                </button>
              </div>
            ))}
          </details>
        )}
      </div>
      {inc && (
        <div className="box stack" role="group" aria-label="元の枝の変更">
          <h3>
            元の枝の変更 <Rev v={inc.revision} /> の取り込みを保留しています
          </h3>
          <p className="pre">{inc.reason}</p>
          {!!inc.files?.length && <p className="sub">対象のファイル: {inc.files.join("、")}</p>}
          <div className="row">
            {inc.state === "unsure" && (
              <button type="button" disabled={busy} onClick={() => send({ action: "incoming", answer: "merge" })}>
                いまの枝の内容を Latest に合わせる
              </button>
            )}
            {inc.state !== "unsure" && !s.issues.some((i) => i.id === inc.issueId && (i.status === "todo" || i.status === "running")) && (
              <button type="button" disabled={busy} onClick={() => send({ action: "incoming", answer: "resolve" })}>
                両立させる課題を加える
              </button>
            )}
            <button type="button" className="link" disabled={busy} onClick={() => send({ action: "incoming", answer: "retry" })}>
              もう一度確かめる
            </button>
          </div>
        </div>
      )}
      {l.unsure.map((id) => {
        const i = s.issues.find((x) => x.id === id);
        return i && <StandAsk key={id} i={i} {...p} />;
      })}
      {flaws.length > 0 && (
        <details className="box" open={flaws.some((f) => f.grave && f.status === "open")}>
          <summary>見つかった問題 {flaws.length} 件</summary>
          {flaws.map((f) => (
            <FlawView key={f.id} f={f} p={p} />
          ))}
        </details>
      )}
      <details className="box">
        <summary>版の履歴 {l.total} 件</summary>
        {l.versions.map((v) => (
          <div className="candidate" key={v.n}>
            <strong>
              版 {v.n}: {v.title}
            </strong>
            <span className="sub">
              {kinds[v.kind] || v.kind}・{time(v.at)}
              {v.kind === "start" ? "" : `・${v.files} ファイル ${v.lines} 行・${v.check ? `軽量検査に合格（${v.check}）` : "軽量検査は未設定"}${v.tookMs ? `・統合まで ${span(v.tookMs)}` : ""}`}
            </span>
          </div>
        ))}
        {l.total > l.versions.length && <p className="sub">古い {l.total - l.versions.length} 件は省いています。</p>}
      </details>
      {l.landings.length > 0 && (
        <details className="box">
          <summary>枝への反映の記録 {l.landings.length} 件</summary>
          {l.landings.map((x) => (
            <div className="candidate" key={x.id}>
              <strong>
                版 {x.version} → {x.branch} <Status value={x.status === "done" ? "done" : x.status === "ready" ? "waiting" : "cancelled"} text={x.status === "done" ? "反映済み" : x.status === "ready" ? "反映の途中" : "反映しなかった"} />
              </strong>
              <span className="sub">
                {time(x.endedAt || x.at)}・コミット <Rev v={x.commit} />・{x.repo}
              </span>
              {x.reason && <span className="pre">{x.reason}</span>}
              {x.message && (
                <details>
                  <summary>コミットの説明</summary>
                  <p className="pre">{x.message}</p>
                </details>
              )}
            </div>
          ))}
        </details>
      )}
      {form === "reflect" && (
        <Confirm title="枝への自動反映を許可する" text={`出荷の検証に合格した版を、Flywheel が次の枝に自動でコミットします。\nリポジトリ: ${s.workspace.repo}\n枝: ${s.settings.branch}\nほかの枝とリモートには書き込みません。push はあなたが行います。未コミットの変更や競合があるときは反映せず、理由を示して待ちます。`} busy={busy} close={() => show("")} go={() => send({ action: "reflect", answer: "allow" })} />
      )}
      {form && form !== "reflect" && (
        <Confirm title="元の振る舞いに戻す" text={`「${names([form])}」の変更だけを Latest から取り除く課題を加えます。元の要求は達成済みになりません。`} busy={busy} close={() => show("")} go={() => send({ action: "restore", id: form })} />
      )}
    </section>
  );
}
