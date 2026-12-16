import { useEffect, useRef, useState } from "react";
import type { Notice } from "../api/types.gen.ts";
import { CLOSE_LABEL } from "../labels.ts";
import { NOTICE_BADGE, noticeLine } from "../notices.ts";
import { Tag } from "../parts/Tag.tsx";
import { TOAST_LIST_LABEL } from "../screens/shell/words.ts";
import { useNoticesResult } from "../useNotices.ts";
import {
  SETTINGS_LINK_LABEL,
  START_BUTTON_LABEL,
  START_SENDING_LABEL,
  moreOperationsText,
  useOperationNotices,
} from "./operationNotices.tsx";
import { hrefOf } from "./route.ts";
import type { WaitingAdded } from "./useWaitingNotification.ts";

export const TOAST_MS = 6000;
// 止まったサイクルのトースト（閉じるまで残す）を出す終わった理由は、利用の上限と中断だけ。費用の上限・進まなくなった・エラーは人の一覧
// （halted_cycle）に上がり、人まで上がった待ちの増加のトーストで知らせるので、ここでは出さない（オーナーの決定 2026-12-14・S3）。
// ふつうに終わった知らせはトーストに出さない（S2）。人まで上がった待ちの増加は TOAST_MS で消える。
const HALTED_END_REASONS = new Set(["rate_limited", "interrupted"]);

export const isSticky = (n: Notice): boolean =>
  n.kind === "cycle_ended" && HALTED_END_REASONS.has(n.end_reason ?? "");

interface Toast {
  // 知らせの鍵はエージェントをまたぐと重なりうるので、エージェントの名前を足して識別する。
  id: string;
  // 止まったサイクルの知らせは見ているエージェントの分だけ出す。待ちの増加は null（全エージェント分）。
  agentName: string | null;
  text: string;
  href: string | null;
  guide: string | null;
  sticky: boolean;
}

// 画面の右下（本文の列の隅・対話の欄の手前）に出す知らせ。知らせは対話の欄には積まない（オーナーの決定 2026-12-08）。これは 4 種類の知らせの決まりで、flywheel の文（発言の主 flywheel。docs/features/chat-speaks-first.md）はこれと別に欄へ出る。
// 出すのは次の 3 つ（docs/features/waiting-browser-notification.md 機能要件 5・docs/features/operation-feedback.md 機能要件 4）:
//  (a) 人まで上がった待ちの増加。判定は通知と同じもの（Shell の 1 か所で出した結果を waitingAdded で受ける）。全エージェント分。TOAST_MS で消える。
//  (b) 止まったサイクルの知らせ（cycle_ended のうち HALTED_END_REASONS）。見ているエージェントの分だけ。閉じるまで残す。
//  (c) 判断の操作の結果（操作の知らせ。shell/operationNotices.tsx が持つ）。操作をしたエージェントの分。警告か「サイクルを回す」を持つものは閉じるまで、ほかは OPERATION_TOAST_MS で消える。
// タスクの追加・main マージ・ふつうに終わったサイクル・supervisor_escalated は出さない（知らせの口と記録は変えない）。
// 開いた時点で既にあった知らせは出さない（見ていなかった間の分は「おかえり」の要約の担当）。
// (b) はそのエージェントを見始めて最初に読めた一覧を基準にし、以降に増えたものだけを出す。
// 閉じるまで残すトーストは、別のエージェントを見ている間・状態が ok でない間は隠すだけにする。
export function Toasts({
  agentName,
  waitingAdded,
}: {
  agentName: string | null;
  waitingAdded: WaitingAdded | null;
}) {
  const result = useNoticesResult(agentName);
  const seen = useRef<Set<string> | null>(null);
  const [toasts, setToasts] = useState<Toast[]>([]);
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());

  const dismiss = (id: string) => {
    const t = timers.current.get(id);
    if (t !== undefined) clearTimeout(t);
    timers.current.delete(id);
    setToasts((xs) => xs.filter((x) => x.id !== id));
  };

  const add = (fresh: Toast[]) => {
    setToasts((xs) => [...xs, ...fresh]);
    for (const t of fresh) {
      if (t.sticky) continue;
      timers.current.set(
        t.id,
        setTimeout(() => dismiss(t.id), TOAST_MS),
      );
    }
  };

  // 部品が外れるとき、消す予約を捨てる。
  useEffect(() => {
    const map = timers.current;
    return () => {
      for (const t of map.values()) clearTimeout(t);
      map.clear();
    };
  }, []);

  // 見るエージェントが変わるときは、止まったサイクルの知らせの基準を取り直す。
  // biome-ignore lint/correctness/useExhaustiveDependencies: 見るエージェントが変わったときだけ
  useEffect(() => {
    seen.current = null;
  }, [agentName]);

  // (a) 人まで上がった待ちの増加。文と行き先は通知の題・本文・行き先と同じ。
  const handled = useRef<number>(waitingAdded?.seq ?? 0);
  // biome-ignore lint/correctness/useExhaustiveDependencies: 増えた分が変わったときだけ見る
  useEffect(() => {
    if (waitingAdded === null || waitingAdded.seq === handled.current) return;
    handled.current = waitingAdded.seq;
    const { title, body, href } = waitingAdded.message;
    add([
      {
        id: `waiting\n${waitingAdded.seq}`,
        agentName: null,
        text: title,
        href,
        guide: body,
        sticky: false,
      },
    ]);
  }, [waitingAdded]);

  // (b) 止まったサイクルの知らせ。
  // biome-ignore lint/correctness/useExhaustiveDependencies: 読めた一覧が変わったときだけ見る
  useEffect(() => {
    if (agentName === null || result.state !== "ready") return;
    const lines = result.data.notices.map((n) => ({
      n,
      line: noticeLine(n, agentName),
    }));
    if (seen.current === null) {
      seen.current = new Set(lines.map((l) => l.line.key));
      return;
    }
    const known = seen.current;
    const fresh: Toast[] = lines
      .filter((l) => !known.has(l.line.key))
      .map((l) => {
        known.add(l.line.key);
        return l;
      })
      .filter((l) => isSticky(l.n))
      .map((l) => ({
        id: `${agentName}\n${l.line.key}`,
        agentName,
        text: l.line.text,
        href: l.line.href,
        guide: l.line.guide,
        sticky: true,
      }));
    if (fresh.length === 0) return;
    add(fresh);
  }, [agentName, result]);

  const shown = toasts.filter(
    (t) => t.agentName === null || t.agentName === agentName,
  );
  const operations = useOperationNotices();
  if (shown.length === 0 && operations.items.length === 0) return null;
  return (
    <ul
      className="toasts"
      data-testid="toasts"
      aria-label={TOAST_LIST_LABEL}
      aria-live="polite"
    >
      {shown.map(({ id, text, href, guide, sticky }) => (
        <li
          key={id}
          className="toast"
          data-testid="toast"
          data-sticky={sticky ? "true" : "false"}
          role={sticky ? "alert" : undefined}
        >
          <div className="toast-text">
            <Tag className="notice-badge">{NOTICE_BADGE}</Tag>{" "}
            {href ? <a href={href}>{text}</a> : <span>{text}</span>}
            {guide ? (
              <div className="hint" style={{ whiteSpace: "pre-line" }}>
                {guide}
              </div>
            ) : null}
          </div>
          <button
            type="button"
            className="toast-close"
            aria-label={CLOSE_LABEL}
            onClick={() => dismiss(id)}
          >
            ×
          </button>
        </li>
      ))}
      {operations.items.map((o) => (
        <li
          key={o.id}
          className="toast"
          data-testid="toast"
          data-kind="operation"
          data-sticky={o.sticky ? "true" : "false"}
          role={o.sticky ? "alert" : undefined}
        >
          <div className="toast-text">
            <Tag className="notice-badge">{NOTICE_BADGE}</Tag>{" "}
            <span className="hint" data-testid="operation-agent">
              {o.agentName}
            </span>{" "}
            <span data-testid="operation-text">{o.text}</span>
            {o.start !== null && o.start.count > 1 ? (
              <span className="hint" data-testid="operation-more">
                {" "}
                {moreOperationsText(o.start.count - 1)}
              </span>
            ) : null}
            {o.warnings.map((w) => (
              <div key={w} className="hint" data-testid="operation-warning">
                {w}
              </div>
            ))}
            {o.start?.error ? (
              <div className="hint" role="alert" data-testid="operation-error">
                {o.start.error}
              </div>
            ) : null}
            {o.start !== null ? (
              <div className="toast-actions">
                <button
                  type="button"
                  className="cycle-start"
                  data-testid="operation-start"
                  disabled={o.start.busy}
                  onClick={() => operations.startCycle(o.id)}
                >
                  {o.start.busy ? START_SENDING_LABEL : START_BUTTON_LABEL}
                </button>
                {o.start.kind === "setting" ? (
                  <>
                    {" "}
                    <a
                      data-testid="operation-settings-link"
                      href={hrefOf({
                        kind: "agent",
                        name: o.agentName,
                        screen: "settings",
                      })}
                    >
                      {SETTINGS_LINK_LABEL}
                    </a>
                  </>
                ) : null}
              </div>
            ) : null}
          </div>
          <button
            type="button"
            className="toast-close"
            aria-label={CLOSE_LABEL}
            onClick={() => operations.dismiss(o.id)}
          >
            ×
          </button>
        </li>
      ))}
    </ul>
  );
}
