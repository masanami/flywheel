import { useState } from "react";
import { api } from "../../api/client.ts";
import type { FlowListResponse } from "../../api/types.gen.ts";
import type { LiveState } from "../../live/useLive.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import type { Query, Route } from "../../shell/route.ts";
import { type ScreenData, useTargetLoad } from "../../shell/useScreenData.ts";
import { BeforeStartTab } from "./BeforeStartTab.tsx";
import { BenchTab } from "./BenchTab.tsx";
import { CompareTab } from "./CompareTab.tsx";
import { FlowDetailTab } from "./FlowDetailTab.tsx";
import { FlowList } from "./FlowList.tsx";
import { FlowTree } from "./FlowTree.tsx";
import { type CopyControl, CopyNoticeView, useFlowCopy } from "./copy.tsx";
import { groupFlows } from "./model.ts";
import {
  DETAIL_EMPTY_TEXT,
  EVAL_KINDS,
  EVAL_LABELS,
  EVAL_QUERY_KEY,
  type EvalKind,
  FLOWS_LEAD,
  FLOWS_TITLE,
  FLOW_TABS,
  type FlowTab,
  type FlowView,
  LIST_NOTE,
  PIN_NOTE,
  TAB_LABELS,
  VIEW_LABELS,
} from "./words.ts";

// 開いているタブ。フローを選んでいれば「詳細」。選んでいなければ問い合わせ（?tab=）で、無ければ「一覧」。
function tabOf(flow: string | undefined, query: Query | undefined): FlowTab {
  if (flow !== undefined) return "detail";
  const t = query?.tab;
  return t === "detail" || t === "compare" || t === "bench" ? t : "list";
}

// 「実績」の中の切り替え。「着手まで」のときだけ問い合わせに残す（知らない値・無いときは「実装」）。
function evalKindOf(query: Query | undefined): EvalKind {
  return query?.[EVAL_QUERY_KEY] === "before-start"
    ? "before-start"
    : "implement";
}

// 上のタブ「実績」の中身。「着手まで」「実装」の切り替えと、選んだほうの画面。「実装」は実装のフローの実績の表（CompareTab）をそのまま出す。
function EvalPanel({
  agentName,
  flows,
  kind,
  go,
}: {
  agentName: string;
  flows: ScreenData<FlowListResponse>;
  kind: EvalKind;
  go: (r: Route, opts?: { replace?: boolean }) => void;
}) {
  const choose = (next: EvalKind) => {
    if (next === kind) return;
    go(
      {
        kind: "agent",
        name: agentName,
        screen: "flows",
        query: {
          tab: "compare",
          ...(next === "before-start" ? { [EVAL_QUERY_KEY]: next } : {}),
        },
      },
      { replace: true },
    );
  };
  return (
    <>
      <div className="flow-seg" data-testid="eval-switch">
        {EVAL_KINDS.map((k) => (
          <button
            key={k}
            type="button"
            aria-pressed={kind === k}
            onClick={() => choose(k)}
          >
            {EVAL_LABELS[k]}
          </button>
        ))}
      </div>
      {kind === "before-start" ? (
        <BeforeStartTab agentName={agentName} />
      ) : (
        <CompareTab agentName={agentName} flows={flows} />
      )}
    </>
  );
}

// フローの画面。タブは「一覧 / 詳細 / 実績 / ベンチマーク」。フローを選ぶドロップダウンは置かない（一覧か系統樹の名前を押して詳細へ入る）。
export function FlowsScreen({
  live,
  agentName,
  go,
  query,
  flow,
}: {
  live: LiveState;
  agentName: string;
  go: (r: Route, opts?: { replace?: boolean }) => void;
  query?: Query;
  flow?: string;
}) {
  // 定義の一覧は、読むたびに全定義を読んで検査する重い読み取り。ストアの変化の通し番号（live.revision）では読み直さない
  // （定義はストアの変化では変わらない。通し番号のたびに読み直すと、読み取りが更新の間隔より長いとき、結果が捨てられ続けて読み込み中のままになる）。
  // 読むのは、エージェントごとに 1 回（画面が裏に回っている間は読まず、表に戻ったとき）。
  // 複製の後は、読み直しの合図（reloads）を進めて読み直す（いまの一覧は残したまま、新しい行を足す）。
  const [reloads, setReloads] = useState(0);
  const result = useTargetLoad(
    agentName,
    String(reloads),
    (signal) => api.flows(agentName, signal),
    true,
  );
  const { control, notice } = useFlowCopy(agentName, () =>
    setReloads((n) => n + 1),
  );
  const tab = tabOf(flow, query);
  const view: FlowView = query?.view === "tree" ? "tree" : "table";
  const open = (next: FlowTab) => {
    if (next === tab) return;
    go({
      kind: "agent",
      name: agentName,
      screen: "flows",
      ...(next === "list" ? {} : { query: { tab: next } }),
    });
  };
  const setView = (next: FlowView) =>
    go(
      {
        kind: "agent",
        name: agentName,
        screen: "flows",
        ...(next === "tree" ? { query: { view: "tree" } } : {}),
      },
      { replace: true },
    );
  return (
    <section
      className="flows-screen"
      aria-labelledby="screen-title"
      data-testid="flows-screen"
    >
      <h2 id="screen-title">{FLOWS_TITLE}</h2>
      <p className="screen-lead" data-testid="flows-lead">
        {FLOWS_LEAD}
      </p>
      <div className="flow-tabs" role="tablist" aria-label="フローの画面">
        {FLOW_TABS.map((t) => (
          <button
            key={t}
            type="button"
            role="tab"
            id={`flow-tab-${t}`}
            aria-selected={tab === t}
            aria-controls="flow-panel"
            onClick={() => open(t)}
          >
            {TAB_LABELS[t]}
          </button>
        ))}
      </div>
      {notice === null ? null : (
        <CopyNoticeView notice={notice} agentName={agentName} />
      )}
      <div
        id="flow-panel"
        role="tabpanel"
        aria-labelledby={`flow-tab-${tab}`}
        data-testid="flow-panel"
        data-tab={tab}
      >
        <FlowsPanel
          tab={tab}
          flow={flow}
          sub={query?.sub}
          view={view}
          setView={setView}
          agentName={agentName}
          result={result}
          copy={control}
          query={query}
          go={go}
        />
      </div>
    </section>
  );
}

// タブの中身。「ベンチマーク」は題材の組・進み具合・成績。上の「実績」は実績の表。「詳細」はフローを選ぶまで促す文。
function FlowsPanel({
  tab,
  flow,
  sub,
  view,
  setView,
  agentName,
  result,
  copy,
  query,
  go,
}: {
  tab: FlowTab;
  flow: string | undefined;
  sub: string | undefined;
  view: FlowView;
  setView: (v: FlowView) => void;
  agentName: string;
  result: ScreenData<FlowListResponse>;
  copy: CopyControl;
  query?: Query;
  go: (r: Route, opts?: { replace?: boolean }) => void;
}) {
  if (tab === "compare")
    return (
      <EvalPanel
        agentName={agentName}
        flows={result}
        kind={evalKindOf(query)}
        go={go}
      />
    );
  if (tab === "bench") return <BenchTab agentName={agentName} flows={result} />;
  if (tab === "detail" && flow === undefined)
    return <p data-testid="flow-detail-empty">{DETAIL_EMPTY_TEXT}</p>;
  // 詳細は、フロー 1 つの定義を API から読むので、一覧の読み取りを待たない。
  if (tab === "detail" && flow !== undefined)
    return (
      <FlowDetailTab
        agentName={agentName}
        flow={flow}
        copy={copy}
        initialTab={sub === "bench" ? "bench" : "def"}
        query={query}
        go={go}
      />
    );
  if (result.state === "loading") return <Loading />;
  if (result.state === "error")
    return <ErrorText error={result.error} testId="flows-error" />;
  return (
    <>
      <div className="flow-seg" data-testid="flow-view-switch">
        {(Object.keys(VIEW_LABELS) as FlowView[]).map((v) => (
          <button
            key={v}
            type="button"
            aria-pressed={view === v}
            onClick={() => setView(v)}
          >
            {VIEW_LABELS[v]}
          </button>
        ))}
      </div>
      {view === "tree" ? (
        <FlowTree flows={result.data.flows} agentName={agentName} />
      ) : (
        <FlowList
          groups={groupFlows(result.data)}
          agentName={agentName}
          copy={copy}
        />
      )}
      <p className="screen-note" data-testid="flow-list-note">
        {LIST_NOTE}
        <small data-testid="flow-pin-note">{PIN_NOTE}</small>
      </p>
    </>
  );
}
