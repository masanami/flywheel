import { useState } from "react";
import { Icon } from "./art.tsx";
import { count, label, measured, money, rate, span, time } from "./format.ts";
import type { Bench, Ctx, PickBasis, Setup, Spread, State, Trial, TrialStats, Version } from "./model.ts";
import { Dialog, Rev, Status } from "./parts.tsx";
import { RunView, trialRun } from "./run.tsx";

// ベンチマーク。題材と方法の版を選んで固定し、内容を確かめてから利用者が始める。実績とは別に数える。

const halts: Record<string, string> = {
  question: "利用者への問いが出た",
  blocked: "進められないと報告した",
  rework: "差し戻しの上限に達した",
  paths: "保護した場所を変えた",
  finding: "指摘への対応を決められない",
  review: "レビューで合否を決められない",
  stuck: "処理を続けられない",
  harm: "共通の評価で害を確認",
  setup: "環境の失敗",
  suite: "受入テストを動かせない",
  grade: "共通の評価の結果が無い",
  leak: "見せない場所に触れた形跡がある",
};
const outcomes: Record<string, [string, string]> = {
  live: ["running", "実行中"],
  passed: ["pass", "成功"],
  failed: ["fail", "失敗"],
  void: ["unknown", "判定できず"],
  stopped: ["paused", "停止"],
  left: ["todo", "未実施"],
};
const states: Record<string, [string, string]> = { ready: ["open", "開始前"], running: ["running", "実行中"], stopped: ["paused", "停止"], done: ["done", "終了"] };

const Outcome = ({ v }: { v: string }) => <Status value={outcomes[v]?.[0] || "unknown"} text={outcomes[v]?.[1] || v} />;

// versions は、比べられる版。いまの設定の版を先に、記録に残る以前の版を後に並べる。
export function versionsOf(s: State, setup: Setup | null): (Version & { now: boolean })[] {
  const now = (setup?.methods || []).map((m) => ({ version: m.version, name: m.name, title: m.title, develop: m.develop.model, review: m.review.model, mock: m.develop.harness === "demo", now: true }));
  return [...now, ...(s.versions || []).filter((v) => !now.some((x) => x.version === v.version)).map((v) => ({ ...v, now: false }))];
}

export function BenchForm({ s, setup, send, busy, close }: { setup: Setup | null; close: () => void } & Pick<Ctx, "s" | "send" | "busy">) {
  const all = versionsOf(s, setup);
  const usable = (s.subjects || []).filter((x) => !x.why);
  const not = (s.subjects || []).filter((x) => x.why);
  const [issue, setIssue] = useState(usable[0]?.issueId || "");
  const [picked, pick] = useState<string[]>([]);
  const [each, setEach] = useState(2);
  const [limit, setLimit] = useState(0);
  const [guided, guide] = useState(false);
  const [own, setOwn] = useState(false);
  const [grader, setGrader] = useState({ harness: setup?.harnesses[0]?.name || "", model: "", effort: "", minutes: 0 });
  const subject = usable.find((x) => x.issueId === issue);
  const told = [...(subject?.guidance || []), ...(subject?.allowed || []).map((p) => `変更を認めた場所: ${p}`)];
  const total = picked.length * each;
  const save = async () => {
    const bench = { issueId: issue, versions: picked, each, tokenLimit: limit, guidance: guided && told.length > 0, ...(own ? { grader } : {}) };
    if (await send({ action: "bench", bench })) close();
  };
  return (
    <Dialog title="ベンチマークを作る" close={close}>
      <form className="stack" onSubmit={(e) => { e.preventDefault(); save(); }}>
        <p className="sub">終わった課題を、選んだ開発方法の版で最初から解き直して比べます。ここでは内容を固定するだけで、次の画面で「開始」を押すまで何も動きません。</p>
        <label>
          題材にする実課題
          <select required value={issue} onChange={(e) => { setIssue(e.target.value); guide(false); }}>
            {!usable.length && <option value="">題材にできる課題がありません</option>}
            {usable.map((x) => (
              <option key={x.issueId} value={x.issueId}>
                {x.title}（{label(x.status)}・{time(x.endedAt)}）
              </option>
            ))}
          </select>
        </label>
        {subject && (
          <dl className="receipt">
            <div>
              <dt>開始版</dt>
              <dd>
                <Rev v={subject.base} />
              </dd>
            </div>
            <div>
              <dt>参照</dt>
              <dd>{subject.refs.map((r) => `${r.name} ${r.version.slice(0, 8)}`).join("、") || "なし"}</dd>
            </div>
            <div>
              <dt>検証</dt>
              <dd>
                受入テスト {subject.tests} 件{subject.probes ? `・追加検証 ${subject.probes} 件` : ""}
              </dd>
            </div>
            <div>
              <dt>受入条件</dt>
              <dd className="pre">{subject.acceptance || "記載なし"}</dd>
            </div>
          </dl>
        )}
        {not.length > 0 && (
          <details>
            <summary>題材にできない課題 {not.length} 件</summary>
            <ul>
              {not.map((x) => (
                <li key={x.issueId}>
                  {x.title}: {x.why}
                </li>
              ))}
            </ul>
          </details>
        )}
        <fieldset>
          <legend>比べる開発方法の版（2 つ以上）</legend>
          {all.map((v) => (
            <label className="check" key={v.version}>
              <input type="checkbox" checked={picked.includes(v.version)} onChange={(e) => pick(e.target.checked ? [...picked, v.version] : picked.filter((x) => x !== v.version))} />
              <span>
                {v.title || v.name}
                <span className="sub">
                  {" "}
                  {v.now ? "いまの版" : "以前の版"}・開発 {v.develop}・レビュー {v.review}・<code>{v.version}</code>
                </span>
              </span>
            </label>
          ))}
        </fieldset>
        <div className="pair">
          <label>
            版ごとの試行数
            <input type="number" required min="1" max="10" value={each || ""} onChange={(e) => setEach(Number(e.target.value))} />
          </label>
          <label>
            ベンチマーク全体のトークンの上限（0 なら上限なし）
            <input type="number" required min="0" value={limit} onChange={(e) => setLimit(Number(e.target.value))} />
          </label>
        </div>
        {told.length > 0 && (
          <label className="check">
            <input type="checkbox" checked={guided} onChange={(e) => guide(e.target.checked)} />
            <span>
              元の課題の途中であなたが答えたことも、最初から全試行に渡す
              <span className="sub pre">{`\n${told.join("\n")}`}</span>
            </span>
          </label>
        )}
        <details>
          <summary>共通の評価の担当</summary>
          <div className="stack">
            <p className="sub">全試行の提出版を、同じ担当が同じ基準で評価します。自動では、比べる版の開発モデルと違うものを選びます。</p>
            <label className="check">
              <input type="checkbox" checked={own} onChange={(e) => setOwn(e.target.checked)} />
              担当を自分で指定する
            </label>
            {own && (
              <div className="pair">
                <label>
                  ハーネス
                  <select value={grader.harness} onChange={(e) => setGrader({ ...grader, harness: e.target.value })}>
                    {(setup?.harnesses || []).map((h) => (
                      <option key={h.name}>{h.name}</option>
                    ))}
                  </select>
                </label>
                <label>
                  モデル
                  <input required value={grader.model} onChange={(e) => setGrader({ ...grader, model: e.target.value })} />
                </label>
              </div>
            )}
          </div>
        </details>
        <p className="note" role="status">
          試行は合わせて {total} 回（{picked.length} 版 × {each} 回）です。
        </p>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy || !issue || picked.length < 2 || !each}>
            内容を固定して確認へ
          </button>
        </div>
      </form>
    </Dialog>
  );
}

const range = (x: Spread | null, f: (n: number) => string): [string, string] => (x ? [f(x.mid), x.n > 1 ? `${f(x.min)}〜${f(x.max)}・計測できた ${x.n} 件` : "計測できた 1 件"] : ["未計測", ""]);

// rows は比較表の中身。件数を必ず添え、測れていないものを 0 と示さない。
export function rows(s: TrialStats): [string, string, string][] {
  const judged = s.passed + s.failed;
  const rest = [s.void && `判定できず ${s.void}`, s.stopped && `停止 ${s.stopped}`, s.live && `実行中 ${s.live}`, s.left && `未実施 ${s.left}`].filter(Boolean).join("・");
  const [t, tn] = range(s.span, (n) => span(Math.round(n)));
  const [k, kn] = range(s.tokens, (n) => count(Math.round(n)));
  const [c, cn] = range(s.cost, money);
  const all = measured(s.usage, "tokens");
  return [
    ["成功 / 失敗", `${s.passed} / ${s.failed} 件`, `予定 ${s.planned} 件${rest ? `・${rest}` : ""}`],
    ["成功の割合", rate(s.passed, judged), `判定できた ${judged} 件のうち ${s.passed} 件`],
    ["差し戻しなしの成功", judged ? `${s.firstPass} 件` : "—", `差し戻しは合わせて ${s.rework} 回`],
    ["利用者の判断が必要", judged + s.void + s.stopped ? `${s.person} 件` : "—", "通常の仕事なら、あなたに尋ねて止まるところで終わった試行"],
    ["共通の評価の指摘", s.graded ? `${s.findings} 件` : "未評価", s.graded ? `評価した ${s.graded} 件の合計・うち害を確認 ${s.harms} 件` : ""],
    ["処理時間の中央値", t, tn],
    ["トークンの中央値", k, kn],
    ["従量費用の中央値", c, cn],
    ["トークンの合計", all.text, `判定できなかった試行も含む・${all.note}`],
  ];
}

export function Compare({ b }: { b: Bench }) {
  const cols = b.stats.map((x) => ({ x, rows: rows(x) }));
  return (
    <div className="scroll">
      <table>
        <thead>
          <tr>
            <th scope="col">比べる点</th>
            {cols.map(({ x }) => (
              <th scope="col" key={x.version}>
                {x.title || x.name}
                <small>
                  開発 {x.develop.model}
                  <br />
                  <code>{x.version}</code>
                </small>
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {(cols[0]?.rows || []).map(([name], n) => (
            <tr key={name}>
              <th scope="row">{name}</th>
              {cols.map(({ x, rows }) => (
                <td key={x.version}>
                  <strong>{rows[n]?.[1]}</strong>
                  {rows[n]?.[2] && <small>{rows[n]?.[2]}</small>}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function TrialRow({ t, b }: { t: Trial; b: Bench }) {
  const m = b.stats.find((x) => x.version === t.version);
  const tokens = measured(t.usage, "tokens");
  const [first = "", ...rest] = t.reason.split("\n");
  return (
    <div className="candidate">
      <div className="spread">
        <strong>
          {t.n}. {m?.title || t.version}（{t.nth} 回目）
        </strong>
        <Outcome v={t.outcome} />
      </div>
      {t.outcome === "live" && <span className="sub">{t.wait || t.active.map(label).join("・") || "次の処理を準備しています"}</span>}
      {t.reason && (
        <span className="pre">
          {t.halt ? `${halts[t.halt] || t.halt}: ` : ""}
          {first}
        </span>
      )}
      {t.exposed && <span className="sub">見せない場所の読み取りを制限できないまま動かした処理があります。</span>}
      {t.outcome !== "left" && (
        <span className="sub">
          処理時間 {span(t.span)}・差し戻し {t.rework} 回・トークン {tokens.text}
          {t.usage.calls ? `（${tokens.note}）` : ""}・共通の評価 {t.findings === null ? "なし" : `指摘 ${t.findings} 件（害を確認 ${t.harms} 件）`}
        </span>
      )}
      {rest.join("").trim() && (
        <details>
          <summary>終わった理由の詳細</summary>
          <pre>{rest.join("\n")}</pre>
        </details>
      )}
      {t.outcome !== "left" && <RunView run={trialRun(t)} title="版・差分・証拠を見る" />}
    </div>
  );
}

export function BenchCard({ b, send, busy }: { b: Bench } & Pick<Ctx, "send" | "busy">) {
  const [value, text] = states[b.status] || ["unknown", b.status];
  const made = b.runs.filter((t) => t.outcome !== "left").length;
  const few = b.stats.some((x) => x.passed + x.failed < 5);
  const j = b.subject;
  const spent = measured(b.usage, "tokens");
  const cost = measured(b.usage, "cost");
  const open = (b.open || []).filter((o) => !b.accepted?.includes(o.harness));
  const accepted = (b.open || []).filter((o) => b.accepted?.includes(o.harness));
  const ended = b.status === "stopped" || b.status === "done";
  const [ok, accept] = useState("");
  const names = open.map((o) => o.harness).join("、");
  const agreed = !open.length || ok === names; // 後から別のハーネスが加わったら、もう一度確かめてもらう
  return (
    <section className="box stack" aria-label={`ベンチマーク ${b.title}`}>
      <div className="spread">
        <h3>
          {b.title}
          <Status value={value} text={text} />
        </h3>
        <span className="sub">
          {b.id}・{time(b.createdAt)}・試行 {made} / {b.total} 回
        </span>
      </div>
      {b.mock && <p className="sub">試験用の代役による模擬です。実際の AI の比較にはなりません。</p>}
      {b.status === "ready" && <p className="note">まだ始まっていません。下の内容で、{b.stats.length} 版 × {b.each} 回の合わせて {b.total} 回を試します。通常の仕事を先に進め、試行は一度に 1 つずつ行います。</p>}
      {b.wait && b.status === "running" && <p className="note">次の試行を待たせています: {b.wait}</p>}
      {b.reason && <p className="note">{b.reason}</p>}
      {open.length > 0 && !ended && (
        <div className="note stack" role="group" aria-label="読み取りを制限できないハーネス">
          <span>
            {names} が、元の課題の完成版やほかの試行を読むのを制限できません。{b.status === "ready" ? "このままでは開始できません。制限できるようにした後は、ベンチマークを作り直すと確かめ直します。" : "このハーネスを使う処理を保留しています。"}
          </span>
          <ul>
            {open.map((o) => (
              <li key={o.harness}>
                {o.harness}: {o.why}
              </li>
            ))}
          </ul>
          <label className="check">
            <input type="checkbox" checked={agreed} onChange={(e) => accept(e.target.checked ? names : "")} />
            <span>
              制限できないまま進めてよい
              <span className="sub"> 場所は知らせず、触れた形跡が出力に残った試行は「判定できず」にします。形跡を残さずに読まれると気づけず、比較の結果が正しくないことがあります。</span>
            </span>
          </label>
          {b.status === "running" && (
            <button type="button" disabled={busy || !agreed} onClick={() => send({ action: "bench-start", id: b.id, exposed: true })}>
              受け入れて続ける
            </button>
          )}
        </div>
      )}
      {!ended && (
        <div className="actions">
          {b.status === "ready" && (
            <button type="button" className="primary" disabled={busy || !agreed} onClick={() => send({ action: "bench-start", id: b.id, ...(open.length ? { exposed: true } : {}) })}>
              <Icon name="play" size={15} />
              ベンチマークを開始（{b.total} 回の試行）
            </button>
          )}
          <button type="button" disabled={busy} onClick={() => send({ action: "bench-stop", id: b.id })}>
            {b.status === "ready" ? "始めずにやめる" : "ベンチマークを停止"}
          </button>
          {b.status === "running" && <span className="sub">止めると、このベンチマークは再開できません。終わった試行の結果は残ります。</span>}
        </div>
      )}
      {made > 0 && (
        <>
          <Compare b={b} />
          <p className="sub">
            時間とトークンは、成否を判定できた試行だけの値です。時間は処理が動いていた分で、枠や制限を待った分と共通の評価は含みません。ベンチマーク全体の使用量は {spent.text} トークン（{spent.note}）、費用 {cost.text}。
          </p>
          {few && <p className="sub">判定できた試行が 5 回に満たない版があります。差があるとは、まだ言い切れません。</p>}
        </>
      )}
      <details open={b.status === "ready"}>
        <summary>固定した内容</summary>
        <div className="stack">
          <dl className="receipt">
            <div>
              <dt>元の課題</dt>
              <dd>
                <a className="under" href={`#work/${j.requestId}`}>
                  {j.title}
                </a>
              </dd>
            </div>
            <div>
              <dt>開始版</dt>
              <dd>
                <Rev v={j.base} />
              </dd>
            </div>
            <div>
              <dt>参照</dt>
              <dd>{(j.refs || []).map((r) => `${r.name} ${r.version.slice(0, 8)}`).join("、") || "なし"}</dd>
            </div>
            <div>
              <dt>検証</dt>
              <dd>
                受入テスト <Rev v={j.suite.hash} />（{(j.suite.cases || []).length} 件）{j.pick?.probes?.length ? `・追加検証 ${j.pick.probes.length} 件` : ""}
              </dd>
            </div>
            <div>
              <dt>共通の評価</dt>
              <dd>
                {b.grader.model}（{b.grader.harness}）
              </dd>
            </div>
            <div>
              <dt>トークンの上限</dt>
              <dd>{b.tokenLimit ? count(b.tokenLimit) : "なし"}</dd>
            </div>
          </dl>
          <p className="pre">受入条件: {j.acceptance || "記載なし"}</p>
          {!!j.guidance?.length && <p className="pre">全試行に渡す回答: {j.guidance.join("\n")}</p>}
          <ul>
            {b.stats.map((x) => (
              <li key={x.version}>
                {x.title || x.name}（開発 {x.develop.model}・レビュー {x.review.model}）<code>{x.version}</code>
              </li>
            ))}
          </ul>
        </div>
      </details>
      {(b.notes.length > 0 || accepted.length > 0) && (
        <div>
          <strong>結果を読むときの限界</strong>
          <ul>
            {accepted.map((o) => (
              <li key={o.harness}>{o.harness} が完成版やほかの試行を読むのを制限できないまま進めることを、あなたが受け入れました。見ていないことの保証はありません。</li>
            ))}
            {b.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </div>
      )}
      {made > 0 && (
        <details>
          <summary>試行ごとの結果 {b.total} 回</summary>
          <div className="stack">
            {b.runs.map((t) => (
              <TrialRow key={t.id} t={t} b={b} />
            ))}
          </div>
        </details>
      )}
    </section>
  );
}

export function BenchSection({ s, send, busy, setup }: Pick<Ctx, "s" | "send" | "busy"> & { setup: Setup | null }) {
  const [form, show] = useState(false);
  const all = s.benches || [];
  return (
    <>
      <div className="spread">
        <div>
          <h2>ベンチマーク</h2>
          <p className="sub">終わった課題を題材に、開発方法の版を同じ条件で比べます。結果は、上の実績、課題、出荷候補には入りません。</p>
        </div>
        <button type="button" onClick={() => show(true)}>
          <Icon name="plus" size={16} />
          ベンチマークを作る
        </button>
      </div>
      {!all.length && <p className="box sub">まだベンチマークはありません。課題が終わると、その課題を題材に選べます。</p>}
      {all.map((b) => (
        <BenchCard key={b.id} b={b} send={send} busy={busy} />
      ))}
      {form && <BenchForm s={s} setup={setup} send={send} busy={busy} close={() => show(false)} />}
    </>
  );
}

// Basis は、SV が開発方法を選んだときの、候補ごとの記録と件数。
export function Basis({ list }: { list: PickBasis[] }) {
  return (
    <div className="scroll">
      <table>
        <thead>
          <tr>
            <th scope="col">候補</th>
            <th scope="col">実績</th>
            <th scope="col">ベンチマーク</th>
            <th scope="col">トークンの平均</th>
          </tr>
        </thead>
        <tbody>
          {list.map((x) => (
            <tr key={x.version}>
              <th scope="row">
                {x.title || x.method}
                <small>
                  <code>{x.version}</code>
                </small>
              </th>
              <td>
                完了 {x.done} / {x.ended} 件<small>差し戻しなし {x.firstPass} 件</small>
              </td>
              <td>
                成功 {x.passed} / {x.trials} 件<small>ベンチマーク {x.benches} 件</small>
              </td>
              <td>
                {x.tokens === null ? "未計測" : count(x.tokens)}
                {x.tokens !== null && <small>計測できた {x.measured} 件</small>}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
