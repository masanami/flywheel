import type { ShowCardResponse } from "../api/types.gen.ts";
import { STATE_LABELS, label } from "../labels.ts";
import { hrefOf } from "../shell/route.ts";

export const RELATION_HEADING = "関係";

type Neighbor = { id: string; title: string | undefined; state: string };

// 課題の詳細の「関係」の節の中身（この課題が向いている目標・前提の課題・この課題を待つ課題）があるか。
export function hasRelation(show: ShowCardResponse): boolean {
  return (
    activeGoals(show).length > 0 ||
    show.challenge.dependencies.length > 0 ||
    show.challenge.dependents.length > 0
  );
}

const activeGoals = (show: ShowCardResponse) =>
  (show.goals ?? []).filter((g) => g.status === "active");

// この課題を中心にした近所だけの小さな図（前提の課題 → この課題 → この課題を待つ課題）。
// 目標は見出しの横に文だけを出し、図の線では結ばない。前提は challenge.dependencies、待つ課題は
// challenge.dependents から取る（課題の親子の parent・children は別のものなので使わない）。
// 題名と状態の語は課題の一覧から補い、補えない課題は ID（と依存が持つ状態）で出す。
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
  const before: Neighbor[] = show.challenge.dependencies.map((d) => ({
    id: d.challenge_id,
    title: titleOf(d.challenge_id),
    state: stateLabelOf(d.challenge_id) ?? label(STATE_LABELS, d.status),
  }));
  const after: Neighbor[] = show.challenge.dependents.map((id) => ({
    id,
    title: titleOf(id),
    state: stateLabelOf(id) ?? "",
  }));
  const hasNeighbors = before.length > 0 || after.length > 0;
  return (
    <section
      className="detail-section detail-relation"
      aria-label={RELATION_HEADING}
      data-testid="detail-relation"
    >
      <h3>
        {RELATION_HEADING}
        {goals.length > 0 && (
          <span className="relation-goal" data-testid="relation-goal">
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
            <b>{show.challenge.title}</b>{" "}
            <small>{show.challenge.id}（この課題）</small>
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
    </section>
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
          </a>{" "}
          {n.state && <span className="status-pill">{n.state}</span>}
        </li>
      ))}
    </ul>
  );
}
