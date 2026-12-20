import type { ApiClient } from "../api/client.ts";

// `?mock=moved`: 古い画面から新しい画面へ移した項目（#1582）のうち、ほかの偽のデータに値が無いものを足す。
// 値を足すだけで、状態や件数は変えない。
export function withMovedItems(api: ApiClient): ApiClient {
  return {
    ...api,
    async status(name) {
      const s = await api.status(name);
      if (name !== "alpha") return s;
      return {
        ...s,
        failed_issue_closures: [
          {
            close_error: "権限がありません",
            close_failures: 1,
            close_state: "pending",
            create_error: "",
            create_failures: 0,
            create_state: "",
            repo: "example/repo",
            target: "C-7",
            title: "閉じられない Issue",
            url: "",
          },
        ],
        waiting_external: {
          challenges: [
            ...s.waiting_external.challenges,
            // 判断待ちの行に出ない課題（出る課題は「AI が対応中」に重ねない）。
            { challenge_id: "C-108" } as never,
          ],
        },
      };
    },
    async approvalSummary(name, id) {
      const { approval } = await api.approvalSummary(name, id);
      return {
        approval: {
          ...approval,
          conflict_fixes: [
            {
              at: "2026-10-12T00:00:00Z",
              // 2 件目は、空白の無い極端に長い名前。幅の試験が字の幅の差で変わらないように、枠に十分収まらない長さにする（#1066）。
              files: [
                "billing/total.go",
                "internal/billing/nightly/aggregation/very_long_directory_name_without_any_spaces/conflict_resolution_target_file_name_that_never_fits.go",
              ],
              from_ref: "main",
              operation_id: null,
              run_id: "R-1",
              target: "default_branch",
              task_id: null,
              to_ref: "feature",
            },
          ],
          // 親が直接行った成果物の参照。2 件目は、空白の無い極端に長い URL（#1066）。
          direct_completion:
            approval.kind === "completion"
              ? {
                  artifacts: [
                    "https://example.com/result",
                    "https://example.com/artifacts/nightly-aggregation/very-long-segment-without-any-break-opportunity/0123456789abcdef0123456789abcdef0123456789abcdef/result.json",
                  ],
                  created_at: "2026-10-12T09:00:00Z",
                  note: null,
                }
              : null,
          mergeability_note: "競合はありません",
          plan: approval.plan && {
            ...approval.plan,
            budget_limit_reason: "調査が要る",
            issue_repo: "example/repo",
            tasks: approval.plan.tasks.map((t) => ({
              ...t,
              flow_reason: "通常の変更",
              planned_flow: "ticket",
            })),
          },
          releases:
            approval.kind === "completion"
              ? [
                  {
                    approved_with_completion: true,
                    excluded_note: null,
                    excluded_reason: null,
                    head_sha: "9a1b2c3d4e5f",
                    id: "O-moved",
                    merge_in: {
                      checks_passed: true,
                      commits: [
                        {
                          role: "base_merge",
                          sha: "9a1b2c3d4e5f",
                          subject: "main を取り込む",
                        },
                      ],
                      conflict_fixes: [],
                      detail: "",
                      head: "9a1b2c3d4e5f",
                      kind: "base_merge",
                      verified_head: "3f9c2ab7d41e",
                    },
                    ref: "refs/pull/412/head",
                    summary: "main へ上げる",
                  },
                ]
              : [],
          spec_draft_answers: [
            {
              answer: "今月分だけ",
              attempt: 1,
              basis: [],
              by: "owner",
              kind: "answer",
              question: "対象はどこまで",
              title: null,
              choice_name: null,
              choice_effect: null,
            },
          ],
        },
      };
    },
  };
}
