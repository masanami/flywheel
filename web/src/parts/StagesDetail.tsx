import type { StageExpected, StageIssue, StagePair } from "../api/types.gen.ts";
import { EXPECTED_KIND_LABELS, label } from "../labels.ts";
import { ClampedText } from "./ClampedText.tsx";
import { Tag } from "./Tag.tsx";
import { ACTUAL_MISSING_MARK, EXPECTED_MISSING_MARK } from "./stage-marks.ts";

// 論点（問い・選択肢・推奨の印）。読み取り専用。
export function IssuesView({
  issues,
  detail = false,
  heading = "論点",
  notice,
  embedded = false,
}: {
  issues: StageIssue[];
  detail?: boolean;
  heading?: string;
  notice?: string;
  // 別の節の中に置く（自分の見出しと枠を持たない）。
  embedded?: boolean;
}) {
  const Wrap = embedded ? "div" : "section";
  return (
    <Wrap
      aria-label={embedded ? undefined : heading}
      data-stage="issues"
      data-testid={detail ? "detail-issues" : undefined}
      className={detail && !embedded ? "detail-section" : undefined}
    >
      {embedded ? null : <h3>{heading}</h3>}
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
    </Wrap>
  );
}

// 予想の例 1 つ。種類・場面・変更前・変更後を出す（仕様の表の各例と同じ。ターミナルの要約も変更前を出す）。
function ExpectedBody({
  e,
  beforeLabel = "変更前",
}: { e: StageExpected; beforeLabel?: string }) {
  const kind = label(EXPECTED_KIND_LABELS, e.kind);
  return (
    <>
      予想（{kind}・{e.scene}）:
      <div data-field="before">
        {beforeLabel}: <ClampedText text={e.before} />
      </div>
      <div data-field="after">
        変更後: <ClampedText text={e.after} />
      </div>
    </>
  );
}

// 課題の詳細の期待する結果の 1 場面（試作 v8 の .st-scene）: 場面の題（種類の札と場面）、
// 「現状 → 変更後」の 2 つの枠、その下に実物。空の欄は出さない。
function DetailScene({
  e,
  beforeLabel,
}: { e: StageExpected; beforeLabel: string }) {
  const kind = e.kind.trim() ? label(EXPECTED_KIND_LABELS, e.kind) : "";
  return (
    <>
      {(kind || e.scene.trim()) && (
        <div className="detail-scene-title">
          {kind && <Tag className="detail-scene-kind">{kind}</Tag>}
          {e.scene.trim() && <ClampedText text={e.scene} />}
        </div>
      )}
      {(e.before.trim() || e.after.trim()) && (
        <div className="detail-scene-ba">
          {e.before.trim() && (
            <div data-field="before">
              <small>{beforeLabel}</small>
              <ClampedText text={e.before} />
            </div>
          )}
          {e.before.trim() && e.after.trim() && (
            <span className="detail-scene-arrow" aria-hidden="true">
              →
            </span>
          )}
          {e.after.trim() && (
            <div data-field="after" className="after">
              <small>変更後</small>
              <ClampedText text={e.after} />
            </div>
          )}
        </div>
      )}
    </>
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
      <ol className={detail ? "detail-scenes" : undefined}>
        {pairs.map((p, i) => (
          <li
            // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
            key={i}
            data-pair={i}
            className={detail ? "detail-scene" : undefined}
          >
            {p.expected && detail ? (
              <div data-field="expected">
                <DetailScene e={p.expected} beforeLabel={beforeLabel} />
              </div>
            ) : p.expected ? (
              <div data-field="expected">
                <ExpectedBody e={p.expected} beforeLabel={beforeLabel} />
              </div>
            ) : (
              <div data-field="expected" data-mark="expected-missing">
                {EXPECTED_MISSING_MARK}
              </div>
            )}
            {p.actual && detail ? (
              <div data-field="actual" className="detail-scene-actual">
                <small>
                  実物{p.actual.scene.trim() && `（${p.actual.scene}）`}
                </small>
                {p.actual.after.trim() && <ClampedText text={p.actual.after} />}
              </div>
            ) : p.actual ? (
              <div data-field="actual">
                実物
                {`（${p.actual.scene}）`}:{" "}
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
  const list = (
    <ul>
      {nonGoals.map((g, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
        <li key={i}>
          <ClampedText text={g} />
        </li>
      ))}
    </ul>
  );
  // 課題の詳細では畳んだ節で出す。
  if (detail)
    return (
      <details
        className="detail-section"
        data-stage="non-goals"
        data-testid="detail-non-goals"
      >
        <summary>やらないこと</summary>
        {list}
      </details>
    );
  return (
    <section aria-label="やらないこと" data-stage="non-goals">
      <h3>やらないこと</h3>
      {list}
    </section>
  );
}
