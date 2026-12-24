// Synthetic PC browser regression tests for FAST-SAFE-1222 (including 12:06 row-level pending supplement).
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage (standalone CLI - builds frontend into a temporary directory, serves on
// an ephemeral 127.0.0.1 port, launches isolated headless Chromium, and cleans up):
//   node tests/frontend_fast_safe.mjs
//
// Or invoke programmatically with an existing Playwright page and local URL:
//   import testFastSafe from './tests/frontend_fast_safe.mjs'
//   const checks = await testFastSafe(page, baseUrl)

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testFastSafe(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const forbiddenRuleLibCalls = []

  const fs1ResumeCalls = []
  const fs1ReplayCalls = []
  const fs1ConflictResumeCalls = []
  let fs1ConflictDetailCalls = 0
  let fs1ConflictStage = 0
  const fs2RetryCalls = []

  const now = '2026-12-22T03:00:00Z'

  function check(condition, label) {
    if (!condition) throw new Error('Assertion failed: ' + label)
    checks.push(label)
  }

  async function checkDesktopFit(label) {
    const metrics = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }))
    check(
      metrics.scrollWidth <= metrics.innerWidth + 1,
      `desktop layout no horizontal overflow (${label}: ${metrics.scrollWidth} <= ${metrics.innerWidth})`,
    )
  }

  const user = {
    id: 'qa-fs-user',
    role: 'user',
    username: 'qa_fs',
    display_name: '合成续跑验收员',
    status: 'active',
  }

  const model = {
    id: 'fs-model-1',
    name: '合成核验模型甲',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-fs-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 1,
    max_concurrency: 2,
    supports_json_mode: true,
    temperature: 0,
  }

  const makeFile = (id, name) => ({
    id,
    snapshot_file_id: id,
    material_id: id,
    name,
    display_filename: name,
    parse_status: 'parsed',
    char_count: 1600,
    pages: 3,
    purpose: 'delivery',
  })

  const fileA = makeFile('fs-file-a', '合成样本材料甲.docx')
  const fileB = makeFile('fs-file-b', '合成样本表格乙.xlsx')

  const ruleVersions = [
    { version_id: 'v-fs-glb', id: 'v-fs-glb', tag_id: 'global', tag_name: '通用', name: '合成通用 v1', status: 'published', is_global: true },
    { version_id: 'v-fs-spc', id: 'v-fs-spc', tag_id: 'spec', tag_name: '合成专项', name: '合成专项 v2', status: 'published', selection_mode: 'explicit' },
  ]

  const points = [
    { id: 'fp-1', version_id: 'v-fs-glb', code: 'G-01', title: '合成目录完整', category: '通用', rule_type: 'mandatory', severity: 'critical', standard: '目录须与正文章节一致', contract_basis: '', requires_contract_basis: false, suggestion: '补齐目录条目' },
    { id: 'fp-2', version_id: 'v-fs-glb', code: 'G-02', title: '合成日期一致', category: '通用', rule_type: 'mandatory', severity: 'major', standard: '落款日期须保持一致', contract_basis: '', requires_contract_basis: false, suggestion: '统一落款日期' },
    { id: 'fp-3', version_id: 'v-fs-spc', code: 'S-01', title: '合成台账核对', category: '专项', rule_type: 'mandatory', severity: 'major', standard: '台账条目不得缺漏', contract_basis: '', requires_contract_basis: false, suggestion: '补录缺失台账条目' },
    { id: 'fp-4', version_id: 'v-fs-spc', code: 'S-02', title: '合成附件索引', category: '专项', rule_type: 'mandatory', severity: 'normal', standard: '附件索引页码须准确', contract_basis: '', requires_contract_basis: false, suggestion: '修正附件索引页码' },
    { id: 'fp-5', version_id: 'v-fs-spc', code: 'S-03', title: '合成签认核验', category: '专项', rule_type: 'mandatory', severity: 'normal', standard: '关键签认栏须签字', contract_basis: '', requires_contract_basis: false, suggestion: '补齐签认信息' },
    { id: 'fp-6', version_id: 'v-fs-spc', code: 'S-04', title: '合成留痕归档', category: '专项', rule_type: 'mandatory', severity: 'normal', standard: '归档留痕须完整可查', contract_basis: '', requires_contract_basis: false, suggestion: '补传留痕记录' },
  ]

  function makeCitation(file, quote, locator, cell) {
    return {
      cell,
      snapshot_file_id: file.id,
      display_filename: file.name,
      archive_path: file.name,
      parse_version_id: 'pv-' + file.id,
      segment_id: 'seg-1',
      start: 0,
      end: quote.length,
      locator_type: cell ? 'table_cell' : 'paragraph',
      locator_label: locator,
      quote,
      parse_source: 'text',
    }
  }

  function makePassResults() {
    return points.map((p) => ({
      ...p,
      point_id: p.id,
      verdict: 'pass',
      method: 'ai',
      reason: `合成规则 ${p.code} 核对一致`,
      suggestion: '',
      citations: [],
    }))
  }

  function makePartialResults() {
    return [
      { ...points[0], point_id: 'fp-1', verdict: 'fail', method: 'ai', reason: '合成目录缺少第 3 节', suggestion: '补齐目录第 3 节', citations: [makeCitation(fileA, '目录仅列至第 2 节', '第 1 页第 2 段')] },
      { ...points[1], point_id: 'fp-2', verdict: 'pass', method: 'ai', reason: '合成落款日期一致', suggestion: '', citations: [] },
      { ...points[2], point_id: 'fp-3', verdict: 'incomplete', method: 'ai', reason: '合成台账核验中断未完成', suggestion: '续跑补齐该项', citations: [] },
      { ...points[3], point_id: 'fp-4', verdict: 'pass', method: 'ai', reason: '合成附件索引核对无误', suggestion: '', citations: [] },
      { ...points[4], point_id: 'fp-5', verdict: 'incomplete', method: 'ai', reason: '合成签认核验中断未完成', suggestion: '续跑补齐该项', citations: [] },
      { ...points[5], point_id: 'fp-6', verdict: 'incomplete', method: 'ai', reason: '合成留痕归档中断未完成', suggestion: '续跑补齐该项', citations: [] },
    ]
  }

  function buildAuditPayload(id, opts) {
    const resList = opts.results || makePassResults()
    const countVerdict = (v) => resList.filter((r) => r.verdict === v).length
    const totalSegments = opts.totalSegments ?? 12
    const reviewedSegments = opts.reviewedSegments ?? totalSegments
    const isComplete = opts.status === 'completed'
    const ruleComplete = opts.ruleComplete ?? isComplete
    const completedPoints = opts.completedPoints ?? resList.filter((r) => r.verdict !== 'incomplete').length

    const payload = {
      id,
      title: opts.title,
      mode: opts.mode || 'audit',
      review_stage: 'standard',
      notes: '',
      status: opts.status,
      operation_id: opts.operation_id || 'op-' + id,
      parent_audit_id: opts.parent_audit_id || '',
      parent_audit: null,
      source_upload_operations: [],
      child_audits: [],
      created_at: opts.created_at || now,
      finished_at: opts.finished_at !== undefined ? opts.finished_at : (opts.status === 'running' ? null : now),
      project_id: opts.project_id ?? 'proj-fs-1',
      auto_submit: false,
      model,
      materials: [fileA, fileB],
      contracts: [],
      rule_versions: ruleVersions,
      points,
      summary: {
        total: resList.length,
        pass: countVerdict('pass'),
        fail: countVerdict('fail'),
        missing: countVerdict('missing'),
        doubt: countVerdict('doubt'),
        incomplete: countVerdict('incomplete'),
      },
      results: resList,
      cross_findings: [],
      non_contract_items: [],
      coverage: {
        state: opts.coverageState ?? (reviewedSegments < totalSegments ? 'incomplete' : (opts.status === 'running' ? 'running' : 'complete')),
        table_state: opts.tableState,
        total_segments: totalSegments,
        reviewed_segments: reviewedSegments,
        total_files: 2,
        reviewed_files: reviewedSegments < totalSegments ? 1 : 2,
        files: [
          { id: fileA.id, name: fileA.name, contract: false, status: 'complete', total_segments: 6, reviewed_segments: 6 },
          {
            id: fileB.id,
            name: fileB.name,
            contract: false,
            status: reviewedSegments < totalSegments ? 'incomplete' : 'complete',
            total_segments: 6,
            reviewed_segments: Math.max(0, reviewedSegments - 6),
          },
        ],
        rule_review: {
          state: opts.ruleState ?? (ruleComplete ? 'complete' : (opts.status === 'running' ? 'running' : 'incomplete')),
          review_unit: 'group',
          total_groups: 2,
          total_units: 12,
          total_points: points.length,
          completed_points: completedPoints,
          local_points: 0,
          checked_pairs: ruleComplete ? points.length * 2 : completedPoints * 2,
          total_pairs: points.length * 2,
          synthesized_points: completedPoints,
          synthesis_state: ruleComplete ? 'complete' : (opts.status === 'running' ? 'running' : 'incomplete'),
        },
      },
    }

    if (opts.can_resume_in_place !== undefined) payload.can_resume_in_place = opts.can_resume_in_place
    if (opts.resume_block_reason !== undefined) payload.resume_block_reason = opts.resume_block_reason
    if (opts.current_attempt_id !== undefined) payload.current_attempt_id = opts.current_attempt_id
    if (opts.resume_root_id !== undefined) payload.resume_root_id = opts.resume_root_id
    if (opts.resume_attempts !== undefined) payload.resume_attempts = opts.resume_attempts
    if (opts.remaining_points !== undefined) payload.remaining_points = opts.remaining_points
    if (opts.pending_tables !== undefined) payload.pending_tables = opts.pending_tables
    if (opts.table_review !== undefined) payload.table_review = opts.table_review
    if (opts.results_version !== undefined) payload.results_version = opts.results_version
    if (opts.point_states !== undefined) payload.point_states = opts.point_states

    return payload
  }

  // =========================================================================
  // Synthetic Audit Fixtures
  // =========================================================================
  const fs1Attempts = [
    {
      audit_id: 'fs-attempt-0',
      operation_id: 'op-fs-0',
      status: 'failed',
      created_at: '2026-12-22T00:30:00Z',
      finished_at: '2026-12-22T00:32:00Z',
      remaining_points: 6,
      pending_tables: 1,
      is_deleted: true,
    },
    {
      audit_id: 'fs-attempt-1',
      operation_id: 'op-fs-1',
      status: 'failed',
      created_at: '2026-12-22T01:00:00Z',
      finished_at: '2026-12-22T01:05:00Z',
      remaining_points: 6,
      pending_tables: 1,
    },
    {
      audit_id: 'fs-draft',
      operation_id: 'op-fs-2',
      status: 'partial_success',
      created_at: '2026-12-22T02:00:00Z',
      finished_at: '2026-12-22T02:08:00Z',
      remaining_points: 3,
      pending_tables: 1,
    },
  ]

  const auditFixtures = {
    // FS1: resumable draft with chronological attempts (incl. 1 deleted attempt), current_attempt_id & resume_root_id
    'fs-draft': buildAuditPayload('fs-draft', {
      title: '合成原位续跑草稿报告',
      status: 'partial_success',
      operation_id: 'op-fs-2',
      results: makePartialResults(),
      completedPoints: 3,
      ruleComplete: false,
      can_resume_in_place: true,
      current_attempt_id: 'fs-draft',
      resume_root_id: 'fs-attempt-0',
      remaining_points: 3,
      pending_tables: 1,
      resume_attempts: fs1Attempts,
    }),
    // Historical attempt (current_attempt_id !== id): must forbid branching resume & jump to latest attempt
    'fs-attempt-1': buildAuditPayload('fs-attempt-1', {
      title: '合成初次失败尝试记录',
      status: 'failed',
      operation_id: 'op-fs-1',
      results: makePartialResults(),
      totalSegments: 12,
      reviewedSegments: 6,
      completedPoints: 0,
      ruleComplete: false,
      can_resume_in_place: false,
      resume_block_reason: '已有更新的续跑尝试记录，请前往最新草稿继续完成。',
      current_attempt_id: 'fs-draft',
      resume_root_id: 'fs-attempt-0',
      remaining_points: 6,
      pending_tables: 1,
      resume_attempts: fs1Attempts,
    }),
    'fs-resumed-3': buildAuditPayload('fs-resumed-3', {
      title: '合成续跑第 3 次任务报告',
      status: 'running',
      operation_id: 'op-fs-3',
      results: makePartialResults().filter((r) => r.verdict !== 'incomplete'),
      completedPoints: 3,
      ruleComplete: false,
      results_version: 1,
      current_attempt_id: 'fs-resumed-3',
      resume_root_id: 'fs-attempt-0',
      remaining_points: 3,
      pending_tables: 1,
      point_states: [
        { point_id: 'fp-1', state: 'completed' },
        { point_id: 'fp-2', state: 'completed' },
        { point_id: 'fp-3', state: 'checking' },
        { point_id: 'fp-4', state: 'completed' },
        { point_id: 'fp-5', state: 'queued' },
        { point_id: 'fp-6', state: 'queued' },
      ],
      resume_attempts: [
        ...fs1Attempts,
        {
          audit_id: 'fs-resumed-3',
          operation_id: 'op-fs-3',
          status: 'running',
          created_at: '2026-12-22T02:20:00Z',
          finished_at: null,
          remaining_points: 3,
          pending_tables: 1,
        },
      ],
    }),
    // FS1 replay check
    'fs-draft-replay': buildAuditPayload('fs-draft-replay', {
      title: '合成幂等重放续跑草稿',
      status: 'partial_success',
      operation_id: 'op-fs-replay-src',
      results: makePartialResults(),
      completedPoints: 3,
      ruleComplete: false,
      can_resume_in_place: true,
      current_attempt_id: 'fs-draft-replay',
      resume_root_id: 'fs-draft-replay',
      remaining_points: 3,
      pending_tables: 0,
      resume_attempts: [
        {
          audit_id: 'fs-draft-replay',
          operation_id: 'op-fs-replay-src',
          status: 'partial_success',
          created_at: '2026-12-22T02:10:00Z',
          finished_at: '2026-12-22T02:12:00Z',
          remaining_points: 3,
          pending_tables: 0,
        },
      ],
    }),
    'fs-replayed-4': buildAuditPayload('fs-replayed-4', {
      title: '合成幂等重放目标报告',
      status: 'running',
      operation_id: 'op-fs-4',
      results: makePartialResults().filter((r) => r.verdict !== 'incomplete'),
      completedPoints: 3,
      ruleComplete: false,
      results_version: 1,
      current_attempt_id: 'fs-replayed-4',
      resume_root_id: 'fs-draft-replay',
      remaining_points: 3,
      pending_tables: 0,
      point_states: [
        { point_id: 'fp-1', state: 'completed' },
        { point_id: 'fp-2', state: 'completed' },
        { point_id: 'fp-3', state: 'checking' },
        { point_id: 'fp-4', state: 'completed' },
        { point_id: 'fp-5', state: 'queued' },
        { point_id: 'fp-6', state: 'queued' },
      ],
    }),
    // FS1 conflict-409 target (for jumping after 409 refresh)
    'fs-conflict-latest': buildAuditPayload('fs-conflict-latest', {
      title: '合成并发冲突后的最新尝试报告',
      status: 'running',
      operation_id: 'op-fs-conflict-latest',
      results: makePartialResults().filter((r) => r.verdict !== 'incomplete'),
      completedPoints: 3,
      ruleComplete: false,
      results_version: 1,
      current_attempt_id: 'fs-conflict-latest',
      resume_root_id: 'fs-conflict',
      remaining_points: 2,
      pending_tables: 0,
    }),

    // FS2-A0: First-try single completed report (1 attempt = current completed) -> must hide [data-resume-attempts] & [data-resume-panel]
    'fs-first-try-ok': buildAuditPayload('fs-first-try-ok', {
      title: '合成一次成功报告',
      status: 'completed',
      operation_id: 'op-fs-ok-1',
      results: makePassResults(),
      completedPoints: points.length,
      ruleComplete: true,
      can_resume_in_place: false,
      current_attempt_id: 'fs-first-try-ok',
      resume_root_id: 'fs-first-try-ok',
      resume_attempts: [
        {
          audit_id: 'fs-first-try-ok',
          operation_id: 'op-fs-ok-1',
          status: 'completed',
          created_at: '2026-12-22T02:30:00Z',
          finished_at: '2026-12-22T02:32:00Z',
          remaining_points: 0,
          pending_tables: 0,
        },
      ],
    }),

    // FS2-A1: Legacy report without can_resume_in_place / resume_attempts, with incomplete text coverage -> [data-resume-full-text]
    'fs-legacy-full': buildAuditPayload('fs-legacy-full', {
      title: '合成旧版全文补审兼容报告',
      status: 'partial_success',
      results: makePartialResults(),
      totalSegments: 12,
      reviewedSegments: 6,
      completedPoints: 3,
      ruleComplete: false,
    }),
    // FS2-A2: Legacy report without can_resume_in_place / resume_attempts, complete text coverage -> per-point checkbox retry
    'fs-legacy-points': buildAuditPayload('fs-legacy-points', {
      title: '合成旧版按点局部重跑兼容报告',
      status: 'partial_success',
      results: [
        ...makePassResults().slice(0, 2),
        { ...points[2], point_id: 'fp-3', verdict: 'incomplete', method: 'ai', reason: '旧版单点核验未完成', suggestion: '勾选后局部重跑', citations: [] },
        ...makePassResults().slice(3),
      ],
      totalSegments: 12,
      reviewedSegments: 12,
      coverageState: 'complete',
      ruleState: 'complete',
      ruleComplete: true,
      completedPoints: 5,
    }),
    'fs-legacy-retried': buildAuditPayload('fs-legacy-retried', {
      title: '合成按点局部重跑新报告',
      status: 'running',
      mode: 'retry',
      results: [],
      completedPoints: 0,
      ruleComplete: false,
    }),
    // FS2-B: Non-resumable report with explicit resume_block_reason
    'fs-blocked': buildAuditPayload('fs-blocked', {
      title: '合成不可原位续跑原因报告',
      status: 'partial_success',
      results: makePartialResults(),
      completedPoints: 3,
      ruleComplete: false,
      can_resume_in_place: false,
      current_attempt_id: 'fs-blocked',
      resume_root_id: 'fs-blocked',
      resume_block_reason: '源快照文件已发生版本变更，当前不支持原位续跑，请重新发起审核。',
    }),

    // FS3-A: total_items_known: false + pending_tables: 1 + row-level pending: true (with judgment: 'support' trap!)
    'fs-table-unknown': buildAuditPayload('fs-table-unknown', {
      title: '合成表格总数未知与行级待核报告',
      status: 'completed',
      results: makePassResults(),
      completedPoints: points.length,
      ruleComplete: true,
      tableState: 'pending',
      table_review: {
        state: 'pending',
        total_items: 4,
        total_items_known: false,
        reviewed_items: 4,
        pending_tables: 1,
        tables: [
          {
            file_id: fileB.id,
            id: 'tbl-a-1',
            name: '合成考核表一',
            kind: 'score',
            state: 'pending',
            position: '第 1 页表 1',
            pending: ['表头数字列待映射'],
          },
          {
            file_id: fileB.id,
            id: 'tbl-a-2',
            name: '合成考核表二',
            kind: 'score',
            state: 'complete',
            position: '第 2 页表 2',
            computed: '18',
            items: [
              {
                cell: 'C2',
                row: 2,
                item: '合成巡检覆盖指标',
                actual: '10',
                limit: '10',
                level: '甲',
                level_source: 'derived',
                judgment: 'support',
                reason: '合成台账记录与原表一致',
                citations: [makeCitation(fileB, '巡检覆盖10分', '第 2 页表 2 C2', 'C2')],
              },
              {
                cell: 'C3',
                row: 3,
                item: '合成应急响应指标',
                actual: '8',
                limit: '10',
                level: '乙',
                level_source: 'derived',
                pending: true,
                judgment: 'support',
                reason: '该行跨页合并需核对原表',
                citations: [makeCitation(fileB, '跨页合并8分', '第 2 页表 2 C3', 'C3')],
              },
            ],
          },
        ],
      },
    }),

    // FS3-B: total_items_known: true + pending_tables: 1 + reviewed_items: 3, total_items: 5
    'fs-table-known-pending': buildAuditPayload('fs-table-known-pending', {
      title: '合成表格总数已知但有待核表报告',
      status: 'completed',
      results: makePassResults(),
      completedPoints: points.length,
      ruleComplete: true,
      tableState: 'pending',
      table_review: {
        state: 'pending',
        total_items: 5,
        total_items_known: true,
        reviewed_items: 3,
        pending_tables: 1,
        tables: [
          {
            file_id: fileB.id,
            id: 'tbl-b-1',
            name: '合成待核评分表一',
            kind: 'score',
            state: 'pending',
            position: '第 1 页表 1',
            pending: ['该表尚有 2 项指标待补充佐证核对'],
          },
          {
            file_id: fileB.id,
            id: 'tbl-b-2',
            name: '合成已核评分表二',
            kind: 'score',
            state: 'complete',
            position: '第 2 页表 2',
            computed: '30',
            items: [
              { cell: 'C2', row: 2, item: '合成指标甲', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '有合成台账佐证', citations: [makeCitation(fileB, '指标甲10分', '第 2 页 C2', 'C2')] },
              { cell: 'C3', row: 3, item: '合成指标乙', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '有合成台账佐证', citations: [makeCitation(fileB, '指标乙10分', '第 2 页 C3', 'C3')] },
              { cell: 'C4', row: 4, item: '合成指标丙', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '有合成台账佐证', citations: [makeCitation(fileB, '指标丙10分', '第 2 页 C4', 'C4')] },
            ],
          },
        ],
      },
    }),

    // FS3-C: All tables complete, 5/5 reviewed, pending_tables: 0, no pending lines -> submittable
    'fs-table-complete': buildAuditPayload('fs-table-complete', {
      title: '合成全部表格核验完成报告',
      status: 'completed',
      results: makePassResults(),
      completedPoints: points.length,
      ruleComplete: true,
      tableState: 'complete',
      table_review: {
        state: 'complete',
        total_items: 5,
        total_items_known: true,
        reviewed_items: 5,
        pending_tables: 0,
        tables: [
          {
            file_id: fileB.id,
            id: 'tbl-c-1',
            name: '合成完整评分表',
            kind: 'score',
            state: 'complete',
            position: '第 1 页表 1',
            computed: '50',
            items: [
              { cell: 'C2', row: 2, item: '合成完整项 1', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '佐证完整', citations: [makeCitation(fileB, '完整项1', '第 1 页 C2', 'C2')] },
              { cell: 'C3', row: 3, item: '合成完整项 2', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '佐证完整', citations: [makeCitation(fileB, '完整项2', '第 1 页 C3', 'C3')] },
              { cell: 'C4', row: 4, item: '合成完整项 3', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '佐证完整', citations: [makeCitation(fileB, '完整项3', '第 1 页 C4', 'C4')] },
              { cell: 'C5', row: 5, item: '合成完整项 4', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '佐证完整', citations: [makeCitation(fileB, '完整项4', '第 1 页 C5', 'C5')] },
              { cell: 'C6', row: 6, item: '合成完整项 5', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '佐证完整', citations: [makeCitation(fileB, '完整项5', '第 1 页 C6', 'C6')] },
            ],
          },
        ],
      },
    }),

    // FS3-D: All tables state='complete' and pending_tables=0, but 1 row has pending=true -> still blocks submit
    'fs-table-row-pending-only': buildAuditPayload('fs-table-row-pending-only', {
      title: '合成仅行级待核阻断送审报告',
      status: 'completed',
      results: makePassResults(),
      completedPoints: points.length,
      ruleComplete: true,
      tableState: 'complete',
      table_review: {
        state: 'complete',
        total_items: 2,
        total_items_known: true,
        reviewed_items: 1,
        pending_tables: 0,
        tables: [
          {
            file_id: fileB.id,
            id: 'tbl-d-1',
            name: '合成行级待核评分表',
            kind: 'score',
            state: 'complete',
            position: '第 1 页表 1',
            computed: '18',
            items: [
              { cell: 'C2', row: 2, item: '合成已核项', actual: '10', limit: '10', level: '甲', level_source: 'derived', judgment: 'support', reason: '佐证完整', citations: [makeCitation(fileB, '已核项', '第 1 页 C2', 'C2')] },
              { cell: 'C3', row: 3, item: '合成单行待核项', actual: '8', limit: '10', level: '乙', level_source: 'derived', pending: true, judgment: 'support', reason: '该行跨页待复核', citations: [makeCitation(fileB, '单行待核', '第 1 页 C3', 'C3')] },
            ],
          },
        ],
      },
    }),
  }

  page.on('pageerror', (e) => pageErrors.push(e.message || String(e)))
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      const txt = msg.text()
      // Ignore intentional HTTP 503 (FS1 retry) and HTTP 409 (FS1 conflict refresh) errors.
      if (!txt.includes('503') && !txt.includes('409')) consoleErrors.push(txt)
    }
  })

  await page.addInitScript(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-fs-session'))

  await page.route(base + '/api/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const apiPath = url.pathname.split('/api/')[1] || ''
    const ok = (data, status = 200) => route.fulfill({ status, json: { code: 0, data } })
    const list = (items) => ok({ items, total: items.length, page: 1, page_size: 100 })

    if (apiPath === 'tags' || apiPath === 'rules/mandatory' || apiPath.startsWith('rule-versions')) {
      forbiddenRuleLibCalls.push(apiPath)
      return list([])
    }

    // Strictly whitelisted write endpoints for FS1 & FS2
    if (req.method() === 'POST' && apiPath === 'audits/fs-draft/resume') {
      const raw = req.postData() || ''
      let parsed = null
      try {
        parsed = raw ? JSON.parse(raw) : null
      } catch {
        parsed = raw
      }
      const key = req.headers()['idempotency-key'] || ''
      fs1ResumeCalls.push({ bodyRaw: raw, bodyJson: parsed, idempotencyKey: key })
      if (fs1ResumeCalls.length === 1) {
        return route.fulfill({ status: 503, json: { code: 'service_unavailable', message: '合成瞬时不可用，请重试' } })
      }
      return ok({ audit_id: 'fs-resumed-3', operation_id: 'op-fs-3', idempotent_replay: false }, 202)
    }

    if (req.method() === 'POST' && apiPath === 'audits/fs-draft-replay/resume') {
      const raw = req.postData() || ''
      let parsed = null
      try {
        parsed = raw ? JSON.parse(raw) : null
      } catch {
        parsed = raw
      }
      const key = req.headers()['idempotency-key'] || ''
      fs1ReplayCalls.push({ bodyRaw: raw, bodyJson: parsed, idempotencyKey: key })
      return ok({ audit_id: 'fs-replayed-4', operation_id: 'op-fs-4', idempotent_replay: true }, 200)
    }

    if (req.method() === 'POST' && apiPath === 'audits/fs-conflict/resume') {
      const raw = req.postData() || ''
      let parsed = null
      try {
        parsed = raw ? JSON.parse(raw) : null
      } catch {
        parsed = raw
      }
      const key = req.headers()['idempotency-key'] || ''
      fs1ConflictResumeCalls.push({ bodyRaw: raw, bodyJson: parsed, idempotencyKey: key })
      if (fs1ConflictResumeCalls.length >= 2) {
        fs1ConflictStage = 1
      }
      return route.fulfill({
        status: 409,
        json: { code: 'conflict', message: '续跑状态已变更，正在刷新最新记录' },
      })
    }

    if (req.method() === 'POST' && apiPath === 'audits/fs-legacy-points/retry') {
      const raw = req.postData() || ''
      let parsed = null
      try {
        parsed = raw ? JSON.parse(raw) : null
      } catch {
        parsed = raw
      }
      const key = req.headers()['idempotency-key'] || ''
      fs2RetryCalls.push({ bodyRaw: raw, bodyJson: parsed, idempotencyKey: key })
      return ok({ audit_id: 'fs-legacy-retried', operation_id: 'op-fs-legacy-retry', idempotent_replay: false }, 202)
    }

    if (req.method() !== 'GET') {
      unexpectedWrites.push(`${req.method()} ${apiPath}`)
      return route.fulfill({ status: 403, json: { code: 'forbidden', message: 'unexpected write' } })
    }

    if (apiPath === 'auth/me') return ok(user)
    if (apiPath === 'models') return list([model])
    if (apiPath === 'approval-projects') {
      return list([{ id: 'proj-fs-1', name: '合成正式维保项目', formal: true, manager_name: '合成审批经理' }])
    }
    if (apiPath === 'approvals') return list([])
    if (apiPath === 'operations') return list([])

    if (apiPath.startsWith('approval-source/audit/')) {
      const targetId = apiPath.slice('approval-source/audit/'.length)
      if (
        targetId === 'fs-table-unknown' ||
        targetId === 'fs-table-known-pending' ||
        targetId === 'fs-table-complete' ||
        targetId === 'fs-table-row-pending-only'
      ) {
        return ok({ has_approval: false, can_submit: true, project_id: 'proj-fs-1' })
      }
      return ok({ has_approval: false, can_submit: false })
    }

    if (/^audits\/[^/]+\/lineage$/.test(apiPath)) return ok([])

    const progressMatch = apiPath.match(/^audits\/([^/]+)\/progress$/)
    if (progressMatch) {
      const target = auditFixtures[progressMatch[1]]
      if (target) {
        return ok({
          status: target.status,
          stage: target.status === 'running' ? 'point_review' : 'completed',
          stage_label: target.status === 'running' ? '逐条原文核验' : '已完成',
          percent: target.status === 'running' ? 50 : 100,
          done_points: 3,
          total_points: points.length,
          updated_at: now,
          poll_after_ms: 800,
          results_version: target.results_version ?? 1,
          remaining_points: target.remaining_points ?? 0,
          pending_tables: target.pending_tables ?? 0,
          point_states: target.point_states,
        })
      }
    }

    if (apiPath === 'audits/fs-conflict') {
      fs1ConflictDetailCalls++
      if (fs1ConflictStage === 0) {
        return ok(buildAuditPayload('fs-conflict', {
          title: '合成并发冲突续跑草稿',
          status: 'partial_success',
          operation_id: 'op-fs-conflict-1',
          results: makePartialResults(),
          completedPoints: 3,
          ruleComplete: false,
          can_resume_in_place: true,
          current_attempt_id: 'fs-conflict',
          resume_root_id: 'fs-conflict',
          remaining_points: 2,
          pending_tables: 0,
        }))
      }
      return ok(buildAuditPayload('fs-conflict', {
        title: '合成并发冲突续跑草稿',
        status: 'partial_success',
        operation_id: 'op-fs-conflict-1',
        results: makePartialResults(),
        completedPoints: 3,
        ruleComplete: false,
        can_resume_in_place: false,
        resume_block_reason: '已有新的续跑任务，请前往最新尝试查看。',
        current_attempt_id: 'fs-conflict-latest',
        resume_root_id: 'fs-conflict',
        remaining_points: 2,
        pending_tables: 0,
        resume_attempts: [
          {
            audit_id: 'fs-conflict',
            operation_id: 'op-fs-conflict-1',
            status: 'partial_success',
            created_at: '2026-12-22T02:15:00Z',
            finished_at: '2026-12-22T02:16:00Z',
            remaining_points: 2,
            pending_tables: 0,
          },
          {
            audit_id: 'fs-conflict-latest',
            operation_id: 'op-fs-conflict-latest',
            status: 'running',
            created_at: '2026-12-22T02:17:00Z',
            finished_at: null,
            remaining_points: 2,
            pending_tables: 0,
          },
        ],
      }))
    }

    const detailMatch = apiPath.match(/^audits\/([^/]+)$/)
    if (detailMatch && auditFixtures[detailMatch[1]]) {
      return ok(auditFixtures[detailMatch[1]])
    }

    return list([])
  })

  await page.setViewportSize({ width: 1440, height: 900 })

  // =========================================================================
  // FS1: can_resume_in_place=true + POST /audits/{id}/resume + confirm modal
  //      + idempotency key reuse on 503 retry + replay navigation + attempts timeline
  // =========================================================================
  await page.goto(base + '/audits/fs-draft')
  const resumePanel = page.locator('[data-resume-panel]')
  const resumeBar = page.locator('[data-resume-in-place-bar]')
  const resumeBtn = page.locator('[data-resume-in-place]')
  await resumePanel.waitFor()
  await resumeBtn.waitFor()

  const resumeBarText = await resumeBar.innerText()
  check(
    await resumeBtn.isVisible() &&
    resumeBarText.includes('剩余 3 条规则') &&
    resumeBarText.includes('待核 1 张表') &&
    resumeBarText.includes('合成核验模型甲') &&
    resumeBarText.includes('保留原报告') &&
    resumeBarText.includes('不自动送审'),
    'FS1: resumable draft renders [data-resume-in-place] with remaining counts, model label, and safety guarantees',
  )
  check(
    await page.locator('[data-resume-block-reason]').count() === 0,
    'FS1: resumable draft does not show block reason',
  )
  check(
    await page.locator('[data-resume-full-text]').count() === 0 &&
    await page.getByRole('button', { name: '局部重跑未完成项' }).count() === 0 &&
    await page.locator('[data-overview-retry-incomplete]').count() === 0,
    'FS1: can_resume_in_place=true deduplicates [data-resume-full-text], header 局部重跑未完成项, and [data-overview-retry-incomplete]',
  )

  // Verify explicit per-point checkbox retry in 逐点核验明细 remains compatible even when can_resume_in_place=true
  await page.locator('[data-view-tab="results"]').click()
  check(
    await page.locator('[data-result-point][data-point-id="fp-3"] input.point-select-checkbox').isVisible(),
    'FS1: explicit per-point checkbox rerun in 逐点核验明细 stays available when can_resume_in_place=true',
  )
  await page.locator('[data-view-tab="overview"]').click()

  const attemptsDetails = page.locator('[data-resume-attempts]')
  await attemptsDetails.locator('summary').click()
  const attemptRows = attemptsDetails.locator('[data-resume-attempt]')
  check(await attemptRows.count() === 3, 'FS1: resume_attempts renders 3 chronological attempt rows (incl. deleted)')

  const row0 = attemptRows.nth(0)
  const row1 = attemptRows.nth(1)
  const row2 = attemptRows.nth(2)
  const row0Text = await row0.innerText()
  const row1Text = await row1.innerText()
  const row2Text = await row2.innerText()
  check(
    (await row0.getAttribute('data-attempt-audit-id')) === 'fs-attempt-0' &&
    row0Text.includes('#1') &&
    await row0.locator('[data-attempt-deleted="true"]').isVisible() &&
    (await row0.locator('[data-attempt-deleted="true"]').innerText()).includes('已删除') &&
    await row0.locator('[data-resume-attempt-link]').count() === 0,
    'FS1: deleted attempt #1 renders [data-attempt-deleted="true"] 已删除 and is not clickable',
  )
  check(
    (await row1.getAttribute('data-attempt-audit-id')) === 'fs-attempt-1' &&
    row1Text.includes('#2') &&
    row1Text.includes('失败') &&
    row1Text.includes('剩余 6 条规则') &&
    row1Text.includes('待核 1 张表') &&
    await row1.locator('[data-resume-attempt-link]').isVisible(),
    'FS1: attempt #2 shows chronological order, failed status, gap counts, and navigation link',
  )
  check(
    (await row2.getAttribute('data-attempt-audit-id')) === 'fs-draft' &&
    row2Text.includes('#3') &&
    (row2Text.includes('当前 · 最新') || row2Text.includes('当前尝试')) &&
    row2Text.includes('剩余 3 条规则') &&
    row2Text.includes('待核 1 张表') &&
    await row2.locator('[data-resume-attempt-link]').count() === 0,
    'FS1: attempt #3 is marked as current/latest attempt without self-navigation link',
  )
  await checkDesktopFit('FS1-draft-attempts-expanded')

  // Verify old attempt navigation link opens historical attempt fs-attempt-1:
  // forbids branching resume, deduplicates retry buttons, shows historical bar + goto-current-attempt,
  // marks deleted attempt non-clickable and latest attempt with [data-attempt-is-latest="true"]
  await row1.locator('[data-resume-attempt-link]').click()
  await page.waitForURL((u) => u.pathname === '/audits/fs-attempt-1')
  const historicalBar = page.locator('[data-resume-historical-bar]')
  const gotoCurrentBtn = page.locator('[data-goto-current-attempt]')
  await historicalBar.waitFor()
  await gotoCurrentBtn.waitFor()
  check(
    await page.locator('[data-resume-in-place]').count() === 0 &&
    await page.locator('[data-resume-full-text]').count() === 0 &&
    await page.getByRole('button', { name: '局部重跑未完成项' }).count() === 0 &&
    await page.locator('[data-overview-retry-incomplete]').count() === 0 &&
    (await page.locator('[data-resume-block-reason]').innerText()).includes('已有更新的续跑尝试记录'),
    'FS1: historical attempt forbids branching resume, deduplicates retry entries, and displays [data-resume-block-reason]',
  )
  await page.locator('[data-resume-attempts] summary').click()
  const histRows = page.locator('[data-resume-attempts] [data-resume-attempt]')
  check(
    await histRows.nth(0).locator('[data-attempt-deleted="true"]').isVisible() &&
    await histRows.nth(0).locator('[data-resume-attempt-link]').count() === 0 &&
    await histRows.nth(2).locator('[data-resume-attempt-link][data-attempt-is-latest="true"]').isVisible() &&
    (await histRows.nth(2).locator('[data-resume-attempt-link][data-attempt-is-latest="true"]').innerText()).includes('前往最新尝试'),
    'FS1: historical attempt table marks deleted attempt [data-attempt-deleted="true"] and latest attempt [data-attempt-is-latest="true"]',
  )
  await checkDesktopFit('FS1-historical-attempt')

  // Click [data-goto-current-attempt] -> jumps directly back to latest attempt /audits/fs-draft
  await gotoCurrentBtn.click()
  await page.waitForURL((u) => u.pathname === '/audits/fs-draft')
  await resumeBtn.waitFor()
  check(
    new URL(page.url()).pathname === '/audits/fs-draft' && await resumeBtn.isVisible(),
    'FS1: clicking [data-goto-current-attempt] navigates from historical attempt to current_attempt_id /audits/fs-draft',
  )

  // Click [data-resume-in-place] -> verify confirm dialog copy -> cancel -> assert zero POST
  await resumeBtn.click()
  const confirmBox = page.locator('.el-message-box')
  await confirmBox.waitFor({ state: 'visible' })
  const confirmText = await confirmBox.innerText()
  check(
    confirmText.includes('原配置') &&
    confirmText.includes('模型') &&
    confirmText.includes('合成核验模型甲') &&
    (confirmText.includes('保留原报告') || confirmText.includes('原报告快照完整保留')) &&
    (confirmText.includes('不自动送审') || confirmText.includes('不会自动送审')),
    'FS1: resume confirmation modal warns about original-config model call, retaining original report, and no auto-submit',
  )
  await confirmBox.getByRole('button', { name: '取消' }).click()
  await confirmBox.waitFor({ state: 'hidden' })
  await page.waitForTimeout(120)
  check(fs1ResumeCalls.length === 0, 'FS1: cancelling resume modal sends zero POST requests')

  // Confirm -> first POST returns HTTP 503 -> verify body {} & non-empty Idempotency-Key
  await resumeBtn.click()
  await confirmBox.waitFor({ state: 'visible' })
  await confirmBox.locator('.el-message-box__btns .el-button--primary').click()
  await confirmBox.waitFor({ state: 'hidden' })

  const waitFirstCallDeadline = Date.now() + 4000
  while (fs1ResumeCalls.length < 1 && Date.now() < waitFirstCallDeadline) {
    await page.waitForTimeout(40)
  }
  await page.locator('[data-resume-in-place]:not([disabled])').waitFor()
  check(
    fs1ResumeCalls.length === 1 &&
    fs1ResumeCalls[0].bodyJson !== null &&
    typeof fs1ResumeCalls[0].bodyJson === 'object' &&
    !Array.isArray(fs1ResumeCalls[0].bodyJson) &&
    Object.keys(fs1ResumeCalls[0].bodyJson).length === 0 &&
    fs1ResumeCalls[0].idempotencyKey.length > 0,
    `FS1: first POST /api/audits/fs-draft/resume sent {} with non-empty Idempotency-Key (${fs1ResumeCalls[0]?.idempotencyKey || 'missing'})`,
  )
  check(
    new URL(page.url()).pathname === '/audits/fs-draft',
    'FS1: transient HTTP 503 keeps user on /audits/fs-draft for safe retry',
  )

  // Retry click & confirm -> assert IDENTICAL Idempotency-Key reused -> navigates to /audits/fs-resumed-3
  await resumeBtn.click()
  await confirmBox.waitFor({ state: 'visible' })
  await confirmBox.locator('.el-message-box__btns .el-button--primary').click()
  await page.waitForURL((u) => u.pathname === '/audits/fs-resumed-3')
  await page.locator('[data-applied-rules-panel]').waitFor()

  check(
    fs1ResumeCalls.length === 2 &&
    fs1ResumeCalls[1].bodyJson !== null &&
    typeof fs1ResumeCalls[1].bodyJson === 'object' &&
    Object.keys(fs1ResumeCalls[1].bodyJson).length === 0 &&
    fs1ResumeCalls[1].idempotencyKey === fs1ResumeCalls[0].idempotencyKey,
    'FS1: retry after HTTP 503 reused the exact same Idempotency-Key and sent {}',
  )
  check(
    (await page.locator('body').innerText()).includes('合成续跑第 3 次任务报告') &&
    await page.locator('[data-resume-in-place]').count() === 0,
    'FS1: page navigated to /audits/fs-resumed-3 and hid resume action while running',
  )
  await checkDesktopFit('FS1-resumed-3')

  // Verify original draft report /audits/fs-draft remains preserved and accessible
  await page.goto(base + '/audits/fs-draft')
  await resumeBtn.waitFor()
  check(
    (await page.locator('body').innerText()).includes('合成原位续跑草稿报告'),
    'FS1: original draft report /audits/fs-draft remains preserved and accessible',
  )

  // Verify idempotent_replay: true also navigates cleanly to target audit
  await page.goto(base + '/audits/fs-draft-replay')
  await resumeBtn.waitFor()
  await resumeBtn.click()
  await confirmBox.waitFor({ state: 'visible' })
  await confirmBox.locator('.el-message-box__btns .el-button--primary').click()
  await page.waitForURL((u) => u.pathname === '/audits/fs-replayed-4')
  await page.locator('[data-applied-rules-panel]').waitFor()
  check(
    fs1ReplayCalls.length === 1 &&
    fs1ReplayCalls[0].bodyJson !== null &&
    typeof fs1ReplayCalls[0].bodyJson === 'object' &&
    Object.keys(fs1ReplayCalls[0].bodyJson).length === 0 &&
    fs1ReplayCalls[0].idempotencyKey.length > 0 &&
    (await page.locator('body').innerText()).includes('合成幂等重放目标报告'),
    'FS1: idempotent_replay=true response navigates cleanly to target report /audits/fs-replayed-4',
  )

  // Verify HTTP 409 on POST /audits/{id}/resume clears cached Idempotency-Key and auto-refreshes GET /audits/{id}
  await page.goto(base + '/audits/fs-conflict')
  await resumeBtn.waitFor()
  const detailCallsBefore409 = fs1ConflictDetailCalls
  await resumeBtn.click()
  await confirmBox.waitFor({ state: 'visible' })
  await confirmBox.locator('.el-message-box__btns .el-button--primary').click()
  await confirmBox.waitFor({ state: 'hidden' })

  const wait409Refresh1 = Date.now() + 4000
  while (fs1ConflictDetailCalls < detailCallsBefore409 + 1 && Date.now() < wait409Refresh1) {
    await page.waitForTimeout(40)
  }
  await page.locator('[data-resume-in-place]:not([disabled])').waitFor()
  check(
    fs1ConflictResumeCalls.length === 1 &&
    fs1ConflictDetailCalls >= detailCallsBefore409 + 1,
    `FS1: HTTP 409 on resume auto-refreshed GET /audits/fs-conflict (${detailCallsBefore409} -> ${fs1ConflictDetailCalls})`,
  )

  // Click resume a second time after 409 -> MUST generate a fresh Idempotency-Key and refresh into historical state!
  const detailCallsBeforeSecond409 = fs1ConflictDetailCalls
  await resumeBtn.click()
  await confirmBox.waitFor({ state: 'visible' })
  await confirmBox.locator('.el-message-box__btns .el-button--primary').click()
  await confirmBox.waitFor({ state: 'hidden' })
  await page.locator('[data-resume-historical-bar]').waitFor()

  check(
    fs1ConflictResumeCalls.length === 2 &&
    fs1ConflictResumeCalls[1].idempotencyKey.length > 0 &&
    fs1ConflictResumeCalls[1].idempotencyKey !== fs1ConflictResumeCalls[0].idempotencyKey &&
    fs1ConflictDetailCalls >= detailCallsBeforeSecond409 + 1 &&
    await page.locator('[data-resume-in-place]').count() === 0 &&
    await page.locator('[data-goto-current-attempt]').isVisible(),
    'FS1: HTTP 409 cleared Idempotency-Key cache (fresh key generated) and refreshed page into historical state',
  )

  // =========================================================================
  // FS2: First-try single-attempt hide, blocked resume reason & legacy compatibility
  // =========================================================================
  // FS2-A0: First-try single completed report (1 attempt = current completed) hides [data-resume-attempts] & [data-resume-panel]
  await page.goto(base + '/audits/fs-first-try-ok')
  await page.locator('[data-audit-coverage]').waitFor()
  check(
    await page.locator('[data-resume-attempts]').count() === 0 &&
    await page.locator('[data-resume-panel]').count() === 0,
    'FS2: first-try single completed report omits [data-resume-attempts] and empty [data-resume-panel]',
  )
  await checkDesktopFit('FS2-first-try-ok')
  // FS2-A1: Legacy report without can_resume_in_place / resume_attempts keeps [data-resume-full-text]
  await page.goto(base + '/audits/fs-legacy-full')
  await page.locator('[data-audit-coverage]').waitFor()
  const legacyFullBtn = page.locator('[data-resume-full-text]')
  check(
    await page.locator('[data-resume-panel]').count() === 0 &&
    await legacyFullBtn.isVisible(),
    'FS2: legacy report without resume fields omits [data-resume-panel] and keeps [data-resume-full-text]',
  )
  await legacyFullBtn.click()
  await confirmBox.waitFor({ state: 'visible' })
  check(
    (await confirmBox.innerText()).includes('不自动送审'),
    'FS2: legacy [data-resume-full-text] opens self-check confirm modal',
  )
  await confirmBox.getByRole('button', { name: '取消' }).click()
  await confirmBox.waitFor({ state: 'hidden' })
  await checkDesktopFit('FS2-legacy-full')

  // FS2-A2: Legacy report per-point checkbox retry in 逐点核验明细 stays intact
  await page.goto(base + '/audits/fs-legacy-points')
  await page.locator('[data-audit-coverage]').waitFor()
  check(
    await page.locator('[data-resume-panel]').count() === 0,
    'FS2: legacy per-point report omits [data-resume-panel]',
  )
  await page.locator('[data-view-tab="results"]').click()
  const pointCheckbox = page.locator('[data-result-point][data-point-id="fp-3"] input.point-select-checkbox')
  await pointCheckbox.waitFor()
  await pointCheckbox.check()
  const rerunSelectedBtn = page.getByRole('button', { name: /重跑已勾选审核点/ })
  await rerunSelectedBtn.waitFor()
  await rerunSelectedBtn.click()
  await page.waitForURL((u) => u.pathname === '/audits/fs-legacy-retried')
  check(
    fs2RetryCalls.length === 1 &&
    Array.isArray(fs2RetryCalls[0].bodyJson?.point_ids) &&
    fs2RetryCalls[0].bodyJson.point_ids.length === 1 &&
    fs2RetryCalls[0].bodyJson.point_ids[0] === 'fp-3',
    'FS2: explicit per-point checkbox rerun in 逐点核验明细 sends POST /retry with selected point_ids',
  )

  // FS2-B: can_resume_in_place=false with resume_block_reason
  await page.goto(base + '/audits/fs-blocked')
  await resumePanel.waitFor()
  const blockedEl = page.locator('[data-resume-block-reason]')
  await blockedEl.waitFor()
  check(
    await page.locator('[data-resume-in-place]').count() === 0 &&
    await page.locator('[data-resume-in-place-bar]').count() === 0 &&
    (await blockedEl.innerText()).includes('源快照文件已发生版本变更，当前不支持原位续跑，请重新发起审核。'),
    'FS2: can_resume_in_place=false hides [data-resume-in-place] and displays [data-resume-block-reason]',
  )
  await checkDesktopFit('FS2-blocked')

  // =========================================================================
  // FS3: Score table pending display & approval submit blocking (incl. 12:06 row-level pending=true)
  // =========================================================================
  // Sub-case A: total_items_known=false + pending_tables=1 + row-level pending=true (with judgment='support')
  await page.goto(base + '/audits/fs-table-unknown')
  const scorePanel = page.locator('[data-score-panel]')
  await scorePanel.waitFor()
  await page.locator('[data-approval-submit-blocked]').waitFor()

  const progressA = await scorePanel.locator('[data-table-review-progress]').innerText()
  check(
    progressA.includes('已核对佐证 4 项') && !progressA.includes('4 / 4'),
    `FS3-A: total_items_known=false shows 已核对佐证 4 项 without false 4 / 4 denominator (actual: ${progressA})`,
  )
  const alertA = await scorePanel.locator('[data-table-pending-alert]').innerText()
  check(
    alertA.includes('待核 1 张表'),
    `FS3-A: [data-table-pending-alert] explicitly shows 待核 1 张表 (actual: ${alertA})`,
  )

  await scorePanel.locator(':scope > summary').click()
  const linesA = scorePanel.locator('[data-score-line]')
  check(await linesA.count() === 2, 'FS3-A: expanded score panel renders 2 score lines')

  const pendingRowA = scorePanel.locator('[data-score-line-pending="true"]')
  check(await pendingRowA.count() === 1, 'FS3-A: row 2 carries [data-score-line-pending="true"]')
  const pendingBadgeA = pendingRowA.locator('[data-score-line-pending-badge]')
  const pendingRowTextA = await pendingRowA.innerText()
  check(
    await pendingBadgeA.isVisible() &&
    (await pendingBadgeA.innerText()).includes('待核') &&
    pendingRowTextA.includes('待核') &&
    pendingRowTextA.includes('该行跨页合并需核对原表') &&
    !pendingRowTextA.includes('有佐证'),
    'FS3-A: pending=true row renders 待核 + reason and NEVER renders 有佐证 even when judgment=support',
  )
  check(
    (await linesA.first().innerText()).includes('有佐证'),
    'FS3-A: normal row 1 still displays 有佐证',
  )

  // Check "只看差异和疑点" filter keeps pending=true row and filters out normal support row
  await scorePanel.getByText('只看差异和疑点').click()
  check(
    await linesA.count() === 1 &&
    await scorePanel.locator('[data-score-line-pending="true"]').count() === 1 &&
    (await linesA.first().innerText()).includes('该行跨页合并需核对原表'),
    'FS3-A: 只看差异和疑点 filter retains pending=true row and hides normal support row',
  )

  // ApprovalSourceCard must block submission despite approval-source returning can_submit: true
  check(
    await page.locator('[data-approval-submit-blocked]').isVisible() &&
    await page.locator('[data-approval-submit-form]').count() === 0 &&
    await page.locator('[data-submit-for-approval]').count() === 0,
    'FS3-A: ApprovalSourceCard shows [data-approval-submit-blocked] and hides submit form/button even when can_submit=true',
  )
  check(
    await page.locator('[data-score-review-note]').isVisible() &&
    await page.locator('[data-no-issues-state]').count() === 0,
    'FS3-A: [data-score-review-note] human review alert stays visible and [data-no-issues-state] is absent',
  )
  const coverageTextA = await page.locator('[data-audit-coverage]').innerText()
  check(
    coverageTextA.includes('表格核验待补充') || coverageTextA.includes('核验未完成'),
    'FS3-A: [data-audit-coverage] does not falsely report complete when tables are pending',
  )
  await checkDesktopFit('FS3-A-unknown-denominator-pending-row')

  // Sub-case B: total_items_known=true + pending_tables=1 + reviewed_items=3, total_items=5
  await page.goto(base + '/audits/fs-table-known-pending')
  await scorePanel.waitFor()
  await page.locator('[data-approval-submit-blocked]').waitFor()

  const progressB = await scorePanel.locator('[data-table-review-progress]').innerText()
  const alertB = await scorePanel.locator('[data-table-pending-alert]').innerText()
  check(
    progressB.includes('已核对佐证 3 / 5 项'),
    `FS3-B: total_items_known=true renders 已核对佐证 3 / 5 项 (actual: ${progressB})`,
  )
  check(
    alertB.includes('待核 1 张表'),
    `FS3-B: [data-table-pending-alert] renders 待核 1 张表 (actual: ${alertB})`,
  )
  check(
    await page.locator('[data-approval-submit-blocked]').isVisible() &&
    await page.locator('[data-approval-submit-form]').count() === 0 &&
    await page.locator('[data-submit-for-approval]').count() === 0 &&
    await page.locator('[data-no-issues-state]').count() === 0,
    'FS3-B: ApprovalSourceCard blocks submit form/button and suppresses [data-no-issues-state]',
  )
  await checkDesktopFit('FS3-B-known-denominator-pending')

  // Sub-case C: All tables complete (5 / 5, pending_tables: 0, no pending rows) -> normal submit available
  await page.goto(base + '/audits/fs-table-complete')
  await scorePanel.waitFor()
  await page.locator('[data-approval-submit-form]').waitFor()

  const progressC = await scorePanel.locator('[data-table-review-progress]').innerText()
  check(
    progressC.includes('已核对佐证 5 / 5 项'),
    `FS3-C: completed tables render 已核对佐证 5 / 5 项 (actual: ${progressC})`,
  )
  check(
    await scorePanel.locator('[data-table-pending-alert]').count() === 0 &&
    await page.locator('[data-approval-submit-blocked]').count() === 0 &&
    await page.locator('[data-approval-submit-form]').isVisible() &&
    await page.locator('[data-submit-for-approval]').isVisible(),
    'FS3-C: completed tables clear pending alert/block and restore approval submission form',
  )
  await checkDesktopFit('FS3-C-complete-submittable')

  // Sub-case D: All tables state='complete' and pending_tables=0, but 1 row has pending=true -> still blocks submit
  await page.goto(base + '/audits/fs-table-row-pending-only')
  await scorePanel.waitFor()
  await page.locator('[data-approval-submit-blocked]').waitFor()
  check(
    await scorePanel.locator('[data-table-pending-alert]').isVisible() &&
    await page.locator('[data-approval-submit-blocked]').isVisible() &&
    await page.locator('[data-approval-submit-form]').count() === 0 &&
    await page.locator('[data-no-issues-state]').count() === 0,
    'FS3-D: row-level pending=true alone still shows pending alert, blocks approval submit, and suppresses [data-no-issues-state]',
  )
  await checkDesktopFit('FS3-D-row-pending-only')

  // =========================================================================
  // FS4: Global Desktop Health Checks
  // =========================================================================
  check(pageErrors.length === 0, `FS4: no uncaught pageerror (${pageErrors.join('; ')})`)
  check(consoleErrors.length === 0, `FS4: no console.error (${consoleErrors.join('; ')})`)
  check(unexpectedWrites.length === 0, `FS4: no unexpected write requests (${unexpectedWrites.join('; ')})`)
  check(forbiddenRuleLibCalls.length === 0, `FS4: zero rule-library lookups (${forbiddenRuleLibCalls.join('; ')})`)

  return checks
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runPC('frontend_fast_safe', testFastSafe).catch((err) => {
    console.error('FAIL: frontend_fast_safe:', err?.stack || err)
    process.exitCode = 1
  })
}
