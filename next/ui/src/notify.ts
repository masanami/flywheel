import type { Decision, Result, State } from "./model.ts";

// 判断待ちをブラウザの通知で知らせる。利用者が許可したときだけ動き、知らせるだけで判断には答えない。
// どの判断を知らせたかはサーバが覚える。タブを増やしても読み直しても、1 件を受け持つ画面は 1 つになる。

export type Notice = "on" | "off" | "ask" | "denied" | "unsupported";

const KEY = "flywheel-notify";
let broken: unknown; // 許可はあっても、画面から通知を作れなかった仕組み（一部の携帯端末のブラウザ）
const api = () => {
  const N = typeof window !== "undefined" && "Notification" in window ? window.Notification : undefined;
  return N === broken ? undefined : N;
};

// いまの様子。別のタブやブラウザの設定で変わるので、使うたびに読む。
export function notice(): Notice {
  try {
    const p = api()?.permission;
    if (!p) return "unsupported";
    if (p !== "granted") return p === "denied" ? "denied" : "ask";
  } catch {
    return "unsupported";
  }
  try {
    return localStorage.getItem(KEY) === "off" ? "off" : "on";
  } catch {
    return "on"; // 止める設定を保存できない環境では、ブラウザの許可だけに従う
  }
}

// 利用者がボタンを押したときだけ呼ぶ。
export async function turnOn(): Promise<Notice> {
  try {
    localStorage.removeItem(KEY);
  } catch {
    // 保存できない環境では、止める設定も残っていない
  }
  try {
    if (api()?.permission === "default") await api()?.requestPermission();
  } catch {
    return notice();
  }
  return notice();
}

export function turnOff(): Notice {
  try {
    localStorage.setItem(KEY, "off");
  } catch {
    // 保存できない環境では止められない。ブラウザの設定で止められる
  }
  return notice();
}

const waiting = (s: State) => s.decisions.filter((d) => d.status === "open" && !d.notifiedAt);

// 受け持つ操作。返事を受け取れなかったら同じ鍵で送り直し、受け持ったまま知らせない判断を作らない。
type Claim = { key: string; ids: string[]; tries: number };

export function claims() {
  let last: Claim | undefined;
  const settled = new Set<string>(); // 受け持つ画面が決まったもの。読み直しが遅れても、もう尋ねない
  return async (s: State, act: (body: Record<string, unknown>) => Promise<Result | null>, open: (id: string) => void) => {
    if (notice() !== "on") return;
    const ids = waiting(s).map((d) => d.id).filter((id) => !settled.has(id));
    if (!last && !ids.length) return;
    last ||= { key: crypto.randomUUID(), ids, tries: 0 };
    const { key, ids: asked } = last;
    let r: Result | null;
    try {
      r = await act({ action: "notify", key, ids: asked });
    } catch {
      if (++last.tries >= 5) last = undefined; // 断られ続ける組にこだわらず、いまの一覧で組み直す
      return; // 次の読み直しで、同じ鍵のまま送り直す
    }
    last = undefined;
    for (const id of asked) settled.add(id);
    for (const id of r?.claimed || []) {
      const d = s.decisions.find((x) => x.id === id);
      show(s, id, d, open);
    }
  };
}

function show(s: State, id: string, d: Decision | undefined, open: (id: string) => void) {
  const N = api();
  if (!N) return;
  try {
    const n = new N(d?.kind === "proposal" ? "次の課題の提案があります" : "あなたの判断が必要です", { body: `${s.workspace.name}: ${d?.question || ""}`, tag: `flywheel-${s.workspace.dir}-${id}`, icon: "/mark.svg" });
    n.onclick = () => {
      window.focus();
      open(id);
      n.close();
    };
  } catch {
    broken = N; // 判断は画面に残る。続きは、通知を作れるほかの画面に任せる
  }
}

