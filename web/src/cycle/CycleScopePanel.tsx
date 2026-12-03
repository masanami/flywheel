import { useState } from "react";
import { api } from "../api/client.ts";
import type { ChallengeCard, CycleScope } from "../api/types.gen.ts";

export function CycleScopePanel({
  workspace,
  scope,
  challenges,
  running,
  onSaved,
}: {
  workspace: string;
  scope: CycleScope | null | undefined;
  challenges: ChallengeCard[] | undefined;
  running: boolean;
  onSaved: () => void;
}) {
  const [draft, setDraft] = useState<string[] | null>(null);
  const [saved, setSaved] = useState<{
    previous: CycleScope | null | undefined;
    value: CycleScope;
  } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const current = saved && saved.previous === scope ? saved.value : scope;
  const title = (id: string) =>
    challenges?.find((c) => c.id === id)?.title ?? id;
  const selection = draft ?? current?.selected ?? [];
  const change = async (clear: boolean) => {
    setBusy(true);
    setError("");
    try {
      const value = await api.setCycleScope(
        workspace,
        clear ? [] : selection,
        clear,
      );
      setSaved({ previous: scope, value });
      setDraft(null);
      onSaved();
    } catch (e) {
      setError(
        `保存できませんでした: ${String(e)}。保存済みの対象は変更していません。`,
      );
    } finally {
      setBusy(false);
    }
  };
  return (
    <section className="now-block" aria-labelledby="cycle-scope-title">
      <h3 id="cycle-scope-title">サイクルの対象</h3>
      {current ? (
        <>
          <p data-testid="cycle-scope-state">
            {current.selected.length > 0
              ? `絞り込み中：${current.selected.length}件`
              : "すべての課題"}
          </p>
          {current.selected.length > 0 && (
            <ul className="now-list">
              {current.selected.map((id) => (
                <li key={id}>
                  {id} {title(id)}（選択
                  {current.missing.includes(id) ? "・消失" : ""}）
                </li>
              ))}
              {current.descendants.map((id) => (
                <li key={id}>
                  {id} {title(id)}（自動追加）
                </li>
              ))}
              {current.waiting.map((w) => (
                <li key={`${w.challenge_id}:${w.dependency_id}`}>
                  {w.challenge_id} は範囲外の依存先 {w.dependency_id}{" "}
                  {title(w.dependency_id)} の完了・反映待ち
                </li>
              ))}
            </ul>
          )}
          <p className="now-hint">
            {running
              ? "変更は次の回りから適用されます。既存の実行は取り消しません。"
              : "保存した対象は次のサイクルにも適用されます。"}
          </p>
          <details>
            <summary>対象を選択・変更・解除</summary>
            {challenges ? (
              <fieldset disabled={busy} style={{ minWidth: 0 }}>
                <legend>進める課題を選択（複数可）</legend>
                {challenges.map((c) => (
                  <label
                    key={c.id}
                    style={{ display: "block", overflowWrap: "anywhere" }}
                  >
                    <input
                      type="checkbox"
                      checked={selection.includes(c.id)}
                      onChange={(e) =>
                        setDraft(
                          e.target.checked
                            ? [...selection, c.id]
                            : selection.filter((id) => id !== c.id),
                        )
                      }
                    />
                    {c.id} {c.title}
                  </label>
                ))}
                {selection
                  .filter((id) => !challenges.some((c) => c.id === id))
                  .map((id) => (
                    <label key={id} style={{ display: "block" }}>
                      <input
                        type="checkbox"
                        checked
                        onChange={() =>
                          setDraft(selection.filter((x) => x !== id))
                        }
                      />
                      {id}（消失）
                    </label>
                  ))}
                <button
                  type="button"
                  disabled={selection.length === 0}
                  onClick={() => void change(false)}
                >
                  絞り込みを保存
                </button>{" "}
                <button
                  type="button"
                  disabled={current.selected.length === 0}
                  onClick={() => void change(true)}
                >
                  絞り込みを解除
                </button>
              </fieldset>
            ) : (
              <p>課題一覧を読めません。</p>
            )}
            {error && <p role="alert">{error}</p>}
          </details>
        </>
      ) : (
        <p>対象設定を読み込めません。</p>
      )}
    </section>
  );
}
