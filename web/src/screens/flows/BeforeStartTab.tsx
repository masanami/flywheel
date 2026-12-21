import { useState } from "react";
import { api } from "../../api/client.ts";
import type {
  BeforeStartMetricsResponse,
  BeforeStartSide,
} from "../../api/types.gen.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { type ScreenData, useTargetLoad } from "../../shell/useScreenData.ts";
import {
  REFERENCE_GROUPS,
  changeLabel,
  formatReference,
  isFew,
  ratio,
  referenceChange,
} from "./beforeStartModel.ts";
import {
  BEFORE_START_ANSWERED_LABEL,
  BEFORE_START_DOWN_LABEL,
  BEFORE_START_FEW_NOTE,
  BEFORE_START_HEADING,
  BEFORE_START_NONE_TEXT,
  BEFORE_START_NO_CHANGE,
  BEFORE_START_NO_RATIO,
  BEFORE_START_RATINGS,
  BEFORE_START_REASONS,
  BEFORE_START_REFERENCE_CHANGE_HEADING,
  BEFORE_START_REFERENCE_HEADING,
  BEFORE_START_REFERENCE_NOTE,
  BEFORE_START_REFERENCE_WAIT_NOTE,
  BEFORE_START_SELECT_LABEL,
  BEFORE_START_SIDES,
  BEFORE_START_UP_LABEL,
} from "./words.ts";

// 「実績」の「着手まで」。変更を 1 つ選び、その前と後に計画ができた課題の件数とアンケートの答えを並べる。
// 読むのは、開いたときと、変更を選び直したときだけ（ストアの変化では読み直さない）。選び直した後に前の応答が遅れて届いても、表示を上書きしない
// （useTargetLoad が、読み直しの合図が変わった時点で前の読み取りの結果を捨てる）。アンケートの表の下に、参考の数字の表を置く（変更が無いときは何も出さない）。
export function BeforeStartTab({ agentName }: { agentName: string }) {
  const [picked, setPicked] = useState<string | undefined>(undefined);
  const result = useTargetLoad(
    `${agentName}\u0000${picked ?? ""}`,
    "",
    (signal) => api.beforeStartMetrics(agentName, picked, signal),
    true,
  );
  return (
    <div data-testid="before-start">
      <h3>{BEFORE_START_HEADING}</h3>
      <Body result={result} picked={picked} setPicked={setPicked} />
    </div>
  );
}

function Body({
  result,
  picked,
  setPicked,
}: {
  result: ScreenData<BeforeStartMetricsResponse>;
  picked: string | undefined;
  setPicked: (d: string) => void;
}) {
  if (result.state === "loading") return <Loading />;
  if (result.state === "error")
    return <ErrorText error={result.error} testId="before-start-error" />;
  const { changes, selected, before, after } = result.data;
  if (selected === null || before === null || after === null)
    return <p data-testid="before-start-empty">{BEFORE_START_NONE_TEXT}</p>;
  const sides = [
    ["before", before],
    ["after", after],
  ] as const;
  return (
    <>
      <label>
        {BEFORE_START_SELECT_LABEL}
        <select
          data-testid="before-start-select"
          value={picked ?? selected.date}
          onChange={(e) => setPicked(e.target.value)}
        >
          {changes.map((c) => (
            <option key={c.date} value={c.date}>
              {changeLabel(c)}
            </option>
          ))}
        </select>
      </label>
      <ul data-testid="before-start-counts">
        {sides.map(([key, side]) => (
          <li key={key} data-testid={`before-start-count-${key}`}>
            {BEFORE_START_SIDES[key]}: {side.count} 件
            {isFew(side) ? (
              <span data-testid={`before-start-few-${key}`}>
                {" "}
                {BEFORE_START_FEW_NOTE}
              </span>
            ) : null}
          </li>
        ))}
      </ul>
      <table data-testid="before-start-table">
        <thead>
          <tr>
            <th scope="col" aria-label="項目" />
            {sides.map(([key]) => (
              <th key={key} scope="col">
                {BEFORE_START_SIDES[key]}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {BEFORE_START_RATINGS.map(([k, label]) => (
            <Row
              key={k}
              testId={`before-start-row-${k}`}
              label={label}
              cells={sides.map(
                ([, s]) => `${s[k]} 件（${ratio(s[k], s.answered)}）`,
              )}
            />
          ))}
          <Row
            testId="before-start-row-answered"
            label={BEFORE_START_ANSWERED_LABEL}
            cells={sides.map(([, s]) => `${s.answered} 件`)}
          />
          {BEFORE_START_REASONS.map(([k, label]) => (
            <Row
              key={k}
              testId={`before-start-row-reason-${k}`}
              label={`理由: ${label}`}
              cells={sides.map(([, s]) => `${s.reasons[k]} 件`)}
            />
          ))}
        </tbody>
      </table>
      <ReferenceTable before={before} after={after} />
    </>
  );
}

function ReferenceTable({
  before,
  after,
}: {
  before: BeforeStartSide;
  after: BeforeStartSide;
}) {
  return (
    <>
      <h4>{BEFORE_START_REFERENCE_HEADING}</h4>
      <table data-testid="before-start-reference-table">
        <thead>
          <tr>
            <th scope="col" aria-label="項目" />
            <th scope="col">{BEFORE_START_SIDES.before}</th>
            <th scope="col">{BEFORE_START_SIDES.after}</th>
            <th scope="col">{BEFORE_START_REFERENCE_CHANGE_HEADING}</th>
          </tr>
        </thead>
        {REFERENCE_GROUPS.map((g) => (
          <tbody
            key={g.label}
            data-testid={`before-start-reference-group-${g.label}`}
          >
            <tr>
              <th scope="rowgroup" colSpan={4}>
                {g.label}
              </th>
            </tr>
            {g.rows.map((r) => {
              const b = before.reference[r.key];
              const a = after.reference[r.key];
              const c = referenceChange(b, a);
              return (
                <tr key={r.key} data-testid={`before-start-reference-${r.key}`}>
                  <th scope="row">
                    {r.label}
                    {r.key === "wait_hours" ? (
                      <small data-testid="before-start-reference-wait-note">
                        {" "}
                        {BEFORE_START_REFERENCE_WAIT_NOTE}
                      </small>
                    ) : null}
                  </th>
                  <td>{formatReference(b, r.unit)}</td>
                  <td>{formatReference(a, r.unit)}</td>
                  <td>
                    {c.kind === "none" ? (
                      BEFORE_START_NO_RATIO
                    ) : c.kind === "same" ? (
                      BEFORE_START_NO_CHANGE
                    ) : (
                      <>
                        <span
                          role="img"
                          aria-label={
                            c.kind === "up"
                              ? BEFORE_START_UP_LABEL
                              : BEFORE_START_DOWN_LABEL
                          }
                        >
                          {c.kind === "up" ? "↑" : "↓"}
                        </span>
                        {c.percent}%
                      </>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        ))}
      </table>
      <p data-testid="before-start-reference-note">
        {BEFORE_START_REFERENCE_NOTE}
      </p>
    </>
  );
}

function Row({
  testId,
  label,
  cells,
}: {
  testId: string;
  label: string;
  cells: string[];
}) {
  return (
    <tr data-testid={testId}>
      <th scope="row">{label}</th>
      <td>{cells[0]}</td>
      <td>{cells[1]}</td>
    </tr>
  );
}
