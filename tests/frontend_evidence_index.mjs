// Synthetic PC browser regression tests for INDEX-1221 + INDEX-1221-FE:
//   - Evidence Index & Similar-Material Comparison (`AuditEvidenceIndexPanel.vue`)
//   - Applied Audit Rules Snapshot (`AuditAppliedRulesPanel.vue`)
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage (standalone CLI - builds frontend into a temporary directory, serves on
// an ephemeral 127.0.0.1 port, launches isolated headless Chromium, and cleans up):
//   node tests/frontend_evidence_index.mjs
//
// Optional screenshots into an external artifact directory:
//   EVIDENCE_INDEX_SCREENSHOT_DIR=/path/to/artifacts node tests/frontend_evidence_index.mjs
//
// Or invoke programmatically with an existing Playwright page and local URL:
//   import testEvidenceIndex from './tests/frontend_evidence_index.mjs'
//   const checks = await testEvidenceIndex(page, baseUrl)

import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, statSync } from 'node:fs'
import http from 'node:http'
import { createRequire } from 'node:module'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

export default async function testEvidenceIndex(page, base, options = {}) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const screenshotDir = options.screenshotDir || process.env.EVIDENCE_INDEX_SCREENSHOT_DIR || ''
  const screenshots = []
  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const forbiddenRuleLibCalls = []
  const now = '2026-12-21T09:30:00Z'

  function check(condition, label) {
    if (!condition) throw new Error('Assertion failed: ' + label)
    checks.push(label)
  }

  async function maybeScreenshot(filename, caption, panel) {
    if (!screenshotDir) return
    mkdirSync(screenshotDir, { recursive: true })
    const outPath = path.join(screenshotDir, filename)
    if (panel) await panel.screenshot({ path: outPath, animations: 'disabled' })
    else await page.screenshot({ path: outPath, fullPage: true })
    screenshots.push({ path: outPath, caption })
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

  async function getSearchInput(panel) {
    const host = panel.locator('[data-rules-search]')
    await host.waitFor()
    const tagName = await host.evaluate(el => el.tagName.toLowerCase())
    if (tagName === 'input' || tagName === 'textarea') return host
    return host.locator('input').first()
  }

  async function ensureAppliedRulesVisible() {
    const panel = page.locator('[data-applied-rules-panel]')
    if (!(await panel.isVisible().catch(() => false))) {
      await page.locator('[data-view-tab="overview"]').click()
      await panel.waitFor()
    }
    return panel
  }

  async function ensureEvidenceIndexVisible() {
    const panel = page.locator('[data-evidence-index-panel]')
    if (!(await panel.isVisible().catch(() => false))) {
      await page.locator('[data-view-tab="overview"]').click()
      await panel.waitFor()
    }
    return panel
  }

  // ===========================================================================
  // Pure Synthetic Fixtures (zero real business text or private data)
  // ===========================================================================
  const user = {
    id: 'qa-idx-user',
    role: 'user',
    username: 'qa_idx',
    display_name: '合成索引验收员',
    status: 'active',
  }

  const model = {
    id: 'idx-model-1',
    name: '合成审核模型',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-idx-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 1,
    max_concurrency: 1,
    supports_json_mode: true,
    temperature: 0,
  }

  const makeMaterial = (id, name, pages = 4, chars = 1800) => ({
    id,
    snapshot_file_id: id,
    material_id: id,
    name,
    display_filename: name,
    parse_status: 'parsed',
    char_count: chars,
    pages,
    purpose: 'delivery',
  })

  // 3 synthetic delivery materials (no contract files)
  const file1 = makeMaterial('idx-file-1', '合成交付文档甲.docx', 5, 2200)
  const file2 = makeMaterial('idx-file-2', '合成交付记录乙.pdf', 4, 1750)
  const file3 = makeMaterial('idx-file-3', '合成交付清册丙.xlsx', 3, 1400)
  const allMaterials = [file1, file2, file3]

  const rvGlobal = {
    id: 'v-global',
    version_id: 'v-global',
    tag_id: 'tag-global',
    tag_name: '通用',
    name: '合成通用规范 v1.0',
    status: 'published',
    is_global: true,
  }

  const rvSpecialty = {
    id: 'v-spec',
    version_id: 'v-spec',
    tag_id: 'tag-spec-1',
    tag_name: '合成专项',
    name: '合成专项规范 v2.0',
    status: 'published',
    selection_mode: 'explicit',
  }

  // 4 global points
  const globalPoints = [
    {
      id: 'g-pt-1',
      version_id: 'v-global',
      code: 'GLB-01',
      title: '合成封面目录核验',
      rule_type: 'mandatory',
      category: '合成通用',
      severity: 'normal',
      standard: '所有合成交付件应包含封面与目录页。',
      evidence_guidance: '核对首页与目录栏位是否完整。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补齐合成封面及目录页',
    },
    {
      id: 'g-pt-2',
      version_id: 'v-global',
      code: 'GLB-02',
      title: '合成编号一致核验',
      rule_type: 'mandatory',
      category: '合成通用',
      severity: 'major',
      standard: '跨文件合成批次编号应保持前后一致。',
      evidence_guidance: '交叉比对各材料抬头批次号。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '统一各交付材料批次编号',
    },
    {
      id: 'g-pt-3',
      version_id: 'v-global',
      code: 'GLB-03',
      title: '合成日期衔接核验',
      rule_type: 'mandatory',
      category: '合成通用',
      severity: 'normal',
      standard: '合成形成日期不得晚于合成归档日期。',
      evidence_guidance: '检查形成日与归档日先后关系。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '核对并修正形成与归档日期',
    },
    {
      id: 'g-pt-4',
      version_id: 'v-global',
      code: 'GLB-04',
      title: '合成签核栏目核验',
      rule_type: 'mandatory',
      category: '合成通用',
      severity: 'normal',
      standard: '合成确认表应保留完整复核栏位。',
      evidence_guidance: '查看末尾确认表栏位完整性。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补齐确认表复核栏位',
    },
  ]

  // 7 specialty points — ALL marked rule_type: 'mandatory' to guarantee specialty
  // rules are NEVER misclassified into the global group!
  const specialtyPoints = [
    {
      id: 's-pt-1',
      version_id: 'v-spec',
      code: 'SPC-01',
      title: '合成专项台账核验',
      rule_type: 'mandatory',
      category: '合成专项',
      severity: 'critical',
      standard: '专项合成台账须列出全部编号条目。',
      evidence_guidance: '逐项核对台账编号连续性。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补齐专项合成台账缺失条目',
    },
    {
      id: 's-pt-2',
      version_id: 'v-spec',
      code: 'SPC-02',
      title: '合成专项阈值核验',
      rule_type: 'mandatory',
      category: '合成专项',
      severity: 'major',
      standard: '专项合成指标数值应处于约定区间。',
      evidence_guidance: '复核指标表上下限区间。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补充专项指标达标佐证',
    },
    {
      id: 's-pt-3',
      version_id: 'v-spec',
      code: 'SPC-03',
      title: '合成专项附件核验',
      rule_type: 'mandatory',
      category: '合成专项',
      severity: 'normal',
      standard: '专项合成主表后须附校验明细表。',
      evidence_guidance: '确认明细附表已随主表提交。',
      contract_basis: '',
      requires_contract_basis: true,
      suggestion: '补充专项校验明细附表',
    },
    {
      id: 's-pt-4',
      version_id: 'v-spec',
      code: 'SPC-04',
      title: '合成专项频次核验',
      rule_type: 'mandatory',
      category: '合成专项',
      severity: 'normal',
      standard: '专项合成记录周期应满足月度要求。',
      evidence_guidance: '查看周期记录起止月份。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补齐缺失月份的专项记录',
    },
    {
      id: 's-pt-5',
      version_id: 'v-spec',
      code: 'SPC-05',
      title: '合成专项留痕核验',
      rule_type: 'mandatory',
      category: '合成专项',
      severity: 'normal',
      standard: '专项合成变更项应附变更说明记录。',
      evidence_guidance: '对照变更单与说明页。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补充变更说明留痕页',
    },
    {
      id: 's-pt-6',
      version_id: 'v-spec',
      code: 'SPC-06',
      title: '合成专项汇总核验',
      rule_type: 'mandatory',
      category: '合成专项',
      severity: 'major',
      standard: '专项合成汇总数须与分项清册一致。',
      evidence_guidance: '比对汇总页合计数与清册明细。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '核对并修正专项汇总差异',
    },
    {
      id: 's-pt-7',
      version_id: 'v-spec',
      code: 'SPC-07',
      title: '合成专项归档核验',
      rule_type: 'mandatory',
      category: '合成专项',
      severity: 'info',
      standard: '专项合成终稿应标记归档状态标识。',
      evidence_guidance: '检查终稿页眉或封底状态标识。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补充终稿归档状态标识',
    },
  ]

  const allPoints = [...globalPoints, ...specialtyPoints]

  function makeCitation(file, segId, quote) {
    return {
      snapshot_file_id: file.id,
      display_filename: file.name,
      archive_path: file.name,
      parse_version_id: 'pv-syn-1',
      segment_id: segId,
      start: 0,
      end: quote.length,
      locator_type: 'paragraph',
      locator_label: '第 1 段',
      quote,
      parse_source: 'text',
    }
  }

  const verdictOverrides = {
    'g-pt-1': { verdict: 'pass', reason: '合成封面与目录栏位完整。', suggestion: '' },
    'g-pt-2': {
      verdict: 'fail',
      reason: '合成交付文档甲与合成交付清册丙中的批次编号存在差异。',
      suggestion: '请核对并统一两份材料中的合成批次号。',
      citations: [makeCitation(file1, 'seg-g2', '合成批次号 SYN-2026-A 与清册编号不一致')],
    },
    'g-pt-3': {
      verdict: 'doubt',
      reason: '合成交付记录乙中归档日期模糊，建议结合原件复核。',
      suggestion: '请复核记录乙末页归档日期。',
      citations: [makeCitation(file2, 'seg-g3', '归档日期字迹不清，待人工核对')],
    },
    'g-pt-4': { verdict: 'pass', reason: '合成确认表复核栏位齐全。', suggestion: '' },
    's-pt-1': {
      verdict: 'fail',
      reason: '专项合成台账缺少第 4 号条目记录。',
      suggestion: '补充专项合成台账第 4 号条目并重新核对。',
      citations: [makeCitation(file1, 'seg-s1', '台账编号仅列至第 3 项，缺少第 4 项')],
    },
    's-pt-2': {
      verdict: 'missing',
      reason: '交付清册丙未附专项合成指标上下限对照数据。另请对照 SPC-01。',
      suggestion: '补充专项合成指标区间对照表。',
      citations: [makeCitation(file3, 'seg-s2', '指标对比表为空白栏位')],
    },
    's-pt-3': {
      verdict: 'doubt',
      reason: '主表提及校验明细附表，但附表页码编号需进一步确认。',
      suggestion: '确认附表页码与主表索引对应关系。',
    },
    's-pt-4': { verdict: 'pass', reason: '月度合成专项记录周期连续完整。', suggestion: '' },
    's-pt-5': { verdict: 'pass', reason: '变更说明留痕页内容完整。', suggestion: '' },
    's-pt-6': {
      verdict: 'fail',
      reason: '专项合成汇总合计数与分项清册明细加总相差 2 项。',
      suggestion: '复核分项清册并更正专项汇总数。',
      citations: [makeCitation(file3, 'seg-s6', '汇总数为 12 项，分项加总为 10 项')],
    },
    's-pt-7': { verdict: 'pass', reason: '终稿已清晰标注归档状态标识。', suggestion: '' },
  }

  function makeResultsFor(points, customOverrides = verdictOverrides) {
    return points.map(pt => {
      const ov = customOverrides[pt.id] || { verdict: 'pass', reason: '合成核验通过。', suggestion: '' }
      return {
        point_id: pt.id,
        code: pt.code,
        title: pt.title,
        category: pt.category,
        rule_type: pt.rule_type,
        severity: pt.severity,
        verdict: ov.verdict,
        method: 'ai',
        reason: ov.reason,
        suggestion: ov.suggestion ?? pt.suggestion,
        contract_basis: pt.contract_basis || '',
        citations: ov.citations || [],
      }
    })
  }

  function summarizeResults(resultList) {
    const summary = { total: resultList.length, pass: 0, fail: 0, missing: 0, doubt: 0, incomplete: 0, not_applicable: 0 }
    for (const r of resultList) {
      if (typeof summary[r.verdict] === 'number') summary[r.verdict]++
    }
    return summary
  }

  function makeCoverageFiles(totalSegs = 18) {
    const per = Math.floor(totalSegs / 3)
    return [
      { id: file1.id, name: file1.name, contract: false, status: 'complete', total_segments: per, reviewed_segments: per },
      { id: file2.id, name: file2.name, contract: false, status: 'complete', total_segments: per, reviewed_segments: per },
      { id: file3.id, name: file3.name, contract: false, status: 'complete', total_segments: totalSegs - per * 2, reviewed_segments: totalSegs - per * 2 },
    ]
  }

  function makeAuditDetail(id, opts = {}) {
    const pts = opts.points !== undefined ? opts.points : allPoints
    const res = opts.results !== undefined ? opts.results : makeResultsFor(pts)
    const totalPoints = opts.total_points ?? pts.length
    const totalGroups = opts.total_groups ?? 3
    const totalSegments = opts.total_segments ?? 18
    const reviewedSegments = opts.reviewed_segments ?? totalSegments
    const detail = {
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
      strict_full_text: false,
      fast_full_text: false,
      can_strict_review: false,
      resume_full_text: false,
      can_combine: opts.can_combine ?? false,
      combined: opts.combined ?? false,
      rerun_point_ids: opts.rerun_point_ids,
      model,
      materials: opts.materials ?? allMaterials,
      contracts: [],
      rule_versions: opts.rule_versions !== undefined ? opts.rule_versions : [rvGlobal, rvSpecialty],
      points: pts,
      summary: opts.summary || summarizeResults(res),
      results: res,
      cross_findings: [],
      non_contract_items: [],
      coverage: opts.coverage || {
        state: opts.coverage_state || 'complete',
        total_segments: totalSegments,
        reviewed_segments: reviewedSegments,
        total_files: allMaterials.length,
        reviewed_files: allMaterials.length,
        files: makeCoverageFiles(totalSegments),
        rule_review: opts.rule_review || {
          state: 'complete',
          review_unit: 'group',
          total_groups: totalGroups,
          total_units: totalSegments,
          total_points: totalPoints,
          completed_points: totalPoints,
          local_points: 0,
          checked_pairs: totalPoints * totalGroups,
          total_pairs: totalPoints * totalGroups,
          synthesized_points: totalPoints,
          synthesis_state: 'complete',
        },
      },
    }
    if (opts.evidence_index !== undefined) {
      detail.evidence_index = opts.evidence_index
    }
    return detail
  }

  // Scenario 1: Core full report (4 global + 7 specialty mandatory + evidence_index v1)
  const fullEvidenceIndexV1 = {
    version: 1,
    source_units: 18,
    source_files: 3,
    rules: [
      { point_id: 'g-pt-2', checked_units: 18, related_units: 6, conflict_units: 2, uncertain_units: 1 },
      { point_id: 's-pt-1', checked_units: 18, related_units: 5, conflict_units: 3, uncertain_units: 0 },
      { point_id: 's-pt-2', checked_units: 18, related_units: 4, conflict_units: 0, uncertain_units: 2 },
      { point_id: 's-pt-4', checked_units: 18, related_units: 3, conflict_units: 0, uncertain_units: 0 },
      // Unmatched point_id: raw identifier MUST NEVER leak to UI
      { point_id: 'pt_unmatched_internal_9981', checked_units: 18, related_units: 2, conflict_units: 1, uncertain_units: 0 },
    ],
    families: [
      // 1-based file_refs: 1 -> 合成交付文档甲.docx, 3 -> 合成交付清册丙.xlsx
      { file_refs: [1, 3], shared_units: 7, variant_units: 4 },
      // 2 -> 合成交付记录乙.pdf, 99 -> out of range safe fallback
      { file_refs: [2, 99], shared_units: 3, variant_units: 2 },
    ],
  }

  const orphanPoints = [
    {
      id: 'orph-1',
      version_id: 'v-missing-meta',
      code: 'ORP-01',
      title: '合成缺版本必审项甲',
      rule_type: 'mandatory',
      category: '合成未录组',
      severity: 'major',
      standard: '无版本快照时仍须保留冻结判定标准正文甲。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补充对应说明',
    },
    {
      id: 'orph-2',
      version_id: '',
      code: 'ORP-02',
      title: '合成缺版本必审项乙',
      rule_type: 'mandatory',
      category: '合成未录组',
      severity: 'normal',
      standard: '无版本快照时仍须保留冻结判定标准正文乙。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '核对归档页',
    },
    {
      id: 'orph-3',
      version_id: 'v-missing-meta',
      code: 'ORP-03',
      title: '合成缺版本自定项丙',
      rule_type: 'custom',
      category: '合成未录组',
      severity: 'info',
      standard: '自定核查项标准正文丙。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '确认附注',
    },
  ]

  const legacyResultsOnly = [
    {
      point_id: 'old-r-1',
      code: 'OLD-01',
      title: '合成旧结果必审项甲',
      category: '旧记录分类',
      rule_type: 'mandatory',
      severity: 'major',
      verdict: 'fail',
      method: 'ai',
      reason: '旧结果中发现编号不一致。',
      suggestion: '请修正编号。',
      contract_basis: '',
      citations: [],
    },
    {
      point_id: 'old-r-2',
      code: 'OLD-02',
      title: '合成旧结果必审项乙',
      category: '旧记录分类',
      rule_type: 'mandatory',
      severity: 'normal',
      verdict: 'pass',
      method: 'ai',
      reason: '旧结果核验通过。',
      suggestion: '',
      contract_basis: '',
      citations: [],
    },
    {
      point_id: 'old-r-3',
      code: 'OLD-03',
      title: '合成旧结果自定项丙',
      category: '旧记录分类',
      rule_type: 'custom',
      severity: 'info',
      verdict: 'doubt',
      method: 'ai',
      reason: '旧结果建议人工确认。',
      suggestion: '抽查核对。',
      contract_basis: '',
      citations: [],
    },
  ]

  // Partial results (4 out of 11 points finished)
  const partialFinishedPoints = [globalPoints[0], globalPoints[1], specialtyPoints[0], specialtyPoints[1]]
  const partialResults = makeResultsFor(partialFinishedPoints)

  // Retry subset (2 rerun points: g-pt-2 + s-pt-1)
  const rerunPointIds = ['g-pt-2', 's-pt-1']
  const retrySubsetPoints = allPoints.filter(p => rerunPointIds.includes(p.id))
  const retrySubsetResults = makeResultsFor(retrySubsetPoints, {
    'g-pt-2': { verdict: 'pass', reason: '重跑后编号已核对一致。', suggestion: '' },
    's-pt-1': { verdict: 'fail', reason: '重跑复核仍缺少第 4 号条目。', suggestion: '补充第 4 号条目' },
  })
  const retryCombinedResults = makeResultsFor(allPoints, {
    ...verdictOverrides,
    'g-pt-2': { verdict: 'pass', reason: '重跑后编号已核对一致。', suggestion: '' },
    's-pt-1': { verdict: 'fail', reason: '重跑复核仍缺少第 4 号条目。', suggestion: '补充第 4 号条目' },
  })

  const audits = {
    'idx-full-v1': makeAuditDetail('idx-full-v1', {
      title: '合成全量规则与证据索引报告',
      evidence_index: fullEvidenceIndexV1,
    }),
    'idx-legacy-no-index': makeAuditDetail('idx-legacy-no-index', {
      title: '合成无证据索引老报告',
    }),
    'idx-results-only': makeAuditDetail('idx-results-only', {
      title: '合成仅留结果旧记录',
      points: [],
      rule_versions: [],
      results: legacyResultsOnly,
      total_points: legacyResultsOnly.length,
    }),
    'idx-no-rule-versions': makeAuditDetail('idx-no-rule-versions', {
      title: '合成缺规则版本快照报告',
      points: orphanPoints,
      rule_versions: [],
      results: makeResultsFor(orphanPoints, {
        'orph-1': { verdict: 'fail', reason: '缺少必要栏目。', suggestion: '补齐栏目' },
        'orph-2': { verdict: 'pass', reason: '归档页完整。', suggestion: '' },
        'orph-3': { verdict: 'doubt', reason: '附注待确认。', suggestion: '人工复核' },
      }),
    }),
    'idx-partial-results': makeAuditDetail('idx-partial-results', {
      title: '合成部分结果报告',
      status: 'partial_success',
      results: partialResults,
      rule_review: {
        state: 'incomplete',
        review_unit: 'group',
        total_groups: 3,
        total_units: 18,
        total_points: allPoints.length,
        completed_points: 4,
        local_points: 0,
        checked_pairs: 12,
        total_pairs: allPoints.length * 3,
        synthesized_points: 4,
        synthesis_state: 'incomplete',
      },
    }),
    'idx-zero-results': makeAuditDetail('idx-zero-results', {
      title: '合成零结果中断报告',
      status: 'interrupted',
      results: [],
      summary: { total: 0, pass: 0, fail: 0, missing: 0, doubt: 0, incomplete: 0 },
      rule_review: {
        state: 'incomplete',
        review_unit: 'group',
        total_groups: 3,
        total_units: 18,
        total_points: allPoints.length,
        completed_points: 0,
        local_points: 0,
        checked_pairs: 0,
        total_pairs: allPoints.length * 3,
        synthesized_points: 0,
        synthesis_state: 'incomplete',
      },
    }),
    'idx-retry-subset': makeAuditDetail('idx-retry-subset', {
      title: '合成局部重跑报告',
      mode: 'retry',
      can_combine: true,
      combined: false,
      rerun_point_ids: rerunPointIds,
      points: retrySubsetPoints,
      results: retrySubsetResults,
    }),
    'idx-retry-subset::combined': makeAuditDetail('idx-retry-subset', {
      title: '合成局部重跑报告',
      mode: 'retry',
      can_combine: true,
      combined: true,
      rerun_point_ids: rerunPointIds,
      points: allPoints,
      results: retryCombinedResults,
    }),
    'idx-unknown-version': makeAuditDetail('idx-unknown-version', {
      title: '合成未知版本证据索引报告',
      evidence_index: {
        version: 2,
        source_units: 24,
        source_files: 3,
        rules: [{ point_id: 'g-pt-1', checked_units: 24, related_units: 3, conflict_units: 1, uncertain_units: 0 }],
        families: [{ file_refs: [1, 2], shared_units: 4, variant_units: 2 }],
      },
    }),
    'idx-empty-v1': makeAuditDetail('idx-empty-v1', {
      title: '合成空列表证据索引报告',
      evidence_index: {
        version: 1,
        source_units: 0,
        source_files: 0,
        rules: [],
        families: [],
      },
    }),
  }

  const list = items => ({ items, total: items.length, page: 1, page_size: 30 })

  async function respond(route) {
    const req = route.request()
    const rawUrl = req.url()
    const urlObj = new URL(rawUrl)
    const pathPart = urlObj.pathname.replace(/^\/api\//, '')
    const ok = data => route.fulfill({ json: { code: 0, data } })

    if (req.method() !== 'GET') {
      unexpectedWrites.push(`${req.method()} ${pathPart}`)
    }

    // Explicitly detect any forbidden live rule-library lookups!
    if (
      pathPart === 'tags' ||
      pathPart.startsWith('tags/') ||
      pathPart === 'rule-versions' ||
      pathPart.startsWith('rule-versions/') ||
      pathPart === 'rules/mandatory' ||
      pathPart.startsWith('rules/')
    ) {
      forbiddenRuleLibCalls.push(`${req.method()} /api/${pathPart}`)
      return ok(list([]))
    }

    if (pathPart === 'auth/me') return ok(user)
    if (pathPart === 'workbench') return ok({ todos: [], projects: [], submissions: [] })
    if (pathPart === 'ai-tasks') return ok({ items: [] })
    if (pathPart === 'models') return ok(list([model]))
    if (pathPart === 'approval-projects') return ok(list([]))
    if (pathPart === 'approvals') return ok(list([]))
    if (pathPart.startsWith('approval-source/')) {
      return ok({ has_approval: false, approval: null, project_id: '', can_submit: false })
    }

    if (pathPart.startsWith('audits/')) {
      const rest = pathPart.slice('audits/'.length)
      if (rest.endsWith('/lineage') && req.method() === 'GET') return ok({ items: [] })
      if (rest.endsWith('/progress') && req.method() === 'GET') {
        const id = rest.slice(0, -'/progress'.length)
        const d = audits[id]
        if (d) {
          return ok({
            status: d.status,
            stage: d.status === 'completed' ? 'finished' : 'interrupted',
            stage_label: d.status === 'completed' ? '已完成' : '已中断',
            done_points: d.results.length,
            total_points: d.points.length,
            updated_at: now,
          })
        }
      }
      const snapMatch = rest.match(/^([^/]+)\/snapshots\/([^/]+)\/text$/)
      if (snapMatch && req.method() === 'GET') {
        return ok({
          items: [
            {
              id: 'seg-syn-1',
              text: '合成快照正文：本段用于回归校验展示。',
              locator_type: 'paragraph',
              locator_label: '第 1 段',
            },
          ],
          total: 1,
          page: 1,
          page_size: 30,
          parse_version_id: 'pv-syn-1',
        })
      }
      if (!rest.includes('/') && req.method() === 'GET') {
        const isCombinedView = urlObj.searchParams.get('view') === 'combined'
        const lookupKey = isCombinedView && audits[`${rest}::combined`] ? `${rest}::combined` : rest
        if (audits[lookupKey]) return ok(audits[lookupKey])
      }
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
    // Establish isolated synthetic session
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto(base + '/login')
    await page.evaluate(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-session'))

    // =========================================================================
    // Scenario 1: Core full scenario (4 global + 7 specialty mandatory + evidence_index v1)
    // =========================================================================
    await page.goto(base + '/audits/idx-full-v1')
    const coveragePanel = page.locator('[data-audit-coverage]')
    const rulesPanel = page.locator('[data-applied-rules-panel]')
    const indexPanel = page.locator('[data-evidence-index-panel]')

    await coveragePanel.waitFor()
    await rulesPanel.waitFor()
    await indexPanel.waitFor()

    // 1a: Coverage panel & completion state unaffected
    const covText = await coveragePanel.innerText()
    check(
      covText.includes('核验完成') &&
      covText.includes('规则与证据组核验 33 / 33 · 跨材料综合 11 / 11 项') &&
      covText.includes('18 / 18 段'),
      'S1: AuditCoveragePanel completion state and group counts remain unaffected',
    )

    // 1b: Applied Rules visible on first screen with exact 4 global + 7 specialty (never misclassified)
    const allRuleRows = rulesPanel.locator('[data-applied-rule-row]')
    await allRuleRows.first().waitFor()
    const globalGroup = rulesPanel.locator('[data-applied-rule-group][data-group-kind="global"]')
    const specialtyGroup = rulesPanel.locator('[data-applied-rule-group][data-group-kind="specialty"]')
    const unrecordedGroup = rulesPanel.locator('[data-applied-rule-group][data-group-kind="unrecorded"]')

    check(
      await allRuleRows.count() === 11 &&
      await globalGroup.count() === 1 &&
      await specialtyGroup.count() === 1 &&
      await unrecordedGroup.count() === 0,
      'S1: applied rules panel opens on first screen with 11 rows (1 global group, 1 specialty group, 0 unrecorded)',
    )

    const globalRowCount = await globalGroup.locator('[data-applied-rule-row]').count()
    const specialtyRowCount = await specialtyGroup.locator('[data-applied-rule-row]').count()
    const globalGroupText = await globalGroup.innerText()
    const specialtyGroupText = await specialtyGroup.innerText()

    check(
      globalRowCount === 4 &&
      specialtyRowCount === 7 &&
      !globalGroupText.includes('SPC-') &&
      !globalGroupText.includes('合成专项') &&
      specialtyGroupText.includes('SPC-01') &&
      specialtyGroupText.includes('SPC-07') &&
      !specialtyGroupText.includes('GLB-') &&
      !specialtyGroupText.includes('全局必审'),
      'S1: 4 global rules and 7 mandatory-typed specialty rules stay strictly separated (zero misclassification into global)',
    )

    const rulesSummaryText = await rulesPanel.locator('[data-applied-rules-summary]').innerText()
    check(
      rulesSummaryText.includes('11') &&
      rulesSummaryText.includes('4') &&
      rulesSummaryText.includes('7'),
      'S1: applied rules summary reflects 11 total, 4 global, and 7 specialty counts',
    )

    // 1c: Rule codes, titles, actual verdicts (fail/missing/doubt/pass), and frozen standard viewer
    const spc1Row = rulesPanel.locator('[data-applied-rule-row][data-point-id="s-pt-1"]')
    const spc2Row = rulesPanel.locator('[data-applied-rule-row][data-point-id="s-pt-2"]')
    const glb3Row = rulesPanel.locator('[data-applied-rule-row][data-point-id="g-pt-3"]')
    const glb1Row = rulesPanel.locator('[data-applied-rule-row][data-point-id="g-pt-1"]')

    check(
      (await spc1Row.locator('[data-rule-code]').innerText()).includes('SPC-01') &&
      (await spc1Row.locator('[data-rule-title]').innerText()).includes('合成专项台账核验') &&
      (await spc1Row.locator('[data-rule-verdict-badge]').innerText()).includes('不符') &&
      (await spc2Row.locator('[data-rule-verdict-badge]').innerText()).includes('缺项') &&
      /证据不足|待核对/.test(await glb3Row.locator('[data-rule-verdict-badge]').innerText()) &&
      (await glb1Row.locator('[data-rule-verdict-badge]').innerText()).includes('通过'),
      'S1: rule rows display visible codes, titles, and actual verdict badges (fail/missing/doubt/pass)',
    )

    await spc1Row.locator('[data-toggle-standard]').click()
    const spc1Std = spc1Row.locator('[data-rule-standard-detail]')
    await spc1Std.waitFor()
    check(
      (await spc1Std.innerText()).includes('专项合成台账须列出全部编号条目。'),
      'S1: clicking 查看标准 expands frozen standard detail text',
    )

    await maybeScreenshot('01-full-first-screen.png', '核心全量报告首屏（本次审核规则 4通用+7专项 与 证据索引摘要）')
    await maybeScreenshot('01-applied-rules.png', '本次审核规则与判定标准（合成数据）', rulesPanel)

    // Collapse & expand toggle on applied rules panel
    const rulesToggle = rulesPanel.locator('[data-applied-rules-toggle]')
    await rulesToggle.click()
    check(await rulesPanel.locator('[data-applied-rule-row]').count() === 0, 'S1: applied rules toggle collapses list')
    await rulesToggle.click()
    await rulesPanel.locator('[data-applied-rule-row]').first().waitFor()
    check(await rulesPanel.locator('[data-applied-rule-row]').count() === 11, 'S1: applied rules toggle re-expands all 11 rows')

    check(await rulesPanel.locator('[data-point-id="s-pt-3"] [data-rule-needs-contract]').count() === 1,
      'S1: contract-dependent rule is visible next to the frozen rule')
    // 1d: Group filters & keyword search
    await rulesPanel.locator('[data-rules-group-filter="global"]').click()
    check(
      await rulesPanel.locator('[data-applied-rule-row]').count() === 4 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="specialty"]').count() === 0,
      'S1: global group filter narrows to 4 global rules',
    )
    await rulesPanel.locator('[data-rules-group-filter="specialty"]').click()
    check(
      await rulesPanel.locator('[data-applied-rule-row]').count() === 7 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="global"]').count() === 0,
      'S1: specialty group filter narrows to 7 specialty rules',
    )
    await rulesPanel.locator('[data-rules-group-filter="all"]').click()
    check(await rulesPanel.locator('[data-applied-rule-row]').count() === 11, 'S1: all group filter restores 11 rules')

    const searchInput = await getSearchInput(rulesPanel)
    await searchInput.fill('阈值')
    check(
      await rulesPanel.locator('[data-applied-rule-row]').count() === 1 &&
      (await rulesPanel.locator('[data-applied-rule-row]').first().innerText()).includes('SPC-02'),
      'S1: keyword search matches specialty rule SPC-02',
    )
    await searchInput.fill('')
    check(await rulesPanel.locator('[data-applied-rule-row]').count() === 11, 'S1: clearing search restores 11 rules')

    // 1e: Jump to point detail ("定位明细") stays compatible with pre-existing verdict filter on results tab
    await page.locator('[data-view-tab="results"]').click()
    await page.locator('[data-result-point]').first().waitFor()
    // Apply verdict filter = 通过 (pass) so fail point s-pt-1 is filtered out
    const verdictSelect = page.locator('.results-toolbar .el-select').first()
    await verdictSelect.click()
    await page.locator('.el-select-dropdown__item:visible').filter({ hasText: /^通过$/ }).first().click()
    check(
      await page.locator('[data-result-point][data-point-id="s-pt-1"]').count() === 0 &&
      await page.locator('[data-result-point][data-point-id="g-pt-1"]').count() === 1,
      'S1: pre-applied pass verdict filter hides fail point s-pt-1 in results tab',
    )

    // Jump from applied rules panel to fail point s-pt-1
    await ensureAppliedRulesVisible()
    await rulesPanel.locator('[data-applied-rule-row][data-point-id="s-pt-1"] [data-jump-rule-result]').click()
    const jumpedCard = page.locator('[data-result-point][data-point-id="s-pt-1"]')
    await jumpedCard.waitFor()
    check(
      await page.locator('[data-view-tab="results"]').getAttribute('aria-pressed') === 'true' &&
      await jumpedCard.isVisible(),
      'S1: clicking 定位明细 jumps to 逐点核验明细 and reveals s-pt-1 even when a conflicting verdict filter was active',
    )

    check(await page.locator('[data-result-point]').count() === 1,
      'S1: jump matches the exact frozen point even if another result mentions its code')
    check(await jumpedCard.evaluate(el => el.getBoundingClientRect().top >= 0 && el.getBoundingClientRect().top < innerHeight),
      'S1: the selected result scrolls into the desktop viewport')
    // Verify inline [data-point-evidence-index] inside point detail card
    const pointIdxEl = jumpedCard.locator('[data-point-evidence-index]')
    await pointIdxEl.waitFor()
    const pointIdxText = await pointIdxEl.innerText()
    check(
      pointIdxText.includes('18') &&
      pointIdxText.includes('5') &&
      pointIdxText.includes('3') &&
      !pointIdxText.includes('已读完') &&
      !pointIdxText.includes('判定准确率'),
      'S1: point detail card displays inline [data-point-evidence-index] counts cleanly with neutral wording',
    )

    // 1f: Evidence Index Panel (v1 summary, neutral note, rules aggregation, unmatched point_id safety, families, file jump)
    await ensureEvidenceIndexVisible()
    check(
      await indexPanel.getAttribute('data-evidence-index-state') === 'v1',
      'S1: evidence index panel exposes data-evidence-index-state="v1"',
    )
    const idxSummaryText = await indexPanel.locator('[data-evidence-index-summary]').innerText()
    const idxNoteText = await indexPanel.locator('[data-evidence-index-note]').innerText()
    check(
      idxSummaryText.includes('18') &&
      idxSummaryText.includes('3'),
      'S1: evidence index summary displays source_units (18) and source_files (3)',
    )
    check(
      idxNoteText.trim().length > 0 &&
      !idxNoteText.includes('已读完') &&
      !idxNoteText.includes('判定准确率'),
      'S1: evidence index neutral note omits forbidden wording (已读完 / 判定准确率)',
    )

    const idxToggle = indexPanel.locator('[data-evidence-index-toggle]')
    check(
      await idxToggle.getAttribute('aria-expanded') === 'false',
      'S1: evidence index details are collapsed by default',
    )
    await idxToggle.click()
    await indexPanel.locator('[data-evidence-index-rules]').waitFor()
    await indexPanel.locator('[data-evidence-index-families]').waitFor()
    check(
      await idxToggle.getAttribute('aria-expanded') === 'true',
      'S1: clicking evidence index toggle expands rules and families sections',
    )

    const idxRuleRows = indexPanel.locator('[data-evidence-index-rule]')
    const idxPanelFullText = await indexPanel.innerText()
    check(
      await idxRuleRows.count() === 5 &&
      !idxPanelFullText.includes('pt_unmatched_internal_9981') &&
      !idxPanelFullText.includes('已读完') &&
      !idxPanelFullText.includes('判定准确率') &&
      idxPanelFullText.includes('审核点 #'),
      'S1: evidence index lists 5 rule stats, sanitizes unmatched point_id (no raw ID leak), and keeps wording neutral',
    )

    const idxFamilyRows = indexPanel.locator('[data-evidence-index-family]')
    check(await idxFamilyRows.count() === 2, 'S1: evidence index lists 2 similar-material families')

    const fam1Text = await idxFamilyRows.nth(0).innerText()
    const fam2Text = await idxFamilyRows.nth(1).innerText()
    check(
      fam1Text.includes('合成交付文档甲.docx') &&
      fam1Text.includes('合成交付清册丙.xlsx') &&
      !fam1Text.includes('合成交付记录乙.pdf') &&
      fam1Text.includes('7') &&
      fam1Text.includes('4'),
      'S1: family 1 maps 1-based file_refs [1, 3] accurately to 1st and 3rd delivery materials with shared/variant counts',
    )
    check(
      fam2Text.includes('合成交付记录乙.pdf') &&
      fam2Text.includes('#99') &&
      !fam2Text.includes('undefined') &&
      !fam2Text.includes('idx-file-'),
      'S1: family 2 maps valid ref 2 and safely falls back for out-of-range file_ref 99 without crashing or leaking IDs',
    )

    await maybeScreenshot('02-evidence-index-expanded.png', '证据索引与同类材料对照展开态（含未匹配规则脱敏与越界材料回退）')
    await checkDesktopFit('S1 full report with evidence index expanded')

    // Verify jump from evidence index rule row to point detail
    const idxJumpBtn = indexPanel.locator('[data-evidence-index-rule]').filter({ hasText: 'GLB-02' }).locator('[data-evidence-rule-jump]')
    await idxJumpBtn.click()
    await page.locator('[data-result-point][data-point-id="g-pt-2"]').waitFor()
    check(
      await page.locator('[data-view-tab="results"]').getAttribute('aria-pressed') === 'true' &&
      await page.locator('[data-result-point][data-point-id="g-pt-2"]').isVisible(),
      'S1: clicking [data-evidence-rule-jump] jumps to corresponding point result in 逐点核验明细',
    )

    // Verify clicking a family material file switches into directory check and opens that material
    await ensureEvidenceIndexVisible()
    if ((await indexPanel.locator('[data-evidence-index-toggle]').getAttribute('aria-expanded')) === 'false') {
      await indexPanel.locator('[data-evidence-index-toggle]').click()
      await indexPanel.locator('[data-evidence-index-families]').waitFor()
    }
    const familyFileBtn = indexPanel.locator('[data-evidence-family-file]').filter({ hasText: '合成交付清册丙.xlsx' }).first()
    await familyFileBtn.click()
    await page.locator('[data-view-tab="directory"][aria-pressed="true"]').waitFor()
    const dirSurfaceText = await page.locator('.surface.is-dir-check').innerText()
    check(
      dirSurfaceText.includes('合成交付清册丙.xlsx'),
      'S1: clicking [data-evidence-family-file] switches to directory review mode and opens 合成交付清册丙.xlsx',
    )
    await checkDesktopFit('S1 directory check after family material click')

    // =========================================================================
    // Scenario 2: Legacy report without evidence_index (frozen points + rule_versions intact)
    // =========================================================================
    await page.goto(base + '/audits/idx-legacy-no-index')
    await coveragePanel.waitFor()
    await rulesPanel.waitFor()
    check(
      await page.locator('[data-evidence-index-panel]').count() === 0,
      'S2: legacy report without evidence_index does not render [data-evidence-index-panel]',
    )
    check(
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="global"] [data-applied-rule-row]').count() === 4 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="specialty"] [data-applied-rule-row]').count() === 7,
      'S2: legacy report still renders applied rules on first screen (4 global + 7 specialty)',
    )
    const s2Row = rulesPanel.locator('[data-applied-rule-row][data-point-id="g-pt-1"]')
    await s2Row.locator('[data-toggle-standard]').click()
    check(
      (await s2Row.locator('[data-rule-standard-detail]').innerText()).includes('所有合成交付件应包含封面与目录页。'),
      'S2: legacy report allows inspecting frozen rule standards',
    )
    await checkDesktopFit('S2 legacy no evidence_index')

    // =========================================================================
    // Scenario 3: Older record with ONLY results (points: [], rule_versions: [], no evidence_index)
    // =========================================================================
    await page.goto(base + '/audits/idx-results-only')
    await coveragePanel.waitFor()
    await rulesPanel.waitFor()
    const s3Text = await rulesPanel.innerText()
    check(
      await page.locator('[data-evidence-index-panel]').count() === 0 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="global"]').count() === 0 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="unrecorded"]').count() === 1 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="unrecorded"] [data-applied-rule-row]').count() === 3 &&
      s3Text.includes('OLD-01') &&
      s3Text.includes('OLD-03') &&
      (s3Text.includes('未记录') || s3Text.includes('旧记录')),
      'S3: results-only legacy report falls back to results in unrecorded group, does not classify mandatory as global, and states versions unrecorded',
    )
    await checkDesktopFit('S3 results-only fallback')

    // =========================================================================
    // Scenario 4: Missing rule_versions but has points (including rule_type: 'mandatory')
    // =========================================================================
    await page.goto(base + '/audits/idx-no-rule-versions')
    await coveragePanel.waitFor()
    await rulesPanel.waitFor()
    const s4Text = await rulesPanel.innerText()
    check(
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="global"]').count() === 0 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="unrecorded"]').count() === 1 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="unrecorded"] [data-applied-rule-row]').count() === 3 &&
      s4Text.includes('未记录规则版本') &&
      s4Text.includes('ORP-01'),
      'S4: points without rule_versions go into unrecorded group without misclassifying mandatory points as global',
    )
    const s4Row = rulesPanel.locator('[data-applied-rule-row][data-point-id="orph-1"]')
    await s4Row.locator('[data-toggle-standard]').click()
    check(
      (await s4Row.locator('[data-rule-standard-detail]').innerText()).includes('无版本快照时仍须保留冻结判定标准正文甲。'),
      'S4: unrecorded-version points still show frozen standard detail',
    )
    await checkDesktopFit('S4 missing rule_versions')

    // =========================================================================
    // Scenario 5: Partial results (4/11) and Zero results (0/11)
    // =========================================================================
    // 5a: Partial results
    await page.goto(base + '/audits/idx-partial-results')
    await coveragePanel.waitFor()
    await rulesPanel.waitFor()
    const s5aRows = rulesPanel.locator('[data-applied-rule-row]')
    const s5aPendingBadges = rulesPanel.locator('[data-rule-verdict-badge]').filter({ hasText: '尚未核定' })
    const s5aJumpBtns = rulesPanel.locator('[data-jump-rule-result]')
    check(
      await s5aRows.count() === 11 &&
      await s5aPendingBadges.count() === 7 &&
      await s5aJumpBtns.count() === 4 &&
      (await rulesPanel.locator('[data-applied-rule-row][data-point-id="s-pt-1"] [data-rule-verdict-badge]').innerText()).includes('不符') &&
      (await rulesPanel.locator('[data-applied-rule-row][data-point-id="s-pt-7"] [data-rule-verdict-badge]').innerText()).includes('尚未核定'),
      'S5a: partial results show actual verdicts for 4 completed rules and 尚未核定 for the remaining 7',
    )
    await checkDesktopFit('S5a partial results')

    // 5b: Zero results (interrupted)
    await page.goto(base + '/audits/idx-zero-results')
    await coveragePanel.waitFor()
    await rulesPanel.waitFor()
    const s5bPendingBadges = rulesPanel.locator('[data-rule-verdict-badge]').filter({ hasText: '尚未核定' })
    check(
      await rulesPanel.locator('[data-applied-rule-row]').count() === 11 &&
      await s5bPendingBadges.count() === 11 &&
      await rulesPanel.locator('[data-jump-rule-result]').count() === 0,
      'S5b: zero-result report marks all 11 rules as 尚未核定 with no jump buttons',
    )
    const s5bRow = rulesPanel.locator('[data-applied-rule-row][data-point-id="s-pt-3"]')
    await s5bRow.locator('[data-toggle-standard]').click()
    check(
      (await s5bRow.locator('[data-rule-standard-detail]').innerText()).includes('专项合成主表后须附校验明细表。'),
      'S5b: zero-result report still allows viewing frozen standard text',
    )
    await checkDesktopFit('S5b zero results')

    // =========================================================================
    // Scenario 6: Partial rerun & combined view toggle (mode: 'retry', can_combine: true)
    // =========================================================================
    await page.goto(base + '/audits/idx-retry-subset')
    await page.locator('[data-report-scope]').waitFor()
    await rulesPanel.waitFor()
    check(
      await page.locator('[data-report-scope]').getAttribute('data-combined') === 'false' &&
      await rulesPanel.locator('[data-applied-rule-row]').count() === 2 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="global"] [data-applied-rule-row]').count() === 1 &&
      await rulesPanel.locator('[data-applied-rule-group][data-group-kind="specialty"] [data-applied-rule-row]').count() === 1,
      'S6: retry-only view displays only the 2 rerun subset rules (1 global + 1 specialty)',
    )

    // Switch to combined full report view
    await page.locator('[data-switch-report-view]').click()
    await page.locator('[data-report-scope][data-combined="true"]').waitFor()
    await page.waitForFunction(() => document.querySelectorAll('[data-applied-rule-row]').length === 11)

    const rerunRowText = await rulesPanel.locator('[data-applied-rule-row][data-point-id="s-pt-1"]').innerText()
    const inheritedRowText = await rulesPanel.locator('[data-applied-rule-row][data-point-id="g-pt-1"]').innerText()
    check(
      await rulesPanel.locator('[data-applied-rule-row]').count() === 11 &&
      rerunRowText.includes('本次重跑') &&
      !rerunRowText.includes('沿用快照') &&
      inheritedRowText.includes('沿用快照') &&
      !inheritedRowText.includes('本次重跑'),
      'S6: combined view displays all 11 rules and distinguishes 本次重跑 vs 沿用快照',
    )
    await maybeScreenshot('03-retry-combined.png', '局部重跑切换完整视图（区分本次重跑与沿用快照）')
    await checkDesktopFit('S6 retry combined view')

    // Switch back to retry-only view
    await page.locator('[data-switch-report-view]').click()
    await page.locator('[data-report-scope][data-combined="false"]').waitFor()
    await page.waitForFunction(() => document.querySelectorAll('[data-applied-rule-row]').length === 2)
    check(
      await rulesPanel.locator('[data-applied-rule-row]').count() === 2,
      'S6: switching back from combined view restores the 2 rerun subset rules',
    )

    // =========================================================================
    // Scenario 7: Unknown evidence_index version (v2) & Empty v1 boundary
    // =========================================================================
    // 7a: Unknown version = 2
    await page.goto(base + '/audits/idx-unknown-version')
    await coveragePanel.waitFor()
    await indexPanel.waitFor()
    check(
      await indexPanel.getAttribute('data-evidence-index-state') === 'unsupported' &&
      await indexPanel.locator('[data-evidence-index-unsupported]').isVisible() &&
      await indexPanel.locator('[data-evidence-index-rules]').count() === 0 &&
      await indexPanel.locator('[data-evidence-index-families]').count() === 0 &&
      await indexPanel.locator('[data-evidence-index-toggle]').count() === 0 &&
      (await coveragePanel.innerText()).includes('核验完成'),
      'S7a: unknown evidence_index version 2 shows unsupported notice, skips v1 details, and leaves coverage intact',
    )
    await page.locator('[data-view-tab="results"]').click()
    await page.locator('[data-result-point]').first().waitFor()
    check(
      await page.locator('[data-point-evidence-index]').count() === 0,
      'S7a: unknown evidence_index version 2 does not render v1 per-point summaries',
    )
    await checkDesktopFit('S7a unknown evidence_index v2')

    // 7b: Empty v1 lists (rules: [], families: [])
    await page.goto(base + '/audits/idx-empty-v1')
    await coveragePanel.waitFor()
    await indexPanel.waitFor()
    check(
      await indexPanel.getAttribute('data-evidence-index-state') === 'v1',
      'S7b: empty v1 evidence_index renders in v1 state',
    )
    await indexPanel.locator('[data-evidence-index-toggle]').click()
    await indexPanel.locator('[data-evidence-index-rules]').waitFor()
    await indexPanel.locator('[data-evidence-index-families]').waitFor()
    check(
      await indexPanel.locator('[data-evidence-index-rule]').count() === 0 &&
      await indexPanel.locator('[data-evidence-index-family]').count() === 0,
      'S7b: empty v1 evidence_index expands cleanly with 0 rule rows and 0 family rows',
    )
    await checkDesktopFit('S7b empty v1 evidence_index')

    // =========================================================================
    // Scenario 8: Zero errors, zero unexpected writes, zero rule-library calls
    // =========================================================================
    check(
      forbiddenRuleLibCalls.length === 0,
      'S8: zero live rule-library API requests (/api/tags, /api/rule-versions, /api/rules/mandatory)' +
        (forbiddenRuleLibCalls.length ? ': ' + forbiddenRuleLibCalls.join('; ') : ''),
    )
    check(
      pageErrors.length === 0,
      'S8: zero pageerror exceptions' + (pageErrors.length ? ': ' + pageErrors.join('; ') : ''),
    )
    check(
      consoleErrors.length === 0,
      'S8: zero console.error logs' + (consoleErrors.length ? ': ' + consoleErrors.join('; ') : ''),
    )
    check(
      unexpectedWrites.length === 0,
      'S8: zero unexpected API write requests' + (unexpectedWrites.length ? ': ' + unexpectedWrites.join('; ') : ''),
    )

    if (screenshots.length) {
      for (const s of screenshots) {
        console.log(`Screenshot: ${s.path} | ${s.caption}`)
      }
    }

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
  const tmpDir = mkdtempSync(path.join(os.tmpdir(), 'ai-audit-fe-idx-'))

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

    const checks = await testEvidenceIndex(page, started.baseUrl)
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
