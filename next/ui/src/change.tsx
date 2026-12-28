import { lines } from "./diff.ts";
import type { Change, Ctx, Message } from "./model.ts";
import { Status } from "./parts.tsx";
import { Diff } from "./run.tsx";

const kinds = (c: Change) => (c.remove ? "整理" : c.fresh ? "追加" : "変更");
const states: Record<string, [string, string]> = { open: ["open", "採否は未定"], adopted: ["done", "採用済み"], declined: ["declined", "見送り"] };

function effect(c: Change): string {
  if (c.path.startsWith("methods/"))
    return c.remove
      ? "採用すると、この開発方法を選べなくします（内容は保存先に残します）。始まっている仕事とベンチマークは、始めたときの版のまま続きます。"
      : "採用すると、この開発方法は新しい版になり、次に始める仕事から使われます。始まっている仕事とベンチマークは、始めたときの版のまま続きます。";
  return "採用すると業務知識が変わり、次に始める仕事から参照されます。始まっている仕事は、始めたときの内容のまま続きます。";
}

// ChangeCard は、改善の相談で AI が示した変更案。採用するまで、設定もファイルも変わらない。
export function ChangeCard({ m, c, send, busy }: { m: Message; c: Change } & Pick<Ctx, "send" | "busy">) {
  const [value, text] = states[c.status] || ["unknown", c.status];
  return (
    <section className="candidate" aria-label={`${kinds(c)}案 ${c.path}`}>
      <div className="spread">
        <strong>{kinds(c)}案</strong>
        <Status value={value} text={text} />
      </div>
      <code>{c.path}</code>
      <p className="pre">{c.reason}</p>
      {!(c.remove && c.path.startsWith("methods/")) && (
        <details open={c.status === "open"}>
          <summary>いまの内容との差分</summary>
          <Diff text={lines(c.before || "", c.body)} />
        </details>
      )}
      {c.status === "open" && (
        <>
          <p className="sub">{effect(c)}</p>
          <div className="actions">
            <button type="button" className="primary" disabled={busy} onClick={() => send({ action: "change-adopt", id: m.id })}>
              採用する
            </button>
            <button type="button" disabled={busy} onClick={() => send({ action: "change-decline", id: m.id })}>
              見送る
            </button>
          </div>
        </>
      )}
    </section>
  );
}
