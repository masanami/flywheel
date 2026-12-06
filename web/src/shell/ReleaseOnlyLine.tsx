import type { ReleaseOnlyStart } from "../api/types.gen.ts";

// 承認の後に、サイクルは始めずに承認した課題の承認済みの release だけを流したか（cycle.release_only）の語。
// labels.ts の既存の語は変えず、ここに置く。
export const RELEASE_ONLY_STARTED_TEXT = (id: string) =>
  `承認した課題（${id}）の main マージを始めました。`;
export const RELEASE_ONLY_FAILED_TEXT = (id: string, error: string) =>
  `承認した課題${id === "" ? "" : `（${id}）`}の main マージを始められませんでした: ${error}`;

// cycle.release_only を 1 行で出す部品（無ければ何も出さない）。
export function ReleaseOnlyLine({
  release,
}: {
  release?: ReleaseOnlyStart | null;
}) {
  if (!release) return null;
  const failed = !release.started || (release.error ?? "") !== "";
  return (
    <p
      className="release-only-line"
      data-testid="release-only-line"
      data-started={failed ? "false" : "true"}
    >
      {failed
        ? RELEASE_ONLY_FAILED_TEXT(
            release.challenge_id,
            release.error ?? "理由は不明です",
          )
        : RELEASE_ONLY_STARTED_TEXT(release.challenge_id)}
    </p>
  );
}
