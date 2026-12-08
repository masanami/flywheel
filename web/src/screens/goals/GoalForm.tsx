import { useState } from "react";
import { api } from "../../api/client.ts";
import { ApiError } from "../../api/error.ts";
import type { Goal } from "../../api/types.gen.ts";
import { RELOAD_TEXT } from "../../labels.ts";
import { RejectControl } from "../../parts/RejectControl.tsx";
import { errorMessage } from "../../parts/errorMessage.ts";
import {
  GOALS_CANCEL_LABEL,
  GOALS_CONFLICT_TEXT,
  GOALS_DUE_FORMAT_TEXT,
  GOALS_DUE_LABEL,
  GOALS_DUE_PLACEHOLDER,
  GOALS_SAVE_FAILED,
  GOALS_SAVE_LABEL,
  GOALS_STATEMENT_EMPTY_TEXT,
  GOALS_STATEMENT_LABEL,
  GOALS_WITHDRAW_CONFIRM_LABEL,
  GOALS_WITHDRAW_LABEL,
  GOALS_WITHDRAW_REASON,
  GOALS_WITHDRAW_REASON_LABEL,
} from "./words.ts";

const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

// 目標を足す（goal が無いとき）・直す・取り下げる（「取り下げ」で理由の欄を開き、「取り下げる」で確定する）フォーム。保存に失敗しても入力は残し、理由を出す。
// 直すときは、開いた時点の目標の updated_at を版として送る（別の経路で先に変わっていれば 409 で上書きしない）。
export function GoalForm({
  workspace,
  goal,
  onDone,
  onCancel,
}: {
  workspace: string;
  goal: Goal | null;
  onDone: () => void;
  onCancel: () => void;
}) {
  const [statement, setStatement] = useState(goal?.statement ?? "");
  const [due, setDue] = useState(goal?.due_date ?? "");
  const [busy, setBusy] = useState(false);
  const [withdrawing, setWithdrawing] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const run = async (act: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await act();
      onDone();
    } catch (e) {
      if (e instanceof ApiError && e.status === 409)
        setError(GOALS_CONFLICT_TEXT);
      else if (
        e instanceof ApiError &&
        (e.status === 403 || e.code === "forbidden_origin")
      )
        setError(RELOAD_TEXT);
      else if (e instanceof ApiError && e.status === 400)
        setError(GOALS_SAVE_FAILED);
      else setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };

  const save = () => {
    const s = statement.trim();
    const d = due.trim();
    if (s === "") return setError(GOALS_STATEMENT_EMPTY_TEXT);
    if (d !== "" && !DATE_RE.test(d)) return setError(GOALS_DUE_FORMAT_TEXT);
    void run(() =>
      goal === null
        ? api.goalAdd(workspace, { statement: s, due_date: d })
        : api.goalEdit(workspace, goal.id, {
            statement: s,
            due_date: d,
            expected_updated_at: goal.updated_at,
          }),
    );
  };

  return (
    <form
      className="goals-form"
      data-testid="goals-form"
      onSubmit={(e) => {
        e.preventDefault();
        if (!busy) save();
      }}
    >
      <label>
        {GOALS_STATEMENT_LABEL}
        <input
          type="text"
          value={statement}
          disabled={busy}
          onChange={(e) => setStatement(e.target.value)}
        />
      </label>
      <label>
        {GOALS_DUE_LABEL}
        <input
          type="text"
          value={due}
          placeholder={GOALS_DUE_PLACEHOLDER}
          disabled={busy}
          onChange={(e) => setDue(e.target.value)}
        />
      </label>
      {error === null ? null : (
        <p
          role="alert"
          className="goals-form-error"
          data-testid="goals-form-error"
        >
          {error}
        </p>
      )}
      <div className="goals-form-actions">
        <button type="submit" className="primary" disabled={busy}>
          {GOALS_SAVE_LABEL}
        </button>
        <button type="button" disabled={busy} onClick={onCancel}>
          {GOALS_CANCEL_LABEL}
        </button>
        {goal === null || withdrawing ? null : (
          <button
            type="button"
            disabled={busy}
            onClick={() => setWithdrawing(true)}
          >
            {GOALS_WITHDRAW_LABEL}
          </button>
        )}
      </div>
      {goal === null || !withdrawing ? null : (
        <RejectControl
          label={GOALS_WITHDRAW_CONFIRM_LABEL}
          reasonLabel={GOALS_WITHDRAW_REASON_LABEL}
          reasonOptional
          busy={busy}
          testId="goals-withdraw"
          onReject={(reason) =>
            void run(() =>
              api.goalWithdraw(workspace, goal.id, {
                reason:
                  reason.trim() === "" ? GOALS_WITHDRAW_REASON : reason.trim(),
                expected_updated_at: goal.updated_at,
              }),
            )
          }
        />
      )}
    </form>
  );
}
