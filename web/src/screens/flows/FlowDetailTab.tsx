import {
  type Dispatch,
  type SetStateAction,
  useEffect,
  useRef,
  useState,
} from "react";
import { api } from "../../api/client.ts";
import { ApiError } from "../../api/error.ts";
import type {
  FlowDetailResponse,
  FlowListItem,
  FlowProblem,
  FlowSaveResponse,
} from "../../api/types.gen.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { type Query, type Route, hrefOf } from "../../shell/route.ts";
import { useTargetLoad } from "../../shell/useScreenData.ts";
import { BenchResultsTables } from "./BenchResultsTable.tsx";
import { FlowGraph, GraphLegend } from "./FlowGraph.tsx";
import { StatsTab } from "./StatsTab.tsx";
import type { EditCtx } from "./StepEdit.tsx";
import { CheckResult, LockedExplain, StepPanel } from "./StepPanel.tsx";
import { CopyButton, type CopyControl, SelectableGuide } from "./copy.tsx";
import {
  type Draft,
  changeRows,
  dirtySteps,
  emptyDraft,
  isDirty,
  isEditable,
  isSingleFile,
  reconcileDraft,
  subtractSent,
  toRequest,
} from "./editModel.ts";
import { recallDraft, rememberDraft, useLeaveGuard } from "./leaveGuard.ts";
import { DerivedText, SystemBadge, UsageText } from "./parts.tsx";
import {
  BACK_TO_LIST_TEXT,
  COPY_TO_EDIT_BUSY_LABEL,
  COPY_TO_EDIT_LABEL,
  DERIVED_LABEL,
  DETAIL_BENCH_NOT_RUNNABLE_TEXT,
  DETAIL_BENCH_NO_RESULTS_TEXT,
  DETAIL_BENCH_PURPOSE,
  DETAIL_NOT_FOUND_TEXT,
  DETAIL_TABS,
  DETAIL_TAB_LABELS,
  DISCARD_CONFIRM_TEXT,
  DRAFT_DROPPED_TEXT,
  type DetailTab,
  EDIT_DONE_LABEL,
  EDIT_TOGGLE_LABEL,
  NOT_SELECTED_TEXT,
  RELOAD_FAILED_TEXT,
  SAVED_NO_COMMIT_TEXT,
  SAVE_COMMIT_FAILED_TEXT,
  SAVE_COMMIT_IGNORED_TEXT,
  SAVE_COMMIT_NOT_GIT_TEXT,
  SAVE_CONFIRM_CANCEL,
  SAVE_CONFIRM_OK,
  SAVE_CONFIRM_TITLE,
  SAVE_CONFLICT_TEXT,
  SAVE_EFFECT_TEXT,
  SAVE_FAILED_TEXT,
  SAVE_LABEL,
  SAVE_PROMPT_CHANGED_TEXT,
  SAVE_REJECTED_TEXT,
  SAVE_UNCHANGED_TEXT,
  SAVING_LABEL,
  SINGLE_FILE_TEXT,
  SYSTEM_READONLY_TEXT,
  problemWhere,
  savedText,
  versionText,
} from "./words.ts";

// 「詳細」のタブ（フローを選んだとき）。URL（#/a/<名前>/flows/<内部の名前>）で選んだフローの詳細を、API から読む。
// 頭（戻る・表示名・札と使われ方・派生元）と、小さなタブ「定義 / 実績 / ベンチマーク」。保存のボタンは置かない（見るだけ）。
export function FlowDetailTab({
  agentName,
  flow,
  copy,
  initialTab = "def",
  query,
  go,
}: {
  agentName: string;
  flow: string;
  copy: CopyControl;
  initialTab?: DetailTab;
  // 「複製して直す」で開いたとき、?step=<ステップ>&edit=1 で、選んだステップと編集の状態を受け取る。
  query?: Query;
  go?: (r: Route, opts?: { replace?: boolean }) => void;
}) {
  // 保存の後は、読み直しの合図を進めて読み直す（いまの詳細は残したまま差し替える）。
  const [reloads, setReloads] = useState(0);
  // 詳細も、定義を読んで検査する重い読み取り。一覧と同じく、ストアの変化の通し番号では読み直さない。
  const result = useTargetLoad(
    `${agentName}/${flow}`,
    String(reloads),
    () => api.flowDetail(agentName, flow),
    true,
  );
  // 読み直し（409 の後など）が失敗しても、手元の直しを持つ画面を作り直さないよう、最後に読めた詳細を持つ。
  const good = useRef<{ key: string; data: FlowDetailResponse } | null>(null);
  const key = `${agentName}/${flow}`;
  if (result.state === "ready") good.current = { key, data: result.data };
  const stale =
    result.state === "error" && good.current?.key === key
      ? good.current.data
      : null;
  return (
    <div data-testid="flow-detail" data-flow={flow}>
      <a
        className="flow-back"
        href={hrefOf({ kind: "agent", name: agentName, screen: "flows" })}
        data-testid="flow-detail-back"
      >
        {BACK_TO_LIST_TEXT}
      </a>
      {stale !== null && result.state === "error" ? (
        <ErrorText
          error={result.error}
          label={RELOAD_FAILED_TEXT}
          testId="flow-detail-reload-error"
        />
      ) : null}
      {result.state === "loading" ? (
        <Loading />
      ) : stale !== null ? (
        <DetailBody
          key={flow}
          agentName={agentName}
          detail={stale}
          copy={copy}
          initialTab={initialTab}
          query={query}
          go={go}
          reload={() => setReloads((n) => n + 1)}
        />
      ) : result.state === "error" ? (
        result.error instanceof ApiError &&
        result.error.code === "not_found" ? (
          <p data-testid="flow-detail-missing">{DETAIL_NOT_FOUND_TEXT}</p>
        ) : (
          <ErrorText error={result.error} testId="flow-detail-error" />
        )
      ) : (
        <DetailBody
          key={flow}
          agentName={agentName}
          detail={result.data}
          copy={copy}
          initialTab={initialTab}
          query={query}
          go={go}
          reload={() => setReloads((n) => n + 1)}
        />
      )}
    </div>
  );
}

function DetailBody({
  agentName,
  detail,
  copy,
  initialTab,
  query,
  go,
  reload,
}: {
  agentName: string;
  detail: FlowDetailResponse;
  copy: CopyControl;
  initialTab: DetailTab;
  query?: Query;
  go?: (r: Route, opts?: { replace?: boolean }) => void;
  reload: () => void;
}) {
  const f = detail.flow;
  const [tab, setTab] = useState<DetailTab>(initialTab);
  const editable = isEditable(detail);
  const [selected, setSelected] = useState<string | null>(
    query?.step && detail.steps.some((s) => s.id === query.step)
      ? query.step
      : null,
  );
  const draftKey = `${agentName}/${f.name}`;
  // 別のフローへ移るのを取りやめて戻ったとき、置き場に残した直しを取り戻す。
  const recalled = editable ? recallDraft(draftKey) : null;
  const [editing, setEditing] = useState(
    recalled?.editing ?? (editable && query?.edit === "1"),
  );
  const [draft, setDraft] = useState<Draft>(recalled?.draft ?? emptyDraft());
  const [dropped, setDropped] = useState<string[]>([]);
  const dirty = isDirty(draft);
  useLeaveGuard(dirty);
  useEffect(() => {
    rememberDraft(draftKey, dirty ? { draft, editing } : null);
  }, [draftKey, dirty, draft, editing]);
  // 読み直した定義に合わせて直しを整える（プロンプトの指す先が変わったステップの直しは外して知らせる）。
  const draftRef = useRef(draft);
  draftRef.current = draft;
  useEffect(() => {
    const r = reconcileDraft(detail, draftRef.current);
    if (r.dropped.length === 0) return;
    setDropped(r.dropped);
    setDraft(r.draft);
  }, [detail]);
  const save = useFlowSave(agentName, detail, draft, setDraft, reload);
  const editCtx: EditCtx | undefined =
    editing && editable ? { detail, draft, onChange: setDraft } : undefined;
  const copyToEdit = () =>
    copy.copy(f.name, detail.flow_connectors, (r) =>
      go?.({
        kind: "agent",
        name: agentName,
        screen: "flows",
        flow: r.name,
        query: { edit: "1", ...(selected ? { step: selected } : {}) },
      }),
    );
  return (
    <>
      <header className="flow-detail-head" data-testid="flow-detail-head">
        <h3 data-testid="flow-detail-name">{f.display_name}</h3>
        <CopyButton
          flow={f}
          control={copy}
          connectors={detail.flow_connectors}
        />
        {editable ? (
          <>
            <button
              type="button"
              className="flow-edit-toggle"
              data-testid="flow-edit-toggle"
              aria-pressed={editing}
              onClick={() => {
                if (editing && dirty && !window.confirm(DISCARD_CONFIRM_TEXT))
                  return;
                if (editing) setDraft(emptyDraft());
                setEditing(!editing);
              }}
            >
              {editing ? EDIT_DONE_LABEL : EDIT_TOGGLE_LABEL}
            </button>
            {editing ? (
              <button
                type="button"
                className="flow-save-button"
                data-testid="flow-save"
                disabled={!dirty || save.state.kind === "saving"}
                onClick={save.ask}
              >
                {SAVE_LABEL}
              </button>
            ) : null}
          </>
        ) : f.copyable ? (
          <button
            type="button"
            className="flow-copy-to-edit"
            data-testid="flow-copy-to-edit"
            disabled={copy.busy !== null}
            onClick={copyToEdit}
          >
            {copy.busy === f.name
              ? COPY_TO_EDIT_BUSY_LABEL
              : COPY_TO_EDIT_LABEL}
          </button>
        ) : null}
        <span className="flow-detail-badges" data-testid="flow-detail-badges">
          {f.custom ? null : <SystemBadge />}{" "}
          <UsageText usage={f.usage} whenNone={null} />
        </span>
        <div className="flow-detail-derived" data-testid="flow-detail-derived">
          <span className="flow-detail-label">{DERIVED_LABEL}: </span>
          {f.derived === null && !f.custom ? (
            <span data-testid="flow-detail-version">
              {f.version ? versionText(f.version) : "—"}
            </span>
          ) : (
            <DerivedText derived={f.derived} agentName={agentName} linked />
          )}
        </div>
        {f.custom && f.usage.state === "none" ? (
          <div className="flow-detail-guide" data-testid="flow-detail-guide">
            <p className="hint" data-testid="flow-detail-not-selected">
              {NOT_SELECTED_TEXT}
            </p>
            <SelectableGuide
              flow={f.name}
              displayName={f.display_name}
              connectors={detail.flow_connectors}
            />
          </div>
        ) : null}
        {isSingleFile(detail) ? (
          <p
            className="flow-detail-single-file"
            data-testid="flow-detail-single-file"
          >
            {SINGLE_FILE_TEXT}
          </p>
        ) : null}
        {f.custom ? null : (
          <p
            className="flow-detail-readonly"
            data-testid="flow-detail-readonly"
          >
            {SYSTEM_READONLY_TEXT}
          </p>
        )}
      </header>
      {dropped.length > 0 ? (
        <p className="flow-ng" data-testid="flow-draft-dropped">
          {DRAFT_DROPPED_TEXT} {dropped.join("、")}
        </p>
      ) : null}
      <SaveArea save={save} detail={detail} draft={draft} />
      <div className="flow-subtabs" role="tablist" aria-label="詳細">
        {DETAIL_TABS.map((t) => (
          <button
            key={t}
            type="button"
            role="tab"
            id={`flow-subtab-${t}`}
            aria-selected={tab === t}
            aria-controls="flow-subpanel"
            onClick={() => setTab(t)}
          >
            {DETAIL_TAB_LABELS[t]}
          </button>
        ))}
      </div>
      <div
        id="flow-subpanel"
        role="tabpanel"
        aria-labelledby={`flow-subtab-${tab}`}
        data-testid="flow-subpanel"
        data-tab={tab}
      >
        {tab === "stats" ? (
          <StatsTab agentName={agentName} flow={f.name} />
        ) : tab === "bench" ? (
          <DetailBench agentName={agentName} flow={f} />
        ) : (
          <DefinitionTab
            detail={detail}
            selected={selected}
            onSelect={setSelected}
            edit={editCtx}
            dirty={dirtySteps(detail, draft)}
          />
        )}
      </div>
    </>
  );
}

// 「定義」: 左はグラフ、右はステップの中身・外せない線の説明・定義の検査の結果。
// 構文として読めない定義は、グラフを出さず検査の結果だけを出す。
function DefinitionTab({
  detail,
  selected,
  onSelect,
  edit,
  dirty,
}: {
  detail: FlowDetailResponse;
  selected: string | null;
  onSelect: (id: string) => void;
  edit?: EditCtx;
  dirty: ReadonlySet<string>;
}) {
  const step = detail.steps.find((s) => s.id === selected) ?? null;
  const showGraph = detail.readable && detail.steps.length > 0;
  return (
    <div className="flow-def" data-testid="flow-def">
      {showGraph ? (
        <div className="flow-def-left">
          <GraphLegend />
          <FlowGraph
            detail={detail}
            selected={selected}
            onSelect={onSelect}
            dirty={dirty}
          />
        </div>
      ) : null}
      <div className="flow-def-right">
        {showGraph ? (
          <StepPanel step={step} edit={edit} detail={detail} />
        ) : null}
        {showGraph ? <LockedExplain /> : null}
        <CheckResult check={detail.check} readable={detail.readable} />
      </div>
    </div>
  );
}

// 小さなタブ「ベンチマーク」: そのフローの成績の行を、題材の組と版ごとに出す。絞り込みは core（API の flow）が行う。
// 表は「ベンチマーク」のタブと同じ部品で、フローの列だけ省く（組と版は表の見出しに出る）。
function DetailBench({
  agentName,
  flow,
}: { agentName: string; flow: FlowListItem }) {
  const runnable = flow.purpose === DETAIL_BENCH_PURPOSE;
  const result = useTargetLoad(
    `${agentName}/${flow.name}`,
    "",
    () =>
      runnable
        ? api.benchmarkResults(agentName, { flow: flow.name })
        : Promise.resolve(null),
    true,
  );
  if (!runnable)
    return (
      <p data-testid="flow-detail-bench-not-runnable">
        {DETAIL_BENCH_NOT_RUNNABLE_TEXT}
      </p>
    );
  if (result.state === "loading") return <Loading />;
  if (result.state === "error")
    return <ErrorText error={result.error} testId="flow-detail-bench-error" />;
  const data = result.data;
  if (data === null || data.tables.length === 0)
    return (
      <p data-testid="flow-detail-bench-none">{DETAIL_BENCH_NO_RESULTS_TEXT}</p>
    );
  return (
    <div data-testid="flow-detail-bench">
      <BenchResultsTables
        agentName={agentName}
        tables={data.tables}
        note={data.note}
        known={new Map()}
        showFlow={false}
        onlyFlow={flow.name}
      />
    </div>
  );
}

// ---- 保存（確かめ → 送る → 結果・誤り） ----

type SaveState =
  | { kind: "idle" }
  | { kind: "confirm" }
  | { kind: "saving" }
  | { kind: "done"; result: FlowSaveResponse }
  | { kind: "rejected"; problems: FlowProblem[]; message: string }
  | { kind: "conflict" }
  | { kind: "failed"; error: unknown }
  | { kind: "invalid"; problem: string };

interface SaveControl {
  state: SaveState;
  ask: () => void;
  confirm: () => void;
  cancel: () => void;
  reload: () => void;
}

// 保存の操作。手元の直しは、成功して読み直した定義に反映されるまで消さず、失敗（検査・競合・通信）では必ず残す。
function useFlowSave(
  agentName: string,
  detail: FlowDetailResponse,
  draft: Draft,
  setDraft: Dispatch<SetStateAction<Draft>>,
  reload: () => void,
): SaveControl {
  const [state, setState] = useState<SaveState>({ kind: "idle" });
  // 保存した定義が読み直しで届いたら、送った分の直しを外す（それまでは直しを見せ続ける。送った後に打ち足した分は残す）。
  const [awaiting, setAwaiting] = useState<{
    version: string;
    sent: Draft;
  } | null>(null);
  useEffect(() => {
    if (awaiting !== null && detail.definition_version === awaiting.version) {
      setAwaiting(null);
      setDraft((cur) => subtractSent(cur, awaiting.sent));
    }
  }, [awaiting, detail.definition_version, setDraft]);
  const ask = () => {
    const body = toRequest(detail, draft);
    setState(
      body.ok
        ? { kind: "confirm" }
        : { kind: "invalid", problem: body.problem },
    );
  };
  const confirm = () => {
    const body = toRequest(detail, draft);
    if (!body.ok) return setState({ kind: "invalid", problem: body.problem });
    setState({ kind: "saving" });
    const sent = draft;
    api.flowSave(agentName, detail.flow.name, body.body).then(
      (result) => {
        setState({ kind: "done", result });
        if (result.version === detail.definition_version) {
          setDraft((cur) => subtractSent(cur, sent));
        } else {
          setAwaiting({ version: result.version, sent });
          reload();
        }
      },
      (error) => {
        if (error instanceof ApiError && error.code === "conflict")
          setState({ kind: "conflict" });
        else if (error instanceof ApiError && error.status === 409)
          setState({ kind: "conflict" });
        else if (error instanceof ApiError && error.problems.length > 0)
          setState({
            kind: "rejected",
            problems: error.problems,
            message: error.message,
          });
        else setState({ kind: "failed", error });
      },
    );
  };
  return {
    state,
    ask,
    confirm,
    cancel: () => setState({ kind: "idle" }),
    reload,
  };
}

// 保存の欄: 確かめ（変えた項目と効き方）・結果（コミットの先頭 7 文字）・検査の誤り（ファイル・行・文）。
function SaveArea({
  save,
  detail,
  draft,
}: {
  save: SaveControl;
  detail: FlowDetailResponse;
  draft: Draft;
}) {
  const s = save.state;
  if (s.kind === "idle") return null;
  return (
    <section
      className="flow-save-area"
      data-testid="flow-save-area"
      data-state={s.kind}
      aria-live="polite"
    >
      {s.kind === "confirm" || s.kind === "saving" ? (
        <div data-testid="flow-save-confirm">
          <h4>{SAVE_CONFIRM_TITLE}</h4>
          <ul data-testid="flow-save-changes">
            {changeRows(detail, draft).map((r) => (
              <li key={r.item} data-item={r.item}>
                <code>{r.item}</code>
                {r.item.endsWith(".prompt")
                  ? `: ${SAVE_PROMPT_CHANGED_TEXT}`
                  : `: ${r.before ?? "—"} → ${r.after ?? "—"}`}
              </li>
            ))}
          </ul>
          <p data-testid="flow-save-effect">{SAVE_EFFECT_TEXT}</p>
          <button
            type="button"
            data-testid="flow-save-confirm-ok"
            disabled={s.kind === "saving"}
            onClick={save.confirm}
          >
            {s.kind === "saving" ? SAVING_LABEL : SAVE_CONFIRM_OK}
          </button>{" "}
          <button
            type="button"
            data-testid="flow-save-confirm-cancel"
            disabled={s.kind === "saving"}
            onClick={save.cancel}
          >
            {SAVE_CONFIRM_CANCEL}
          </button>
        </div>
      ) : s.kind === "done" ? (
        <SaveDone result={s.result} />
      ) : s.kind === "rejected" ? (
        <div data-testid="flow-save-rejected">
          <p className="flow-ng">{SAVE_REJECTED_TEXT}</p>
          <ul data-testid="flow-save-problems">
            {s.problems.map((p, i) => (
              <li
                // 同じ文が続くことがあるので、並びの番号も鍵に入れる
                // biome-ignore lint/suspicious/noArrayIndexKey: 誤りの並びは変わらない
                key={i}
                data-testid="flow-save-problem"
              >
                <code data-testid="flow-save-where">
                  {problemWhere(p.file, p.line)}
                </code>{" "}
                {p.message}
              </li>
            ))}
          </ul>
        </div>
      ) : s.kind === "conflict" ? (
        <div data-testid="flow-save-conflict">
          <p className="flow-ng">{SAVE_CONFLICT_TEXT}</p>
          <button type="button" onClick={save.reload}>
            読み直す
          </button>
        </div>
      ) : s.kind === "invalid" ? (
        <p className="flow-ng" data-testid="flow-save-invalid">
          {s.problem}
        </p>
      ) : (
        <ErrorText
          error={s.error}
          label={SAVE_FAILED_TEXT}
          testId="flow-save-failed"
        />
      )}
    </section>
  );
}

function SaveDone({ result }: { result: FlowSaveResponse }) {
  const c = result.commit;
  const commit =
    c.outcome === "committed" && c.commit
      ? savedText(c.commit.slice(0, 7))
      : c.outcome === "failed"
        ? `${SAVE_COMMIT_FAILED_TEXT}${c.detail ? `（${c.detail}）` : ""}`
        : c.outcome === "ignored"
          ? SAVE_COMMIT_IGNORED_TEXT
          : c.outcome === "not_git"
            ? SAVE_COMMIT_NOT_GIT_TEXT
            : result.unchanged
              ? SAVE_UNCHANGED_TEXT
              : SAVED_NO_COMMIT_TEXT;
  return (
    <div data-testid="flow-save-done">
      <p
        className={
          c.outcome === "committed" || c.outcome === "unchanged"
            ? "flow-ok"
            : "flow-ng"
        }
        data-testid="flow-save-commit"
      >
        {commit}
      </p>
      {result.changes.length > 0 ? (
        <ul data-testid="flow-save-done-changes">
          {result.changes.map((ch) => (
            <li key={ch.item}>
              <code>{ch.item}</code>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}
