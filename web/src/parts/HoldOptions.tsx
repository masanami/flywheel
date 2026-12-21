import { useCallback, useEffect, useRef, useState } from "react";
import { api } from "../api/client.ts";
import { ApiError } from "../api/error.ts";
import type {
  Hold,
  HoldAnswerRequestItem,
  HoldExplanation,
  HoldOption,
} from "../api/types.gen.ts";
import { Markdown } from "../markdown/Markdown.tsx";
import { useOperationNotices } from "../shell/operationNotices.tsx";
import { ErrorText } from "./ErrorText.tsx";
import {
  ACCEPTED_MS,
  SENDING_LABEL,
  acceptedText,
  failureText,
} from "./decision.ts";
import { errorMessage } from "./errorMessage.ts";
import { explainedOption } from "./explanation.ts";

export const CONVERSATION_ONLY_NOTE = "対話で伝えてください";
export const HOLD_CHANGED_NOTE =
  "問いか選択肢が変わっていました。読み直した問いを確かめて、もう一度選んでください。";
export const CONFIRM_CANCEL = "やめる";
export const CONFIRM_SEND = "この内容で答える";

// ボタンで答えられる形か。選択肢があり、照合の値を受け取っているときだけ。
// 「ボタンで選べるか」の判定は core が返す option.button の値（画面では判定しない）。
export const hasOptions = (h: Pick<Hold, "options" | "check">): boolean =>
  h.options.length > 0 && typeof h.check === "string" && h.check !== "";

// 問い 1 件の押した場所の反応。送っている間と ✓ の間は、その問いだけが決まった表示になる（ほかの問いには続けて答えられる）。
export type HoldPhase =
  | { kind: "idle" }
  | { kind: "sending" }
  | { kind: "accepted"; text: string };

// 失敗の表示。changed は問いか選択肢が変わっていた（409）、error はほかの誤り。
export interface HoldFailure {
  holdId: string;
  kind: "changed" | "error";
  text: string;
}

const IDLE: HoldPhase = { kind: "idle" };
// 失敗を出す区画（HoldAnswerNotices）が画面にある間の、present の鍵。
const NOTICES_PLACE = "\n notices";

export interface HoldAnswerState {
  phaseOf: (holdId: string) => HoldPhase;
  // 出ている失敗（問いごと。次に同じ問いを送るまで残す）。
  failureOf: (holdId: string) => HoldFailure | null;
  // 失敗を出す問いが画面に無いもの（区画の外に出す）。
  orphanFailures: HoldFailure[];
  // 問いが変わっていた（409）後、読み直した問いが届くまで押せない問いの照合の値。
  staleChecks: Record<string, string>;
  // 送っている間か ✓ を見せている間の問いの ID（呼び出し元が、読み直しで消えた問いの写しを出し続けるのに使う）。
  activeIds: string[];
  // 問いを画面に出している間、呼ぶ（戻り値で外す）。誰も出していなければ、失敗は右下の知らせに出す。
  present: (holdId: string) => () => void;
  answer: (
    holdId: string,
    option: string,
    check: string,
    optionLabel?: string,
    // 下書きの問いの保留への、問いごとの答え（省略すると、すべておすすめ）。
    items?: HoldAnswerRequestItem[],
  ) => Promise<void>;
}

// 回答の口を呼ぶ。応答が返るまで、その問いは送っている間（二度押しを防ぐ）。成立したら ✓ を 2 秒見せる。
// 409 は問いが変わった旨を出して読み直す。成立しても失敗しても、課題の詳細を読み直す（onChanged）。
// 成立したときだけ、選んだ選択肢の識別を onAnswered へ渡す。課題の題名は右下の失敗の文に使う（無ければ課題の ID）。
export function useHoldAnswer(
  agentName: string,
  challengeId: string,
  onChanged: () => void,
  onAnswered?: (holdId: string, option: string) => void,
  challengeTitle?: string,
  // 失敗が分かった時に、その問いが読み直した一覧にまだあるか（無ければ、失敗は右下の知らせに出す）。渡さなければ、画面にある問いにはその場に出す。
  isListed?: (holdId: string) => boolean,
): HoldAnswerState {
  const { report, fail } = useOperationNotices();
  const locks = useRef(new Set<string>());
  const shown = useRef(new Map<string, number>());
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>());
  const [phases, setPhases] = useState<Record<string, HoldPhase>>({});
  const [failures, setFailures] = useState<Record<string, HoldFailure>>({});
  const [stale, setStale] = useState<Record<string, string>>({});
  const [shownIds, setShownIds] = useState<string[]>([]);
  const setPhase = useCallback((holdId: string, p: HoldPhase) => {
    setPhases((m) => {
      const { [holdId]: _gone, ...rest } = m;
      return p.kind === "idle" ? rest : { ...rest, [holdId]: p };
    });
  }, []);
  const setFailure = useCallback((holdId: string, f: HoldFailure | null) => {
    setFailures((m) => {
      const { [holdId]: _gone, ...rest } = m;
      return f === null ? rest : { ...rest, [holdId]: f };
    });
  }, []);
  useEffect(() => {
    const map = timers.current;
    return () => {
      for (const t of map.values()) clearTimeout(t);
      map.clear();
    };
  }, []);
  const syncShown = useCallback(
    () =>
      setShownIds(
        [...shown.current]
          .filter(([k, n]) => n > 0 && k !== NOTICES_PLACE)
          .map(([k]) => k),
      ),
    [],
  );
  const present = useCallback(
    (holdId: string) => {
      shown.current.set(holdId, (shown.current.get(holdId) ?? 0) + 1);
      syncShown();
      return () => {
        shown.current.set(holdId, (shown.current.get(holdId) ?? 1) - 1);
        syncShown();
      };
    },
    [syncShown],
  );
  const answer = useCallback(
    async (
      holdId: string,
      option: string,
      check: string,
      optionLabel?: string,
      items?: HoldAnswerRequestItem[],
    ) => {
      if (locks.current.has(holdId)) return;
      locks.current.add(holdId);
      setPhase(holdId, { kind: "sending" });
      setFailure(holdId, null);
      try {
        const res = await api.answerHold(agentName, challengeId, holdId, {
          option,
          check,
          ...(items === undefined ? {} : { items }),
        });
        report(agentName, res.notice);
        onAnswered?.(holdId, option);
        setPhase(holdId, {
          kind: "accepted",
          text: acceptedText("answer", optionLabel ?? option),
        });
        timers.current.set(
          holdId,
          setTimeout(() => {
            timers.current.delete(holdId);
            locks.current.delete(holdId);
            setPhase(holdId, IDLE);
          }, ACCEPTED_MS),
        );
      } catch (e) {
        locks.current.delete(holdId);
        setPhase(holdId, IDLE);
        const changed = e instanceof ApiError && e.status === 409;
        if (changed) setStale((m) => ({ ...m, [holdId]: check }));
        const reason = changed ? HOLD_CHANGED_NOTE : errorMessage(e);
        if (
          ((shown.current.get(holdId) ?? 0) > 0 ||
            (shown.current.get(NOTICES_PLACE) ?? 0) > 0) &&
          (isListed?.(holdId) ?? true)
        )
          setFailure(holdId, {
            holdId,
            kind: changed ? "changed" : "error",
            text: reason,
          });
        else
          fail(
            agentName,
            failureText("answer", challengeTitle || challengeId, reason),
          );
      }
      onChanged();
    },
    [
      agentName,
      challengeId,
      challengeTitle,
      onChanged,
      onAnswered,
      isListed,
      report,
      fail,
      setPhase,
      setFailure,
    ],
  );
  return {
    phaseOf: (holdId) => phases[holdId] ?? IDLE,
    failureOf: (holdId) => failures[holdId] ?? null,
    orphanFailures: Object.values(failures).filter(
      (f) => !shownIds.includes(f.holdId),
    ),
    staleChecks: stale,
    activeIds: Object.keys(phases),
    present,
    answer,
  };
}

// 回答の失敗の表示（問いが変わっていた・ほかの誤り）。問いを出す区画の外に置く: 最後の問いが読み直しで消えても、失敗は残る。
// この区画が画面に無いときの失敗は、右下の知らせに出す。
export function HoldAnswerNotices({ state }: { state: HoldAnswerState }) {
  const { present } = state;
  useEffect(() => present(NOTICES_PLACE), [present]);
  return (
    <>
      {state.orphanFailures.map((f) => (
        <HoldFailureView key={f.holdId} f={f} />
      ))}
    </>
  );
}

// 保留の選択肢。ボタンで選べるものはボタン（名前はボタンのラベルだけ。説明は補足としてボタンの下）、選べないものは見出しと説明に案内を添える。
// 押すと確かめを 1 回はさみ、確かめた後にだけ回答の口へ送る（保留の ID・選択肢の識別・読んだときの照合の値）。
// 親は key に保留の ID と照合の値を含める（問いが変わったら確かめの途中を捨てる）。
export function HoldOptions({
  hold,
  state,
  onConfirming,
}: {
  hold: Pick<Hold, "hold_id" | "options" | "check"> & {
    explanation?: HoldExplanation | null;
  };
  state: HoldAnswerState;
  // 確かめを開いている間 true を知らせる（同じ保留の別の確かめを同時に開かせないため）。
  onConfirming?: (open: boolean) => void;
}) {
  const [chosen, setChosen] = useState<HoldOption | null>(null);
  const open = chosen !== null;
  useEffect(() => {
    onConfirming?.(open);
    return () => onConfirming?.(false);
  }, [open, onConfirming]);
  const check = hold.check ?? "";
  const { present } = state;
  useEffect(() => present(hold.hold_id), [present, hold.hold_id]);
  const phase = state.phaseOf(hold.hold_id);
  const failure = state.failureOf(hold.hold_id);
  // 説明を持つ問いは、ボタン・確かめ・知らせを表示名で出し、選ぶと何が起きるかを添える（送る値は選択肢の識別のまま）。
  const ex = hold.explanation ?? null;
  const nameOf = (o: HoldOption) =>
    ex === null ? o.label : explainedOption(ex, o.id).label;
  // 問いが変わっていた後は、読み直した問い（照合の値が変わる）が届くまで押せない。
  const sending =
    phase.kind === "sending" || state.staleChecks[hold.hold_id] === check;
  const sendingNow = phase.kind === "sending";
  if (phase.kind === "accepted") {
    return (
      <div data-testid="hold-options" data-hold={hold.hold_id}>
        <p className="decision-accepted" data-testid="decision-accepted">
          {phase.text}
        </p>
      </div>
    );
  }
  return (
    <div data-testid="hold-options" data-hold={hold.hold_id}>
      <ul className="hold-options">
        {hold.options.map((o) => {
          // 説明が名前と同じ文のときは、同じ語を 2 回並べない。
          const showDescription =
            ex === null &&
            o.description !== "" &&
            o.description.trim() !== o.label.trim();
          // 説明を持つ問いの「選ぶと何が起きるか」は、保存された文をふつうの文字で出す。
          const effect = ex === null ? null : explainedOption(ex, o.id).effect;
          // ボタンで選べる選択肢は、名前をボタンのラベルにだけ出し（見出しを重ねない）、説明は補足としてボタンの下に出す。
          return hasOptions(hold) && o.button === true ? (
            <li key={o.id} className="card" data-option={o.id}>
              <button
                type="button"
                data-testid="hold-option-button"
                disabled={sending}
                onClick={() => setChosen(o)}
              >
                {nameOf(o)}
              </button>
              {effect !== null ? (
                <p
                  className="hold-option-note"
                  data-testid="hold-option-effect"
                >
                  {effect}
                </p>
              ) : null}
              {showDescription ? (
                <div
                  className="hold-option-note"
                  data-testid="hold-option-note"
                >
                  <Markdown text={o.description} />
                </div>
              ) : null}
            </li>
          ) : (
            <li key={o.id} className="card" data-option={o.id}>
              <b>{nameOf(o)}</b>
              {effect !== null ? (
                <p data-testid="hold-option-effect">{effect}</p>
              ) : null}
              {showDescription ? <Markdown text={o.description} /> : null}
              <p data-testid="hold-option-conversation">
                {CONVERSATION_ONLY_NOTE}
              </p>
            </li>
          );
        })}
      </ul>
      {chosen !== null ? (
        <div
          role="alertdialog"
          aria-label="回答の確かめ"
          data-testid="hold-confirm"
        >
          <p>「{nameOf(chosen)}」で答えます。よろしいですか？</p>
          <button
            type="button"
            data-testid="hold-confirm-send"
            disabled={sending}
            onClick={() => {
              const o = chosen;
              // 確かめの箱は、応答が返るまで開いたままにする。
              void state
                .answer(hold.hold_id, o.id, check, nameOf(o))
                .finally(() => setChosen(null));
            }}
          >
            {sendingNow ? SENDING_LABEL : CONFIRM_SEND}
          </button>{" "}
          <button
            type="button"
            data-testid="hold-confirm-cancel"
            disabled={sending}
            onClick={() => setChosen(null)}
          >
            {CONFIRM_CANCEL}
          </button>
        </div>
      ) : null}
      {failure !== null ? <HoldFailureView f={failure} /> : null}
    </div>
  );
}

function HoldFailureView({ f }: { f: HoldFailure }) {
  return f.kind === "changed" ? (
    <p role="alert" data-testid="hold-changed">
      {f.text}
    </p>
  ) : (
    <ErrorText error={f.text} testId="hold-answer-error" />
  );
}

// スーパーバイザーが上げた問いの、調べたことと推奨。関わっていない問い（どちらも空）では何も出さない。
export function SupervisorNote({
  findings,
  recommendation,
}: {
  findings: string | null;
  recommendation: string | null;
}) {
  if (!findings && !recommendation) return null;
  return (
    <div data-testid="hold-supervisor">
      {findings ? (
        <section aria-label="スーパーバイザーが調べたこと">
          <h4>スーパーバイザーが調べたこと</h4>
          <Markdown text={findings} />
        </section>
      ) : null}
      {recommendation ? (
        <section aria-label="推奨">
          <h4>推奨</h4>
          <Markdown text={recommendation} />
        </section>
      ) : null}
    </div>
  );
}
