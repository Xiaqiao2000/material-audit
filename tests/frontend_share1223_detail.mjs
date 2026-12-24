// Synthetic PC browser regression tests for SHARE-1223-FE (report detail coverage.rule_review.shared_evidence).
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage:
//   node tests/frontend_share1223_detail.mjs

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testShare1223Detail(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const now = '2026-12-23T15:18:00Z'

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
    id: 'qa-share-user',
    role: 'user',
    username: 'qa_share',
    display_name: '合成共享证据验收员',
    status: 'active',
  }

  const model = {
    id: 'share-model-1',
    name: '合成共享证据测试模型',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-share-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 1,
    max_concurrency: 2,
    supports_json_mode: true,
    temperature: 0,
  }

  const makeFile = (id, name, purpose = 'delivery') => ({
    id,
    snapshot_file_id: id,
    material_id: id,
    name,
    display_filename: name,
    parse_status: 'parsed',
    char_count: 2400,
    pages: 5,
    purpose,
  })

  const contractFile = makeFile('share-contract-1', '合成服务合同.pdf', 'contract')
  const fileA = makeFile('share-delivery-a', '合成交付报告甲.docx', 'delivery')
  const fileB = makeFile('share-delivery-b', '合成交付验收单乙.pdf', 'delivery')

  const ruleVersions = [
    {
      version_id: 'v-share',
      id: 'v-share',
      tag_id: 'spec',
      tag_name: '合成专项',
      name: '合成专项 v1',
      status: 'published',
      selection_mode: 'explicit',
    },
  ]

  const points = Array.from({ length: 6 }, (_, idx) => {
    const n = idx + 1
    return {
      id: `share-pt-${n}`,
      version_id: 'v-share',
      code: `SH-0${n}`,
      title: `合成共享证据规则 ${n}`,
      category: '专项',
      rule_type: 'mandatory',
      severity: n <= 2 ? 'critical' : 'normal',
      standard: `合成核验标准 ${n}`,
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: `合成整改建议 ${n}`,
    }
  })

  function makeResult(pt, verdict, extra = {}) {
    return {
      ...pt,
      point_id: pt.id,
      verdict,
      method: 'ai',
      reason: verdict === 'pass' ? `合成核验通过 ${pt.code}` : `合成核验状态 ${pt.code}`,
      suggestion: verdict === 'pass' ? '' : pt.suggestion,
      citations: [],
      ...extra,
    }
  }

  function buildAuditPayload(id, opts) {
    const resList = opts.results || []
    const countVerdict = (v) => resList.filter((r) => r.verdict === v).length
    const isComplete = opts.status === 'completed'

    const baseRuleReview = {
      state: opts.ruleReviewState ?? (isComplete ? 'complete' : 'incomplete'),
      review_unit: 'group',
      total_groups: 2,
      total_units: 24,
      total_points: points.length,
      completed_points: opts.completedPoints ?? resList.filter((r) => r.verdict !== 'incomplete').length,
      local_points: 0,
      checked_pairs: opts.checkedPairs ?? 12,
      total_pairs: 12,
      synthesized_points: opts.synthesizedPoints ?? resList.filter((r) => r.verdict !== 'incomplete').length,
      synthesis_state: opts.synthesisState ?? (isComplete ? 'complete' : 'incomplete'),
      ...('shared_evidence' in opts ? { shared_evidence: opts.shared_evidence } : {}),
    }

    const coverage = opts.legacyCoverage
      ? {
          state: 'legacy',
          ...('shared_evidence' in opts
            ? { rule_review: { state: 'legacy', shared_evidence: opts.shared_evidence } }
            : {}),
        }
      : {
          state: opts.coverageState ?? (opts.fast_full_text ? 'screening' : 'complete'),
          total_segments: 24,
          reviewed_segments: 24,
          total_files: 3,
          reviewed_files: 3,
          files: [
            { id: contractFile.id, name: contractFile.name, contract: true, status: 'complete', total_segments: 8, reviewed_segments: 8 },
            { id: fileA.id, name: fileA.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
            { id: fileB.id, name: fileB.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
          ],
          rule_review: baseRuleReview,
        }

    return {
      id,
      title: opts.title,
      mode: 'audit',
      review_stage: 'standard',
      notes: '',
      status: opts.status,
      operation_id: 'op-' + id,
      parent_audit_id: '',
      parent_audit: null,
      source_upload_operations: [],
      child_audits: [],
      created_at: now,
      finished_at: now,
      auto_submit: false,
      fast_full_text: Boolean(opts.fast_full_text),
      model,
      materials: [fileA, fileB],
      contracts: [contractFile],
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
      coverage,
    }
  }

  const audits = {
    // 1. Terminal completed report with all 5 positive shared_evidence counters
    'share-completed': buildAuditPayload('share-completed', {
      title: '合成终态完成共享证据报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p, idx) => makeResult(p, idx === 0 ? 'fail' : 'pass')),
      shared_evidence: {
        contract_units: 12,
        reused_contract_units: 9,
        delivery_units: 18,
        fact_count: 14,
        direct_points: 5,
      },
    }),

    // 2. Terminal partial_success with reused_contract_units === contract_units and direct_points === total_points,
    //    only 2/6 synthesized (both pass) -> must stay 核验未完成 and never trigger data-no-issues-state
    'share-partial-full-reuse': buildAuditPayload('share-partial-full-reuse', {
      title: '合成部分完成高复用未核完报告',
      status: 'partial_success',
      coverageState: 'complete',
      ruleReviewState: 'incomplete',
      synthesisState: 'incomplete',
      synthesizedPoints: 2,
      completedPoints: 2,
      results: points.slice(0, 2).map((p) => makeResult(p, 'pass')),
      shared_evidence: {
        contract_units: 10,
        reused_contract_units: 10,
        delivery_units: 16,
        fact_count: 11,
        direct_points: 6,
      },
    }),

    // 3. Terminal failed with reused_contract_units === contract_units and direct_points === total_points,
    //    synthesized 1/6 -> must stay 核验未完成 and never trigger data-no-issues-state
    'share-failed-full-reuse': buildAuditPayload('share-failed-full-reuse', {
      title: '合成失败终态高复用未核完报告',
      status: 'failed',
      coverageState: 'complete',
      ruleReviewState: 'incomplete',
      synthesisState: 'incomplete',
      synthesizedPoints: 1,
      completedPoints: 1,
      results: [
        makeResult(points[0], 'pass'),
        ...points.slice(1).map((p) => makeResult(p, 'incomplete')),
      ],
      shared_evidence: {
        contract_units: 8,
        reused_contract_units: 8,
        delivery_units: 12,
        fact_count: 7,
        direct_points: 6,
      },
    }),

    // 4a. Historical report without shared_evidence field
    'share-legacy-missing': buildAuditPayload('share-legacy-missing', {
      title: '合成旧版无共享证据字段报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
    }),

    // 4b. Legacy coverage state report (even if shared_evidence were attached)
    'share-legacy-state': buildAuditPayload('share-legacy-state', {
      title: '合成历史快照状态报告',
      status: 'completed',
      legacyCoverage: true,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: {
        contract_units: 6,
        reused_contract_units: 4,
        delivery_units: 9,
        fact_count: 5,
        direct_points: 2,
      },
    }),

    // 5a. Mixed invalid + valid: reused_contract_units > contract_units, negative, float, string, array
    'share-invalid-mixed': buildAuditPayload('share-invalid-mixed', {
      title: '合成异常混合值共享证据报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: {
        contract_units: 4,
        reused_contract_units: 9,
        delivery_units: 7,
        fact_count: -3,
        direct_points: 2.5,
      },
    }),

    // 5b. All invalid types (negative, string, array, float, null)
    'share-invalid-all-bad': buildAuditPayload('share-invalid-all-bad', {
      title: '合成全非法值共享证据报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: {
        contract_units: -5,
        reused_contract_units: '3',
        delivery_units: [8],
        fact_count: 'bad',
        direct_points: 1.5,
      },
    }),

    // 5c. All zero counters
    'share-invalid-zeros': buildAuditPayload('share-invalid-zeros', {
      title: '合成全零共享证据报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: {
        contract_units: 0,
        reused_contract_units: 0,
        delivery_units: 0,
        fact_count: 0,
        direct_points: 0,
      },
    }),

    // 5d. reused_contract_units > contract_units when contract_units is 0 (must hide completely)
    'share-invalid-reused-gt-zero': buildAuditPayload('share-invalid-reused-gt-zero', {
      title: '合成零合同越界复用报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: {
        contract_units: 0,
        reused_contract_units: 5,
        delivery_units: 0,
        fact_count: 0,
        direct_points: 0,
      },
    }),

    // 5e. Non-object shared_evidence (array)
    'share-invalid-array': buildAuditPayload('share-invalid-array', {
      title: '合成数组形态共享证据报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: [12, 9, 18, 14, 5],
    }),

    // 5f. Non-object shared_evidence (string)
    'share-invalid-string': buildAuditPayload('share-invalid-string', {
      title: '合成字符串形态共享证据报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: '12',
    }),

    // 5g. null & empty object
    'share-invalid-null': buildAuditPayload('share-invalid-null', {
      title: '合成空值共享证据报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: null,
    }),

    'share-invalid-empty': buildAuditPayload('share-invalid-empty', {
      title: '合成空对象共享证据报告',
      status: 'completed',
      coverageState: 'complete',
      ruleReviewState: 'complete',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: {},
    }),

    // 6. fast_full_text screening report -> must NOT render [data-coverage-shared-evidence]
    'share-fast-full-text': buildAuditPayload('share-fast-full-text', {
      title: '合成初筛报告隐藏共享证据',
      status: 'completed',
      fast_full_text: true,
      coverageState: 'screening',
      ruleReviewState: 'screening',
      synthesisState: 'complete',
      synthesizedPoints: 6,
      completedPoints: 6,
      results: points.map((p) => makeResult(p, 'pass')),
      shared_evidence: {
        contract_units: 12,
        reused_contract_units: 9,
        delivery_units: 18,
        fact_count: 14,
        direct_points: 5,
      },
    }),
  }

  page.on('pageerror', (e) => pageErrors.push(e.message || String(e)))
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text())
  })

  await page.addInitScript(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-share-session'))

  await page.route(base + '/api/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const apiPath = url.pathname.split('/api/')[1] || ''
    const ok = (data) => route.fulfill({ json: { code: 0, data } })
    const list = (items) => ok({ items, total: items.length, page: 1, page_size: 100 })

    if (req.method() !== 'GET') {
      unexpectedWrites.push(`${req.method()} ${apiPath}`)
      return route.fulfill({ status: 403, json: { code: 'forbidden', message: 'unexpected write' } })
    }

    if (apiPath === 'auth/me') return ok(user)
    if (apiPath === 'models') return list([model])
    if (apiPath === 'approval-projects') return list([{ id: 'proj-share', name: '合成项目', formal: true }])
    if (apiPath === 'operations') return list([])
    if (apiPath === 'ai-tasks') return list([])
    if (apiPath.startsWith('approval-source/')) return ok({ has_approval: false })
    if (/^audits\/[^/]+\/lineage$/.test(apiPath)) return ok([])

    const match = apiPath.match(/^audits\/([^/]+)$/)
    if (match && audits[match[1]]) return ok(audits[match[1]])

    return list([])
  })

  await page.setViewportSize({ width: 1440, height: 900 })

  // =========================================================================
  // Case 1: Terminal completed report displays all 5 shared_evidence counters once
  // =========================================================================
  await page.goto(base + '/audits/share-completed')
  const cov1 = page.locator('[data-audit-coverage]')
  await cov1.waitFor()
  const se1 = page.locator('[data-coverage-shared-evidence]')
  await se1.waitFor()

  const se1Text = await se1.innerText()
  const head1Text = await cov1.locator('.coverage-head').innerText()
  const page1BodyText = await page.locator('body').innerText()
  const leadOccurrences = page1BodyText.split('共享证据不代表审核完成或通过').length - 1

  check(
    head1Text.includes('核验完成') &&
    (await se1.count()) === 1 &&
    (await page.locator('[data-task-progress]').count()) === 0 &&
    leadOccurrences === 1,
    `C1-completed: single [data-coverage-shared-evidence] display with zero duplication and no TaskProgress in terminal state (count=${await se1.count()}, occurrences=${leadOccurrences})`,
  )
  check(
    se1Text.includes('合同原文 12 片（复用已有索引 9 片）') &&
    se1Text.includes('交付原文 18 片') &&
    se1Text.includes('事实线索 14 处') &&
    se1Text.includes('计划通读全文 5 项（非完成数）'),
    `C1-completed: renders all 5 shared_evidence metrics with direct_points marked as planned count (actual: ${se1Text})`,
  )
  check(
    se1Text.includes('共享证据不代表审核完成或通过') &&
    se1Text.includes('各规则独立判断'),
    `C1-completed: explicitly clarifies shared evidence / local passage matching is not pass and rules are synthesized independently (actual: ${se1Text})`,
  )
  await checkDesktopFit('C1-completed')

  // =========================================================================
  // Case 2: Terminal partial_success with full reuse & direct_points === total_points
  // =========================================================================
  await page.goto(base + '/audits/share-partial-full-reuse')
  const cov2 = page.locator('[data-audit-coverage]')
  await cov2.waitFor()
  const se2 = cov2.locator('[data-coverage-shared-evidence]')
  await se2.waitFor()

  const head2Text = await cov2.locator('.coverage-head').innerText()
  const se2Text = await se2.innerText()
  const overview2Text = await page.locator('[data-overview-summary-bar]').innerText()

  check(
    head2Text.includes('核验未完成') &&
    !head2Text.includes('核验完成') &&
    (await page.locator('[data-no-issues-state]').count()) === 0 &&
    !overview2Text.includes('未发现待处理问题') &&
    (await page.locator('[data-task-progress]').count()) === 0,
    `C2-partial: reused_contract_units===contract_units & direct_points===total_points still shows 核验未完成 and blocks no-issues/pass state (head: ${head2Text})`,
  )
  check(
    (await page.locator('[data-coverage-shared-evidence]').count()) === 1 &&
    se2Text.includes('合同原文 10 片（复用已有索引 10 片）') &&
    se2Text.includes('交付原文 16 片') &&
    se2Text.includes('事实线索 11 处') &&
    se2Text.includes('计划通读全文 6 项（非完成数）') &&
    se2Text.includes('共享证据不代表审核完成或通过'),
    `C2-partial: renders shared_evidence with planned/non-pass guard text (actual: ${se2Text})`,
  )
  await checkDesktopFit('C2-partial-full-reuse')

  // =========================================================================
  // Case 3: Terminal failed with full reuse & direct_points === total_points
  // =========================================================================
  await page.goto(base + '/audits/share-failed-full-reuse')
  const cov3 = page.locator('[data-audit-coverage]')
  await cov3.waitFor()
  const se3 = cov3.locator('[data-coverage-shared-evidence]')
  await se3.waitFor()

  const head3Text = await cov3.locator('.coverage-head').innerText()
  const se3Text = await se3.innerText()

  check(
    head3Text.includes('核验未完成') &&
    !head3Text.includes('核验完成') &&
    (await page.locator('[data-no-issues-state]').count()) === 0 &&
    (await page.locator('[data-task-progress]').count()) === 0,
    `C3-failed: failed report with full reuse & direct_points===total_points stays 核验未完成 with no false pass (head: ${head3Text})`,
  )
  check(
    (await page.locator('[data-coverage-shared-evidence]').count()) === 1 &&
    se3Text.includes('合同原文 8 片（复用已有索引 8 片）') &&
    se3Text.includes('计划通读全文 6 项（非完成数）') &&
    se3Text.includes('共享证据不代表审核完成或通过'),
    `C3-failed: renders shared_evidence cleanly under failed status (actual: ${se3Text})`,
  )
  await checkDesktopFit('C3-failed-full-reuse')

  // =========================================================================
  // Case 4: Legacy reports (missing shared_evidence & legacy coverage state)
  // =========================================================================
  await page.goto(base + '/audits/share-legacy-missing')
  const cov4a = page.locator('[data-audit-coverage]')
  await cov4a.waitFor()
  const cov4aText = await cov4a.innerText()
  check(
    cov4aText.includes('核验完成') &&
    (await page.locator('[data-coverage-shared-evidence]').count()) === 0 &&
    !cov4aText.includes('共享证据') &&
    !cov4aText.includes('NaN'),
    'C4a-legacy-missing: report without shared_evidence hides shared evidence row cleanly',
  )
  await checkDesktopFit('C4a-legacy-missing')

  await page.goto(base + '/audits/share-legacy-state')
  const cov4b = page.locator('[data-audit-coverage]')
  await cov4b.waitFor()
  const cov4bText = await cov4b.innerText()
  check(
    cov4bText.includes('历史报告未记录每段的核验结果') &&
    (await page.locator('[data-coverage-shared-evidence]').count()) === 0 &&
    !cov4bText.includes('共享证据'),
    'C4b-legacy-state: coverage.state===legacy hides shared evidence row even if rule_review carries counters',
  )
  await checkDesktopFit('C4b-legacy-state')

  // =========================================================================
  // Case 5: Abnormal / invalid values filtering & hiding
  // =========================================================================
  // 5a: mixed valid + invalid (reused > contract, negative, float)
  await page.goto(base + '/audits/share-invalid-mixed')
  const cov5a = page.locator('[data-audit-coverage]')
  await cov5a.waitFor()
  const se5a = cov5a.locator('[data-coverage-shared-evidence]')
  await se5a.waitFor()
  const se5aText = await se5a.innerText()
  check(
    (await se5a.count()) === 1 &&
    se5aText.includes('合同原文 4 片') &&
    se5aText.includes('交付原文 7 片') &&
    !se5aText.includes('复用已有索引 9') &&
    !se5aText.includes('9/4') &&
    !se5aText.includes('-3') &&
    !se5aText.includes('2.5') &&
    !se5aText.includes('NaN') &&
    !se5aText.includes('事实线索') &&
    !se5aText.includes('计划通读全文'),
    `C5a-mixed-invalid: filters out reused>contract (9>4), negative (-3), and float (2.5) while keeping valid contract/delivery counts (actual: ${se5aText})`,
  )
  await checkDesktopFit('C5a-mixed-invalid')

  // 5b-5g: all invalid / zero / out-of-range-over-zero / array / string / null / empty -> must hide completely
  const hiddenCases = [
    ['share-invalid-all-bad', 'C5b-all-invalid (negative/string/array/float)'],
    ['share-invalid-zeros', 'C5c-all-zeros'],
    ['share-invalid-reused-gt-zero', 'C5d-reused-gt-zero'],
    ['share-invalid-array', 'C5e-array'],
    ['share-invalid-string', 'C5f-string'],
    ['share-invalid-null', 'C5g-null'],
    ['share-invalid-empty', 'C5h-empty-object'],
  ]
  for (const [id, label] of hiddenCases) {
    await page.goto(base + '/audits/' + id)
    const cov = page.locator('[data-audit-coverage]')
    await cov.waitFor()
    const covText = await cov.innerText()
    check(
      (await page.locator('[data-coverage-shared-evidence]').count()) === 0 &&
      !covText.includes('共享证据') &&
      !covText.includes('NaN') &&
      !covText.includes('-5'),
      `${label}: hides [data-coverage-shared-evidence] with zero NaN/negative/invalid output`,
    )
  }
  await checkDesktopFit('C5-invalid-hidden')

  // =========================================================================
  // Case 6: fast_full_text hides shared_evidence row
  // =========================================================================
  await page.goto(base + '/audits/share-fast-full-text')
  const cov6 = page.locator('[data-audit-coverage]')
  await cov6.waitFor()
  const cov6Text = await cov6.innerText()
  check(
    cov6Text.includes('初筛结束 · 未逐片核验') &&
    (await page.locator('[data-coverage-shared-evidence]').count()) === 0 &&
    !cov6Text.includes('共享证据'),
    'C6-fast-full-text: fastReview mode hides [data-coverage-shared-evidence]',
  )
  await checkDesktopFit('C6-fast-full-text')

  check(unexpectedWrites.length === 0, `zero unexpected write requests (${unexpectedWrites.join(', ')})`)
  check(pageErrors.length === 0, `zero uncaught page errors (${pageErrors.join(' | ')})`)
  check(consoleErrors.length === 0, `zero console errors (${consoleErrors.join(' | ')})`)

  return checks
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  await runPC('SHARE-1223-FE report detail shared_evidence', testShare1223Detail)
}
