import type { FlowListItem } from "../../api/types.gen.ts";
import { ListBench } from "./BenchShort.tsx";
import { CopyButton, type CopyControl } from "./copy.tsx";
import type { FlowGroups } from "./model.ts";
import { flowKey } from "./model.ts";
import {
  CheckText,
  DerivedText,
  SystemBadge,
  UsageText,
  flowHref,
} from "./parts.tsx";
import {
  COLUMN,
  CUSTOM_HEADING,
  DEFAULT_HEADING,
  DEFAULT_NOTE_TAIL,
  DEFAULT_SUB,
  EMPTY_GROUP_TEXT,
  OTHERS_HEADING,
  customSub,
  versionText,
} from "./words.ts";

// 一覧（カスタム・デフォルト・畳んだ「そのほかのフロー」）。行の名前を押すとそのフローの「詳細」が開く（「開く」のボタンは置かない）。
// 「操作」の欄は「複製」のボタン（複製できる定義の行だけ）。
export function FlowList({
  groups,
  agentName,
  copy,
}: {
  groups: FlowGroups;
  agentName: string;
  copy: CopyControl;
}) {
  return (
    <>
      <section
        className="flow-group"
        aria-labelledby="flow-custom-heading"
        data-testid="flow-group-custom"
      >
        <div className="flow-group-head">
          <h3 id="flow-custom-heading">{CUSTOM_HEADING}</h3>
          <small className="flow-sub">{customSub(agentName)}</small>
        </div>
        <FlowTable
          rows={groups.custom}
          agentName={agentName}
          custom
          copy={copy}
        />
      </section>
      <section
        className="flow-group"
        aria-labelledby="flow-default-heading"
        data-testid="flow-group-default"
      >
        <div className="flow-group-head">
          <h3 id="flow-default-heading">{DEFAULT_HEADING}</h3>
          <small className="flow-sub">{DEFAULT_SUB}</small>
          <span className="hint" data-testid="flow-default-note">
            <SystemBadge />
            {DEFAULT_NOTE_TAIL}
          </span>
        </div>
        <FlowTable
          rows={groups.defaults}
          agentName={agentName}
          custom={false}
          copy={copy}
        />
      </section>
      <details
        className="flow-group flow-others"
        data-testid="flow-group-others"
      >
        <summary>
          <h3 className="flow-others-heading">{OTHERS_HEADING}</h3>
        </summary>
        <FlowTable
          rows={groups.others}
          agentName={agentName}
          custom={false}
          copy={copy}
        />
      </details>
    </>
  );
}

function FlowTable({
  rows,
  agentName,
  custom,
  copy,
}: {
  rows: FlowListItem[];
  agentName: string;
  custom: boolean;
  copy: CopyControl;
}) {
  if (rows.length === 0) return <p className="hint">{EMPTY_GROUP_TEXT}</p>;
  return (
    <table className="flow-table">
      <thead>
        <tr>
          <th scope="col">{COLUMN.name}</th>
          <th scope="col">{custom ? COLUMN.derived : COLUMN.version}</th>
          <th scope="col">{COLUMN.usage}</th>
          <th scope="col">{COLUMN.check}</th>
          <th scope="col">{COLUMN.bench}</th>
          <th scope="col">{COLUMN.operation}</th>
        </tr>
      </thead>
      <tbody>
        {rows.map((f) => (
          <tr key={flowKey(f)} data-testid="flow-row" data-flow={f.name}>
            <td>
              <a href={flowHref(agentName, f.name)} data-testid="flow-name">
                {f.display_name}
              </a>
              {custom ? null : (
                <>
                  {" "}
                  <SystemBadge />
                </>
              )}
              {f.description === "" ? null : (
                <div className="hint" data-testid="flow-description">
                  {f.description}
                </div>
              )}
            </td>
            <td data-testid={custom ? "flow-derived" : "flow-version"}>
              {custom ? (
                <DerivedText derived={f.derived} agentName={agentName} linked />
              ) : f.version ? (
                versionText(f.version)
              ) : null}
            </td>
            <td data-testid="flow-usage">
              <UsageText usage={f.usage} whenNone="—" />
            </td>
            <td data-testid="flow-check">
              <CheckText check={f.check} />
            </td>
            <td data-testid="flow-bench">
              <ListBench flow={f} />
            </td>
            <td data-testid="flow-operation">
              <CopyButton flow={f} control={copy} />
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
