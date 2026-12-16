import { confirmedText } from "../../activity.tsx";
import { api } from "../../api/client.ts";
import type { ChallengeCard } from "../../api/types.gen.ts";
import {
  PROGRESS_CATEGORIES,
  PROGRESS_CATEGORY_LABELS,
  PROGRESS_REASON_LABELS,
  type ProgressCategoryKey,
  TASK_SPENT_LABEL,
  label,
  otherRunningTasksText,
  progressCategoryOf,
  stepText,
} from "../../labels.ts";
import type { LiveState } from "../../live/useLive.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { Tag, type TagTone } from "../../parts/Tag.tsx";
import { When } from "../../parts/When.tsx";
import { hrefOf } from "../../shell/route.ts";
import { useScreenData } from "../../shell/useScreenData.ts";
import { formatUsd } from "../../usd.ts";
import { WORK_HELP, WORK_UNKNOWN } from "./words.ts";

type WorkCategory = ProgressCategoryKey;

// 区分の見出しと件数の札の色の種類（試作 docs/features/screen-cleanup/prototype/v8.css の区分の見出しの色から）。
// 進行中は AI の紫、あなた待ちは人の番の橙、順番待ちは無色。停止は人の番でも AI の番でもないので
// 停止の赤み（試作は人の番と同じ橙だったが、見分けにくかった）。不明は誤りではないので灰。
const CATEGORY_TONES: Record<WorkCategory, TagTone> = {
  in_progress: "ai",
  stopped: "stopped",
  awaiting_human: "human",
  queued: "plain",
  unknown: "unknown",
};

function categoryOf(c: ChallengeCard): WorkCategory {
  return progressCategoryOf(c.card.progress?.category);
}

// 区分の導出は core の責務。ここでは対象外を数え、受け取った区分に並べるだけ。
function collect(cards: ChallengeCard[]) {
  const groups: Record<WorkCategory, ChallengeCard[]> = {
    in_progress: [],
    stopped: [],
    awaiting_human: [],
    queued: [],
    unknown: [],
  };
  const seen = new Set<string>();
  let planning = 0;
  let completion = 0;
  let aiBlocked = 0;
  for (const c of cards) {
    if (seen.has(c.id)) continue;
    seen.add(c.id);
    if (c.status === "done" || c.status === "withdrawn") continue;
    if (c.status === "awaiting_completion_approval") completion++;
    else if (c.card.progress?.planning) planning++;
    else if (c.card.progress?.ai_blocked) aiBlocked++;
    else groups[categoryOf(c)].push(c);
  }
  return { groups, planning, completion, aiBlocked };
}

function detailHref(agentName: string, id: string) {
  return hrefOf({ kind: "challenge", name: agentName, id, view: "tree" });
}

function reasonOf(c: ChallengeCard, category: WorkCategory) {
  const p = c.card.progress;
  if (category === "stopped")
    return p?.stop_reason
      ? label(PROGRESS_REASON_LABELS, p.stop_reason)
      : "停止理由は不明";
  if (category === "queued")
    return p?.queued_reason
      ? label(PROGRESS_REASON_LABELS, p.queued_reason)
      : null;
  if (category === "unknown") {
    if (
      c.card.modifiers.includes("unresponsive") ||
      c.card.activity?.kind === "unconfirmed"
    ) {
      const at =
        c.card.activity?.kind === "unconfirmed"
          ? confirmedText(c.card.activity)
          : null;
      return ["確認が途絶えた", at, WORK_UNKNOWN].filter(Boolean).join("・");
    }
    return WORK_UNKNOWN;
  }
  return p?.ai_handling ? "AI が対応中" : null;
}

function WorkRow({
  c,
  category,
  agentName,
}: { c: ChallengeCard; category: WorkCategory; agentName: string }) {
  const p = c.card.progress;
  const step = p?.step;
  const reason = reasonOf(c, category);
  // 試作 v8 の 1 行の並び。止まっている理由などは別の行にせず、最新のひとことの先頭に置く（狭くても理由が先に見える）。
  const latest = [reason, c.card.headline].filter(Boolean).join("・") || "—";
  const resumeAt =
    category === "stopped" &&
    p?.resume_at &&
    Number.isFinite(Date.parse(p.resume_at))
      ? p.resume_at
      : null;
  return (
    <li>
      <a
        className="work-row"
        data-work-id={c.id}
        href={detailHref(agentName, c.id)}
      >
        {/* 番号は取り込み元の Issue の番号（試作 v8 の #1491）。結び付きの無い課題は課題の番号。 */}
        <span className="work-id">
          {c.issue_number != null ? `#${c.issue_number}` : c.id}
        </span>
        <span className="work-title" title={c.title}>
          {c.title}
        </span>
        <span className="work-latest" title={latest}>
          {latest}
        </span>
        {/* 末尾の部分: タスク数・ステップの札・札の横の補足。広い幅では右端に寄せ、狭い幅では最後の行へ左ぞろえで送る。 */}
        <span className="work-side">
          <small className="work-tasks">
            {p?.tasks_done != null && p.tasks_total != null
              ? `タスク ${p.tasks_done} / ${p.tasks_total}`
              : "—"}
          </small>
          <Tag className="work-step">{step ? stepText(step) : "—"}</Tag>
          {/* 札は 1 つのタスクのステップしか示さないので、同じ課題でほかに動いているタスクの数を札の横に添える（#1752）。 */}
          {step && step.other_running_tasks > 0 ? (
            <small className="work-others">
              {otherRunningTasksText(step.other_running_tasks)}
            </small>
          ) : null}
          {resumeAt ? (
            <small className="work-resume">
              <When at={resumeAt} /> に上限回復（自動再開なし）
            </small>
          ) : null}
        </span>
      </a>
    </li>
  );
}

export function WorkScreen({
  live,
  agentName,
}: { live: LiveState; agentName: string }) {
  const { result } = useScreenData(live, agentName, () => api.tree(agentName));
  const data = live.data[agentName];
  const work =
    data?.challenges && !data.error
      ? collect(data.challenges.challenges)
      : null;
  return (
    <section
      className="work-screen"
      data-testid="work-screen"
      aria-labelledby="screen-title"
    >
      <h2 id="screen-title">仕事の状態</h2>
      {data?.error ? (
        <ErrorText error={data.error} />
      ) : !work ? (
        <Loading />
      ) : null}
      {work &&
        PROGRESS_CATEGORIES.map((key) => (
          <section
            className="work-group card"
            key={key}
            data-work-category={key}
          >
            <h3 className="work-heading" data-tone={CATEGORY_TONES[key]}>
              <span className="work-heading-label">
                {PROGRESS_CATEGORY_LABELS[key]}
                <Tag tone={CATEGORY_TONES[key]} className="work-count">
                  {work.groups[key].length}
                </Tag>
              </span>
              {WORK_HELP[key] ? (
                <details className="work-help">
                  <summary
                    aria-label={`${PROGRESS_CATEGORY_LABELS[key]}の説明`}
                  >
                    ?
                  </summary>
                  <span>{WORK_HELP[key]}</span>
                </details>
              ) : null}
            </h3>
            <ul className="work-rows">
              {work.groups[key].map((c) => (
                <WorkRow
                  key={c.id}
                  c={c}
                  category={key}
                  agentName={agentName}
                />
              ))}
            </ul>
            {key === "in_progress" ? (
              <p className="hint">
                AI が計画を作っているもの {work.planning}{" "}
                件。できたら「あなた待ち」に出ます。
              </p>
            ) : null}
            {key === "awaiting_human" ? (
              <p className="hint">
                完了確認を待っているもの {work.completion}{" "}
                件は、あなた待ちの画面にだけ出します。
              </p>
            ) : null}
          </section>
        ))}
      {work ? (
        <p className="hint">
          AI からは進めないもの {work.aiBlocked}{" "}
          件は、一覧の区分には出しません。
        </p>
      ) : null}
      {result.state === "loading" ? <Loading /> : null}
      {result.state === "error" ? (
        <ErrorText
          label="最近の完了を読み込めませんでした"
          error={result.error}
        />
      ) : null}
      {result.state === "ready" ? (
        <details className="work-recent card" data-testid="work-recent">
          <summary>最近の完了 {result.data.recent_done.length} 件</summary>
          <ul className="work-rows">
            {result.data.recent_done.map((c) => (
              <li key={c.id}>
                <a href={detailHref(agentName, c.id)}>{c.title}</a>
                {/* 完了した日時と使った額（試作 v8 の「12/04・使った額 15.3 USD」）。完了の時刻が記録に無い課題は日時を出さない。 */}
                <small className="work-recent-meta" data-testid="recent-meta">
                  {c.done_at ? (
                    <>
                      <When at={c.done_at} />・
                    </>
                  ) : null}
                  {TASK_SPENT_LABEL} {formatUsd(c.cost_usd)}
                </small>
              </li>
            ))}
          </ul>
        </details>
      ) : null}
    </section>
  );
}
