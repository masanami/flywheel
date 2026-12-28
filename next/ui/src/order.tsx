import { useEffect, useRef } from "react";
import { Icon } from "./art.tsx";
import { time } from "./format.ts";
import type { Confirm, Draft, Message, State } from "./model.ts";
import { Status } from "./parts.tsx";

// 会話からの依頼の表示。下書き、登録の前の確認、受けた依頼、その結果。

export const orderKinds = [
  ["develop", "開発"],
  ["research", "調査"],
  ["document", "決定事項の文書化"],
] as const;
export const places = [
  ["repo", "リポジトリの文書（検証を通す課題にする）"],
  ["knowledge", "業務知識（このワークスペースの以後の仕事で参照する）"],
] as const;

export const kindOf = (d: Draft) => d.kind || "develop";
export const kindName = (d: Draft) => orderKinds.find(([k]) => k === kindOf(d))?.[1] || kindOf(d);
const placeName = (d: Draft) => places.find(([k]) => k === d.place)?.[1];
const bodyName: Record<string, string> = { develop: "内容", research: "調べること", document: "合意した内容" };
export const bodyLabel = (kind: string) => bodyName[kind] || "内容";

// その依頼で何が起きるか。送る前に示す。
export function effect(kind: string, place?: string): string {
  if (kind === "research") return "SV がリポジトリと記録を読んで調べ、根拠・未確認点・結果をこの会話に返します。ファイルは変えません。";
  if (kind !== "document") return "SV が着手し、実装・受入テスト・別モデルのレビューまで進めます。結果はこの会話にも返します。";
  if (place === "knowledge") return "合意と理由だけを、Flywheel が業務知識に残します。個人情報と会話のやり取りは残しません。";
  return "合意と理由だけを、検証を伴う通常の課題としてリポジトリの文書に反映します。仕事についての会話では、その仕事で任せた範囲に含まれなければ、始める前に尋ねます。";
}

export function Content({ d }: { d: Draft }) {
  const place = kindOf(d) === "document" ? placeName(d) || "まだ選んでいません" : "";
  const rows = [
    [bodyLabel(kindOf(d)), d.body],
    ["理由", d.reason],
    ["受入条件", d.acceptance],
    ["残す場所", place],
  ].filter(([, v]) => v);
  return (
    <div className="content">
      <strong>{d.title}</strong>
      {!!rows.length && (
        <dl>
          {rows.map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd className="pre">{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  );
}

const List = ({ title, items }: { title: string; items?: string[] }) =>
  items?.length ? (
    <div>
      <b>{title}</b>
      <ul>
        {items.map((x) => (
          <li key={x}>{x}</li>
        ))}
      </ul>
    </div>
  ) : null;

// 確かめた印。確かめている間に除外事項が変わったら、もう一度確認になるように、見た除外事項も送る。
export const sure = (c: Confirm) => ({ confirmed: true, checked: c.exclusions || "" });

export type Act = { go: () => void; edit: () => void; busy: boolean };

// Doubts は、登録の前の確認の見出しと、確かめること。出たことに気づけるように、そこまで動かして焦点を移す。
export function Doubts({ items }: { items: string[] }) {
  const ref = useRef<HTMLHeadingElement>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: 同じ内容をもう一度送って確認が返り直したときも、焦点を移す
  useEffect(() => {
    ref.current?.scrollIntoView({ block: "nearest" });
    ref.current?.focus();
  }, [items]);
  return (
    <>
      <h4 ref={ref} tabIndex={-1}>
        依頼の前に確認が必要です
      </h4>
      <p>まだ依頼していません。次の点を確かめてください。</p>
      <ul>
        {items.map((x) => (
          <li key={x} className="pre">
            {x}
          </li>
        ))}
      </ul>
    </>
  );
}

// Asking は、登録の前の確認。ここを通るまで、何も登録していない。
export function Asking({ c, go, edit, busy, drop, consult, drafts, pick }: Act & { c: Confirm; drop: () => void; consult?: () => void; drafts?: Message[]; pick?: (m: Message) => void }) {
  return (
    <section className="confirm stack" role="alertdialog" aria-label="依頼する前の確認">
      <Doubts items={c.doubts} />
      {!!drafts?.length && pick && (
        <div className="stack tight">
          <span className="sub">この会話の下書きのことなら、内容を確かめて、そのまま依頼できます。新しい順です。</span>
          {[...drafts].reverse().map((m, i) => m.draft && (
            <fieldset className="slip stack tight" key={m.id}>
              <legend className="sub">
                {i ? "" : "いちばん新しい下書き・"}
                {time(m.at)}・{kindName(m.draft)}
              </legend>
              <Content d={m.draft} />
              <List title="まだ決まっていないこと" items={m.draft.unclear} />
              <div className="actions">
                <button type="button" disabled={busy} onClick={() => pick(m)}>
                  下書き「{m.draft.title}」で依頼する
                </button>
              </div>
            </fieldset>
          ))}
        </div>
      )}
      <details open={!drafts?.length}>
        <summary>このまま依頼するときの内容（{kindName(c.order)}）</summary>
        <Content d={c.order} />
      </details>
      <div className="actions">
        <button type="button" className={drafts?.length ? "" : "primary"} disabled={busy || c.lacks} onClick={go}>
          確かめたので、この内容で依頼する
        </button>
        <button type="button" disabled={busy} onClick={edit}>
          {c.lacks ? "書き足して依頼" : "編集して依頼"}
        </button>
        {consult && (
          <button type="button" disabled={busy} onClick={consult}>
            相談に切り替える
          </button>
        )}
        <button type="button" className="link" onClick={drop}>
          やめる
        </button>
      </div>
    </section>
  );
}

// DraftCard は AI の下書き。依頼するのは、利用者がボタンを押したときだけ。
export function DraftCard({ d, ordered, open, usable, go, edit, busy }: Act & { d: Draft; ordered: boolean; open: boolean; usable: boolean }) {
  return (
    <details className="slip" open={open}>
      <summary>
        依頼の下書き（{kindName(d)}）: {d.title}
        {ordered && <Status value="done" text="依頼済み" />}
      </summary>
      <div className="stack tight">
        <Content d={d} />
        {d.unasked && <span className="sub">あなたの頼みではなく、AI が挙げた仕事です。</span>}
        {!ordered && <List title="まだ決まっていないこと" items={d.unclear} />}
        {!ordered && <span className="sub">まだ依頼していません。{effect(kindOf(d), d.place)}</span>}
        {!ordered && usable && (
          <div className="actions">
            <button type="button" className="primary" disabled={busy} onClick={go}>
              この内容で依頼する
            </button>
            <button type="button" disabled={busy} onClick={edit}>
              <Icon name="edit" size={15} />
              編集して依頼
            </button>
          </div>
        )}
      </div>
    </details>
  );
}

// OrderCard は、受けた依頼と、いまの様子。
export function OrderCard({ s, m, stop, busy }: { s: State; m: Message; stop: (run: string) => void; busy: boolean }) {
  const o = m.order;
  if (!o) return null;
  const run = s.activities.find((r) => r.id === o.runId);
  const issue = s.issues.find((i) => i.id === o.issueId);
  const request = s.requests.find((r) => r.id === o.requestId);
  const decision = s.decisions.find((d) => d.id === o.decisionId);
  const live = !!run && !run.endedAt;
  const it = run || issue || request;
  return (
    <div className="slip stack tight">
      <span>
        <b>{kindName(o)}を依頼しました</b> {decision?.status === "open" ? <Status value="open" text="あなたの判断待ち" /> : it && <Status value={it.status} />}
      </span>
      <details>
        <summary>登録した内容</summary>
        <Content d={o} />
      </details>
      {live && run.wait && <span className="sub">{run.wait}</span>}
      <div className="actions">
        {request && <a href={`#work/${request.id}`}>仕事を開く</a>}
        {decision?.status === "open" && <a href={`#inbox/${decision.id}`}>判断を開く</a>}
        {live && (
          <button type="button" disabled={busy} onClick={() => stop(run.id)}>
            この依頼を止める
          </button>
        )}
      </div>
    </div>
  );
}

// ReportCard は、依頼の結果の根拠と未確認点。結果の文章は、発言として上に出る。
export function ReportCard({ m, again, edit, busy }: { m: Message; again?: () => void; edit?: () => void; busy: boolean }) {
  const r = m.report;
  if (!r) return null;
  return (
    <div className="slip stack tight">
      <span>
        <b>依頼の結果</b> <Status value={r.status} />
      </span>
      <List title="根拠" items={r.basis} />
      <List title="未確認の点" items={r.unconfirmed} />
      {r.file && (
        <span>
          残した業務知識: <code>{r.file}</code>
        </span>
      )}
      {again && (
        <div className="actions">
          <button type="button" disabled={busy} onClick={again}>
            同じ内容でもう一度依頼する
          </button>
          <button type="button" disabled={busy} onClick={edit}>
            書き直して依頼
          </button>
        </div>
      )}
    </div>
  );
}
