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

// 自動の取り直しの間（リセット時刻を過ぎた値が、取り直しても新しくならなかったときの待ち）と、
// 「・古い値」の印を付ける経過。
export const AUTO_REFRESH_INTERVAL_MS = 5 * 60_000;
const STALE_AFTER_MS = 5 * 60_000;
const AUTO_KINDS = ["session", "weekly_all"];

// 枠ごとに、取得時刻の新しいほうを採る。追加の枠（session・weekly_all 以外）は、
// 最後に成功した取り直しの応答にあるときだけ出す（ストアには残らない）。
export function mergeLimits(
  stored: ChatRateLimit[] | undefined,
  fetched: ChatRateLimit[] | undefined,
  now: number = Date.now(),
): ChatRateLimit[] {
  const byKind = new Map<string, ChatRateLimit>();
  const put = (limit: ChatRateLimit) => {
    const current = byKind.get(limit.kind);
    // リセット時刻を過ぎた値しか返らなかったときは、前のリセット済みの値を残す。
    if (current && resetPassed(limit, now) && resetPassed(current, now)) return;
    if (
      !current ||
      Date.parse(limit.measured_at) >= Date.parse(current.measured_at) ||
      Number.isNaN(Date.parse(current.measured_at))
    )
      byKind.set(limit.kind, limit);
  };
  for (const l of stored ?? []) if (AUTO_KINDS.includes(l.kind)) put(l);
  for (const l of fetched ?? []) put(l);
  return [...byKind.values()];
}

function resetPassed(limit: ChatRateLimit, now: number) {
  if (!limit.resets_at) return false;
  const reset = Date.parse(limit.resets_at);
  return Number.isFinite(reset) && reset <= now;
}

// 自動の取り直しのきっかけになる枠（5 時間・週）の、いちばん早いリセット時刻を過ぎたかを返す。
function dueIn(limits: ChatRateLimit[], now: number) {
  return limits.some((l) => AUTO_KINDS.includes(l.kind) && resetPassed(l, now));
}

export function useChatRuntime(
  agent: string,
  open: boolean,
  engineKey?: string,
  storedLimits?: ChatRateLimit[],
) {
  const [held, setHeld] = useState<{
    agent: string;
    info: ChatRuntimeInfo;
  } | null>(null);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const [unresolvedAt, setUnresolvedAt] = useState(0);
  const [visible, setVisible] = useState(
    () => document.visibilityState !== "hidden",
  );
  const sequence = useRef(0);
  const ctrl = useRef<AbortController | null>(null);
  const loadingRef = useRef(false);
  const limitsRef = useRef<ChatRateLimit[]>([]);
  const storedRef = useRef(storedLimits);
  storedRef.current = storedLimits;
  const info =
    held?.agent === agent &&
    (!engineKey || (held.info.engine ?? "claude") === engineKey)
      ? held.info
      : null;
  const limits = mergeLimits(storedLimits, info?.rate_limits);
  limitsRef.current = limits;
  const refresh = useCallback(async () => {
    const request = ++sequence.current;
    const wasDue = dueIn(limitsRef.current, Date.now());
    loadingRef.current = true;
    setLoading(true);
    setFailed(false);
    let unresolved = true;
    const c = new AbortController();
    ctrl.current = c;
    try {
      const result = await api.chatRuntime(agent, c.signal);
      if (sequence.current === request) {
        setHeld((prev) => ({
          agent,
          info: {
            ...result,
            // 返らなかった枠は、前の取り直しで得た値を残す。
            rate_limits: mergeLimits(
              prev?.agent === agent &&
                (prev.info.engine ?? "claude") === (result.engine ?? "claude")
                ? prev.info.rate_limits
                : undefined,
              result.rate_limits,
            ),
          },
        }));
        unresolved = dueIn(
          mergeLimits(storedRef.current, result.rate_limits),
          Date.now(),
        );
      }
    } catch {
      if (sequence.current === request) setFailed(true);
    } finally {
      if (sequence.current === request) {
        loadingRef.current = false;
        setLoading(false);
        // リセット後の値がある状態で行った取り直しが、新しい値を取れずに終わった時刻から 5 分を数える。
        if (wasDue) setUnresolvedAt(unresolved ? Date.now() : 0);
      }
    }
  }, [agent]);
  // 欄を開いた時（と別のエージェントへ移った時）に 1 回取り直す。
  useEffect(() => {
    if (open) void refresh();
    return () => {
      sequence.current++;
      ctrl.current?.abort();
      loadingRef.current = false;
      setLoading(false);
    };
  }, [open, refresh]);
  // 実行エンジンが替わったら、前の実行エンジンの値を出さずに取り直す。
  const lastEngine = useRef(engineKey);
  useEffect(() => {
    const previous = lastEngine.current;
    lastEngine.current = engineKey;
    if (open && previous && engineKey && previous !== engineKey) void refresh();
  }, [engineKey, open, refresh]);
  useEffect(() => {
    const onVisibility = () =>
      setVisible(document.visibilityState !== "hidden");
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, []);
  // 自動の取り直し: 欄を開いていて表に出ている間、5 時間の枠か週の枠がリセット時刻を過ぎたら 1 回取り直す。
  // 取り直しの最中は重ねない。新しい値が取れなければ、5 分あけてまた取り直す。
  const resetKey = limits
    .filter((l) => AUTO_KINDS.includes(l.kind))
    .map((l) => l.resets_at ?? "")
    .join("|");
  // biome-ignore lint/correctness/useExhaustiveDependencies: resetKey が枠の予定を表す
  useEffect(() => {
    if (!open || !visible || loading) return;
    const now = Date.now();
    const resets = limits
      .filter((l) => AUTO_KINDS.includes(l.kind) && l.resets_at)
      .map((l) => Date.parse(l.resets_at as string))
      .filter(Number.isFinite);
    if (resets.length === 0) return;
    const allowed = unresolvedAt ? unresolvedAt + AUTO_REFRESH_INTERVAL_MS : 0;
    const due = resets.some((r) => r <= now);
    const target = due
      ? allowed
      : Math.min(...resets.filter((r) => r > now), Number.POSITIVE_INFINITY);
    if (!Number.isFinite(target)) return;
    const timer = window.setTimeout(
      () => void refresh(),
      Math.min(Math.max(0, target - now), 2 ** 31 - 1),
    );
    return () => window.clearTimeout(timer);
  }, [open, visible, loading, resetKey, unresolvedAt, refresh]);
  const engine = info?.engine ?? engineKey ?? "claude";
  return { info, limits, engine, loading, failed, refresh };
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
  const used = percent(limit.used_percent);
  const at = `取得 ${shortTime(limit.measured_at)}`;
  const reset = limit.resets_at ? Date.parse(limit.resets_at) : Number.NaN;
  if (!Number.isFinite(reset)) return `${used}（リセット —・${at}）`;
  const minutes = Math.ceil((reset - now) / 60_000);
  if (minutes <= 0) return `${used}（リセット済み・${at}）`;
  return `${used}（${resetText(reset, now)} に戻る・あと ${Math.floor(minutes / 60)}h ${minutes % 60}m・${at}）`;
}

function withTime(
  value: string | null | undefined,
  at: string | null | undefined,
) {
  if (!value) return "—";
  return at ? `${value}（取得 ${shortTime(at)}）` : value;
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
  const { info, limits, engine, loading, failed, refresh } = runtime;
  const [, setTick] = useState(0);
  const now = Date.now();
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
    const timer = window.setInterval(() => setTick((n) => n + 1), 30_000);
    return () => window.clearInterval(timer);
  }, []);
  const models = info?.models ?? [];
  const provider = engine === "codex" ? "Codex" : "Claude";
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
  const old =
    failed ||
    limits.some((l) => {
      const at = Date.parse(l.measured_at);
      return Number.isFinite(at) && now - at > STALE_AFTER_MS;
    });
  const limitOf = (kind: string) => limits.find((l) => l.kind === kind);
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
          <small>
            直近の実行モデル: {withTime(usage?.model, usage?.model_measured_at)}
          </small>
          <small>
            実効 effort: {withTime(usage?.effort, usage?.effort_measured_at)}
          </small>
          <small>
            コンテキスト:{" "}
            {context === "—"
              ? "—"
              : withTime(context, usage?.context_measured_at)}
          </small>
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
          <small>5時間: {limitText(limitOf("session"), now)}</small>
          <small>週間: {limitText(limitOf("weekly_all"), now)}</small>
          {limits
            .filter((r) => r.kind !== "session" && r.kind !== "weekly_all")
            .map((r) => (
              <small key={r.kind}>
                {r.kind}: {limitText(r, now)}
              </small>
            ))}
          {failed ? <small>取得できませんでした。</small> : null}
        </div>
      ) : null}
    </section>
  );
}
