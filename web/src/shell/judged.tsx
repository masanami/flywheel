import {
  type ReactNode,
  createContext,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useSyncExternalStore,
} from "react";
import type { LiveState, LoadCounts } from "../live/useLive.ts";
import type { WaitingRow } from "./waitingRows.ts";

// 「あなた待ち」で押した行（と、複数の問いのうち答えた問い）が、押した時から外れるまでの途中の状態。
// 画面のメモリだけに持つ（再読み込みをしたら、その時点の一覧に従う）。
// docs/features/operation-feedback.md 機能要件 3・2（件数）。
//
//   送っている間（sending）→ 受け付けて ✓ を見せている間（accepted）→ 2 秒の後（hidden）→ 受け付けた後に始めた読み直しが成功して捨てる。
//
// 持ち主は枠（Shell）なので、画面を移っても、受け付けた後の読み直しが届くまで隠したままにできる。

export type UnitState = "none" | "sending" | "accepted" | "hidden";

interface Entry {
  // 送っている間か、✓ を見せている間。
  active: boolean;
  // 受け付けた時に始まっていた読み直しの通し番号（受け付けていなければ null）。
  mark: LoadCounts | null;
  // 問いの一覧の読み直しも成功するまで待つか（問いに答えたとき）。
  withQuestions: boolean;
}

export interface Generations {
  fleetApplied: number;
  questionsApplied: number;
}

type Entries = ReadonlyMap<string, Entry>;

const keyOf = (agent: string, unit: string) => JSON.stringify([agent, unit]);

// 受け付けた後に始めた読み直しが成功したか（その番号は、受け付けた時までに始めた番号より大きい）。
const resolved = (e: Entry, g: Generations): boolean =>
  e.mark !== null &&
  g.fleetApplied > e.mark.fleet &&
  (!e.withQuestions || g.questionsApplied > e.mark.questions);

export function unitStateOf(
  entries: Entries,
  g: Generations,
  agent: string,
  unit: string,
): UnitState {
  const e = entries.get(keyOf(agent, unit));
  if (!e) return "none";
  if (!e.active && e.mark === null) return "none";
  if (e.active) return e.mark !== null ? "accepted" : "sending";
  return resolved(e, g) ? "none" : "hidden";
}

export interface JudgedApi {
  // 送っている間に入る（受け付けた後の ✓ の間に重ねて呼んでも、受け付けた印を消さない）。
  activate: (agent: string, unit: string) => void;
  // 受け付けた。受け付けた時に始まっていた読み直しの通し番号を控える。
  accept: (
    agent: string,
    unit: string,
    mark: LoadCounts,
    withQuestions: boolean,
  ) => void;
  // 送っている間・✓ の間が終わった。受け付けていれば、読み直しが成功するまで隠す。受け付けていなければ（失敗）何も残さない。
  deactivate: (agent: string, unit: string) => void;
  // 受け付けた後の読み直しが成功した印を捨てる。
  prune: (g: Generations) => void;
}

interface Store {
  subscribe: (l: () => void) => () => void;
  getSnapshot: () => Entries;
  api: JudgedApi;
}

function createStore(): Store {
  let entries: Entries = new Map();
  const listeners = new Set<() => void>();
  const commit = (next: Map<string, Entry>) => {
    entries = next;
    for (const l of listeners) l();
  };
  const edit = (fn: (m: Map<string, Entry>) => boolean) => {
    const next = new Map(entries);
    if (fn(next)) commit(next);
  };
  return {
    subscribe: (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    getSnapshot: () => entries,
    api: {
      activate: (agent, unit) =>
        edit((m) => {
          const k = keyOf(agent, unit);
          if (m.get(k)?.active) return false;
          m.set(k, { active: true, mark: null, withQuestions: false });
          return true;
        }),
      accept: (agent, unit, mark, withQuestions) =>
        edit((m) => {
          const k = keyOf(agent, unit);
          // 押した場所が外れた後（印が「外れた」になっている）に届いたときは、✓ を見せる場所が無いので、そのまま隠す側に入れる。
          const e = m.get(k);
          m.set(k, {
            active: e === undefined || e.active,
            mark,
            withQuestions,
          });
          return true;
        }),
      deactivate: (agent, unit) =>
        edit((m) => {
          const k = keyOf(agent, unit);
          const e = m.get(k);
          if (!e?.active) return false;
          // 受け付けていなければ「外れた」の印だけ残す（後から受け付けが届いたとき、✓ を出さずに隠す側へ入れるため）。
          m.set(k, { ...e, active: false });
          return true;
        }),
      prune: (g) =>
        edit((m) => {
          let changed = false;
          for (const [k, e] of m) {
            if (!e.active && resolved(e, g)) {
              m.delete(k);
              changed = true;
            }
          }
          return changed;
        }),
    },
  };
}

const NOOP_STORE = createStore();
const JudgedContext = createContext<Store>(NOOP_STORE);

// 枠に 1 つ置く。読み直しが成功したら、隠していた行の印を捨てる。
export function JudgedProvider({
  live,
  children,
}: {
  live: Pick<LiveState, "fleetApplied" | "questionsApplied">;
  children: ReactNode;
}) {
  const store = useRef<Store | null>(null);
  if (store.current === null) store.current = createStore();
  const s = store.current;
  const { fleetApplied, questionsApplied } = live;
  useEffect(() => {
    s.api.prune({ fleetApplied, questionsApplied });
  }, [s, fleetApplied, questionsApplied]);
  return <JudgedContext.Provider value={s}>{children}</JudgedContext.Provider>;
}

export interface Judged {
  api: JudgedApi;
  stateOf: (agent: string, unit: string) => UnitState;
  // 行の問いの単位（複数の問いのうち 1 つ）の状態の一覧。
  holdStatesOf: (agent: string, rowKey: string) => UnitState[];
  // そのエージェントの単位が 1 つでもあるか。
  hasAny: (agent: string) => boolean;
  // 送っている間の単位が属する行の鍵（行の鍵、または問いの単位は「行の鍵」の部分）。
  sendingRows: (agent: string) => Set<string>;
}

// 単位の鍵: 行は行の鍵、複数の問いのうち 1 つの問いは「行の鍵 + 改行 + 保留の ID」。
export const holdUnit = (rowKey: string, holdId: string) =>
  `${rowKey}\n${holdId}`;
const rowKeyOfUnit = (unit: string) => unit.split("\n")[0] as string;

export function useJudged(
  live: Pick<LiveState, "fleetApplied" | "questionsApplied">,
): Judged {
  const store = useContext(JudgedContext);
  const entries = useSyncExternalStore(store.subscribe, store.getSnapshot);
  const { fleetApplied, questionsApplied } = live;
  return useMemo(() => {
    const g = { fleetApplied, questionsApplied };
    return {
      api: store.api,
      stateOf: (agent, unit) => unitStateOf(entries, g, agent, unit),
      holdStatesOf: (agent, rowKey) =>
        [...entries.keys()]
          .map((k) => JSON.parse(k) as [string, string])
          .filter(([a, u]) => a === agent && u.startsWith(`${rowKey}\n`))
          .map(([a, u]) => unitStateOf(entries, g, a, u)),
      hasAny: (agent) =>
        [...entries].some(
          ([k, e]) =>
            (JSON.parse(k) as [string, string])[0] === agent &&
            (e.active || e.mark !== null),
        ),
      sendingRows: (agent) => {
        const out = new Set<string>();
        for (const [k, e] of entries) {
          if (!e.active || e.mark !== null) continue;
          const [a, unit] = JSON.parse(k) as [string, string];
          if (a === agent) out.add(rowKeyOfUnit(unit));
        }
        return out;
      },
    };
  }, [store, entries, fleetApplied, questionsApplied]);
}

const JUDGED_KINDS = new Set(["plan_approval", "completion_approval"]);

// その行が件数に入るか。送っている間の行と、答えていない問いが残っている行は数える。
// 受け付けた行（✓ の間・2 秒の後）は数えない。判断の口の無い行はいつも数える。
function counted(
  j: Judged,
  agent: string,
  row: WaitingRow,
  sending: ReadonlySet<string>,
): boolean {
  if (sending.has(row.key)) return true;
  if (JUDGED_KINDS.has(row.kind)) return j.stateOf(agent, row.key) === "none";
  if (row.kind === "answer" && row.questions === undefined) {
    // 問いの一覧だけが先に空になった行。答えた問いの単位があり、送っている間のものが無ければ、受け付けた行として数えない。
    const states = j.holdStatesOf(agent, row.key).filter((x) => x !== "none");
    return !(states.length > 0 && !states.includes("sending"));
  }
  if (row.kind === "answer" && row.questions !== undefined) {
    return row.questions.some(
      (q) => j.stateOf(agent, holdUnit(row.key, q.hold.hold_id)) === "none",
    );
  }
  return true;
}

// 「あなた待ち」の件数を、読み直した一覧の件数（liveCount）から導く。画面の見出しと、画面の上のタブの件数が同じ値になるよう、
// 数え方はここ 1 か所に置く。liveRows は読み直した一覧の行。送っている間の行が読み直した一覧に無ければ、その行も数える。
export function adjustWaitingCount(
  j: Judged,
  agent: string,
  liveCount: number,
  liveRows: readonly WaitingRow[],
): number {
  const sending = j.sendingRows(agent);
  const live = new Set(liveRows.map((r) => r.key));
  const excluded = liveRows.filter(
    (r) => !counted(j, agent, r, sending),
  ).length;
  let missing = 0;
  for (const k of sending) if (!live.has(k)) missing++;
  return liveCount - excluded + missing;
}
