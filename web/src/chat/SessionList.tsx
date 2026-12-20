import { useState } from "react";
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

// 欄の会話の一覧。並びと出す会話はサーバが決めた順のまま出す（開いている会話が先頭）。画面が足すのは、応答に開いている
// 会話が無いときの、記録の無い「いまの会話」の枠だけ。課題の開け閉めは会話の識別ごとにここで持ち、一覧が読み直されても
// 保ち、一覧を閉じると（この部品が外れると）捨てる。
export function SessionList({
  live,
  agentName,
  resumeDisabled,
  onResumed,
}: {
  live: LiveState;
  agentName: string;
  resumeDisabled: boolean;
  onResumed: () => void;
}) {
  const { result, reload } = useScreenData(live, agentName, () =>
    api.chatSessions(agentName),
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

  const without = <T,>(m: Readonly<Record<string, T>>, id: string) => {
    const { [id]: _drop, ...rest } = m;
    return rest;
  };
  const startEdit = (id: string, current: string) =>
    setDrafts((prev) => ({ ...prev, [id]: current }));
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
      await api.chatSessionName(agentName, id, text);
      // 保存の応答を待つ間に書き足した文は残す（送った文と同じときだけ書きかけを消す）。
      setDrafts((prev) => (prev[id] === text ? without(prev, id) : prev));
      reload();
    } catch (e) {
      setNameErrors((prev) => ({ ...prev, [id]: errorText(e) }));
    } finally {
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
            <li
              className="chat-session chat-session-current"
              data-testid="chat-session-placeholder"
            >
              <div className="chat-session-line">
                <span className="chat-session-name">
                  {CHAT_NEW_SESSION_NAME_TEXT}
                </span>
                <span className="chat-session-mark">
                  {CHAT_SESSION_CURRENT_TEXT}
                </span>
              </div>
              <div className="chat-session-line hint">
                <span>{CHAT_SESSION_JUST_STARTED_TEXT}</span>
              </div>
            </li>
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
          <input
            type="text"
            className="chat-session-name-input"
            aria-label="会話の名前"
            aria-invalid={tooLong}
            value={draft}
            // biome-ignore lint/a11y/noAutofocus: 「名前を変える」を押した直後に、そのまま書き始められるようにする
            autoFocus
            onChange={(e) => onDraft(e.target.value)}
            onKeyDown={(e) => {
              // IME の変換を確定する Enter（isComposing・keyCode 229）では保存しない。
              if (e.nativeEvent.isComposing || e.keyCode === 229) return;
              if (e.key === "Enter") {
                e.preventDefault();
                if (!tooLong && !nameBusy) onSaveName();
              } else if (e.key === "Escape") {
                e.preventDefault();
                onCancelEdit();
              }
            }}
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

// 名前の長さ。サーバと同じく、前後の空白を除いた Unicode のコードポイントの数で数える。
function nameLength(text: string): number {
  return Array.from(text.trim()).length;
}
