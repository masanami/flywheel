import { type FormEvent, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { ProvisionalDecisionWithStatus } from "../api/types.gen.ts";
import {
  ALTERNATIVES_LABEL,
  BASIS_LABEL,
  CORRECT_CANCEL_LABEL,
  CORRECT_LABEL,
  CORRECT_SUBMITTING_LABEL,
  CORRECT_SUBMIT_LABEL,
  CORRECT_TEXT_LABEL,
  DECISION_LABEL,
  NO_ALTERNATIVES_TEXT,
  NO_BASIS_TEXT,
  NO_REASON_TEXT,
  QUESTIONS_LABEL,
  REASON_LABEL,
  outcomeText,
} from "../screens/decisions/words.ts";
import { hrefOf } from "../shell/route.ts";
import { ErrorText } from "./ErrorText.tsx";
import { OpenToggle } from "./OpenToggle.tsx";

// 仮決め 1 件の行（「任せた判断」の一覧と、後の完了確認の箱が共有する部品。仕様 §10）。
// 見出しは要約 1 行。開くと理由・ほかの案・問いと決めたことの全文・根拠。理由やほかの案の記録が無ければ、その旨を示す。
// 「直す」を押すと直しの文の欄が出る。書きかけの文（draft）は呼び出し側が持ち、断られても消さない。

// 仮決めの中身（開いたときに見せる部分）。記録だけのものの中身にも使う。
export function DecisionDetails({
  d,
}: {
  d: ProvisionalDecisionWithStatus;
}) {
  return (
    <div className="decision-details" data-testid="decision-details">
      <p data-testid="decision-reason">
        <strong>{REASON_LABEL}</strong>
        <br />
        {d.reason.trim() === "" ? NO_REASON_TEXT : d.reason}
      </p>
      <div data-testid="decision-alternatives">
        <strong>{ALTERNATIVES_LABEL}</strong>
        {d.alternatives.length === 0 ? (
          <p>{NO_ALTERNATIVES_TEXT}</p>
        ) : (
          <ul>
            {d.alternatives.map((a, i) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: 記録した並びで、順は変わらない
              <li key={i}>{a}</li>
            ))}
          </ul>
        )}
      </div>
      <div data-testid="decision-questions">
        <strong>{QUESTIONS_LABEL}</strong>
        <ul>
          {d.questions.map((q, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: 記録した並びで、順は変わらない
            <li key={i} className="decision-text">
              {q}
            </li>
          ))}
        </ul>
      </div>
      <p data-testid="decision-decision" className="decision-text">
        <strong>{DECISION_LABEL}</strong>
        <br />
        {d.decision}
      </p>
      <div data-testid="decision-basis">
        <strong>{BASIS_LABEL}</strong>
        {d.basis.length === 0 ? (
          <p>{NO_BASIS_TEXT}</p>
        ) : (
          <ul>
            {d.basis.map((b, i) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: 記録した並びで、順は変わらない
              <li key={i}>
                {b.path}（{b.locator}）
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}

export function DecisionRow({
  d,
  workspace,
  draft,
  onDraft,
  onCorrected,
  onStale,
  readOnly = false,
}: {
  d: ProvisionalDecisionWithStatus;
  workspace: string;
  // 直しの文。null は欄を閉じている。
  draft: string | null;
  onDraft: (id: string, text: string | null) => void;
  // 直せた。直した後の要素（結果を行に示す）。
  onCorrected: (d: ProvisionalDecisionWithStatus) => void;
  // 409 で断られた。呼び出し側が読み直す（自動ではやり直さない）。
  onStale: (id: string) => void;
  // 記録だけのもの: 「直す」を置かない。
  readOnly?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const corrected = d.status === "corrected";

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (draft === null || draft.trim() === "" || busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api.provisionalCorrect(workspace, d.id, {
        text: draft,
      });
      onDraft(d.id, null);
      onCorrected(res.provisional_decision);
    } catch (err) {
      // 断られた理由を行に出し、書いた文は残す。409 は読み直す（自動ではやり直さない）。
      setError(err);
      if (err instanceof ApiError && err.status === 409) onStale(d.id);
    } finally {
      setBusy(false);
    }
  };

  return (
    <li
      className="decision-row"
      data-testid="decision-row"
      data-decision-id={d.id}
    >
      <div className="decision-head">
        <span className="decision-summary" data-testid="decision-summary">
          {d.summary}
        </span>
        <OpenToggle
          open={open}
          onToggle={() => setOpen((v) => !v)}
          aria-label={`${d.id} の中身`}
        />
        {!readOnly && !corrected ? (
          <button
            type="button"
            className="decision-correct"
            aria-expanded={draft !== null}
            disabled={busy}
            onClick={() => onDraft(d.id, draft === null ? "" : null)}
          >
            {draft === null ? CORRECT_LABEL : CORRECT_CANCEL_LABEL}
          </button>
        ) : null}
      </div>
      {open ? <DecisionDetails d={d} /> : null}
      {corrected ? (
        <p className="decision-outcome" data-testid="decision-outcome">
          {outcomeText(d.correction_effect, d.correction_challenge_id)}
          {d.correction_effect === "new_challenge" &&
          d.correction_challenge_id !== null ? (
            <>
              {" "}
              <a
                href={hrefOf({
                  kind: "challenge",
                  name: workspace,
                  id: d.correction_challenge_id,
                  view: "tree",
                })}
              >
                {d.correction_challenge_id} を開く
              </a>
            </>
          ) : null}
        </p>
      ) : null}
      {!readOnly && !corrected && draft !== null ? (
        <form className="decision-form" onSubmit={submit}>
          <label>
            {CORRECT_TEXT_LABEL}
            <textarea
              rows={3}
              value={draft}
              readOnly={busy}
              onChange={(e) => onDraft(d.id, e.target.value)}
            />
          </label>
          <button type="submit" disabled={busy || draft.trim() === ""}>
            {busy ? CORRECT_SUBMITTING_LABEL : CORRECT_SUBMIT_LABEL}
          </button>
        </form>
      ) : null}
      {error !== null ? (
        <ErrorText error={error} testId="decision-error" />
      ) : null}
    </li>
  );
}
