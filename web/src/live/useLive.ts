import { useCallback, useEffect, useRef, useState } from "react";
import { api, eventsPath, parseChanged } from "../api/client.ts";
import type {
  CycleStatus,
  ListCardResponse,
  NeedsHumanResponse,
  QuestionsResponse,
  StatusResponse,
  Workspace,
} from "../api/types.gen.ts";
import { errorMessage } from "../parts/errorMessage.ts";
import { parseHash } from "../shell/route.ts";
import { SingleFlight } from "./singleFlight.ts";

export interface WorkspaceData {
  status?: StatusResponse;
  challenges?: ListCardResponse;
  cycle?: CycleStatus;
  error?: string;
}

export interface LiveState extends LiveData {
  reloadQuestions: () => Promise<void>;
  // 横断の待ちと問いの一覧を読み直す。
  reloadFleet: () => Promise<void>;
  // いままでに始めた、横断の待ちと問いの一覧の読み直しの通し番号。判断を受け付けた時に控えて、
  // 「受け付けた後に始めた読み直しが成功したか」を fleetApplied・questionsApplied と比べて知るのに使う。
  loads: () => LoadCounts;
}

export interface LoadCounts {
  fleet: number;
  questions: number;
}

interface LiveData {
  connected: boolean;
  // 最後に読み込みに成功した時刻。まだ無ければ null。
  lastUpdated: Date | null;
  workspaces: Workspace[];
  // エージェントの一覧を 1 回でも読めたか。読めるまでは「見つかりません」を出さない。
  listLoaded: boolean;
  data: Record<string, WorkspaceData>;
  needsHuman: NeedsHumanResponse | null;
  // 問いの一覧（全エージェント横断）。最新の取得に成功していなければ null。
  questions: QuestionsResponse | null;
  // 最後に読めた問いの一覧。読み直しが失敗して questions が null の間も、答えていない問いが残る行を出し続けるために持つ。
  lastQuestions: QuestionsResponse | null;
  // エージェントごとの変化の通し番号。workspace_changed の合図と 60 秒ごとの読み直しで進む。
  // 画面ごとの読み込み（useScreenData）は、そのエージェントの番号が進んだら読み直す。
  revision: Record<string, number>;
  // エージェントごとの、合図・60 秒ごと・再接続を受けた時点で進む番号。対話の欄の会話（GET …/chat）だけが、
  // 一覧などの読み取りの終わりを待たずに、この番号で読み直す。
  chatSignal: Record<string, number>;
  loadError: string | null;
  fleetError: string | null;
  // 画面に反映した、横断の待ち・問いの一覧の最新の読み直しの通し番号（成功したものだけ。始める前は 0）。
  fleetApplied: number;
  questionsApplied: number;
}

export const RECONNECT_MS = 3000;
// 周のプロセスが落ちたことを再読み込みなしで出すための定期の取り直しの間隔（M4H37）。
export const POLL_MS = 60_000;

const initial: LiveData = {
  connected: false,
  lastUpdated: null,
  workspaces: [],
  listLoaded: false,
  data: {},
  needsHuman: null,
  questions: null,
  lastQuestions: null,
  revision: {},
  chatSignal: {},
  loadError: null,
  fleetError: null,
  fleetApplied: 0,
  questionsApplied: 0,
};

interface WsRequest {
  // true なら一覧・状況・サイクルの状態を読む（合図・再接続・最初の読み込み）。false は 60 秒ごと。
  full: boolean;
  // 60 秒ごとの読み直しで、状況も読むか。
  withStatus: boolean;
}

const FULL: WsRequest = { full: true, withStatus: true };

interface ListRequest {
  // 全体の読み直し（最初・再接続）。新しく読めるようになったエージェントの状態をすべて読む。
  all: boolean;
  // 合図のあったエージェント。新しく読めるようになったときだけ、その状態を読む。
  names: string[];
}

interface FleetRequest {
  // 60 秒ごとの読み直しだけの予約か。そうなら、画面が裏にあるときは読まない。
  poll: boolean;
}

const hidden = () => document.visibilityState === "hidden";

type SetState = (update: (s: LiveData) => LiveData) => void;

// 読み取りの単位ごとの SingleFlight と、通し番号・既知のエージェントを持つ。単位どうしは待ち合わせない。
function createEngine(setState: SetState) {
  const e = {
    alive: true,
    known: [] as Workspace[],
    // 読み取りを始めた回数（予約したときではなく、始めたときに進める）。
    started: { fleet: 0, questions: 0 },
    ws: new Map<string, SingleFlight<WsRequest>>(),
    list: null as unknown as SingleFlight<ListRequest>,
    needs: null as unknown as SingleFlight<FleetRequest>,
    questions: null as unknown as SingleFlight<FleetRequest>,
    workspace(name: string): SingleFlight<WsRequest> {
      let u = e.ws.get(name);
      if (!u) {
        u = new SingleFlight<WsRequest>(
          (arg) => runWorkspace(name, arg),
          (a, b) => ({
            full: a.full || b.full,
            withStatus: a.withStatus || b.withStatus,
          }),
        );
        e.ws.set(name, u);
      }
      return u;
    },
  };

  const apply = (update: (s: LiveData) => LiveData) => {
    if (e.alive) setState(update);
  };

  // 1 つのエージェントの一覧・状況・サイクルの状態は、この順に 1 本ずつ読み、そろってから一度に反映する。
  async function runWorkspace(name: string, arg: WsRequest) {
    if (!e.alive) return;
    // 定期の予約だけが残ったまま画面が裏へ回ったときは読まない。
    if (!arg.full && hidden()) return;
    if (arg.full) {
      let d: WorkspaceData;
      try {
        const challenges = await api.challenges(name);
        const status = await api.status(name);
        // サイクルの状態は補助の表示。cycle だけが失敗しても課題の表示は残し、サイクルの状態を出さない。
        const cycle = await api.cycle(name).catch(() => undefined);
        d = { status, challenges, cycle };
      } catch (err) {
        d = { error: errorMessage(err) };
      }
      apply((s) => ({
        ...s,
        data: { ...s.data, [name]: d },
        revision: { ...s.revision, [name]: (s.revision[name] ?? 0) + 1 },
        lastUpdated: d.error ? s.lastUpdated : new Date(),
      }));
      return;
    }
    // 定期の取り直し。全部のエージェントの challenges と cycle、URL が指している 1 つのエージェントだけ
    // ingestable を付けない status も読む（取り込めるもの・周の起動はしない）。
    const settle = <T>(f: () => Promise<T>) =>
      f().then(
        (value) => ({ ok: true as const, value }),
        () => ({ ok: false as const }),
      );
    const challenges = await settle(() => api.challenges(name));
    const status = arg.withStatus
      ? await settle(() => api.status(name))
      : { ok: false as const };
    const cycle = await settle(() => api.cycle(name));
    apply((s) => {
      const cur = s.data[name];
      if (!cur || cur.error) return s;
      return {
        ...s,
        revision: { ...s.revision, [name]: (s.revision[name] ?? 0) + 1 },
        data: {
          ...s.data,
          [name]: {
            ...cur,
            status: status.ok ? status.value : cur.status,
            challenges: challenges.ok ? challenges.value : cur.challenges,
            // 取得に失敗したら古い状態を残さず、読み込み時と同じく見出しを出さない。
            cycle: cycle.ok ? cycle.value : undefined,
          },
        },
      };
    });
  }

  const mergeFleet = (a: FleetRequest, b: FleetRequest): FleetRequest => ({
    poll: a.poll && b.poll,
  });
  e.list = new SingleFlight<ListRequest>(
    async (arg) => {
      if (!e.alive) return;
      try {
        const list = await api.workspaces();
        if (!e.alive) return;
        const before = new Set(
          e.known.filter((w) => w.state === "ok").map((w) => w.name),
        );
        e.known = list.workspaces;
        apply((s) => ({
          ...s,
          workspaces: list.workspaces,
          listLoaded: true,
          lastUpdated: new Date(),
          loadError: null,
        }));
        // 新しく読めるようになったエージェントの状態は、一覧の反映とは別の単位として読む。
        // 合図の読み直しでは、合図のあったエージェントだけを読む。
        for (const w of list.workspaces)
          if (
            w.state === "ok" &&
            !before.has(w.name) &&
            (arg.all || arg.names.includes(w.name))
          )
            void e.workspace(w.name).request(FULL);
      } catch (err) {
        apply((s) => ({ ...s, loadError: errorMessage(err) }));
      }
    },
    (a, b) => ({
      all: a.all || b.all,
      names: [...new Set([...a.names, ...b.names])],
    }),
  );

  e.needs = new SingleFlight<FleetRequest>(async (arg) => {
    if (!e.alive || (arg.poll && hidden())) return;
    const token = ++e.started.fleet;
    try {
      const needsHuman = await api.needsHuman();
      apply((s) => ({
        ...s,
        needsHuman,
        lastUpdated: new Date(),
        fleetError: null,
        // 続けて読む予約があるうちは、この結果で「判断の後の読み直しが済んだ」とはしない。
        // 予約の読み取りが失敗しても、判断した行が戻らない・答えていない問いが残る行が消えないようにする。
        fleetApplied: e.needs.hasPending ? s.fleetApplied : token,
      }));
    } catch (err) {
      apply((s) => ({ ...s, fleetError: String(err) }));
    }
  }, mergeFleet);

  e.questions = new SingleFlight<FleetRequest>(async (arg) => {
    if (!e.alive || (arg.poll && hidden())) return;
    const token = ++e.started.questions;
    const questions = await api.questions().catch(() => null);
    apply((s) => ({
      ...s,
      questions,
      lastQuestions: questions ?? s.lastQuestions,
      questionsApplied:
        questions === null || e.questions.hasPending
          ? s.questionsApplied
          : token,
    }));
  }, mergeFleet);

  return e;
}

// SSE を購読し、通知のたびに必要な分だけ GET し直す。切れたら再接続し、戻ったら全体を読み直す。
// 読み取りの単位（一覧・エージェントごとの状態・横断の待ち・問いの一覧）ごとに、走っている間のきっかけを
// 予約 1 つにまとめ、終わったら結果を反映して、予約があれば続けて 1 回だけ読む。
export function useLive(): LiveState {
  const [state, setState] = useState<LiveData>(initial);
  const engine = useRef<ReturnType<typeof createEngine> | null>(null);
  if (engine.current === null) engine.current = createEngine(setState);
  const eng = engine.current;

  useEffect(() => {
    eng.alive = true;
    return () => {
      eng.alive = false;
    };
  }, [eng]);

  // 問いの一覧だけの読み直し（回答直後）。頼んだ後に始めた読み取りが終わったときに解ける。
  const reloadQuestions = useCallback(
    () => eng.questions.request({ poll: false }),
    [eng],
  );

  const refreshFleet = useCallback(
    (poll = false) =>
      Promise.all([
        eng.needs.request({ poll }),
        eng.questions.request({ poll }),
      ]).then(() => undefined),
    [eng],
  );

  // 会話を読み直す合図の番号を進める（対話の欄だけが見る）。
  const bumpChat = useCallback((names: string[]) => {
    if (names.length === 0) return;
    setState((s) => {
      const next = { ...s.chatSignal };
      for (const n of names) next[n] = (next[n] ?? 0) + 1;
      return { ...s, chatSignal: next };
    });
  }, []);

  const loadAll = useCallback(() => {
    const ok = eng.known.filter((w) => w.state === "ok").map((w) => w.name);
    bumpChat(eng.known.map((w) => w.name));
    void eng.list.request({ all: true, names: [] });
    void refreshFleet();
    for (const name of ok) void eng.workspace(name).request(FULL);
  }, [eng, bumpChat, refreshFleet]);

  const loadChanged = useCallback(
    (name: string) => {
      bumpChat([name]);
      // 一覧（state）も取り直す。他のワークスペースの status・challenges は要求しない（AC-87）。
      void eng.list.request({ all: false, names: [name] });
      void refreshFleet();
      if (eng.known.some((w) => w.name === name && w.state === "ok"))
        void eng.workspace(name).request(FULL);
    },
    [eng, bumpChat, refreshFleet],
  );

  useEffect(() => {
    const poll = setInterval(() => {
      if (document.visibilityState === "hidden") return;
      // URL が指しているエージェント（ハッシュが無ければ既定の行き先の先頭のエージェント）。「すべて」では無し。
      const route = parseHash(window.location.hash);
      const open =
        route === null
          ? eng.known[0]?.name
          : "name" in route
            ? route.name
            : undefined;
      const ok = eng.known.filter((w) => w.state === "ok");
      bumpChat(ok.map((w) => w.name));
      for (const w of ok)
        void eng.workspace(w.name).request({
          full: false,
          withStatus: w.name === open,
        });
      // 左の列の件数がどの画面にも出るので、横断の一覧（needs-human・questions）もどの画面でも読む。
      void refreshFleet(true);
    }, POLL_MS);
    return () => clearInterval(poll);
  }, [eng, bumpChat, refreshFleet]);

  useEffect(() => {
    let closed = false;
    let source: EventSource | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;

    const connect = () => {
      if (closed) return;
      const es = new EventSource(eventsPath);
      source = es;
      es.onopen = () => {
        setState((s) => ({ ...s, connected: true }));
        loadAll(); // 初回も再接続後も全体を読む（AC-91）
      };
      es.onmessage = (ev: MessageEvent<string>) => {
        const changed = parseChanged(ev.data);
        if (changed) loadChanged(changed.workspace);
      };
      es.onerror = () => {
        es.close();
        if (source === es) source = null;
        setState((s) => ({ ...s, connected: false }));
        if (!closed) timer = setTimeout(connect, RECONNECT_MS);
      };
    };
    connect();

    return () => {
      closed = true;
      if (timer) clearTimeout(timer);
      source?.close();
    };
  }, [loadAll, loadChanged]);

  const loads = useCallback(
    () => ({
      fleet: eng.started.fleet,
      questions: eng.started.questions,
    }),
    [eng],
  );
  return { ...state, reloadQuestions, reloadFleet: refreshFleet, loads };
}
