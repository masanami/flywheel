import type { StageExpected, StageIssue, StagePair } from "../api/types.gen.ts";
import { EXPECTED_KIND_LABELS, label } from "../labels.ts";
import { ClampedText } from "./ClampedText.tsx";
import { ACTUAL_MISSING_MARK, EXPECTED_MISSING_MARK } from "./stage-marks.ts";

// 論点（問い・選択肢・推奨の印）。読み取り専用。
export function IssuesView({
  issues,
  detail = false,
  heading = "論点",
  notice,
}: {
  issues: StageIssue[];
  detail?: boolean;
  heading?: string;
  notice?: string;
}) {
  return (
    <section
      aria-label={heading}
      data-stage="issues"
      data-testid={detail ? "detail-issues" : undefined}
      className={detail ? "detail-section" : undefined}
    >
      <h3>{heading}</h3>
      {notice && <output>{notice}</output>}
      {issues.length > 0 && (
        <ol>
          {issues.map((issue, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
            <li key={i}>
              {(!detail || issue.question.trim()) && (
                <div data-field="question">
                  <ClampedText text={issue.question} />
                </div>
              )}
              <ul>
                {issue.options.map((o, j) =>
                  !detail || o.label.trim() || o.example?.trim() ? (
                    // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
                    <li key={j} data-recommended={j + 1 === issue.recommended}>
                      {(!detail || o.label.trim()) && (
                        <ClampedText text={o.label} />
                      )}
                      {j + 1 === issue.recommended ? "（推奨）" : ""}
                      {o.example?.trim() ? (
                        <div>
                          例: <ClampedText text={o.example} />
                        </div>
                      ) : null}
                    </li>
                  ) : null,
                )}
              </ul>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

export function IssuesAnswerView({ answer }: { answer: string }) {
  return (
    <section aria-label="論点の決定" data-stage="issues-answer">
      <h3>論点の決定</h3>
      <ClampedText text={answer} />
    </section>
  );
}

// 予想の例 1 つ。種類・場面・変更前・変更後を出す（仕様の表の各例と同じ。ターミナルの要約も変更前を出す）。
function ExpectedBody({
  e,
  detail = false,
  beforeLabel = "変更前",
}: { e: StageExpected; detail?: boolean; beforeLabel?: string }) {
  const kind = label(EXPECTED_KIND_LABELS, e.kind);
  const scene = detail
    ? [kind, e.scene].filter((s) => s.trim()).join("・")
    : `${kind}・${e.scene}`;
  return (
    <>
      予想{scene && `（${scene}）`}:
      {(!detail || e.before.trim()) && (
        <div data-field="before">
          {beforeLabel}: <ClampedText text={e.before} />
        </div>
      )}
      {(!detail || e.after.trim()) && (
        <div data-field="after">
          変更後: <ClampedText text={e.after} />
        </div>
      )}
    </>
  );
}

// 予想（完了したら見えるもの）の一覧。計画の承認の要約で使う。
export function ExpectedView({ expected }: { expected: StageExpected[] }) {
  return (
    <section aria-label="予想" data-stage="expected">
      <h3>予想</h3>
      <ol>
        {expected.map((e, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
          <li key={i} data-field="expected">
            <ExpectedBody e={e} />
          </li>
        ))}
      </ol>
    </section>
  );
}

// 予想と実物の対。core の Pairs の結果をそのまま 1 行ずつ出す（UI では位置で対を組まない）。
// 片側が null の行には印を出す。quietWhenNoActual のときは、実物がどの行にも無い間
// （計画の承認の時点。実物は完了確認で入る）だけ実物の欄に印を出さない（欠けているのではなく、まだ無いだけ）。
// 完了確認の要約は指定せず、常に印を出す。
export function PairsView({
  pairs,
  quietWhenNoActual = false,
  detail = false,
  beforeLabel = "変更前",
}: {
  pairs: StagePair[];
  quietWhenNoActual?: boolean;
  detail?: boolean;
  beforeLabel?: string;
}) {
  const showActualMark =
    !quietWhenNoActual || pairs.some((p) => p.actual !== null);
  return (
    <section aria-label="予想と実物" data-stage="pairs">
      {!detail && <h3>予想と実物</h3>}
      <ol>
        {pairs.map((p, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
          <li key={i} data-pair={i}>
            {p.expected ? (
              <div data-field="expected">
                <ExpectedBody
                  e={p.expected}
                  detail={detail}
                  beforeLabel={beforeLabel}
                />
              </div>
            ) : (
              <div data-field="expected" data-mark="expected-missing">
                {EXPECTED_MISSING_MARK}
              </div>
            )}
            {p.actual ? (
              <div data-field="actual">
                実物
                {(!detail || p.actual.scene.trim()) && `（${p.actual.scene}）`}:{" "}
                {p.actual.after.trim() && <ClampedText text={p.actual.after} />}
              </div>
            ) : showActualMark ? (
              <div data-field="actual" data-mark="actual-missing">
                {ACTUAL_MISSING_MARK}
              </div>
            ) : null}
          </li>
        ))}
      </ol>
    </section>
  );
}

export function NonGoalsView({
  nonGoals,
  detail = false,
}: { nonGoals: string[]; detail?: boolean }) {
  return (
    <section
      aria-label="やらないこと"
      data-stage="non-goals"
      data-testid={detail ? "detail-non-goals" : undefined}
      className={detail ? "detail-section" : undefined}
    >
      <h3>やらないこと</h3>
      <ul>
        {nonGoals.map((g, i) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
          <li key={i}>
            <ClampedText text={g} />
          </li>
        ))}
      </ul>
    </section>
  );
}
