import { useState } from "react";
import { api } from "../api/client.ts";
import type { IssueLifecycle } from "../api/types.gen.ts";
import { safeHref } from "../safeHref.ts";
import { ErrorText } from "./ErrorText.tsx";
import { errorMessage } from "./errorMessage.ts";

const stateLabels: Record<string, string> = {
  pending: "待機中",
  creating: "作成結果の照合中",
  retrying: "照合後の再試行待ち",
  commenting: "コメント結果の照合中",
  commented: "コメント済み",
  done: "完了",
  skipped: "見送り",
};

export function IssueLifecycleView({
  agentName,
  status,
  onChanged,
}: {
  agentName: string;
  status: IssueLifecycle;
  onChanged?: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [updated, setUpdated] = useState<{
    from: IssueLifecycle;
    result: IssueLifecycle | null;
  } | null>(null);
  const current = (updated?.from === status ? updated.result : null) ?? status;
  const href = safeHref(current.url);
  async function retry() {
    setBusy(true);
    setError("");
    try {
      const result = await api.closeIssue(agentName, status.target);
      setUpdated({ from: status, result });
      onChanged?.();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <section aria-label="Issue の作成とクローズ">
      <h3>Issue: {current.title}</h3>
      <p>
        {href ? (
          <a href={href} target="_blank" rel="noopener noreferrer">
            {current.url}
          </a>
        ) : (
          current.repo
        )}
      </p>
      {current.create_state && (
        <p>
          作成: {stateLabels[current.create_state] ?? current.create_state}{" "}
          {current.create_error}{" "}
          {current.create_failures > 0
            ? `(${current.create_failures} 回失敗)`
            : ""}
        </p>
      )}
      <p>
        クローズ: {stateLabels[current.close_state] ?? current.close_state}{" "}
        {current.close_error}{" "}
        {current.close_failures > 0 ? `(${current.close_failures} 回失敗)` : ""}
      </p>
      {current.close_failures > 0 && (
        <button type="button" disabled={busy} onClick={retry}>
          クローズを再試行
        </button>
      )}
      {error && <ErrorText error={error} />}
    </section>
  );
}
