import type { ProvisionalDecisionWithStatus } from "../../api/types.gen.ts";

// 「任せた判断」の一覧（?all=true の 1 回の読み取り）を、課題ごとの組にする（§10）。
// 見てほしいもの（review_class が review・状態 pending）と、記録だけのもの（record_only・pending）に分ける。
// 確かめ済みの行は出さない。ただし、この画面で直した行は結果を示すために keptIds にあるものだけ残す。

export type ChallengeGroup = {
  id: string;
  title: string;
  // 課題のいまの状態の語（challenge_status）。
  status: string;
  // 未確認の見てほしいもの（まとめて認める N と、見せた組の元）。
  review: ProvisionalDecisionWithStatus[];
  // この画面で直した行（結果を示す。N には数えない）。
  corrected: ProvisionalDecisionWithStatus[];
  // 状態 pending の記録だけのもの。
  recordOnly: ProvisionalDecisionWithStatus[];
  // 並びの鍵: 未確認の見てほしいものの中で最も古い記録の時刻（無ければ null。直した行は含めない）。
  oldest: string | null;
  // 直した行だけの課題の並びの鍵（結果を残すための行の最も古い時刻）。
  keptOldest: string | null;
};

const idNum = (id: string): number => Number(id.replace(/^\D+/, ""));

export function groupDecisions(
  list: ProvisionalDecisionWithStatus[],
  keptIds: ReadonlySet<string>,
  // 409 で断られた行。読み直しで状態が変わっても、断りの理由と書いた文を残すために出し続ける。
  pinnedIds: ReadonlySet<string> = new Set(),
): { review: ChallengeGroup[]; recordOnlyOnly: ChallengeGroup[] } {
  const byChallenge = new Map<string, ChallengeGroup>();
  for (const d of list) {
    const isReview = d.review_class === "review" && d.status === "pending";
    const isKept =
      (d.status === "corrected" && keptIds.has(d.id)) ||
      (d.status !== "pending" && pinnedIds.has(d.id));
    const isRecordOnly =
      d.review_class === "record_only" && d.status === "pending";
    if (!isReview && !isKept && !isRecordOnly) continue;
    let g = byChallenge.get(d.challenge_id);
    if (!g) {
      g = {
        id: d.challenge_id,
        title: d.challenge_title,
        status: d.challenge_status,
        review: [],
        corrected: [],
        recordOnly: [],
        oldest: null,
        keptOldest: null,
      };
      byChallenge.set(d.challenge_id, g);
    }
    if (isReview) g.review.push(d);
    else if (isKept) g.corrected.push(d);
    else g.recordOnly.push(d);
    if (isReview && (g.oldest === null || d.recorded_at < g.oldest))
      g.oldest = d.recorded_at;
    if (isKept && (g.keptOldest === null || d.recorded_at < g.keptOldest))
      g.keptOldest = d.recorded_at;
  }
  const all = [...byChallenge.values()];
  const key = (g: ChallengeGroup) => g.oldest ?? g.keptOldest ?? "";
  const withReview = all
    .filter((g) => g.review.length > 0 || g.corrected.length > 0)
    .sort(
      (a, b) =>
        // 未確認の見てほしいものがある課題を先に、古い順。直した行だけの課題は後ろ。
        Number(a.oldest === null) - Number(b.oldest === null) ||
        key(a).localeCompare(key(b)) ||
        idNum(a.id) - idNum(b.id),
    );
  const recordOnlyOnly = all
    .filter((g) => g.review.length === 0 && g.corrected.length === 0)
    .sort((a, b) => idNum(a.id) - idNum(b.id));
  return { review: withReview, recordOnlyOnly };
}
