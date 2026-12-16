import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { ChatWaitingItem, ChatWaitingRequest } from "../api/types.gen.ts";
import { GREETING_MIN_MS } from "../screens/waiting/greeting.ts";
import type { NotifiedWaiting, compareWaiting } from "./waitingNotification.ts";

const stamp = (name: string) => `flywheel.lastChat.${name}`;
function left(name: string) {
  try {
    localStorage.setItem(stamp(name), String(Date.now()));
  } catch {
    // 保存できないブラウザでも待ちの通知は続ける。
  }
}
function returned(name: string) {
  try {
    const last = localStorage.getItem(stamp(name));
    return !!last && Date.now() - Number(last) >= GREETING_MIN_MS;
  } catch {
    return false;
  }
}

const shorten = (text: string) => Array.from(text).slice(0, 500).join("");
function item(w: NotifiedWaiting): ChatWaitingItem {
  return {
    key: w.key,
    challenge_id: w.challengeId,
    kind_label: shorten(w.kindWord),
    challenge_title:
      w.challengeTitle === null ? null : shorten(w.challengeTitle),
  };
}

// 枠ごとに1つ。通常の送信はエージェントごとに順番を保ち、409の間だけ最新の集まりにまとめる。
export class ChatWaiting {
  private agent?: string;
  private current = new Map<string, NotifiedWaiting[]>();
  private loaded = false;
  private returns = new Set<string>();
  private queues = new Map<string, ChatWaitingRequest[]>();
  private retries = new Map<
    string,
    { timer: ReturnType<typeof setTimeout>; back: boolean }
  >();

  private refresh: () => void;
  constructor(refresh: () => void) {
    this.refresh = refresh;
  }

  listen() {
    const hide = () => {
      if (this.agent) left(this.agent);
    };
    const visibility = () => {
      if (document.visibilityState === "hidden") hide();
      else if (this.agent && returned(this.agent)) {
        this.returns.add(this.agent);
        this.flush(new Set());
      }
    };
    window.addEventListener("pagehide", hide);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      window.removeEventListener("pagehide", hide);
      document.removeEventListener("visibilitychange", visibility);
      for (const { timer } of this.retries.values()) clearTimeout(timer);
      this.retries.clear();
      this.queues.clear();
    };
  }

  update(
    agent: string | undefined,
    result: ReturnType<typeof compareWaiting>,
    loaded: boolean,
  ) {
    if (this.agent !== agent) {
      if (this.agent) left(this.agent);
      this.agent = agent;
      if (agent && returned(agent)) this.returns.add(agent);
    }
    this.current = result.current;
    this.loaded = loaded;
    this.flush(result.changed);
  }

  private request(name: string, back: boolean): ChatWaitingRequest {
    return {
      waiting: this.current.get(name)?.map(item) ?? null,
      ...(back ? { returned: true } : {}),
    };
  }

  private flush(changed: Set<string>) {
    if (!this.loaded) return;
    for (const name of new Set([...changed, ...this.returns])) {
      const back = this.returns.has(name);
      const retry = this.retries.get(name);
      if (retry) {
        retry.back ||= back;
        continue;
      }
      const req = this.request(name, back);
      const queue = this.queues.get(name);
      if (queue) queue.push(req);
      else void this.send(name, req);
    }
    this.returns.clear();
  }

  private async send(name: string, first: ChatWaitingRequest) {
    const queue = [first];
    this.queues.set(name, queue);
    // 送信中に届いた増減も順に送る。減った直後に同じ鍵が戻った場合も取りこぼさない。
    let req = queue.shift();
    while (req) {
      try {
        const message = await api.chatWaiting(name, req);
        if (message && name === this.agent) this.refresh();
      } catch (e) {
        if (e instanceof ApiError && e.status === 409) {
          if (this.queues.get(name) === queue)
            this.retry(name, !!req.returned || queue.some((r) => r.returned));
          break;
        }
      }
      if (this.queues.get(name) !== queue) return;
      req = queue.shift();
    }
    this.queues.delete(name);
  }

  private retry(name: string, back: boolean) {
    const timer = setTimeout(async () => {
      let ready = false;
      try {
        const chat = await api.chat(name);
        ready = chat.state !== "replying" && chat.additions.length === 0;
      } catch {
        // 読み取りの失敗では返事が終わったとみなさない。
      }
      const pending = this.retries.get(name);
      if (!pending) return;
      if (ready && (pending.back || this.current.has(name))) {
        this.retries.delete(name);
        void this.send(name, this.request(name, pending.back));
      } else this.retry(name, pending.back);
    }, 2000);
    this.retries.set(name, { timer, back });
  }
}
