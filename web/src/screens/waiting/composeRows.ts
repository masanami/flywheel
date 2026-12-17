import { type Judged, type UnitState, holdUnit } from "../../shell/judged.tsx";
import type { WaitingRow } from "../../shell/waitingRows.ts";

type RowQuestion = NonNullable<WaitingRow["questions"]>[number];

const isActive = (s: UnitState) => s === "sending" || s === "accepted";

// 読み直した内容から消えても、送っている間と ✓ の間は、最後に出した並びの中で直前にあったものの後ろ（無ければ先頭）に出し続ける。
function withKept<T>(
  live: readonly T[],
  prev: readonly T[],
  keyOf: (t: T) => string,
  keep: (t: T) => boolean,
): T[] {
  const out = [...live];
  const keys = new Set(live.map(keyOf));
  for (let i = 0; i < prev.length; i++) {
    const item = prev[i] as T;
    if (keys.has(keyOf(item)) || !keep(item)) continue;
    let at = 0;
    for (let j = i - 1; j >= 0; j--) {
      const k = keyOf(prev[j] as T);
      const found = out.findIndex((o) => keyOf(o) === k);
      if (found >= 0) {
        at = found + 1;
        break;
      }
    }
    out.splice(at, 0, item);
    keys.add(keyOf(item));
  }
  return out;
}

// 読み直した一覧の行（live）から、いま画面に出す行を作る。prev は前に出した行（写しの元）。
// - 送っている間と ✓ の間の行は、読み直した一覧から消えていても同じ位置に残す。
// - 2 秒の後（hidden）の行は、受け付けた後の読み直しが成功するまで、一覧に古い内容が残っていても出さない。
// - 問いが複数ある行は、答えた問いだけを同じように扱い、答えていない問いが残っていれば行は残す。
export function composeRows(
  j: Judged,
  agent: string,
  live: readonly WaitingRow[],
  prev: readonly WaitingRow[],
): WaitingRow[] {
  const prevByKey = new Map(prev.map((r) => [r.key, r]));
  const questionKey = (q: RowQuestion) => q.hold.hold_id;
  const stateOfHold = (row: WaitingRow, q: RowQuestion) =>
    j.stateOf(agent, holdUnit(row.key, q.hold.hold_id));

  const composed = (row: WaitingRow): WaitingRow | null => {
    if (row.kind === "answer") {
      const before = prevByKey.get(row.key)?.questions ?? [];
      const shown = (row.questions ?? []).filter(
        (q) => stateOfHold(row, q) !== "hidden",
      );
      const questions = withKept(shown, before, questionKey, (q) =>
        isActive(stateOfHold(row, q)),
      );
      if (row.questions === undefined) {
        // 問いの一覧だけが先に空になった行。答えた問いがあれば、読み直しが成功するまで出さない（送っている間・✓ の間は写しが残る）。
        return j.holdStatesOf(agent, row.key).some((x) => x !== "none")
          ? null
          : row;
      }
      if (questions.length === 0) return null;
      // 見出し・行き先・待ち始めは先頭の問いから作られるので、外した問いの分を残さない。
      const first = questions[0] as RowQuestion;
      return {
        ...row,
        questions,
        title: first.title,
        href: first.href,
        waitStartedAt: first.hold.raised_at ?? null,
        hint: [row.challengeTitle, ...questions.slice(1).map((x) => x.title)]
          .filter((x) => x !== undefined)
          .join(" / "),
      };
    }
    if (j.stateOf(agent, row.key) === "hidden") return null;
    return row;
  };

  const shown = live.flatMap((row) => {
    const r = composed(row);
    return r === null ? [] : [r];
  });

  const keepRow = (row: WaitingRow) => {
    if (row.kind === "answer")
      return (row.questions ?? []).some((q) => isActive(stateOfHold(row, q)));
    return isActive(j.stateOf(agent, row.key));
  };
  const kept = withKept(shown, prev, (r) => r.key, keepRow);
  // 操作中の行は、読み直しで前後の行が増減しても、前に出した位置に固定する（計画・完了の行は内容も前のまま）。
  const prevIndex = new Map(prev.map((r, i) => [r.key, i]));
  const isFixed = (r: WaitingRow) => keepRow(r) && prevIndex.has(r.key);
  const out = kept.filter((r) => !isFixed(r));
  const fixed = kept
    .filter(isFixed)
    .sort((a, b) => (prevIndex.get(a.key) ?? 0) - (prevIndex.get(b.key) ?? 0));
  for (const r of fixed) {
    const content = r.kind === "answer" ? r : (prevByKey.get(r.key) ?? r);
    out.splice(Math.min(prevIndex.get(r.key) ?? 0, out.length), 0, content);
  }
  // 読み直した一覧に無い問いの行は、答えている問いだけを残す。
  return out.map((row) =>
    row.kind === "answer" && !live.some((l) => l.key === row.key)
      ? {
          ...row,
          questions: (row.questions ?? []).filter((q) =>
            isActive(stateOfHold(row, q)),
          ),
        }
      : row,
  );
}
