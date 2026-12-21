import { useLayoutEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { ChatSessionSummary } from "../api/types.gen.ts";
import { type CardState, STATE_LABELS } from "../labels.ts";
import type { LiveState } from "../live/useLive.ts";
import { ErrorText } from "../parts/ErrorText.tsx";
import { Loading } from "../parts/Loading.tsx";
import { When } from "../parts/When.tsx";
import { hrefOf } from "../shell/route.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { formatUsd } from "../usd.ts";
import { errorText } from "./errorText.ts";
import {
  CHAT_NAME_LIMIT,
  CHAT_NAME_LIMIT_TEXT,
  CHAT_NEW_SESSION_NAME_TEXT,
  CHAT_RESUME_UNAVAILABLE_TEXT,
  CHAT_SESSION_CURRENT_TEXT,
  CHAT_SESSION_JUST_STARTED_TEXT,
  CHAT_TRANSCRIPT_GONE_TEXT,
} from "./texts.ts";

// 記録の無い「いまの会話」の枠の書きかけの名前を持つ鍵（会話の識別は小文字の UUID なので、重ならない）。
const NEW_KEY = "(new)";

function without<T>(m: Readonly<Record<string, T>>, id: string) {
  const { [id]: _drop, ...rest } = m;
  return rest;
}

// 欄の会話の一覧。並びと出す会話はサーバが決めた順のまま出す（開いている会話が先頭）。画面が足すのは、応答に開いている
// 会話が無いときの、記録の無い「いまの会話」の枠だけ。課題の開け閉めは会話の識別ごとにここで持ち、一覧が読み直されても
// 保ち、一覧を閉じると（この部品が外れると）捨てる。
export function SessionList({
  live,
  agentName,
  resumeDisabled,
  onResumed,
  onNamedNewSession,
}: {
  live: LiveState;
  agentName: string;
  resumeDisabled: boolean;
  onResumed: () => void;
  // 記録の無いいまの会話に名前を付けて、会話の記録ができたとき（欄の会話を読み直す）。
  onNamedNewSession: () => void;
}) {
  const { result, reload } = useScreenData(live, agentName, (signal) =>
    api.chatSessions(agentName, signal),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(new Set());
  // 名前を書いている会話の識別 → 書きかけの文。キーがあれば入力欄を出す。
  const [drafts, setDrafts] = useState<Readonly<Record<string, string>>>({});
  const [nameErrors, setNameErrors] = useState<
    Readonly<Record<string, string>>
  >({});
  const [saving, setSaving] = useState<string | null>(null);

  // 記録の無い「いまの会話」の名前を書き始めたときに読んでいた一覧の会話の識別。
  // 読み直しのたびに、開いている会話が無い間は更新する（編集の途中で一覧に増えた閉じた会話も含める）。
  const baseIds = useRef<ReadonlySet<string>>(new Set());
  // 新しい会話の名前を保存している間に送った文（無ければ null）。保存で自分が作った会話へ書きかけを移さないために使う。
  const sendingNew = useRef<string | null>(null);
  const startEdit = (id: string, current: string) => {
    if (id === NEW_KEY && result.state === "ready")
      baseIds.current = new Set(result.data.sessions.map((s) => s.id));
    setDrafts((prev) => ({ ...prev, [id]: current }));
  };
  // 書いている間に、いまの会話が現れたら（読み直しの結果）: 前に読んだ一覧に無かった会話（最初の発言か flywheel の文で
  // 作られた）なら、書きかけをその会話の名前の欄へ移す。前に読んだ一覧にあった会話（「続ける」で開かれた）なら捨てる。
  useLayoutEffect(() => {
    if (result.state !== "ready") return;
    const open = result.data.sessions.find((x) => x.open);
    if (open === undefined) {
      baseIds.current = new Set(result.data.sessions.map((x) => x.id));
      return;
    }
    setDrafts((prev) => {
      const text = prev[NEW_KEY];
      if (text === undefined) return prev;
      const { [NEW_KEY]: _drop, ...rest } = prev;
      // 保存の応答より先に読み直しが終わったときは、送った文と同じ書きかけは自分が作った会話の分なので移さない。
      return baseIds.current.has(open.id) || sendingNew.current === text
        ? rest
        : { ...rest, [open.id]: text };
    });
    setNameErrors((prev) => without(prev, NEW_KEY));
  }, [result]);
  const setDraft = (id: string, text: string) =>
    setDrafts((prev) => ({ ...prev, [id]: text }));
  const cancelEdit = (id: string) => {
    setDrafts((prev) => without(prev, id));
    setNameErrors((prev) => without(prev, id));
  };
  const saveName = async (id: string) => {
    const text = drafts[id];
    if (text === undefined || nameLength(text) > CHAT_NAME_LIMIT) return;
    setSaving(id);
    setNameErrors((prev) => without(prev, id));
    try {
      if (id === NEW_KEY) {
        sendingNew.current = text;
        await api.chatNewSessionName(agentName, text);
        // 保存の応答を待つ間に書き足した文は残す（送った文と同じときだけ書きかけを消す）。
        setDrafts((prev) => (prev[id] === text ? without(prev, id) : prev));
        onNamedNewSession();
      } else {
        await api.chatSessionName(agentName, id, text);
        // 保存の応答を待つ間に書き足した文は残す（送った文と同じときだけ書きかけを消す）。
        setDrafts((prev) => (prev[id] === text ? without(prev, id) : prev));
      }
      reload();
    } catch (e) {
      if (id === NEW_KEY && e instanceof ApiError && e.code === "conflict") {
        sendingNew.current = null;
        // 開いている会話がすでにある。一覧を読み直し、書きかけは上の決まりで移すか捨てる。
        reload();
        onNamedNewSession();
      } else {
        setNameErrors((prev) => ({ ...prev, [id]: errorText(e) }));
      }
    } finally {
      sendingNew.current = null;
      setSaving(null);
    }
  };

  const toggle = (id: string) =>
    setExpanded((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  const resume = async (id: string) => {
    setBusy(true);
    setError(null);
    try {
      await api.chatResume(agentName, id);
      onResumed();
    } catch (e) {
      setError(
        e instanceof ApiError && e.code === "transcript_unavailable"
          ? CHAT_RESUME_UNAVAILABLE_TEXT
          : errorText(e),
      );
      reload();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="chat-log" data-testid="chat-sessions">
      {error !== null ? <ErrorText error={error} /> : null}
      {result.state === "loading" ? <Loading /> : null}
      {result.state === "error" ? <p>{errorText(result.error)}</p> : null}
      {result.state === "ready" ? (
        <ul className="chat-messages">
          {result.data.sessions.some((s) => s.open) ? null : (
            <NewSessionRow
              draft={drafts[NEW_KEY] ?? null}
              nameError={nameErrors[NEW_KEY] ?? null}
              nameBusy={saving !== null}
              onStartEdit={() => startEdit(NEW_KEY, "")}
              onDraft={(text) => setDraft(NEW_KEY, text)}
              onSaveName={() => void saveName(NEW_KEY)}
              onCancelEdit={() => cancelEdit(NEW_KEY)}
            />
          )}
          {result.data.sessions.map((s) => (
            <SessionRow
              key={s.id}
              agentName={agentName}
              session={s}
              disabled={busy || resumeDisabled}
              expanded={expanded.has(s.id)}
              draft={drafts[s.id] ?? null}
              nameError={nameErrors[s.id] ?? null}
              nameBusy={saving !== null}
              onToggle={() => toggle(s.id)}
              onStartEdit={() => startEdit(s.id, s.name)}
              onDraft={(text) => setDraft(s.id, text)}
              onSaveName={() => void saveName(s.id)}
              onCancelEdit={() => cancelEdit(s.id)}
              onResume={() => void resume(s.id)}
            />
          ))}
        </ul>
      ) : null}
    </div>
  );
}

function SessionRow({
  agentName,
  session: s,
  disabled,
  expanded,
  draft,
  nameError,
  nameBusy,
  onToggle,
  onResume,
  onStartEdit,
  onDraft,
  onSaveName,
  onCancelEdit,
}: {
  agentName: string;
  session: ChatSessionSummary;
  disabled: boolean;
  expanded: boolean;
  draft: string | null;
  nameError: string | null;
  nameBusy: boolean;
  onToggle: () => void;
  onResume: () => void;
  onStartEdit: () => void;
  onDraft: (text: string) => void;
  onSaveName: () => void;
  onCancelEdit: () => void;
}) {
  // 1 行目: 名前・最初の発言の先頭・「新しい会話(まだ発言なし)」の順に、あるものを出す（文字として出す）。
  const name =
    s.name !== ""
      ? s.name
      : s.first_message !== ""
        ? s.first_message
        : CHAT_NEW_SESSION_NAME_TEXT;
  const editing = draft !== null;
  const tooLong = draft !== null && nameLength(draft) > CHAT_NAME_LIMIT;
  const challengesId = `chat-session-challenges-${s.id}`;
  return (
    <li
      className={s.open ? "chat-session chat-session-current" : "chat-session"}
      data-testid="chat-session"
    >
      <div className="chat-session-line">
        {editing ? (
          <NameInput
            value={draft}
            tooLong={tooLong}
            busy={nameBusy}
            onDraft={onDraft}
            onSave={onSaveName}
            onCancel={onCancelEdit}
          />
        ) : (
          <span className="chat-session-name" title={name}>
            {name}
          </span>
        )}
        {editing ? (
          <>
            <button
              type="button"
              disabled={tooLong || nameBusy}
              onClick={onSaveName}
            >
              保存
            </button>
            <button type="button" disabled={nameBusy} onClick={onCancelEdit}>
              やめる
            </button>
          </>
        ) : s.open ? (
          <span className="chat-session-mark">{CHAT_SESSION_CURRENT_TEXT}</span>
        ) : s.transcript_available ? (
          <button type="button" disabled={disabled} onClick={onResume}>
            続ける
          </button>
        ) : null}
      </div>
      <div className="chat-session-line chat-session-meta hint">
        <span className="chat-session-facts">
          {s.last_message_at !== null ? (
            <>
              最後の発言 <When at={s.last_message_at} />
            </>
          ) : (
            CHAT_SESSION_JUST_STARTED_TEXT
          )}
          {s.challenges.length > 0 ? (
            <>
              ・
              <button
                type="button"
                className="chat-session-toggle"
                aria-expanded={expanded}
                aria-controls={challengesId}
                onClick={onToggle}
              >
                課題 {s.challenges.length} 件 {expanded ? "▾" : "▸"}
              </button>
            </>
          ) : null}
          ・
          {formatUsd(s.cost_usd, {
            dollar: true,
            note: s.engine === "codex" ? "estimated" : null,
          })}
          {s.cost_unknown ? "・一部不明" : ""}
        </span>
        <span className="chat-session-actions">
          {editing ? null : (
            <button type="button" onClick={onStartEdit}>
              名前を変える
            </button>
          )}{" "}
          {s.transcript_available ? (
            <a
              href={hrefOf({
                kind: "transcript",
                name: agentName,
                sessionId: s.id,
              })}
            >
              全文
            </a>
          ) : (
            <span>{CHAT_TRANSCRIPT_GONE_TEXT}</span>
          )}
        </span>
      </div>
      {tooLong ? (
        <p className="hint" role="alert" data-testid="chat-session-name-limit">
          {CHAT_NAME_LIMIT_TEXT}
        </p>
      ) : null}
      {nameError !== null ? <ErrorText error={nameError} /> : null}
      {s.challenges.length > 0 && expanded ? (
        <ul className="chat-session-challenges" id={challengesId}>
          {s.challenges.map((c) => (
            <li key={c.challenge_id}>
              {c.challenge_id}{" "}
              <a
                href={hrefOf({
                  kind: "challenge",
                  name: agentName,
                  id: c.challenge_id,
                  view: "tree",
                })}
              >
                {c.title}
              </a>{" "}
              <span className="hint">
                {STATE_LABELS[c.status as CardState] ?? c.status}
              </span>
            </li>
          ))}
        </ul>
      ) : null}
    </li>
  );
}

// 名前の入力欄。IME の変換を確定する Enter（isComposing・keyCode 229）では保存しない。
function NameInput({
  value,
  tooLong,
  busy,
  onDraft,
  onSave,
  onCancel,
}: {
  value: string;
  tooLong: boolean;
  busy: boolean;
  onDraft: (text: string) => void;
  onSave: () => void;
  onCancel: () => void;
}) {
  return (
    <input
      type="text"
      className="chat-session-name-input"
      aria-label="会話の名前"
      aria-invalid={tooLong}
      value={value}
      // biome-ignore lint/a11y/noAutofocus: 「名前を変える」を押した直後に、そのまま書き始められるようにする
      autoFocus
      onChange={(e) => onDraft(e.target.value)}
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing || e.keyCode === 229) return;
        if (e.key === "Enter") {
          e.preventDefault();
          if (!tooLong && !busy) onSave();
        } else if (e.key === "Escape") {
          e.preventDefault();
          onCancel();
        }
      }}
    />
  );
}

// まだ記録が無いいまの会話の枠（「新しい会話」を押した直後）。名前を保存したときに会話の記録ができる。
function NewSessionRow({
  draft,
  nameError,
  nameBusy,
  onStartEdit,
  onDraft,
  onSaveName,
  onCancelEdit,
}: {
  draft: string | null;
  nameError: string | null;
  nameBusy: boolean;
  onStartEdit: () => void;
  onDraft: (text: string) => void;
  onSaveName: () => void;
  onCancelEdit: () => void;
}) {
  const editing = draft !== null;
  const tooLong = draft !== null && nameLength(draft) > CHAT_NAME_LIMIT;
  return (
    <li
      className="chat-session chat-session-current"
      data-testid="chat-session-placeholder"
    >
      <div className="chat-session-line">
        {editing ? (
          <NameInput
            value={draft}
            tooLong={tooLong}
            busy={nameBusy}
            onDraft={onDraft}
            onSave={onSaveName}
            onCancel={onCancelEdit}
          />
        ) : (
          <span className="chat-session-name">
            {CHAT_NEW_SESSION_NAME_TEXT}
          </span>
        )}
        {editing ? (
          <>
            <button
              type="button"
              disabled={tooLong || nameBusy}
              onClick={onSaveName}
            >
              保存
            </button>
            <button type="button" disabled={nameBusy} onClick={onCancelEdit}>
              やめる
            </button>
          </>
        ) : (
          <span className="chat-session-mark">{CHAT_SESSION_CURRENT_TEXT}</span>
        )}
      </div>
      <div className="chat-session-line chat-session-meta hint">
        <span className="chat-session-facts">
          {CHAT_SESSION_JUST_STARTED_TEXT}
        </span>
        <span className="chat-session-actions">
          {editing ? null : (
            <button type="button" onClick={onStartEdit}>
              名前を変える
            </button>
          )}
        </span>
      </div>
      {tooLong ? (
        <p className="hint" role="alert" data-testid="chat-session-name-limit">
          {CHAT_NAME_LIMIT_TEXT}
        </p>
      ) : null}
      {nameError !== null ? <ErrorText error={nameError} /> : null}
    </li>
  );
}

// 名前の長さ。サーバと同じく、前後の空白を除いた Unicode のコードポイントの数で数える。
function nameLength(text: string): number {
  return Array.from(text.trim()).length;
}
