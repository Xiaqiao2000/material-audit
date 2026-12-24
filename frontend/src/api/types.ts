// Shared TypeScript contract types aligned with docs/api-contract.md v1

export type UserRole = 'admin' | 'manager' | 'user'
export type UserStatus = 'active' | 'disabled' | 'pending'
export type AuthMode = 'local' | 'ad'
export type AuthSource = 'ad' | 'local'
export type WorkspaceMode = 'shared' | 'personal'

export interface ActorRef {
  id: string
  username: string
  display_name: string
}

export interface UserItem {
  id: string
  username: string
  display_name: string
  role: UserRole
  status: UserStatus
  department?: string
  auth_source?: AuthSource
  workspace_mode?: WorkspaceMode
  created_at?: string
}

export interface FolderItem {
  id: string
  name: string
  parent_id: string
  kind: 'folder' | 'collection'
  created_at?: string
  updated_at?: string
}

export type ParseStatus =
  | 'queued'
  | 'parsing'
  | 'parsed'
  | 'parsed_with_warning'
  | 'raw_only'
  | 'failed'

export type MaterialReadabilityState =
  | 'unreadable'
  | 'partial'
  | 'readable'
  | 'processing'
  | 'unavailable'

export interface MaterialReadability {
  state: MaterialReadabilityState
  pages?: number | null
  char_count?: number | null
  pending_scan_pages?: number | null
  manual_review_pages?: number[] | null
  reason?: string | null
}

export interface ImageGapItem {
  figure_index?: number | null
  locator_label?: string | null
  media_part?: string | null
  format?: string | null
  state?: string | null
  reason_code?: string | null
  reason?: string | null
  remediation?: string | null
}

export interface ContractFileBrief extends SelectionInfo {
  parse_version_id?: string
  id: string
  name: string
  purpose?: string
  folder_id?: string
  archive_name?: string
  archive_path?: string
  parse_status?: ParseStatus | string
  pages?: number | null
  char_count?: number | null
  warnings?: string[]
  readability?: MaterialReadability | null
  image_gaps?: ImageGapItem[] | null
}

export interface MaterialRevisionItem {
  revision_id: string
  sha256: string
  parse_version_id?: string
  size?: number
  parse_status?: ParseStatus | string
}

export interface SelectionInfo {
  table_state?: 'complete' | 'pending' | 'running'
  table_done?: number
  table_total?: number
  checkbox_state?: 'complete' | 'pending' | 'legacy'
  checkbox_review?: {
    version: number
    checked: number
    unchecked: number
    unknown: number
    pending_images?: number
    pending_items?: number
    pending_pages?: number[] | null
    pending_figures?: number[] | null
    confirmed?: number
    can_redetect?: boolean
    unlocated?: number
  } | null
}

export interface MaterialItem extends SelectionInfo {
  parse_operation_id?: string
  blank_page_candidates?: number[]
  blank_page_reviews?: { page: number; actor: ActorRef; confirmed_at: string }[] | null
  id: string
  name: string
  folder_id: string
  purpose: string
  tag_ids: string[]
  notes: string
  parse_status: ParseStatus
  sha256: string
  size: number
  archive_path: string
  archive_name: string
  revision_id: string
  parse_version_id: string
  pages: number
  char_count: number
  warnings: string[]
  created_at: string
  uploaded_by?: ActorRef | null
  uploaded_at?: string | null
  readability?: MaterialReadability | null
  image_gaps?: ImageGapItem[] | null
  suggested_purpose?: string
  suggested_tag_ids?: string[]
  revisions?: MaterialRevisionItem[]
}

export interface SegmentPointCheck {
  screening?: boolean
  check_method?: AuditCheckMethod | string
  batch_id?: string
  batch?: number
  review_unit?: string
  group?: number
  reason?: string
  cited?: boolean
  citation_class?: 'support' | 'conflict' | 'uncertain'
  point_id: string
  code: string
  title: string
  status: 'support' | 'conflict' | 'uncertain' | 'unrelated' | 'local' | 'pending'
}

export interface SegmentReviewPart {
  selections?: string
  reading_method?: 'local' | 'ai' | string
  start: number
  end: number
  summary?: string
  quote?: string
  point_checks?: SegmentPointCheck[]
}

export interface SegmentItem {
  id: string
  text: string
  locator_type: string
  locator_label: string
  locator_meta?: Record<string, unknown>
  parse_source?: string
  /** Verified slices in an audit snapshot, with Unicode code point offsets [start, end). */
  review_parts?: SegmentReviewPart[]
}

export interface MaterialTextPage {
  items: SegmentItem[]
  total: number
  page: number
  page_size: number
  parse_version_id: string
}

export interface UploadAcceptedFile {
  material_id: string
  name: string
  status: string
}

export interface UploadResponse {
  operation_id: string
  files: UploadAcceptedFile[]
}

export interface TagItem {
  id: string
  can_delete: boolean
  name: string
  keywords: string[]
  description: string
  status: 'active' | 'disabled'
  is_global: boolean
}

export type RuleVersionStatus = 'draft' | 'published' | 'archived' | 'disabled'

export interface RuleVersionItem {
  id: string
  tag_id: string
  name: string
  status: RuleVersionStatus
  is_latest: boolean
  can_delete?: boolean
  created_at?: string
  updated_at?: string
}

export type RuleType = 'mandatory' | 'custom'
export type SeverityLevel = 'critical' | 'major' | 'normal' | 'info'

export interface RulePointItem {
  builtin?: string
  project_contract_point?: boolean
  updated_at?: string
  contract_sources?: {
    draft_id: string
    row_id: string
    row: number
    contract_name: string
    locator_label: string
    quote: string
    standard: string
  }[]
  id: string
  version_id: string
  code: string
  title: string
  rule_type: RuleType
  category: string
  review_group?: string
  standard: string
  evidence_guidance?: string
  contract_basis: string
  requires_contract_basis: boolean
  severity: SeverityLevel
  suggestion: string
}

export interface AuditRole {
  name: string
  content: string
}

export interface AuditRoleTemplateItem {
  id: string
  name: string
  content: string
  builtin: boolean
}

export interface ModelCapabilities {
  supports_text: boolean
  supports_vision: boolean
  supports_embedding: boolean
}

export type TextProtocol = 'standard' | 'stream'

export interface ModelConfigItem {
  id: string
  name: string
  provider?: string
  base_url: string
  url?: string | null
  model_id?: string
  audit_role?: AuditRole
  capabilities: ModelCapabilities
  is_default_audit: boolean
  is_default_vision: boolean
  enabled: boolean
  temperature: number
  max_tokens: number
  context_window: number
  timeout_sec: number
  max_retries: number
  max_concurrency: number
  supports_json_mode: boolean
  text_protocol?: TextProtocol
  has_api_key: boolean
}

export interface ModelTestResult {
  request_id?: string
  ok: boolean
  latency_ms: number
  json_ok: boolean
  message: string
}

export interface MatchedTagRecommendation {
  tag_id: string
  tag_name: string
  confidence: number
  match_reasons: string[]
  recommended_version_id: string
  available_versions: RuleVersionItem[]
  mandatory_points: RulePointItem[]
  custom_points: RulePointItem[]
}

export interface AuditRecommendResponse {
  global_mandatory_points: RulePointItem[]
  matched_tags: MatchedTagRecommendation[]
  contract_files?: ContractFileBrief[]
  material_count?: number
  contract_count?: number
  archive_count?: number
}

export interface RuleSelectionInput {
  selection_mode?: 'explicit'
  tag_id: string
  version_id: string
  point_ids: string[]
}

export type ReviewStage = 'standard' | 'pre_signature' | 'post_signature'

export interface CreateAuditPayload {
  title: string
  notes?: string
  mode?: 'audit' | 'reaudit'
  review_stage?: ReviewStage | string
  project_id?: string
  auto_submit?: boolean
  supersedes_id?: string
  contract_material_ids: string[]
  material_ids: string[]
  folder_ids?: string[]
  selections: RuleSelectionInput[]
  model_id: string
}

export interface AuditSubmissionResponse {
  audit_id: string
  operation_id: string
  idempotent_replay: boolean
}

export type TaskStatus =
  | 'queued'
  | 'running'
  | 'completed'
  | 'partial_success'
  | 'failed'
  | 'cancelled'
  | 'interrupted'

export type AuditCoverageState = 'running' | 'complete' | 'incomplete' | 'legacy' | 'screening'

export type CrossMaterialState =
  | 'pending'
  | 'running'
  | 'complete'
  | 'incomplete'
  | 'not_applicable'

export interface CrossMaterialUnmatchedFile {
  file_id: string
  name?: string
  reason: string
}

export interface CrossMaterialBridgeHop {
  file_id: string
  file_name?: string
  name?: string
  unit?: number
  locator_label?: string
  quote?: string
  role?: string
}

export interface CrossMaterialBridgeEvidence {
  id?: string
  label: string
  from_file_id: string
  to_file_id: string
  locator_label?: string
  quote?: string
  status?: 'matched' | 'unmatched' | 'conflict' | 'uncertain'
  hops?: CrossMaterialBridgeHop[]
}

export interface CrossMaterialCoverage {
  state: CrossMaterialState
  compared_pairs?: number
  total_pairs?: number
  unmatched_files?: CrossMaterialUnmatchedFile[]
  bridge_evidence?: CrossMaterialBridgeEvidence[]
  blocks_silent_pass?: boolean
  manual_review_required?: boolean
}

export interface AuditFileCoverage extends SelectionInfo {
  id: string
  name: string
  contract: boolean
  total_segments: number
  reviewed_segments: number
  status: 'pending' | 'complete' | 'incomplete' | 'manual'
  pending_ranges?: string[]
  message?: string
}

export interface SharedEvidenceStats {
  contract_units?: number
  reused_contract_units?: number
  delivery_units?: number
  fact_count?: number
  direct_points?: number
}

export interface PointReviewProgress {
  review_unit?: string
  total_groups?: number
  checked_pairs?: number
  total_pairs?: number
  local_pairs?: number
  ai_pairs?: number
  total_points?: number
  synthesized_points?: number
  synthesis_state?: 'running' | 'complete' | 'incomplete'
  synthesis_steps_done?: number
  synthesis_steps_total?: number
  synthesis_planned_points?: number
  shared_evidence?: SharedEvidenceStats | null
}

export interface AuditCoverage extends SelectionInfo {
  state: AuditCoverageState
  rule_review?: PointReviewProgress & {
    state: AuditCoverageState
    completed_points?: number
    local_points?: number
    total_units?: number
  }
  local_units?: number
  total_files?: number
  reviewed_files?: number
  total_segments?: number
  reviewed_segments?: number
  file_batches_done?: number
  file_batches_total?: number
  cross_material_state?: CrossMaterialState | string
  cross_material?: CrossMaterialCoverage | null
  files?: AuditFileCoverage[]
}

interface AuditCoverageProgress extends PointReviewProgress, SelectionInfo {
  coverage_state?: AuditCoverageState
  local_units?: number
  fast_full_text?: boolean
  strict_full_text?: boolean
  rule_review_state?: AuditCoverageState
  resume_full_text?: boolean
  reconcile_disagreements?: boolean
  total_files?: number
  reviewed_files?: number
  total_segments?: number
  reviewed_segments?: number
  file_batches_done?: number
  file_batches_total?: number
  cross_material_state?: CrossMaterialState | string
  cross_material?: CrossMaterialCoverage | null
}

export interface TaskProgressInfo extends AuditCoverageProgress {
  type?: string
  status: string
  stage?: string
  stage_label?: string
  percent?: number
  done_points?: number
  checked_batches?: number
  done?: number
  total?: number
  created_at?: string
  updated_at?: string
  server_time?: string
  elapsed_ms?: number
  finished_at?: string
  model_waiting?: number
  model_running?: number
  model_retries?: number
  model_since?: string
  model_updated_at?: string
  parse_progress?: ParseProgress
  files?: OperationFileResult[]
}

export interface AITask extends TaskProgressInfo {
  id: string
  type: string
  title: string
  audit_id?: string
  document_id?: string
}

export type AuditPointRunPhase = 'queued' | 'checking' | 'synthesizing' | 'completed' | 'failed'

export interface AuditPointRunState {
  point_id: string
  state: AuditPointRunPhase
}

export interface AuditIncrementalProgress {
  results_version?: number
  point_states?: AuditPointRunState[]
  remaining_points?: number
  pending_tables?: number
}

export interface AuditProgressResponse extends TaskProgressInfo, AuditIncrementalProgress {
  status: TaskStatus
  stage: string
  stage_label: string
  done_points: number
  total_points: number
  updated_at: string
  poll_after_ms?: number
  error_message?: string
}

export type VerdictType =
  | 'pass'
  | 'fail'
  | 'missing'
  | 'doubt'
  | 'not_applicable'
  | 'incomplete'

export interface CitationItem {
  cell?: string
  snapshot_file_id: string
  display_filename: string
  archive_path: string
  parse_version_id: string
  segment_id: string
  start: number
  end: number
  locator_type: string
  locator_label: string
  locator_meta?: Record<string, unknown>
  quote: string
  parse_source: string
}

export interface AuditOriginalResult {
  verdict: VerdictType
  reason: string
  reason_detail?: string
  suggestion?: string
  suggestion_detail?: string
  diagnostic_code?: string
  synthesis_section_error?: string
  citations: CitationItem[]
  batch_findings?: {
    batch: number
    verdict: VerdictType
    reason: string
    reason_detail?: string
    suggestion?: string
    suggestion_detail?: string
    citation_indices: number[]
  }[]
}

export type AuditCheckMethod = 'local' | 'hybrid' | 'ai'

export interface AuditFileCheckItem {
  file_id: string
  verdict: VerdictType
  reason: string
}

export interface AuditResultItem {
  synthesis_incomplete?: boolean
  synthesis_sections?: number
  synthesis_sections_done?: number
  synthesis_section_error?: string
  synthesis_units?: number
  synthesis_direct_units?: number
  synthesis_review_required?: boolean
  omitted_related?: number
  uniform_check?: 'support' | 'conflict' | 'uncertain' | 'unrelated'
  original_result?: AuditOriginalResult
  basis_scope?: 'internal_check' | 'project_contract'
  review_group?: string
  check_method?: AuditCheckMethod | string
  file_checks?: AuditFileCheckItem[]
  point_id: string
  code: string
  title: string
  category: string
  rule_type: RuleType
  severity: SeverityLevel
  verdict: VerdictType
  method: 'rule' | 'ai' | string
  text_source?: string
  reason: string
  suggestion: string
  reason_detail?: string
  suggestion_detail?: string
  reason_needs_expand?: boolean
  suggestion_needs_expand?: boolean
  contract_basis: string
  diagnostic_code?: string
  citations: CitationItem[]
}

export interface SpecialFindingItem {
  title: string
  text_source?: string
  reason: string
  suggestion?: string
  reason_detail?: string
  suggestion_detail?: string
  reason_needs_expand?: boolean
  suggestion_needs_expand?: boolean
  point_id?: string
  citations: CitationItem[]
}

export interface ParentAuditRef {
  id: string
  title?: string
  is_deleted: boolean
  is_purged: boolean
}

export interface SourceUploadRef {
  id: string
  title?: string
  created_at?: string
  is_deleted?: boolean
  is_purged?: boolean
}

export interface AuditSnapshotFileRef extends SelectionInfo {
  snapshot_file_id?: string
  id?: string
  material_id?: string
  name?: string
  display_filename?: string
  archive_path?: string
  archive_name?: string
  relative_path?: string
  folder_id?: string
  folder_name?: string
  folder_path?: string
  folder_names?: string[]
  purpose?: string
  parse_status?: string
  parse_version_id?: string
  revision_id?: string
  sha256?: string
  size?: number
  pages?: number | null
  char_count?: number | null
  warnings?: string[]
  readability?: MaterialReadability | null
  image_gaps?: ImageGapItem[] | null
}

export interface AuditSummary {
  [key: string]: number | boolean | undefined
  manual_review_required?: boolean
  synthesis_incomplete?: boolean
  incomplete?: number
}

export interface ScoreLine {
  cell: string
  row: number
  item: string
  group?: string
  group_cell?: string
  actual: string
  limit: string
  deduction?: string
  weight?: string
  weighted?: string
  level?: string
  level_source?: 'derived' | 'selected'
  limit_quote?: string
  levels?: { label: string; score: string; cell: string }[]
  differences?: string[]
  judgment?: 'support' | 'conflict' | 'uncertain'
  pending?: boolean
  evidence_refs?: number[]
  observations?: { batch: number; judgment: 'support' | 'conflict' | 'uncertain'; reason: string; evidence_refs: number[] }[]
  reason?: string
  citations: CitationItem[]
}

export interface TableSymbol {
  column: number
  symbol: string
  rows: number[]
  legend?: CitationItem | null
  example: CitationItem
}

export interface ReviewedTable {
  symbols?: TableSymbol[]
  file_id: string
  id: string
  name: string
  kind?: string
  reason?: string
  state: 'complete' | 'running' | 'pending'
  position?: string
  pending?: string[]
  legacy?: boolean
  rows?: number
  headers?: number[]
  columns?: { item: number; actual: number; item_header: string; actual_header: string; count: number }[]
  other_numeric_columns?: number[]
  calculation?: 'sum' | 'weighted'
  computed?: string
  differences?: string[]
  items?: ScoreLine[]
  totals?: {
    kind: string; cell: string; computed: string; recorded: string; formula?: boolean
    formula_matches?: boolean; differences?: string[]; citation?: CitationItem
  }[]
}

export interface TableReview {
  scope?: 'document'
  score_mode?: 'arithmetic' | 'evidence' | string
  state: 'complete' | 'running' | 'pending'
  tables: ReviewedTable[]
  total_items?: number
  total_items_known?: boolean
  reviewed_items?: number
  differences?: number
  doubts?: number
  pending_tables?: number
}

export interface ModelIssue {
  at: string
  group?: number
  groups?: number
  part?: string
  attempt: number
  phase: string
  reason: string
  message: string
  duration_ms: number
  timeout_sec: number
  status?: number
  first_byte_ms?: number
  next: string
  delay_ms?: number
  retries_left?: number
  stage?: string
  stream?: boolean
  json_mode?: boolean
  request_bytes?: number
  max_tokens?: number
  http_error_category?: string
  rejected_param?: string
  validation_code?: string
  retry_of_reason?: string
  retry_of_code?: string
}

export interface EvidenceIndexRuleStat {
  point_id: string
  checked_units: number
  related_units: number
  conflict_units: number
  uncertain_units: number
}

export interface EvidenceIndexFamily {
  file_refs: number[]
  shared_units: number
  variant_units: number
}

export interface AuditEvidenceIndex {
  version: number
  source_units: number
  source_files: number
  rules?: EvidenceIndexRuleStat[]
  families?: EvidenceIndexFamily[]
}

export interface AuditResumeAttempt {
  audit_id: string
  operation_id: string
  status: TaskStatus | string
  created_at: string
  finished_at?: string | null
  remaining_points?: number
  pending_tables?: number
  is_deleted?: boolean
}

export interface AuditDetailResponse extends SelectionInfo, AuditIncrementalProgress {
  can_delete?: boolean
  delete_block_reason?: string
  synthesis_steps_done?: number
  synthesis_steps_total?: number
  synthesis_planned_points?: number
  evidence_index?: AuditEvidenceIndex | null
  can_resume_in_place?: boolean
  resume_block_reason?: string
  current_attempt_id?: string
  resume_root_id?: string
  resume_attempts?: AuditResumeAttempt[]
  table_review?: TableReview
  model_issues?: ModelIssue[] | null
  model_issues_omitted?: number | null
  model_retries?: number | null
  id: string
  can_strict_review?: boolean
  fast_full_text?: boolean
  strict_full_text?: boolean
  can_reconcile?: boolean
  disagreement_count?: number
  reconcile_disagreements?: boolean
  can_combine?: boolean
  combined?: boolean
  rerun_point_ids?: string[]
  coverage?: AuditCoverage
  resume_full_text?: boolean
  title: string
  mode: 'audit' | 'reaudit' | 'retry' | string
  review_stage?: ReviewStage | string
  notes: string
  status: TaskStatus
  operation_id: string
  parent_audit_id: string
  parent_audit: ParentAuditRef | null
  source_upload_operations: Array<string | SourceUploadRef>
  child_audits: Array<
    | string
    | {
        id: string
        title?: string
        mode?: string
        status?: string
        is_deleted?: boolean
        is_purged?: boolean
      }
  >
  created_at: string
  finished_at?: string | null
  actor?: ActorRef | null
  project_id?: string
  auto_submit?: boolean
  supersedes_id?: string
  material_count?: number
  contract_count?: number
  archive_count?: number
  source_archive_names?: string[]
  materials: AuditSnapshotFileRef[]
  contracts: AuditSnapshotFileRef[]
  rule_versions: Array<{
    project_id?: string
    contract?: { id?: string; name?: string }
    selection_mode?: 'explicit'
    id?: string
    version_id?: string
    tag_id?: string
    tag_name?: string
    name?: string
    status?: string
    is_global?: boolean
  }>
  points: RulePointItem[]
  model?: {
    id?: string
    name?: string
    provider?: string
    model_id?: string
    temperature?: number
    max_tokens?: number
    audit_role?: AuditRole
  } | null
  summary: AuditSummary
  manual_review_files?: Array<{ id: string; name: string; pages: number[]; warnings?: string[]; purpose?: string }>
  results: AuditResultItem[]
  cross_findings: SpecialFindingItem[]
  non_contract_items: SpecialFindingItem[]
}

export interface LineageItem {
  id: string
  title?: string
  parent_audit_id: string
  mode: string
  status: string
  is_deleted: boolean
  is_purged: boolean
  created_at?: string
  actor?: ActorRef | null
}

export type RecordType = 'upload' | 'reparse' | 'audit' | 'reaudit' | 'retry' | 'change' | 'doc_review' | 'contract_rules'

export interface OperationRecordItem extends AuditCoverageProgress {
  can_delete?: boolean
  delete_block_reason?: string
  has_approval?: boolean
  retention_reason?: string
  id: string
  type: RecordType
  title: string
  mode?: string
  review_stage?: ReviewStage | string
  status: TaskStatus
  created_at: string
  updated_at: string
  deleted_at?: string | null
  actor?: ActorRef | null
  audit_id?: string
  parent_audit_id?: string
  error_message?: string
  summary?: AuditSummary
  material_count?: number
  contract_count?: number
  archive_count?: number
  unreadable_contract_count?: number
  has_unreadable_contract?: boolean
  has_partial_contract?: boolean
  source_archive_names?: string[]
}

export interface OperationFileResult extends SelectionInfo {
  material_id: string
  name: string
  archive_path: string
  status: string
  action: 'created' | 'reused' | 'revised' | 'failed' | string
  message: string
}

export interface ParseProgress {
  material_id: string
  file_name: string
  stage: 'extracting' | 'vision' | 'ocr' | 'saving'
  page: number
  pages: number
  scan_pages: number
  processed_scans: number
  review_scans: number
  updated_at: string
}

export interface OperationRecordDetail extends OperationRecordItem {
  parse_progress?: ParseProgress
  files?: OperationFileResult[]
  material_ids?: string[]
  related_audits?: Array<
    | string
    | {
        id: string
        title?: string
        mode?: string
        status?: string
        is_deleted?: boolean
        is_purged?: boolean
      }
  >
  parent_audit?: ParentAuditRef | null
  source_upload_operations?: Array<string | SourceUploadRef>
  summary?: AuditSummary
  model?: AuditDetailResponse['model']
  contracts?: AuditSnapshotFileRef[]
  materials?: AuditSnapshotFileRef[]
  rule_versions?: AuditDetailResponse['rule_versions']
  child_audits?: AuditDetailResponse['child_audits']
  details?: Record<string, unknown>
}

// ---------------- Phase 1: Project Manager Approval Contracts ----------------

export type ApprovalSourceKind = 'audit' | 'document'

export type ApprovalStatus =
  | 'pending_assignment'
  | 'pending_approval'
  | 'approved'
  | 'approved_with_exception'
  | 'returned'
  | 'withdrawn'
  | 'superseded'

export type ApprovalDecisionAction = 'verified' | 'rectify' | 'exception'
export type PriorExceptionAction = 'close' | 'renew'
export type ApprovalSubmitAction = 'draft' | 'approve' | 'return' | 'withdraw'

export interface ApprovalProjectItem {
  own_workspace?: boolean
  id: string
  name: string
  manager?: string
  manager_id?: string
  manager_name?: string
  formal: boolean
  status?: string
}

export interface ApprovalProjectAssignmentPayload {
  manager_id: string
  note?: string
}

export interface ApprovalCitationItem {
  snapshot_file_id: string
  display_filename?: string
  archive_path?: string
  parse_version_id?: string
  segment_id?: string
  start?: number
  end?: number
  locator_type?: string
  locator_label?: string
  locator_meta?: Record<string, unknown>
  quote?: string
  parse_source?: string
}

export interface ApprovalItem {
  key: string
  title: string
  verdict: VerdictType | 'review' | string
  reason: string
  suggestion: string
  reason_detail?: string
  suggestion_detail?: string
  text_source?: string
  basis?: string
  severity?: string
  required: boolean
  unverified: boolean
  citations: ApprovalCitationItem[]
}

export interface ApprovalFileItem {
  id: string
  name: string
  type?: 'materials' | 'contracts' | string
  sha256?: string
  parse_version_id?: string
  archive_path?: string
  archive_name?: string
  parse_status?: string
  manual_review_pages?: number[]
  warnings?: string[]
  snapshot_member_count?: number
  is_archive?: boolean
}

export interface ApprovalDecisionItem {
  action: ApprovalDecisionAction
  note?: string
  evidence_file_id?: string
  stage?: ReviewStage | string
  owner?: string
  due?: string
}

export interface PriorExceptionDecisionItem {
  action: PriorExceptionAction
  note?: string
  evidence_file_id?: string
  stage?: ReviewStage | string
  owner?: string
  due?: string
}

export interface ApprovalHistoryItem {
  action: string
  actor?: ActorRef | null
  note?: string
  at: string
  assignee_id?: string
  assignee_name?: string
  previous_assignment?: {
    assignee_id?: string
    assignee_name?: string
  } | null
  next_id?: string
  approval_id?: string
}

export interface ApprovalExceptionItem {
  id: string
  title?: string
  item_key?: string
  approval_id?: string
  project_id?: string
  submitter_id?: string
  note?: string
  stage?: ReviewStage | string
  owner?: string
  due?: string
  status: 'open' | 'closed' | string
  created_at?: string
  updated_at?: string
  history?: ApprovalHistoryItem[]
}

export interface ApprovalSummary {
  id: string
  project_id: string
  project_name: string
  title: string
  source_kind: ApprovalSourceKind
  source_id: string
  scope_stage: ReviewStage | string
  status: ApprovalStatus
  version: number
  submitter?: ActorRef | null
  assignee_id?: string
  assignee_name?: string
  first_manager_id?: string
  self_approved?: boolean
  previous_id?: string
  next_id?: string
  created_at?: string
  updated_at?: string
  can_decide: boolean
  can_withdraw: boolean
  can_resubmit: boolean
  can_view_evidence?: boolean
  replacement_pending?: boolean
  document_id?: string
}

export interface ApprovalDocumentReportSnapshot {
  conclusion: string
  summary: string
  suggestions?: string[]
  warnings?: string[]
  manual_review_pages?: number[]
  findings?: Array<{
    issue: string
    severity?: string
    basis?: string
    quote?: string
    suggestion?: string
  }>
}

export interface ApprovalDetail extends ApprovalSummary {
  ledger_revision?: string
  note?: string
  items?: ApprovalItem[]
  files?: ApprovalFileItem[]
  decisions?: Record<string, ApprovalDecisionItem>
  prior_exceptions?: Record<string, PriorExceptionDecisionItem>
  history?: ApprovalHistoryItem[]
  exceptions?: ApprovalExceptionItem[]
  report?: ApprovalDocumentReportSnapshot | null
}

export interface ApprovalSourceResponse {
  has_approval?: boolean
  approval: ApprovalDetail | null
  project_id: string
  can_submit: boolean
  supersedes_id?: string
}

export interface SubmitApprovalSourcePayload {
  project_id: string
  supersedes_id?: string
}

export interface ApprovalActionPayload {
  ledger_revision?: string
  version: number
  action: ApprovalSubmitAction
  note: string
  decisions?: Record<string, ApprovalDecisionItem>
  prior_exceptions?: Record<string, PriorExceptionDecisionItem>
}

// ---------------- BATCH-1224: Storage Capacity & Safe Cleanup ----------------

export type StorageCategoryKind = 'formal' | 'temporary'
export type StorageCleanupItemStatus = 'reclaimable' | 'protected'
export type StorageProtectionReason =
  | 'in_flight'
  | 'approval_locked'
  | 'referenced'
  | 'retention_policy'

export interface StorageCategoryStat {
  key: string
  label: string
  kind: StorageCategoryKind
  bytes: number
  item_count: number
  protected_count: number
  reclaimable_bytes: number
  breakdown?: Record<string, number>
}

export interface StorageRetentionPolicy {
  failed_temp_days: number
  trash_days: number
  auto_cleanup_enabled: boolean
}

export interface StorageStatsResponse {
  total_bytes: number
  formal_bytes: number
  temp_bytes: number
  reclaimable_bytes: number
  categories: StorageCategoryStat[]
  retention_policy: StorageRetentionPolicy
}

export interface StorageCleanupPreviewPayload {
  categories?: string[]
  older_than_days?: number
  include_trash?: boolean
}

export interface StorageCleanupPreviewItem {
  id: string
  kind: string
  category?: string
  title: string
  bytes: number
  created_at?: string
  status: StorageCleanupItemStatus
  protection_reason?: StorageProtectionReason | string
  protection_detail?: string
}

export interface StorageCleanupPreviewResponse {
  preview_key: string
  expires_at: string
  total_reclaimable_bytes: number
  candidate_count: number
  protected_count: number
  protected_summary?: Record<string, number>
  items: StorageCleanupPreviewItem[]
}

export interface StorageCleanupExecutePayload {
  preview_key: string
}

export interface StorageCleanupExecuteResponse {
  freed_bytes: number
  deleted_count: number
  skipped_count: number
  deleted_items?: Array<Record<string, unknown>>
  skipped_items?: Array<Record<string, unknown>>
}
