import type { DirectCompletion } from "../api/types.gen.ts";
import { safeHref } from "../safeHref.ts";

export const DIRECT_COMPLETION_HEADING = "親が直接行った成果物";
export const DIRECT_COMPLETION_NOTE =
  "対話のセッションの親が直接行った作業です。完了の検証（自動の確認）は通っていません。成果物と完了条件を見て判断してください。";

// 親が直接行った作業の成果物の参照（URL・PR・Issue コメントなど。run を介さない）はリンクとして出す。
// 参照は外部の文字列なので、http(s) の URL だけをリンクにする（javascript: などは文字のまま出す）。
export function ArtifactList({ artifacts }: { artifacts: string[] }) {
  return (
    <ul className="direct-completion-artifacts">
      {artifacts.map((ref, i) => {
        const href = safeHref(ref);
        return (
          // biome-ignore lint/suspicious/noArrayIndexKey: 同じ参照が並びうる固定の一覧
          <li key={i}>
            {href ? (
              <a href={href} target="_blank" rel="noopener noreferrer">
                {ref}
              </a>
            ) : (
              <span>{ref}</span>
            )}
          </li>
        );
      })}
    </ul>
  );
}

// 承認の要約では完了条件の次に、課題の詳細では記録ごとに出す。
export function DirectCompletionView({
  completion,
  showNote = false,
  heading: Heading = "h4",
}: {
  completion: DirectCompletion;
  showNote?: boolean;
  heading?: "h3" | "h4";
}) {
  return (
    <div data-testid="direct-completion">
      <Heading>{DIRECT_COMPLETION_HEADING}</Heading>
      {showNote ? <p>{DIRECT_COMPLETION_NOTE}</p> : null}
      <ArtifactList artifacts={completion.artifacts} />
      {completion.note ? (
        <p className="card-detail-multiline">説明: {completion.note}</p>
      ) : null}
    </div>
  );
}
