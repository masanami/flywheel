import type {
  FlowDetailResponse,
  FlowDetailStep,
} from "../../api/types.gen.ts";
import type { FlowCheck } from "../../api/types.gen.ts";
import {
  type EditCtx,
  LimitsEditor,
  PromptEditor,
  SharedUsers,
} from "./StepEdit.tsx";
import {
  categoryOf,
  isConditional,
  loopLimitsOf,
  routesOf,
  stopsOf,
} from "./detailModel.ts";
import { dirtySteps, promptUsers } from "./editModel.ts";
import {
  BUDGET_NOTE,
  CATEGORY_LABELS,
  CHECK_FAILED_TEXT,
  CHECK_PASS_TEXT,
  CHECK_ROUTE_TEXT,
  CHECK_TITLE,
  CHECK_UNREADABLE_TEXT,
  CONDITIONAL_LABEL,
  DIRTY_MARK,
  DIRTY_STEP_TEXT,
  GATE_NONE_TEXT,
  GATE_SUFFIX_EXHAUSTED,
  LIMIT_ROWS,
  LOCKED_EXPLAIN_LINES,
  LOCKED_EXPLAIN_TITLE,
  LOCKED_LABEL,
  LOCK_MARK,
  NO_SUBAGENT_TEXT,
  NO_VALUE_TEXT,
  PROMPT_UNREADABLE_TEXT,
  SHARED_PROMPT_TEXT,
  STEP_HINT,
  STEP_LOCKED_TEXT,
  STEP_ROWS,
  SUBAGENT_COPY_TEXT,
  SUBAGENT_NOTE,
  SUBAGENT_SOURCE_TEXT,
  budgetText,
  errorsText,
  problemWhere,
  promptOriginText,
  uncheckedText,
} from "./words.ts";

// 右の欄: ステップの中身。押したステップが無いときは促す文。
export function StepPanel({
  step,
  edit,
  detail: detailForShared,
}: {
  step: FlowDetailStep | null;
  // 共有のプロンプトを使うステップの名前を見るだけの状態でも出すために、詳細を渡す。
  detail?: FlowDetailResponse;
  // 編集の状態のときだけ渡す（プロンプトと上限が欄になる）。
  edit?: EditCtx;
}) {
  if (step === null)
    return (
      <p className="flow-step-hint" data-testid="flow-step-hint">
        {STEP_HINT}
      </p>
    );
  const category = categoryOf(step.kind);
  const loops = loopLimitsOf(step);
  const stops = stopsOf(step);
  const routes = routesOf(step);
  const dirty = edit ? dirtySteps(edit.detail, edit.draft).has(step.id) : false;
  return (
    <section
      className="flow-step"
      data-testid="flow-step"
      data-step={step.id}
      aria-label={`ステップ ${step.id}`}
    >
      <h4 className="flow-step-name">
        <code>{step.id}</code>
        {step.locked ? (
          <span
            className="flow-badge lock"
            data-testid="flow-step-locked-badge"
          >
            {LOCK_MARK} {LOCKED_LABEL}
          </span>
        ) : null}
        {isConditional(step) ? (
          <span className="flow-badge cond" data-testid="flow-step-cond-badge">
            {CONDITIONAL_LABEL}
          </span>
        ) : null}
        {dirty ? (
          <span className="flow-badge dirty" data-testid="flow-step-dirty">
            {DIRTY_MARK} {DIRTY_STEP_TEXT}
          </span>
        ) : null}
      </h4>
      {step.description ? (
        <p className="flow-step-desc" data-testid="flow-step-desc">
          {step.description}
        </p>
      ) : null}
      {isConditional(step) ? (
        <p className="flow-step-cond" data-testid="flow-step-cond">
          {step.condition}
        </p>
      ) : null}
      {step.locked ? (
        <p className="flow-step-locked" data-testid="flow-step-locked">
          {STEP_LOCKED_TEXT}
        </p>
      ) : null}
      <dl className="flow-step-rows">
        <dt>{STEP_ROWS.kind}</dt>
        <dd data-testid="flow-step-kind">
          {CATEGORY_LABELS[category]}（<code>{step.kind}</code>）
        </dd>
        {step.prompt ? (
          <>
            <dt>{STEP_ROWS.prompt}</dt>
            <dd data-testid="flow-step-prompt">
              <span data-testid="flow-step-prompt-origin">
                出どころ: {promptOriginText(step.prompt.origin)}
              </span>{" "}
              <code className="flow-step-prompt-path">{step.prompt.path}</code>
              {step.prompt.text === null ? (
                <p className="flow-ng">{PROMPT_UNREADABLE_TEXT}</p>
              ) : edit ? (
                <PromptEditor step={step} edit={edit} />
              ) : (
                <>
                  <pre data-testid="flow-step-prompt-text">
                    {step.prompt.text}
                  </pre>
                  {detailForShared ? (
                    <SharedUsers
                      label={SHARED_PROMPT_TEXT}
                      users={promptUsers(detailForShared, step)}
                      testId="flow-step-prompt-users"
                    />
                  ) : null}
                </>
              )}
            </dd>
          </>
        ) : null}
        {step.subagents.length > 0 || step.prompt ? (
          <>
            <dt>{STEP_ROWS.subagents}</dt>
            <dd data-testid="flow-step-subagents">
              {step.subagents.length === 0 ? (
                NO_SUBAGENT_TEXT
              ) : (
                <ul>
                  {step.subagents.map((a) => (
                    <li key={`${a.via}:${a.name}`} data-subagent={a.name}>
                      <code>{a.name}</code>{" "}
                      <span className="flow-badge sys">
                        {SUBAGENT_SOURCE_TEXT}
                      </span>
                      {a.copy_file ? (
                        <small
                          className="flow-subagent-copy"
                          data-testid="flow-subagent-copy"
                        >
                          {" "}
                          {SUBAGENT_COPY_TEXT}
                        </small>
                      ) : null}
                    </li>
                  ))}
                </ul>
              )}
              {step.subagents.length > 0 ? (
                <small className="flow-subagent-note">{SUBAGENT_NOTE}</small>
              ) : null}
            </dd>
          </>
        ) : null}
        <dt>{STEP_ROWS.limits}</dt>
        <dd data-testid="flow-step-limits">
          {edit ? (
            <LimitsEditor step={step} edit={edit} />
          ) : (
            <>
              <ul>
                <li>
                  {LIMIT_ROWS.budget}:{" "}
                  <span data-testid="flow-step-budget">
                    {budgetText(step.budget_usd)}
                  </span>
                </li>
                <li>
                  {LIMIT_ROWS.timeout}:{" "}
                  <span data-testid="flow-step-timeout">
                    {step.timeout ?? NO_VALUE_TEXT}
                  </span>
                </li>
                <li data-testid="flow-step-loops">
                  {LIMIT_ROWS.loops}:{" "}
                  {loops.length === 0
                    ? NO_VALUE_TEXT
                    : loops.map((l, i) => (
                        <span key={l.name} data-limit={l.name}>
                          {i > 0 ? "、" : ""}
                          <code>{l.name}</code>{" "}
                          {l.value === null ? NO_VALUE_TEXT : `${l.value} 回`}
                        </span>
                      ))}
                </li>
              </ul>
              <small
                className="flow-budget-note"
                data-testid="flow-budget-note"
              >
                {BUDGET_NOTE}
              </small>
            </>
          )}
        </dd>
        <dt>{STEP_ROWS.gate}</dt>
        <dd data-testid="flow-step-stops">
          {stops.length === 0 ? (
            GATE_NONE_TEXT
          ) : (
            <ul>
              {stops.map((s) => (
                <li
                  key={`${s.outcome}:${s.exhausted}:${s.reason}`}
                  data-outcome={s.outcome}
                >
                  <code>{s.outcome}</code>
                  {s.exhausted ? GATE_SUFFIX_EXHAUSTED : ""}
                  {s.reason ? ` → 失敗: ${s.reason}` : " → 失敗"}
                </li>
              ))}
            </ul>
          )}
        </dd>
        <dt>{STEP_ROWS.routes}</dt>
        <dd data-testid="flow-step-routes">
          {routes.length === 0 ? (
            NO_VALUE_TEXT
          ) : (
            <ul>
              {routes.map((r) => (
                <li key={`${r.outcome}:${r.text}`} data-outcome={r.outcome}>
                  <code>{r.outcome}</code> → {r.text}
                  {r.exhausted ? `／上限が尽きたら → ${r.exhausted}` : ""}
                </li>
              ))}
            </ul>
          )}
        </dd>
      </dl>
    </section>
  );
}

// 外せない線の説明（定義に依らず守られること）。
export function LockedExplain() {
  return (
    <section
      className="flow-locked-explain"
      data-testid="flow-locked-explain"
      aria-label={LOCKED_EXPLAIN_TITLE}
    >
      <h4>
        {LOCK_MARK} {LOCKED_EXPLAIN_TITLE}
      </h4>
      <ul>
        {LOCKED_EXPLAIN_LINES.map((l) => (
          <li key={l}>{l}</li>
        ))}
      </ul>
    </section>
  );
}

// 定義の検査の結果。誤りをファイルと行つきで並べる（行の無い誤りはファイルだけ）。
export function CheckResult({
  check,
  readable,
}: {
  check: FlowCheck;
  readable: boolean;
}) {
  return (
    <section
      className="flow-check"
      data-testid="flow-check-result"
      data-status={check.status}
      aria-label={CHECK_TITLE}
    >
      <h4>{CHECK_TITLE}</h4>
      <p className={check.status === "pass" ? "flow-ok" : "flow-ng"}>
        {check.status === "pass"
          ? CHECK_PASS_TEXT
          : check.status === "errors"
            ? errorsText(check)
            : uncheckedText(check)}
      </p>
      {check.problems.length > 0 ? (
        <ul data-testid="flow-check-problems">
          {check.problems.map((p, i) => (
            <li
              // 同じ文が続くことがあるので、並びの番号も鍵に入れる
              // biome-ignore lint/suspicious/noArrayIndexKey: 誤りの並びは変わらない
              key={i}
              data-testid="flow-check-problem"
            >
              <code data-testid="flow-check-where">
                {problemWhere(p.file, p.line)}
              </code>{" "}
              {p.message}
            </li>
          ))}
        </ul>
      ) : null}
      {check.status === "errors" ? (
        <p className="flow-check-unusable" data-testid="flow-check-unusable">
          {CHECK_FAILED_TEXT}
        </p>
      ) : null}
      {!readable ? (
        <p
          className="flow-check-unreadable"
          data-testid="flow-check-unreadable"
        >
          {CHECK_UNREADABLE_TEXT}
        </p>
      ) : null}
      <p className="flow-check-route" data-testid="flow-check-route">
        {CHECK_ROUTE_TEXT}
      </p>
    </section>
  );
}
