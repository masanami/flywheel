import { useState } from "react";
import { api } from "../../api/client.ts";
import { ApiError } from "../../api/error.ts";
import type { ProvisionalDecisionWithStatus } from "../../api/types.gen.ts";
import type { LiveState } from "../../live/useLive.ts";
import { DecisionRow } from "../../parts/DecisionRow.tsx";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { OpenToggle } from "../../parts/OpenToggle.tsx";
import { Tag } from "../../parts/Tag.tsx";
import { hrefOf } from "../../shell/route.ts";
import { useScreenData } from "../../shell/useScreenData.ts";
import { type ChallengeGroup, groupDecisions } from "./groups.ts";
import {
  CONFIRMING_LABEL,
  CONFLICT_RELOADED_TEXT,
  DECISIONS_LEAD,
  DECISIONS_TITLE,
  DRAFT_BLOCKS_CONFIRM_TEXT,
  NOTHING_TO_CHECK_TEXT,
  RECORD_ONLY_ONLY_HEADING,
  confirmAllLabel,
  confirmedText,
  recordOnlyText,
  statusLabel,
} from "./words.ts";

// 「任せた判断」の画面（#/a/<名前>/decisions。仕様 §10）。読み取りは ?all=true の 1 回で、区分と状態で分ける。
// 課題ごとに、未確認の見てほしいものを 1 行 1 件で出し、「直す」と「残りの N 件をまとめて認める」を置く。
// 記録だけのものは件数だけを出し、開くと見える。あなた待ちとは別の画面で、その件数・通知には入らない。
export function DecisionsScreen({
  live,
  agentName,
}: {
  live: LiveState;
  agentName: string;
}) {
  const { result, reload } = useScreenData(live, agentName, (signal) =>
    api.provisionalDecisionsAll(agentName, undefined, signal),
  );
  // 直しの文（書きかけ）。行の ID → 文。無ければ欄を閉じている。
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  // この画面で直した行（結果を示すために残す）。
  const [kept, setKept] = useState<
    Record<string, ProvisionalDecisionWithStatus>
  >({});
  // 409 で断られた行（読み直しで消さずに、理由と書いた文を残す）。
  const [pinned, setPinned] = useState<ReadonlySet<string>>(new Set());
  const onStale = (id: string) => {
    setPinned((cur) => new Set(cur).add(id));
    reload();
  };
  const setDraft = (id: string, text: string | null) =>
    setDrafts((cur) => {
      const next = { ...cur };
      if (text === null) delete next[id];
      else next[id] = text;
      return next;
    });
  const onCorrected = (d: ProvisionalDecisionWithStatus) => {
    setKept((cur) => ({ ...cur, [d.id]: d }));
    reload();
  };

  return (
    <section
      className="decisions-screen"
      aria-labelledby="screen-title"
      data-testid="decisions-screen"
    >
      <h2 id="screen-title">{DECISIONS_TITLE}</h2>
      <p className="screen-lead">{DECISIONS_LEAD}</p>
      {result.state === "loading" ? <Loading /> : null}
      {result.state === "error" ? (
        <ErrorText error={result.error} testId="decisions-error" />
      ) : null}
      {result.state === "ready" ? (
        <Loaded
          agentName={agentName}
          list={result.data.provisional_decisions}
          kept={kept}
          drafts={drafts}
          setDraft={setDraft}
          onCorrected={onCorrected}
          onStale={onStale}
          pinned={pinned}
          reload={reload}
        />
      ) : null}
    </section>
  );
}

function Loaded({
  agentName,
  list,
  kept,
  drafts,
  setDraft,
  onCorrected,
  onStale,
  pinned,
  reload,
}: {
  agentName: string;
  list: ProvisionalDecisionWithStatus[];
  kept: Record<string, ProvisionalDecisionWithStatus>;
  drafts: Record<string, string>;
  setDraft: (id: string, text: string | null) => void;
  onCorrected: (d: ProvisionalDecisionWithStatus) => void;
  onStale: (id: string) => void;
  pinned: ReadonlySet<string>;
  reload: () => void;
}) {
  // この画面で直した行は、読み直しの値より送った結果を優先する（読み直しが直す前の値を返しても、結果を出し続ける）。
  const { review, recordOnlyOnly } = groupDecisions(
    list.map((d) => {
      const k = kept[d.id];
      // 直した結果は残すが、課題の状態・題名は読み直した最新の値を使う。
      return k
        ? {
            ...k,
            challenge_status: d.challenge_status,
            challenge_title: d.challenge_title,
          }
        : d;
    }),
    new Set(Object.keys(kept)),
    pinned,
  );
  return (
    <>
      {review.every((g) => g.review.length === 0) ? (
        <p data-testid="decisions-empty">{NOTHING_TO_CHECK_TEXT}</p>
      ) : null}
      {review.length > 0 ? (
        <ul className="decision-groups">
          {review.map((g) => (
            <GroupView
              key={g.id}
              agentName={agentName}
              g={g}
              drafts={drafts}
              setDraft={setDraft}
              onCorrected={onCorrected}
              onStale={onStale}
              reload={reload}
            />
          ))}
        </ul>
      ) : null}
      {recordOnlyOnly.length > 0 ? (
        <RecordOnlyOnly agentName={agentName} groups={recordOnlyOnly} />
      ) : null}
    </>
  );
}

function ChallengeHead({
  agentName,
  g,
}: {
  agentName: string;
  g: ChallengeGroup;
}) {
  return (
    <div className="decision-group-head">
      <a
        href={hrefOf({
          kind: "challenge",
          name: agentName,
          id: g.id,
          view: "tree",
        })}
        data-testid="decision-challenge-link"
      >
        {g.id} {g.title}
      </a>
      <Tag className="decision-status" data-testid="decision-challenge-status">
        {statusLabel(g.status)}
      </Tag>
    </div>
  );
}

function RecordOnlyList({
  g,
  agentName,
}: {
  g: ChallengeGroup;
  agentName: string;
}) {
  const [open, setOpen] = useState(false);
  const noop = () => {};
  return (
    <div className="decision-record-only" data-testid="decision-record-only">
      <span data-testid="decision-record-only-count">
        {recordOnlyText(g.recordOnly.length)}
      </span>
      <OpenToggle open={open} onToggle={() => setOpen((v) => !v)} />
      {open ? (
        <ul>
          {g.recordOnly.map((d) => (
            <DecisionRow
              key={d.id}
              d={d}
              workspace={agentName}
              draft={null}
              onDraft={noop}
              onCorrected={noop}
              onStale={noop}
              readOnly
            />
          ))}
        </ul>
      ) : null}
    </div>
  );
}

function GroupView({
  agentName,
  g,
  drafts,
  setDraft,
  onCorrected,
  onStale,
  reload,
}: {
  agentName: string;
  g: ChallengeGroup;
  drafts: Record<string, string>;
  setDraft: (id: string, text: string | null) => void;
  onCorrected: (d: ProvisionalDecisionWithStatus) => void;
  onStale: (id: string) => void;
  reload: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [note, setNote] = useState<string | null>(null);
  const hasDraft = g.review.some((d) => (drafts[d.id] ?? "").trim() !== "");
  const confirmAll = async () => {
    if (busy || hasDraft) return;
    setBusy(true);
    setError(null);
    setNote(null);
    try {
      const res = await api.provisionalConfirm(agentName, {
        challenge_id: g.id,
        provisional_ids: g.review.map((d) => d.id),
      });
      setNote(confirmedText(res.provisional_decisions.length));
      reload();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        // 見せた組が変わっていた。何も変えていないので、読み直して見直してもらう（自動ではやり直さない）。
        setNote(CONFLICT_RELOADED_TEXT);
        reload();
      } else {
        setError(err);
      }
    } finally {
      setBusy(false);
    }
  };
  return (
    <li
      className="decision-group card"
      data-testid="decision-group"
      data-challenge-id={g.id}
    >
      <ChallengeHead agentName={agentName} g={g} />
      <ul className="decision-rows">
        {[...g.review, ...g.corrected]
          .sort((a, b) => a.recorded_at.localeCompare(b.recorded_at))
          .map((d) => (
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
      {g.review.length > 0 ? (
        <div className="decision-confirm">
          <button
            type="button"
            data-testid="decision-confirm-all"
            disabled={busy || hasDraft}
            onClick={confirmAll}
          >
            {busy ? CONFIRMING_LABEL : confirmAllLabel(g.review.length)}
          </button>
          {hasDraft ? (
            <span className="hint" data-testid="decision-confirm-blocked">
              {DRAFT_BLOCKS_CONFIRM_TEXT}
            </span>
          ) : null}
        </div>
      ) : null}
      {note !== null ? (
        <output className="hint" data-testid="decision-note">
          {note}
        </output>
      ) : null}
      {error !== null ? (
        <ErrorText error={error} testId="decision-confirm-error" />
      ) : null}
      {g.recordOnly.length > 0 ? (
        <RecordOnlyList g={g} agentName={agentName} />
      ) : null}
    </li>
  );
}

function RecordOnlyOnly({
  agentName,
  groups,
}: {
  agentName: string;
  groups: ChallengeGroup[];
}) {
  const [open, setOpen] = useState(false);
  const total = groups.reduce((n, g) => n + g.recordOnly.length, 0);
  return (
    <section
      className="decision-record-only-only"
      data-testid="decision-record-only-only"
    >
      <h3>{RECORD_ONLY_ONLY_HEADING}</h3>
      <span data-testid="decision-record-only-only-count">
        {recordOnlyText(total)}
      </span>
      <OpenToggle open={open} onToggle={() => setOpen((v) => !v)} />
      {open ? (
        <ul className="decision-groups">
          {groups.map((g) => (
            <li key={g.id} className="decision-group card">
              <ChallengeHead agentName={agentName} g={g} />
              <RecordOnlyList g={g} agentName={agentName} />
            </li>
          ))}
        </ul>
      ) : null}
    </section>
  );
}
