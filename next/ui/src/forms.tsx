import { useState } from "react";
import { type Editing, workOf } from "./conversation.ts";
import type { Confirm as Asked, Ctx, DelegationT, Draft, Method, Request, Result, State } from "./model.ts";
import { bodyLabel, Doubts, effect, orderKinds, places, sure } from "./order.tsx";
import { Dialog } from "./parts.tsx";

type Scope = { scope: string; exclusions: string; protected: string; tokenLimit: string; ask: boolean; method: string };
const fromDelegation = (d?: DelegationT | null): Scope => ({
  scope: d?.scope || "issue",
  exclusions: d?.exclusions || "",
  protected: (d?.protected || []).join("\n"),
  tokenLimit: d?.tokenLimit ? String(d.tokenLimit) : "",
  ask: d?.ask || false,
  method: d?.method || "",
});
const scopeBody = (v: Scope) => ({
  scope: v.scope,
  exclusions: v.exclusions,
  protected: v.protected.split("\n").map((x) => x.trim()).filter(Boolean),
  tokenLimit: Number(v.tokenLimit) || 0,
  ask: v.ask,
  method: v.method,
});

function ScopeFields({ v, set, methods, s }: { v: Scope; set: (v: Scope) => void; methods: Method[]; s: State }) {
  return (
    <>
      <fieldset>
        <legend>任せる範囲</legend>
        <label className="check">
          <input type="radio" name="scope" checked={v.scope === "issue"} onChange={() => set({ ...v, scope: "issue" })} />
          この依頼の課題だけ（次の課題は提案して待つ）
        </label>
        <label className="check">
          <input type="radio" name="scope" checked={v.scope === "request"} onChange={() => set({ ...v, scope: "request" })} />
          達成に必要な追加の課題も進めてよい（5 件まで。除外事項を書くと、追加は始める前に尋ねます）
        </label>
      </fieldset>
      <label>
        しないこと・除外事項
        <textarea rows={2} value={v.exclusions} placeholder="例: 公開 API の形は変えない" onChange={(e) => set({ ...v, exclusions: e.target.value })} />
      </label>
      <label>
        変更させない場所（1 行に 1 つ。提出のたびに照合します）
        <textarea rows={2} value={v.protected} placeholder={"db/**\n*.lock"} onChange={(e) => set({ ...v, protected: e.target.value })} />
      </label>
      <div className="pair">
        <label>
          トークンの上限
          <input type="number" min="0" inputMode="numeric" value={v.tokenLimit} placeholder="上限なし" onChange={(e) => set({ ...v, tokenLimit: e.target.value })} />
        </label>
        <label>
          開発方法
          <select value={v.method} onChange={(e) => set({ ...v, method: e.target.value })}>
            <option value="">{s.settings.chooseMethod ? "SV が選ぶ（情報が足りなければ既定）" : "既定の方法"}</option>
            {methods.map((m) => (
              <option key={m.name} value={m.name}>
                {m.title}
              </option>
            ))}
          </select>
        </label>
      </div>
      <label className="check">
        <input type="checkbox" checked={v.ask} onChange={(e) => set({ ...v, ask: e.target.checked })} />
        着手の前に、もう一度確かめる
      </label>
    </>
  );
}

export function Compose({ s, register, busy, close, editing, methods }: Pick<Ctx, "s" | "busy"> & { register: (body: Record<string, unknown>, e?: Editing) => Promise<Result | undefined>; close: () => void; editing?: Editing; methods: Method[] }) {
  const [d, setDraft] = useState<Draft>({ kind: "develop", title: "", body: "", acceptance: "", ...editing?.draft });
  const [plan, setPlan] = useState(false);
  const [depends, setDepends] = useState("");
  const [v, set] = useState(fromDelegation());
  const [asked, ask] = useState<Asked>();
  const kind = d.kind || "develop";
  const write = (x: Partial<Draft>) => {
    setDraft({ ...d, ...x });
    ask(undefined); // 内容を変えたら、確認からやり直す
  };
  const { title, body, acceptance = "", reason = "", place = "" } = d;
  const repo = kind === "document" && place !== "knowledge";
  // 仕事についての会話から頼む文書は、その仕事の委譲に従う。効かない指定の欄は出さない。
  const work = repo && editing ? workOf(s, editing.on) : undefined;
  const scoped = kind === "develop" || (repo && !work);
  async function go(action: "delegate" | "record") {
    const common = { title, body, acceptance };
    const how = { plan: kind === "develop" && plan, dependsOn: kind !== "develop" || plan ? "" : depends, ...scopeBody(v) };
    if (action === "delegate" && editing) {
      const order = { kind, title, body, acceptance: kind === "document" && !repo ? "" : acceptance, ...(kind === "document" ? { reason, place } : {}) };
      const r = await register({ action: "order", order, ...(scoped ? how : {}), ...(asked ? sure(asked) : {}) }, editing);
      if (r?.confirm) {
        setDraft({ ...d, ...r.confirm.order }); // 個人情報を除いたなら、除いた後の内容を確かめてもらう
        ask(r.confirm);
      } else if (r) close();
      return;
    }
    const r = await register(action === "record" ? { action, ...common, plan } : { action, ...common, ...how });
    if (r) {
      close();
      location.hash = `#work/${r.requestId || r.id}`;
    }
  }
  const issues = s.issues.filter((i) => i.status !== "withdrawn");
  const ready = title.trim() && (kind !== "document" || (body.trim() && reason.trim() && place));
  return (
    <Dialog title={editing ? "編集して依頼" : "仕事を依頼"} close={close}>
      <form className="stack" onSubmit={(e) => { e.preventDefault(); go("delegate"); }}>
        {editing && (
          <label>
            依頼の種類
            <select value={kind} onChange={(e) => write({ kind: e.target.value })}>
              {orderKinds.map(([k, name]) => (
                <option key={k} value={k}>
                  {name}
                </option>
              ))}
            </select>
          </label>
        )}
        <label>
          {kind === "develop" ? "何を実現したいですか？" : "題名"}
          <input autoFocus required value={title} placeholder={kind === "develop" ? "例: 10 件ちょうどの注文が拒否される不具合を直して" : ""} onChange={(e) => write({ title: e.target.value })} />
        </label>
        <label>
          {kind === "develop" ? "背景や条件（任意）" : bodyLabel(kind)}
          <textarea rows={4} value={body} onChange={(e) => write({ body: e.target.value })} />
        </label>
        {kind === "document" && (
          <>
            <label>
              そう決めた理由
              <textarea rows={2} value={reason} onChange={(e) => write({ reason: e.target.value })} />
            </label>
            <fieldset>
              <legend>残す場所</legend>
              {places.map(([k, name]) => (
                <label className="check" key={k}>
                  <input type="radio" name="place" checked={place === k} onChange={() => write({ place: k })} />
                  {name}
                </label>
              ))}
            </fieldset>
          </>
        )}
        {kind === "develop" && (
          <fieldset>
            <legend>大きさ</legend>
            <label className="check">
              <input type="radio" name="plan" checked={!plan} onChange={() => setPlan(false)} />
              1 つの課題として、すぐに始める
            </label>
            <label className="check">
              <input type="radio" name="plan" checked={plan} onChange={() => setPlan(true)} />
              大きな要求なので、課題に分けて一部から始める
            </label>
          </fieldset>
        )}
        {(kind !== "document" || repo) && (
          <details open={!!editing?.draft.acceptance}>
            <summary>確かめ方{scoped ? "・任せる範囲" : ""}を指定</summary>
            <div className="stack">
              <label>
                {kind === "research" ? "受入条件（何が分かれば終わりか）" : "受入条件（何が観測できれば完了か）"}
                <textarea rows={2} value={acceptance} onChange={(e) => write({ acceptance: e.target.value })} />
              </label>
              {kind === "develop" && !plan && issues.length > 0 && (
                <label>
                  先に終える課題
                  <select value={depends} onChange={(e) => setDepends(e.target.value)}>
                    <option value="">なし</option>
                    {[...issues].reverse().map((i) => (
                      <option key={i.id} value={i.id}>
                        {i.title}（{i.id}）
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {scoped && <ScopeFields v={v} set={set} methods={methods} s={s} />}
            </div>
          </details>
        )}
        {work && (
          <p className="note">
            {work.status === "declined"
              ? `見送った仕事「${work.title}」の会話です。その除外事項と変更させない場所を引き継いだ新しい仕事にし、着手の前に尋ねます。`
              : `仕事「${work.title}」で任せた範囲に従います。範囲に含まれなければ、始める前に尋ねます。範囲や着手前の確認は、仕事の画面で変えられます。`}
          </p>
        )}
        <p className="sub">
          {kind === "develop" ? "任せると、実装・受入テスト・別モデルのレビューまで進めます。元のリポジトリへの反映や公開は行いません。" : effect(kind, place)}
          {scoped && (s.settings.mode === "careful" || v.ask) && " 着手の前に確認が届きます。"}
          {s.settings.paused && " いまは全体を停止しているため、再開するまで始まりません。"}
        </p>
        {asked && (
          <div className="note" role="alertdialog" aria-label="依頼する前の確認">
            <Doubts items={asked.doubts} />
          </div>
        )}
        <div className="actions">
          {kind === "develop" && (
            <button type="button" disabled={busy || !title.trim()} onClick={() => go("record")}>
              記録だけする
            </button>
          )}
          <button type="submit" className="primary" disabled={busy || !ready || asked?.lacks}>
            {asked ? "確かめたので依頼する" : editing ? "この内容で依頼する" : "任せる"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

export function ScopeForm({ s, r, send, busy, close, methods }: Omit<Ctx, "consult"> & { r: Request; close: () => void; methods: Method[] }) {
  const [v, set] = useState(fromDelegation(r.delegation));
  const first = !r.delegation;
  return (
    <Dialog title={first ? "この仕事を任せる" : "任せる範囲を変更"} close={close}>
      <form
        className="stack"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await send({ action: first ? "delegate" : "scope", id: r.id, ...scopeBody(v) })) close();
        }}
      >
        <ScopeFields v={v} set={set} methods={methods} s={s} />
        {!first && <p className="note">進行中の処理はいったん止まり、新しい範囲で続きから進みます。変更前の範囲で得た合否は使いません。開発方法とトークンの上限だけを変えたときは止めません。開発方法は、これから着手する課題から使います。</p>}
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            {first ? "任せる" : "範囲を変更"}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

export function Confirm({ title, text, go, busy, close }: { title: string; text: string; go: () => Promise<unknown>; busy: boolean; close: () => void }) {
  return (
    <Dialog title={title} close={close}>
      <div className="stack">
        <p className="pre">{text}</p>
        <div className="actions">
          <button type="button" onClick={close}>
            やめる
          </button>
          <button type="button" className="primary" disabled={busy} onClick={async () => { if (await go()) close(); }}>
            {title}
          </button>
        </div>
      </div>
    </Dialog>
  );
}

export const methodTitle = (methods: Method[], name: string, s: State) =>
  name ? methods.find((m) => m.name === name)?.title || name : `${s.settings.chooseMethod ? "SV が選ぶ。情報が足りなければ既定" : "既定"}（${methods.find((m) => m.name === s.settings.method)?.title || s.settings.method}）`;
