import { useRef, useState } from "react";
import { api } from "../api/client.ts";
import type { ProvisionalDecisionWithStatus } from "../api/types.gen.ts";
import type { LiveState } from "../live/useLive.ts";
import { DecisionRow } from "../parts/DecisionRow.tsx";
import { ErrorText } from "../parts/ErrorText.tsx";
import { OpenToggle } from "../parts/OpenToggle.tsx";
import { recordOnlyText } from "../screens/decisions/words.ts";
import { useScreenData } from "../shell/useScreenData.ts";
import { REPLAN_NOTE, decidedHeading } from "./words.ts";

// 完了確認の「この課題で代わりに決めたこと」の箱の状態（仕様 §9）。承認の要約とは別の口（課題で絞った仮決めの一覧）から読み、
// 承認の要約が読めるかどうかと切り離す。読み直しで失敗しても、最後に読めた中身を残す。
export interface DecisionsBoxState {
  // 読めたか（まだ一度も読めていなければ false）。
  readable: boolean;
  // 最後の読み取りが失敗したか（読み直しの合図）。
  failed: boolean;
  // 箱に出している未確認の見てほしいものの ID（昇順）。
  shownIds: string[];
  // 書きかけ（空白だけでない）の直しがあるか。
  hasDraft: boolean;
  // 直した行・409 で断られた行を残しているか（箱を閉じない）。
  keeping: boolean;
  // 直しの欄を開いている（送信中を含む）か。
  editing: boolean;
  reload: () => void;
  node: React.ReactNode;
}

const byRecorded = (
  a: ProvisionalDecisionWithStatus,
  b: ProvisionalDecisionWithStatus,
) => a.recorded_at.localeCompare(b.recorded_at) || a.id.localeCompare(b.id);

const idNum = (id: string): number => Number(id.replace(/^\D+/, ""));

export function useDecisionsBox(
  live: LiveState,
  agentName: string,
  challengeId: string,
): DecisionsBoxState {
  const { result, reload } = useScreenData(
    live,
    agentName,
    (signal) => api.provisionalDecisionsAll(agentName, { challengeId }, signal),
    [challengeId],
  );
  const last = useRef<ProvisionalDecisionWithStatus[] | null>(null);
  if (result.state === "ready")
    last.current = result.data.provisional_decisions;
  const list = last.current;

  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [kept, setKept] = useState<
    Record<string, ProvisionalDecisionWithStatus>
  >({});
  const [pinned, setPinned] = useState<ReadonlySet<string>>(new Set());
  const [open, setOpen] = useState(false);
  const setDraft = (id: string, text: string | null) =>
    setDrafts((cur) => {
      const next = { ...cur };
      if (text === null) delete next[id];
      else next[id] = text;
      return next;
    });

  const rows = (list ?? []).map((d) => kept[d.id] ?? d);
  const review = rows
    .filter((d) => d.review_class === "review" && d.status === "pending")
    .sort(byRecorded);
  const recordOnly = rows
    .filter((d) => d.review_class === "record_only" && d.status === "pending")
    .sort(byRecorded);
  // この画面で直した行と、409 で断られた行は、結果・理由と書いた文を示すために残す。
  const keptRows = rows
    .filter(
      (d) =>
        (d.status === "corrected" && kept[d.id] !== undefined) ||
        (d.status !== "pending" && pinned.has(d.id)),
    )
    .sort(byRecorded);
  const shownIds = review.map((d) => d.id).sort((a, b) => idNum(a) - idNum(b));
  // 書きかけは、いま直せる行（未確認の見てほしいもの）のものだけを数える（別の画面で確かめられた行の文で詰まらない）。
  const editable = new Set(review.map((d) => d.id));
  const live_ = Object.entries(drafts).filter(([id]) => editable.has(id));
  const hasDraft = live_.some(([, t]) => t.trim() !== "");
  const editing = live_.length > 0;
  const keeping = keptRows.length > 0;
  const replanned = keptRows.some((d) => d.correction_effect === "replan");

  const onStale = (id: string) => {
    setPinned((cur) => new Set(cur).add(id));
    reload();
  };
  const onCorrected = (d: ProvisionalDecisionWithStatus) => {
    setKept((cur) => ({ ...cur, [d.id]: d }));
    reload();
  };

  let node: React.ReactNode = null;
  if (list === null) {
    if (result.state === "error")
      node = <ErrorText error={result.error} testId="decisions-box-error" />;
  } else if (review.length > 0 || recordOnly.length > 0 || keeping) {
    const lines = [...review, ...keptRows].sort(byRecorded);
    node = (
      <section
        className="decisions-box"
        aria-label="代わりに決めたこと"
        data-testid="decisions-box"
      >
        <p
          className="decisions-box-heading"
          data-testid="decisions-box-heading"
        >
          <b>{decidedHeading(review.length)}</b>
        </p>
        {lines.length > 0 ? (
          <ul className="decision-rows">
            {lines.map((d) => (
              <DecisionRow
                key={d.id}
                d={d}
                workspace={agentName}
                draft={drafts[d.id] ?? null}
                onDraft={setDraft}
                onCorrected={onCorrected}
                onStale={onStale}
              />
            ))}
          </ul>
        ) : null}
        {replanned ? (
          <p data-testid="decisions-box-replan">{REPLAN_NOTE}</p>
        ) : null}
        {recordOnly.length > 0 ? (
          <div
            className="decision-record-only"
            data-testid="decision-record-only"
          >
            <span data-testid="decision-record-only-count">
              {recordOnlyText(recordOnly.length)}
            </span>
            <OpenToggle open={open} onToggle={() => setOpen((v) => !v)} />
            {open ? (
              <ul>
                {recordOnly.map((d) => (
                  <DecisionRow
                    key={d.id}
                    d={d}
                    workspace={agentName}
                    draft={null}
                    onDraft={() => {}}
                    onCorrected={() => {}}
                    onStale={() => {}}
                    readOnly
                  />
                ))}
              </ul>
            ) : null}
          </div>
        ) : null}
      </section>
    );
  }
  return {
    readable: list !== null && result.state === "ready",
    failed: result.state === "error",
    shownIds,
    hasDraft,
    keeping,
    editing,
    reload,
    node,
  };
}
