import { useState } from "react";
import { api } from "../../api/client.ts";
import type { BeforeStartMetricsResponse } from "../../api/types.gen.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { type ScreenData, useTargetLoad } from "../../shell/useScreenData.ts";
import { changeLabel, isFew, ratio } from "./beforeStartModel.ts";
import {
  BEFORE_START_ANSWERED_LABEL,
  BEFORE_START_FEW_NOTE,
  BEFORE_START_HEADING,
  BEFORE_START_NONE_TEXT,
  BEFORE_START_RATINGS,
  BEFORE_START_REASONS,
  BEFORE_START_SELECT_LABEL,
  BEFORE_START_SIDES,
} from "./words.ts";

// 「実績」の「着手まで」。変更を 1 つ選び、その前と後に計画ができた課題の件数とアンケートの答えを並べる。
// 読むのは、開いたときと、変更を選び直したときだけ（ストアの変化では読み直さない）。選び直した後に前の応答が遅れて届いても、表示を上書きしない
// （useTargetLoad が、読み直しの合図が変わった時点で前の読み取りの結果を捨てる）。参考の数字を置く場所には、何も出さない。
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
