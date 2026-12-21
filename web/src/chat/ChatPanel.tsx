import {
  type CSSProperties,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { api } from "../api/client.ts";
import type {
  ChatMessage,
  ChatPostRequest,
  ChatResponse,
  ChatSettings,
} from "../api/types.gen.ts";
import { SEND_HINT } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { ErrorText } from "../parts/ErrorText.tsx";
import { Loading } from "../parts/Loading.tsx";
import { prototypeHref } from "../prototypeHref.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { formatUsd } from "../usd.ts";
import { ActivityList } from "./ActivityList.tsx";
import { ChatRuntimeControls, useChatRuntime } from "./ChatRuntimeControls.tsx";
import { AnswerBubble, PromptView } from "./PromptView.tsx";
import { SessionList } from "./SessionList.tsx";
import { COMPACT_COMMAND, parseCompact } from "./compact.ts";
import { compactErrorText, errorText } from "./errorText.ts";
import { decisionsHref } from "./flywheelHref.ts";
import { type ReplyPart, splitReply } from "./segments.ts";
import {
  CHAT_ADDITIONS_LABEL,
  CHAT_ADDITION_HINT,
  CHAT_ADDITION_STATE_TEXTS,
  CHAT_COMPACT_UNSUPPORTED_TEXT,
  CHAT_DELIVERY_TEXTS,
  CHAT_REPLYING_TEXT,
  CHAT_STATE_TEXTS,
  chatCompactResultText,
} from "./texts.ts";

// いま見ているもの（開いている課題かタスク）。どちらも開いていなければ呼び出し側が null にする。
export interface Viewing {
  challengeId: string;
  taskId: string | null;
  title: string | null;
}

/** 送信ショートカットの修飾キーが Cmd（macOS 系）か Ctrl か。 */
// 対話の欄の入力欄で候補に出すコマンド。欄の発言は見出しに包まれて先頭が「/」にならないので、
// /clear は「新しい会話」へ、/compact は専用の口（POST …/chat/compact）へ写す。ほかの「/」の文は普通の発言。
// /compact は Claude Code の会話だけで使える（Codex の会話では候補に出さない）。
const CLEAR_COMMAND = "/clear";
const COMMANDS = [
  { name: CLEAR_COMMAND, hint: "会話を消して新しく始める", claudeOnly: false },
  {
    name: COMPACT_COMMAND,
    hint: "会話を要約して続ける（続けて残してほしいことを書けます）",
    claudeOnly: true,
  },
];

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

const COPY_ICON = (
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
);

// コピーは吹き出しごと。分かれた返事では、その吹き出しの文だけをコピーする。
function CopyActions({ body }: { body: string }) {
  const [copyResult, setCopyResult] = useState<{
    body: string;
    ok: boolean;
  } | null>(null);
  if (body === "") return null;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(body);
      setCopyResult({ body, ok: true });
    } catch {
      setCopyResult({ body, ok: false });
    }
  };
  return (
    <div className="chat-message-actions">
      <button
        type="button"
        className="chat-copy"
        aria-label="メッセージをコピー"
        title="メッセージをコピー"
        onClick={() => void copy()}
      >
        {COPY_ICON}
      </button>
      {copyResult?.body === body ? (
        <output>
          {copyResult.ok ? "コピーしました" : "コピーできませんでした"}
        </output>
      ) : null}
    </div>
  );
}

// 返事の 1 つの吹き出し（問いの所で区切った 1 区切り）。
function ReplyBubble({
  part,
  m,
  agentName,
  onAnswered,
}: {
  part: ReplyPart;
  m: ChatMessage;
  agentName: string;
  onAnswered: () => void;
}) {
  // 試作の置き場の下を指すリンクは、その会話のワークスペースの試作を配る口の URL に直す
  const mapHref = (url: string) => prototypeHref(agentName, url);
  const note = CHAT_STATE_TEXTS[m.state];
  return (
    <li
      className="chat-message chat-orchestrator"
      data-testid="chat-message-orchestrator"
    >
      {part.body !== "" ? (
        <Markdown text={part.body} mapHref={mapHref} />
      ) : null}
      <ActivityList activity={part.activity} />
      {part.prompts.map((p) => (
        <PromptView
          key={p.id}
          agentName={agentName}
          prompt={p}
          onAnswered={onAnswered}
        />
      ))}
      {part.last && note !== undefined ? (
        <p className="chat-state" data-state={m.state} data-testid="chat-state">
          {note}
        </p>
      ) : null}
      <CopyActions body={part.body} />
    </li>
  );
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
  if (m.role === "orchestrator" && m.kind === "compact") {
    // 圧縮の結果の行。普通の返事の文（返事を待っています・止めました など）は重ねない。
    return (
      <li
        className="chat-message chat-orchestrator"
        data-testid="chat-compact-result"
      >
        <p
          className="chat-state"
          data-state={m.state}
          data-testid="chat-compact-state"
        >
          {chatCompactResultText(m.state, m.body)}
        </p>
        {m.prompts.map((p) => (
          <PromptView
            key={p.id}
            agentName={agentName}
            prompt={p}
            onAnswered={onAnswered}
          />
        ))}
      </li>
    );
  }
  if (m.role === "orchestrator") {
    // 返事は問いの所で区切って、出た順に並べる（返事の行は 1 つのまま）
    return (
      <>
        {splitReply(m, CHAT_STATE_TEXTS[m.state] !== undefined).map((part) =>
          part.kind === "reply" ? (
            <ReplyBubble
              key={part.key}
              part={part}
              m={m}
              agentName={agentName}
              onAnswered={onAnswered}
            />
          ) : part.kind === "question" ? (
            <li
              key={part.key}
              className="chat-message chat-orchestrator"
              data-testid="chat-question"
            >
              <PromptView
                agentName={agentName}
                prompt={part.prompt}
                onAnswered={onAnswered}
              />
            </li>
          ) : (
            <li
              key={part.key}
              className="chat-message chat-owner"
              data-testid="chat-answer"
            >
              <AnswerBubble prompt={part.prompt} />
            </li>
          ),
        )}
      </>
    );
  }
  // 試作の置き場の下を指すリンクは、その会話のワークスペースの試作を配る口の URL に直す
  const mapHref = (url: string) =>
    prototypeHref(agentName, url) ?? decisionsHref(agentName, url);
  const delivery =
    m.role === "owner" ? CHAT_DELIVERY_TEXTS[m.delivery] : undefined;
  return (
    <li
      className={`chat-message chat-${m.role}`}
      data-testid={`chat-message-${m.role}`}
    >
      {m.role === "flywheel" ? (
        // flywheel（サーバー）が決まった形で出した文。状態の文も読まれ方の文も出さない。
        <>
          <span className="chat-role-label" data-testid="chat-role-label">
            flywheel
          </span>
          {/* 画面内の行き先のリンクは、flywheel の文だけに許す（実行エンジンの返事には許さない） */}
          <Markdown
            text={m.body}
            mapHref={(url) => mapHref(url) ?? decisionsHref(agentName, url)}
          />
        </>
      ) : (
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
      )}
      <CopyActions body={m.body} />
    </li>
  );
}

// 共通の枠の右の、選んだエージェントの対話の欄。たたんだ状態は枠（Shell）が持つ。
export function ChatPanel({
  waitingRevision,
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
  waitingRevision?: number;
  live: LiveState;
  agentName: string;
  open: boolean;
  onToggle: () => void;
  viewing: Viewing | null;
  // 値が変わるたびに入力の場所へフォーカスを移す（0 は未要求）。
  focusRequest: number;
  width: number | null;
  text: string;
  updateText: (update: (current: string) => string) => void;
  busy: boolean;
  lock: () => boolean;
  unlock: () => void;
}) {
  // 会話を替えるたびに進める。読み取りの対象が変わり、替える前に始めた読み取りの結果は出ない。
  const [conversation, setConversation] = useState(0);
  const { result, reload } = useScreenData(
    live,
    agentName,
    (signal) => api.chat(agentName, signal),
    [conversation],
    waitingRevision,
    true,
  );
  // 読み直しに失敗しても、最後に読めた値（会話の 3 つと枠）を出し続けるために、エージェントごとに持つ。
  const lastReady = useRef<{ agent: string; data: ChatResponse } | null>(null);
  // 会話を替えた時点で読んでいたデータ。これと同じものでは、前の会話の値を覚え直さない。
  const forgotten = useRef<ChatResponse | null>(null);
  if (result.state === "ready" && result.data !== forgotten.current)
    lastReady.current = { agent: agentName, data: result.data };
  // 新しい会話・続けた会話の直後は、前の会話の値を読み直しの失敗時にも出さない（枠は残す）。
  const forgetConversation = () => {
    setConversation((n) => n + 1);
    forgotten.current = lastReady.current?.data ?? null;
    if (lastReady.current)
      lastReady.current = {
        agent: lastReady.current.agent,
        data: { ...lastReady.current.data, usage: null },
      };
  };
  const valueSource =
    result.state === "ready"
      ? result.data
      : lastReady.current?.agent === agentName
        ? lastReady.current.data
        : null;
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
    valueSource ? (valueSource.engine ?? "claude") : undefined,
    valueSource?.rate_limits,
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
  // 最初の発言より先に、flywheel の知らせか名前の保存が会話を作ったら（発言が 0 件か、すべて flywheel の文）、
  // 選択済みの設定をその会話に結び付ける。オーナーの発言がある別の会話へ移ったときは、以前の会話の設定を引き継がない。
  useLayoutEffect(() => {
    if (result.state !== "ready") return;
    const { messages } = result.data;
    setSettingsDraft((draft) => {
      if (!draft || draft.session === session) return draft;
      if (
        draft.session === null &&
        session !== null &&
        messages.every((m) => m.role === "flywheel")
      )
        return { session, value: draft.value };
      return null;
    });
  }, [result, session]);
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
  // 「回答済みの問い」の行の開け閉めの後は、実際の位置で追従を続けるか決め直す
  // （短い会話や下端では scroll イベントが起きず、クリックで外した追従が戻らない。toggle は伝わらないので捕まえる）
  // biome-ignore lint/correctness/useExhaustiveDependencies: 欄が描かれたら付ける
  useLayoutEffect(() => {
    const box = log.current;
    if (!box) return;
    const onToggle = (e: Event) => {
      if (!(e.target as Element).closest?.(".chat-answered")) return;
      if (box.hidden) return;
      const latest = atBottom(box);
      follow.current = latest;
      lastTop.current = box.scrollTop;
      setAtLatest(latest);
    };
    box.addEventListener("toggle", onToggle, true);
    return () => box.removeEventListener("toggle", onToggle, true);
  }, [open]);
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
        <button
          type="button"
          className="chat-fold"
          aria-label="対話の欄を開く"
          aria-expanded={false}
          onClick={onToggle}
        >
          «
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
  const replying =
    chat !== null &&
    (chat.state === "replying" || messages.some((m) => m.state === "replying"));
  // 返事の合間でも、まだ読まれていない追加の指示があれば、サーバは発言を追加の指示として受ける。返事の途中と
  // 同じに扱う（/clear・設定の変更・新しい会話は受けない）。
  const engaged = replying || (chat?.additions?.length ?? 0) > 0;

  const run = async (
    f: () => Promise<unknown>,
    toText: (e: unknown) => string = errorText,
  ) => {
    if (!lock()) return;
    setError(null);
    try {
      await f();
    } catch (e) {
      setError(toText(e));
    } finally {
      unlock();
      reload();
    }
  };

  // 入力欄の先頭が「/」で、空白を含まず候補の頭と合うときだけ候補を出す。
  // Codex の会話（会話が無いときも engine に従う）では /compact を出さない。
  const codex = valueSource?.engine === "codex";
  const commands = /^\/\S*$/.test(text)
    ? COMMANDS.filter(
        (c) =>
          !(c.claudeOnly && codex) &&
          c.name !== text &&
          c.name.startsWith(text),
      )
    : [];

  const send = () => {
    const t = text.trim();
    if (t === "" || busy || composing.current || result.state === "loading")
      return;
    // 返事の途中の /clear は、会話を閉じられない（サーバが 409 で断る）ので送らない。
    if (t === CLEAR_COMMAND && engaged) return;
    const compact = parseCompact(t);
    // 圧縮も、返事か圧縮の進行中と、まだ読まれていない追加の指示がある間は送れない（追加の指示にもしない）。
    if (compact !== null && engaged) return;
    if (compact !== null) {
      // engine がまだ読めていないときは決めつけず、口へ送ってサーバの判定に従う。
      if (codex) {
        setError(CHAT_COMPACT_UNSUPPORTED_TEXT);
        return;
      }
      follow.current = true;
      setListOpen(false);
      void run(async () => {
        await api.chatCompact(agentName, {
          instructions: compact.instructions,
        });
        // 送っている間に打ち足した分は消さない。選びかけのモデルと effort は次の発言まで持ち越す。
        updateText((cur) => (cur.trim() === t ? "" : cur));
      }, compactErrorText);
      return;
    }
    if (t === CLEAR_COMMAND) {
      // /clear は発言として送らず「新しい会話」に写す（会話の識別をストアが持つため）。
      setListOpen(false);
      void run(async () => {
        await api.chatNew(agentName);
        forgetConversation();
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
      // 送信中に会話の識別が付いても、送信済みの変更だけを消す。
      // 設定を付けなかった発言（追加の指示）では消さず、次の発言へ持ち越す。
      if (req.settings !== undefined)
        setSettingsDraft((current) =>
          current?.value === settingsDraft?.value ? null : current,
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
      style={
        (width === null
          ? {}
          : { "--chat-width": `${width}px` }) as CSSProperties
      }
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
              void run(async () => {
                await api.chatNew(agentName);
                forgetConversation();
              });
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
          onNamedNewSession={reload}
          onResumed={() => {
            setListOpen(false);
            forgetConversation();
          }}
        />
      ) : null}
      {/* 一覧を開いている間も欄の記録は残し、確認に書きかけた文を失わない */}
      <div
        className="chat-log"
        data-testid="chat-log"
        aria-busy={result.state === "loading"}
        ref={log}
        hidden={listOpen}
        onClickCapture={(e) => {
          // 回答済みの問いの行を開け閉めするときは、追従を外す（開いた行が表示範囲の外へ押し出されない）
          if ((e.target as Element).closest?.(".chat-answered > summary"))
            follow.current = false;
        }}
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
          {/* 会話が空のときは何も出さない（試作 v8。冒頭の案内の文はオーナーの決定 2026-12-08 で消した）。 */}
          {messages.length > 0 ? (
            <ol className="chat-messages">
              {messages.map((m) => (
                <MessageView
                  key={m.id}
                  m={m}
                  agentName={agentName}
                  onAnswered={reload}
                />
              ))}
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
        usage={valueSource?.usage ?? undefined}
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
          {/* 送るボタンは試作 v8 の淡い枠（主のボタンの橙の塗りから外す。オーナーの決定 2026-12-08）。 */}
          <button
            type="submit"
            className="chat-send"
            disabled={
              busy ||
              text.trim() === "" ||
              result.state === "loading" ||
              (engaged &&
                (text.trim() === CLEAR_COMMAND || parseCompact(text) !== null))
            }
          >
            送る
          </button>
        </div>
      </form>
    </aside>
  );
}
