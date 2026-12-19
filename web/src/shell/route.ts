import { useCallback, useEffect, useState } from "react";

// 画面の行き先は URL のハッシュに持つ（ルーティングのライブラリは使わない）。
//   #/all                                  すべて
//   #/a/<名前>/waiting|work|goals|flows|settings|decisions|other  新しい画面（あなた待ち・仕事の状態・目標と優先度・フロー・設定・任せた判断・その他）
//   #/a/<名前>/flows/<フローの内部の名前>   フローの画面の「詳細」のタブ（選んだフローを URL に持つ）
//   #/a/<名前>/challenges/<課題>           課題の詳細
//   #/a/<名前>/challenges/<課題>/plan      課題の詳細（計画の本文の節を開く）
//   #/a/<名前>/challenges/<課題>/tasks/<タスクの ID>  タスクの詳細
//   #/a/<名前>/chat/<会話の識別>           対話の会話の全文
// `#` の後ろは最初の `?` で道と問い合わせに分ける。
//
// 古い URL は新しい行き先へ移す（移行表。docs/features/screen-cleanup/url-migration.md）。
//   #/a/<名前>/now                  → waiting
//   #/a/<名前>/challenges           → work
//   #/a/<名前>/cycle                → other
//   #/a/<名前>/followups            → other（フォローアップの一覧は無くなった〔flywheel#1669〕。問い合わせは捨てる）
//   #/a/<名前>/challenges/<課題>/approve-plan|approve-completion|history  → 課題の詳細
export const AGENT_SCREENS = [
  "waiting",
  "work",
  "goals",
  "flows",
  "settings",
  "decisions",
  "other",
] as const;
export type AgentScreen = (typeof AGENT_SCREENS)[number];

export const CHALLENGE_VIEWS = ["tree", "plan"] as const;
export type ChallengeView = (typeof CHALLENGE_VIEWS)[number];

export type Query = Record<string, string>;

export type Route =
  | { kind: "all" }
  | {
      kind: "agent";
      name: string;
      screen: AgentScreen;
      query?: Query;
      // フローの画面で、詳細を開いているフローの内部の名前（screen が flows のときだけ）。
      flow?: string;
    }
  | { kind: "challenge"; name: string; id: string; view: ChallengeView }
  | { kind: "task"; name: string; id: string; taskId: string }
  | { kind: "transcript"; name: string; sessionId: string }
  | { kind: "unknown" };

const dec = (s: string): string => {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
};
const enc = encodeURIComponent;

// ハッシュを行き先にする。古い URL は移行表の行き先を返し、moved を立てる。
// ハッシュが無い（空・#・#/）ときは null（既定の行き先を呼び出し側が決める）。
function parseUrl(hash: string): { route: Route; moved: boolean } | null {
  const raw = hash.replace(/^#/, "");
  const q = raw.indexOf("?");
  const h = q < 0 ? raw : raw.slice(0, q);
  const query: Query = {};
  if (q >= 0) {
    for (const [k, v] of new URLSearchParams(raw.slice(q + 1))) query[k] = v;
  }
  if (h === "" || h === "/") return null;
  const parts = h.split("/").slice(1).map(dec);
  const moved = movedRoute(parts, query);
  if (moved) return { route: moved, moved: true };
  return { route: currentRoute(parts, query), moved: false };
}

export function parseHash(hash: string): Route | null {
  return parseUrl(hash)?.route ?? null;
}

const agentRoute = (
  name: string,
  screen: AgentScreen,
  query: Query = {},
  flow?: string,
): Route => ({
  kind: "agent",
  name,
  screen,
  ...(Object.keys(query).length > 0 ? { query } : {}),
  ...(flow === undefined ? {} : { flow }),
});

// 移行表。表に無い URL は null。
function movedRoute(parts: string[], query: Query): Route | null {
  const [a, name, screen, id, view] = parts;
  if (a !== "a" || !name) return null;
  if (parts.length === 3) {
    if (screen === "now") return agentRoute(name, "waiting");
    if (screen === "challenges") return agentRoute(name, "work");
    if (screen === "cycle") return agentRoute(name, "other");
    if (screen === "followups") return agentRoute(name, "other");
  }
  if (
    parts.length === 5 &&
    screen === "challenges" &&
    id &&
    (view === "approve-plan" ||
      view === "approve-completion" ||
      view === "history")
  ) {
    return { kind: "challenge", name, id, view: "tree" };
  }
  return null;
}

// いまの URL。
function currentRoute(parts: string[], query: Query): Route {
  const unknown: Route = { kind: "unknown" };
  if (parts[0] === "all" && parts.length === 1) return { kind: "all" };
  const [a, name, screen, id] = parts;
  if (a !== "a" || !name) return unknown;
  if (parts.length === 3 && AGENT_SCREENS.some((s) => s === screen)) {
    return agentRoute(name, screen as AgentScreen, query);
  }
  if (screen === "flows" && parts.length === 4 && id) {
    return agentRoute(name, "flows", query, id);
  }
  if (screen === "chat" && parts.length === 4 && id) {
    return { kind: "transcript", name, sessionId: id };
  }
  if (screen === "challenges" && id) {
    if (parts.length === 4)
      return { kind: "challenge", name, id, view: "tree" };
    if (parts.length === 5 && parts[4] === "plan") {
      return { kind: "challenge", name, id, view: "plan" };
    }
    const taskId = parts[5];
    if (parts.length === 6 && parts[4] === "tasks" && taskId) {
      return { kind: "task", name, id, taskId };
    }
  }
  return unknown;
}

export function hrefOf(r: Route): string {
  switch (r.kind) {
    case "all":
      return "#/all";
    case "agent": {
      const qs = new URLSearchParams(r.query ?? {}).toString();
      const flow = r.screen === "flows" && r.flow ? `/${enc(r.flow)}` : "";
      return `#/a/${enc(r.name)}/${r.screen}${flow}${qs ? `?${qs}` : ""}`;
    }
    case "challenge":
      return `#/a/${enc(r.name)}/challenges/${enc(r.id)}${r.view === "tree" ? "" : `/${r.view}`}`;
    case "task":
      return `#/a/${enc(r.name)}/challenges/${enc(r.id)}/tasks/${enc(r.taskId)}`;
    case "transcript":
      return `#/a/${enc(r.name)}/chat/${enc(r.sessionId)}`;
    case "unknown":
      return "#/";
  }
}

// 現在のハッシュの行き先。古い URL は、履歴を増やさずに新しい URL へ書き換える（「戻る」で古い URL に戻らない）。
function readLocation(): Route | null {
  const parsed = parseUrl(window.location.hash);
  if (parsed?.moved) {
    window.history.replaceState(null, "", hrefOf(parsed.route));
  }
  return parsed?.route ?? null;
}

// 現在のハッシュの行き先と、移る関数（履歴に積むので、ブラウザの「戻る」で前の画面へ戻る）。
// replace を真にすると履歴を増やさずに URL を書き換える（画面の中の切り替え用）。
export function useHashRoute(): [
  Route | null,
  (r: Route, opts?: { replace?: boolean }) => void,
] {
  const [route, setRoute] = useState<Route | null>(readLocation);
  useEffect(() => {
    const on = () => setRoute(readLocation());
    window.addEventListener("hashchange", on);
    return () => window.removeEventListener("hashchange", on);
  }, []);
  const go = useCallback((r: Route, opts?: { replace?: boolean }) => {
    if (opts?.replace) {
      window.history.replaceState(null, "", hrefOf(r));
      setRoute(r);
    } else {
      window.location.hash = hrefOf(r);
    }
  }, []);
  return [route, go];
}
