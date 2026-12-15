import { type FormEvent, type ReactNode, useState } from "react";
import { api } from "../../api/client.ts";
import { ApiError } from "../../api/error.ts";
import type {
  SettingsResponse,
  SettingsUpdateRequest,
  SettingsUpdateResponse,
} from "../../api/types.gen.ts";
import { BUTTON_LABELS } from "../../labels.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { errorMessage } from "../../parts/errorMessage.ts";
import {
  AMOUNT_INVALID_TEXT,
  AUTONOMY_DESCRIPTIONS,
  AUTONOMY_HEADING,
  AUTONOMY_LABELS,
  AUTONOMY_MODES,
  AUTO_CYCLE_HEADING,
  AUTO_CYCLE_LABELS,
  type AutonomyMode,
  COMMIT_FAILED_TEXT,
  COMMIT_IGNORED_TEXT,
  CONFLICT_TEXT,
  CYCLE_BUDGET_LABEL,
  EDIT_EFFECT_NOTE,
  MAX_RUN_BUDGET_LABEL,
  RELOAD_LABEL,
  SAVED_TEXT,
} from "./words.ts";

type Changes = Omit<SettingsUpdateRequest, "expected_version">;

function savedText(r: SettingsUpdateResponse): string {
  if (r.commit.outcome === "failed")
    return `${COMMIT_FAILED_TEXT}: ${r.commit.detail ?? ""}`;
  if (r.commit.outcome === "ignored") return COMMIT_IGNORED_TEXT;
  return SAVED_TEXT;
}

// 表示と編集を切り替える枠。節の見出し（heading）を持ち、「編集」は見出しの横に置く（試作 v8 の .v3-sec-head）。版は「編集」を押した時点の値を持ち、その後に画面が読み直されても差し替えない
// （別の経路の変更を、古い入力で上書きしないため）。
function EditBlock<T>({
  agentName,
  name,
  data,
  reload,
  initial,
  changes,
  heading,
  view,
  fields,
}: {
  agentName: string;
  name: string;
  heading: ReactNode;
  data: SettingsResponse;
  reload: () => void;
  initial: (data: SettingsResponse) => T;
  // 変えた欄だけを返す。入力が数でなければ null。
  changes: (draft: T, base: T) => Changes | null;
  view: ReactNode;
  fields: (draft: T, set: (next: T) => void) => ReactNode;
}) {
  const [edit, setEdit] = useState<{
    base: T;
    draft: T;
    version: string;
  } | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<{
    text: string;
    conflict: boolean;
  } | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const close = () => {
    setEdit(null);
    setError(null);
  };

  const save = async (e: FormEvent) => {
    e.preventDefault();
    if (!edit) return;
    const diff = changes(edit.draft, edit.base);
    if (diff === null) {
      setError({ text: AMOUNT_INVALID_TEXT, conflict: false });
      return;
    }
    if (Object.keys(diff).length === 0) {
      close();
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const res = await api.settingsUpdate(agentName, {
        ...diff,
        expected_version: edit.version,
      });
      setNotice(savedText(res));
      close();
      reload();
    } catch (err) {
      const conflict = err instanceof ApiError && err.code === "conflict";
      setError({
        text: conflict ? CONFLICT_TEXT : errorMessage(err),
        conflict,
      });
    } finally {
      setBusy(false);
    }
  };

  if (!edit) {
    return (
      <div data-testid={`settings-block-${name}`}>
        <div className="settings-sec-head">
          {heading}
          <button
            type="button"
            className="small-button"
            onClick={() => {
              const base = initial(data);
              setNotice(null);
              setEdit({ base, draft: base, version: data.version });
            }}
          >
            {BUTTON_LABELS.edit.edit}
          </button>
        </div>
        {view}
        {notice ? (
          <output className="settings-notice" data-testid="settings-notice">
            {notice}
          </output>
        ) : null}
      </div>
    );
  }
  return (
    <form data-testid={`settings-block-${name}`} onSubmit={save} noValidate>
      <div className="settings-sec-head">{heading}</div>
      {fields(edit.draft, (draft) => setEdit({ ...edit, draft }))}
      <p className="hint">{EDIT_EFFECT_NOTE}</p>
      {error ? <ErrorText error={error.text} testId="settings-error" /> : null}
      {error?.conflict ? (
        <button
          type="button"
          className="settings-button"
          onClick={() => {
            close();
            reload();
          }}
        >
          {RELOAD_LABEL}
        </button>
      ) : (
        <button type="submit" className="settings-button" disabled={busy}>
          {BUTTON_LABELS.edit.save}
        </button>
      )}
      <button
        type="button"
        className="settings-button"
        disabled={busy}
        onClick={close}
      >
        {BUTTON_LABELS.edit.cancel}
      </button>
    </form>
  );
}

type Budgets = { cycle: string; maxRun: string };

function budgetChanges(draft: Budgets, base: Budgets): Changes | null {
  const out: Changes = {};
  for (const [key, field] of [
    ["cycle", "cycle_budget_usd"],
    ["maxRun", "max_run_budget_usd"],
  ] as const) {
    if (draft[key].trim() === base[key]) continue;
    const n = Number(draft[key].trim());
    if (draft[key].trim() === "" || !Number.isFinite(n)) return null;
    out[field] = n;
  }
  return out;
}

export function BudgetEditor(props: {
  agentName: string;
  data: SettingsResponse;
  reload: () => void;
  heading: ReactNode;
  view: ReactNode;
}) {
  return (
    <EditBlock<Budgets>
      {...props}
      name="budgets"
      initial={(d) => ({
        cycle: String(d.cycle_budget.usd),
        maxRun: String(d.max_run_budget.usd),
      })}
      changes={budgetChanges}
      fields={(draft, set) => (
        <>
          <label className="settings-field">
            {CYCLE_BUDGET_LABEL}（USD）
            <input
              inputMode="decimal"
              value={draft.cycle}
              onChange={(e) => set({ ...draft, cycle: e.target.value })}
            />
          </label>
          <label className="settings-field">
            {MAX_RUN_BUDGET_LABEL}（USD）
            <input
              inputMode="decimal"
              value={draft.maxRun}
              onChange={(e) => set({ ...draft, maxRun: e.target.value })}
            />
          </label>
        </>
      )}
    />
  );
}

export function AutoCycleEditor(props: {
  agentName: string;
  data: SettingsResponse;
  reload: () => void;
  heading: ReactNode;
  view: ReactNode;
}) {
  return (
    <EditBlock<boolean>
      {...props}
      name="auto"
      initial={(d) => d.auto_cycle.enabled}
      changes={(draft, base) => (draft === base ? {} : { auto_cycle: draft })}
      fields={(draft, set) => (
        <label className="settings-field">
          {AUTO_CYCLE_HEADING}
          <select
            value={draft ? "on" : "off"}
            onChange={(e) => set(e.target.value === "on")}
          >
            <option value="on">{AUTO_CYCLE_LABELS.on}</option>
            <option value="off">{AUTO_CYCLE_LABELS.off}</option>
          </select>
        </label>
      )}
    />
  );
}

function asMode(v: string): AutonomyMode {
  return (AUTONOMY_MODES as readonly string[]).includes(v)
    ? (v as AutonomyMode)
    : "standard";
}

export function AutonomyEditor(props: {
  agentName: string;
  data: SettingsResponse;
  reload: () => void;
  heading: ReactNode;
  view: ReactNode;
}) {
  return (
    <EditBlock<AutonomyMode>
      {...props}
      name="autonomy"
      initial={(d) => asMode(d.autonomy.value)}
      changes={(draft, base) => (draft === base ? {} : { autonomy: draft })}
      fields={(draft, set) => (
        <fieldset className="settings-field">
          <legend>{AUTONOMY_HEADING}</legend>
          {AUTONOMY_MODES.map((m) => (
            <label key={m} className="settings-radio">
              <input
                type="radio"
                name="autonomy"
                value={m}
                checked={draft === m}
                onChange={() => set(m)}
              />
              {AUTONOMY_LABELS[m]}
              <small className="hint">{AUTONOMY_DESCRIPTIONS[m]}</small>
            </label>
          ))}
        </fieldset>
      )}
    />
  );
}
