package cli

import (
	"strings"
	"testing"
)

// 公開 CLI JSON の期待キー。既存の実際の出力検査で使用する。
// Markdown の記述や章立てはテストの入力にしない。
func contractKeys(names string) map[string]bool {
	m := map[string]bool{}
	for _, name := range strings.Fields(names) {
		m[name] = true
	}
	return m
}

func loadJSONContract(_ *testing.T) jsonContract {
	return jsonContract{
		topLevel: map[string][]map[string]bool{
			"answer":             {contractKeys("challenge hold")},
			"approve":            {contractKeys("approval challenge"), contractKeys("approval operation")},
			"bind":               {contractKeys("challenge")},
			"budget":             {contractKeys("approval challenge_id impl_usd plan_version review_usd")},
			"close-issue":        {contractKeys("issue")},
			"classify":           {contractKeys("challenge")},
			"complete-direct":    {contractKeys("challenge direct_completion")},
			"create":             {contractKeys("challenge")},
			"cycle":              {contractKeys("added_tasks config_defaults_used cycle not_started_reason phases rate_limited started")},
			"cycle status":       {contractKeys("last_end_reason last_ended_at last_result last_started_at running state")},
			"cycle stop":         {contractKeys("cycle_id requested")},
			"dep add":            {contractKeys("challenge")},
			"dep rm":             {contractKeys("challenge")},
			"edit":               {contractKeys("challenge")},
			"export":             {contractKeys("export")},
			"followup done":      {contractKeys("followups")},
			"followup drop":      {contractKeys("followups")},
			"followup list":      {contractKeys("followups")},
			"followup promote":   {contractKeys("challenge destination followup new_challenge_reason task_addition_id")},
			"hold":               {contractKeys("challenge")},
			"import":             {contractKeys("import")},
			"improve":            {contractKeys("phase")},
			"ingest":             {contractKeys("sources")},
			"init":               {contractKeys("claude_settings_created created store_path workspace")},
			"learn":              {contractKeys("phase")},
			"list":               {contractKeys("challenges")},
			"log":                {contractKeys("activities")},
			"mark-read":          {contractKeys("challenge_id changed source_binding")},
			"metrics":            {contractKeys("definitions metrics occurrences period target_challenges")},
			"op add":             {contractKeys("operation")},
			"op exec":            {contractKeys("phase")},
			"plan":               {contractKeys("challenge plan")},
			"reject":             {contractKeys("approval challenge"), contractKeys("approval operation")},
			"requirement create": {contractKeys("evidence_path id origin title")},
			"run":                {contractKeys("phase")},
			"runs":               {contractKeys("runs")},
			"show":               {contractKeys("additions approvals budget challenge conflict_fixes direct_completions followups holds operations pairs plans requirement runs slice_split source_binding source_children stages supervisor_actions supervisor_hands_taken tasks")},
			"slot clear":         {contractKeys("slot")},
			"status":             {contractKeys("actionable approved binary_commit cycle_work followups ingestable needs_human parent_agent supervisor_checking waiting_external")},
			"submit":             {contractKeys("challenge")},
			"task mark-done":     {contractKeys("task")},
			"unbind":             {contractKeys("challenge")},
			"verify":             {contractKeys("challenge")},
			"version":            {contractKeys("commit modified schema_version time")},
			"withdraw":           {contractKeys("challenge")},
		},
		entity: map[string]map[string]bool{
			"actionable_challenge":       contractKeys("context created_at description done_criteria headline id priority reporter status status_label title unmet_dependencies updated_at urgency version"),
			"activity":                   contractKeys("action actor after at before channel entity entity_id verification"),
			"approval":                   contractKeys("actor channel decided_at decision id kind merge_in_verified_head operation_id reason rejected_fields relay_quote relay_session superseded_at superseded_by superseded_reason target_version verification"),
			"budget_exhausted":           contractKeys("challenge_id impl_remaining_usd plan_version review_remaining_usd task_id"),
			"challenge":                  contractKeys("context created_at description done_criteria headline id priority reporter status status_label title updated_at urgency version"),
			"cycle_item":                 contractKeys("challenge_id outcome result run_id status"),
			"cycle_not_started":          contractKeys("challenge_id reason"),
			"cycle_phase_ingest":         contractKeys("phase result skipped"),
			"cycle_phase_judgment":       contractKeys("items not_started phase skipped"),
			"cycle_record":               contractKeys("budget_usd end_reason ended_at id result rounds spent_usd started_at trigger"),
			"dependency":                 contractKeys("challenge_id policy_state satisfied status upstream_state"),
			"direct_completion":          contractKeys("artifacts created_at note"),
			"discrepancy":                contractKeys("challenge_id kinds"),
			"export_body":                contractKeys("path schema_version"),
			"followup":                   contractKeys("challenge_id created_at detail id note promoted_challenge_id promoted_task_id reason source status title updated_at"),
			"hold":                       contractKeys("answer answer_option answered_at answered_by answered_channel answered_verification closed_at from_status from_status_label hold_id kind options question raised_at relay_quote relay_session replan run_id scope stop_kind supervisor_findings supervisor_recommendation supervisor_state task_id"),
			"import_body":                contractKeys("path schema_version"),
			"improve_item":               contractKeys("created linked result run_id"),
			"ingestable_child":           contractKeys("external_key number parent_external_key title url"),
			"ingestable_item":            contractKeys("children external_key number parent_challenge_id parent_external_key repo title url"),
			"item":                       contractKeys("challenge_id comments_count error external_key policy_state result unread upstream_state upstream_updated_at"),
			"metrics_approval_count":     contractKeys("by total"),
			"metrics_approval_row":       contractKeys("channel count decision kind verification"),
			"metrics_compare":            contractKeys("after applied_at before challenge_id"),
			"metrics_compare_group":      contractKeys("metrics target_challenges"),
			"metrics_compare_top":        contractKeys("compare"),
			"metrics_cost_per_challenge": contractKeys("mean median unknown_cost_runs"),
			"metrics_definition":         contractKeys("denominator numerator period"),
			"metrics_metrics":            contractKeys("approval_count cost_per_challenge rejection_rate resume_count"),
			"metrics_occurrences":        contractKeys("by_cause by_kind by_layer unclassified unprocessed"),
			"metrics_period":             contractKeys("since until"),
			"metrics_rejection_rate":     contractKeys("by_field denominator numerator value"),
			"metrics_resume_count":       contractKeys("per_challenge total"),
			"operation":                  contractKeys("approved_head challenge_id closed_at closed_reason consecutive_failures created_at executed_at id kind last_execution_detail last_execution_result merge_commit ref state summary superseded_by supersedes version waiting_since"),
			"plan":                       contractKeys("body created_at version"),
			"release_item":               contractKeys("approved_head challenge_id consecutive_failures merge_commit observed_head operation_id result route"),
			"release_not_started":        contractKeys("challenge_id operation_id reason"),
			"release_phase":              contractKeys("items not_started phase skipped tidied"),
			"repo":                       contractKeys("error excluded items repo"),
			"run":                        contractKeys("challenge_id cost_source cost_usd cycle_budget_usd cycle_id ended_at error flywheel_version id judgment kind max_budget_usd rate_limited result session_id started_at task_id"),
			"show_challenge":             contractKeys("chat_sessions context created_at dependencies dependents description done_criteria followup_of headline id improvement integration_ref priority reporter spec_base_path spec_cost_usd spec_draft spec_is_draft spec_path status status_label title updated_at urgency uses_integration version"),
			"show_plan":                  contractKeys("body created_at spec version"),
			"show_run":                   contractKeys("challenge_id cost_source cost_usd cycle_budget_usd cycle_id ended_at error fix_pending_ref flywheel_version id judgment kind max_budget_usd rate_limited result session_id started_at task_id"),
			"slot":                       contractKeys("path repo slot_id state"),
			"source":                     contractKeys("id repos self_assignees_resolved"),
			"source_binding":             contractKeys("comments_count created_at external_key fingerprint policy_state read_comments_count read_upstream_updated_at source_id updated_at upstream_state upstream_updated_at url"),
			"source_children":            contractKeys("external_key parent_external_key title upstream_state url"),
			"unmet_dependency":           contractKeys("challenge_id policy_state status upstream_state"),
			"waiting_external_challenge": contractKeys("challenge_id checks pr_url"),
		},
	}
}
