import { useState } from "react";
import { api } from "../../api/client.ts";
import { ApiError } from "../../api/error.ts";
import type { FlowDetailResponse } from "../../api/types.gen.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { hrefOf } from "../../shell/route.ts";
import { useTargetLoad } from "../../shell/useScreenData.ts";
import { FlowGraph, GraphLegend } from "./FlowGraph.tsx";
import { StatsTab } from "./StatsTab.tsx";
import { CheckResult, LockedExplain, StepPanel } from "./StepPanel.tsx";
import { CopyButton, type CopyControl, SelectableGuide } from "./copy.tsx";
import { DerivedText, SystemBadge, UsageText } from "./parts.tsx";
import {
  BACK_TO_LIST_TEXT,
  DERIVED_LABEL,
  DETAIL_BENCH_NONE_TEXT,
  DETAIL_NOT_FOUND_TEXT,
  DETAIL_TABS,
  DETAIL_TAB_LABELS,
  type DetailTab,
  NOT_SELECTED_TEXT,
  SYSTEM_READONLY_TEXT,
  versionText,
} from "./words.ts";

// 「詳細」のタブ（フローを選んだとき）。URL（#/a/<名前>/flows/<内部の名前>）で選んだフローの詳細を、API から読む。
// 頭（戻る・表示名・札と使われ方・派生元）と、小さなタブ「定義 / 実績 / ベンチマーク」。保存のボタンは置かない（見るだけ）。
export function FlowDetailTab({
  agentName,
  flow,
  copy,
  initialTab = "def",
}: {
  agentName: string;
  flow: string;
  copy: CopyControl;
  initialTab?: DetailTab;
}) {
  // 詳細も、定義を読んで検査する重い読み取り。一覧と同じく、ストアの変化の通し番号では読み直さない。
  const result = useTargetLoad(
    `${agentName}/${flow}`,
    "",
    () => api.flowDetail(agentName, flow),
    true,
  );
  return (
    <div data-testid="flow-detail" data-flow={flow}>
      <a
        className="flow-back"
        href={hrefOf({ kind: "agent", name: agentName, screen: "flows" })}
        data-testid="flow-detail-back"
      >
        {BACK_TO_LIST_TEXT}
      </a>
      {result.state === "loading" ? (
        <Loading />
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
}: {
  agentName: string;
  detail: FlowDetailResponse;
  copy: CopyControl;
  initialTab: DetailTab;
}) {
  const f = detail.flow;
  const [tab, setTab] = useState<DetailTab>(initialTab);
  return (
    <>
      <header className="flow-detail-head" data-testid="flow-detail-head">
        <h3 data-testid="flow-detail-name">{f.display_name}</h3>
        <CopyButton
          flow={f}
          control={copy}
          connectors={detail.flow_connectors}
        />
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
        {f.custom ? null : (
          <p
            className="flow-detail-readonly"
            data-testid="flow-detail-readonly"
          >
            {SYSTEM_READONLY_TEXT}
          </p>
        )}
      </header>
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
          <p data-testid="flow-detail-bench-none">{DETAIL_BENCH_NONE_TEXT}</p>
        ) : (
          <DefinitionTab detail={detail} />
        )}
      </div>
    </>
  );
}

// 「定義」: 左はグラフ、右はステップの中身・外せない線の説明・定義の検査の結果。
// 構文として読めない定義は、グラフを出さず検査の結果だけを出す。
function DefinitionTab({ detail }: { detail: FlowDetailResponse }) {
  const [selected, setSelected] = useState<string | null>(null);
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
            onSelect={setSelected}
          />
        </div>
      ) : null}
      <div className="flow-def-right">
        {showGraph ? <StepPanel step={step} /> : null}
        {showGraph ? <LockedExplain /> : null}
        <CheckResult check={detail.check} readable={detail.readable} />
      </div>
    </div>
  );
}
