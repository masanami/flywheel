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
  loadError: null,
  fleetError: null,
  fleetApplied: 0,
  questionsApplied: 0,
};

async function loadWorkspace(name: string): Promise<WorkspaceData> {
  try {
    // サイクルの状態は補助の表示。cycle だけが失敗しても課題の表示は残し、サイクルの状態を出さない。
    const [status, challenges, cycle] = await Promise.all([
      api.status(name),
      api.challenges(name),
      api.cycle(name).catch(() => undefined),
    ]);
    return { status, challenges, cycle };
  } catch (e) {
    return { error: errorMessage(e) };
  }
}

// SSE を購読し、通知のたびに必要な分だけ GET し直す。切れたら再接続し、戻ったら全体を読み直す。
export function useLive(): LiveState {
  const [state, setState] = useState<LiveData>(initial);
  // 要求の世代。遅れて返った古い応答が新しい表示を上書きしないよう、最新の世代の応答だけを反映する。
  const gen = useRef({
    list: 0,
    fleet: 0,
    questions: 0,
    ws: {} as Record<string, number>,
    poll: {} as Record<string, number>,
  });
  const known = useRef<Workspace[]>([]);

  // 全体更新と回答直後の読み直しで、問いの要求番号だけを共有する。
  const reloadQuestions = useCallback(async () => {
    const token = ++gen.current.questions;
    const questions = await api.questions().catch(() => null);
    if (token === gen.current.questions)
      setState((s) => ({
        ...s,
        questions,
        lastQuestions: questions ?? s.lastQuestions,
        questionsApplied: questions === null ? s.questionsApplied : token,
      }));
  }, []);

  const refreshFleet = useCallback(async () => {
    const token = ++gen.current.fleet;
    void reloadQuestions();
    try {
      const needsHuman = await api.needsHuman();
      if (token === gen.current.fleet)
        setState((s) => ({
          ...s,
          needsHuman,
          lastUpdated: new Date(),
          fleetError: null,
          fleetApplied: token,
        }));
    } catch (e) {
      if (token === gen.current.fleet)
        setState((s) => ({ ...s, fleetError: String(e) }));
    }
  }, [reloadQuestions]);

  const refreshWorkspace = useCallback(async (name: string) => {
    const token = (gen.current.ws[name] ?? 0) + 1;
    gen.current.ws[name] = token;
    const d = await loadWorkspace(name);
    if (gen.current.ws[name] !== token) return;
    setState((s) => ({
      ...s,
      data: { ...s.data, [name]: d },
      revision: { ...s.revision, [name]: (s.revision[name] ?? 0) + 1 },
      lastUpdated: d.error ? s.lastUpdated : new Date(),
    }));
  }, []);

  // 一覧を取り直す。state が ok のワークスペースの名前を返す（取得に失敗したら null）。
  const refreshList = useCallback(async (): Promise<Workspace[] | null> => {
    const token = ++gen.current.list;
    try {
      const list = await api.workspaces();
      if (token !== gen.current.list) return null;
      known.current = list.workspaces;
      setState((s) => ({
        ...s,
        workspaces: list.workspaces,
        listLoaded: true,
        lastUpdated: new Date(),
        loadError: null,
      }));
      return list.workspaces;
    } catch (e) {
      if (token === gen.current.list) {
        setState((s) => ({ ...s, loadError: errorMessage(e) }));
      }
      return null;
    }
  }, []);

  // 定期の取り直し。全部のエージェントの cycle と challenges を GET し、URL が指している 1 つのエージェント
  // （withStatus）だけ、ingestable を付けない status も GET する（取り込めるもの・周の起動はしない）。
  const pollWorkspace = useCallback(
    async (name: string, withStatus: boolean) => {
      // 全体の読み直し（refreshWorkspace）が必ず優先されるよう、その世代は進めず、途中で進んだら捨てる。
      const wsToken = gen.current.ws[name] ?? 0;
      const token = (gen.current.poll[name] ?? 0) + 1;
      gen.current.poll[name] = token;
      const [challenges, cycle, status] = await Promise.allSettled([
        api.challenges(name),
        api.cycle(name),
        withStatus ? api.status(name) : Promise.reject(new Error("skip")),
      ]);
      if (
        (gen.current.ws[name] ?? 0) !== wsToken ||
        gen.current.poll[name] !== token
      )
        return;
      setState((s) => {
        const cur = s.data[name];
        if (!cur || cur.error) return s;
        return {
          ...s,
          revision: { ...s.revision, [name]: (s.revision[name] ?? 0) + 1 },
          data: {
            ...s.data,
            [name]: {
              ...cur,
              status: status.status === "fulfilled" ? status.value : cur.status,
              challenges:
                challenges.status === "fulfilled"
                  ? challenges.value
                  : cur.challenges,
              // 取得に失敗したら古い状態を残さず、読み込み時と同じく見出しを出さない。
              cycle: cycle.status === "fulfilled" ? cycle.value : undefined,
            },
          },
        };
      });
    },
    [],
  );

  const loadAll = useCallback(async () => {
    const list = await refreshList();
    const ok = (list ?? known.current).filter((w) => w.state === "ok");
    await Promise.all([
      refreshFleet(),
      ...ok.map((w) => refreshWorkspace(w.name)),
    ]);
  }, [refreshList, refreshFleet, refreshWorkspace]);

  const loadChanged = useCallback(
    async (name: string) => {
      // 一覧（state）も取り直す。他のワークスペースの status・challenges は要求しない（AC-87）。
      const list = await refreshList();
      const target = (list ?? known.current).find((w) => w.name === name);
      await Promise.all([
        refreshFleet(),
        target && target.state === "ok" ? refreshWorkspace(name) : undefined,
      ]);
    },
    [refreshList, refreshFleet, refreshWorkspace],
  );

  useEffect(() => {
    const poll = setInterval(() => {
      if (document.visibilityState === "hidden") return;
      // URL が指しているエージェント（ハッシュが無ければ既定の行き先の先頭のエージェント）。「すべて」では無し。
      const route = parseHash(window.location.hash);
      const ok = known.current.filter((w) => w.state === "ok");
      const open =
        route === null
          ? known.current[0]?.name
          : "name" in route
            ? route.name
            : undefined;
      for (const w of ok) void pollWorkspace(w.name, w.name === open);
      // 左の列の件数がどの画面にも出るので、横断の一覧（needs-human・questions）もどの画面でも読む。
      void refreshFleet();
    }, POLL_MS);
    return () => clearInterval(poll);
  }, [pollWorkspace, refreshFleet]);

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
        void loadAll(); // 初回も再接続後も全体を読む（AC-91）
      };
      es.onmessage = (ev: MessageEvent<string>) => {
        const changed = parseChanged(ev.data);
        if (changed) void loadChanged(changed.workspace);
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
    () => ({ fleet: gen.current.fleet, questions: gen.current.questions }),
    [],
  );
  return { ...state, reloadQuestions, reloadFleet: refreshFleet, loads };
}
