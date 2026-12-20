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
              onToggle={() => toggle(s.id)}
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
  onToggle,
  onResume,
}: {
  agentName: string;
  session: ChatSessionSummary;
  disabled: boolean;
  expanded: boolean;
  onToggle: () => void;
  onResume: () => void;
}) {
  const name =
    s.first_message === "" ? CHAT_NEW_SESSION_NAME_TEXT : s.first_message;
  const challengesId = `chat-session-challenges-${s.id}`;
  return (
    <li
      className={s.open ? "chat-session chat-session-current" : "chat-session"}
      data-testid="chat-session"
    >
      <div className="chat-session-line">
        <span className="chat-session-name" title={name}>
          {name}
        </span>
        {s.open ? (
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
