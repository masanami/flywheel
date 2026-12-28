import { useState } from "react";
import { slotName } from "./format.ts";
import type { Ctx, Setup } from "./model.ts";
import { Dialog } from "./parts.tsx";

export function SettingsForm({ s, send, busy, close, setup }: Omit<Ctx, "consult"> & { close: () => void; setup: Setup | null }) {
  const [v, set] = useState({ ...s.settings, refs: s.settings.refs || [] });
  const [slots, setSlots] = useState(() => Object.fromEntries(s.slots.map((x) => [x.name, x.limit])));
  const auto = v.autoProposals || { paused: false, limit: 5 };
  const changed = s.slots.some((x) => slots[x.name] !== x.limit);
  async function save() {
    if (changed && !(await send({ action: "slots", slots }))) return;
    if (await send({ action: "settings", settings: { ...v, refs: v.refs.filter((r) => r.name || r.path) } })) close();
  }
  return (
    <Dialog title="設定" close={close}>
      <form className="stack" onSubmit={(e) => { e.preventDefault(); save(); }}>
        <fieldset>
          <legend>任せ方</legend>
          <label className="check">
            <input type="radio" name="mode" checked={v.mode === "auto"} onChange={() => set({ ...v, mode: "auto" })} />
            任せる（依頼の範囲で自律して進める）
          </label>
          <label className="check">
            <input type="radio" name="mode" checked={v.mode === "careful"} onChange={() => set({ ...v, mode: "careful" })} />
            控えめ（着手のたびに確かめる）
          </label>
        </fieldset>
        {v.autoProposals && (
          <fieldset>
            <legend>自動提案（SV が自分から挙げる、任せた範囲の外の課題）</legend>
            <label className="check">
              <input type="checkbox" checked={auto.paused} onChange={(e) => set({ ...v, autoProposals: { ...auto, paused: e.target.checked } })} />
              自動提案を休止する
            </label>
            <label>
              未回答の自動提案の上限（ワークスペース全体）
              <input type="number" required min="1" max="50" value={auto.limit || ""} onChange={(e) => set({ ...v, autoProposals: { ...auto, limit: Number(e.target.value) } })} />
            </label>
            <p className="sub">上限を下げても、いまある未回答は消えません。必要な判断、あなたが頼んだ提案、後で直す候補は対象外です。</p>
          </fieldset>
        )}
        <label className="check">
          <input type="checkbox" checked={!!v.chooseMethod} onChange={(e) => set({ ...v, chooseMethod: e.target.checked })} />
          <span>
            開発方法を、実績とベンチマークの結果から SV が選ぶ
            <span className="sub"> 依頼か課題で指定した方法を優先します。比べられる記録が足りないときは、既定の開発方法を使います。</span>
          </span>
        </label>
        <div className="pair">
          <label>
            既定の開発方法
            <select value={v.method} onChange={(e) => set({ ...v, method: e.target.value })}>
              {(setup?.methods || []).map((m) => (
                <option key={m.name} value={m.name}>
                  {m.title}
                </option>
              ))}
            </select>
          </label>
          <label>
            元にする枝
            <input required value={v.branch} onChange={(e) => set({ ...v, branch: e.target.value })} />
          </label>
        </div>
        <fieldset>
          <legend>参照する資料・リポジトリ（読むだけ）</legend>
          {v.refs.map((r, n) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: 並び替えない入力欄
            <div className="refrow" key={n}>
              <input aria-label="名前" placeholder="名前" value={r.name} onChange={(e) => set({ ...v, refs: v.refs.map((x, i) => (i === n ? { ...x, name: e.target.value } : x)) })} />
              <input aria-label="場所" placeholder="/絶対パス" value={r.path} onChange={(e) => set({ ...v, refs: v.refs.map((x, i) => (i === n ? { ...x, path: e.target.value } : x)) })} />
              <button type="button" onClick={() => set({ ...v, refs: v.refs.filter((_, i) => i !== n) })}>
                外す
              </button>
            </div>
          ))}
          <button type="button" className="link" onClick={() => set({ ...v, refs: [...v.refs, { name: "", path: "" }] })}>
            参照を追加
          </button>
          {setup && <p className="sub">知識の置き場 {setup.knowledge} の Markdown も参照に加わります。</p>}
        </fieldset>
        <details>
          <summary>検査と実行枠</summary>
          <div className="stack">
            <label>
              出荷の検証で動かす製品の回帰テスト（フル検査）
              <input value={v.fullCheck} placeholder="例: make test" onChange={(e) => set({ ...v, fullCheck: e.target.value })} />
            </label>
            {v.integration === "latest" && (
              <label>
                Latest に入れる前の軽量検査
                <input value={v.lightCheck || ""} placeholder="例: make build unit" onChange={(e) => set({ ...v, lightCheck: e.target.value })} />
                <span className="sub">短く終わる検査を選びます。空の間は、提出された変更を統合せずに待たせます。</span>
              </label>
            )}
            <label className="check">
              <input type="checkbox" checked={v.checkNetwork} onChange={(e) => set({ ...v, checkNetwork: e.target.checked })} />
              検査に外部への通信を許す
            </label>
            {!s.workspace.confined && (
              <label className="check">
                <input type="checkbox" checked={v.allowUnconfined} onChange={(e) => set({ ...v, allowUnconfined: e.target.checked })} />
                この PC では検査を隔離できないことを承知で動かす
              </label>
            )}
            <div className="pair">
              {s.slots.map((x) => (
                <label key={x.name}>
                  {slotName(x.name)}
                  <input type="number" min="1" max="32" value={slots[x.name] ?? x.limit} onChange={(e) => setSlots({ ...slots, [x.name]: Number(e.target.value) })} />
                </label>
              ))}
            </div>
            {s.unknown?.includes("slots") && <p className="note">実行枠の設定を読めないため、いまは変えられません。</p>}
            {setup && <p className="sub">実行枠は {setup.fleet} を使うワークスペースの間で共有します。</p>}
          </div>
        </details>
        <details>
          <summary>接続と安全の範囲</summary>
          <div className="stack">
            <p className="sub">
              編集先の控え元: {s.workspace.repo}
              <br />
              保存先: {s.workspace.dir}
            </p>
            {setup?.problems.map((p) => (
              <p className="note" key={p}>
                {p}
              </p>
            ))}
            {setup?.harnesses.map((h) => (
              <div key={h.name}>
                <strong>{{ claude: "Claude Code", codex: "Codex", demo: "試験用の代役" }[h.name] || h.name}</strong>
                <span className="sub">　{h.ready || "起動できます"}</span>
                {!!h.enforced?.length && <p className="sub">仕組みで制限: {h.enforced.join("、")}</p>}
                {!!h.notEnforced?.length && <p className="sub">指示だけで、強制できない: {h.notEnforced.join("、")}</p>}
              </div>
            ))}
          </div>
        </details>
        <div className="actions">
          <button type="submit" className="primary" disabled={busy}>
            保存
          </button>
        </div>
      </form>
    </Dialog>
  );
}
