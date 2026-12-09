import type { ShowCardResponse, TreeRelative } from "../api/types.gen.ts";
import { DEPENDENCY_UNMET_LABEL } from "../labels.ts";
import { Tag } from "../parts/Tag.tsx";
import { hrefOf } from "../shell/route.ts";

export const RELATION_HEADING = "関係";

type Neighbor = {
  id: string;
  title: string | undefined;
  state: string;
  unmet?: boolean;
};

// 課題の詳細の「関係」の節の中身（この課題が向いている目標・前提の課題・この課題を待つ課題・
// 親の課題・子の課題）があるか。
export function hasRelation(show: ShowCardResponse): boolean {
  return (
    activeGoals(show).length > 0 ||
    show.tree.dependencies.length > 0 ||
    show.challenge.dependents.length > 0 ||
    show.tree.parent != null ||
    show.tree.children.length > 0
  );
}

const activeGoals = (show: ShowCardResponse) =>
  (show.goals ?? []).filter((g) => g.status === "active");

// この課題を中心にした近所だけの小さな図（前提の課題 → この課題 → この課題を待つ課題）。
// 目標は見出しの横に文だけを出し、図の線では結ばない。前提は challenge.dependencies、待つ課題は
// challenge.dependents から取る（課題の親子の parent・children は別のものなので図には入れない）。
// 待つ課題の題名と状態の語は課題の一覧から補い、補えなければ ID で出す。
// 課題の親子（tree.parent・tree.children）は、図の下に「親の課題」「子の課題」の行で出す（#1662）。
export function Relation({
  show,
  agentName,
  titleOf,
  stateLabelOf,
}: {
  show: ShowCardResponse;
  agentName: string;
  titleOf: (id: string) => string | undefined;
  stateLabelOf: (id: string) => string | undefined;
}) {
  if (!hasRelation(show)) return null;
  const goals = activeGoals(show);
  const before: Neighbor[] = show.tree.dependencies.map((d) => ({
    id: d.challenge_id,
    title: d.title,
    state: d.status_label,
    unmet: !d.satisfied,
  }));
  const after: Neighbor[] = show.challenge.dependents.map((id) => ({
    id,
    title: titleOf(id),
    state: stateLabelOf(id) ?? "",
  }));
  const hasNeighbors = before.length > 0 || after.length > 0;
  const parent: Neighbor[] = show.tree.parent
    ? [fromRelative(show.tree.parent)]
    : [];
  const children: Neighbor[] = show.tree.children.map(fromRelative);
  return (
    <section
      className="detail-section detail-relation"
      aria-label={RELATION_HEADING}
      data-testid="detail-relation"
    >
      <h3>
        {RELATION_HEADING}
        {goals.length > 0 && (
          <span className="relation-goal hint" data-testid="relation-goal">
            {" "}
            {goals.map((g, i) => (
              <span key={g.id}>
                {i > 0 ? " / " : ""}
                {g.statement}
              </span>
            ))}
          </span>
        )}
      </h3>
      {hasNeighbors && (
        <div className="relation-figure" data-testid="relation-figure">
          <Column
            testid="relation-before"
            name="前提の課題"
            items={before}
            agentName={agentName}
          />
          <span className="relation-arrow" aria-hidden="true">
            →
          </span>
          <div className="relation-center" data-testid="relation-self">
            <b>{show.challenge.title}</b>
            <span className="hint">{show.challenge.id}（この課題）</span>
          </div>
          <span className="relation-arrow" aria-hidden="true">
            →
          </span>
          <Column
            testid="relation-after"
            name="この課題を待つ課題"
            items={after}
            agentName={agentName}
          />
        </div>
      )}
      {parent.length > 0 && (
        <FamilyRow
          testid="relation-parent"
          name="親の課題"
          items={parent}
          agentName={agentName}
        />
      )}
      {children.length > 0 && (
        <FamilyRow
          testid="relation-children"
          name="子の課題"
          items={children}
          agentName={agentName}
        />
      )}
    </section>
  );
}

const fromRelative = (r: TreeRelative): Neighbor => ({
  id: r.challenge_id,
  title: r.title,
  state: r.status_label,
});

// 図の下の 1 行（「親の課題」または「子の課題」の語と、課題の詳細へのリンクの並び）。
// 語は補足の灰、課題は図の箱と同じ形で横に並べる。
function FamilyRow({
  testid,
  name,
  items,
  agentName,
}: {
  testid: string;
  name: string;
  items: Neighbor[];
  agentName: string;
}) {
  return (
    <div className="relation-family" data-testid={testid}>
      <span className="hint">{name}</span>
      <Column
        testid={`${testid}-list`}
        name={name}
        items={items}
        agentName={agentName}
      />
    </div>
  );
}

function Column({
  testid,
  name,
  items,
  agentName,
}: {
  testid: string;
  name: string;
  items: Neighbor[];
  agentName: string;
}) {
  return (
    <ul className="relation-column" aria-label={name} data-testid={testid}>
      {items.map((n) => (
        <li key={n.id}>
          <a
            href={hrefOf({
              kind: "challenge",
              name: agentName,
              id: n.id,
              view: "tree",
            })}
          >
            {n.title ?? n.id}
          </a>
          {(n.state || n.unmet) && (
            <span className="relation-tags">
              {n.state && <Tag>{n.state}</Tag>}
              {n.unmet && <Tag tone="error">{DEPENDENCY_UNMET_LABEL}</Tag>}
            </span>
          )}
        </li>
      ))}
    </ul>
  );
}
