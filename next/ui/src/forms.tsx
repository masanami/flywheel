import { useState } from "react";
import type { Ctx, DelegationT, Draft, Method, Request, State } from "./model.ts";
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

function ScopeFields({ v, set, methods }: { v: Scope; set: (v: Scope) => void; methods: Method[] }) {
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
            <option value="">既定の方法</option>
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

export function Compose({ s, send, busy, close, draft, methods }: Omit<Ctx, "consult"> & { close: () => void; draft?: Draft; methods: Method[] }) {
  const [title, setTitle] = useState(draft?.title || "");
  const [body, setBody] = useState(draft?.body || "");
  const [acceptance, setAcceptance] = useState("");
  const [plan, setPlan] = useState(false);
  const [depends, setDepends] = useState("");
  const [v, set] = useState(fromDelegation());
  async function go(action: "delegate" | "record") {
    const common = { title, body, acceptance };
    const r = await send(action === "record" ? { action, ...common, plan } : { action, ...common, plan, dependsOn: plan ? "" : depends, ...scopeBody(v) });
    if (r) {
      close();
      location.hash = `#work/${r.requestId || r.id}`;
    }
  }
  const issues = s.issues.filter((i) => i.status !== "withdrawn");
  return (
    <Dialog title="仕事を依頼" close={close}>
      <form className="stack" onSubmit={(e) => { e.preventDefault(); go("delegate"); }}>
        <label>
          何を実現したいですか？
          <input autoFocus required value={title} placeholder="例: 10 件ちょうどの注文が拒否される不具合を直して" onChange={(e) => setTitle(e.target.value)} />
        </label>
        <label>
          背景や条件（任意）
          <textarea rows={4} value={body} onChange={(e) => setBody(e.target.value)} />
        </label>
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
        <details>
          <summary>確かめ方・任せる範囲を指定</summary>
          <div className="stack">
            <label>
              受入条件（何が観測できれば完了か）
              <textarea rows={2} value={acceptance} onChange={(e) => setAcceptance(e.target.value)} />
            </label>
            {!plan && issues.length > 0 && (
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
            <ScopeFields v={v} set={set} methods={methods} />
          </div>
        </details>
        <p className="sub">
          任せると、実装・受入テスト・別モデルのレビューまで進めます。元のリポジトリへの反映や公開は行いません。
          {(s.settings.mode === "careful" || v.ask) && " 着手の前に確認が届きます。"}
          {s.settings.paused && " いまは全体を停止しているため、再開するまで始まりません。"}
        </p>
        <div className="actions">
          <button type="button" disabled={busy || !title.trim()} onClick={() => go("record")}>
            記録だけする
          </button>
          <button type="submit" className="primary" disabled={busy || !title.trim()}>
            任せる
          </button>
        </div>
      </form>
    </Dialog>
  );
}

export function ScopeForm({ r, send, busy, close, methods }: Omit<Ctx, "consult"> & { r: Request; close: () => void; methods: Method[] }) {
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
        <ScopeFields v={v} set={set} methods={methods} />
        {!first && <p className="note">進行中の処理はいったん止まり、新しい範囲で続きから進みます。変更前の範囲で得た合否は使いません。</p>}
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
  name ? methods.find((m) => m.name === name)?.title || name : `既定（${methods.find((m) => m.name === s.settings.method)?.title || s.settings.method}）`;
