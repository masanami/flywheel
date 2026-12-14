import type {
  FlowDetailResponse,
  FlowDetailStep,
} from "../../api/types.gen.ts";
import {
  type Draft,
  budgetValue,
  budgetWritable,
  hasBudget,
  hasPromptText,
  hasTimeout,
  limitUsers,
  limitValue,
  loopNamesOf,
  promptUsers,
  promptValue,
  setBudget,
  setLimit,
  setPrompt,
  setStepTimeout,
  timeoutValue,
  timeoutWritable,
} from "./editModel.ts";
import {
  BUDGET_NOTE,
  LIMIT_ROWS,
  LOOP_UNIT,
  NO_VALUE_TEXT,
  PROMPT_EDIT_LABEL,
  SHARED_LIMIT_TEXT,
  SHARED_PROMPT_TEXT,
  UNWRITTEN_TEXT,
} from "./words.ts";

// 編集の状態の右の欄で使う材料。手元の直し（draft）と、直したときの呼び出し。
export interface EditCtx {
  detail: FlowDetailResponse;
  draft: Draft;
  onChange: (next: Draft) => void;
}

// 同じものを使うステップの名前（2 つ以上のときだけ出す。直すと全部に効く）。
export function SharedUsers({
  label,
  users,
  testId,
}: {
  label: string;
  users: string[];
  testId: string;
}) {
  if (users.length < 2) return null;
  return (
    <small className="flow-shared" data-testid={testId}>
      {label}:{" "}
      {users.map((u, i) => (
        <span key={u}>
          {i > 0 ? "、" : ""}
          <code>{u}</code>
        </span>
      ))}
    </small>
  );
}

// プロンプトの欄（編集の状態）。そのフローのフォルダーのファイルの中身を直す。パスは直せない。
export function PromptEditor({
  step,
  edit,
}: {
  step: FlowDetailStep;
  edit: EditCtx;
}) {
  if (!hasPromptText(step)) return null;
  return (
    <>
      <textarea
        className="flow-prompt-input"
        data-testid="flow-step-prompt-input"
        aria-label={PROMPT_EDIT_LABEL}
        rows={12}
        value={promptValue(edit.detail, edit.draft, step)}
        onChange={(ev) =>
          edit.onChange(
            setPrompt(edit.detail, edit.draft, step, ev.target.value),
          )
        }
      />
      <SharedUsers
        label={SHARED_PROMPT_TEXT}
        users={promptUsers(edit.detail, step)}
        testId="flow-step-prompt-users"
      />
    </>
  );
}

// 上限の欄（編集の状態）。そのステップの種類が持つ上限だけを欄にする（llm は予算と時間、command は時間だけ、ほかは欄なし）。
// 遷移が limit: を持つステップには、種類によらず回数の欄を出す。
export function LimitsEditor({
  step,
  edit,
}: {
  step: FlowDetailStep;
  edit: EditCtx;
}) {
  const loops = loopNamesOf(step);
  const budget = hasBudget(step);
  const timeout = hasTimeout(step);
  return (
    <>
      <ul>
        {budget ? (
          <li>
            <label>
              {LIMIT_ROWS.budget}（USD）:{" "}
              <input
                type="text"
                inputMode="decimal"
                data-testid="flow-step-budget-input"
                disabled={!budgetWritable(step)}
                value={budgetValue(edit.draft, step)}
                onChange={(ev) =>
                  edit.onChange(setBudget(edit.draft, step, ev.target.value))
                }
              />
            </label>
            {budgetWritable(step) ? null : (
              <small data-testid="flow-step-unwritten">{UNWRITTEN_TEXT}</small>
            )}
          </li>
        ) : null}
        {timeout ? (
          <li>
            <label>
              {LIMIT_ROWS.timeout}:{" "}
              <input
                type="text"
                data-testid="flow-step-timeout-input"
                disabled={!timeoutWritable(step)}
                value={timeoutValue(edit.draft, step)}
                onChange={(ev) =>
                  edit.onChange(
                    setStepTimeout(edit.draft, step, ev.target.value),
                  )
                }
              />
            </label>
            {timeoutWritable(step) ? null : (
              <small data-testid="flow-step-unwritten">{UNWRITTEN_TEXT}</small>
            )}
          </li>
        ) : null}
        {loops.map((name) => (
          <li key={name} data-limit={name}>
            <label>
              {LIMIT_ROWS.loops}（<code>{name}</code>）:{" "}
              <input
                type="text"
                inputMode="numeric"
                data-testid="flow-step-loop-input"
                value={limitValue(edit.detail, edit.draft, name)}
                onChange={(ev) =>
                  edit.onChange(
                    setLimit(edit.detail, edit.draft, name, ev.target.value),
                  )
                }
              />
            </label>{" "}
            {LOOP_UNIT}
            <SharedUsers
              label={SHARED_LIMIT_TEXT}
              users={limitUsers(edit.detail, name)}
              testId="flow-step-limit-users"
            />
          </li>
        ))}
        {!budget && !timeout && loops.length === 0 ? (
          <li data-testid="flow-step-limits-none">{NO_VALUE_TEXT}</li>
        ) : null}
      </ul>
      <small className="flow-budget-note" data-testid="flow-budget-note">
        {BUDGET_NOTE}
      </small>
    </>
  );
}
