import { useCallback, useEffect, useId, useRef, useState } from "react";
import { api } from "../api/client.ts";
import type {
  ChatRateLimit,
  ChatRuntimeInfo,
  ChatSettings,
  ChatUsage,
} from "../api/types.gen.ts";
import { CONTEXT_USED_TITLE } from "../labels.ts";
import { shortTime } from "../when.ts";

export function useChatRuntime(
  agent: string,
  open: boolean,
  engineKey?: string,
) {
  const [info, setInfo] = useState<ChatRuntimeInfo | null>(null);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const sequence = useRef(0);
  const refresh = useCallback(async () => {
    const request = ++sequence.current;
    setLoading(true);
    setFailed(false);
    try {
      const result = await api.chatRuntime(agent);
      if (sequence.current === request) setInfo(result);
    } catch {
      if (sequence.current === request) setFailed(true);
    } finally {
      if (sequence.current === request) setLoading(false);
    }
  }, [agent]);
  useEffect(() => {
    if (open) {
      setInfo((previous) =>
        engineKey && (previous?.engine ?? "claude") !== engineKey
          ? null
          : previous,
      );
      void refresh();
    }
    return () => {
      sequence.current++;
    };
  }, [open, refresh, engineKey]);
  return { info, loading, failed, refresh };
}

function percent(value: number) {
  return `${Math.max(0, Math.min(100, value)).toFixed(1).replace(/\.0$/, "")}%`;
}

// 戻る時刻は時刻・日付だけを出す（年・秒は出さない）。今日なら時刻だけ。
function resetText(reset: number, now: number) {
  return shortTime(new Date(reset), { today: new Date(now) });
}

function limitText(limit: ChatRateLimit | undefined, now: number) {
  if (!limit) return "—";
  const reset = limit.resets_at ? Date.parse(limit.resets_at) : Number.NaN;
  const minutes = Math.ceil((reset - now) / 60_000);
  if (Number.isFinite(minutes) && minutes <= 0) return "更新が必要";
  const used = percent(limit.used_percent);
  return Number.isFinite(minutes)
    ? `${used}（${resetText(reset, now)} に戻る・あと ${Math.floor(minutes / 60)}h ${minutes % 60}m）`
    : `${used}（リセット —）`;
}

export function ChatRuntimeControls({
  runtime,
  settings,
  usage,
  disabled,
  onChange,
}: {
  runtime: ReturnType<typeof useChatRuntime>;
  settings: ChatSettings;
  usage?: ChatUsage;
  disabled: boolean;
  onChange: (settings: ChatSettings) => void;
}) {
  const { info, loading, failed, refresh } = runtime;
  const [now, setNow] = useState(Date.now);
  const [usageOpen, setUsageOpen] = useState(false);
  const usageId = useId();
  const usageBox = useRef<HTMLDivElement>(null);
  const usageButton = useRef<HTMLButtonElement>(null);
  // 欄の上に重ねて出すので、Escape・外側のクリックでも閉じる（☰ のメニューと同じ）。
  useEffect(() => {
    if (!usageOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.isComposing) return;
      const active = document.activeElement;
      const inside =
        active !== null &&
        (usageBox.current?.contains(active) || usageButton.current === active);
      setUsageOpen(false);
      if (inside) usageButton.current?.focus();
    };
    const onPointer = (e: PointerEvent) => {
      const target = e.target as Node | null;
      if (
        target &&
        (usageBox.current?.contains(target) ||
          usageButton.current?.contains(target))
      )
        return;
      setUsageOpen(false);
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("pointerdown", onPointer);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("pointerdown", onPointer);
    };
  }, [usageOpen]);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(timer);
  }, []);
  const models = info?.models ?? [];
  const provider = info?.engine === "codex" ? "Codex" : "Claude";
  const selected = models.find(
    (m) => m.value === (settings.model || "default"),
  );
  const efforts = selected?.efforts ?? [];
  // 選択欄の幅は、選んでいるモデルの名前だけで決める（一覧の最長の名前に広げない）。
  const selectedName = !settings.model
    ? `既定（${provider} の設定）`
    : (selected?.name ?? settings.model);
  const context =
    usage?.context_window != null &&
    usage.input_tokens != null &&
    usage.context_window > 0
      ? percent((100 * usage.input_tokens) / usage.context_window)
      : "—";
  const measured = info ? Date.parse(info.measured_at) : null;
  const old = measured !== null && (now - measured > 5 * 60_000 || failed);
  return (
    <section className="chat-runtime" aria-label="モデルと使用量">
      <div className="chat-runtime-settings chat-runtime-line">
        {/* 1 行に収めるため、モデルは選択の中の名前で示す（読み上げは aria-label。#1759）。 */}
        <label className="chat-runtime-model">
          <span className="chat-runtime-model-size" aria-hidden="true">
            {selectedName}
          </span>
          <select
            aria-label="対話モデル"
            disabled={disabled || models.length === 0}
            value={settings.model}
            onChange={(e) => {
              const model = e.target.value;
              const next = models.find((m) => m.value === (model || "default"));
              onChange({
                model,
                effort: next?.efforts.includes(settings.effort)
                  ? settings.effort
                  : "",
              });
            }}
          >
            <option value="">既定（{provider} の設定）</option>
            {settings.model &&
            !models.some((m) => m.value === settings.model) ? (
              <option value={settings.model}>{settings.model}</option>
            ) : null}
            {models
              .filter(
                (m) => m.value !== "default" || settings.model === "default",
              )
              .map((m) => (
                <option key={m.value} value={m.value}>
                  {m.name}
                </option>
              ))}
          </select>
        </label>
        <label className="chat-runtime-effort">
          effort
          <select
            aria-label="対話 effort"
            disabled={disabled || efforts.length === 0}
            value={settings.effort}
            onChange={(e) => onChange({ ...settings, effort: e.target.value })}
          >
            <option value="">既定</option>
            {settings.effort && !efforts.includes(settings.effort) ? (
              <option value={settings.effort}>{settings.effort}</option>
            ) : null}
            {efforts.map((effort) => (
              <option key={effort} value={effort}>
                {effort}
              </option>
            ))}
          </select>
        </label>
        <small
          title={`${CONTEXT_USED_TITLE}${usage?.context_measured_at ? `（${usage.context_measured_at}）` : ""}`}
        >
          ctx {context}
        </small>
        <button
          ref={usageButton}
          type="button"
          className="chat-runtime-usage-toggle"
          aria-expanded={usageOpen}
          aria-controls={usageOpen ? usageId : undefined}
          onClick={() => setUsageOpen((o) => !o)}
        >
          使用量
        </button>
      </div>
      {usageOpen ? (
        <div ref={usageBox} id={usageId} className="chat-runtime-usage">
          <small>選択は次の発言に適用。</small>
          <small>直近の実行モデル: {usage?.model ?? "—"}</small>
          <small>実効 effort: {usage?.effort || "—"}</small>
          <small>コンテキスト: {context}</small>
          <div className="chat-runtime-settings">
            <small>
              契約利用枠（{provider} アカウント）{old ? "・古い値" : ""}
            </small>
            <button
              type="button"
              className="small-button"
              disabled={loading}
              onClick={() => void refresh()}
            >
              {loading ? "取得中…" : "更新"}
            </button>
          </div>
          <small>
            5時間:{" "}
            {limitText(
              info?.rate_limits?.find((r) => r.kind === "session"),
              now,
            )}
          </small>
          <small>
            週間:{" "}
            {limitText(
              info?.rate_limits?.find((r) => r.kind === "weekly_all"),
              now,
            )}
          </small>
          {info?.rate_limits
            ?.filter((r) => r.kind !== "session" && r.kind !== "weekly_all")
            .map((r) => (
              <small key={r.kind}>
                {r.kind}: {limitText(r, now)}
              </small>
            ))}
          <small>
            {failed ? "取得できませんでした。" : ""}
            {info ? `取得: ${shortTime(info.measured_at)}` : ""}
          </small>
        </div>
      ) : null}
    </section>
  );
}
