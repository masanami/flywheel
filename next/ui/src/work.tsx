import { useState } from "react";
import { Icon } from "./art.tsx";
import { Basis } from "./bench.tsx";
import { blocking } from "./board.ts";
import { DecisionCard, keptDecisions } from "./decisions.tsx";
import { label, short, time, verdict } from "./format.ts";
import { Confirm, ScopeForm, methodTitle } from "./forms.tsx";
import type { Acceptance, Breach, Candidate, Ctx, Issue, Method, Request, Run, State } from "./model.ts";
import { LatestPanel, Marks, StandAsk, StartLatest } from "./latest.tsx";
import { Feed, Rev, Status } from "./parts.tsx";
import { RunView } from "./run.tsx";

function progress(s: State, r: Request): { status: string; text: string } {
  const issues = s.issues.filter((i) => i.requestId === r.id && i.status !== "withdrawn");
  const waiting = s.decisions.some((d) => d.requestId === r.id && d.status === "open" && d.kind !== "proposal");
  const running = issues.filter((i) => i.status === "running");
  const done = issues.filter((i) => i.status === "done").length;
  const parts = issues.length > 1 ? `${done}/${issues.length} 件完了` : "";
  if (r.status === "considering") return { status: r.status, text: "記録だけ。まだ任せていません" };
  if (r.status !== "adopted") return { status: r.status, text: parts || (r.status !== "achieved" ? "" : issues.some((i) => i.accepted) ? "受入テストに合格し、残存リスクを受け入れて完了" : issues.some((i) => i.breaches?.length) ? "受入テストに合格し、受入条件の指摘を残して完了" : issues.some((i) => i.version) ? "受入の評価に合格" : "受入テストに合格し、レビューを終えた") };
  if (waiting) return { status: "open", text: ["あなたの判断を待っています", parts].filter(Boolean).join("・") };
  if (blocking(s, r).length) return { status: "open", text: ["達成の確認が、提案への回答を待っています", parts].filter(Boolean).join("・") };
  if (r.paused || s.settings.paused) return { status: "paused", text: ["停止中", parts].filter(Boolean).join("・") };
  if (r.plan && !r.planned) return { status: "running", text: "課題に分けています" };
  const run = s.runs.find((x) => x.id === running[0]?.runId);
  if (run) return { status: run.status, text: [run.wait || label(run.stage), parts].filter(Boolean).join("・") };
  const todo = issues.find((i) => i.status === "todo");
  if (todo) return { status: "todo", text: [todo.wait || "着手の条件を確認しています", parts].filter(Boolean).join("・") };
  const left = (r.conditions || []).filter((c) => c.status !== "met").length;
  return { status: "adopted", text: [parts || "課題は完了", left ? `未確認・未達の条件 ${left} 件` : r.assess ? "要求と照合しています" : ""].filter(Boolean).join("・") };
}

export function WorkList({ s, limit }: { s: State; limit?: number }) {
  if (!s.requests.length)
    return (
      <div className="box empty">
        <Icon name="layers" size={28} />
        <h3>まだ仕事はありません</h3>
        <p>「仕事を依頼」から、実現したいことを伝えてください。</p>
      </div>
    );
  return (
    <div className="box list">
      {[...s.requests]
        .reverse()
        .slice(0, limit)
        .map((r) => {
          const p = progress(s, r);
          return (
            <a key={r.id} href={`#work/${r.id}`}>
              <div className="fill">
                <strong>{r.title}</strong>
                <p className="sub">
                  {time(r.createdAt)}
                  {r.priority > 0 ? "・優先" : ""}・{p.text}
                </p>
              </div>
              <Status value={p.status} text={p.status === "open" ? "判断待ち" : undefined} />
              <Icon name="next" size={15} />
            </a>
          );
        })}
    </div>
  );
}

// Accepted は、受け入れた残存リスクと、その判断の記録。
function Accepted({ a }: { a: Acceptance }) {
  return (
    <section className="note" aria-label="受け入れた残存リスク">
      <strong>残存リスクを受け入れて完了</strong>
      <p className="sub">
        {a.by === "user" ? "あなたの判断" : a.by}（{a.decision}）・{time(a.at)}・提出版 <Rev v={a.revision} />
        {a.note ? `・補足: ${a.note}` : ""}
      </p>
      {a.risks.map((x) => (
        <div className="candidate" key={x.id}>
          <strong>{x.title}</strong>
          {x.condition && <span className="pre">発生条件: {x.condition}</span>}
          {x.impact && <span className="pre">利用者への影響: {x.impact}</span>}
          {x.now && <span className="pre">この版での確認: {x.now}</span>}
          <span className="sub pre">{x.by === "user" ? "今回直すと決めていた理由" : "SV が直すよう勧めた理由"}: {x.reason}</span>
          {x.view && <span className="sub pre">SV が決められなかった理由: {x.view}</span>}
          <code>{x.where}</code>
        </div>
      ))}
      <p className="sub">反映や公開の許可は含みません。レビューの結果は「版・差分・証拠を見る」にそのまま残っています。</p>
    </section>
  );
}

// Breaches は、受入条件の違反の報告を、直さずに残したことの記録。
function Breaches({ list }: { list: Breach[] }) {
  return (
    <section className="note" aria-label="残した受入条件の指摘">
      <strong>受入条件の指摘を残して完了</strong>
      {list.map((x) => (
        <div className="candidate" key={x.id}>
          <strong>
            {x.title} <Status value={x.outcome} />
          </strong>
          <span className="pre">発生条件: {x.condition}</span>
          <span className="pre">残る影響: {x.remaining}</span>
          <span className="pre">
            {x.by === "user" ? "あなたの判断" : "SV の理由"}: {x.reason}
          </span>
          <span className="sub">
            {x.reported ? "独立レビューは違反と報告" : "独立レビューの違反の報告は無し"}・{x.admitted ? "SV も違反と認めた" : "SV は違反と認めていない"}・提出版 <Rev v={x.revision} />
          </span>
        </div>
      ))}
      <p className="sub">課題の完了は、出荷の許可ではありません。出荷できるかは、出荷候補を固定して別に検証します。証拠は「版・差分・証拠を見る」に残っています。</p>
    </section>
  );
}

function CandidateCard({ c, s, latest }: { c: Candidate; s: State; latest: boolean }) {
  const run = s.activities.find((r) => r.id === c.runId);
  const risky = c.issues.filter((x) => s.issues.find((i) => i.id === x.id)?.accepted);
  const breached = c.issues.filter((x) => s.issues.find((i) => i.id === x.id)?.breaches?.length);
  return (
    <div className="box stack">
      <div className="spread">
        <h3>
          <Icon name="flag" />
          {c.version ? `Latest の版 ${c.version}` : "出荷候補"} <Rev v={c.revision} />
        </h3>
        <div className="row">
          <Status value={c.status} />
          <Status value={c.published ? "done" : "todo"} text={c.published ? "元の枝に反映済み" : c.version ? "未反映" : "未公開"} />
        </div>
      </div>
      {latest && c.stale && !c.published && <p className="note">{c.stale}。この合格は今の内容には使えません。候補を作り直すと検査し直します。</p>}
      <p className="sub">
        {time(c.createdAt)}・元の枝 <Rev v={c.base} />・{c.issues.map((i) => i.title).join("、")}
        {(c.refs || []).map((r) => `・参照 ${r.name} ${short(r.version)}`).join("")}
      </p>
      {!!c.landWait && !c.published && <p className="note">枝への反映を待っています: {c.landWait}</p>}
      {risky.length > 0 && <p className="note">残存リスクを受け入れて完了した課題を含みます: {risky.map((x) => x.title).join("、")}</p>}
      {breached.length > 0 && <p className="note">受入条件の指摘を残して完了した課題を含みます。直してから出荷するかは、課題の記録で確かめてください: {breached.map((x) => x.title).join("、")}</p>}
      {run?.wait && <p className="note">{run.wait}</p>}
      {run && <RunView run={run} title="検査の証拠" />}
    </div>
  );
}

export function WorkPage(p: Ctx) {
  const { s, send, busy } = p;
  const ready = s.issues.filter((i) => i.status === "done" && !i.merged);
  const last = s.candidates[s.candidates.length - 1];
  if (s.latest?.on)
    return (
      <>
        <WorkList s={s} />
        <LatestPanel {...p} />
        {s.candidates.length > 0 && <h2>出荷の検証</h2>}
        {[...s.candidates].reverse().map((c) => (
          <CandidateCard key={c.id} c={c} s={s} latest={c === last} />
        ))}
      </>
    );
  return (
    <>
      <WorkList s={s} />
      <StartLatest {...p} />
      <div className="spread">
        <div>
          <h2>出荷候補</h2>
          <p className="sub">完了した課題をまとめて 1 つの版に固定し、フル検査します。公開や元の枝への反映は行いません。</p>
        </div>
        <button type="button" disabled={busy || !ready.length} onClick={() => send({ action: "candidate", retry: last?.status === "failed" })}>
          <Icon name="check" />
          {ready.length ? `未反映の ${ready.length} 件で候補を作る` : "未反映の成果はありません"}
        </button>
      </div>
      {[...s.candidates].reverse().map((c) => (
        <CandidateCard key={c.id} c={c} s={s} latest={c === last} />
      ))}
    </>
  );
}

// stepsOf は、いまの提出版の検証の段。追加検証は、選んだ数の結果が揃うまで合格と示さない。
export function stepsOf(run?: Pick<Run, "evidence" | "active"> & Partial<Pick<Run, "flow" | "suite" | "criteria">>) {
  const now = (k: string) => run?.evidence.filter((x) => x.kind === k && x.current) || [];
  const chosen = now("pick").at(-1)?.probes?.length || 0;
  return ["before", "after", ...(run?.flow === "latest" ? ["light"] : []), "pick", "probe", run?.flow === "latest" ? "evaluate" : "review", "judge"]
    .map((k) => {
      const all = now(k);
      const bad = all.find((x) => x.verdict === "fail") || all.find((x) => x.verdict === "unknown"); // 合格していないものを先に示す
      const left = k === "probe" && all.length < chosen;
      return { k, e: bad || (left ? undefined : all.at(-1)), active: !!run?.active.includes(k), part: left ? `${chosen} 件中 ${all.length} 件が終了` : "" };
    })
    .filter((x) => !(run?.flow === "latest" && run.criteria?.length && !run.suite && ["before", "after"].includes(x.k)) || x.e || x.active) // 新しいテストを作らない課題には、その段が無い
    .filter((x) => !["judge", "pick", "probe", "light"].includes(x.k) || x.e || x.active || x.part); // 指摘が無ければ判断の段は無く、選ばなければ追加検証の段は無い
}

function IssueView({ i, p, methods, single, show }: { i: Issue; p: Ctx; methods: Method[]; single: boolean; show: (i: Issue) => void }) {
  const { s, send, busy } = p;
  const runs = s.runs.filter((r) => r.issueId === i.id).reverse();
  const run = runs[0];
  const live = i.status === "todo" || i.status === "running";
  const by: Record<string, string> = { provisional: "仮の規模", ai: "担当の見積もり", user: "指定の規模" };
  const steps = stepsOf(run);
  const joined = i.version || run?.integrated?.version;
  return (
    <section className="stack" aria-label={i.title}>
      <div className="spread">
        <h2>{single ? "進捗と成果" : i.title}</h2>
        <div className="row">
          <span className="sub">
            {i.size}・{i.points} pt（{by[i.sizeBy]}）
          </span>
          <Status value={i.status} text={i.accepted ? "完了（残存リスクあり）" : i.breaches?.length ? "完了（受入条件の指摘あり）" : undefined} />
        </div>
      </div>
      {i.accepted && <Accepted a={i.accepted} />}
      {!!i.breaches?.length && <Breaches list={i.breaches} />}
      {!single && i.body && <p className="pre">{i.body}</p>}
      {i.acceptance && <p className="sub pre">受入条件: {i.acceptance}</p>}
      {(i.dependsOn || []).map((id) => {
        const d = s.issues.find((x) => x.id === id);
        return (
          <div className="row" key={id}>
            <span className="sub">先行課題</span>
            <a className="under" href={`#work/${d?.requestId}`}>
              {d?.title}
            </a>
            <Status value={d?.status || ""} />
            {i.status === "todo" && d?.status !== "done" && (
              <button type="button" className="link" disabled={busy} onClick={() => send({ action: "undepend", id: i.id, dependsOn: id })}>
                待たずに進める
              </button>
            )}
          </div>
        );
      })}
      {s.latest?.unsure.includes(i.id) && <StandAsk i={i} {...p} />}
      {i.wait && <p className="note">{i.wait}</p>}
      {run && (
        <div className="box stack">
          {i.status === "running" && (
            <div className="row">
              <h3>{label(run.stage)}</h3>
              <Status value={run.status} />
              {run.active.map((a) => (
                <span className="status running" key={a}>
                  {label(a)}が動作中
                </span>
              ))}
            </div>
          )}
          {run.wait && i.status === "running" && <p className="sub">{run.wait}</p>}
          <div className="steps">
            {steps.map(({ k, e, active, part }) => (
              <div key={k}>
                <span className="sub">{label(k)}</span>
                {k === "before" && e ? (
                  <Status value={e.verdict === "fail" ? "pass" : e.verdict === "pass" ? "met" : "unknown"} text={e.verdict === "fail" ? "失敗を確認" : e.verdict === "pass" ? "すでに合格" : "判定不能"} />
                ) : (
                  <Status value={e ? e.verdict : active ? "running" : "todo"} text={e ? verdict(k, e.verdict) : active ? undefined : "まだ"} />
                )}
                {part && <span className="sub">{part}</span>}
                {e && (
                  <span className="sub">
                    版 <Rev v={e.revision} />
                  </span>
                )}
              </div>
            ))}
            {run.flow === "latest" && (
              <div>
                <span className="sub">Latest</span>
                <Status value={joined ? "done" : "todo"} text={joined ? `版 ${joined} に統合` : "まだ"} />
              </div>
            )}
            <div>
              <span className="sub">反映</span>
              <Status value={i.merged ? "done" : "todo"} text={i.merged ? "元の枝に反映済み" : "未反映"} />
            </div>
          </div>
          {i.stand && !s.latest?.unsure.includes(i.id) && <p className="sub pre">元の枝との照合: {i.stand.basis}</p>}
          {run.summary && <p className="pre">{run.summary}</p>}
          <Marks run={run} />
          {(run.unconfirmed || []).length > 0 && (
            <div className="note">
              <strong>未確認のこと</strong>
              <ul>
                {run.unconfirmed?.map((u) => (
                  <li key={u} className="pre">
                    {u}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {(run.choices || []).length > 0 && (
            <details>
              <summary>担当が決めたこと {run.choices?.length} 件</summary>
              {run.choices?.map((c) => (
                <div key={c.what} className="candidate">
                  <strong>{c.what}</strong>
                  <span>理由: {c.why}</span>
                  {c.alternative && <span className="sub">別の案: {c.alternative}</span>}
                </div>
              ))}
            </details>
          )}
          {run.methodReason && (
            <p className="sub pre">
              開発方法: {methods.find((m) => m.name === run.method)?.title || run.method}（{run.methodReason}）
            </p>
          )}
          {!!run.pick?.basis?.length && (
            <details>
              <summary>開発方法を選んだ根拠</summary>
              <p className="sub">選んだときの、版ごとの件数です。ベンチマークは、判定できた試行だけを数えています。</p>
              <Basis list={run.pick.basis} />
            </details>
          )}
          <RunView run={run} title="版・差分・証拠を見る" />
          {live && (
            <div className="row">
              <label className="inline">
                開発方法
                <select className="fit" value="" disabled={busy} onChange={(e) => send({ action: "switch-method", id: i.id, method: e.target.value })}>
                  <option value="">{methods.find((m) => m.name === run.method)?.title || run.method}</option>
                  {methods
                    .filter((m) => m.name !== run.method)
                    .map((m) => (
                      <option key={m.name} value={m.name}>
                        {m.title} に切り替え
                      </option>
                    ))}
                </select>
              </label>
            </div>
          )}
        </div>
      )}
      {runs.slice(1).map((r) => (
        <div className="box" key={r.id}>
          <div className="row">
            <Status value={r.status} />
            <span className="sub">
              {time(r.startedAt)}・{r.reason}
            </span>
          </div>
          <RunView run={r} title="以前の実行を見る" />
        </div>
      ))}
      {live && (
        <button type="button" className="link" onClick={() => show(i)}>
          この課題を取り下げる
        </button>
      )}
    </section>
  );
}

export function RequestPage({ r, methods, ...p }: Ctx & { r: Request; methods: Method[] }) {
  const { s, send, busy, consult } = p;
  const [form, show] = useState("");
  const [drop, setDrop] = useState<Issue | null>(null);
  const issues = s.issues.filter((i) => i.requestId === r.id);
  const decisions = s.decisions.filter((d) => d.requestId === r.id);
  const open = decisions.filter((d) => d.status === "open");
  const kept = keptDecisions(s).filter((d) => d.requestId === r.id);
  const past = decisions.filter((d) => d.status !== "open" && d.status !== "kept").reverse();
  const side = s.activities.filter((x) => x.requestId === r.id && x.kind !== "consult");
  const live = issues.some((i) => i.status === "todo" || i.status === "running");
  const d = r.delegation;
  const ended = r.status === "achieved" || r.status === "declined";
  const close = () => show("");
  return (
    <div className="stack wide">
      <div className="spread">
        <a className="link" href="#work">
          <Icon name="back" />
          仕事一覧
        </a>
        <button type="button" className="link" onClick={() => consult({ kind: "request", id: r.id })}>
          <Icon name="chat" />
          この仕事を相談
        </button>
      </div>
      <div className="row">
        <Status value={r.status} />
        <span className="sub">
          {time(r.createdAt)}・{r.id}
        </span>
      </div>
      <h1>{r.title}</h1>
      {r.body && <p className="pre">{r.body}</p>}
      {r.acceptance && (r.plan || !issues.length) && <p className="pre">{`合意した受入条件:\n${r.acceptance}`}</p>}
      {open.map((x) => (
        <DecisionCard key={x.id} d={x} {...p} compact />
      ))}
      <section className="box stack" aria-label="任せた範囲">
        <div className="spread">
          <h3>
            <Icon name="flag" />
            {d ? "任せた範囲" : "まだ任せていません"}
          </h3>
          {d && d.version > 1 && <span className="sub">{d.version} 回目の内容（{time(d.at)}）</span>}
        </div>
        {d && (
          <dl className="receipt">
            <div>
              <dt>範囲</dt>
              <dd>{d.scope !== "request" ? "この依頼の課題だけ" : d.exclusions ? "達成に必要な追加の課題も含む（除外事項があるため、追加は始める前に尋ねる）" : "達成に必要な追加の課題も含む"}</dd>
            </div>
            <div>
              <dt>除外事項</dt>
              <dd>{d.exclusions || "指定なし"}</dd>
            </div>
            <div>
              <dt>変更させない場所</dt>
              <dd>{d.protected?.join("、") || "指定なし"}</dd>
            </div>
            <div>
              <dt>着手</dt>
              <dd>{d.ask || s.settings.mode === "careful" ? "課題ごとに確かめる" : "範囲内で自律して進める"}</dd>
            </div>
            <div>
              <dt>トークンの上限</dt>
              <dd>{d.tokenLimit ? d.tokenLimit.toLocaleString() : "なし"}</dd>
            </div>
            <div>
              <dt>開発方法</dt>
              <dd>{methodTitle(methods, d.method, s)}</dd>
            </div>
          </dl>
        )}
        <p className="sub">{s.settings.reflect ? `検証済みの版の反映先は、別に許可した枝 ${s.settings.reflect.branch} だけです。push、` : "元の枝へのマージ、"}公開、本番への反映、外部サービスへの書き込みは、どの範囲にも含まれません。</p>
        {!ended && (
          <div className="row">
            {!d && (
              <button type="button" className="primary" disabled={busy} onClick={() => show("scope")}>
                任せる
              </button>
            )}
            {d && live && (
              <button type="button" disabled={busy} onClick={() => send({ action: r.paused ? "resume" : "pause", id: r.id })}>
                <Icon name={r.paused ? "play" : "pause"} size={16} />
                {r.paused ? "再開" : "停止"}
              </button>
            )}
            {d && (
              <button type="button" disabled={busy} onClick={() => show("scope")}>
                範囲を変更
              </button>
            )}
            <label className="inline">
              優先度
              <select className="fit" value={r.priority} disabled={busy} onChange={(e) => send({ action: "priority", id: r.id, priority: Number(e.target.value) })}>
                <option value={1}>高い</option>
                <option value={0}>通常</option>
                <option value={-1}>低い</option>
              </select>
            </label>
            <button type="button" className="link" disabled={busy} onClick={() => show("decline")}>
              見送る
            </button>
          </div>
        )}
      </section>
      {s.decisions
        .filter((x) => x.other === r.id && x.status === "open")
        .map((x) => (
          <p className="note" key={x.id}>
            並行している仕事と条件が両立しません。どう決めても、この仕事の合意した内容は変わりません。{" "}
            <a className="under" href={`#work/${x.requestId}`}>
              「{s.requests.find((q) => q.id === x.requestId)?.title}」で、進め方を決める
            </a>
          </p>
        ))}
      {!!r.adjusted?.length && (
        <section className="box stack" aria-label="並行する仕事との調整">
          <h3>
            <Icon name="layers" />
            並行する仕事との調整
          </h3>
          {r.adjusted.map((x) => (
            <p key={x.requestId + x.note}>
              <a className="under" href={`#work/${x.requestId}`}>
                {s.requests.find((q) => q.id === x.requestId)?.title || x.requestId}
              </a>
              : {x.note}
            </p>
          ))}
        </section>
      )}
      {(r.conditions || []).length > 0 && (
        <section className="box stack" aria-label="達成の目安">
          <h3>
            <Icon name="check" />
            達成の目安
          </h3>
          {r.conditions?.map((c) => (
            <div className="condition" key={c.text}>
              <Status value={c.status} />
              <div>
                {c.text}
                {c.basis && <p className="sub">{c.basis}</p>}
              </div>
            </div>
          ))}
        </section>
      )}
      {r.plan && !r.planned && r.status === "adopted" && !open.length && <p className="note">依頼を課題に分けています。すぐに確かめられる部分から始め、見通しの立たない部分は残します。</p>}
      {issues.map((i) => (
        <IssueView key={i.id} i={i} p={p} methods={methods} single={issues.length === 1 && i.title === r.title} show={setDrop} />
      ))}
      {d && !live && issues.length > 0 && (
        <div className="row">
          {!ended && (
            <>
              <button type="button" disabled={busy || side.some((x) => x.kind === "propose" && !x.endedAt)} onClick={() => send({ action: "propose", id: r.id })}>
                次の課題の案を出してもらう
              </button>
              <button type="button" disabled={busy} onClick={() => show("achieve")}>
                達成にする
              </button>
            </>
          )}
          <button type="button" disabled={busy || side.some((x) => x.kind === "retrospect" && !x.endedAt)} onClick={() => send({ action: "retrospect", id: r.id })}>
            <Icon name="eye" size={16} />
            振り返りを作る
          </button>
        </div>
      )}
      {[...side].reverse().map((x) => (
        <section className="box stack" key={x.id}>
          <div className="spread">
            <h3>{label(x.kind)}</h3>
            <div className="row">
              <span className="sub">{time(x.startedAt)}</span>
              <Status value={x.status} />
            </div>
          </div>
          {(x.summary || x.reason || x.wait) && <p className="pre">{x.summary || x.reason || x.wait}</p>}
          {x.mock && <p className="sub">試験用の代役による内容です。</p>}
        </section>
      ))}
      {kept.length > 0 && (
        <details className="box">
          <summary>後で直す候補 {kept.length} 件</summary>
          <p className="sub">レビューか追加検証で分かり、今回は直さなかった指摘です。採るまで始まりません。判断の根拠は「版・差分・証拠を見る」にも残っています。</p>
          <div className="stack">
            {kept.map((x) => (
              <DecisionCard key={x.id} d={x} {...p} compact />
            ))}
          </div>
        </details>
      )}
      {past.length > 0 && (
        <details className="box">
          <summary>これまでの判断 {past.length} 件</summary>
          <div className="stack">
            {past.map((x) => (
              <DecisionCard key={x.id} d={x} {...p} />
            ))}
          </div>
        </details>
      )}
      <details className="box">
        <summary>この仕事の記録</summary>
        <Feed s={s} items={s.events.filter((e) => e.requestId === r.id)} />
      </details>
      {form === "scope" && <ScopeForm r={r} s={s} send={send} busy={busy} close={close} methods={methods} />}
      {form === "decline" && (
        <Confirm title="見送る" text="この要求を見送り、終わっていない課題を取り下げます。動いている処理は止まります。ここまでの記録は残ります。" busy={busy} close={close} go={() => send({ action: "decline", id: r.id })} />
      )}
      {form === "achieve" && (
        <Confirm title="達成にする" text="あなたが確かめたこととして、この要求を達成にします。未確認の条件は、未確認のまま記録に残ります。" busy={busy} close={close} go={() => send({ action: "achieve", id: r.id })} />
      )}
      {drop && (
        <Confirm title="取り下げる" text={`「${drop.title}」を取り下げます。これを先行課題にする仕事は始まりません。`} busy={busy} close={() => setDrop(null)} go={() => send({ action: "withdraw", id: drop.id })} />
      )}
    </div>
  );
}
