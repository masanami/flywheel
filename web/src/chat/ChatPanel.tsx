import {
  type CSSProperties,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { NoticeItem } from "../NoticeItem.tsx";
import { api } from "../api/client.ts";
import type {
  ChatMessage,
  ChatPostRequest,
  ChatSettings,
} from "../api/types.gen.ts";
import { SEND_HINT } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { type NoticeLine, noticeLine } from "../notices.ts";
import { ErrorText } from "../parts/ErrorText.tsx";
import { Loading } from "../parts/Loading.tsx";
import { useScreenData } from "../shell/useScreenData.ts";
import { formatUsd } from "../usd.ts";
import { useNotices } from "../useNotices.ts";
import { ActivityList } from "./ActivityList.tsx";
import { ChatRuntimeControls, useChatRuntime } from "./ChatRuntimeControls.tsx";
import { PromptView } from "./PromptView.tsx";
import { SessionList } from "./SessionList.tsx";
import { errorText } from "./errorText.ts";
import {
  CHAT_ADDITIONS_LABEL,
  CHAT_ADDITION_HINT,
  CHAT_ADDITION_STATE_TEXTS,
  CHAT_DELIVERY_TEXTS,
  CHAT_EMPTY_TEXT,
  CHAT_NOTICE_LIMIT,
  CHAT_REPLYING_TEXT,
  CHAT_STATE_TEXTS,
} from "./texts.ts";

type Entry =
  | { kind: "message"; message: ChatMessage }
  | { kind: "notice"; line: NoticeLine };

// 欄に出す知らせ。会話が開いている（started_at がある）ときは、会話の始まりより後のものだけ。
// 会話が無いときは、直近の CHAT_NOTICE_LIMIT 件まで。どちらも時刻の古い順に返す。
export function noticesForPanel(
  lines: readonly NoticeLine[],
  startedAt: string | null,
): NoticeLine[] {
  const t = (l: NoticeLine) => Date.parse(l.at);
  const byTime = [...lines].sort((a, b) => t(a) - t(b));
  if (startedAt !== null) {
    const start = Date.parse(startedAt);
    return byTime.filter((l) => t(l) > start);
  }
  return byTime.slice(-CHAT_NOTICE_LIMIT);
}

// 発言（id の順）の間へ、知らせを時刻の順に差し込む。知らせは発言の表に書かず、画面の側で並べるだけ。
function interleave(
  messages: readonly ChatMessage[],
  notices: readonly NoticeLine[],
): Entry[] {
  const out: Entry[] = [];
  let i = 0;
  for (const m of messages) {
    while (
      i < notices.length &&
      Date.parse((notices[i] as NoticeLine).at) < Date.parse(m.created_at)
    ) {
      out.push({ kind: "notice", line: notices[i++] as NoticeLine });
    }
    out.push({ kind: "message", message: m });
  }
  while (i < notices.length) {
    out.push({ kind: "notice", line: notices[i++] as NoticeLine });
  }
  return out;
}

// いま見ているもの（開いている課題かタスク）。どちらも開いていなければ呼び出し側が null にする。
export interface Viewing {
  challengeId: string;
  taskId: string | null;
  title: string | null;
}

/** 送信ショートカットの修飾キーが Cmd（macOS 系）か Ctrl か。 */
// 対話の欄の入力欄で候補に出すコマンド。実測（Claude Code 2.1.336）で、欄の発言は見出しに包まれて
// 先頭が「/」にならないため /compact は効かず、候補は /clear だけ。
const CLEAR_COMMAND = "/clear";
const COMMANDS = [{ name: CLEAR_COMMAND, hint: "会話を消して新しく始める" }];

export function isMacLike(): boolean {
  const nav = globalThis.navigator;
  if (!nav) return false;
  // キーの修飾は実際の入力機器に合わせるため、platform を先に見る。
  const platform =
    nav.platform ||
    (nav as Navigator & { userAgentData?: { platform?: string } }).userAgentData
      ?.platform ||
    "";
  return /mac|iphone|ipad/i.test(platform);
}

// 送るときの viewing。無いものは省く。
export function postViewing(v: Viewing | null): ChatPostRequest["viewing"] {
  if (v === null) return undefined;
  return {
    challenge_id: v.challengeId,
    ...(v.taskId !== null ? { task_id: v.taskId } : {}),
  };
}

function MessageView({
  m,
  agentName,
  onAnswered,
}: {
  m: ChatMessage;
  agentName: string;
  onAnswered: () => void;
}) {
  const [copyResult, setCopyResult] = useState<{
    body: string;
    ok: boolean;
  } | null>(null);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(m.body);
      setCopyResult({ body: m.body, ok: true });
    } catch {
      setCopyResult({ body: m.body, ok: false });
    }
  };
  const note =
    m.role === "orchestrator" ? CHAT_STATE_TEXTS[m.state] : undefined;
  const delivery =
    m.role === "owner" ? CHAT_DELIVERY_TEXTS[m.delivery] : undefined;
  return (
    <li
      className={`chat-message chat-${m.role}`}
      data-testid={`chat-message-${m.role}`}
    >
      {m.role === "owner" ? (
        <>
          <p className="chat-owner-body">{m.body}</p>
          {delivery !== undefined ? (
            <p
              className="hint chat-delivery"
              data-delivery={m.delivery}
              data-testid="chat-delivery"
            >
              {delivery}
            </p>
          ) : null}
        </>
      ) : (
        <>
          {m.body !== "" ? <Markdown text={m.body} /> : null}
          <ActivityList activity={m.activity} />
          {m.prompts.map((p) => (
            <PromptView
              key={p.id}
              agentName={agentName}
              prompt={p}
              onAnswered={onAnswered}
            />
          ))}
          {note !== undefined ? (
            <p
              className="chat-state"
              data-state={m.state}
              data-testid="chat-state"
            >
              {note}
            </p>
          ) : null}
        </>
      )}
      {m.body !== "" ? (
        <div className="chat-message-actions">
          <button
            type="button"
            className="chat-copy"
            aria-label="メッセージをコピー"
            title="メッセージをコピー"
            onClick={() => void copy()}
          >
            <svg
              aria-hidden="true"
              width="14"
              height="14"
              viewBox="0 0 16 16"
              fill="none"
              stroke="currentColor"
              strokeWidth="1.2"
            >
              <rect x="5" y="5" width="9" height="9" rx="1.5" />
              <path d="M11 3V2H2V11H3" />
            </svg>
          </button>
          {copyResult?.body === m.body ? (
            <output>
              {copyResult.ok ? "コピーしました" : "コピーできませんでした"}
            </output>
          ) : null}
        </div>
      ) : null}
    </li>
  );
}

// 共通の枠の右の、選んだエージェントの対話の欄。たたんだ状態は枠（Shell）が持つ。
export function ChatPanel({
  live,
  agentName,
  open,
  onToggle,
  viewing,
  focusRequest,
  width,
  text,
  updateText,
  busy,
  lock,
  unlock,
}: {
  live: LiveState;
  agentName: string;
  open: boolean;
  onToggle: () => void;
  viewing: Viewing | null;
  // 値が変わるたびに入力の場所へフォーカスを移す（0 は未要求）。
  focusRequest: number;
  width: number;
  text: string;
  updateText: (update: (current: string) => string) => void;
  busy: boolean;
  lock: () => boolean;
  unlock: () => void;
}) {
  const { result, reload } = useScreenData(live, agentName, () =>
    api.chat(agentName),
  );
  const notices = useNotices(agentName);
  const [error, setError] = useState<string | null>(null);
  const [listOpen, setListOpen] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const menuId = useId();
  const menu = useRef<HTMLDivElement>(null);
  const menuButton = useRef<HTMLButtonElement>(null);
  // ☰ のメニューは、Escape・メニューの外側のクリックでも閉じる。
  useEffect(() => {
    if (!menuOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.isComposing) return;
      const active = document.activeElement;
      // フォーカスがメニューか ☰ にあるときだけ ☰ へ戻す（入力欄で打っている途中の文を奪わない）。
      const inside =
        active !== null &&
        (menu.current?.contains(active) || menuButton.current === active);
      setMenuOpen(false);
      if (inside) menuButton.current?.focus();
    };
    const onPointer = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (
        target &&
        (menu.current?.contains(target) || menuButton.current?.contains(target))
      )
        return;
      setMenuOpen(false);
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onPointer);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onPointer);
    };
  }, [menuOpen]);
  // たたむときはメニューも閉じる（開き直したときに前のメニューが残らない）。
  const collapse = () => {
    setMenuOpen(false);
    onToggle();
  };
  const input = useRef<HTMLTextAreaElement>(null);
  const runtime = useChatRuntime(
    agentName,
    open,
    result.state === "ready" ? result.data.engine : undefined,
  );
  const [settingsDraft, setSettingsDraft] = useState<{
    session: string | null;
    value: ChatSettings;
  } | null>(null);
  const composing = useRef(false);
  const measureInput = () => {
    const el = input.current;
    if (!el) return;
    const top = el.scrollTop;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight + el.offsetHeight - el.clientHeight}px`;
    el.scrollTop = top;
  };
  // 文の増減と横幅の変化（折り返し）に応じて入力欄を伸縮させる。
  // biome-ignore lint/correctness/useExhaustiveDependencies: 文や表示状態に応じて測り直す
  useLayoutEffect(measureInput, [text, open]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: 入力欄が再表示されたときに監視し直す
  useLayoutEffect(() => {
    const el = input.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    let previous = el.clientWidth;
    const observer = new ResizeObserver(() => {
      if (el.clientWidth === previous) return;
      previous = el.clientWidth;
      measureInput();
    });
    observer.observe(el);
    return () => observer.disconnect();
  }, [open]);

  // biome-ignore lint/correctness/useExhaustiveDependencies: フォーカスの合図は focusRequest だけ
  useEffect(() => {
    const el = input.current;
    if (focusRequest > 0 && open && el) {
      el.focus();
      // 入れた書き出しの後ろから続きを書けるよう、カーソルは末尾へ置く
      el.setSelectionRange(el.value.length, el.value.length);
    }
  }, [focusRequest]);

  // 答えを待つ確認のうち先頭（いちばん古いもの）が変わったら、欄の見える位置まで送る（flywheel#1303）。
  // 同時に 2 件出たときは古いほうへ送り、それに答え終えたら次へ送る。
  // 欄をたたんでいる間・一覧を開いている間に出た分は、見えるようになったときに送る。
  const log = useRef<HTMLDivElement>(null);
  const scrolledTo = useRef<number | null>(null);
  const content = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  const lastTop = useRef(0);
  const lastLog = useRef<HTMLDivElement | null>(null);
  const [atLatest, setAtLatest] = useState(true);
  const lastSession = useRef<string | null>(null);
  const firstPending =
    result.state === "ready"
      ? result.data.messages
          .flatMap((m) => m.prompts)
          .filter((p) => p.state === "pending")
          .reduce<number | null>(
            (min, p) => (min === null || p.id < min ? p.id : min),
            null,
          )
      : null;
  const session = result.state === "ready" ? result.data.session_id : null;
  // 別の会話へ移ったら、送っていない設定を以前の会話から引き継がない。
  useEffect(() => {
    if (result.state === "ready") {
      setSettingsDraft((draft) =>
        draft && draft.session !== result.data.session_id ? null : draft,
      );
    }
  }, [result]);
  const atBottom = (box: HTMLDivElement) =>
    box.scrollHeight - box.clientHeight - box.scrollTop <= 24;
  const syncScroll = () => {
    const box = log.current;
    if (!box || box.hidden) return;
    if (follow.current) box.scrollTop = box.scrollHeight;
    lastTop.current = box.scrollTop;
    setAtLatest(atBottom(box));
  };
  // 新しい確認が最優先。それ以外は下端にいたときだけ追従する。
  useLayoutEffect(() => {
    const box = log.current;
    if (!box || box.hidden) return;
    if (lastLog.current !== box) {
      lastLog.current = box;
      box.scrollTop = lastTop.current;
      scrolledTo.current = null;
    }
    if (lastSession.current !== session) {
      lastSession.current = session;
      follow.current = true;
      scrolledTo.current = null;
    }
    if (firstPending !== null && scrolledTo.current !== firstPending) {
      scrolledTo.current = firstPending;
      box
        .querySelector(`[data-prompt-id="${firstPending}"]`)
        ?.scrollIntoView?.({ block: "nearest" });
      // 既に確認が見えていればスクロールイベントは発生しない。
      // 確認への移動後の実際の位置を基準に、追従を続けるか決める。
      follow.current = atBottom(box);
      lastTop.current = box.scrollTop;
      setAtLatest(follow.current);
      return;
    }
    syncScroll();
  });
  // biome-ignore lint/correctness/useExhaustiveDependencies: 表示状態が変わったら監視し直す
  useLayoutEffect(() => {
    const box = log.current;
    if (
      !box ||
      box.hidden ||
      !content.current ||
      typeof ResizeObserver === "undefined"
    )
      return;
    const observer = new ResizeObserver(syncScroll);
    observer.observe(box);
    observer.observe(content.current);
    return () => observer.disconnect();
  }, [open, listOpen]);

  if (!open) {
    return (
      <aside className="chat-panel chat-collapsed" data-testid="chat-panel">
        <button type="button" aria-expanded={false} onClick={onToggle}>
          対話の欄を開く
        </button>
      </aside>
    );
  }

  const chat = result.state === "ready" ? result.data : null;
  const requestedSettings =
    settingsDraft && settingsDraft.session === session
      ? settingsDraft.value
      : undefined;
  const settings = requestedSettings ??
    chat?.settings ?? { model: "", effort: "" };
  const messages = chat ? [...chat.messages].sort((a, b) => a.id - b.id) : [];
  const entries = interleave(
    messages,
    noticesForPanel(
      notices.map((n) => noticeLine(n, agentName)),
      chat?.started_at ?? null,
    ),
  );
  const replying =
    chat !== null &&
    (chat.state === "replying" || messages.some((m) => m.state === "replying"));
  // 返事の合間でも、まだ読まれていない追加の指示があれば、サーバは発言を追加の指示として受ける。返事の途中と
  // 同じに扱う（/clear・設定の変更・新しい会話は受けない）。
  const engaged = replying || (chat?.additions?.length ?? 0) > 0;

  const run = async (f: () => Promise<unknown>) => {
    if (!lock()) return;
    setError(null);
    try {
      await f();
    } catch (e) {
      setError(errorText(e));
    } finally {
      unlock();
      reload();
    }
  };

  // 入力欄の先頭が「/」で、空白を含まず候補の頭と合うときだけ候補を出す。
  const commands = /^\/\S*$/.test(text)
    ? COMMANDS.filter((c) => c.name !== text && c.name.startsWith(text))
    : [];

  const send = () => {
    const t = text.trim();
    if (t === "" || busy || composing.current || result.state === "loading")
      return;
    // 返事の途中の /clear は、会話を閉じられない（サーバが 409 で断る）ので送らない。
    if (t === CLEAR_COMMAND && engaged) return;
    if (t === CLEAR_COMMAND) {
      // /clear は発言として送らず「新しい会話」に写す（会話の識別をストアが持つため）。
      setListOpen(false);
      void run(async () => {
        await api.chatNew(agentName);
        updateText((cur) => (cur.trim() === t ? "" : cur));
      });
      return;
    }
    const req: ChatPostRequest = { text: t };
    const v = postViewing(viewing);
    if (v !== undefined) req.viewing = v;
    // 返事の途中に送る発言（追加の指示）では、モデルと effort を変えない。
    if (requestedSettings !== undefined && !engaged)
      req.settings = requestedSettings;
    follow.current = true;
    setListOpen(false);
    void run(async () => {
      await api.chatSend(agentName, req);
      // 送信済みの変更だけを消す。次回からは最新の会話設定を使う。
      setSettingsDraft((current) =>
        current === settingsDraft ? null : current,
      );
      // 送っている間に打ち足した分は消さない
      updateText((cur) => (cur.trim() === t ? "" : cur));
    });
  };

  return (
    <aside
      className="chat-panel"
      data-testid="chat-panel"
      aria-label="対話の欄"
      style={{ "--chat-width": `${width}px` } as CSSProperties}
    >
      <header className="chat-header">
        <button
          type="button"
          className="chat-fold"
          aria-label="対話の欄をたたむ"
          aria-expanded={true}
          onClick={collapse}
        >
          »
        </button>
        <h2>{agentName} との対話</h2>
        <button
          ref={menuButton}
          type="button"
          className="chat-menu"
          aria-label="メニュー"
          aria-expanded={menuOpen}
          aria-controls={menuOpen ? menuId : undefined}
          onClick={() => setMenuOpen((o) => !o)}
        >
          ☰
        </button>
      </header>
      {menuOpen ? (
        <div
          ref={menu}
          id={menuId}
          className="chat-meta"
          role="toolbar"
          aria-label="対話のメニュー"
        >
          {chat ? (
            <span data-testid="chat-cost">
              {formatUsd(chat.cost_usd, { dollar: true })}
              {chat.engine === "codex" ? "（API料金相当の概算）" : ""}
              {chat.cost_unknown ? "・一部不明" : ""}
            </span>
          ) : null}
          <button
            type="button"
            onClick={() => {
              setListOpen(true);
              setMenuOpen(false);
            }}
          >
            会話の一覧
          </button>
          <button
            type="button"
            disabled={busy || engaged}
            onClick={() => {
              setListOpen(false);
              setMenuOpen(false);
              void run(() => api.chatNew(agentName));
            }}
          >
            新しい会話
          </button>
        </div>
      ) : null}
      {viewing !== null && viewing.title !== null ? (
        <p className="chat-viewing" data-testid="chat-viewing">
          いま見ているもの: {viewing.title}
        </p>
      ) : null}
      {listOpen ? (
        <div className="chat-list-bar">
          <button
            type="button"
            aria-expanded={true}
            onClick={() => setListOpen(false)}
          >
            会話の一覧を閉じる
          </button>
        </div>
      ) : null}
      {listOpen ? (
        <SessionList
          live={live}
          agentName={agentName}
          resumeDisabled={busy || engaged}
          onResumed={() => {
            setListOpen(false);
            reload();
          }}
        />
      ) : null}
      {/* 一覧を開いている間も欄の記録は残し、確認に書きかけた文を失わない */}
      <div
        className="chat-log"
        data-testid="chat-log"
        ref={log}
        hidden={listOpen}
        onScroll={() => {
          const box = log.current;
          if (!box || box.hidden) return;
          const latest = atBottom(box);
          follow.current = latest;
          lastTop.current = box.scrollTop;
          setAtLatest(latest);
        }}
      >
        <div ref={content}>
          {result.state === "loading" ? <Loading /> : null}
          {result.state === "error" ? (
            <p data-testid="chat-load-error">{errorText(result.error)}</p>
          ) : null}
          {chat && messages.length === 0 ? <p>{CHAT_EMPTY_TEXT}</p> : null}
          {entries.length > 0 ? (
            <ol className="chat-messages">
              {entries.map((e) =>
                e.kind === "message" ? (
                  <MessageView
                    key={e.message.id}
                    m={e.message}
                    agentName={agentName}
                    onAnswered={reload}
                  />
                ) : (
                  <NoticeItem key={e.line.key} line={e.line} badge />
                ),
              )}
            </ol>
          ) : null}
          {replying && !messages.some((m) => m.state === "replying") ? (
            <p className="chat-state">{CHAT_REPLYING_TEXT}</p>
          ) : null}
        </div>
      </div>
      {!listOpen && !atLatest ? (
        <button
          type="button"
          className="chat-latest"
          onClick={() => {
            follow.current = true;
            const box = log.current;
            if (box) box.scrollTop = box.scrollHeight;
            setAtLatest(true);
          }}
        >
          最新のメッセージへ ↓
        </button>
      ) : null}
      {error !== null ? <ErrorText error={error} testId="chat-error" /> : null}
      {chat && chat.additions.length > 0 ? (
        <section
          className="chat-additions"
          aria-label={CHAT_ADDITIONS_LABEL}
          data-testid="chat-additions"
        >
          <ol>
            {chat.additions.map((a) => (
              <li key={a.id} data-state={a.state}>
                <p className="chat-owner-body">{a.body}</p>
                <p className="hint chat-delivery">
                  {CHAT_ADDITION_STATE_TEXTS[a.state] ?? a.state}
                </p>
                {a.state === "queued" ? (
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() =>
                      void run(() => api.chatCancelAddition(agentName, a.id))
                    }
                  >
                    取り消す
                  </button>
                ) : null}
              </li>
            ))}
          </ol>
        </section>
      ) : null}
      <ChatRuntimeControls
        runtime={runtime}
        settings={settings}
        usage={chat?.usage ?? undefined}
        disabled={busy || engaged || result.state !== "ready"}
        onChange={(value) => setSettingsDraft({ session, value })}
      />
      <form
        className="chat-form"
        onSubmit={(e) => {
          e.preventDefault();
          send();
        }}
      >
        {commands.length > 0 ? (
          <ul className="chat-commands" aria-label="コマンドの候補">
            {commands.map((c) => (
              <li key={c.name}>
                <button
                  type="button"
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => {
                    updateText(() => c.name);
                    input.current?.focus();
                  }}
                >
                  <code>{c.name}</code> {c.hint}
                </button>
              </li>
            ))}
          </ul>
        ) : null}
        <textarea
          ref={input}
          aria-label="オーケストレーターへの文"
          value={text}
          onChange={(e) => {
            const value = e.target.value;
            updateText(() => value);
          }}
          onCompositionStart={() => {
            composing.current = true;
          }}
          onCompositionEnd={() => {
            composing.current = false;
          }}
          onBlur={() => {
            composing.current = false;
          }}
          onKeyDown={(e) => {
            if (
              e.key !== "Enter" ||
              e.shiftKey ||
              e.altKey ||
              !(isMacLike()
                ? e.metaKey && !e.ctrlKey
                : e.ctrlKey && !e.metaKey) ||
              e.nativeEvent.isComposing ||
              e.keyCode === 229 ||
              composing.current
            )
              return;
            e.preventDefault();
            if (!e.repeat) send();
          }}
          aria-describedby="chat-send-hint"
          rows={2}
        />
        <div className="chat-actions">
          <small id="chat-send-hint">
            {SEND_HINT}
            {engaged ? ` ${CHAT_ADDITION_HINT}` : ""}
          </small>
          {engaged ? (
            <button
              type="button"
              disabled={busy}
              onClick={() => void run(() => api.chatStop(agentName))}
            >
              止める
            </button>
          ) : null}
          <button
            type="submit"
            disabled={
              busy ||
              text.trim() === "" ||
              result.state === "loading" ||
              (engaged && text.trim() === CLEAR_COMMAND)
            }
          >
            送る
          </button>
        </div>
      </form>
    </aside>
  );
}
