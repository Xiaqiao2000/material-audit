// Synthetic PC browser regression tests for evidence-group review (`EVIDENCE-1221`).
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage (standalone CLI - builds frontend into a temporary directory, serves on
// an ephemeral 127.0.0.1 port, launches isolated headless Chromium, and cleans up):
//   node tests/frontend_evidence_groups.mjs
//
// Or invoke programmatically with an existing Playwright page and local URL:
//   import testEvidenceGroups from './tests/frontend_evidence_groups.mjs'
//   const checks = await testEvidenceGroups(page, baseUrl)

import { execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from 'node:fs'
import http from 'node:http'
import { createRequire } from 'node:module'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

export default async function testEvidenceGroups(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const now = '2026-12-21T06:40:00Z'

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
    id: 'qa-eg-user',
    role: 'user',
    username: 'qa_eg',
    display_name: '合成验收测试员',
    status: 'active',
  }
  const model = {
    id: 'eg-model-1',
    name: '合成文本模型',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-eg-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 1,
    max_concurrency: 1,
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
    pages: 4,
    purpose: 'delivery',
  })

  const fileA = makeFile('eg-file-a', '合成巡检记录.docx')
  const fileB = makeFile('eg-file-b', '合成整改回执.pdf')
  const syntheticPoints = [
    {
      id: 'eg-pt-1', code: 'EG-01', title: '巡检频次核验', category: '交付核对',
      rule_type: 'mandatory', severity: 'normal', standard: '按月完成巡检并归档',
      contract_basis: '', requires_contract_basis: false, suggestion: '补齐巡检记录',
    },
    {
      id: 'eg-pt-2', code: 'EG-02', title: '签字完整核验', category: '交付核对',
      rule_type: 'mandatory', severity: 'normal', standard: '关键表单需签字确认',
      contract_basis: '', requires_contract_basis: false, suggestion: '补齐签字页',
    },
  ]

  function makeResults(overrides = []) {
    return syntheticPoints.map((pt, idx) => ({
      ...pt,
      point_id: pt.id,
      verdict: 'pass',
      method: 'ai',
      reason: `合成结论 ${idx + 1}`,
      suggestion: '',
      citations: [],
      ...(overrides[idx] || {}),
    }))
  }

  function makeCoverageFiles(totalSegs = 12) {
    const first = Math.floor(totalSegs / 2)
    const second = totalSegs - first
    return [
      { id: fileA.id, name: fileA.name, contract: false, status: 'complete', total_segments: first, reviewed_segments: first },
      { id: fileB.id, name: fileB.name, contract: false, status: 'complete', total_segments: second, reviewed_segments: second },
    ]
  }

  function makeAuditDetail(id, opts = {}) {
    const totalSegments = opts.total_segments ?? 12
    const reviewedSegments = opts.reviewed_segments ?? totalSegments
    return {
      id,
      title: opts.title || id,
      mode: opts.mode || 'audit',
      review_stage: 'standard',
      notes: '',
      status: opts.status || 'completed',
      operation_id: 'op-' + id,
      parent_audit_id: opts.parent_audit_id || '',
      parent_audit: null,
      source_upload_operations: [],
      child_audits: [],
      created_at: now,
      finished_at: opts.status === 'running' ? null : now,
      auto_submit: false,
      strict_full_text: opts.strict_full_text ?? false,
      fast_full_text: opts.fast_full_text ?? false,
      can_strict_review: opts.can_strict_review ?? false,
      resume_full_text: opts.resume_full_text ?? false,
      model,
      materials: [fileA, fileB],
      contracts: [],
      rule_versions: [],
      points: syntheticPoints,
      summary: opts.summary || { total: 2, pass: 2 },
      results: opts.results || makeResults(),
      cross_findings: [],
      non_contract_items: [],
      table_review: opts.table_review,
      coverage: {
        state: opts.coverage_state || 'complete',
        total_segments: totalSegments,
        reviewed_segments: reviewedSegments,
        total_files: 2,
        reviewed_files: 2,
        table_state: opts.table_state,
        checkbox_state: opts.checkbox_state,
        checkbox_review: opts.checkbox_review,
        files: opts.coverage_files || makeCoverageFiles(totalSegments),
        rule_review: opts.rule_review,
      },
    }
  }

  const audits = {
    'eg-live-group': makeAuditDetail('eg-live-group', {
      title: '合成进行中证据分组审核',
      status: 'running',
      total_segments: 15,
      reviewed_segments: 15,
      rule_review: {
        state: 'running',
        review_unit: 'group',
        total_groups: 3,
        total_units: 15,
        total_points: 2,
        checked_pairs: 4,
        total_pairs: 6,
        synthesized_points: 0,
        synthesis_state: 'running',
      },
    }),
    'eg-live-unknown': makeAuditDetail('eg-live-unknown', {
      title: '合成进行中未知粒度审核',
      status: 'running',
      total_segments: 12,
      reviewed_segments: 12,
      rule_review: {
        state: 'complete',
        review_unit: 'future_v9',
        total_groups: 3,
        total_units: 12,
        total_points: 2,
        checked_pairs: 6,
        total_pairs: 6,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    }),
    'eg-group-complete': makeAuditDetail('eg-group-complete', {
      title: '合成证据分组完整报告',
      status: 'completed',
      total_segments: 12,
      reviewed_segments: 12,
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 3,
        total_units: 12,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 6,
        total_pairs: 6,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    }),
    'eg-group-missing-groups': makeAuditDetail('eg-group-missing-groups', {
      title: '合成证据分组缺少组数报告',
      status: 'completed',
      total_segments: 12,
      reviewed_segments: 12,
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 0,
        total_units: 12,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 6,
        total_pairs: 6,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    }),
    'eg-group-no-synth-frac': makeAuditDetail('eg-group-no-synth-frac', {
      title: '合成分组缺综合态且组数非整数报告',
      status: 'completed',
      total_segments: 12,
      reviewed_segments: 12,
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 1.5,
        total_units: 12,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 6,
        total_pairs: 6,
        synthesized_points: 2,
      },
    }),
    'eg-group-unsynthesized': makeAuditDetail('eg-group-unsynthesized', {
      title: '合成证据分组未综合完成报告',
      status: 'partial_success',
      total_segments: 12,
      reviewed_segments: 12,
      summary: { total: 2, pass: 1, incomplete: 1 },
      results: makeResults([{}, { verdict: 'incomplete', reason: '尚未完成综合', synthesis_incomplete: true, omitted_related: 5 }]),
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 3,
        total_units: 12,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 5,
        total_pairs: 6,
        synthesized_points: 1,
        synthesis_state: 'incomplete',
      },
    }),
    'eg-group-table-pending': makeAuditDetail('eg-group-table-pending', {
      title: '合成证据分组表格待核报告',
      status: 'completed',
      total_segments: 12,
      reviewed_segments: 12,
      table_state: 'pending',
      table_review: {
        state: 'pending',
        pending_tables: 1,
        tables: [{
          id: 'tbl-1', file_id: fileA.id, name: '合成评分表', state: 'pending',
          reason: '存在未映射数值列', pending: ['分值列待核'],
        }],
      },
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 3,
        total_units: 12,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 6,
        total_pairs: 6,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    }),
    'eg-group-checkbox-pending': makeAuditDetail('eg-group-checkbox-pending', {
      title: '合成证据分组复选框待核报告',
      status: 'completed',
      total_segments: 12,
      reviewed_segments: 12,
      checkbox_state: 'pending',
      checkbox_review: {
        version: 1, checked: 2, unchecked: 1, unknown: 1,
        pending_items: 1, pending_pages: [3], can_redetect: true,
      },
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 3,
        total_units: 12,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 6,
        total_pairs: 6,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    }),
    'eg-unknown-unit': makeAuditDetail('eg-unknown-unit', {
      title: '合成未知核验粒度报告',
      status: 'completed',
      total_segments: 12,
      reviewed_segments: 12,
      rule_review: {
        state: 'complete',
        review_unit: 'section',
        total_groups: 3,
        total_units: 12,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 6,
        total_pairs: 6,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    }),
    'eg-legacy-complete': makeAuditDetail('eg-legacy-complete', {
      title: '合成旧版逐片完整报告',
      status: 'completed',
      total_segments: 6,
      reviewed_segments: 6,
      rule_review: {
        state: 'complete',
        total_units: 6,
        total_points: 2,
        completed_points: 2,
        local_points: 0,
        checked_pairs: 12,
        total_pairs: 12,
        synthesized_points: 2,
        synthesis_state: 'complete',
      },
    }),
    // For Scenario 5: resume confirmation modals (group vs legacy)
    'eg-group-resume-modal': makeAuditDetail('eg-group-resume-modal', {
      title: '合成分组补跑确认测试报告',
      status: 'partial_success',
      strict_full_text: true,
      can_strict_review: true,
      total_segments: 12,
      reviewed_segments: 12,
      summary: { total: 2, pass: 1, incomplete: 1 },
      results: makeResults([{}, { verdict: 'incomplete', reason: '未完成', synthesis_incomplete: true }]),
      rule_review: {
        state: 'complete',
        review_unit: 'group',
        total_groups: 3,
        total_units: 12,
        total_points: 2,
        checked_pairs: 4,
        total_pairs: 6,
        synthesized_points: 1,
        synthesis_state: 'incomplete',
      },
    }),
    'eg-group-fast-upgrade': makeAuditDetail('eg-group-fast-upgrade', {
      title: '合成分组重新审核确认测试',
      status: 'completed',
      fast_full_text: true,
      can_strict_review: true,
      total_segments: 12,
      reviewed_segments: 12,
      rule_review: {
        state: 'screening',
        review_unit: 'group',
        total_groups: 3,
        total_units: 12,
        total_points: 2,
      },
    }),
    'eg-legacy-fast-upgrade': makeAuditDetail('eg-legacy-fast-upgrade', {
      title: '合成旧版初筛升级确认测试',
      status: 'completed',
      fast_full_text: true,
      can_strict_review: true,
      total_segments: 6,
      reviewed_segments: 6,
      rule_review: {
        state: 'screening',
        total_units: 6,
        total_points: 2,
      },
    }),
  }

  // Segmented synthesis is separate from the earlier rule × group receipts.
  const grouped = audits['eg-group-complete'].coverage.rule_review
  const sections = { synthesis_sections: 3, synthesis_sections_done: 3, synthesis_units: 12 }
  audits['eg-sections-ok'] = makeAuditDetail('eg-sections-ok', {
    results: makeResults([{ ...sections, synthesis_direct_units: 4 }]),
    rule_review: grouped,
  })
  audits['eg-sections-review'] = makeAuditDetail('eg-sections-review', {
    results: makeResults([{ ...sections, synthesis_direct_units: 3, synthesis_review_required: true },
      { synthesis_review_required: true }]),
    rule_review: grouped,
  })
  audits['eg-sections-incomplete'] = makeAuditDetail('eg-sections-incomplete', {
    status: 'partial_success',
    summary: { total: 2, incomplete: 2 },
    results: makeResults([
      { ...sections, synthesis_sections_done: 1, verdict: 'incomplete', diagnostic_code: 'section_receipt_invalid' },
      { ...sections, verdict: 'incomplete', diagnostic_code: 'section_final_too_large' },
    ]),
    rule_review: { ...grouped, synthesized_points: 0, synthesis_state: 'incomplete' },
  })
  audits['eg-sections-stale'] = makeAuditDetail('eg-sections-stale', {
    // A stale overall progress snapshot must not override an unfinished point.
    results: makeResults([{ ...sections, synthesis_sections_done: 0, diagnostic_code: 'section_context_too_small',
      synthesis_incomplete: true, method: 'rule', verdict: 'fail' }]),
    summary: { total: 2, fail: 1, pass: 1 },
    rule_review: grouped,
  })

  const liveProgress = {
    'eg-live-group': {
      type: 'audit',
      status: 'running',
      stage: 'verifying',
      stage_label: '核验中',
      review_unit: 'group',
      total_groups: 3,
      total_segments: 15,
      reviewed_segments: 15,
      total_files: 2,
      reviewed_files: 2,
      coverage_state: 'complete',
      rule_review_state: 'running',
      total_points: 2,
      done_points: 0,
      checked_pairs: 4,
      total_pairs: 6,
      synthesized_points: 0,
      synthesis_state: 'running',
      percent: 100,
      created_at: now,
      updated_at: now,
      server_time: now,
    },
    'eg-live-unknown': {
      type: 'audit',
      status: 'running',
      stage: 'synthesizing',
      stage_label: '综合中',
      review_unit: 'future_v9',
      total_groups: 3,
      total_segments: 12,
      reviewed_segments: 12,
      total_files: 2,
      reviewed_files: 2,
      coverage_state: 'complete',
      rule_review_state: 'complete',
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      synthesis_state: 'complete',
      percent: 100,
      created_at: now,
      updated_at: now,
      server_time: now,
    },
  }

  // Scenario 1: AI tasks for AITaskDrawer
  const aiTaskBase = {
    type: 'audit',
    created_at: now,
    updated_at: now,
    server_time: now,
    total_files: 2,
    reviewed_files: 2,
    total_segments: 12,
    reviewed_segments: 12,
    coverage_state: 'complete',
    rule_review_state: 'complete',
  }
  const syntheticAiTasks = [
    {
      ...aiTaskBase,
      id: 'eg-task-group-running',
      title: '合成任务-分组运行中',
      status: 'running',
      stage: 'verifying',
      rule_review_state: 'running',
      review_unit: 'group',
      total_groups: 3,
      total_points: 2,
      done_points: 0,
      checked_pairs: 4,
      total_pairs: 6,
      synthesized_points: 0,
      synthesis_state: 'running',
      percent: 65,
    },
    {
      ...aiTaskBase,
      id: 'eg-task-group-no-groups',
      title: '合成任务-分组缺组数封顶',
      status: 'running',
      stage: 'synthesizing',
      review_unit: 'group',
      total_groups: 0,
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      synthesis_state: 'complete',
      percent: 100,
    },
    {
      ...aiTaskBase,
      id: 'eg-task-group-no-synth-frac',
      title: '合成任务-分组缺综合态与小数分组',
      status: 'running',
      stage: 'synthesizing',
      review_unit: 'group',
      total_groups: 1.5,
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      percent: 100,
    },
    {
      ...aiTaskBase,
      id: 'eg-task-group-done-no-synth-frac',
      title: '合成任务-分组缺综合态已结束',
      status: 'completed',
      stage: 'finished',
      review_unit: 'group',
      total_groups: 1.5,
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      percent: 100,
      elapsed_ms: 6800,
    },
    {
      ...aiTaskBase,
      id: 'eg-task-unknown-running',
      title: '合成任务-未知粒度运行中',
      status: 'running',
      stage: 'synthesizing',
      review_unit: 'chapter',
      total_groups: 3,
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      synthesis_state: 'complete',
      percent: 100,
    },
    {
      ...aiTaskBase,
      id: 'eg-task-group-done-ok',
      title: '合成任务-分组已完成',
      status: 'completed',
      stage: 'finished',
      review_unit: 'group',
      total_groups: 3,
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      synthesis_state: 'complete',
      percent: 100,
      elapsed_ms: 8200,
    },
    {
      ...aiTaskBase,
      id: 'eg-task-group-done-missing',
      title: '合成任务-分组缺组数已结束',
      status: 'completed',
      stage: 'finished',
      review_unit: 'group',
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      synthesis_state: 'complete',
      percent: 100,
      elapsed_ms: 7100,
    },
    {
      ...aiTaskBase,
      id: 'eg-task-unknown-done',
      title: '合成任务-未知粒度已结束',
      status: 'completed',
      stage: 'finished',
      review_unit: 'chapter',
      total_groups: 3,
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      synthesis_state: 'complete',
      percent: 100,
      elapsed_ms: 6400,
    },
    {
      ...aiTaskBase,
      id: 'eg-task-legacy-done',
      title: '合成任务-旧版逐片已完成',
      status: 'completed',
      stage: 'finished',
      total_segments: 6,
      reviewed_segments: 6,
      total_files: 1,
      reviewed_files: 1,
      total_points: 2,
      done_points: 2,
      checked_pairs: 6,
      total_pairs: 6,
      synthesized_points: 2,
      synthesis_state: 'complete',
      percent: 100,
      elapsed_ms: 5300,
    },
  ]

  // Scenario 3: Snapshot text segments for AuditSegmentReview.vue
  const snapshotTexts = {
    'eg-group-complete': [
      {
        id: 'seg-group-valid',
        text: '巡检日期 2026-12-01，运维人员完成月度机房巡检并记录设备温度正常。',
        locator_type: 'paragraph',
        locator_label: '第 1 段',
        review_parts: [{
          start: 0,
          end: 34,
          summary: '巡检频次记录清晰',
          quote: '巡检日期 2026-12-01',
          point_checks: [
            {
              point_id: 'eg-pt-1', code: 'EG-01', title: '巡检频次核验', status: 'support',
              review_unit: 'group', group: 2, batch: 1, batch_id: 'eg-grp-2-win',
              cited: true, citation_class: 'support', reason: '所在证据组已包含完整巡检频次记录',
            },
            {
              point_id: 'eg-pt-2', code: 'EG-02', title: '签字完整核验', status: 'conflict',
              review_unit: 'group', group: 2, batch: 1, batch_id: 'eg-grp-2-win',
              cited: false, reason: '同证据组末页未见签字',
            },
            {
              point_id: 'eg-pt-3', code: 'EG-03', title: '附加无关条款', status: 'unrelated',
              review_unit: 'group', group: 2, batch: 1, batch_id: 'eg-grp-2-win',
              cited: false, reason: '该证据组未涉及此条款',
            },
          ],
        }],
      },
      {
        id: 'seg-group-missing-no',
        text: '附表二：备用机柜巡检补充说明。',
        locator_type: 'paragraph',
        locator_label: '第 2 段',
        review_parts: [{
          start: 0,
          end: 15,
          point_checks: [
            {
              point_id: 'eg-pt-1', code: 'EG-01', title: '缺少组号测试项', status: 'support',
              review_unit: 'group',
              cited: true, reason: '未携带组号且无批号的分组核验说明',
            },
            {
              point_id: 'eg-pt-2', code: 'EG-02', title: '零组号测试项', status: 'uncertain',
              review_unit: 'group', group: 0, batch: 2, batch_id: 'eg-grp-zero',
              cited: false, reason: '零组号回退说明',
            },
          ],
        }],
      },
      {
        id: 'seg-group-mixed-unit',
        text: '附表三：同段包含证据组与降级单切片的混合核验段落。',
        locator_type: 'paragraph',
        locator_label: '第 3 段',
        review_parts: [{
          start: 0,
          end: 24,
          point_checks: [
            {
              point_id: 'mix-g', code: 'MX-01', title: '混合段分组项', status: 'support',
              review_unit: 'group', group: 2, batch: 1, batch_id: 'mix-grp-win',
              cited: true, reason: '混合段证据组依据',
            },
            {
              point_id: 'mix-u', code: 'MX-02', title: '混合段降级单切片项', status: 'conflict',
              review_unit: '   ', batch: 3, batch_id: 'mix-unit-win',
              cited: true, reason: '降级单切片依据',
            },
            {
              point_id: 'mix-unrel-u', code: 'MX-03', title: '混合段旧版无关项', status: 'unrelated',
              review_unit: 'unit', batch: 3, batch_id: 'mix-unit-win',
              cited: false, reason: '旧版无关说明',
            },
          ],
        }],
      },
    ],
    'eg-legacy-complete': [
      {
        id: 'seg-legacy-1',
        text: '旧版测试正文：月度运维服务记录已归档。',
        locator_type: 'paragraph',
        locator_label: '第 1 段',
        review_parts: [{
          start: 0,
          end: 19,
          point_checks: [
            {
              point_id: 'eg-pt-1', code: 'EG-01', title: '旧版逐片核验项', status: 'support',
              batch: 1, batch_id: 'legacy-batch-1',
              cited: true, reason: '旧版单切片依据',
            },
          ],
        }],
      },
    ],
    'eg-unknown-unit': [
      {
        id: 'seg-unknown-1',
        text: '未知粒度测试正文：季度服务汇总说明。',
        locator_type: 'paragraph',
        locator_label: '第 1 段',
        review_parts: [{
          start: 0,
          end: 18,
          point_checks: [
            {
              point_id: 'eg-pt-1', code: 'EG-01', title: '未知粒度核验项', status: 'uncertain',
              review_unit: 'chapter', group: 3, batch: 1, batch_id: 'unknown-batch-1',
              cited: true, reason: '未知核验粒度说明',
            },
          ],
        }],
      },
      {
        id: 'seg-unknown-mixed-group',
        text: '未知粒度与分组同段混杂测试正文。',
        locator_type: 'paragraph',
        locator_label: '第 2 段',
        review_parts: [{
          start: 0,
          end: 16,
          point_checks: [
            {
              point_id: 'unk-g', code: 'UG-01', title: '混杂分组项', status: 'support',
              review_unit: 'group', group: 4, batch: 1, batch_id: 'ug-grp-1',
              cited: false, reason: '分组项说明',
            },
            {
              point_id: 'unk-c', code: 'UG-02', title: '混杂未知粒度项', status: 'uncertain',
              review_unit: 'chapter', batch: 1, batch_id: 'ug-unk-1',
              cited: true, reason: '未知粒度项说明',
            },
            {
              point_id: 'unk-unrel', code: 'UG-03', title: '混杂未知无关项', status: 'unrelated',
              review_unit: 'chapter', cited: false, reason: '未知无关说明',
            },
          ],
        }],
      },
    ],
  }

  // Scenario 4: Records list & details (legacy, group complete, group incomplete, group missing total_groups, unknown unit)
  const recordBase = {
    type: 'audit',
    mode: 'audit',
    review_stage: 'standard',
    created_at: now,
    updated_at: now,
    coverage_state: 'complete',
    rule_review_state: 'complete',
    total_files: 2,
    reviewed_files: 2,
    total_segments: 12,
    reviewed_segments: 12,
    material_count: 2,
    contract_count: 0,
  }
  const syntheticRecords = [
    {
      ...recordBase,
      id: 'rec-group-local',
      audit_id: 'eg-group-local',
      title: '列表样本-本地核验完成',
      status: 'completed',
      review_unit: 'group',
      total_groups: 3,
      total_points: 2,
      synthesized_points: 2,
      total_pairs: 6,
      checked_pairs: 6,
      local_units: 12, local_pairs: 6, ai_pairs: 0,
      synthesis_state: 'complete',
      summary: { total: 2, pass: 2 },
    },
    {
      ...recordBase,
      id: 'rec-legacy-ok',
      audit_id: 'eg-legacy-complete',
      title: '列表样本-旧版逐片完成',
      status: 'completed',
      total_segments: 6,
      reviewed_segments: 6,
      total_points: 2,
      synthesized_points: 2,
      total_pairs: 12,
      checked_pairs: 12,
      synthesis_state: 'complete',
      summary: { total: 2, pass: 2 },
    },
    {
      ...recordBase,
      id: 'rec-group-ok',
      audit_id: 'eg-group-complete',
      title: '列表样本-证据分组完成',
      status: 'completed',
      review_unit: 'group',
      total_groups: 3,
      total_points: 2,
      synthesized_points: 2,
      total_pairs: 6,
      checked_pairs: 6,
      synthesis_state: 'complete',
      summary: { total: 2, pass: 2 },
    },
    {
      ...recordBase,
      id: 'rec-group-incomplete',
      audit_id: 'eg-group-unsynthesized',
      title: '列表样本-证据分组未完成',
      status: 'partial_success',
      review_unit: 'group',
      total_groups: 3,
      total_points: 2,
      synthesized_points: 1,
      total_pairs: 6,
      checked_pairs: 4,
      synthesis_state: 'incomplete',
      summary: { total: 2, pass: 1, incomplete: 1 },
    },
    {
      ...recordBase,
      id: 'rec-group-missing-groups',
      audit_id: 'eg-group-missing-groups',
      title: '列表样本-分组缺组数',
      status: 'completed',
      review_unit: 'group',
      total_groups: 0,
      total_points: 2,
      synthesized_points: 2,
      total_pairs: 6,
      checked_pairs: 6,
      synthesis_state: 'complete',
      summary: { total: 2, pass: 2 },
    },
    {
      ...recordBase,
      id: 'rec-group-no-synth-frac',
      audit_id: 'eg-group-no-synth-frac',
      title: '列表样本-分组缺综合态小数',
      status: 'completed',
      review_unit: 'group',
      total_groups: 1.5,
      total_points: 2,
      synthesized_points: 2,
      total_pairs: 6,
      checked_pairs: 6,
      summary: { total: 2, pass: 2 },
    },
    {
      ...recordBase,
      id: 'rec-unknown-unit',
      audit_id: 'eg-unknown-unit',
      title: '列表样本-未知核验粒度',
      status: 'completed',
      review_unit: 'section',
      total_groups: 3,
      total_points: 2,
      synthesized_points: 2,
      total_pairs: 6,
      checked_pairs: 6,
      synthesis_state: 'complete',
      summary: { total: 2, pass: 2 },
    },
  ]
  const recordsById = Object.fromEntries(syntheticRecords.map(r => [r.id, {
    ...r,
    model,
    materials: [fileA, fileB],
    contracts: [],
    rule_versions: [],
    source_upload_operations: [],
    child_audits: [],
    related_audits: [],
    files: [],
  }]))

  const list = items => ({ items, total: items.length, page: 1, page_size: 30 })

  async function respond(route) {
    const req = route.request()
    const rawUrl = req.url()
    const pathPart = rawUrl.split('/api/')[1].split('?')[0]
    const ok = data => route.fulfill({ json: { code: 0, data } })

    if (pathPart === 'auth/me') return ok(user)
    if (pathPart === 'workbench') return ok({ todos: [], projects: [], submissions: [] })
    if (pathPart === 'ai-tasks' && req.method() === 'GET') {
      const items = rawUrl.includes('recent=1')
        ? syntheticAiTasks
        : syntheticAiTasks.filter(t => ['running', 'queued'].includes(t.status))
      return ok({ items })
    }
    if (pathPart === 'models') return ok(list([model]))
    if (pathPart === 'tags') return ok(list([]))
    if (pathPart === 'rules/mandatory') return ok(list([]))
    if (pathPart === 'rule-versions') return ok(list([]))
    if (pathPart === 'approval-projects') return ok(list([]))
    if (pathPart === 'approvals') return ok(list([]))
    if (pathPart.startsWith('approval-source/')) {
      return ok({ has_approval: false, approval: null, project_id: '', can_submit: false })
    }
    if (pathPart === 'records' && req.method() === 'GET') {
      return ok(list(syntheticRecords))
    }
    if (pathPart.startsWith('records/') && req.method() === 'GET') {
      const id = pathPart.slice('records/'.length)
      if (recordsById[id]) return ok(recordsById[id])
    }
    if (pathPart.startsWith('audits/')) {
      const rest = pathPart.slice('audits/'.length)
      if (rest.endsWith('/lineage') && req.method() === 'GET') return ok({ items: [] })
      if (rest.endsWith('/progress') && req.method() === 'GET') {
        const id = rest.slice(0, -'/progress'.length)
        if (liveProgress[id]) return ok(liveProgress[id])
        const detail = audits[id]
        if (detail) {
          return ok({
            status: detail.status,
            stage: 'finished',
            stage_label: '已完成',
            done_points: 2,
            total_points: 2,
            updated_at: now,
          })
        }
      }
      const snapMatch = rest.match(/^([^/]+)\/snapshots\/([^/]+)\/text$/)
      if (snapMatch && req.method() === 'GET') {
        const [, auditId] = snapMatch
        return ok({
          items: snapshotTexts[auditId] || [],
          total: (snapshotTexts[auditId] || []).length,
          page: 1,
          page_size: 30,
          parse_version_id: 'synthetic-pv-1',
        })
      }
      if (!rest.includes('/') && req.method() === 'GET' && audits[rest]) {
        return ok(audits[rest])
      }
    }
    if (req.method() !== 'GET') {
      unexpectedWrites.push(`${req.method()} ${pathPart}`)
    }
    return ok(list([]))
  }

  const onPageError = err => pageErrors.push(err.message)
  const onConsole = msg => {
    if (msg.type() === 'error') consoleErrors.push(msg.text())
  }
  const apiPattern = base + '/api/**'
  await page.route(apiPattern, respond)
  page.on('pageerror', onPageError)
  page.on('console', onConsole)

  try {
    // Establish synthetic session
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto(base + '/login')
    await page.evaluate(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-session'))

    // =========================================================================
    // Scenario 1: TaskProgress.vue & AITaskDrawer.vue
    // =========================================================================
    await page.goto(base + '/workbench')
    await page.locator('[data-ai-tasks]').click()
    const taskCard = id => page.locator(`[data-task-id="${id}"]`)
    await taskCard('eg-task-group-running').waitFor()

    const groupRunningText = await taskCard('eg-task-group-running').innerText()
    check(
      groupRunningText.includes('规则与证据组核验 4 / 6 · 跨材料综合 0 / 2 项') &&
      groupRunningText.includes('12 / 12 段') &&
      groupRunningText.includes('65%') &&
      !groupRunningText.includes('逐片'),
      'S1: running group task displays group counts, real segments, and no 逐片',
    )

    const groupNoGroupsText = await taskCard('eg-task-group-no-groups').innerText()
    check(
      groupNoGroupsText.includes('规则与证据组核验 6 / 6 · 跨材料综合 2 / 2 项') &&
      groupNoGroupsText.includes('99%') &&
      !groupNoGroupsText.includes('100%') &&
      !groupNoGroupsText.includes('逐片'),
      'S1: running group task missing total_groups caps progress at 99%',
    )

    const groupNoSynthFracText = await taskCard('eg-task-group-no-synth-frac').innerText()
    check(
      groupNoSynthFracText.includes('规则与证据组核验 6 / 6 · 跨材料综合 2 / 2 项') &&
      groupNoSynthFracText.includes('证据组数待统计') &&
      groupNoSynthFracText.includes('99%') &&
      !groupNoSynthFracText.includes('100%') &&
      !groupNoSynthFracText.includes('1.5 个证据组') &&
      !groupNoSynthFracText.includes('逐片'),
      'S1: running group task without synthesis_state and fractional total_groups caps at 99% and falls back to 证据组数待统计',
    )

    const groupDoneNoSynthFracText = await taskCard('eg-task-group-done-no-synth-frac').innerText()
    check(
      groupDoneNoSynthFracText.includes('材料核验未完成') &&
      !groupDoneNoSynthFracText.includes('材料核验完成') &&
      groupDoneNoSynthFracText.includes('证据组数待统计') &&
      !groupDoneNoSynthFracText.includes('1.5 个证据组') &&
      !groupDoneNoSynthFracText.includes('逐片'),
      'S1: completed group task without synthesis_state and fractional total_groups stays 材料核验未完成',
    )

    const unknownRunningText = await taskCard('eg-task-unknown-running').innerText()
    check(
      unknownRunningText.includes('规则核验回执 6 / 6 · 跨材料综合 2 / 2 项') &&
      unknownRunningText.includes('99%') &&
      !unknownRunningText.includes('100%') &&
      !unknownRunningText.includes('逐片') &&
      !unknownRunningText.includes('证据组'),
      'S1: running unknown review_unit caps at 99% with neutral wording',
    )

    const groupDoneOkText = await taskCard('eg-task-group-done-ok').innerText()
    check(
      groupDoneOkText.includes('材料核验完成') &&
      groupDoneOkText.includes('规则与证据组核验 6 / 6 · 跨材料综合 2 / 2 项') &&
      groupDoneOkText.includes('12 / 12 段') &&
      !groupDoneOkText.includes('逐片'),
      'S1: completed valid group task shows 材料核验完成 without 逐片',
    )

    const groupDoneMissingText = await taskCard('eg-task-group-done-missing').innerText()
    check(
      groupDoneMissingText.includes('材料核验未完成') &&
      !groupDoneMissingText.includes('材料核验完成') &&
      !groupDoneMissingText.includes('逐片'),
      'S1: completed group task missing total_groups stays 材料核验未完成',
    )

    const unknownDoneText = await taskCard('eg-task-unknown-done').innerText()
    check(
      unknownDoneText.includes('材料核验未完成') &&
      !unknownDoneText.includes('材料核验完成') &&
      unknownDoneText.includes('规则核验回执 6 / 6') &&
      !unknownDoneText.includes('逐片') &&
      !unknownDoneText.includes('证据组'),
      'S1: completed unknown review_unit stays 材料核验未完成 with neutral wording',
    )

    const legacyDoneText = await taskCard('eg-task-legacy-done').innerText()
    check(
      legacyDoneText.includes('材料核验完成') &&
      legacyDoneText.includes('逐点逐片回执 6 / 6 · 跨材料综合 2 / 2 项'),
      'S1: legacy completed task preserves 逐点逐片回执 wording',
    )
    await checkDesktopFit('S1 AITaskDrawer')
    await page.keyboard.press('Escape')

    // Non-compact TaskProgress on live report pages
    await page.goto(base + '/audits/eg-live-group')
    const liveProgressEl = page.locator('[data-task-progress]')
    // The progress shell mounts before the first polling response.
    const liveCounts = liveProgressEl.locator('[data-strict-counts]')
    await liveCounts.waitFor()
    const liveGroupText = await liveProgressEl.innerText()
    check(
      liveGroupText.includes('规则与证据组核验 4 / 6 · 跨材料综合 0 / 2 项') &&
      liveGroupText.includes('15 / 15 段') &&
      liveGroupText.includes('99%') &&
      !liveGroupText.includes('100%') &&
      !liveGroupText.includes('逐片'),
      'S1: live report TaskProgress displays group counts, real segments, and caps incomplete progress at 99%',
    )
    await checkDesktopFit('S1 live group progress')

    await page.goto(base + '/audits/eg-live-unknown')
    await liveCounts.waitFor()
    const liveUnknownText = await liveProgressEl.innerText()
    check(
      liveUnknownText.includes('规则核验回执 6 / 6 · 跨材料综合 2 / 2 项') &&
      liveUnknownText.includes('99%') &&
      !liveUnknownText.includes('100%') &&
      !liveUnknownText.includes('逐片') &&
      !liveUnknownText.includes('证据组'),
      'S1: live report TaskProgress caps unknown review_unit at 99% with neutral wording',
    )

    // =========================================================================
    // Scenario 2: AuditCoveragePanel.vue + ReportOverviewPanel.vue
    // =========================================================================
    const coveragePanel = page.locator('[data-audit-coverage]')

    // 2a: Group complete
    await page.goto(base + '/audits/eg-group-complete')
    await coveragePanel.waitFor()
    const grpCompleteText = await coveragePanel.innerText()
    check(
      grpCompleteText.includes('核验完成') &&
      grpCompleteText.includes('逐段事实核验 12 / 12 段 · 已读原文 2 / 2 份文件') &&
      grpCompleteText.includes('规则与证据组核验 6 / 6 · 跨材料综合 2 / 2 项') &&
      grpCompleteText.includes('共 2 个审核点，每点 3 个证据组（覆盖 12 个原文切片）') &&
      !grpCompleteText.includes('逐片'),
      'S2: group complete coverage shows group counts, scope note, real segments, and no 逐片',
    )
    check(
      await page.locator('[data-no-issues-state]').count() === 1 &&
      await page.getByRole('button', { name: '局部重跑未完成项' }).count() === 0,
      'S2: group complete report allows all-clear overview state without retry button',
    )
    await checkDesktopFit('S2 group complete')

    // 2b: Group missing total_groups -> incomplete + retry button
    await page.goto(base + '/audits/eg-group-missing-groups')
    await coveragePanel.waitFor()
    const grpMissingText = await coveragePanel.innerText()
    check(
      grpMissingText.includes('核验未完成') &&
      grpMissingText.includes('共 2 个审核点，证据组数待统计') &&
      !grpMissingText.includes('逐片') &&
      await page.getByRole('button', { name: '局部重跑未完成项' }).isVisible() &&
      await page.locator('[data-no-issues-state]').count() === 0,
      'S2: group missing total_groups remains incomplete, shows retry button, and blocks all-clear overview',
    )

    // 2b2: Group missing synthesis_state + fractional total_groups (1.5) -> incomplete + retry button
    await page.goto(base + '/audits/eg-group-no-synth-frac')
    await coveragePanel.waitFor()
    const grpNoSynthFracText = await coveragePanel.innerText()
    check(
      grpNoSynthFracText.includes('核验未完成') &&
      grpNoSynthFracText.includes('规则与证据组核验 6 / 6 · 跨材料综合 2 / 2 项') &&
      grpNoSynthFracText.includes('共 2 个审核点，证据组数待统计') &&
      !grpNoSynthFracText.includes('1.5 个证据组') &&
      !grpNoSynthFracText.includes('逐片') &&
      await page.getByRole('button', { name: '局部重跑未完成项' }).isVisible() &&
      await page.locator('[data-no-issues-state]').count() === 0,
      'S2: group missing synthesis_state with fractional total_groups stays incomplete, falls back to 证据组数待统计, and allows retry',
    )

    // 2c: Group unsynthesized -> incomplete + retry button
    await page.goto(base + '/audits/eg-group-unsynthesized')
    check((await page.locator('[data-context-warning]').innerText()).includes('1 个审核点有同组原文未附入综合'), 'S2: context omission warns on report')
    await coveragePanel.waitFor()
    const grpUnsynthText = await coveragePanel.innerText()
    check(
      grpUnsynthText.includes('核验未完成') &&
      grpUnsynthText.includes('规则与证据组核验 5 / 6 · 跨材料综合 1 / 2 项') &&
      !grpUnsynthText.includes('逐片') &&
      await page.locator('[data-no-issues-state]').count() === 0,
      'S2: unsynthesized group report remains incomplete without 逐片',
    )
    await page.locator('[data-view-tab="results"]').click()
    check(
      await page.locator('[data-rerun-point]').count() >= 1,
      'S2: unsynthesized group report exposes retry button for unfinished point',
    )

    // 2d: Group table pending -> incomplete + resume button
    await page.goto(base + '/audits/eg-group-table-pending')
    await coveragePanel.waitFor()
    const grpTableText = await coveragePanel.innerText()
    check(
      grpTableText.includes('表格核验待补充') &&
      grpTableText.includes('规则与证据组核验 6 / 6') &&
      !grpTableText.includes('逐片') &&
      await coveragePanel.locator('[data-resume-full-text]').isVisible() &&
      await page.locator('[data-no-issues-state]').count() === 0,
      'S2: group report with pending table stays incomplete with resume button',
    )

    // 2e: Group checkbox pending -> incomplete
    await page.goto(base + '/audits/eg-group-checkbox-pending')
    await coveragePanel.waitFor()
    const grpCheckboxText = await coveragePanel.innerText()
    check(
      grpCheckboxText.includes('核验未完成') &&
      await coveragePanel.locator('[data-checkbox-warning]').isVisible() &&
      !grpCheckboxText.includes('逐片') &&
      await page.locator('[data-no-issues-state]').count() === 0,
      'S2: group report with pending checkbox stays incomplete without 逐片',
    )

    // 2f: Unknown review_unit -> incomplete, neutral wording, shows retry button
    await page.goto(base + '/audits/eg-unknown-unit')
    await coveragePanel.waitFor()
    const unknownCovText = await coveragePanel.innerText()
    check(
      unknownCovText.includes('核验未完成') &&
      unknownCovText.includes('规则核验回执 6 / 6 · 跨材料综合 2 / 2 项') &&
      unknownCovText.includes('共 2 个审核点，核验粒度未识别，请以原文核对为准') &&
      await coveragePanel.locator('[data-unknown-review-unit]').isVisible() &&
      await page.getByRole('button', { name: '局部重跑未完成项' }).isVisible() &&
      !unknownCovText.includes('逐片') &&
      !unknownCovText.includes('证据组') &&
      await page.locator('[data-no-issues-state]').count() === 0,
      'S2: unknown review_unit stays incomplete with neutral wording, retry button, and blocks all-clear',
    )

    // 2g: Legacy without review_unit -> unchanged semantics
    await page.goto(base + '/audits/eg-legacy-complete')
    await coveragePanel.waitFor()
    const legacyCovText = await coveragePanel.innerText()
    check(
      legacyCovText.includes('核验完成') &&
      legacyCovText.includes('逐点逐片回执 12 / 12 · 跨材料综合 2 / 2 项') &&
      legacyCovText.includes('共 2 个审核点，每点 6 个切片') &&
      await page.locator('[data-no-issues-state]').count() === 1,
      'S2: legacy report preserves original 逐点逐片回执 and 每点 N 个切片 wording',
    )
    check(!await page.locator('[data-synthesis-summary]').count(), 'S2: no segmented counts inferred for legacy reports')

    // 2h: Segment evidence coverage, final-stage inputs, and pending manual checks.
    const sectionSummary = page.locator('[data-synthesis-summary]')
    const sectionRows = page.locator('[data-synthesis-sections]')
    const showResults = async () => {
      await page.locator('[data-view-tab="results"]').click()
      await sectionRows.first().waitFor()
    }
    await page.goto(base + '/audits/eg-sections-ok')
    check((await sectionSummary.innerText()).includes('终审时合并各段事实和关键原文') &&
      await page.locator('[data-no-issues-state]').count() === 1 &&
      !await page.locator('[data-context-warning]').count(),
      'S2: successful segmented synthesis is distinct from omitted evidence')
    await showResults()
    const sectionInfo = await sectionRows.innerText()
    check(sectionInfo.includes('已核 3 / 3 段') && sectionInfo.includes('计划核对 12 个原片') &&
      sectionInfo.includes('终审直接附入 4 个原片') && !sectionInfo.includes('综合未完成'),
      'S2: final-stage direct evidence is reported separately from planned coverage')
    await checkDesktopFit('S2 segmented synthesis')

    await page.goto(base + '/audits/eg-sections-review')
    check((await sectionSummary.innerText()).includes('2 个审核点需人工复核') &&
      !await page.locator('[data-no-issues-state]').count(),
      'S2: manual synthesis review prevents all-clear even with full receipt counts')
    await showResults()
    check(await page.locator('[data-synthesis-review]').count() === 2 && await sectionRows.count() === 1,
      'S2: manual review is also visible without section counts')

    await page.goto(base + '/audits/eg-sections-incomplete')
    check((await coveragePanel.innerText()).includes('核验未完成') && !await page.locator('[data-no-issues-state]').count(),
      'S2: complete group receipts cannot mask failed segmented synthesis')
    await page.locator('[data-incomplete-disclosure] summary').click()
    const sectionIssues = await page.locator('[data-incomplete-disclosure]').innerText()
    check(sectionIssues.includes('分段核验回执无效') && sectionIssues.includes('终审证据超出模型容量'),
      'S2: incomplete overview translates receipt and final capacity diagnostics')
    await showResults()
    const failedSections = await sectionRows.allInnerTexts()
    check(failedSections.length === 2 && failedSections.some(s => s.includes('已核 1 / 3 段')) &&
      failedSections.some(s => s.includes('已核 3 / 3 段')) &&
      failedSections.every(s => s.includes('综合未完成') && !s.includes('终审直接附入')) &&
      await page.locator('[data-rerun-point]').count() === 2,
      'S2: completing all sections does not imply a final decision or invented direct evidence count')

    await page.goto(base + '/audits/eg-sections-stale')
    check((await coveragePanel.innerText()).includes('核验未完成'),
      'S2: a stale completed snapshot cannot mask a failed section with a local verdict')
    await showResults()
    check((await sectionRows.innerText()).includes('已核 0 / 3 段') &&
      await page.getByText('单段证据超出模型容量', { exact: true }).isVisible() &&
      await page.locator('[data-rerun-point]').count() === 1,
      'S2: initial section capacity failure keeps zero progress and exposes retry')

    // =========================================================================
    // Scenario 3: AuditSegmentReview.vue (original text detail receipts)
    // =========================================================================
    // 3a & 3b: Group report with group=2 (cited true & false + unrelated) and missing/0 group
    await page.goto(base + '/audits/eg-group-complete')
    await coveragePanel.getByRole('button', { name: '查看逐份明细' }).click()
    await coveragePanel.getByRole('button', { name: '查看快照', exact: true }).first().click()
    const segReviews = page.locator('[data-segment-review]')
    await segReviews.first().waitFor()

    // Segment 1: group=2, cited=true and cited=false, plus unrelated
    await segReviews.nth(0).locator('summary').first().click()
    await segReviews.nth(0).locator('.review-part').first().waitFor()
    const seg1Text = await segReviews.nth(0).innerText()
    check(
      seg1Text.includes('本段所在证据组的判定与说明') &&
      seg1Text.includes('所在证据组（第 2 组）判定') &&
      !seg1Text.includes('逐片'),
      'S3: group segment review states evidence-group judgment with group number 2 and no 逐片',
    )
    const citedItemText = await segReviews.nth(0).locator('[data-point-check="support"]').innerText()
    check(citedItemText.includes('本段证据为支持'), 'S3: cited original classification remains distinct from its group status')
    const uncitedItemText = await segReviews.nth(0).locator('[data-point-check="conflict"]').innerText()
    check(
      citedItemText.includes('已引用本段原文') &&
      !uncitedItemText.includes('已引用本段原文') &&
      !uncitedItemText.includes('引用本段原文'),
      'S3: group segment review marks cited=true as current segment cited and keeps cited=false unmarked',
    )
    await segReviews.nth(0).getByText(/^无关（1 项/).click()
    const seg1ExpandedText = await segReviews.nth(0).innerText()
    check(
      seg1ExpandedText.includes('无关（1 项，所在证据组判定）') &&
      seg1ExpandedText.includes('附加无关条款') &&
      !seg1ExpandedText.includes('逐片'),
      'S3: unrelated group point checks expand cleanly without 逐片 wording',
    )

    // Segment 2: missing group (undefined, no batch) and group=0
    await segReviews.nth(1).locator('summary').first().click()
    await segReviews.nth(1).locator('.review-part').first().waitFor()
    const seg2Text = await segReviews.nth(1).innerText()
    check(
      seg2Text.includes('所在证据组判定') &&
      seg2Text.includes('已引用本段原文') &&
      !seg2Text.includes('undefined') &&
      !seg2Text.includes('NaN') &&
      !seg2Text.includes('第 0 组') &&
      !seg2Text.includes('证据组 #0') &&
      !seg2Text.includes('逐片'),
      'S3: missing or zero group number falls back gracefully without undefined or 第 0 组',
    )

    // Segment 3: mixed group + legacy/unit (including whitespace review_unit and unit unrelated)
    await segReviews.nth(2).locator('summary').first().click()
    await segReviews.nth(2).locator('.review-part').first().waitFor()
    const seg3Part = segReviews.nth(2).locator('.review-part').first()
    const seg3Text = await segReviews.nth(2).innerText()
    const seg3UnitMeta = segReviews.nth(2).locator('[data-point-check="conflict"] p.muted')
    const seg3GroupMeta = segReviews.nth(2).locator('[data-point-check="support"] p.muted')
    const seg3UnrelSummary = await segReviews.nth(2).locator('details.unrelated > summary').innerText()
    check(
      await seg3Part.getAttribute('data-mixed-review-unit') === 'true' &&
      seg3Text.includes('下方包含本段所在证据组与单切片的判定与说明，请以每条标注为准') &&
      !seg3Text.includes('下方为本段所在证据组的判定与说明') &&
      (await seg3GroupMeta.innerText()).includes('所在证据组（第 2 组）判定') &&
      (await seg3UnitMeta.innerText()).includes('单切片判定 · 第 3 批 · 已引用本段原文') &&
      (await seg3UnitMeta.getAttribute('data-check-review-unit')) === null &&
      seg3UnrelSummary === '无关（1 项）' &&
      !seg3UnrelSummary.includes('所在证据组判定'),
      'S3: mixed group+unit segment uses neutral top note, labels unit check as 单切片判定, strips whitespace attr, and keeps unit unrelated neutral',
    )
    await checkDesktopFit('S3 group segment review drawer')
    await page.keyboard.press('Escape')

    // 3c: Legacy report without review_unit
    await page.goto(base + '/audits/eg-legacy-complete')
    await coveragePanel.getByRole('button', { name: '查看逐份明细' }).click()
    await coveragePanel.getByRole('button', { name: '查看快照', exact: true }).first().click()
    await segReviews.first().locator('summary').first().click()
    await segReviews.first().locator('.review-part').first().waitFor()
    const legacySegText = await segReviews.first().innerText()
    check(
      legacySegText.includes('逐片判定') &&
      legacySegText.includes('第 1 批 · 本片为关键证据'),
      'S3: legacy segment point checks preserve original 逐片判定 wording',
    )
    await page.keyboard.press('Escape')

    // 3d: Unknown review_unit="chapter" (pure unknown + mixed group & unknown in same segment)
    await page.goto(base + '/audits/eg-unknown-unit')
    await coveragePanel.getByRole('button', { name: '查看逐份明细' }).click()
    await coveragePanel.getByRole('button', { name: '查看快照', exact: true }).first().click()
    await segReviews.first().locator('summary').first().click()
    await segReviews.first().locator('.review-part').first().waitFor()
    const unknownSegText = await segReviews.first().innerText()
    check(
      unknownSegText.includes('当前核验粒度判定') &&
      unknownSegText.includes('已引用本段原文') &&
      unknownSegText.includes('未知粒度核验项') &&
      !unknownSegText.includes('逐片') &&
      !unknownSegText.includes('证据组'),
      'S3: unknown review_unit segment review uses neutral wording without 逐片 or 证据组',
    )
    await segReviews.nth(1).locator('summary').first().click()
    await segReviews.nth(1).locator('.review-part').first().waitFor()
    const unkMixPart = segReviews.nth(1).locator('.review-part').first()
    const unkMixText = await segReviews.nth(1).innerText()
    const unkMixUnrel = await segReviews.nth(1).locator('details.unrelated > summary').innerText()
    check(
      await unkMixPart.getAttribute('data-review-unit-kind') === 'unknown' &&
      unkMixText.includes('下方为当前核验粒度的判定与说明') &&
      (await segReviews.nth(1).locator('[data-point-check="support"]').innerText()).includes('所在证据组（第 4 组）判定') &&
      (await segReviews.nth(1).locator('[data-point-check="uncertain"]').innerText()).includes('当前核验粒度判定') &&
      unkMixUnrel === '无关（1 项）' &&
      !unkMixText.includes('逐片'),
      'S3: mixed group+unknown segment safely uses unknown neutral heading/note while keeping per-check labels accurate',
    )
    await page.keyboard.press('Escape')

    // =========================================================================
    // Scenario 4: AuditReportsListView.vue (/reports) & RecordsView.vue (/records)
    // =========================================================================
    await page.goto(base + '/reports')
    const reportRow = name => page.locator('.el-table__row').filter({ hasText: name })
    await reportRow('列表样本-证据分组完成').waitFor()

    const rLegacy = await reportRow('列表样本-旧版逐片完成').innerText()
    const localReport = await reportRow('列表样本-本地核验完成').innerText()
    check(localReport.includes('初核未见异常') && !localReport.includes('AI '),
      'S4 (/reports): current local receipts use neutral wording together with legacy rows')
    const rGroupOk = await reportRow('列表样本-证据分组完成').innerText()
    const rGroupInc = await reportRow('列表样本-证据分组未完成').innerText()
    const rGroupNoGrp = await reportRow('列表样本-分组缺组数').innerText()
    const rGroupNoSynthFrac = await reportRow('列表样本-分组缺综合态小数').innerText()
    const rUnknown = await reportRow('列表样本-未知核验粒度').innerText()

    check(
      rLegacy.includes('逐点逐片回执 12 / 12') && rLegacy.includes('AI 初核无异常'),
      'S4 (/reports): legacy row keeps 逐点逐片回执 and complete status',
    )
    check(
      rGroupOk.includes('规则与证据组核验 6 / 6') && !rGroupOk.includes('逐片') && rGroupOk.includes('AI 初核无异常'),
      'S4 (/reports): complete group row shows group counts without 逐片 and complete status',
    )
    check(
      rGroupInc.includes('规则与证据组核验 4 / 6') && !rGroupInc.includes('逐片') && !rGroupInc.includes('AI 初核无异常'),
      'S4 (/reports): incomplete group row shows incomplete status and no 逐片',
    )
    check(
      rGroupNoGrp.includes('规则与证据组核验 6 / 6') && !rGroupNoGrp.includes('逐片') && !rGroupNoGrp.includes('AI 初核无异常'),
      'S4 (/reports): group row missing total_groups does not show all-clear complete badge',
    )
    check(
      rGroupNoSynthFrac.includes('规则与证据组核验 6 / 6') &&
      rGroupNoSynthFrac.includes('证据组数待统计') &&
      !rGroupNoSynthFrac.includes('1.5 个证据组') &&
      !rGroupNoSynthFrac.includes('逐片') &&
      !rGroupNoSynthFrac.includes('AI 初核无异常'),
      'S4 (/reports): group row without synthesis_state and fractional total_groups stays incomplete with 证据组数待统计',
    )
    check(
      rUnknown.includes('规则核验回执 6 / 6') && !rUnknown.includes('逐片') && !rUnknown.includes('证据组') && !rUnknown.includes('AI 初核无异常'),
      'S4 (/reports): unknown granularity row uses neutral wording and does not show all-clear',
    )
    await checkDesktopFit('S4 /reports')

    await page.goto(base + '/records')
    const recRow = name => page.locator('.el-table__row').filter({ hasText: name })
    await recRow('列表样本-证据分组完成').waitFor()

    const recLegacy = await recRow('列表样本-旧版逐片完成').innerText()
    const localRecord = await recRow('列表样本-本地核验完成').innerText()
    check(localRecord.includes('核验已完成') && !localRecord.includes('AI '),
      'S4 (/records): current local receipts use neutral wording together with legacy rows')
    const recGroupOk = await recRow('列表样本-证据分组完成').innerText()
    const recGroupInc = await recRow('列表样本-证据分组未完成').innerText()
    const recGroupNoGrp = await recRow('列表样本-分组缺组数').innerText()
    const recGroupNoSynthFrac = await recRow('列表样本-分组缺综合态小数').innerText()
    const recUnknown = await recRow('列表样本-未知核验粒度').innerText()

    check(
      recLegacy.includes('逐点逐片回执 12 / 12') && recLegacy.includes('AI 核验已完成'),
      'S4 (/records): legacy row keeps 逐点逐片回执 and AI 核验已完成',
    )
    check(
      recGroupOk.includes('规则与证据组核验 6 / 6') && !recGroupOk.includes('逐片') && recGroupOk.includes('AI 核验已完成') &&
      !(await recRow('列表样本-证据分组完成').getByRole('button', { name: '重跑未完成项' }).count()),
      'S4 (/records): complete group row shows group counts, AI 核验已完成, and no quick retry',
    )
    check(
      recGroupInc.includes('规则与证据组核验 4 / 6') && !recGroupInc.includes('逐片') && !recGroupInc.includes('AI 核验已完成') &&
      await recRow('列表样本-证据分组未完成').getByRole('button', { name: '重跑未完成项' }).isVisible(),
      'S4 (/records): incomplete group row shows retry entry and no 逐片',
    )
    check(
      recGroupNoGrp.includes('规则与证据组核验 6 / 6') && !recGroupNoGrp.includes('逐片') && !recGroupNoGrp.includes('AI 核验已完成') &&
      await recRow('列表样本-分组缺组数').getByRole('button', { name: '重跑未完成项' }).isVisible(),
      'S4 (/records): group row missing total_groups does not show AI 核验已完成 and exposes retry entry',
    )
    check(
      recGroupNoSynthFrac.includes('规则与证据组核验 6 / 6') &&
      recGroupNoSynthFrac.includes('证据组数待统计') &&
      !recGroupNoSynthFrac.includes('1.5 个证据组') &&
      !recGroupNoSynthFrac.includes('逐片') &&
      !recGroupNoSynthFrac.includes('AI 核验已完成') &&
      await recRow('列表样本-分组缺综合态小数').getByRole('button', { name: '重跑未完成项' }).isVisible(),
      'S4 (/records): group row without synthesis_state and fractional total_groups shows 证据组数待统计 and retry entry',
    )
    check(
      recUnknown.includes('规则核验回执 6 / 6') && !recUnknown.includes('逐片') && !recUnknown.includes('证据组') && !recUnknown.includes('AI 核验已完成') &&
      await recRow('列表样本-未知核验粒度').getByRole('button', { name: '重跑未完成项' }).isVisible(),
      'S4 (/records): unknown granularity row uses neutral wording, not completed, and exposes retry entry',
    )
    await checkDesktopFit('S4 /records')

    // Open record detail drawer for group complete, group incomplete, and unknown granularity
    const detailDrawer = page.locator('.records-detail-drawer')
    await recRow('列表样本-证据分组完成').getByText('列表样本-证据分组完成').click()
    await detailDrawer.getByText('规则与证据组核验 6 / 6').waitFor()
    const detCompleteText = await detailDrawer.innerText()
    check(
      detCompleteText.includes('规则与证据组核验 6 / 6 · 跨材料综合 2 / 2 项') &&
      detCompleteText.includes('AI 核验已完成') &&
      !detCompleteText.includes('逐片') &&
      !(await detailDrawer.getByRole('button', { name: '重跑未完成项' }).count()),
      'S4 (records detail): complete group record drawer shows group counts, completed status, and no retry button',
    )
    await page.keyboard.press('Escape')
    await detailDrawer.waitFor({ state: 'hidden' })
    await recRow('列表样本-证据分组未完成').getByText('列表样本-证据分组未完成').click()
    await detailDrawer.getByText('规则与证据组核验 4 / 6').waitFor()
    const detIncText = await detailDrawer.innerText()
    check(
      detIncText.includes('规则与证据组核验 4 / 6 · 跨材料综合 1 / 2 项') &&
      !detIncText.includes('逐片') &&
      await detailDrawer.getByRole('button', { name: '重跑未完成项' }).isVisible(),
      'S4 (records detail): incomplete group record drawer shows group counts, retry button, and no 逐片',
    )
    await checkDesktopFit('S4 records detail drawer')
    await page.keyboard.press('Escape')
    await detailDrawer.waitFor({ state: 'hidden' })

    await recRow('列表样本-分组缺综合态小数').getByText('列表样本-分组缺综合态小数').click()
    await detailDrawer.getByText('证据组数待统计').waitFor()
    const detNoSynthFracText = await detailDrawer.innerText()
    check(
      detNoSynthFracText.includes('规则与证据组核验 6 / 6 · 跨材料综合 2 / 2 项') &&
      detNoSynthFracText.includes('证据组数待统计') &&
      !detNoSynthFracText.includes('1.5 个证据组') &&
      !detNoSynthFracText.includes('逐片') &&
      !detNoSynthFracText.includes('AI 核验已完成') &&
      await detailDrawer.getByRole('button', { name: '重跑未完成项' }).isVisible(),
      'S4 (records detail): group record without synthesis_state and fractional total_groups stays incomplete with 证据组数待统计 and retry button',
    )
    await page.keyboard.press('Escape')
    await detailDrawer.waitFor({ state: 'hidden' })

    await recRow('列表样本-未知核验粒度').getByText('列表样本-未知核验粒度').click()
    await detailDrawer.getByText('规则核验回执 6 / 6').waitFor()
    const detUnknownText = await detailDrawer.innerText()
    check(
      detUnknownText.includes('规则核验回执 6 / 6 · 跨材料综合 2 / 2 项') &&
      !detUnknownText.includes('逐片') &&
      !detUnknownText.includes('证据组') &&
      !detUnknownText.includes('AI 核验已完成'),
      'S4 (records detail): unknown granularity drawer stays neutral and not completed',
    )
    await page.keyboard.press('Escape')
    await detailDrawer.waitFor({ state: 'hidden' })

    // =========================================================================
    // Scenario 5: Resume confirmation modal (AuditReportView.vue) & ReauditView.vue
    // =========================================================================
    const msgBox = page.locator('.el-message-box')

    // 5a: Group resume modal (resume=true) -> no 逐片
    await page.goto(base + '/audits/eg-group-resume-modal')
    await page.locator('[data-continue-review]').click()
    await msgBox.waitFor()
    const grpResumeMsg = await msgBox.innerText()
    check(
      grpResumeMsg.includes('将复用通过校验的记录') &&
      !grpResumeMsg.includes('逐片'),
      'S5: group resume confirmation dialog does not mislabel as 逐片',
    )
    await msgBox.getByRole('button', { name: '取消' }).click()
    await msgBox.waitFor({ state: 'hidden' })

    // 5b: Group fast-upgrade modal (resume=false, review_unit="group") -> group notice, no 逐片
    await page.goto(base + '/audits/eg-group-fast-upgrade')
    await page.locator('[data-continue-review]').click()
    await msgBox.waitFor()
    const grpFastMsg = await msgBox.innerText()
    check(
      grpFastMsg.includes('按连续证据组核对全部可读原文') &&
      !grpFastMsg.includes('逐片'),
      'S5: group fresh-review modal describes evidence-group review without 逐片',
    )
    await msgBox.getByRole('button', { name: '取消' }).click()
    await msgBox.waitFor({ state: 'hidden' })

    // 5c: Legacy fast-upgrade modal (resume=false, no review_unit) -> legacy notice
    await page.goto(base + '/audits/eg-legacy-fast-upgrade')
    await page.locator('[data-continue-review]').click()
    await msgBox.waitFor()
    const legacyFastMsg = await msgBox.innerText()
    check(
      legacyFastMsg.includes('初筛的区间分类不会计入逐片回执') &&
      legacyFastMsg.includes('每条规则逐片核对全部可读原文'),
      'S5: legacy fast-upgrade modal preserves legacy 逐片 semantics',
    )
    await msgBox.getByRole('button', { name: '取消' }).click()
    await msgBox.waitFor({ state: 'hidden' })

    // 5d: ReauditView.vue
    await page.goto(base + '/reaudit?parent_audit_id=eg-group-complete')
    const reauditNotice = page.locator('p.muted-small').filter({ hasText: '复审会分批向所选模型发送' })
    await reauditNotice.waitFor()
    const reauditNoticeText = await reauditNotice.innerText()
    const reauditBody = await page.locator('.reaudit-page, .page-container').first().innerText()
    check(
      reauditNoticeText.includes('每个模型审核点都会核对全部可读原文') &&
      !reauditNoticeText.includes('逐片') &&
      !reauditBody.includes('逐片比对'),
      'S5: ReauditView uses accurate scope notice without mislabelling new reaudit as 逐片',
    )
    await checkDesktopFit('S5 /reaudit')

    // =========================================================================
    // Scenario 6: Zero console errors, zero page errors, zero unexpected writes
    // =========================================================================
    check(pageErrors.length === 0, 'S6: zero pageerror exceptions' + (pageErrors.length ? ': ' + pageErrors.join('; ') : ''))
    check(consoleErrors.length === 0, 'S6: zero console.error logs' + (consoleErrors.length ? ': ' + consoleErrors.join('; ') : ''))
    check(unexpectedWrites.length === 0, 'S6: zero unexpected API write requests' + (unexpectedWrites.length ? ': ' + unexpectedWrites.join('; ') : ''))

    return checks
  } finally {
    await page.unroute(apiPattern, respond)
    page.off('pageerror', onPageError)
    page.off('console', onConsole)
    await page.evaluate(() => sessionStorage.removeItem('ai_audit_session_token')).catch(() => {})
  }
}

// =============================================================================
// Standalone CLI runner: isolated temp vite build + ephemeral loopback server
// + isolated headless Chromium + strict cleanup in finally.
// =============================================================================
const MIME_TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.ico': 'image/x-icon',
  '.json': 'application/json; charset=utf-8',
  '.woff': 'font/woff',
  '.woff2': 'font/woff2',
}

async function resolvePlaywright() {
  const require = createRequire(import.meta.url)
  if (process.env.PLAYWRIGHT_PATH) {
    return require(process.env.PLAYWRIGHT_PATH)
  }
  for (const pkg of ['playwright', 'playwright-core']) {
    try {
      return await import(pkg)
    } catch {
      // Fall through to cached npx packages
    }
  }
  const npxDir = path.join(os.homedir(), '.npm', '_npx')
  const cacheDirs = [
    path.join(os.homedir(), 'Library', 'Caches', 'ms-playwright'),
    path.join(os.homedir(), '.cache', 'ms-playwright'),
  ].filter(existsSync)
  const installedRevisions = new Set()
  for (const dir of cacheDirs) {
    for (const entry of readdirSync(dir)) {
      const m = entry.match(/^chromium(?:_headless_shell)?-(\d+)$/)
      if (m) installedRevisions.add(m[1])
    }
  }
  if (existsSync(npxDir)) {
    const candidates = []
    for (const hash of readdirSync(npxDir)) {
      const pwDir = path.join(npxDir, hash, 'node_modules', 'playwright')
      const browsersJson = path.join(npxDir, hash, 'node_modules', 'playwright-core', 'browsers.json')
      if (!existsSync(pwDir)) continue
      let rev = ''
      try {
        const meta = JSON.parse(readFileSync(browsersJson, 'utf8'))
        rev = String(meta.browsers?.find(b => b.name === 'chromium')?.revision || '')
      } catch {}
      candidates.push({ pwDir, matchesCache: installedRevisions.has(rev) })
    }
    candidates.sort((a, b) => Number(b.matchesCache) - Number(a.matchesCache))
    for (const c of candidates) {
      try {
        return require(c.pwDir)
      } catch {}
    }
  }
  throw new Error('Playwright not found. Install playwright or set PLAYWRIGHT_PATH.')
}

function startStaticServer(rootDir) {
  const resolvedRoot = path.resolve(rootDir)
  const server = http.createServer((req, res) => {
    const reqUrl = new URL(req.url || '/', 'http://127.0.0.1')
    if (reqUrl.pathname.startsWith('/api/')) {
      res.writeHead(503, { 'Content-Type': 'application/json; charset=utf-8' })
      res.end(JSON.stringify({ code: 'offline_test', message: 'API requests must be intercepted by Playwright' }))
      return
    }
    const relPath = decodeURIComponent(reqUrl.pathname).replace(/^\/+/, '')
    let filePath = path.resolve(resolvedRoot, relPath || 'index.html')
    if (!filePath.startsWith(resolvedRoot)) {
      res.writeHead(403)
      res.end('Forbidden')
      return
    }
    if (!existsSync(filePath) || statSync(filePath).isDirectory()) {
      filePath = path.join(resolvedRoot, 'index.html')
    }
    const ext = path.extname(filePath).toLowerCase()
    res.writeHead(200, { 'Content-Type': MIME_TYPES[ext] || 'application/octet-stream' })
    res.end(readFileSync(filePath))
  })
  return new Promise((resolve, reject) => {
    server.on('error', reject)
    server.listen(0, '127.0.0.1', () => {
      const addr = server.address()
      resolve({ server, baseUrl: `http://127.0.0.1:${addr.port}` })
    })
  })
}

async function runCli() {
  const __filename = fileURLToPath(import.meta.url)
  const repoRoot = path.resolve(path.dirname(__filename), '..')
  const frontendDir = path.join(repoRoot, 'frontend')
  const viteBin = path.join(frontendDir, 'node_modules', '.bin', 'vite')
  const tmpDir = mkdtempSync(path.join(os.tmpdir(), 'ai-audit-fe-eg-'))

  let server
  let browser
  let context
  const cleanupSync = () => {
    try { rmSync(tmpDir, { recursive: true, force: true }) } catch {}
  }
  process.on('SIGINT', () => { cleanupSync(); process.exit(130) })
  process.on('SIGTERM', () => { cleanupSync(); process.exit(143) })

  try {
    execFileSync(viteBin, ['build', '--outDir', tmpDir], { cwd: frontendDir, stdio: 'pipe' })
    const started = await startStaticServer(tmpDir)
    server = started.server
    const { chromium } = await resolvePlaywright()
    browser = await chromium.launch({ headless: true })
    context = await browser.newContext({ viewport: { width: 1440, height: 900 } })
    const page = await context.newPage()

    const checks = await testEvidenceGroups(page, started.baseUrl)
    for (const label of checks) {
      console.log('PASS:', label)
    }
    console.log(`\nALL ${checks.length} CHECKS PASSED`)
  } finally {
    await context?.close().catch(() => {})
    await browser?.close().catch(() => {})
    if (server) {
      server.closeAllConnections?.()
      await new Promise(resolve => server.close(resolve))
    }
    rmSync(tmpDir, { recursive: true, force: true })
    console.log(`CLEANUP_OK: tmpDirExists=${existsSync(tmpDir)}`)
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runCli().catch(err => {
    console.error('FAIL:', err)
    process.exit(1)
  })
}
