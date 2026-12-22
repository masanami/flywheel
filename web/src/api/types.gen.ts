// このファイルは生成物。編集しない。`go generate ./internal/view` で書き出す。
// 正本は internal/view の構造体（json タグ）と、view.ClosedSets（core の閉集合の値と、view の承認の見出し）。

export interface StatusResponse {
  approved: StatusApproved;
  binary_commit: string;
  cycle_work: CycleWork;
  failed_issue_closures?: IssueLifecycle[];
  ingestable: Ingestable | null;
  needs_human: StatusNeedsHuman;
  parent_agent: StatusParentAgent;
  provisional_pending: number;
  supervisor_checking: StatusSupervisorChecking;
  waiting_external: StatusWaitingExternal;
}

export interface StatusApproved {
  operations: Operation[];
}

export interface Operation {
  approvable: boolean;
  approval_blocked_reason: string | null;
  approved_head: string | null;
  challenge_id: string;
  closed_at: string | null;
  closed_reason: string | null;
  consecutive_failures: number;
  created_at: string;
  executed_at: string | null;
  id: string;
  kind: string;
  last_execution_detail: string | null;
  last_execution_result: string | null;
  merge_commit: string | null;
  ref: string | null;
  stalled?: boolean;
  state: string;
  summary: string;
  superseded_by: string | null;
  supersedes: string | null;
  version: number;
  wait_started_at?: string | null;
  waiting_since: string | null;
}

export interface CycleWork {
  stages: CycleWorkStages;
  total: number;
}

export interface CycleWorkStages {
  classify: number;
  cleanup: number;
  improve: number;
  learn: number;
  plan: number;
  release: number;
  run: number;
  settle: number;
  supervise: number;
  verify: number;
}

export interface IssueLifecycle {
  target: string;
  title: string;
  url: string;
  repo: string;
  create_state: string;
  create_failures: number;
  create_error: string;
  close_state: string;
  close_failures: number;
  close_error: string;
}

export interface Ingestable {
  error: string | null;
  items: IngestableItem[];
}

export interface IngestableItem {
  children: IngestableChild[];
  external_key: string;
  number: number;
  parent_challenge_id: string | null;
  parent_external_key: string | null;
  repo: string;
  title: string;
  url: string;
}

export interface IngestableChild {
  external_key: string;
  number: number;
  parent_external_key: string;
  title: string;
  url: string;
}

export interface StatusNeedsHuman {
  budget_exhausted: BudgetExhausted[];
  challenges: Challenge[];
  discrepancies: Discrepancy[];
  halted_cycles: HaltedCycle[];
  holds?: StatusHold[];
  operation_questions?: OperationQuestion[];
  operations: Operation[];
  slots: Slot[];
  stuck: Stuck[];
  triage: Triage[];
}

export interface BudgetExhausted {
  challenge_id: string;
  impl_remaining_usd: number;
  plan_version: number;
  review_remaining_usd: number;
  stalled: boolean;
  task_id: string | null;
  wait_started_at: string | null;
}

export interface Challenge {
  context: string | null;
  created_at: string;
  description: string;
  done_criteria: string;
  headline: string | null;
  id: string;
  impact?: ChallengeImpact | null;
  issue_number?: number | null;
  priority: string | null;
  proposal?: boolean;
  reporter: string;
  source?: string;
  stalled?: boolean;
  status: string;
  status_label: string;
  title: string;
  updated_at: string;
  urgency: string | null;
  version: number;
  wait_started_at?: string | null;
}

export interface ChallengeImpact {
  budget_limit_usd?: number | null;
  main_merge?: boolean;
}

export interface Discrepancy {
  challenge_id: string;
  challenge_ids?: string[];
  cycle_only?: boolean;
  kinds: string[];
  notification_only?: boolean;
  operation_id?: string;
  source_key?: string;
  stalled: boolean;
  task_id?: string;
  wait_started_at: string | null;
}

export interface HaltedCycle {
  cycle_id: string;
  end_reason: string;
  stalled: boolean;
  wait_started_at: string | null;
}

export interface StatusHold {
  challenge_id: string;
  check: string;
  hold_id: string;
  options: HoldOption[];
  task_title: string;
}

export interface HoldOption {
  button?: boolean | null;
  description: string;
  id: string;
  label: string;
}

export interface OperationQuestion {
  answer: OperationQuestionAnswer | null;
  answer_command?: string;
  challenge_id: string;
  challenge_title: string;
  closed_at: string | null;
  closed_reason?: string;
  handed_at: string | null;
  id: number;
  note_undelivered: boolean;
  operation_id: string;
  options: OperationQuestionOption[];
  raised_at: string;
  reason: string;
}

export interface OperationQuestionAnswer {
  answered_at: string;
  answered_by: string;
  channel: string;
  option: string;
  relay_quote: string | null;
  relay_session: string | null;
  text: string;
  verification: string;
}

export interface OperationQuestionOption {
  effect: string;
  id: string;
  label: string;
}

export interface Slot {
  path: string;
  repo: string;
  run_id: string | null;
  slot_id: string;
  stalled: boolean;
  wait_started_at: string | null;
}

export interface Stuck {
  challenge_id: string;
  challenge_ids?: string[];
  challenge_title?: string;
  last_execution_detail?: string | null;
  operation_id?: string;
  pr_url?: string | null;
  reason: string;
  stalled: boolean;
  wait_started_at: string | null;
}

export interface Triage {
  challenge_id: string;
  reason: string;
  run_id: string;
  stalled: boolean;
  wait_started_at: string | null;
}

export interface StatusParentAgent {
  challenges: Challenge[];
}

export interface StatusSupervisorChecking {
  challenges: Challenge[];
  count: number;
}

export interface StatusWaitingExternal {
  challenges: WaitingExternal[];
}

export interface WaitingExternal {
  challenge_id: string;
  pr_url: string;
}

export interface ListResponse {
  challenges: Challenge[];
}

export interface ShowResponse {
  additions: TaskAddition[];
  approvals: Approval[];
  budget: Budget;
  challenge: ShowChallenge;
  conflict_fixes: PassedConflictFix[];
  direct_completions: DirectCompletion[];
  goals: Goal[];
  holds: Hold[];
  issue_lifecycle?: IssueLifecycle | null;
  observation_groups: RunObservationGroup[];
  operation_questions?: OperationQuestion[];
  operations: Operation[];
  pairs: StagePair[];
  plans: PlanDetail[];
  release_head_changes?: ReleaseHeadChange[];
  request_document: RequestDocument | null;
  requirement: Requirement | null;
  runs: ShowRun[];
  slice_split: SliceSplit | null;
  source_binding: SourceBinding | null;
  source_children: SourceChild[];
  stages: Stages;
  supervisor_actions: SupervisorAction[];
  supervisor_hands_taken: Record<string, number>;
  survey: CompletionSurvey | null;
  tasks: Task[];
}

export interface TaskAddition {
  created_at: string;
  decided_at: string | null;
  id: string;
  limit_usd: number | null;
  origin: string;
  origin_task_id: string | null;
  state: string;
  task_ids: string[];
  task_titles: string[];
  total_after_usd: number | null;
}

export interface Approval {
  actor: string;
  channel: string;
  decided_at: string;
  decision: string;
  id: string;
  kind: string;
  merge_in_verified_head: string | null;
  operation_id: string | null;
  reason: string | null;
  rejected_fields: string[] | null;
  relay_quote: string | null;
  relay_session: string | null;
  superseded_at: string | null;
  superseded_by: string | null;
  superseded_reason: string | null;
  target_version: number;
  verification: string;
}

export interface Budget {
  estimate_usd: number | null;
  limit_reason: string | null;
  limit_usd: number | null;
}

export interface ShowChallenge {
  chat_sessions: ChallengeChatSession[];
  context: string | null;
  created_at: string;
  dependencies: Dependency[];
  dependents: string[];
  description: string;
  done_criteria: string;
  followup_of: string | null;
  headline: string | null;
  id: string;
  improvement: ImprovementKey | null;
  integration_ref: string | null;
  priority: string | null;
  reporter: string;
  source_issue_scope: string | null;
  spec_base_path: string | null;
  spec_cost_usd: number;
  spec_draft: SpecDraft | null;
  spec_is_draft: boolean;
  spec_path: string | null;
  spec_rounds: SpecDraftRound[];
  status: string;
  status_label: string;
  title: string;
  updated_at: string;
  urgency: string | null;
  uses_integration: boolean | null;
  version: number;
}

export interface ChallengeChatSession {
  cost_usd: number;
  first_message: string;
  id: string;
  started_at: string;
}

export interface Dependency {
  challenge_id: string;
  policy_state: string | null;
  satisfied: boolean;
  status: string;
  upstream_state: string | null;
}

export interface ImprovementKey {
  layer: string;
  target: string;
}

export interface SpecDraft {
  answers: SpecDraftAnswer[];
  attempts: number;
  base_path: string | null;
  hold_id: string | null;
  hold_reason: string | null;
  max_attempts: number;
  path: string;
  questions: SpecDraftQuestion[];
  reason: string;
  repo: string;
  state: string;
}

export interface SpecDraftAnswer {
  answer: string;
  attempt: number;
  basis: SpecDraftBasis[];
  by: string;
  choice_effect: string | null;
  choice_name: string | null;
  kind: string;
  question: string;
  title: string | null;
}

export interface SpecDraftBasis {
  locator: string;
  path: string;
}

export interface SpecDraftQuestion {
  owner_text: SpecOwnerText | null;
  options: SpecDraftOption[];
  owner_text_unused_reason: string | null;
  question: string;
  reason: string;
  recommended: number;
  title: string | null;
}

export interface SpecOwnerText {
  now: string;
  options: SpecOwnerTextOption[];
  recommended_reason: string;
  why: string;
}

export interface SpecOwnerTextOption {
  decision_change: string | null;
  effect: string;
  name: string;
}

export interface SpecDraftOption {
  label: string;
}

export interface SpecDraftRound {
  attempt: number;
  second_critique: SpecSecondCritique | null;
  unasked: SpecUnaskedPoint[];
  unasked_unreadable: boolean;
}

export interface SpecSecondCritique {
  reasons: string[];
  replaced: number;
  rounds: number;
  text: string;
}

export interface SpecUnaskedPoint {
  kind: string;
  kind_label: string;
  note: string;
  point: string;
  section: string;
}

export interface PassedConflictFix {
  at: string;
  files: string[];
  from_ref: string;
  operation_id: string | null;
  run_id: string;
  target: string;
  task_id: string | null;
  to_ref: string;
}

export interface DirectCompletion {
  artifacts: string[];
  created_at: string;
  note: string | null;
}

export interface Goal {
  created_at: string;
  due_date: string | null;
  id: string;
  statement: string;
  status: string;
  updated_at: string;
  withdraw_reason: string | null;
  withdrawn_at: string | null;
}

export interface Hold {
  answer: string | null;
  answer_option: string | null;
  answered_at: string | null;
  answered_by: string | null;
  answered_channel: string | null;
  answered_verification: string | null;
  check?: string | null;
  closed_at: string | null;
  explanation?: HoldExplanation | null;
  from_status: string;
  from_status_label: string;
  hold_id: string;
  kind: string;
  note_undelivered: boolean;
  options: HoldOption[];
  question: string;
  raised_at: string;
  relay_quote: string | null;
  relay_session: string | null;
  replan: boolean;
  run_id: string | null;
  scope: string;
  stop_kind: string | null;
  supervisor_findings: string | null;
  supervisor_recommendation: string | null;
  supervisor_state: string | null;
  task_id: string | null;
}

export interface HoldExplanation {
  assessment: string;
  happened: string;
  options: HoldExplanationOption[];
  prepared_reason: string;
  recommendation: HoldExplanationRecommendation | null;
  source: string;
  title: string;
  version: number;
}

export interface HoldExplanationOption {
  effect: string;
  id: string;
  label: string;
}

export interface HoldExplanationRecommendation {
  option_id: string;
  reason: string;
}

export interface RunObservationGroup {
  contract_run_id: number | null;
  count: number;
  first_at: string;
  first_run_id: string;
  last_at: string;
  last_observation_run_id: string;
  last_run_id: string;
  task_id: string | null;
}

export interface StagePair {
  actual: StageActual | null;
  expected: StageExpected | null;
}

export interface StageActual {
  after: string;
  scene: string;
}

export interface StageExpected {
  after: string;
  before: string;
  kind: string;
  scene: string;
}

export interface PlanDetail {
  body: string;
  brief: ApprovalPlanBrief | null;
  created_at: string;
  spec: unknown;
  tasks: PlanDetailTask[];
  topics: PlanTopic[];
  version: number;
}

export interface ApprovalPlanBrief {
  what: string;
  why: string;
}

export interface PlanDetailTask {
  budget_impl_usd: number | null;
  budget_review_usd: number | null;
  depends_on: string[];
  flow_reason: string | null;
  id: string;
  key: string;
  planned_flow: string | null;
  status: string | null;
  title: string;
}

export interface PlanTopic {
  decision: string;
  questions: PlanQuestion[];
  title: string;
}

export interface PlanQuestion {
  answer: PlanAnswer | null;
  number: number;
  options: StageOption[];
  question: string;
  recommended: number;
}

export interface PlanAnswer {
  choice: number | null;
  label: string | null;
  recommended: boolean;
  text: string | null;
}

export interface StageOption {
  example: string | null;
  label: string;
}

export interface ReleaseHeadChange {
  head_change: HeadChange;
  operation_id: string;
}

export interface HeadChange {
  checks_passed: boolean;
  commits: HeadChangeCommit[];
  conflict_fixes: ConflictFix[];
  detail: string;
  head: string;
  kind: string;
  verified_head: string;
}

export interface HeadChangeCommit {
  role: string;
  sha: string;
  subject: string;
}

export interface ConflictFix {
  files: ConflictFixFile[];
  merge_commit: string;
}

export interface ConflictFixFile {
  filename: string;
  patch: string | null;
  patch_unavailable: boolean;
}

export interface RequestDocument {
  body: string;
  created_at: string | null;
  external_key: string | null;
  kind: string;
  prototype: RequestDocumentPrototype | null;
  requirement_id: string | null;
  sha256: string;
  url: string | null;
}

export interface RequestDocumentPrototype {
  files: string[];
  name: string;
}

export interface Requirement {
  challenges: RequirementChallenge[];
  chat_session: string | null;
  created_at: string;
  evidence_path: string;
  external_key: string | null;
  has_request_document: boolean;
  id: string;
  issue_lifecycle?: IssueLifecycle | null;
  origin: string;
  origin_challenge_id: string | null;
  resolved_at: string | null;
  title: string;
  url: string | null;
}

export interface RequirementChallenge {
  id: string;
  status: string;
  title: string;
}

export interface ShowRun {
  challenge_id: string | null;
  contract_run_id?: number | null;
  cost_source: string | null;
  cost_usd: number | null;
  cycle_budget_usd: number | null;
  cycle_id: string | null;
  ended_at: string | null;
  engine?: string;
  error: string | null;
  fix_pending_ref: string | null;
  flywheel_version: string | null;
  id: string;
  judgment: string | null;
  kind: string;
  max_budget_usd: number;
  provider_usage?: string;
  rate_limited: boolean;
  result: string | null;
  session_id: string | null;
  started_at: string;
  task_id: string | null;
}

export interface SliceSplit {
  evidence_path: string | null;
  hold_id: string | null;
  reason: string | null;
  slices: Slice[];
  state: string;
}

export interface Slice {
  challenge_id?: string;
  context: string;
  depends_on: number[];
  headline: string;
  repo: string;
  scope: string;
  summary: string;
  title: string;
}

export interface SourceBinding {
  comments_count: number;
  created_at: string;
  external_key: string;
  fingerprint: string;
  policy_state: string;
  read_comments_count: number;
  read_upstream_updated_at: string | null;
  source_id: string;
  updated_at: string;
  upstream_state: string;
  upstream_updated_at: string | null;
  url: string;
}

export interface SourceChild {
  external_key: string;
  parent_external_key: string;
  title: string;
  upstream_state: string;
  url: string;
}

export interface Stages {
  actual: StageActual[] | null;
  expected: StageExpected[] | null;
  figure: string | null;
  issues: StageIssue[] | null;
  issues_answer: string | null;
  non_goals: string[] | null;
}

export interface StageIssue {
  options: StageOption[];
  question: string;
  recommended: number;
}

export interface SupervisorAction {
  basis: SupervisorBasis[];
  challenge_id: string;
  conditions: SupervisorCondition[];
  created_at: string;
  cycle_id: string;
  findings: string;
  hand: string | null;
  hold_id: string | null;
  id: number;
  note: string;
  plan_version: number | null;
  questions: SupervisorQuestion[];
  recommendation: string;
  reject_reason: string | null;
  result: string;
  run_id: string | null;
  stop_kind: string;
  task_id: string | null;
}

export interface SupervisorBasis {
  locator: string;
  path: string;
}

export interface SupervisorCondition {
  number: number;
  text: string;
}

export interface SupervisorQuestion {
  answer: string;
  basis: SupervisorBasis[];
  question: string;
}

export interface CompletionSurvey {
  answer: string;
  answered_at: string;
  reason: string | null;
  updated_at: string;
}

export interface Task {
  activity: TaskActivity | null;
  added: TaskAdded | null;
  artifacts: TaskArtifact[];
  body: string;
  budget_impl_usd: number;
  budget_review_usd: number;
  covers: string[];
  delegate: TaskDelegate | null;
  depends_on: string[];
  done_criteria: string;
  facts: Record<string, string>;
  flow_reason: string | null;
  id: string;
  land_wait: TaskLandWait | null;
  landing: string | null;
  lands_spec: boolean;
  non_goals: string[];
  operation: string;
  plan_version: number;
  planned_flow: string | null;
  repo: string;
  source_key: string | null;
  spent_usd: number;
  status: string;
  taken_over: boolean;
  title: string;
  verification: TaskVerification | null;
}

export interface TaskActivity {
  confirmed_at: string | null;
  cycle_running: boolean;
  kind: string;
}

export interface TaskAdded {
  added_at: string;
  origin: string;
  origin_task_id: string | null;
}

export interface TaskArtifact {
  kind: string;
  ref: string;
  role: string | null;
  state: string;
}

export interface TaskDelegate {
  definition: TaskDelegateDefinition | null;
  flow: string | null;
  graph: TaskDelegateGraph | null;
  requested_kind: string | null;
  run_id: string;
  state: string;
  steps: TaskDelegateStep[];
  summary: string;
}

export interface TaskDelegateDefinition {
  sha256: string;
  sha256_prefix: string;
  source: string;
}

export interface TaskDelegateGraph {
  steps: TaskDelegateGraphStep[];
  transitions: TaskDelegateGraphTransition[];
}

export interface TaskDelegateGraphStep {
  id: string;
  kind: string;
}

export interface TaskDelegateGraphTransition {
  from: string;
  outcome: string;
  to: string;
}

export interface TaskDelegateStep {
  ai: boolean;
  attempt: number;
  cost_estimated?: boolean;
  cost_unknown: boolean;
  cost_usd: number | null;
  effort: string | null;
  ended_at: string | null;
  engine?: string;
  findings_count: number | null;
  kind: string;
  model: string | null;
  models_used: string[];
  outcome: string | null;
  provider_usage?: string;
  started_at: string;
  state: string;
  step: string;
}

export interface TaskLandWait {
  hold_id: string | null;
  reason: string;
  ref: string | null;
}

export interface TaskVerification {
  at: string;
  reason: string;
  verdict: string;
}

export interface RunsResponse {
  runs: Run[];
}

export interface Run {
  challenge_id: string | null;
  contract_run_id?: number | null;
  cost_source: string | null;
  cost_usd: number | null;
  cycle_budget_usd: number | null;
  cycle_id: string | null;
  ended_at: string | null;
  engine?: string;
  error: string | null;
  flywheel_version: string | null;
  id: string;
  judgment: string | null;
  kind: string;
  max_budget_usd: number;
  observation_count?: number | null;
  observation_last_started_at?: string | null;
  observation_unchanged?: boolean;
  provider_usage?: string;
  rate_limited: boolean;
  result: string | null;
  session_id: string | null;
  started_at: string;
  task_id: string | null;
}

export interface WorkspaceList {
  workspaces: Workspace[];
}

export interface Workspace {
  error: string | null;
  name: string;
  path: string;
  state: string;
}

export interface WorkspaceChanged {
  type: string;
  workspace: string;
}

export interface ListCardResponse {
  challenges: ChallengeCard[];
}

export interface ChallengeCard {
  card: Card;
  context: string | null;
  created_at: string;
  description: string;
  done_criteria: string;
  goals: Goal[];
  headline: string | null;
  id: string;
  issue_number: number | null;
  priority: string | null;
  reporter: string;
  status: string;
  status_label: string;
  title: string;
  updated_at: string;
  urgency: string | null;
  version: number;
}

export interface Card {
  activity: TaskActivity | null;
  context: string | null;
  headline: string | null;
  modifiers: string[];
  next_human_actions: string[];
  progress: Progress | null;
  slot_ids: string[];
  state: string;
}

export interface Progress {
  ai_blocked: boolean;
  ai_handling: boolean;
  category: string | null;
  planning: boolean;
  queued_reason: string | null;
  resume_at: string | null;
  step: ProgressStep | null;
  stop_reason: string | null;
  tasks_done: number | null;
  tasks_total: number | null;
}

export interface ProgressStep {
  attempt: number;
  id: string;
  other_running_tasks: number;
}

export interface ShowCardResponse {
  additions: TaskAddition[];
  approvals: Approval[];
  budget: Budget;
  card: Card;
  challenge: ShowChallenge;
  conflict_fixes: PassedConflictFix[];
  direct_completions: DirectCompletion[];
  goals: Goal[];
  holds: Hold[];
  issue_lifecycle?: IssueLifecycle | null;
  observation_groups: RunObservationGroup[];
  operation_questions?: OperationQuestion[];
  operations: Operation[];
  pairs: StagePair[];
  plans: PlanDetail[];
  request_document: RequestDocument | null;
  requirement: Requirement | null;
  runs: ShowRun[];
  slice_split: SliceSplit | null;
  source_binding: SourceBinding | null;
  source_children: SourceChild[];
  stages: Stages;
  supervisor_actions: SupervisorAction[];
  supervisor_hands_taken: Record<string, number>;
  survey: CompletionSurvey | null;
  tasks: Task[];
  tree: TreeChallenge;
  waiting: Waiting;
}

export interface TreeChallenge {
  activity: TaskActivity | null;
  budget_usd: number | null;
  children: TreeRelative[];
  cost_usd: number;
  dependencies: TreeDependency[];
  done_at: string | null;
  id: string;
  issue_number: number | null;
  next_human_actions: string[];
  parent: TreeRelative | null;
  progress: string | null;
  status: string;
  status_label: string;
  tasks: TreeTask[];
  tasks_done: number;
  tasks_total: number;
  title: string;
  updated_at: string;
  uses_integration: boolean | null;
}

export interface TreeRelative {
  challenge_id: string;
  status: string;
  status_label: string;
  title: string;
}

export interface TreeDependency {
  challenge_id: string;
  satisfied: boolean;
  status: string;
  status_label: string;
  title: string;
}

export interface TreeTask {
  activity: TaskActivity | null;
  cost_usd: number;
  depends_on: string[];
  id: string | null;
  key: string;
  phase: string;
  progress: string | null;
  status: string | null;
  title: string;
}

export interface Waiting {
  prerequisites: WaitingChallenge[];
}

export interface WaitingChallenge {
  challenge_id: string;
  status: string;
  title: string;
}

export interface NeedsHumanResponse {
  unreadable_workspaces: string[];
  workspaces: WorkspaceNeedsHuman[];
}

export interface WorkspaceNeedsHuman {
  name: string;
  needs_human: StatusNeedsHuman;
}

export interface QuestionsResponse {
  questions: Question[];
  unreadable_workspaces: string[];
}

export interface Question {
  awaiting_human: boolean;
  challenge_id: string;
  check: string;
  explanation?: HoldExplanation | null;
  from_status: string;
  hold_id: string;
  options: HoldOption[];
  question: string;
  question_title: string | null;
  raised_at: string;
  run_id: string | null;
  scope: string;
  spec_draft_questions: number | null;
  spec_questions: SpecDraftQuestion[] | null;
  supervisor_findings: string | null;
  supervisor_recommendation: string | null;
  task_id: string | null;
  title: string;
  workspace: string;
}

export interface RunReportResponse {
  report: RunReport;
}

export interface RunReport {
  assumptions: string[];
  run_id: string;
  unverified: string[];
}

export interface ApprovalSummaryResponse {
  approval: ApprovalSummary;
}

export interface ApprovalSummary {
  challenge_id: string;
  completion_brief: CompletionBrief | null;
  conditions_after_release: string[];
  conditions_after_release_heading: string;
  conflict_fixes: PassedConflictFix[];
  direct_completion: DirectCompletion | null;
  done_criteria: string | null;
  kind: string;
  mergeability_note: string;
  other_pending_operations: ApprovalOtherOperation[];
  pairs: StagePair[];
  plan: ApprovalPlan | null;
  provisional_ids: string[];
  releases: ApprovalRelease[];
  spec_draft_answers: SpecDraftAnswer[];
  spec_path: string | null;
  stages: Stages;
  tasks: ApprovalCompletionTask[];
  title: string;
  uses_integration: boolean | null;
  version: number;
}

export interface CompletionBrief {
  changes: string;
  recommendation: string;
  recommendation_reason: string;
  remaining: string | null;
  verification: string;
}

export interface ApprovalOtherOperation {
  id: string;
  kind: string;
  summary: string;
}

export interface ApprovalPlan {
  body: string;
  brief: ApprovalPlanBrief | null;
  budget_limit_reason: string | null;
  budget_limit_usd: number | null;
  budget_usd: number | null;
  has_source_binding: boolean;
  issue_repo?: string | null;
  request_differences: ApprovalRequestDifference[] | null;
  request_summary: string | null;
  source_issue_scope: string | null;
  summary: string | null;
  tasks: ApprovalPlanTask[];
  topics: PlanTopic[];
  uses_integration: boolean | null;
  version: number;
}

export interface ApprovalRequestDifference {
  kind: string;
  text: string;
}

export interface ApprovalPlanTask {
  budget_impl_usd: number | null;
  budget_review_usd: number | null;
  depends_on: string[];
  flow_reason: string | null;
  key: string;
  phase: string;
  planned_flow: string | null;
  source: string | null;
  title: string;
}

export interface ApprovalRelease {
  approved_with_completion: boolean;
  excluded_note: string | null;
  excluded_reason: string | null;
  head_sha: string | null;
  id: string;
  merge_in: HeadChange | null;
  ref: string | null;
  summary: string;
}

export interface ApprovalCompletionTask {
  budget_usd: number;
  id: string;
  phase: string;
  spent_usd: number;
  title: string;
}

export interface ChallengeSpecResponse {
  body: string | null;
  is_draft: boolean;
  path: string;
  unreadable_reason: string | null;
}

export interface CycleStatus {
  last_end_reason: string | null;
  last_ended_at: string | null;
  last_result: string | null;
  last_started_at: string | null;
  running: CycleRunning | null;
  scope?: CycleScope | null;
  shared_budget: CycleSharedBudget;
  sides: CycleSideState[];
  state: string;
}

export interface CycleRunning {
  active_runs: number;
  budget_usd: number | null;
  max_parallel_runs: number | null;
  rounds: number;
  settings_error?: string;
  spent_usd: number;
  started_at: string;
  stop_requested: boolean;
  trigger: string;
  watching: CycleWatching[];
}

export interface CycleWatching {
  challenge_id: string;
  run_started_at: string;
  spent_usd: number;
  state: string;
  task_id: string | null;
  title: string;
}

export interface CycleScope {
  descendants: string[];
  missing: string[];
  selected: string[];
  waiting: CycleScopeWait[];
}

export interface CycleScopeWait {
  challenge_id: string;
  dependency_id: string;
}

export interface CycleSharedBudget {
  halted_by: string | null;
  limit_usd: number | null;
  reserved_usd: number;
  spent_usd: number;
}

export interface CycleSideState {
  last_end_reason: string | null;
  last_ended_at: string | null;
  last_result: string | null;
  last_spent_usd: number;
  last_started_at: string | null;
  running: CycleRunning | null;
  side: string;
  state: string;
}

export interface CycleScopeRequest {
  clear: boolean;
  selected: string[];
}

export interface CycleStarted {
  cycle: CycleStart;
  sides: CycleSideStart[];
}

export interface CycleStart {
  reason: string;
  release_only?: ReleaseOnlyStart | null;
  side?: string;
  started: boolean;
}

export interface ReleaseOnlyStart {
  challenge_id: string;
  error?: string;
  started: boolean;
}

export interface CycleSideStart {
  cycle: CycleStart;
  side: string;
}

export interface TreeResponse {
  challenges: TreeChallenge[];
  recent_done: TreeChallenge[];
}

export interface FlowMetricsResponse {
  definitions: Record<string, MetricsDefinition>;
  filters: FlowMetricsFilters;
  period: MetricsPeriod;
  versions: FlowVersion[];
}

export interface MetricsDefinition {
  denominator: string;
  numerator: string;
  period: string;
}

export interface FlowMetricsFilters {
  flows: string[];
  repos: string[];
}

export interface MetricsPeriod {
  since: string | null;
  until: string | null;
}

export interface FlowVersion {
  content_sha256: string | null;
  first_seen_at: string;
  flow: string;
  hash_kind: string;
  metrics: FlowVersionMetrics;
  mixed_version_task_count: number;
  source: string[];
  steps: FlowStep[];
  task_count: number;
}

export interface FlowVersionMetrics {
  completion_rejections: FlowCount;
  cost: FlowCost;
  duration_by_step: FlowDurationByStep;
  duration_total: FlowDuration;
  human_stops: FlowCount;
  human_wait: FlowHumanWait;
  outcomes: FlowOutcomes;
  redelegations: FlowCount;
  residual_findings: FlowResidualFindings;
  rework_count: FlowCount;
}

export interface FlowCount {
  mean: number | null;
  total: number;
}

export interface FlowCost {
  mean: number | null;
  median: number | null;
  total: number;
  unknown_cost_runs: number;
}

export interface FlowDurationByStep {
  by_step: Record<string, number>;
  wait: number;
  work: number;
}

export interface FlowDuration {
  mean: number | null;
  median: number | null;
  total: number;
}

export interface FlowHumanWait {
  mean: number | null;
  median: number | null;
  open_holds: number;
  total: number;
}

export interface FlowOutcomes {
  cancelled: number;
  failed: number;
  succeeded: number;
}

export interface FlowResidualFindings {
  mean: number | null;
  total: number;
  uncounted: number;
}

export interface FlowStep {
  cost_total: number;
  duration_median: number | null;
  duration_total: number;
  effort: string[];
  models_used: string[];
  name: string;
  outcomes: Record<string, number>;
  runs: number;
}

export interface BeforeStartMetricsResponse {
  after: BeforeStartSide | null;
  before: BeforeStartSide | null;
  changes: BeforeStartChange[];
  selected: BeforeStartChange | null;
}

export interface BeforeStartSide {
  answered: number;
  count: number;
  fair: number;
  good: number;
  poor: number;
  reasons: BeforeStartReasons;
  reference: BeforeStartReference;
}

export interface BeforeStartReasons {
  hard_to_use: number;
  not_enough: number;
  too_much: number;
  wrong_direction: number;
}

export interface BeforeStartReference {
  chat_cost_usd: number | null;
  criteria_count: number | null;
  criteria_per_request_item: number | null;
  decision_changes: number | null;
  draft_and_plan_cost_usd: number | null;
  draft_attempts: number | null;
  draft_questions: number | null;
  plan_rejections: number | null;
  replans: number | null;
  request_differences: number | null;
  wait_hours: number | null;
}

export interface BeforeStartChange {
  date: string;
  items: BeforeStartChangeItem[];
}

export interface BeforeStartChangeItem {
  kind: string;
  path: string | null;
  target: string;
}

export interface SettingsResponse {
  autonomy: SettingsAutonomy;
  auto_cycle: SettingsAutoCycle;
  cycle_budget: SettingsAmount;
  max_run_budget: SettingsAmount;
  proposal_limit: SettingsProposalLimit;
  repos: SettingsRepo[];
  size_budgets: SettingsSizeBudget[];
  version: string;
}

export interface SettingsAutonomy {
  default: boolean;
  value: string;
}

export interface SettingsAutoCycle {
  default: boolean;
  enabled: boolean;
}

export interface SettingsAmount {
  default: boolean;
  usd: number;
}

export interface SettingsProposalLimit {
  count: number;
  default: boolean;
}

export interface SettingsRepo {
  name: string;
  role: string;
}

export interface SettingsSizeBudget {
  impl: SettingsAmount;
  review: SettingsAmount;
  size: string;
}

export interface SettingsUpdateRequest {
  autonomy?: string | null;
  auto_cycle?: boolean | null;
  cycle_budget_usd?: number | null;
  expected_version: string;
  max_run_budget_usd?: number | null;
}

export interface SettingsUpdateResponse {
  changed: string[];
  commit: SettingsCommit;
  version: string;
}

export interface SettingsCommit {
  commit: string | null;
  detail: string | null;
  outcome: string;
}

export interface PrioritiesResponse {
  body: string;
  heading: string;
  state: string;
}

export interface ChatResponse {
  additions: ChatAddition[];
  cost_unknown?: boolean;
  cost_usd: number;
  engine?: string;
  messages: ChatMessage[];
  rate_limits: ChatRateLimit[];
  session_id: string | null;
  settings?: ChatSettings | null;
  started_at: string | null;
  state: string;
  usage?: ChatUsage | null;
}

export interface ChatAddition {
  body: string;
  created_at: string;
  id: number;
  state: string;
  viewing: ChatViewing | null;
}

export interface ChatViewing {
  challenge_id: string | null;
  task_id: string | null;
  title: string | null;
}

export interface ChatMessage {
  activity: ChatActivity[];
  body: string;
  cost_usd: number;
  created_at: string;
  delivery: string;
  id: number;
  kind: string;
  prompts: ChatPrompt[];
  role: string;
  state: string;
  viewing: ChatViewing | null;
}

export interface ChatActivity {
  id: string;
  state: string;
  target: string;
  tool: string;
}

export interface ChatPrompt {
  answer: ChatPromptAnswer | null;
  answered_at: string | null;
  created_at: string;
  id: number;
  kind: string;
  position: ChatPromptPosition | null;
  questions: ChatQuestion[];
  state: string;
  target: string | null;
  tool: string;
}

export interface ChatPromptAnswer {
  answers: Record<string, string> | null;
  decision: string | null;
  message: string | null;
}

export interface ChatPromptPosition {
  activity_count: number;
  body_chars: number;
}

export interface ChatQuestion {
  multi_select: boolean;
  options: ChatQuestionOption[];
  question: string;
}

export interface ChatQuestionOption {
  description: string;
  label: string;
}

export interface ChatRateLimit {
  kind: string;
  measured_at: string;
  resets_at: string | null;
  used_percent: number;
}

export interface ChatSettings {
  effort: string;
  model: string;
}

export interface ChatUsage {
  context_measured_at: string | null;
  context_window: number | null;
  effort: string | null;
  effort_measured_at: string | null;
  input_tokens: number | null;
  model: string | null;
  model_measured_at: string | null;
}

export interface ChatRuntimeInfo {
  engine?: string;
  measured_at: string;
  models: ChatModel[];
  rate_limits: ChatRateLimit[];
}

export interface ChatModel {
  efforts: string[];
  name: string;
  value: string;
}

export interface ChatPostRequest {
  settings?: ChatSettings | null;
  text: string;
  viewing?: ChatPostViewing | null;
}

export interface ChatPostViewing {
  challenge_id?: string;
  task_id?: string;
}

export interface ChatWaitingRequest {
  returned?: boolean;
  waiting: ChatWaitingItem[] | null;
}

export interface ChatWaitingItem {
  challenge_id: string | null;
  challenge_title: string | null;
  key: string;
  kind_label: string;
}

export interface ChatPostResponse {
  addition_id?: number | null;
  id: number;
}

export interface ChatCompactRequest {
  instructions: string;
}

export interface ChatCompactResponse {
  id: number;
}

export interface ChatPromptAnswerRequest {
  answers?: Record<string, string>;
  decision?: string;
  message?: string;
}

export interface ChatSessionsResponse {
  sessions: ChatSessionSummary[];
}

export interface ChatSessionSummary {
  challenges: ChatSessionChallenge[];
  closed_at: string | null;
  cost_unknown?: boolean;
  cost_usd: number;
  engine?: string;
  first_message: string;
  id: string;
  last_message_at: string | null;
  name: string;
  open: boolean;
  started_at: string;
  transcript_available: boolean;
}

export interface ChatSessionChallenge {
  challenge_id: string;
  status: string;
  title: string;
}

export interface ChatTranscriptResponse {
  entries: ChatTranscriptEntry[];
}

export interface ChatTranscriptEntry {
  at: string | null;
  kind: string;
  text: string;
  tool: string | null;
  truncated: boolean;
}

export interface InitResponse {
  claude_settings_created: boolean;
  created: boolean;
  store_path: string;
  workspace: string;
}

export interface SupervisePhase {
  hands: SuperviseHands;
  not_started: PhaseNotStarted[];
  phase: string;
  processed: number;
  skipped: boolean;
}

export interface SuperviseHands {
  answer: number;
  approve_plan: number;
  defer: number;
  escalate: number;
  proceed: number;
  replan: number;
  retry: number;
  reverify: number;
  send_back: number;
  split_followup: number;
}

export interface PhaseNotStarted {
  challenge_id?: string;
  detail?: string;
  reason: string;
}

export interface HoldAnswerRequest {
  check: string;
  items?: HoldAnswerRequestItem[];
  option: string;
}

export interface HoldAnswerRequestItem {
  choice: number | null;
  question: number;
}

export interface HoldAnswerResponse {
  cycle: CycleStart;
  hold: Hold;
  notice: OperationNotice;
}

export interface OperationNotice {
  done: string;
  next: string;
  needs_start: string;
  warnings: string[];
}

export interface OperationAnswerUIRequest {
  option: string;
  question_id: number;
  text?: string;
}

export interface OperationAnswerUIResponse {
  question: OperationQuestion;
  release: ReleaseOnlyStart;
}

export interface IngestRequest {
  items: string[];
}

export interface RejectRequest {
  reason: string;
  version: number;
}

export interface RejectResponse {
  approval: Approval;
  challenge: Challenge;
  cycle: CycleStart;
  notice: OperationNotice;
  running_releases: string[];
  withdrawn_releases: string[];
}

export interface PassRequest {
  reason?: string;
  version: number;
}

export interface PassResponse {
  approval: Approval;
  challenge: Challenge;
  notice: OperationNotice;
}

export interface SurveyRequest {
  answer: string;
  reason: string | null;
}

export interface SurveyResponse {
  survey: CompletionSurvey;
}

export interface IngestAcceptedResponse {
  cycle: CycleStart;
  ingested: IngestedItem[];
  list_failed_repos: string[];
  unresolved_sources: string[];
}

export interface IngestedItem {
  challenge_id: string;
  children: number;
  external_key: string;
}

export interface CycleStopRequest {
  side?: string | null;
}

export interface CycleStopResponse {
  cycle_id: string | null;
  requested: boolean;
  running: boolean;
}

export interface GoalAddRequest {
  due_date: string;
  statement: string;
}

export interface GoalResponse {
  goal: Goal;
}

export interface GoalEditRequest {
  due_date: string;
  expected_updated_at: string;
  statement: string;
}

export interface GoalWithdrawRequest {
  expected_updated_at: string;
  reason: string;
}

export interface NoticesResponse {
  notices: Notice[];
}

export interface Notice {
  added_count: number | null;
  at: string;
  challenge_id: string | null;
  challenge_title: string | null;
  cycle_id: string | null;
  end_reason: string | null;
  kind: string;
  origin: string | null;
  task_id: string | null;
  task_title: string | null;
}

export interface ProvisionalDecisionResponse {
  provisional_decision: ProvisionalDecisionWithStatus;
}

export interface ProvisionalDecisionWithStatus {
  alternatives: string[];
  basis: SupervisorBasis[];
  by_recommendation: boolean;
  challenge_id: string;
  challenge_status: string;
  challenge_title: string;
  confirmed_at: string | null;
  confirmed_method: string | null;
  confirmed_quote: string | null;
  confirmed_route: string | null;
  confirmed_session: string | null;
  correction_challenge_id: string | null;
  correction_effect: string | null;
  correction_text: string | null;
  decision: string;
  id: string;
  kind: string;
  question_index: number | null;
  questions: string[];
  reason: string;
  recorded_at: string;
  review_class: string;
  status: string;
  summary: string;
  supervisor_action_id: number;
  task_id: string | null;
}

export interface ProvisionalDecisionsResponse {
  provisional_decisions: ProvisionalDecision[];
}

export interface ProvisionalDecision {
  alternatives: string[];
  basis: SupervisorBasis[];
  by_recommendation: boolean;
  challenge_id: string;
  challenge_status: string;
  challenge_title: string;
  decision: string;
  id: string;
  kind: string;
  question_index: number | null;
  questions: string[];
  reason: string;
  recorded_at: string;
  review_class: string;
  summary: string;
  supervisor_action_id: number;
  task_id: string | null;
}

export interface ProvisionalDecisionsAllResponse {
  provisional_decisions: ProvisionalDecisionWithStatus[];
}

export interface ProvisionalConfirmRequest {
  challenge_id: string;
  provisional_ids: string[];
}

export interface ProvisionalConfirmResponse {
  provisional_decisions: ProvisionalDecisionWithStatus[];
}

export interface ProvisionalCorrectRequest {
  text: string;
}

export interface GoalListResponse {
  goals: Goal[];
}

export interface FlowListResponse {
  flow_connectors: string[];
  flows: FlowListItem[];
  primary_engine: string;
}

export interface FlowListItem {
  benchmark: FlowBenchmark | null;
  check: FlowCheck;
  copyable: boolean;
  custom: boolean;
  derived: FlowDerived | null;
  description: string;
  diff_summary: string | null;
  display_name: string;
  engine: string | null;
  name: string;
  purpose: string | null;
  usage: FlowUsage;
  version: string | null;
}

export interface FlowBenchmark {
  before_definition_change: boolean;
  cost_per_trial_usd: number | null;
  duration_seconds_per_trial: number | null;
  in_progress: boolean;
  passed: number;
  run_id: string;
  trials: number;
}

export interface FlowCheck {
  error_count: number | null;
  problems: FlowProblem[];
  status: string;
  unchecked_reason: string | null;
}

export interface FlowProblem {
  file: string;
  line: number | null;
  message: string;
}

export interface FlowDerived {
  changed_since_copy: boolean | null;
  display_name: string;
  found: boolean;
  hash_short: string | null;
  name: string;
  readable: boolean;
  version: string | null;
}

export interface FlowUsage {
  state: string;
  system_display_name: string | null;
}

export interface FlowDetailResponse {
  check: FlowCheck;
  definition_version: string | null;
  flow: FlowListItem;
  flow_connectors: string[];
  limits: FlowLimit[];
  readable: boolean;
  steps: FlowDetailStep[];
}

export interface FlowLimit {
  name: string;
  value: number;
}

export interface FlowDetailStep {
  agent: FlowAgent | null;
  allow_pr_merge: boolean | null;
  budget_usd: number | null;
  condition: string | null;
  contract_kind: string | null;
  description: string;
  engine: string;
  id: string;
  kind: string;
  locked: boolean;
  observe: string | null;
  prompt: FlowPrompt | null;
  quality_gate: boolean;
  run: string | null;
  select_value: string;
  subagents: FlowSubagent[];
  timeout: string | null;
  timeout_seconds: number | null;
  transitions: FlowTransition[];
}

export interface FlowAgent {
  file: string;
  name: string;
}

export interface FlowPrompt {
  file: string;
  origin: string;
  path: string;
  text: string | null;
}

export interface FlowSubagent {
  copy_file: string | null;
  file: string | null;
  name: string;
  via: string;
  with_key: string | null;
}

export interface FlowTransition {
  exhausted: FlowTarget | null;
  limit: FlowLimitRef | null;
  outcome: string;
  reason: string;
  retry: number;
  to: string;
  to_kind: string;
}

export interface FlowTarget {
  exhausted: FlowTarget | null;
  limit: FlowLimitRef | null;
  reason: string;
  retry: number;
  to: string;
  to_kind: string;
}

export interface FlowLimitRef {
  name: string;
  value: number | null;
}

export interface FlowCopyResponse {
  commit: FlowCopyCommit;
  display_name: string;
  name: string;
  prompts_copied: number;
  source: string;
}

export interface FlowCopyCommit {
  commit: string | null;
  detail: string | null;
  outcome: string;
}

export interface BenchmarkSetListResponse {
  sets: BenchmarkSetInfo[];
}

export interface BenchmarkSetInfo {
  cases: number;
  name: string;
  repeats: number;
  version: string;
}

export interface BenchmarkStatusResponse {
  runs: BenchmarkRunStatus[];
}

export interface BenchmarkRunStatus {
  budget_usd: number;
  current: BenchmarkCurrentTrial | null;
  flows: BenchmarkFlowProgress[];
  id: string;
  set: string;
  set_version: string;
  spent_usd: number;
  state: string;
  stop_reason: string | null;
  wait_reason: string | null;
}

export interface BenchmarkCurrentTrial {
  case: string;
  elapsed_seconds: number;
  flow: string;
  repeat: number;
}

export interface BenchmarkFlowProgress {
  finished: number;
  flow: string;
  total: number;
}

export interface BenchmarkResultsResponse {
  cases: BenchmarkCaseRow[];
  note: string;
  tables: BenchmarkTable[];
}

export interface BenchmarkCaseRow {
  case_id: string;
  repeat: number;
  trials: BenchmarkCaseTrial[];
}

export interface BenchmarkCaseTrial {
  cost_usd: number | null;
  duration_seconds: number | null;
  flow: string;
  limit_rework_count: number | null;
  reason: string | null;
  result: string | null;
}

export interface BenchmarkTable {
  rows: BenchmarkRow[];
  set_name: string;
  set_version: string;
}

export interface BenchmarkRow {
  benchmark_run_id: string;
  cost_usd: BenchmarkMean;
  cost_usd_per_passed: number | null;
  definition_sha256: string;
  definition_source: string;
  duration_seconds: BenchmarkMean;
  duration_seconds_per_passed: number | null;
  efforts: Record<string, string[]>;
  flow: string;
  limit_rework_count: BenchmarkMean;
  models: Record<string, string[]>;
  passed: number;
  passed_range: BenchmarkCountRange | null;
  run_date: string;
  run_finished: boolean;
  trials: number;
}

export interface BenchmarkMean {
  mean: number | null;
  missing_trials: number;
  range: BenchmarkRange | null;
}

export interface BenchmarkRange {
  high: number;
  low: number;
}

export interface BenchmarkCountRange {
  high: number;
  low: number;
}

export interface FlowSaveResponse {
  changes: FlowSaveChange[];
  commit: FlowCopyCommit;
  unchanged: boolean;
  version: string;
}

export interface FlowSaveChange {
  after: string | null;
  before: string | null;
  item: string;
  path: string | null;
}

export const CARD_ACTION_CODES = [
  "approve_plan",
  "approve_completion",
  "answer_question",
  "triage",
  "increase_budget",
  "approve_operation",
  "review_discrepancy",
  "clear_slot",
] as const;

export const CARD_MODIFIER_CODES = [
  "running",
  "unresponsive",
  "waiting_ci",
  "budget_exhausted",
  "discrepancy",
] as const;

export const STATUS_CODES = [
  "unclassified",
  "classified",
  "awaiting_plan_approval",
  "in_progress",
  "verifying",
  "awaiting_completion_approval",
  "done",
  "awaiting_human",
  "withdrawn",
] as const;

export const DISCREPANCY_KIND_CODES = [
  "upstream_closed",
  "upstream_missing",
  "out_of_policy",
  "upstream_commented",
  "upstream_updated",
  "upstream_content_changed",
  "merged_unapproved",
  "dependency_cycle",
  "source_child_closed",
  "source_child_missing",
] as const;

export const HOLD_KIND_CODES = [
  "human",
  "parent_direct",
] as const;

export const TASK_PHASE_CODES = [
  "running",
  "waiting",
  "next",
  "blocked",
  "done",
  "cancelled",
] as const;

export const TASK_PROGRESS_CODES = [
  "working",
  "verifying",
  "verified",
  "landing",
] as const;

export const PROGRESS_CATEGORY_CODES = [
  "in_progress",
  "stopped",
  "awaiting_human",
  "queued",
  "unknown",
] as const;

export const PROGRESS_QUEUED_REASON_CODES = [
  "unmet_dependencies",
  "slots_full",
] as const;

export const TASK_ACTIVITY_CODES = [
  "ai_working",
  "machine_processing",
  "awaiting_human",
  "unconfirmed",
  "awaiting_resume",
] as const;

export const CHALLENGE_PROGRESS_CODES = [
  "reflecting",
  "checking",
] as const;

export const TASK_LANDING_CODES = [
  "verified",
  "sent",
  "landed",
] as const;

export const LAND_WAIT_REASON_CODES = [
  "challenge_hold",
  "task_hold",
  "fix_check",
  "land_pending",
] as const;

export const VERDICT_CODES = [
  "met",
  "not_met",
  "uncertain",
] as const;

export const DELEGATE_STATE_CODES = [
  "running",
  "waiting",
  "succeeded",
  "failed",
  "cancelled",
] as const;

export const OPERATION_KIND_CODES = [
  "release",
  "delete",
  "external_send",
  "other",
] as const;

export const OPERATION_STATE_CODES = [
  "pending",
  "approved",
  "rejected",
  "executed",
  "closed",
] as const;

export const REQUESTED_KIND_CODES = [
  "answer",
  "approve",
  "observe",
  "review",
] as const;

export const ARTIFACT_KIND_CODES = [
  "pr",
  "branch",
  "commit",
] as const;

export const CONFLICT_FIX_TARGET_CODES = [
  "integration",
  "release",
] as const;

export const EXPECTED_KIND_CODES = [
  "ui",
  "cli",
  "behavior",
] as const;

export const CYCLE_END_REASON_CODES = [
  "settled",
  "budget",
  "stopped",
  "rate_limited",
  "stalled",
  "error",
  "interrupted",
] as const;

export const NOTICE_KIND_CODES = [
  "task_added",
  "released",
  "cycle_ended",
  "supervisor_escalated",
] as const;

export const WATCH_STATE_CODES = [
  "working",
  "verifying",
  "waiting_owner",
] as const;

export const CYCLE_TRIGGER_CODES = [
  "manual",
  "ui",
  "approve",
  "reject",
  "answer",
  "budget",
  "ingest",
  "continue",
  "withdraw",
] as const;

export const CYCLE_START_REASON_CODES = [
  "started",
  "already_running",
  "no_work",
  "disabled",
  "unavailable",
] as const;

export const EXECUTION_RESULT_CODES = [
  "merged",
  "already_merged",
  "waiting_checks",
  "upstream_failed",
  "checks_failed",
  "not_mergeable",
  "merge_failed",
  "merge_unconfirmed",
  "head_changed",
  "closed",
  "base_changed",
  "no_approved_head",
  "unsupported",
  "merged_unapproved",
  "limit_reached",
  "interrupted",
  "landed",
  "land_sent",
  "land_unconfirmed",
  "land_refused",
  "content_mismatch",
  "reflect_started",
  "reflect_failed",
  "waiting_delegate",
  "waiting_outside",
  "delegate_ended",
  "waiting_fix_check",
  "gate_failed",
  "gate_unavailable",
] as const;

export const EXECUTION_RESULT_WORDS = [
  "マージ先へ入れた",
  "すでにマージ先へ入っていた",
  "チェックの完了を待っている",
  "上流を読めなかった",
  "チェックが失敗した",
  "マージ先へ入れられない",
  "マージ先へ入れるのに失敗した",
  "マージ先へ入ったか分からない",
  "承認した後に中身が変わった",
  "成果物が、入らずに閉じられた",
  "成果物の宛先が、宣言のマージ先でない",
  "承認した中身の記録が無い",
  "flywheel が扱えない形だった",
  "承認なしでマージされた",
  "失敗が連続の回数の上限に達した",
  "試行が途中で止まった",
  "委譲先がマージ先へ入れた",
  "委譲先へ「入れてよい」を返した",
  "「入れてよい」が届いたか分からない",
  "委譲先が入れられなかった",
  "委譲先の中身と、上流の中身が食い違っている",
  "main マージの依頼を始めた",
  "main マージの依頼を始められなかった",
  "委譲先が進めている",
  "flywheel の外での main マージを待っている",
  "委譲先の実行が、入れずに終わった",
  "コンフリクトの解消の確かめを待っている",
  "上げる前の検査が通らなかった",
  "上げる前の検査を回せなかった",
] as const;

export const CONDITIONS_AFTER_RELEASE_HEADINGS = [
  "main マージで満たされる見込みの条件（この操作では main マージが承認されないため、満たされないまま残る）:",
  "承認で main マージされると満たされる条件:",
  "承認済みの main マージが走れば満たされる条件:",
] as const;

export const CHAT_MESSAGE_STATE_CODES = [
  "replying",
  "done",
  "stopped",
  "limit",
  "rate_limited",
  "session_lost",
  "failed",
] as const;

export const CHAT_ROLE_CODES = [
  "owner",
  "orchestrator",
  "flywheel",
] as const;

export const CHAT_PANEL_STATE_CODES = [
  "idle",
  "replying",
] as const;

export const CHAT_ACTIVITY_STATE_CODES = [
  "running",
  "ok",
  "error",
] as const;

export const CHAT_PROMPT_KIND_CODES = [
  "permission",
  "question",
] as const;

export const CHAT_PROMPT_STATE_CODES = [
  "pending",
  "allowed",
  "denied",
  "answered",
  "expired",
] as const;

export const CHAT_DELIVERY_CODES = [
  "steered",
  "next",
  "dropped",
  "unknown",
] as const;

export const CHAT_ADDITION_STATE_CODES = [
  "queued",
  "sent",
] as const;

export const CHAT_DECISION_CODES = [
  "allow",
  "deny",
] as const;

export const CHAT_TRANSCRIPT_KIND_CODES = [
  "owner",
  "assistant",
  "tool_use",
  "tool_result",
] as const;

export const STOP_KIND_CODES = [
  "verify_uncertain",
  "artifact_missing",
  "delegate_stopped",
  "facts_unmet",
  "rework_limit",
  "checks_failed",
  "judgment_failed",
  "intake_unverified",
  "upstream_unreadable",
  "child_question",
  "spec_question",
  "spec_attempt_limit",
  "plan_approval",
] as const;

export const SUPERVISOR_HAND_CODES = [
  "reverify",
  "send_back",
  "retry",
  "split_followup",
  "replan",
  "defer",
  "escalate",
  "answer",
  "proceed",
  "approve_plan",
] as const;

export const SUPERVISOR_RESULT_CODES = [
  "executed",
  "failed",
  "rejected",
  "pending",
] as const;

export const SUPERVISOR_REJECT_REASON_CODES = [
  "state_changed",
  "owner_answered",
] as const;

export const SUPERVISOR_STATE_CODES = [
  "pending",
  "handled",
  "escalated",
] as const;

export const REQUIREMENT_ORIGIN_CODES = [
  "issue",
  "chat",
  "manual",
] as const;

export const SLICE_SPLIT_STATE_CODES = [
  "pending",
  "awaiting_owner",
  "split",
  "single",
] as const;
