// Synthetic PC browser regression tests for TEN-1222
// (review_group, check_method, file_checks[], table_review.score_mode='arithmetic',
//  coverage.local_units, coverage.rule_review.local_pairs/ai_pairs,
//  and review_parts[].reading_method='local').
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage (standalone CLI - builds frontend into a temporary directory, serves on
// an ephemeral 127.0.0.1 port, launches isolated headless Chromium, and cleans up):
//   node tests/frontend_ten_1222.mjs
//
// Or invoke programmatically with an existing Playwright page and local URL:
//   import testTen1222 from './tests/frontend_ten_1222.mjs'
//   const checks = await testTen1222(page, baseUrl)

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testTen1222(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const forbiddenRuleLibCalls = []

  const now = '2026-12-22T06:00:00Z'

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
    id: 'qa-ten-user',
    role: 'user',
    username: 'qa_ten',
    display_name: '合成验收测试员',
    status: 'active',
  }

  const model = {
    id: 'ten-model-1',
    name: '合成核验模型甲',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-ten-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 1,
    max_concurrency: 2,
    supports_json_mode: true,
    temperature: 0,
  }

  const makeFile = (id, name, pages = 3, chars = 1500) => ({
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

  const f1 = makeFile('f1', '合成交付件甲.docx', 4, 1800)
  const f2 = makeFile('f2', '合成交付件乙.docx', 3, 1500)
  const f3 = makeFile('f3', '合成交付件丙.docx', 2, 1200)
  const allFiles = [f1, f2, f3]

  const ruleVersions = [
    {
      version_id: 'v-ten-glb',
      id: 'v-ten-glb',
      tag_id: 'global',
      tag_name: '通用',
      name: '合成通用 v1',
      status: 'published',
      is_global: true,
    },
    {
      version_id: 'v-ten-spc',
      id: 'v-ten-spc',
      tag_id: 'spec',
      tag_name: '合成专项',
      name: '合成专项 v2',
      status: 'published',
      selection_mode: 'explicit',
    },
  ]

  function makeCitation(file, quote, locator, cell) {
    return {
      ...(cell ? { cell } : {}),
      snapshot_file_id: file.id,
      display_filename: file.name,
      archive_path: file.name,
      parse_version_id: 'pv-' + file.id,
      segment_id: 'seg-' + file.id + '-1',
      start: 0,
      end: quote.length,
      locator_type: cell ? 'table_cell' : 'paragraph',
      locator_label: locator,
      quote,
      parse_source: 'text',
    }
  }

  // T1/T3 rules with review_group & check_method coverage
  const tenPoints = [
    {
      id: 'tp-1',
      version_id: 'v-ten-glb',
      code: 'G-01',
      title: '合成条目完整性核对',
      category: '通用',
      review_group: '材料与引用',
      rule_type: 'mandatory',
      severity: 'critical',
      standard: '交付件须包含全部合成必选条目',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补齐缺失条目后复核',
    },
    {
      id: 'tp-2',
      version_id: 'v-ten-glb',
      code: 'G-02',
      title: '合成日期与频次一致',
      category: '通用',
      review_group: '日期与频次',
      rule_type: 'mandatory',
      severity: 'major',
      standard: '落款日期与周期频次须前后一致',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '统一日期与频次记载',
    },
    {
      id: 'tp-3',
      version_id: 'v-ten-spc',
      code: 'S-01',
      title: '合成分项评分核算',
      category: '专项',
      review_group: '评分核算',
      rule_type: 'mandatory',
      severity: 'major',
      standard: '分项得分与总计须吻合',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '复核分项得分与总计',
    },
    {
      id: 'tp-4',
      version_id: 'v-ten-spc',
      code: 'S-02',
      title: '合成归档说明核验',
      category: '专项',
      rule_type: 'mandatory',
      severity: 'normal',
      standard: '归档说明须清晰可查',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补充归档说明',
    },
  ]

  // Legacy rules without any TEN-1222 fields
  const legacyPoints = tenPoints.map((p) => {
    const copy = { ...p }
    delete copy.review_group
    return copy
  })

  function makeTenT1Results() {
    return [
      {
        ...tenPoints[0],
        point_id: 'tp-1',
        verdict: 'fail',
        // Intentionally keep method: 'ai' while check_method: 'local' to ensure
        // check_method='local' displays 本地分析 instead of AI 核验.
        method: 'ai',
        check_method: 'local',
        reason: '全批综合发现合成交付件乙缺少关键条目',
        suggestion: '补充合成交付件乙缺少的关键条目',
        file_checks: [
          { file_id: 'f1', verdict: 'pass', reason: '本文件条目齐全' },
          { file_id: 'f2', verdict: 'fail', reason: '本文件缺少关键项' },
          // Intentionally omit f3!
        ],
        citations: [
          makeCitation(f1, '合成交付件甲核心条目一至三均已登记', '第 1 页第 2 段'),
          makeCitation(f2, '合成交付件乙仅列条目一，缺关键条目二', '第 1 页第 4 段'),
          makeCitation(f3, '合成交付件丙附注说明条目范围', '第 1 页第 1 段'),
        ],
      },
      {
        ...tenPoints[1],
        point_id: 'tp-2',
        verdict: 'pass',
        method: 'ai',
        check_method: 'hybrid',
        reason: '合成日期与频次校验通过',
        suggestion: '',
        citations: [makeCitation(f1, '合成周期为每季度一次，日期 2026-12-01', '第 2 页第 1 段')],
      },
      {
        ...tenPoints[2],
        point_id: 'tp-3',
        verdict: 'doubt',
        method: 'ai',
        check_method: 'ai',
        reason: '合成评分口径需结合原表复核',
        suggestion: '人工核对评分口径',
        citations: [makeCitation(f2, '合成评分口径按表二合计计入', '第 2 页第 3 段')],
      },
      {
        ...tenPoints[3],
        point_id: 'tp-4',
        verdict: 'pass',
        method: 'ai',
        // check_method & review_group intentionally omitted
        reason: '合成归档说明完整',
        suggestion: '',
        citations: [],
      },
    ]
  }

  function makePassResults(pts = legacyPoints) {
    return pts.map((p, idx) => ({
      ...p,
      point_id: p.id,
      verdict: 'pass',
      method: 'ai',
      reason: `合成规则 ${p.code} 核对一致`,
      suggestion: '',
      citations: idx === 0 ? [makeCitation(f1, '合成旧版正文段落甲', '第 1 页第 1 段')] : [],
    }))
  }

  function buildAuditPayload(id, opts) {
    const pts = opts.points || tenPoints
    const resList = opts.results || makePassResults(pts)
    const countVerdict = (v) => resList.filter((r) => r.verdict === v).length
    const totalSegments = opts.totalSegments ?? 12
    const reviewedSegments = opts.reviewedSegments ?? totalSegments
    const isRunning = opts.status === 'running'

    const ruleReview = {
      state: opts.ruleState ?? (isRunning ? 'running' : 'complete'),
      review_unit: opts.reviewUnit ?? 'group',
      total_groups: opts.totalGroups ?? 3,
      total_units: opts.totalUnits ?? 12,
      total_points: pts.length,
      completed_points: opts.completedPoints ?? pts.length,
      local_points: opts.localPoints ?? 0,
      checked_pairs: opts.checkedPairs ?? pts.length * (opts.totalGroups ?? 3),
      total_pairs: opts.totalPairs ?? pts.length * (opts.totalGroups ?? 3),
      synthesized_points: opts.synthesizedPoints ?? (isRunning ? 2 : pts.length),
      synthesis_state: opts.synthesisState ?? (isRunning ? 'running' : 'complete'),
    }
    if (opts.localPairs !== undefined) ruleReview.local_pairs = opts.localPairs
    if (opts.aiPairs !== undefined) ruleReview.ai_pairs = opts.aiPairs

    const coverage = {
      state: opts.coverageState ?? (isRunning ? 'complete' : 'complete'),
      ...(opts.tableState !== undefined ? { table_state: opts.tableState } : {}),
      ...(opts.localUnits !== undefined ? { local_units: opts.localUnits } : {}),
      total_segments: totalSegments,
      reviewed_segments: reviewedSegments,
      total_files: allFiles.length,
      reviewed_files: allFiles.length,
      files: [
        { id: f1.id, name: f1.name, contract: false, status: 'complete', total_segments: 4, reviewed_segments: 4 },
        { id: f2.id, name: f2.name, contract: false, status: 'complete', total_segments: 4, reviewed_segments: 4 },
        { id: f3.id, name: f3.name, contract: false, status: 'complete', total_segments: 4, reviewed_segments: 4 },
      ],
      rule_review: ruleReview,
    }

    const payload = {
      id,
      title: opts.title,
      mode: 'audit',
      review_stage: 'standard',
      notes: '',
      status: opts.status || 'completed',
      operation_id: 'op-' + id,
      parent_audit_id: '',
      parent_audit: null,
      source_upload_operations: [],
      child_audits: [],
      created_at: now,
      finished_at: isRunning ? null : now,
      project_id: 'proj-ten-1',
      auto_submit: false,
      ...(opts.strictFullText !== undefined ? { strict_full_text: opts.strictFullText } : {}),
      model,
      materials: allFiles,
      contracts: [],
      rule_versions: ruleVersions,
      points: pts,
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
      coverage,
    }

    if (opts.table_review !== undefined) payload.table_review = opts.table_review
    if (opts.results_version !== undefined) payload.results_version = opts.results_version
    if (opts.point_states !== undefined) payload.point_states = opts.point_states

    return payload
  }

  // =========================================================================
  // Synthetic Audit Fixtures
  // =========================================================================
  const auditFixtures = {
    // T1: review_group, check_method, file_checks[] (f1=pass, f2=fail, f3=omitted)
    'ten-t1': buildAuditPayload('ten-t1', {
      title: '合成规则分组与文件级结论报告',
      points: tenPoints,
      results: makeTenT1Results(),
    }),
    'ten-t1-conflict': buildAuditPayload('ten-t1-conflict', {
      title: '合成全批通过但单文件仍需核实',
      points: tenPoints.slice(0, 1),
      results: [{ ...makeTenT1Results()[0], verdict: 'pass', reason: '合成全批核验通过', suggestion: '' }],
    }),

    // T2-A: score_mode='arithmetic', total_items_known=false, pending_tables=1,
    //       3 rows without judgment (normal, differences, pending=true) + can_submit=true trap
    'ten-t2-arith-pending': buildAuditPayload('ten-t2-arith-pending', {
      title: '合成表内算术待核阻断报告',
      points: legacyPoints,
      results: makePassResults(legacyPoints),
      tableState: 'pending',
      table_review: {
        score_mode: 'arithmetic',
        state: 'pending',
        total_items: 3,
        total_items_known: false,
        reviewed_items: 3,
        pending_tables: 1,
        doubts: 2, // a stale evidence counter must never label arithmetic work
        differences: 1,
        tables: [
          {
            file_id: f2.id,
            id: 'tbl-arith-1',
            name: '合成算术待核表一',
            kind: 'score',
            state: 'pending',
            position: '第 1 页表 1',
            pending: ['表头计分列尚未定位完成'],
          },
          {
            file_id: f2.id,
            id: 'tbl-arith-2',
            name: '合成算术评分表二',
            kind: 'score',
            state: 'complete',
            position: '第 2 页表 2',
            computed: '26',
            items: [
              {
                cell: 'C2',
                row: 2,
                item: '合成算术正常项',
                actual: '10',
                limit: '10',
                level: '甲',
                level_source: 'derived',
                citations: [makeCitation(f2, '合成正常项10分', '第 2 页表 2 C2', 'C2')],
              },
              {
                cell: 'C3',
                row: 3,
                item: '合成算术超限项',
                actual: '12',
                limit: '10',
                level: '甲',
                level_source: 'derived',
                differences: ['实得超上限'],
                citations: [makeCitation(f2, '合成超限项12分', '第 2 页表 2 C3', 'C3')],
              },
              {
                cell: 'C4',
                row: 4,
                item: '合成算术待核项',
                actual: '4',
                limit: '10',
                level: '丙',
                level_source: 'derived',
                pending: true,
                reason: '表内合计待核',
                citations: [makeCitation(f2, '合成待核项4分', '第 2 页表 2 C4', 'C4')],
              },
            ],
          },
        ],
      },
    }),

    // T2-B: score_mode='arithmetic', complete (pending_tables=0, total_items_known=true, no pending rows)
    'ten-t2-arith-complete': buildAuditPayload('ten-t2-arith-complete', {
      title: '合成表内算术全部完成报告',
      points: legacyPoints,
      results: makePassResults(legacyPoints),
      tableState: 'complete',
      table_review: {
        score_mode: 'arithmetic',
        state: 'complete',
        total_items: 2,
        total_items_known: true,
        reviewed_items: 2,
        pending_tables: 0,
        tables: [
          {
            file_id: f2.id,
            id: 'tbl-arith-done',
            name: '合成算术完整评分表',
            kind: 'score',
            state: 'complete',
            position: '第 1 页表 1',
            computed: '20',
            items: [
              {
                cell: 'C2',
                row: 2,
                item: '合成算术项甲',
                actual: '10',
                limit: '10',
                level: '甲',
                level_source: 'derived',
                citations: [makeCitation(f2, '合成算术项甲10分', '第 1 页 C2', 'C2')],
              },
              {
                cell: 'C3',
                row: 3,
                item: '合成算术项乙',
                actual: '10',
                limit: '10',
                level: '甲',
                level_source: 'derived',
                citations: [makeCitation(f2, '合成算术项乙10分', '第 1 页 C3', 'C3')],
              },
            ],
          },
        ],
      },
    }),

    // T2-C: score_mode='evidence'
    'ten-t2-evidence': buildAuditPayload('ten-t2-evidence', {
      title: '合成佐证核对模式报告',
      points: legacyPoints,
      results: makePassResults(legacyPoints),
      tableState: 'complete',
      table_review: {
        score_mode: 'evidence',
        state: 'complete',
        total_items: 2,
        total_items_known: true,
        reviewed_items: 2,
        pending_tables: 0,
        doubts: 1,
        tables: [
          {
            file_id: f2.id,
            id: 'tbl-ev-1',
            name: '合成佐证评分表',
            kind: 'score',
            state: 'complete',
            position: '第 1 页表 1',
            computed: '18',
            items: [
              {
                cell: 'C2',
                row: 2,
                item: '合成有佐证项',
                actual: '10',
                limit: '10',
                level: '甲',
                level_source: 'derived',
                judgment: 'support',
                reason: '合成台账记录与分值一致',
                citations: [makeCitation(f2, '合成有佐证项10分', '第 1 页 C2', 'C2')],
              },
              {
                cell: 'C3',
                row: 3,
                item: '合成存疑项',
                actual: '8',
                limit: '10',
                level: '乙',
                level_source: 'derived',
                judgment: 'uncertain',
                reason: '合成佐证条目时间尚待核实',
                citations: [makeCitation(f2, '合成存疑项8分', '第 1 页 C3', 'C3')],
              },
            ],
          },
        ],
      },
    }),

    // T3-A: coverage.local_units=8 + rule_review.local_pairs=5 / ai_pairs=7 + snapshot reading_method='local'
    'ten-t3-local-cov': buildAuditPayload('ten-t3-local-cov', {
      title: '合成本地结构化取证与覆盖拆分报告',
      points: tenPoints,
      results: makeTenT1Results(),
      localUnits: 8,
      checkedPairs: 12,
      totalPairs: 12,
      localPairs: 5,
      aiPairs: 7,
    }),
    'ten-t3-gap': buildAuditPayload('ten-t3-gap', {
      title: '原片不齐的合成核验报告',
      localUnits: 3,
      reviewedSegments: 11,
      localPairs: 12,
      aiPairs: 0,
    }),

    // T3-B: live running report with local_pairs / ai_pairs in progress
    'ten-t3-live': buildAuditPayload('ten-t3-live', {
      title: '合成运行中核验方式拆分报告',
      status: 'running',
      points: tenPoints,
      results: makeTenT1Results().slice(0, 2),
      completedPoints: 2,
      checkedPairs: 9,
      totalPairs: 12,
      localPairs: 4,
      aiPairs: 5,
      synthesizedPoints: 2,
      synthesisState: 'running',
      ruleState: 'running',
      results_version: 1,
      point_states: [
        { point_id: 'tp-1', state: 'completed' },
        { point_id: 'tp-2', state: 'completed' },
        { point_id: 'tp-3', state: 'checking' },
        { point_id: 'tp-4', state: 'queued' },
      ],
    }),

    // T4: Legacy report without ANY TEN-1222 fields (and omitted score_mode)
    'ten-t4-legacy': buildAuditPayload('ten-t4-legacy', {
      title: '合成旧版无新字段兼容报告',
      points: legacyPoints,
      results: makePassResults(legacyPoints),
      tableState: 'complete',
      table_review: {
        // score_mode intentionally omitted
        state: 'complete',
        total_items: 2,
        total_items_known: true,
        reviewed_items: 2,
        pending_tables: 0,
        tables: [
          {
            file_id: f2.id,
            id: 'tbl-legacy-1',
            name: '合成旧版评分表',
            kind: 'score',
            state: 'complete',
            position: '第 1 页表 1',
            computed: '18',
            items: [
              {
                cell: 'C2',
                row: 2,
                item: '合成旧版佐证项甲',
                actual: '10',
                limit: '10',
                level: '甲',
                level_source: 'derived',
                judgment: 'support',
                reason: '合成旧版佐证完整',
                citations: [makeCitation(f2, '旧版项甲10分', '第 1 页 C2', 'C2')],
              },
              {
                cell: 'C3',
                row: 3,
                item: '合成旧版佐证项乙',
                actual: '8',
                limit: '10',
                level: '乙',
                level_source: 'derived',
                judgment: 'uncertain',
                reason: '合成旧版佐证待核',
                citations: [makeCitation(f2, '旧版项乙8分', '第 1 页 C3', 'C3')],
              },
            ],
          },
        ],
      },
    }),
  }

  auditFixtures['ten-t3-gap'].coverage.files[1] = {
    ...auditFixtures['ten-t3-gap'].coverage.files[1],
    reviewed_segments: 3, status: 'incomplete', pending_ranges: ['4'],
  }
  auditFixtures['ten-t2-resuming'] = {
    ...auditFixtures['ten-t2-arith-complete'], id: 'ten-t2-resuming', pending_tables: 1,
  }
  for (const stage of ['reading', 'synthesizing']) {
    const id = 'ten-t3-' + stage
    auditFixtures[id] = { ...auditFixtures['ten-t3-live'], id }
  }

  // Snapshot text segments for T3 (1 local reading_method + 1 legacy/ai without reading_method)
  const snapshotSegmentsByAudit = {
    'ten-t3-local-cov': [
      {
        id: 'seg-local-1',
        text: '合成原句甲：本段由本地结构化取证提取关键字段。',
        locator_type: 'paragraph',
        locator_label: '第 1 页第 1 段',
        parse_source: 'text',
        review_parts: [
          {
            start: 0,
            end: 23,
            reading_method: 'local',
            summary: '合成结构化字段提取',
            quote: '合成原句甲',
            point_checks: [
              {
                point_id: 'tp-1',
                code: 'G-01',
                title: '合成条目完整性核对',
                status: 'local',
                check_method: 'local',
                review_unit: 'group',
                group: 1,
                reason: '已在本地归类，待跨材料综合',
              },
              {
                point_id: 'tp-2', code: 'S-02', title: '合成无关材料',
                status: 'unrelated', check_method: 'local', review_unit: 'group', group: 1,
                reason: '该组为无关材料',
              },
            ],
          },
        ],
      },
      {
        id: 'seg-model-2',
        text: '合成原句乙：本段由模型核验生成摘要与逐条比对回执。',
        locator_type: 'paragraph',
        locator_label: '第 1 页第 2 段',
        parse_source: 'text',
        review_parts: [
          {
            start: 0,
            end: 25,
            // reading_method intentionally omitted (model/legacy)
            summary: '合成模型核验要点摘录',
            quote: '合成原句乙',
            point_checks: [
              {
                point_id: 'tp-3',
                code: 'S-01',
                title: '合成分项评分核算',
                status: 'support',
                review_unit: 'group',
                group: 1,
                batch: 1,
                cited: true,
                citation_class: 'support',
                reason: '模型比对一致',
              },
            ],
          },
        ],
      },
    ],
  }

  page.on('pageerror', (e) => pageErrors.push(e.message || String(e)))
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text())
  })

  await page.addInitScript(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-ten-session'))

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

    if (req.method() !== 'GET') {
      unexpectedWrites.push(`${req.method()} ${apiPath}`)
      return route.fulfill({ status: 403, json: { code: 'forbidden', message: 'unexpected write' } })
    }

    if (apiPath === 'auth/me') return ok(user)
    if (apiPath === 'models') return list([model])
    if (apiPath === 'approval-projects') {
      return list([{ id: 'proj-ten-1', name: '合成正式维保项目', formal: true, manager_name: '合成审批经理' }])
    }
    if (apiPath === 'approvals') return list([])
    if (apiPath === 'operations') return list([])

    if (apiPath.startsWith('approval-source/audit/')) {
      const targetId = apiPath.slice('approval-source/audit/'.length)
      if (targetId.startsWith('ten-t2-')) {
        return ok({ has_approval: false, can_submit: true, project_id: 'proj-ten-1' })
      }
      return ok({ has_approval: false, can_submit: false })
    }

    if (/^audits\/[^/]+\/lineage$/.test(apiPath)) return ok([])

    const snapMatch = apiPath.match(/^audits\/([^/]+)\/snapshots\/([^/]+)\/text$/)
    if (snapMatch) {
      const [, auditId] = snapMatch
      const segs = snapshotSegmentsByAudit[auditId] || []
      return ok({
        items: segs,
        total: segs.length,
        page: 1,
        page_size: 30,
        parse_version_id: 'pv-synthetic-1',
      })
    }

    const progressMatch = apiPath.match(/^audits\/([^/]+)\/progress$/)
    if (progressMatch) {
      const id = progressMatch[1]
      if (id === 'ten-t3-live' || id === 'ten-t3-reading' || id === 'ten-t3-synthesizing') {
        const stage = id === 'ten-t3-live' ? 'verifying' : id.slice('ten-t3-'.length)
        return ok({
          status: 'running',
          stage,
          stage_label: 'AI 逐点核验',
          percent: 62,
          coverage_state: 'complete',
          rule_review_state: 'running',
          strict_full_text: true,
          review_unit: 'group',
          total_groups: 3,
          checked_pairs: 9,
          total_pairs: 12,
          local_units: stage === 'reading' ? 0 : 8,
          ...(stage === 'reading' ? {} : stage === 'synthesizing'
            ? { local_pairs: 9, ai_pairs: 0 } : { local_pairs: 4, ai_pairs: 5 }),
          done_points: 2,
          total_points: 4,
          synthesized_points: 2,
          synthesis_state: 'running',
          total_segments: 12,
          reviewed_segments: 12,
          total_files: 3,
          reviewed_files: 3,
          results_version: 1,
          point_states: auditFixtures['ten-t3-live'].point_states,
          updated_at: now,
          poll_after_ms: 800,
        })
      }
      const target = auditFixtures[id]
      if (target) {
        return ok({
          status: target.status,
          stage: 'completed',
          stage_label: '已完成',
          percent: 100,
          done_points: target.points.length,
          total_points: target.points.length,
          updated_at: now,
        })
      }
    }

    const detailMatch = apiPath.match(/^audits\/([^/]+)$/)
    if (detailMatch && auditFixtures[detailMatch[1]]) {
      return ok(auditFixtures[detailMatch[1]])
    }

    return list([])
  })

  await page.setViewportSize({ width: 1440, height: 900 })

  // =========================================================================
  // T1: review_group, check_method, file_checks[] (per-file vs batch verdict)
  // =========================================================================
  await page.goto(base + '/audits/ten-t1')
  const rulesPanel = page.locator('[data-applied-rules-panel]')
  await rulesPanel.waitFor()

  const ruleRows = rulesPanel.locator('[data-applied-rule-row]')
  check(await ruleRows.count() === 4, 'T1: applied rules panel renders all 4 rules on first screen')

  const row1 = rulesPanel.locator('[data-applied-rule-row][data-point-id="tp-1"]')
  const row2 = rulesPanel.locator('[data-applied-rule-row][data-point-id="tp-2"]')
  const row3 = rulesPanel.locator('[data-applied-rule-row][data-point-id="tp-3"]')
  const row4 = rulesPanel.locator('[data-applied-rule-row][data-point-id="tp-4"]')

  const row1Text = await row1.innerText()
  check(
    (await row1.locator('[data-rule-review-group]').innerText()).includes('材料与引用') &&
    (await row1.locator('[data-rule-check-method][data-check-method="local"]').innerText()).includes('本地分析') &&
    !row1Text.includes('AI 已审核') &&
    !row1Text.includes('逐片模型审核'),
    'T1: rule 1 renders [data-rule-review-group]=材料与引用 & [data-rule-check-method][data-check-method="local"]=本地分析 without AI 已审核/逐片模型审核',
  )
  check(
    (await row2.locator('[data-rule-review-group]').innerText()).includes('日期与频次') &&
    (await row2.locator('[data-rule-check-method][data-check-method="hybrid"]').innerText()).includes('本地+模型'),
    'T1: rule 2 renders [data-rule-review-group]=日期与频次 & [data-rule-check-method][data-check-method="hybrid"]=本地+模型',
  )
  check(
    (await row3.locator('[data-rule-review-group]').innerText()).includes('评分核算') &&
    (await row3.locator('[data-rule-check-method][data-check-method="ai"]').innerText()).includes('模型核验'),
    'T1: rule 3 renders [data-rule-review-group]=评分核算 & [data-rule-check-method][data-check-method="ai"]=模型核验',
  )
  check(
    await row4.locator('[data-rule-review-group]').count() === 0 &&
    await row4.locator('[data-rule-check-method]').count() === 0,
    'T1: rule 4 without review_group/check_method omits both badges',
  )

  // Filter by review_group and restore all
  const groupFilter = rulesPanel.locator('[data-rules-review-group-filter]')
  await groupFilter.waitFor()
  await groupFilter.selectOption('材料与引用')
  check(
    await ruleRows.count() === 1 && (await ruleRows.first().getAttribute('data-point-id')) === 'tp-1',
    'T1: switching [data-rules-review-group-filter] to 材料与引用 filters accurately to tp-1',
  )
  await groupFilter.selectOption('评分核算')
  check(
    await ruleRows.count() === 1 && (await ruleRows.first().getAttribute('data-point-id')) === 'tp-3',
    'T1: switching [data-rules-review-group-filter] to 评分核算 filters accurately to tp-3',
  )
  await groupFilter.selectOption('')
  check(
    await ruleRows.count() === 4,
    'T1: resetting [data-rules-review-group-filter] to all restores all 4 rules',
  )
  await checkDesktopFit('T1-overview-applied-rules')

  // Verify 逐点核验明细 renders [data-result-review-group] and [data-result-check-method]
  await page.locator('[data-view-tab="results"]').click()
  const res1 = page.locator('[data-result-point][data-point-id="tp-1"]')
  const res2 = page.locator('[data-result-point][data-point-id="tp-2"]')
  const res3 = page.locator('[data-result-point][data-point-id="tp-3"]')
  const res4 = page.locator('[data-result-point][data-point-id="tp-4"]')
  await res1.waitFor()

  const res1HeadText = await res1.locator('.point-card-head').innerText()
  check(
    (await res1.locator('[data-result-review-group]').innerText()).includes('材料与引用') &&
    (await res1.locator('[data-result-check-method]').innerText()).includes('本地分析') &&
    !res1HeadText.includes('AI 核验') &&
    !res1HeadText.includes('AI 已审核'),
    'T1: 逐点核验明细 tp-1 shows [data-result-review-group]=材料与引用 & [data-result-check-method]=本地分析 (not AI 核验)',
  )
  check(
    (await res2.locator('[data-result-review-group]').innerText()).includes('日期与频次') &&
    (await res2.locator('[data-result-check-method]').innerText()).includes('本地+模型') &&
    (await res3.locator('[data-result-review-group]').innerText()).includes('评分核算') &&
    (await res3.locator('[data-result-check-method]').innerText()).includes('模型核验') &&
    await res4.locator('[data-result-review-group]').count() === 0 &&
    await res4.locator('[data-result-check-method]').count() === 0,
    'T1: 逐点核验明细 renders hybrid/ai badges accurately and omits badges when fields are absent',
  )
  await checkDesktopFit('T1-results-view')

  // Verify 按目录核查 file-level verdicts vs batch verdicts for f1, f2, f3
  await page.locator('[data-view-tab="directory"]').click()
  const inspector = page.locator('[data-file-inspector]')
  const rowFor = id => page.locator('[data-row-uid="material:' + id + '"]')
  const passFileRow = await rowFor('f1').locator('[data-row-finding]').first().innerText()
  check(passFileRow.includes('本文件通过') && passFileRow.includes('全批不符'),
    'T1: the directory shows both scopes before the inspector opens')

  // Open f1 (file_checks: pass, batch: fail)
  await page.locator('button[data-file-uid]').filter({ hasText: f1.name }).click()
  await inspector.waitFor()
  const f1FileVerdict = inspector.locator('[data-file-check-verdict][data-file-check-status="pass"]')
  await f1FileVerdict.waitFor()
  const f1FileVerdictText = await f1FileVerdict.innerText()
  const f1BatchLabel = inspector.locator('[data-batch-verdict-label]')
  const f1HeadRow = inspector.locator('.finding-head-row').first()
  check(
    f1FileVerdictText.includes('本文件核验结论') &&
    f1FileVerdictText.includes('通过') &&
    f1FileVerdictText.includes('本文件条目齐全') &&
    await f1BatchLabel.isVisible() &&
    (await f1BatchLabel.innerText()).includes('全批综合结论') &&
    (await f1HeadRow.innerText()).includes('不符') &&
    (await f1HeadRow.locator('[data-finding-review-group]').innerText()).includes('材料与引用') &&
    (await f1HeadRow.locator('[data-finding-check-method]').innerText()).includes('本地分析'),
    'T1: directory inspector for f1 separates 本文件核验结论 (通过 · 本文件条目齐全) from 全批综合结论 (不符) and shows finding badges',
  )
  await checkDesktopFit('T1-directory-f1')

  // Open f2 (file_checks: fail, batch: fail; also has 2 actionable findings so chooser shows [data-file-check-chip])
  await page.locator('button[data-file-uid]').filter({ hasText: f2.name }).click()
  const f2FileVerdict = inspector.locator('[data-file-check-verdict][data-file-check-status="fail"]')
  await f2FileVerdict.waitFor()
  const f2FileVerdictText = await f2FileVerdict.innerText()
  check(
    f2FileVerdictText.includes('本文件核验结论') &&
    f2FileVerdictText.includes('不符') &&
    f2FileVerdictText.includes('本文件缺少关键项') &&
    (await inspector.locator('[data-batch-verdict-label]').innerText()).includes('全批综合结论'),
    'T1: directory inspector for f2 renders [data-file-check-verdict][data-file-check-status="fail"] with 不符 and 本文件缺少关键项',
  )
  const chooserTrigger = inspector.locator('[data-finding-chooser-trigger]')
  if (await chooserTrigger.count()) {
    await chooserTrigger.click()
    const chip = inspector.locator('[data-file-check-chip]').first()
    await chip.waitFor()
    check(
      (await chip.innerText()).includes('本文件') && (await chip.innerText()).includes('不符'),
      'T1: finding switcher renders [data-file-check-chip] for f2',
    )
  }
  await checkDesktopFit('T1-directory-f2')

  // Open f3 (NOT in file_checks[] -> MUST NOT render [data-file-check-verdict] or infer pass!)
  await page.locator('button[data-file-uid]').filter({ hasText: f3.name }).click()
  await inspector.locator('[data-finding-title]').filter({ hasText: '合成条目完整性核对' }).waitFor()
  check(
    await inspector.locator('[data-file-check-verdict]').count() === 0 &&
    await inspector.locator('[data-batch-verdict-label]').count() === 0 &&
    await inspector.locator('[data-file-check-chip]').count() === 0,
    'T1: directory inspector for f3 (omitted from file_checks) renders zero [data-file-check-verdict] and never infers pass',
  )
  await checkDesktopFit('T1-directory-f3')
  check((await inspector.locator('[data-batch-only]').innerText()).includes('本文件未单独判定'),
    'T1: an unassessed file is labelled as batch-only')

  await page.goto(base + '/audits/ten-t1-conflict')
  await page.locator('[data-file-check-conflict]').waitFor()
  check(!await page.locator('[data-no-issues-state]').count(), 'T1: batch pass cannot clear an explicit file issue')
  await page.locator('[data-view-tab="directory"]').click()
  const conflictRow = await rowFor('f2').locator('[data-row-finding]').first().innerText()
  check(conflictRow.includes('本文件不符') && conflictRow.includes('全批通过') && conflictRow.includes('本文件缺少关键项'),
    'T1: batch pass keeps a file failure and its reason in the directory')
  await rowFor('f2').locator('button[data-file-uid]').click()
  await f2FileVerdict.waitFor()
  check(!await inspector.locator('[data-file-clean-summary]').count() && (await inspector.locator('[data-finding-verdict]').innerText()).includes('通过'),
    'T1: file failure remains expanded alongside batch pass')
  check(await rowFor('f3').locator('[data-row-batch-only]').isVisible() && !await rowFor('f3').locator('.pill.pass').count(),
    'T1: a cited file without an explicit verdict receives no green pass badge')
  await checkDesktopFit('T1-file-conflict')

  // =========================================================================
  // T2: table_review.score_mode = 'arithmetic' vs 'evidence'
  // =========================================================================
  const scorePanel = page.locator('[data-score-panel]')

  // T2-A: arithmetic + total_items_known=false + pending_tables=1 + 3 rows w/o judgment + can_submit=true
  await page.goto(base + '/audits/ten-t2-arith-pending')
  await scorePanel.waitFor()
  await page.locator('[data-approval-submit-blocked]').waitFor()

  check(
    (await scorePanel.getAttribute('data-table-score-mode')) === 'arithmetic',
    'T2-A: [data-score-panel] carries data-table-score-mode="arithmetic"',
  )
  const progressA = await scorePanel.locator('[data-table-review-progress]').innerText()
  const alertA = await scorePanel.locator('[data-table-pending-alert]').innerText()
  check(
    progressA.includes('已核算 2 项') &&
    !progressA.includes('已核对佐证') &&
    !progressA.includes('/ 3') &&
    alertA.includes('待核 1 张表'),
    `T2-A: arithmetic summary shows 已核算 without 已核对佐证 or / 3, and shows 待核 1 张表 (progress="${progressA}", alert="${alertA}")`,
  )

  await scorePanel.locator(':scope > summary').click()
  const headerTextsA = await scorePanel.locator('thead th').allInnerTexts()
  const panelFullTextA = await scorePanel.innerText()
  check(
    !headerTextsA.some((h) => h.includes('佐证核对')),
    `T2-A: expanded arithmetic table does NOT render 佐证核对 column (headers=${headerTextsA.join(',')})`,
  )
  const forbiddenEvidenceWords = ['有佐证', '缺佐证', '佐证矛盾', '依据存疑', '尚未核完']
  const leakedWordsA = forbiddenEvidenceWords.filter((w) => panelFullTextA.includes(w))
  check(
    leakedWordsA.length === 0,
    `T2-A: arithmetic panel contains none of 有佐证/缺佐证/佐证矛盾/依据存疑/尚未核完 (found: ${leakedWordsA.join(',')})`,
  )

  const linesA = scorePanel.locator('[data-score-line]')
  check(await linesA.count() === 3, 'T2-A: expanded arithmetic panel initially renders all 3 rows')
  const pendingRowA = scorePanel.locator('[data-score-line-pending="true"]')
  check(
    await pendingRowA.count() === 1 &&
    await pendingRowA.locator('[data-score-line-pending-badge]').isVisible() &&
    (await pendingRowA.innerText()).includes('表内合计待核'),
    'T2-A: row 3 marks [data-score-line-pending="true"] with visible [data-score-line-pending-badge] and 表内合计待核',
  )

  // Check "只看差异和疑点": normal row 1 without judgment MUST be filtered out; row 2 (differences) & row 3 (pending) stay
  await scorePanel.getByText('只看差异和疑点').click()
  const filteredTextsA = await linesA.allInnerTexts()
  check(
    filteredTextsA.length === 2 &&
    !filteredTextsA.some((t) => t.includes('合成算术正常项')) &&
    filteredTextsA.some((t) => t.includes('合成算术超限项') && t.includes('实得超上限')) &&
    filteredTextsA.some((t) => t.includes('合成算术待核项') && t.includes('表内合计待核')) &&
    await scorePanel.locator('[data-score-line-pending="true"]').count() === 1,
    'T2-A: 只看差异和疑点 filters out normal row without judgment while retaining difference row and pending=true row',
  )

  check(
    await page.locator('[data-approval-submit-blocked]').isVisible() &&
    await page.locator('[data-approval-submit-form]').count() === 0 &&
    await page.locator('[data-submit-for-approval]').count() === 0 &&
    await page.locator('[data-score-review-note]').isVisible() &&
    await page.locator('[data-no-issues-state]').count() === 0,
    'T2-A: pending arithmetic tables block approval submit despite can_submit=true, preserve [data-score-review-note], and suppress [data-no-issues-state]',
  )
  await checkDesktopFit('T2-A-arithmetic-pending')
  check(!panelFullTextA.includes('佐证存疑') &&
    !(await page.locator('[data-audit-coverage]').innerText()).includes('佐证') &&
    !(await page.locator('[data-score-review-note]').innerText()).includes('佐证'),
    'T2-A: stale evidence counters and coverage notices do not request proof for arithmetic')

  await page.goto(base + '/audits/ten-t2-resuming')
  await page.locator('[data-approval-submit-blocked]').waitFor()
  check(!await page.locator('[data-approval-submit-form]').count() && !await page.locator('[data-no-issues-state]').count(),
    'T2-A: an explicit pending_tables on the current attempt takes priority over old complete table details')

  // T2-B: arithmetic complete (pending_tables=0, total_items_known=true, no pending rows)
  await page.goto(base + '/audits/ten-t2-arith-complete')
  await scorePanel.waitFor()
  await page.locator('[data-approval-submit-form]').waitFor()

  const progressB = await scorePanel.locator('[data-table-review-progress]').innerText()
  check(
    (await scorePanel.getAttribute('data-table-score-mode')) === 'arithmetic' &&
    progressB.includes('表内核算 2 项') &&
    !progressB.includes('已核对佐证'),
    `T2-B: complete arithmetic mode displays 表内核算 2 项 without 已核对佐证 (actual: ${progressB})`,
  )
  await scorePanel.locator(':scope > summary').click()
  const panelFullTextB = await scorePanel.innerText()
  check(
    !panelFullTextB.includes('有佐证') &&
    !panelFullTextB.includes('佐证核对') &&
    await scorePanel.locator('[data-table-pending-alert]').count() === 0 &&
    await page.locator('[data-approval-submit-blocked]').count() === 0 &&
    await page.locator('[data-approval-submit-form]').isVisible() &&
    await page.locator('[data-submit-for-approval]').isVisible(),
    'T2-B: complete arithmetic mode has no 有佐证, no submit block, and enables approval submit form',
  )
  await checkDesktopFit('T2-B-arithmetic-complete')
  const completeText = await page.locator('body').innerText()
  check(!completeText.includes('AI 核验已完成') && !completeText.includes('AI 初核无异常'), 'T2-B: arithmetic completion is not described as model work')

  // T2-C: score_mode='evidence' retains 佐证核对 column & 有佐证 / 依据存疑
  await page.goto(base + '/audits/ten-t2-evidence')
  await scorePanel.waitFor()
  check(
    (await scorePanel.getAttribute('data-table-score-mode')) === 'evidence',
    'T2-C: [data-score-panel] carries data-table-score-mode="evidence"',
  )
  await scorePanel.locator(':scope > summary').click()
  const headerTextsC = await scorePanel.locator('thead th').allInnerTexts()
  const panelFullTextC = await scorePanel.innerText()
  check(
    headerTextsC.some((h) => h.includes('佐证核对')) &&
    panelFullTextC.includes('有佐证') &&
    panelFullTextC.includes('依据存疑'),
    'T2-C: evidence score_mode retains 佐证核对 column and 有佐证 / 依据存疑 labels',
  )
  await checkDesktopFit('T2-C-evidence')

  // =========================================================================
  // T3: coverage.local_units, rule_review.local_pairs/ai_pairs,
  //     review_parts[].reading_method='local', and live TaskProgress split
  // =========================================================================
  await page.goto(base + '/audits/ten-t3-local-cov')
  const coveragePanel = page.locator('[data-audit-coverage]')
  await coveragePanel.waitFor()

  const localUnitsEl = coveragePanel.locator('[data-coverage-local-units]')
  const ruleSplitEl = coveragePanel.locator('[data-rule-review-split]')
  await localUnitsEl.waitFor()
  await ruleSplitEl.waitFor()

  const localUnitsText = await localUnitsEl.innerText()
  const ruleSplitText = await ruleSplitEl.innerText()
  const coverageFullText = await coveragePanel.innerText()
  check(
    localUnitsText.includes('本地结构化取证 8 个原片') &&
    localUnitsText.includes('非模型审核') &&
    !coverageFullText.includes('AI 已审核') &&
    !coverageFullText.includes('逐片模型审核'),
    `T3: [data-coverage-local-units] renders 本地结构化取证 8 个原片 + 非模型审核 without AI 已审核/逐片模型审核 (actual: ${localUnitsText})`,
  )
  check(
    ruleSplitText.includes('本地分析 5') &&
    ruleSplitText.includes('模型核验 7') &&
    coverageFullText.includes('12 / 12') &&
    coverageFullText.includes('12 / 12 段'),
    `T3: [data-rule-review-split] renders 本地分析 5 & 模型核验 7 while preserving 12 / 12 and segment receipt (actual: ${ruleSplitText})`,
  )
  await checkDesktopFit('T3-local-coverage')

  // Open snapshot drawer via 查看逐份明细 -> 查看快照
  await coveragePanel.getByRole('button', { name: '查看逐份明细' }).click()
  await coveragePanel.getByRole('button', { name: '查看快照', exact: true }).first().click()
  const segReviews = page.locator('[data-segment-review]')
  await segReviews.first().waitFor()
  check(await segReviews.count() === 2, 'T3: snapshot drawer renders 2 synthetic segments with review_parts')

  // Segment 1: reading_method='local'
  await segReviews.nth(0).locator('summary').first().click()
  const seg1LocalPart = segReviews.nth(0).locator('[data-reading-method="local"]')
  await seg1LocalPart.waitFor()
  const seg1LocalBadge = segReviews.nth(0).locator('[data-local-reading-badge]')
  const seg1Text = await segReviews.nth(0).innerText()
  check(
    await seg1LocalPart.isVisible() &&
    await seg1LocalBadge.isVisible() &&
    (await seg1LocalBadge.innerText()).includes('本地结构化取证') &&
    seg1Text.includes('本地结构化摘录') &&
    seg1Text.includes('合成结构化字段提取') &&
    seg1Text.includes('合成原句甲') &&
    !seg1Text.includes('模型核验摘要') &&
    !seg1Text.includes('AI 已审核'),
    'T3: segment 1 with reading_method="local" renders [data-reading-method="local"], [data-local-reading-badge], and 本地结构化摘录 (never 模型核验摘要 or AI 已审核)',
  )
  check(seg1Text.includes('本地核对') && seg1Text.includes('待跨材料综合') && !seg1Text.includes('通过'),
    'T3: local classification does not imply a successful verdict')
  await seg1LocalPart.locator('details.unrelated > summary').click()
  check((await seg1LocalPart.locator('[data-point-check="unrelated"]').innerText()).includes('本地分析'),
    'T3: unrelated local receipts retain their method when expanded')

  // Segment 2: omitted reading_method (model/legacy)
  await segReviews.nth(1).locator('summary').first().click()
  await segReviews.nth(1).locator('.review-part').first().waitFor()
  const seg2Text = await segReviews.nth(1).innerText()
  check(
    await segReviews.nth(1).locator('[data-local-reading-badge]').count() === 0 &&
    await segReviews.nth(1).locator('[data-reading-method="local"]').count() === 0 &&
    seg2Text.includes('模型核验摘要') &&
    seg2Text.includes('合成模型核验要点摘录'),
    'T3: segment 2 without reading_method preserves 模型核验摘要 without [data-local-reading-badge]',
  )
  await checkDesktopFit('T3-snapshot-segment-review')
  await page.keyboard.press('Escape')

  // Live running TaskProgress with local_pairs & ai_pairs
  await page.goto(base + '/audits/ten-t3-live')
  const taskProgress = page.locator('[data-task-progress]')
  const taskMethodSplit = taskProgress.locator('[data-task-method-split]')
  await taskMethodSplit.waitFor()
  const taskSplitText = await taskMethodSplit.innerText()
  const taskProgressText = await taskProgress.innerText()
  check(
    taskSplitText.includes('本地分析 4') &&
    taskSplitText.includes('模型核验 5') &&
    !taskProgressText.includes('AI 已审核') &&
    !taskProgressText.includes('逐片模型审核'),
    `T3: live TaskProgress displays [data-task-method-split] with 本地分析 4 & 模型核验 5 (actual: ${taskSplitText})`,
  )
  await checkDesktopFit('T3-live-task-progress')
  check(!taskProgressText.includes('AI 逐条') && taskProgressText.includes('逐条核对审核点') &&
    taskProgressText.includes('本地结构化取证 8 个原片') && !(await page.locator('body').innerText()).includes('AI 逐点核验'),
    'T3: mixed progress label and header use neutral wording')
  for (const stage of ['reading', 'synthesizing']) {
    await page.goto(base + '/audits/ten-t3-' + stage)
    const expected = stage === 'reading' ? '逐段核验原文' : '跨材料综合判断'
    await taskProgress.getByText(expected, { exact: true }).waitFor()
    const staged = await taskProgress.innerText()
    check(!staged.includes('AI ') && (stage === 'reading' ? !staged.includes('本地结构化取证') : staged.includes('模型核验 0')),
      'T3: progress marks the ' + stage + ' stage accurately, including zero counters')
  }
  await page.goto(base + '/audits/ten-t3-gap')
  await coveragePanel.waitFor()
  const gapText = await coveragePanel.innerText()
  check(gapText.includes('原文核验未完成') && gapText.includes('11 / 12 段') && gapText.includes('未审段号 4') &&
    !await page.locator('[data-no-issues-state]').count(), 'T3: complete local group receipts cannot hide a missing source segment')

  // =========================================================================
  // T4: Legacy report without ANY TEN-1222 fields + Global Desktop Health
  // =========================================================================
  await page.goto(base + '/audits/ten-t4-legacy')
  await rulesPanel.waitFor()
  await coveragePanel.waitFor()
  await scorePanel.waitFor()

  check(
    await rulesPanel.locator('[data-applied-rule-row]').count() === 4 &&
    await page.locator('[data-rules-review-group-filter]').count() === 0 &&
    await page.locator('[data-rule-review-group]').count() === 0 &&
    await page.locator('[data-rule-check-method]').count() === 0 &&
    await page.locator('[data-coverage-local-units]').count() === 0 &&
    await page.locator('[data-rule-review-split]').count() === 0,
    'T4: legacy report without TEN-1222 fields omits all new group/method/local-units/split UI elements',
  )

  // Verify omitted score_mode defaults cleanly to evidence mode
  check(
    (await scorePanel.getAttribute('data-table-score-mode')) === 'evidence',
    'T4: legacy table_review omitting score_mode preserves data-table-score-mode="evidence"',
  )
  await scorePanel.locator(':scope > summary').click()
  const legacyScoreText = await scorePanel.innerText()
  check(
    legacyScoreText.includes('佐证核对') &&
    legacyScoreText.includes('有佐证') &&
    legacyScoreText.includes('依据存疑'),
    'T4: legacy table_review omitting score_mode preserves 佐证核对 column and 有佐证 / 依据存疑',
  )

  await page.locator('[data-view-tab="results"]').click()
  await page.locator('[data-result-point]').first().waitFor()
  check(
    await page.locator('[data-result-review-group]').count() === 0 &&
    await page.locator('[data-result-check-method]').count() === 0,
    'T4: legacy report 逐点核验明细 omits [data-result-review-group] and [data-result-check-method]',
  )

  await page.locator('[data-view-tab="directory"]').click()
  await page.locator('button[data-file-uid]').filter({ hasText: f1.name }).click()
  await inspector.waitFor()
  check(
    await inspector.locator('[data-file-check-verdict]').count() === 0 &&
    await inspector.locator('[data-batch-verdict-label]').count() === 0 &&
    await inspector.locator('[data-file-check-chip]').count() === 0 &&
    await inspector.locator('[data-finding-review-group]').count() === 0 &&
    await inspector.locator('[data-finding-check-method]').count() === 0,
    'T4: legacy report directory inspector omits all per-file verdict and group/method tags',
  )
  await checkDesktopFit('T4-legacy-compat')

  // Global desktop health checks
  check(pageErrors.length === 0, `T4: zero uncaught pageerror (${pageErrors.join('; ')})`)
  check(consoleErrors.length === 0, `T4: zero console.error (${consoleErrors.join('; ')})`)
  check(unexpectedWrites.length === 0, `T4: zero unexpected write requests (${unexpectedWrites.join('; ')})`)
  check(forbiddenRuleLibCalls.length === 0, `T4: zero rule-library API lookups (${forbiddenRuleLibCalls.join('; ')})`)

  return checks
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runPC('frontend_ten_1222', testTen1222).catch((err) => {
    console.error('FAIL: frontend_ten_1222:', err?.stack || err)
    process.exitCode = 1
  })
}
