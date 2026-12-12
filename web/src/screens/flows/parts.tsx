import type { FlowCheck, FlowDerived, FlowUsage } from "../../api/types.gen.ts";
import { hrefOf } from "../../shell/route.ts";
import {
  CHECK_PASS_TEXT,
  DERIVED_CHANGED_TEXT,
  DERIVED_NOT_FOUND_TEXT,
  NO_DERIVED_TEXT,
  SYSTEM_LABEL,
  errorsText,
  uncheckedText,
  usageMark,
  versionText,
} from "./words.ts";

// 一覧の行と系統樹のノードが共有する部品。

// そのフローの「詳細」のタブへの行き先。
export const flowHref = (agentName: string, flow: string): string =>
  hrefOf({ kind: "agent", name: agentName, screen: "flows", flow });

export function SystemBadge() {
  return <span className="flow-badge sys">{SYSTEM_LABEL}</span>;
}

// 使われ方。印が無い（none）ときは none で渡された文（一覧は「—」、系統樹は出さない）。
export function UsageText({
  usage,
  whenNone,
}: {
  usage: FlowUsage;
  whenNone: string | null;
}) {
  const mark = usageMark(usage);
  if (mark === null) return whenNone === null ? null : <>{whenNone}</>;
  const tone =
    usage.state === "in_use"
      ? "on"
      : usage.state === "selectable"
        ? "sel"
        : "warn";
  return (
    <>
      <span className={`flow-badge ${tone}`} data-usage={usage.state}>
        {mark}
      </span>
      {usage.state === "in_use" && usage.system_display_name ? (
        <span className="flow-usage-as"> {usage.system_display_name}</span>
      ) : null}
    </>
  );
}

export function CheckText({ check }: { check: FlowCheck }) {
  if (check.status === "pass")
    return <span className="flow-ok">{CHECK_PASS_TEXT}</span>;
  if (check.status === "errors")
    return <span className="flow-ng">{errorsText(check)}</span>;
  return <span className="flow-unchecked">{uncheckedText(check)}</span>;
}

// 派生元（カスタムのフロー）。表示名と内部の名前をいつも出す。見つからないときは記録にある内部の名前と理由を出し、リンクにしない。
// 複製した時点のハッシュは、記録にあるときだけ短く出し、派生元がその後に変わっていれば一言添える。
// linked が偽のとき（系統樹のノードの中。ノード全体がリンク）は、表示名をリンクにしない。
export function DerivedText({
  derived,
  agentName,
  linked,
}: {
  derived: FlowDerived | null;
  agentName: string;
  linked: boolean;
}) {
  if (derived === null) return <>{NO_DERIVED_TEXT}</>;
  const hash =
    derived.hash_short === null ? null : (
      <>
        {" "}
        <span className="flow-hash-label">複製時点: </span>
        <span className="flow-hash" data-testid="flow-derived-hash">
          {derived.hash_short}
        </span>
        {derived.changed_since_copy === true ? (
          <span className="flow-changed"> {DERIVED_CHANGED_TEXT}</span>
        ) : null}
      </>
    );
  if (!derived.found) {
    return (
      <>
        <code className="flow-internal">{derived.name}</code>{" "}
        <span className="flow-missing">{DERIVED_NOT_FOUND_TEXT}</span>
        {hash}
      </>
    );
  }
  return (
    <>
      {linked ? (
        <a href={flowHref(agentName, derived.name)}>{derived.display_name}</a>
      ) : (
        <span>{derived.display_name}</span>
      )}{" "}
      <code className="flow-internal">{derived.name}</code>
      {derived.version ? ` ${versionText(derived.version)}` : null}
      {hash}
    </>
  );
}
