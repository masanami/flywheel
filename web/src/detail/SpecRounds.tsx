import type { ShowCardResponse } from "../api/types.gen.ts";

export const SPEC_ROUNDS_HEADING = "問いにしなかった点";
const SPEC_ROUND_UNREADABLE = "問いにしなかった点は読めませんでした";
const SPEC_POINT_NOTE = "補足";

// 下書きづくりの実行ごとの、問いにしなかった点と 2 人目の批評をした AI（たたんだ節）。
// 待ちの一覧・件数・通知には足さない。記録が無ければ節を出さない。文字は React が文字のまま出す。
export function SpecRounds({ show }: { show: ShowCardResponse }) {
  const rounds = show.challenge.spec_rounds;
  if (rounds.length === 0) return null;
  return (
    <details
      className="detail-section detail-spec-rounds"
      aria-label={SPEC_ROUNDS_HEADING}
      data-testid="detail-spec-rounds"
    >
      <summary>{SPEC_ROUNDS_HEADING}</summary>
      {rounds.map((r) => (
        <div key={r.attempt} data-testid="spec-round" data-attempt={r.attempt}>
          <h4>{r.attempt} 回目の下書き</h4>
          {r.second_critique ? (
            <p data-testid="spec-second-critique">{r.second_critique.text}</p>
          ) : null}
          {r.unasked_unreadable ? (
            <p data-testid="spec-unasked-unreadable">{SPEC_ROUND_UNREADABLE}</p>
          ) : null}
          {r.unasked.length > 0 ? (
            <ul>
              {r.unasked.map((p, i) => (
                // biome-ignore lint/suspicious/noArrayIndexKey: 固定の一覧
                <li key={i} data-testid="spec-unasked-point" data-kind={p.kind}>
                  <b>{p.kind_label}</b>（{p.section}）{p.point}
                  {p.note.trim() ? (
                    <>
                      {" "}
                      <span data-field="note">
                        {SPEC_POINT_NOTE}: {p.note}
                      </span>
                    </>
                  ) : null}
                </li>
              ))}
            </ul>
          ) : null}
        </div>
      ))}
    </details>
  );
}
