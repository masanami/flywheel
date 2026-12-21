import { api } from "../../api/client.ts";
import type { SettingsAmount } from "../../api/types.gen.ts";
import type { LiveState } from "../../live/useLive.ts";
import { ErrorText } from "../../parts/ErrorText.tsx";
import { Loading } from "../../parts/Loading.tsx";
import { Tag } from "../../parts/Tag.tsx";
import { useScreenData } from "../../shell/useScreenData.ts";
import { formatUsd } from "../../usd.ts";
import {
  AutoCycleEditor,
  AutonomyEditor,
  BudgetEditor,
} from "./SettingsEditor.tsx";
import {
  AUTONOMY_HEADING,
  AUTONOMY_LABELS,
  AUTO_CYCLE_HEADING,
  AUTO_CYCLE_LABELS,
  COST_HEADING,
  COST_NOTE,
  CYCLE_BUDGET_LABEL,
  DEFAULT_MARK,
  IMPL_LABEL,
  MAX_RUN_BUDGET_LABEL,
  NO_REPOS_TEXT,
  PROPOSAL_HEADING,
  REPOS_HEADING,
  REPOS_HELP,
  REPO_ROLE_LABELS,
  REVIEW_LABEL,
  SETTINGS_CHANGE_EXAMPLE,
  SETTINGS_CHANGE_GUIDE,
  SETTINGS_LEAD,
  SETTINGS_TITLE,
  SIZE_BUDGET_HEADING,
  SIZE_LABELS,
  proposalLimitText,
} from "./words.ts";

function Default({ on }: { on: boolean }) {
  return on ? (
    <Tag className="settings-default" data-testid="settings-default">
      {DEFAULT_MARK}
    </Tag>
  ) : null;
}

function Amount({ a }: { a: SettingsAmount }) {
  return (
    <>
      {formatUsd(a.usd)} <Default on={a.default} />
    </>
  );
}

// 設定の画面。いま効いている設定を表示し、費用の上限 2 つと自動でサイクルを始めるかだけをここで変えられる
// （ほかの設定は対話の欄で伝える）。
export function SettingsScreen({
  live,
  agentName,
}: {
  live: LiveState;
  agentName: string;
}) {
  const { result, reload } = useScreenData(live, agentName, (signal) =>
    api.settings(agentName, signal),
  );
  return (
    <section
      className="settings-screen"
      aria-labelledby="screen-title"
      data-testid="settings-screen"
    >
      <h2 id="screen-title">{SETTINGS_TITLE}</h2>
      <p className="screen-lead">{SETTINGS_LEAD}</p>
      {result.state === "loading" ? <Loading /> : null}
      {result.state === "error" ? <ErrorText error={result.error} /> : null}
      {result.state === "ready" ? (
        <>
          <section className="settings-sec" aria-labelledby="settings-repos">
            <h3 id="settings-repos">{REPOS_HEADING}</h3>
            <p className="hint">{REPOS_HELP}</p>
            {result.data.repos.length === 0 ? (
              <p>{NO_REPOS_TEXT}</p>
            ) : (
              <div className="table-scroll">
                <table className="settings-kv" data-testid="settings-repos">
                  <tbody>
                    {result.data.repos.map((r) => (
                      <tr key={`${r.role}:${r.name}`} data-role={r.role}>
                        <th scope="row">{r.name}</th>
                        <td>{REPO_ROLE_LABELS[r.role] ?? r.role}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
          <section className="settings-sec" aria-labelledby="settings-cost">
            <BudgetEditor
              agentName={agentName}
              data={result.data}
              reload={reload}
              heading={<h3 id="settings-cost">{COST_HEADING}</h3>}
              view={
                <div className="table-scroll">
                  <table className="settings-kv" data-testid="settings-cost">
                    <tbody>
                      <tr>
                        <th scope="row">{CYCLE_BUDGET_LABEL}</th>
                        <td>
                          <Amount a={result.data.cycle_budget} />
                        </td>
                      </tr>
                      <tr>
                        <th scope="row">{MAX_RUN_BUDGET_LABEL}</th>
                        <td>
                          <Amount a={result.data.max_run_budget} />
                        </td>
                      </tr>
                    </tbody>
                  </table>
                </div>
              }
            />
            <h4>{SIZE_BUDGET_HEADING}</h4>
            <div className="table-scroll">
              <table className="settings-kv" data-testid="settings-sizes">
                <tbody>
                  {result.data.size_budgets.map((b) => (
                    <tr key={b.size}>
                      <th scope="row">{SIZE_LABELS[b.size] ?? b.size}</th>
                      <td>
                        {IMPL_LABEL} <Amount a={b.impl} />
                        {" ・ "}
                        {REVIEW_LABEL} <Amount a={b.review} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <p className="hint">{COST_NOTE}</p>
          </section>
          <section className="settings-sec" aria-labelledby="settings-auto">
            <AutoCycleEditor
              agentName={agentName}
              data={result.data}
              reload={reload}
              heading={<h3 id="settings-auto">{AUTO_CYCLE_HEADING}</h3>}
              view={
                <p data-testid="settings-auto-cycle">
                  {result.data.auto_cycle.enabled
                    ? AUTO_CYCLE_LABELS.on
                    : AUTO_CYCLE_LABELS.off}{" "}
                  <Default on={result.data.auto_cycle.default} />
                </p>
              }
            />
          </section>
          <section className="settings-sec" aria-labelledby="settings-autonomy">
            <AutonomyEditor
              agentName={agentName}
              data={result.data}
              reload={reload}
              heading={<h3 id="settings-autonomy">{AUTONOMY_HEADING}</h3>}
              view={
                <p data-testid="settings-autonomy">
                  {AUTONOMY_LABELS[
                    result.data.autonomy.value as keyof typeof AUTONOMY_LABELS
                  ] ?? result.data.autonomy.value}{" "}
                  <Default on={result.data.autonomy.default} />
                </p>
              }
            />
          </section>
          <section className="settings-sec" aria-labelledby="settings-proposal">
            <h3 id="settings-proposal">{PROPOSAL_HEADING}</h3>
            <p data-testid="settings-proposal-limit">
              {proposalLimitText(result.data.proposal_limit.count)}{" "}
              <Default on={result.data.proposal_limit.default} />
            </p>
          </section>
        </>
      ) : null}
      {/* 変え方の案内は画面の最後に置く（試作 v8 の .st-note）。 */}
      <p className="screen-note" data-testid="settings-guide">
        {SETTINGS_CHANGE_GUIDE}
        <small>{SETTINGS_CHANGE_EXAMPLE}</small>
      </p>
    </section>
  );
}
