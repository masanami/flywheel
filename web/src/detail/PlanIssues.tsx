import { useEffect, useState } from "react";
import { api } from "../api/client.ts";
import type {
  ApprovalSummary,
  ShowCardResponse,
  StageIssue,
} from "../api/types.gen.ts";
import { IssuesView } from "../parts/StagesDetail.tsx";
import {
  ISSUES_HEADING,
  PLAN_ANSWERS_LOADING,
  PLAN_ANSWERS_UNAVAILABLE,
} from "../screens/challenge/words.ts";

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

// plans[].spec は J2 の生の JSON。最新版の構造化された問いだけを対象にする。
// 問いの形は論点（StageIssue）と同じ。
function specQuestions(spec: unknown): StageIssue[] {
  if (!isRecord(spec) || !Array.isArray(spec.topics)) return [];
  return spec.topics.flatMap((topic) =>
    isRecord(topic) && Array.isArray(topic.questions)
      ? topic.questions.flatMap((q) =>
          isRecord(q) && typeof q.question === "string"
            ? [
                {
                  question: q.question,
                  options: Array.isArray(q.options)
                    ? q.options.flatMap((o) =>
                        isRecord(o) && typeof o.label === "string"
                          ? [
                              {
                                label: o.label,
                                example:
                                  typeof o.example === "string"
                                    ? o.example
                                    : null,
                              },
                            ]
                          : [],
                      )
                    : [],
                  recommended:
                    typeof q.recommended === "number" ? q.recommended : 0,
                },
              ]
            : [],
        )
      : [],
  );
}

export function PlanIssues({
  show,
  agentName,
  legacyIssues,
}: {
  show: ShowCardResponse;
  agentName: string;
  legacyIssues: StageIssue[];
}) {
  const latest = [...show.plans].sort((a, b) => b.version - a.version)[0];
  const specQs = specQuestions(latest?.spec);
  const texts = specQs.map((q) => q.question);
  // 同じ問いが旧形式にもある場合は構造化計画を優先する。
  const legacy = legacyIssues.filter((q) => !texts.includes(q.question));
  if (
    !latest ||
    texts.length === 0 ||
    show.challenge.status !== "awaiting_plan_approval"
  ) {
    return legacy.length ? (
      <IssuesView issues={legacy} detail heading={ISSUES_HEADING} />
    ) : null;
  }
  return (
    <PendingPlanIssues
      show={show}
      agentName={agentName}
      planVersion={latest.version}
      specQs={specQs}
      legacy={legacy}
    />
  );
}

// 回答は plan_answer にあり、詳細の spec や holds には含まれない。
// 承認待ちの詳細応答に対してのみ要約を読み、同じ課題・版の回答を使う。
// 取り直しは課題の ID・課題の版・計画の版が変わったときだけにし、
// 取り直しの間は前の結果を出したままにする（変化の合図のたびに点滅させない）。
function PendingPlanIssues({
  show,
  agentName,
  planVersion,
  specQs,
  legacy,
}: {
  show: ShowCardResponse;
  agentName: string;
  planVersion: number;
  specQs: StageIssue[];
  legacy: StageIssue[];
}) {
  const challengeId = show.challenge.id;
  const challengeVersion = show.challenge.version;
  const key = `${agentName}\u0000${challengeId}\u0000${challengeVersion}\u0000${planVersion}`;
  const [loaded, setLoaded] = useState<{
    key: string;
    approval: ApprovalSummary | null;
  } | null>(null);
  useEffect(() => {
    let cancelled = false;
    api.approvalSummary(agentName, challengeId).then(
      ({ approval }) => {
        if (!cancelled) setLoaded({ key, approval });
      },
      () => {
        if (!cancelled) setLoaded({ key, approval: null });
      },
    );
    return () => {
      cancelled = true;
    };
  }, [key, agentName, challengeId]);
  const current = loaded?.key === key ? loaded : null;
  const approval = current?.approval;
  const plan = approval?.plan;
  const questions = plan?.topics?.flatMap((t) => t.questions) ?? [];
  // 承認要約は回答付きの同じ構造化計画を返す。版が異なる・問いの対応を
  // 確認できない場合は、未回答と決めつけず、問いは出したまま確認できない旨を添える。
  const matches =
    approval?.kind === "plan" &&
    approval.challenge_id === challengeId &&
    approval.version === challengeVersion &&
    plan?.version === planVersion &&
    questions.length === specQs.length &&
    questions.every(
      (q, i) =>
        q.number === i + 1 &&
        q.question === specQs[i]?.question &&
        Object.hasOwn(q, "answer"),
    );
  const issues = !current
    ? legacy
    : matches
      ? [...legacy, ...questions.filter((q) => q.answer === null)]
      : [...legacy, ...specQs];
  const notice = !current
    ? PLAN_ANSWERS_LOADING
    : matches
      ? undefined
      : PLAN_ANSWERS_UNAVAILABLE;
  return issues.length || notice ? (
    <IssuesView
      issues={issues}
      detail
      heading={ISSUES_HEADING}
      notice={notice}
    />
  ) : null;
}
