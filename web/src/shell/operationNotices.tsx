import {
  type ReactNode,
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type { CycleStarted, OperationNotice } from "../api/types.gen.ts";
import { RELOAD_TEXT } from "../labels.ts";
import { errorMessage } from "../parts/errorMessage.ts";

// 判断の操作（計画の承認と却下・提案の採用と見送り・完了の承認と差し戻し・問いへの回答）の結果を伝える、右下の知らせ。
// 文はサーバーが応答の notice で返したものをそのまま出す（docs/features/operation-feedback.md 機能要件 4・5）。
// 持ち主は枠（Shell）で、画面を移っても、押した部品が外れても消えない。

export const OPERATION_TOAST_MS = 6000;
export const START_BUTTON_LABEL = "サイクルを回す";
export const START_SENDING_LABEL = "送っています";
export const SETTINGS_LINK_LABEL = "設定の画面を開く";
export const CYCLE_STARTED_TEXT = "サイクルを始めました。";
export const CYCLE_RUNNING_TEXT = "走っているサイクルが続きを進めます。";
export const CYCLE_NO_WORK_TEXT =
  "いま進められるものが無いので、サイクルは始めていません。";
export const CYCLE_FAILED_TEXT = "サイクルを始められませんでした。";

export const moreOperationsText = (n: number) => `ほか ${n} 件`;

// 「サイクルを回す」を持つ知らせの種類。setting は設定の画面へのリンクも持ち、エージェントごとに 1 つにまとめる。
export type StartKind = "setting" | "unavailable";

export interface OperationToast {
  id: string;
  agentName: string;
  text: string;
  warnings: string[];
  sticky: boolean;
  start: {
    kind: StartKind;
    // 最新を含む、まとめた操作の数。
    count: number;
    busy: boolean;
    error: string | null;
  } | null;
}

export interface OperationNoticesApi {
  items: OperationToast[];
  // 応答の notice を出す。agentName は操作をしたエージェント。
  report: (agentName: string, notice: OperationNotice | undefined) => void;
  // 失敗の文（閉じるまで残す）を出す。
  fail: (agentName: string, text: string) => void;
  dismiss: (id: string) => void;
  startCycle: (id: string) => void;
}

const NOOP: OperationNoticesApi = {
  items: [],
  report: () => {},
  fail: () => {},
  dismiss: () => {},
  startCycle: () => {},
};

const OperationNoticesContext = createContext<OperationNoticesApi>(NOOP);

export const useOperationNotices = (): OperationNoticesApi =>
  useContext(OperationNoticesContext);

const textOf = (n: OperationNotice) =>
  [n.done, n.next].filter((s) => s !== "").join("");

// 「サイクルを回す」の結果を、知らせの文へ直す。始められなかったとき（null）は理由を同じ知らせに出す。
export function startOutcome(res: CycleStarted): string | null {
  if (res.sides.some((s) => s.cycle.started)) return CYCLE_STARTED_TEXT;
  if (res.sides.length === 0) return CYCLE_NO_WORK_TEXT;
  if (res.sides.some((s) => s.cycle.reason === "already_running"))
    return CYCLE_RUNNING_TEXT;
  return null;
}

export function OperationNoticesProvider({
  children,
}: { children: ReactNode }) {
  const [items, setItems] = useState<OperationToast[]>([]);
  const ref = useRef<OperationToast[]>([]);
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());
  const seq = useRef(0);

  const commit = useCallback((next: OperationToast[]) => {
    ref.current = next;
    setItems(next);
  }, []);
  const disarm = useCallback((id: string) => {
    const t = timers.current.get(id);
    if (t !== undefined) clearTimeout(t);
    timers.current.delete(id);
  }, []);
  const dismiss = useCallback(
    (id: string) => {
      disarm(id);
      commit(ref.current.filter((x) => x.id !== id));
    },
    [commit, disarm],
  );
  const arm = useCallback(
    (item: OperationToast) => {
      disarm(item.id);
      if (item.sticky) return;
      timers.current.set(
        item.id,
        setTimeout(() => dismiss(item.id), OPERATION_TOAST_MS),
      );
    },
    [disarm, dismiss],
  );
  const replace = useCallback(
    (item: OperationToast) => {
      commit(ref.current.map((x) => (x.id === item.id ? item : x)));
      arm(item);
    },
    [arm, commit],
  );

  useEffect(() => {
    const map = timers.current;
    return () => {
      for (const t of map.values()) clearTimeout(t);
      map.clear();
    };
  }, []);

  const report = useCallback(
    (agentName: string, notice: OperationNotice | undefined) => {
      // 古いサーバーの応答など、notice が無いときは何も出さない。
      if (!notice) return;
      const needs = notice.needs_start;
      const kind: StartKind | null =
        needs === "setting" || needs === "unavailable" ? needs : null;
      const text = textOf(notice);
      const warnings = notice.warnings;
      // 進まない知らせは、残っている間、エージェントごとに 1 つにまとめる。
      if (kind === "setting") {
        const existing = ref.current.find(
          (x) =>
            x.agentName === agentName &&
            x.start?.kind === "setting" &&
            x.start !== null,
        );
        if (existing?.start) {
          replace({
            ...existing,
            text,
            warnings: [
              ...existing.warnings,
              ...warnings.filter((w) => !existing.warnings.includes(w)),
            ],
            start: {
              ...existing.start,
              count: existing.start.count + 1,
              error: null,
            },
          });
          return;
        }
      }
      seq.current += 1;
      const item: OperationToast = {
        id: `operation\n${seq.current}`,
        agentName,
        text,
        warnings,
        sticky: warnings.length > 0 || kind !== null,
        start:
          kind === null ? null : { kind, count: 1, busy: false, error: null },
      };
      commit([...ref.current, item]);
      arm(item);
    },
    [arm, commit, replace],
  );

  const fail = useCallback(
    (agentName: string, text: string) => {
      seq.current += 1;
      const item: OperationToast = {
        id: `operation\n${seq.current}`,
        agentName,
        text,
        warnings: [],
        sticky: true,
        start: null,
      };
      commit([...ref.current, item]);
    },
    [commit],
  );

  const startCycle = useCallback(
    (id: string) => {
      const item = ref.current.find((x) => x.id === id);
      if (!item?.start || item.start.busy) return;
      const requested = item.start.count;
      replace({ ...item, start: { ...item.start, busy: true, error: null } });
      const finish = (text: string) => {
        const now = ref.current.find((x) => x.id === id);
        if (!now) return;
        // 開始を求めた後に新しい操作がまとまっていたら、その操作は開始の対象に入っていないかもしれない。
        // 最新の案内とボタンを残し、押し直せるようにする。
        if (now.start && now.start.count > requested) {
          replace({
            ...now,
            start: { ...now.start, busy: false, error: null },
          });
          return;
        }
        replace({
          ...now,
          text,
          sticky: now.warnings.length > 0,
          start: null,
        });
      };
      const retry = (error: string) => {
        const now = ref.current.find((x) => x.id === id);
        if (!now?.start) return;
        replace({ ...now, start: { ...now.start, busy: false, error } });
      };
      api.startCycle(item.agentName).then(
        (res) => {
          const outcome = startOutcome(res);
          if (outcome === null) retry(CYCLE_FAILED_TEXT);
          else finish(outcome);
        },
        (e) => {
          if (
            e instanceof ApiError &&
            (e.status === 403 || e.code === "forbidden_origin")
          )
            retry(RELOAD_TEXT);
          else retry(`${CYCLE_FAILED_TEXT}（${errorMessage(e)}）`);
        },
      );
    },
    [replace],
  );

  const value = useMemo(
    () => ({ items, report, fail, dismiss, startCycle }),
    [items, report, fail, dismiss, startCycle],
  );
  return (
    <OperationNoticesContext.Provider value={value}>
      {children}
    </OperationNoticesContext.Provider>
  );
}
