// Synthetic PC browser tests for LAYER-1223-FE:
// - 3 new diagnostic codes (`layered_evidence_incomplete`, `layered_final_invalid`, `layered_context_too_small`)
// - `synthesis_section_error` subcodes (`section_facts_long`, `section_schema_invalid`, `section_context_too_small`, etc.)
// - 5-category failure classification (材料问题 / 说明超长 / 证据超限 / 分段失败 / 未核完)
// - Full 8/8 incomplete failure report (business fail=0, pass=0): clarifies system verification failure
//   does NOT mean material failure, never shows "未发现待处理问题" or `data-no-issues-state`
// - Dynamic synthesis step counters (`synthesis_steps_done/total/planned_points`) in detail & live mode,
//   plus 100% backward compatibility on legacy reports without new fields
// - 1440x900 desktop zero horizontal overflow
//
// Usage:
//   node tests/frontend_layer1223_diag.mjs

import { runPC } from './frontend_pc_runner.mjs'

runPC('LAYER-1223-FE layered synthesis diagnostics & 5-category distinction', async (page, base) => {
  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const now = '2026-12-23T14:00:00Z'

  function check(cond, label) {
    if (!cond) throw new Error('Assertion failed: ' + label)
    checks.push(label)
  }

  async function checkDesktopFit(label) {
    const metrics = await page.evaluate(() => ({
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
    }))
    check(
      metrics.scrollWidth <= metrics.innerWidth + 1,
      `desktop 1440x900 zero horizontal overflow (${label}: ${metrics.scrollWidth} <= ${metrics.innerWidth})`,
    )
  }

  const user = {
    id: 'qa-layer1223-user',
    role: 'user',
    username: 'qa_layer1223',
    display_name: '分层诊断合成测试员',
    status: 'active',
  }

  const model = {
    id: 'layer1223-model-1',
    name: '合成审核模型',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-layer1223-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 2,
    max_concurrency: 1,
    supports_json_mode: true,
    temperature: 0,
  }

  const materialFile = {
    id: 'mat-layer-1',
    snapshot_file_id: 'mat-layer-1',
    material_id: 'mat-layer-1',
    name: '合成季度运维验收汇编.docx',
    display_filename: '合成季度运维验收汇编.docx',
    parse_status: 'parsed',
    char_count: 14800,
    pages: 28,
    purpose: 'delivery',
  }

  const eightPoints = [
    { id: 'lpt-1', code: 'L23-01', title: '系统运维巡检连续性核验' },
    { id: 'lpt-2', code: 'L23-02', title: '故障处置闭环时效核验' },
    { id: 'lpt-3', code: 'L23-03', title: '变更审批签字齐备性核验' },
    { id: 'lpt-4', code: 'L23-04', title: '年度演练完整记录核验' },
    { id: 'lpt-5', code: 'L23-05', title: '跨月服务台账一致性核验' },
    { id: 'lpt-6', code: 'L23-06', title: '备品备件领用台账核验' },
    { id: 'lpt-7', code: 'L23-07', title: '驻场人员考勤汇总核验' },
    { id: 'lpt-8', code: 'L23-08', title: '合同服务指标逐条对标核验' },
  ].map((pt) => ({
    ...pt,
    category: '综合交付核验',
    rule_type: 'mandatory',
    severity: 'major',
    standard: `${pt.title}需完整留痕`,
    contract_basis: '',
    requires_contract_basis: false,
    suggestion: '核对原件后按需重跑未完成项',
  }))

  function makeCoverage(opts = {}) {
    return {
      state: opts.state || 'complete',
      total_segments: 24,
      reviewed_segments: 24,
      total_files: 1,
      reviewed_files: 1,
      files: [
        {
          id: materialFile.id,
          name: materialFile.name,
          contract: false,
          total_segments: 24,
          reviewed_segments: 24,
          status: 'complete',
        },
      ],
      rule_review: {
        state: opts.ruleState || 'complete',
        review_unit: 'group',
        total_groups: 4,
        total_units: 24,
        total_points: opts.totalPoints ?? 8,
        completed_points: opts.completedPoints ?? 8,
        local_points: 0,
        checked_pairs: opts.checkedPairs ?? 32,
        total_pairs: opts.totalPairs ?? 32,
        synthesized_points: opts.synthesizedPoints ?? 0,
        synthesis_state: opts.synthesisState || 'incomplete',
        ...(opts.ruleReviewExtra || {}),
      },
    }
  }

  // Scenario 1: 8/8 incomplete covering all 3 new codes, synthesis_section_error subcodes, and all 5 categories
  const mixedFiveCatAudit = {
    id: 'layer-five-categories',
    title: '合成五类失败原因与分层诊断报告',
    mode: 'audit',
    review_stage: 'standard',
    notes: '',
    status: 'partial_success',
    operation_id: 'op-layer-five-categories',
    parent_audit_id: '',
    parent_audit: null,
    source_upload_operations: [],
    child_audits: [],
    created_at: now,
    finished_at: now,
    auto_submit: false,
    strict_full_text: false,
    fast_full_text: false,
    synthesis_steps_done: 5,
    synthesis_steps_total: 12,
    synthesis_planned_points: 8,
    model,
    model_retries: 3,
    model_issues_omitted: 0,
    model_issues: [
      {
        at: '2026-12-23T13:55:00Z',
        attempt: 1,
        phase: 'validate',
        reason: 'validation_failed',
        validation_code: 'section_facts_long',
        message: '',
        duration_ms: 1420,
        timeout_sec: 120,
        next: 'shorter_reply',
        stage: 'strict_review',
      },
      {
        at: '2026-12-23T13:56:00Z',
        attempt: 2,
        phase: 'validate',
        reason: 'validation_failed',
        validation_code: 'layered_final_invalid',
        message: '',
        duration_ms: 1180,
        timeout_sec: 120,
        next: 'stop',
        stage: 'reconcile',
      },
      {
        at: '2026-12-23T13:57:00Z',
        attempt: 1,
        phase: 'request',
        reason: 'layered_context_too_small',
        validation_code: 'layered_context_too_small',
        message: '',
        duration_ms: 350,
        timeout_sec: 120,
        next: 'stop',
        stage: 'reconcile',
      },
    ],
    materials: [materialFile],
    contracts: [],
    rule_versions: [],
    points: eightPoints,
    summary: { total: 8, pass: 0, fail: 0, missing: 0, doubt: 0, incomplete: 8 },
    results: [
      {
        ...eightPoints[0],
        point_id: eightPoints[0].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'layered_evidence_incomplete',
        synthesis_section_error: 'section_facts_long',
        synthesis_incomplete: true,
        synthesis_sections: 3,
        synthesis_sections_done: 1,
        synthesis_units: 18,
        reason: '第 2 段事实归纳说明超过单次长度上限，未能收齐全部证据。',
        suggestion: '缩小单次输出说明或重跑未完成项',
        citations: [],
      },
      {
        ...eightPoints[1],
        point_id: eightPoints[1].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'layered_evidence_incomplete',
        synthesis_section_error: 'section_schema_invalid',
        synthesis_incomplete: true,
        synthesis_sections: 3,
        synthesis_sections_done: 2,
        synthesis_units: 16,
        reason: '第 3 段返回 JSON 结构缺少必填字段，分段综合未通过校验。',
        suggestion: '可点击局部重跑重试分段综合',
        citations: [],
      },
      {
        ...eightPoints[2],
        point_id: eightPoints[2].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'quote_mismatch',
        synthesis_section_error: 'layered_final_invalid',
        synthesis_incomplete: true,
        synthesis_sections: 2,
        synthesis_sections_done: 2,
        synthesis_units: 10,
        reason: '各段事实已汇总，但终审综合回执格式校验未通过。',
        suggestion: '可点击重跑未完成项重新生成综合结论',
        citations: [],
      },
      {
        ...eightPoints[3],
        point_id: eightPoints[3].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'layered_context_too_small',
        synthesis_section_error: 'section_context_too_small',
        synthesis_incomplete: true,
        synthesis_sections: 2,
        synthesis_sections_done: 0,
        synthesis_units: 8,
        reason: '单条完整证据正文超过当前模型上下文窗口，无法装入综合请求。',
        suggestion: '切换更大上下文窗口模型后重跑',
        citations: [],
      },
      {
        ...eightPoints[4],
        point_id: eightPoints[4].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'section_final_too_large',
        synthesis_incomplete: true,
        synthesis_sections: 4,
        synthesis_sections_done: 4,
        synthesis_units: 22,
        reason: '终审汇总各段关键证据超出模型上下文容量。',
        suggestion: '切换更大上下文模型后重跑',
        citations: [],
      },
      {
        ...eightPoints[5],
        point_id: eightPoints[5].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'section_receipt_invalid',
        synthesis_incomplete: true,
        synthesis_sections: 2,
        synthesis_sections_done: 1,
        reason: '分段回执编号与预期原片集合不一致。',
        suggestion: '重新运行该审核点',
        citations: [],
      },
      {
        ...eightPoints[6],
        point_id: eightPoints[6].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'model_timeout',
        synthesis_incomplete: true,
        reason: '模型调用超时，该审核点尚未核完。',
        suggestion: '稍后重跑未完成项',
        citations: [],
      },
      {
        ...eightPoints[7],
        point_id: eightPoints[7].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'contract_unreadable',
        reason: '合同附件未取得可读正文，暂无法核对合同服务指标。',
        suggestion: '请核对或补充清晰合同原件后重新发起审核',
        citations: [],
      },
    ],
    coverage: makeCoverage({ synthesizedPoints: 0, synthesisState: 'incomplete' }),
  }

  // Scenario 2: Full 8/8 pure system-failure report (status=failed, fail=0, pass=0, incomplete=8)
  const allSystemFailedAudit = {
    ...mixedFiveCatAudit,
    id: 'layer-8-all-system-failed',
    title: '合成全量8项系统综合失败报告',
    status: 'failed',
    operation_id: 'op-layer-8-all-system-failed',
    model_issues: [],
    model_retries: 0,
    summary: { total: 8, pass: 0, fail: 0, missing: 0, doubt: 0, incomplete: 8 },
    results: [
      mixedFiveCatAudit.results[0],
      mixedFiveCatAudit.results[1],
      mixedFiveCatAudit.results[2],
      mixedFiveCatAudit.results[3],
      mixedFiveCatAudit.results[4],
      mixedFiveCatAudit.results[5],
      mixedFiveCatAudit.results[6],
      {
        ...eightPoints[7],
        point_id: eightPoints[7].id,
        verdict: 'incomplete',
        method: 'ai',
        text_source: 'diagnostic',
        diagnostic_code: 'strict_incomplete',
        synthesis_section_error: 'section_facts_long',
        synthesis_incomplete: true,
        synthesis_sections: 3,
        synthesis_sections_done: 1,
        reason: '分段归纳说明过长导致该审核点未完成。',
        suggestion: '可调整模型输出上限或重跑',
        citations: [],
      },
    ],
  }

  // Scenario 3: Live running report with growing synthesis_steps_done / total / planned_points
  let liveProgressPollCount = 0
  const fourPoints = eightPoints.slice(0, 4)
  const liveStepsAuditV1 = {
    id: 'layer-live-steps',
    title: '合成运行中分层综合步骤增长报告',
    mode: 'audit',
    review_stage: 'standard',
    notes: '',
    status: 'running',
    operation_id: 'op-layer-live-steps',
    parent_audit_id: '',
    parent_audit: null,
    source_upload_operations: [],
    child_audits: [],
    created_at: now,
    finished_at: null,
    auto_submit: false,
    results_version: 1,
    remaining_points: 3,
    synthesis_steps_done: 2,
    synthesis_steps_total: 5,
    synthesis_planned_points: 2,
    point_states: [
      { point_id: 'lpt-1', state: 'completed' },
      { point_id: 'lpt-2', state: 'synthesizing' },
      { point_id: 'lpt-3', state: 'checking' },
      { point_id: 'lpt-4', state: 'queued' },
    ],
    model,
    materials: [materialFile],
    contracts: [],
    rule_versions: [],
    points: fourPoints,
    summary: { total: 4, pass: 1 },
    results: [
      {
        ...fourPoints[0],
        point_id: fourPoints[0].id,
        verdict: 'pass',
        method: 'ai',
        reason: '巡检记录已核定通过',
        suggestion: '',
        citations: [],
      },
    ],
    coverage: makeCoverage({
      state: 'complete',
      ruleState: 'running',
      totalPoints: 4,
      completedPoints: 1,
      checkedPairs: 10,
      totalPairs: 16,
      synthesizedPoints: 1,
      synthesisState: 'running',
      ruleReviewExtra: {
        synthesis_steps_done: 2,
        synthesis_steps_total: 5,
        synthesis_planned_points: 2,
      },
    }),
  }

  // Scenario 4a: Legacy incomplete report without any new fields
  const legacyIncompleteAudit = {
    id: 'layer-legacy-incomplete',
    title: '合成旧版无新字段未完成报告',
    mode: 'audit',
    review_stage: 'standard',
    notes: '',
    status: 'partial_success',
    operation_id: 'op-layer-legacy-incomplete',
    parent_audit_id: '',
    parent_audit: null,
    source_upload_operations: [],
    child_audits: [],
    created_at: now,
    finished_at: now,
    auto_submit: false,
    model,
    materials: [materialFile],
    contracts: [],
    rule_versions: [],
    points: fourPoints.slice(0, 2),
    summary: { total: 2, pass: 1, incomplete: 1 },
    results: [
      {
        ...fourPoints[0],
        point_id: fourPoints[0].id,
        verdict: 'pass',
        method: 'ai',
        reason: '旧版审核点已通过',
        suggestion: '',
        citations: [],
      },
      {
        ...fourPoints[1],
        point_id: fourPoints[1].id,
        verdict: 'incomplete',
        method: 'ai',
        diagnostic_code: 'strict_incomplete',
        reason: '旧版审核点未完成',
        suggestion: '可点击重跑未完成项',
        citations: [],
      },
    ],
    coverage: makeCoverage({
      totalPoints: 2,
      completedPoints: 1,
      checkedPairs: 6,
      totalPairs: 8,
      synthesizedPoints: 1,
      synthesisState: 'incomplete',
    }),
  }

  // Scenario 4b: Legacy clean completed report without any new fields
  const legacyCleanAudit = {
    ...legacyIncompleteAudit,
    id: 'layer-legacy-clean',
    title: '合成旧版无新字段全通过报告',
    status: 'completed',
    operation_id: 'op-layer-legacy-clean',
    summary: { total: 2, pass: 2 },
    results: fourPoints.slice(0, 2).map((pt, idx) => ({
      ...pt,
      point_id: pt.id,
      verdict: 'pass',
      method: 'ai',
      reason: `旧版全通过结论 ${idx + 1}`,
      suggestion: '',
      citations: [],
    })),
    coverage: makeCoverage({
      totalPoints: 2,
      completedPoints: 2,
      checkedPairs: 8,
      totalPairs: 8,
      synthesizedPoints: 2,
      synthesisState: 'complete',
    }),
  }

  // Scenario 3b: Running report with all-zero synthesis step fields (reading/verifying before synthesis starts)
  const liveZeroStepsAudit = {
    ...liveStepsAuditV1,
    id: 'layer-live-zero-steps',
    title: '合成运行中全零综合步骤报告',
    operation_id: 'op-layer-live-zero-steps',
    remaining_points: 4,
    synthesis_steps_done: 0,
    synthesis_steps_total: 0,
    synthesis_planned_points: 0,
    point_states: fourPoints.map((pt) => ({ point_id: pt.id, state: 'checking' })),
    summary: { total: 4 },
    results: [],
    coverage: makeCoverage({
      state: 'running',
      ruleState: 'running',
      totalPoints: 4,
      completedPoints: 0,
      checkedPairs: 2,
      totalPairs: 16,
      synthesizedPoints: 0,
      synthesisState: 'running',
      ruleReviewExtra: {
        synthesis_steps_done: 0,
        synthesis_steps_total: 0,
        synthesis_planned_points: 0,
      },
    }),
  }

  // Scenario 4c: Completed report with `doubt` + `batch_disagreement` (must NOT get `未核完` badge)
  const completedDoubtAudit = {
    ...legacyCleanAudit,
    id: 'layer-completed-doubt',
    title: '合成终态已完成含分批判断不一致待核对报告',
    operation_id: 'op-layer-completed-doubt',
    summary: { total: 2, pass: 1, doubt: 1 },
    results: [
      {
        ...fourPoints[0],
        point_id: fourPoints[0].id,
        verdict: 'doubt',
        method: 'ai',
        diagnostic_code: 'batch_disagreement',
        reason: '不同批次原文对巡检频次描述存在分歧，请人工核对原件。',
        suggestion: '对照两份巡检记录确认频次',
        citations: [],
      },
      {
        ...fourPoints[1],
        point_id: fourPoints[1].id,
        verdict: 'pass',
        method: 'ai',
        reason: '故障处置闭环已核验通过',
        suggestion: '',
        citations: [],
      },
    ],
  }
  // Real shape of a deterministic local finding plus a technical gap.
  const localWithGap = {
    ...completedDoubtAudit,
    id: 'layer-local-gap',
    status: 'partial_success',
    operation_id: 'op-layer-local-gap',
    summary: { total: 2, fail: 1, doubt: 1, manual_review_required: true, synthesis_incomplete: true },
    results: completedDoubtAudit.results.map((row, i) => ({
      ...row, method: 'rule', verdict: i ? 'doubt' : 'fail',
      diagnostic_code: i ? 'unreadable_material' : 'date_order',
      reason: i ? '请核实原件中模糊的内容。' : '开始日期晚于结束日期。',
      synthesis_incomplete: true,
      synthesis_section_error: i ? 'quote_mismatch' : 'section_units_missing',
    })),
    coverage: makeCoverage({ totalPoints: 2, completedPoints: 0, checkedPairs: 8,
      totalPairs: 8, ruleState: 'incomplete', synthesizedPoints: 0 }),
  }
  const allowedDoubt = { ...completedDoubtAudit, status: 'partial_success',
    id: 'layer-allowed-doubt', operation_id: 'op-allowed-doubt' }
  page.on('pageerror', (err) => pageErrors.push(err.message))
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text())
  })

  await page.addInitScript(() => {
    sessionStorage.setItem('ai_audit_session_token', 'synthetic-layer1223-token')
  })

  await page.route('**/api/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const pathname = url.pathname
    if (req.method() !== 'GET') {
      unexpectedWrites.push(`${req.method()} ${pathname}`)
      return route.fulfill({
        status: 405,
        json: { code: 'method_not_allowed', message: 'synthetic test is read-only' },
      })
    }
    const ok = (data) => route.fulfill({ status: 200, json: { code: 0, data } })

    if (pathname === '/api/auth/me') return ok(user)
    if (pathname === '/api/workbench') return ok({ todos: [], projects: [], submissions: [] })
    if (pathname === '/api/ai-tasks') return ok({ items: [] })
    if (pathname === '/api/models') return ok({ items: [model], total: 1, page: 1, page_size: 50 })
    if (pathname === '/api/folders') return ok({ items: [], total: 0, page: 1, page_size: 50 })
    if (pathname === '/api/tags') return ok({ items: [], total: 0, page: 1, page_size: 50 })
    if (pathname === '/api/projects' || pathname === '/api/approval-projects') {
      return ok({ items: [], total: 0, page: 1, page_size: 50 })
    }
    if (pathname.startsWith('/api/approval-source/')) {
      return ok({ has_approval: false, approval: null, project_id: '', can_submit: pathname.endsWith('/layer-allowed-doubt') })
    }

    if (pathname === '/api/audits/layer-five-categories') return ok(mixedFiveCatAudit)
    if (pathname === '/api/audits/layer-8-all-system-failed') return ok(allSystemFailedAudit)
    if (pathname === '/api/audits/layer-live-steps') return ok(liveStepsAuditV1)
    if (pathname === '/api/audits/layer-live-zero-steps') return ok(liveZeroStepsAudit)
    if (pathname === '/api/audits/layer-legacy-incomplete') return ok(legacyIncompleteAudit)
    if (pathname === '/api/audits/layer-legacy-clean') return ok(legacyCleanAudit)
    if (pathname === '/api/audits/layer-local-gap') return ok(localWithGap)
    if (pathname === '/api/audits/layer-allowed-doubt') return ok(allowedDoubt)
    if (pathname === '/api/audits/layer-completed-doubt') return ok(completedDoubtAudit)

    if (pathname === '/api/audits/layer-live-zero-steps/progress') {
      return ok({
        type: 'audit',
        status: 'running',
        stage: 'verifying',
        stage_label: '逐段核验中',
        percent: 25,
        done_points: 0,
        total_points: 4,
        remaining_points: 4,
        results_version: 1,
        review_unit: 'group',
        total_groups: 4,
        checked_pairs: 2,
        total_pairs: 16,
        synthesized_points: 0,
        synthesis_state: 'running',
        synthesis_steps_done: 0,
        synthesis_steps_total: 0,
        synthesis_planned_points: 0,
        updated_at: now,
        poll_after_ms: 10000,
      })
    }

    if (pathname === '/api/audits/layer-live-steps/progress') {
      liveProgressPollCount += 1
      if (liveProgressPollCount === 1) {
        return ok({
          type: 'audit',
          status: 'running',
          stage: 'synthesizing',
          stage_label: '分层综合中',
          percent: 42,
          done_points: 1,
          total_points: 4,
          remaining_points: 3,
          results_version: 1,
          review_unit: 'group',
          total_groups: 4,
          checked_pairs: 12,
          total_pairs: 16,
          synthesized_points: 1,
          synthesis_state: 'running',
          synthesis_steps_done: 2,
          synthesis_steps_total: 5,
          synthesis_planned_points: 2,
          updated_at: now,
          poll_after_ms: 150,
        })
      }
      return ok({
        type: 'audit',
        status: 'running',
        stage: 'synthesizing',
        stage_label: '分层综合中',
        percent: 68,
        done_points: 1,
        total_points: 4,
        remaining_points: 3,
        results_version: 1,
        review_unit: 'group',
        total_groups: 4,
        checked_pairs: 16,
        total_pairs: 16,
        synthesized_points: 1,
        synthesis_state: 'running',
        synthesis_steps_done: 4,
        synthesis_steps_total: 9,
        synthesis_planned_points: 3,
        updated_at: now,
        poll_after_ms: 10000,
      })
    }

    if (pathname.startsWith('/api/audits/') && pathname.endsWith('/lineage')) return ok({ items: [] })
    if (pathname.startsWith('/api/audits/') && pathname.endsWith('/approvals')) {
      return ok({ items: [], total: 0, page: 1, page_size: 20 })
    }
    return ok({ items: [], total: 0, page: 1, page_size: 20 })
  })

  // =========================================================================
  // Scenario 1: All 3 new codes + synthesis_section_error + all 5 categories
  // =========================================================================
  await page.goto(`${base}/audits/layer-five-categories`)
  const overviewPanel = page.locator('[data-report-overview]')
  await overviewPanel.waitFor({ state: 'visible' })

  const summaryBar = page.locator('[data-overview-summary-bar]')
  const summaryBarText = await summaryBar.innerText()
  check(
    summaryBarText.includes('8 项尚未完成核验') &&
      summaryBarText.includes('系统核验失败或未核完，不代表材料本身不通过') &&
      !summaryBarText.includes('未发现待处理问题'),
    'S1 overview summary bar clarifies 8 incomplete items do not mean material failure',
  )
  check(
    (await page.locator('[data-no-issues-state]').count()) === 0,
    'S1 overview never sets data-no-issues-state on incomplete report',
  )
  check(
    (await page.locator('[data-pending-issues-section]').count()) === 0,
    'S1 incomplete/system-failed items are never mixed into business pending/fail section',
  )

  // Anti-misleading notice visible immediately without clicking
  const sysNotice = page.locator('[data-system-failure-notice]')
  await sysNotice.waitFor({ state: 'visible' })
  const sysNoticeText = await sysNotice.innerText()
  check(
    sysNoticeText.includes('系统核验失败或尚未核完，不代表材料本身不通过') &&
      sysNoticeText.includes('不计入材料不通过'),
    'S1 incomplete section displays immediate anti-misleading notice',
  )

  // Category summary strip covers all 5 categories
  const catSummaryText = await page.locator('[data-failure-category-summary]').innerText()
  for (const expected of ['材料问题 1 项', '说明超长 1 项', '证据超限 2 项', '分段失败 3 项', '未核完 1 项']) {
    check(catSummaryText.includes(expected), `S1 overview category summary includes "${expected}"`)
  }

  // Synthesis steps shown in single authoritative terminal slot (`AuditCoveragePanel`), zero duplicate strips
  const detailStepsEl = page.locator('[data-audit-coverage] [data-coverage-synthesis-steps]')
  await detailStepsEl.waitFor({ state: 'visible' })
  const detailStepsText = await detailStepsEl.innerText()
  check(
    detailStepsText.includes('已核实综合步骤 5 / 当前已规划 12 步') &&
      detailStepsText.includes('已纳入规划 8 / 8 条规则') &&
      detailStepsText.includes('步骤完成不等同规则最终结论') &&
      (await page.locator('[data-report-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-overview-synthesis-steps]').count()) === 0,
    'S1 detail view shows synthesis step progress in single AuditCoveragePanel slot with zero duplicate strips',
  )

  // Expand incomplete items disclosure in overview
  await page.locator('[data-incomplete-disclosure] summary').click()
  const guideText = await page.locator('[data-failure-category-guide]').innerText()
  for (const label of ['材料问题', '说明超长', '证据超限', '分段失败', '未核完']) {
    check(guideText.includes(label), `S1 overview 5-category guide distinguishes "${label}"`)
  }

  const expectedOverviewItems = [
    ['L23-01', 'facts_too_long', '说明超长', '证据未核齐', '分段原因：分段说明超长', '不代表材料本身不通过'],
    ['L23-02', 'section_failed', '分段失败', '证据未核齐', '分段原因：分段返回格式异常', '不代表材料本身不通过'],
    ['L23-03', 'section_failed', '分段失败', '模型引文与原文不符', '综合回执无效', '不代表材料本身不通过'],
    ['L23-04', 'evidence_too_large', '证据超限', '单条完整证据超限', '分段原因：单段证据超出模型容量', '不代表材料本身不通过'],
    ['L23-05', 'evidence_too_large', '证据超限', '终审证据超出模型容量', '', '不代表材料本身不通过'],
    ['L23-06', 'section_failed', '分段失败', '分段核验回执无效', '', '不代表材料本身不通过'],
    ['L23-07', 'incomplete', '未核完', '模型响应超时', '', '不代表材料本身不通过'],
    ['L23-08', 'material_issue', '材料问题', '合同未取得可读正文', '', '对照原件核对或补充材料'],
  ]

  for (const [code, catKey, catLabel, diagLabel, secErrText, descSnippet] of expectedOverviewItems) {
    const item = page.locator(`[data-incomplete-item][data-point-code="${code}"]`)
    check((await item.count()) === 1, `S1 overview incomplete item ${code} rendered`)
    const itemCat = await item.getAttribute('data-failure-category')
    const itemText = await item.innerText()
    check(
      itemCat === catKey &&
        itemText.includes(catLabel) &&
        itemText.includes(diagLabel) &&
        itemText.includes(descSnippet),
      `S1 overview ${code} displays category "${catLabel}" (${catKey}), label "${diagLabel}", and accurate description`,
    )
    if (secErrText) {
      const secEl = item.locator('[data-synthesis-section-error]')
      check(
        (await secEl.count()) === 1 && (await secEl.innerText()).includes(secErrText),
        `S1 overview ${code} renders synthesis_section_error "${secErrText}"`,
      )
    } else {
      check(
        (await item.locator('[data-synthesis-section-error]').count()) === 0,
        `S1 overview ${code} omits section-error tag when absent`,
      )
    }
  }

  // Check AuditModelDiagnostics translates layered & section validation codes
  const diagPanel = page.locator('[data-model-diagnostics]')
  await diagPanel.waitFor({ state: 'visible' })
  if (!(await diagPanel.locator('details').evaluate((el) => el.open))) {
    await diagPanel.locator('[data-diagnostics-summary]').click()
  }
  const diagPanelText = await diagPanel.innerText()
  check(
    diagPanelText.includes('分段说明超长') &&
      diagPanelText.includes('综合回执无效') &&
      diagPanelText.includes('单条完整证据超限'),
    'S1 AuditModelDiagnostics translates section_facts_long / layered_final_invalid / layered_context_too_small',
  )
  await checkDesktopFit('S1 overview with 5 categories & diagnostics expanded')

  // Switch to Per-Point Results tab (`逐点核验明细`)
  await page.locator('[data-view-tab="results"]').click()
  const resultsNotice = page.locator('[data-results-incomplete-notice]')
  await resultsNotice.waitFor({ state: 'visible' })
  const resultsNoticeText = await resultsNotice.innerText()
  check(
    resultsNoticeText.includes('系统核验失败或尚未核完，不代表材料本身不通过'),
    'S1 results tab displays top anti-misleading notice',
  )

  for (const [code, catKey, catLabel, diagLabel, secErrText, descSnippet] of expectedOverviewItems) {
    const card = page.locator('[data-result-point]').filter({ hasText: code }).first()
    check((await card.count()) === 1, `S1 results tab renders point ${code}`)
    const cardText = await card.innerText()
    const diagCodeText = await card.locator('[data-result-diagnostic-code]').innerText()
    const noteEl = card.locator('[data-result-failure-note]')
    const noteText = await noteEl.innerText()
    check(
      diagCodeText.trim() === diagLabel &&
        (await noteEl.getAttribute('data-failure-category')) === catKey &&
        cardText.includes(catLabel) &&
        noteText.includes(catLabel) &&
        noteText.includes(descSnippet),
      `S1 results ${code} displays exact diagnostic "${diagLabel}", category "${catLabel}", and clear explanation`,
    )
    if (secErrText) {
      check(
        (await card.locator('[data-synthesis-section-error]').innerText()).includes(secErrText),
        `S1 results ${code} displays "${secErrText}"`,
      )
    } else {
      check(
        (await card.locator('[data-synthesis-section-error]').count()) === 0,
        `S1 results ${code} omits section-error tag when absent`,
      )
    }
  }
  await checkDesktopFit('S1 results tab with 5 categories')

  // =========================================================================
  // Scenario 2: Full 8/8 pure system-failure report (business fail=0, pass=0)
  // =========================================================================
  await page.goto(`${base}/audits/layer-8-all-system-failed`)
  await page.locator('[data-incomplete-section]').waitFor({ state: 'visible' })
  const s2OverviewText = await page.locator('[data-report-overview]').innerText()
  check(
    (await page.locator('[data-no-issues-state]').count()) === 0 &&
      (await page.locator('[data-pending-issues-section]').count()) === 0 &&
      !s2OverviewText.includes('未发现待处理问题') &&
      s2OverviewText.includes('系统核验失败或尚未核完，不代表材料本身不通过') &&
      s2OverviewText.includes('8 项尚未完成核验'),
    'S2 full 8/8 incomplete failed report never shows no-issues state or material failure',
  )
  await checkDesktopFit('S2 full 8/8 incomplete failed report')

  // =========================================================================
  // Scenario 3: Running report with growing synthesis_steps_done/total/planned_points
  // =========================================================================
  await page.goto(`${base}/audits/layer-live-steps`)
  const taskStepsEl = page.locator('[data-task-progress] [data-synthesis-steps]')
  await taskStepsEl.waitFor({ state: 'visible' })

  // Wait for second progress poll where steps dynamically grow from 2/5 (2 rules) -> 4/9 (3 rules)
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-task-progress] [data-synthesis-steps]')
    return Boolean(el?.textContent?.includes('4 / 当前已规划 9 步'))
  })
  const grownStepsText = await taskStepsEl.innerText()
  check(
    grownStepsText.includes('已核实综合步骤 4 / 当前已规划 9 步') &&
      grownStepsText.includes('已纳入规划 3 / 4 条规则') &&
      grownStepsText.includes('步骤数随规则进入综合可能继续增长，步骤完成不等同规则最终结论') &&
      (await page.locator('[data-report-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-overview-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-no-issues-state]').count()) === 0,
    'S3 running report dynamically reflects growing synthesis_steps in single TaskProgress slot without duplicate strips',
  )
  await checkDesktopFit('S3 live running report with growing synthesis steps')

  // Scenario 3b: Running report with all-zero synthesis step fields must not render 0/0 or empty live banner
  await page.goto(`${base}/audits/layer-live-zero-steps`)
  await page.locator('[data-task-progress]').waitFor({ state: 'visible' })
  await page.waitForTimeout(200)
  const zeroBodyText = await page.locator('body').innerText()
  check(
    (await page.locator('[data-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-live-stage-banner]').count()) === 0 &&
      !zeroBodyText.includes('0 / 当前已规划 0 步'),
    'S3b all-zero synthesis step fields hide synthesis steps and never render empty live banner or 0/0',
  )
  await checkDesktopFit('S3b live running report with all-zero synthesis steps')

  // =========================================================================
  // Scenario 4: Legacy reports missing all new fields + completed doubt guard
  // =========================================================================
  await page.goto(`${base}/audits/layer-legacy-incomplete`)
  await page.locator('[data-incomplete-section]').waitFor({ state: 'visible' })
  check(
    (await page.locator('[data-coverage-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-report-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-overview-synthesis-steps]').count()) === 0,
    'S4a legacy incomplete report renders zero synthesis-step elements when fields absent',
  )
  await page.locator('[data-incomplete-disclosure] summary').click()
  check(
    (await page.locator('[data-synthesis-section-error]').count()) === 0 &&
      (await page.locator('[data-incomplete-item]').innerText()).includes('未核完') &&
      (await page.locator('[data-incomplete-item]').innerText()).includes('核验未完成'),
    'S4a legacy incomplete report smoothly classifies strict_incomplete without synthesis_section_error',
  )
  await checkDesktopFit('S4a legacy incomplete report')

  await page.goto(`${base}/audits/layer-legacy-clean`)
  await page.locator('[data-no-issues-state]').waitFor({ state: 'visible' })
  check(
    (await page.locator('[data-coverage-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-report-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-overview-synthesis-steps]').count()) === 0 &&
      (await page.locator('[data-incomplete-section]').count()) === 0,
    'S4b legacy clean completed report retains data-no-issues-state and renders zero extra synthesis-step chrome',
  )
  await checkDesktopFit('S4b legacy clean completed report')

  // Scenario 4c: Completed `doubt` + `batch_disagreement` never gets misleading `未核完` badge
  await page.goto(`${base}/audits/layer-completed-doubt`)
  await page.locator('[data-view-tab="results"]').click()
  const doubtCard = page.locator('[data-result-point]').filter({ hasText: 'L23-01' }).first()
  await doubtCard.waitFor({ state: 'visible' })
  const doubtCardText = await doubtCard.innerText()
  check(
    doubtCardText.includes('分批判断不一致') &&
      (await doubtCard.locator('[data-failure-category]').count()) === 0 &&
      (await doubtCard.locator('[data-result-failure-note]').count()) === 0 &&
      !doubtCardText.includes('未核完'),
    'S4c completed doubt item with batch_disagreement never receives misleading 未核完 badge',
  )
  await checkDesktopFit('S4c completed doubt item')

  await page.goto(base + '/audits/layer-local-gap')
  await page.locator('[data-pending-synthesis]').first().waitFor()
  const dualOverview = await page.locator('[data-report-overview]').innerText()
  check((await page.locator('[data-overview-issue]').count()) === 2 &&
    (await page.locator('[data-incomplete-item]').count()) === 0 &&
    (await page.locator('[data-manual-review-files]').count()) === 0 &&
    dualOverview.includes('其中 2 项综合未完成') && dualOverview.includes('开始日期晚于结束日期') &&
    dualOverview.includes('分段缺少原片回执') && dualOverview.includes('模型引文与原文不符'),
    'S5 two local findings remain distinct with exact synthesis failures and no duplicate issues')
  check((await page.locator('.next-step-line').innerText()).includes('暂不可送审') &&
    await page.locator('[data-approval-submit-form]').count() === 0, 'S5 blocked source has no invitation to submit')
  await page.locator('[data-overview-issue][data-issue-verdict="doubt"] [data-pending-synthesis] button').click()
  await page.locator('[data-result-failure-note]').first().waitFor()
  check((await page.locator('[data-result-failure-note].is-system').count()) === 1 &&
    (await page.locator('[data-result-point]').innerText()).includes('模型引文与原文不符'),
    'S5 linked result shows the technical issue even when the material is also uncertain')
  await checkDesktopFit('S5 local plus technical')
  await page.goto(base + '/audits/layer-allowed-doubt')
  await page.locator('[data-approval-submit-form]').waitFor({ state: 'attached' })
  check(!(await page.locator('.next-step-line').innerText()).includes('暂不可送审') &&
    (await page.locator('[data-pending-synthesis]').count()) === 0,
    'S5 allowed partial_success with a normal doubt still offers manual submission')

  // =========================================================================
  // Final hygiene assertions
  // =========================================================================
  check(pageErrors.length === 0, `zero pageerror exceptions${pageErrors.length ? ': ' + pageErrors.join('; ') : ''}`)
  check(consoleErrors.length === 0, `zero console.error logs${consoleErrors.length ? ': ' + consoleErrors.join('; ') : ''}`)
  check(unexpectedWrites.length === 0, `zero unexpected write requests${unexpectedWrites.length ? ': ' + unexpectedWrites.join('; ') : ''}`)

  return checks
})
