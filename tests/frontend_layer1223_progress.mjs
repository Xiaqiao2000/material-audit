// Synthetic PC browser regression tests for LAYER-1223-FE (layered synthesis step progress).
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage:
//   node tests/frontend_layer1223_progress.mjs

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testLayer1223Progress(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const now = '2026-12-23T14:10:00Z'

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
    id: 'qa-layer-user',
    role: 'user',
    username: 'qa_layer',
    display_name: '合成综合步骤验收员',
    status: 'active',
  }

  const model = {
    id: 'layer-model-1',
    name: '合成综合测试模型',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-layer-v1',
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
    char_count: 1800,
    pages: 4,
    purpose: 'delivery',
  })

  const fileA = makeFile('layer-file-a', '合成交付文件甲.docx')
  const fileB = makeFile('layer-file-b', '合成交付文件乙.pdf')

  const ruleVersions = [
    { version_id: 'v-layer', id: 'v-layer', tag_id: 'spec', tag_name: '合成专项', name: '合成专项 v1', status: 'published', selection_mode: 'explicit' },
  ]

  const points = Array.from({ length: 8 }, (_, idx) => {
    const n = idx + 1
    return {
      id: `pt-${n}`,
      version_id: 'v-layer',
      code: `L-0${n}`,
      title: `合成规则条目 ${n}`,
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
    const ruleReview = opts.legacyCoverage
      ? undefined
      : {
          state: opts.ruleReviewState ?? (isComplete ? 'complete' : 'incomplete'),
          review_unit: 'group',
          total_groups: 2,
          total_units: 16,
          total_points: points.length,
          completed_points: opts.completedPoints ?? resList.filter((r) => r.verdict !== 'incomplete').length,
          local_points: 0,
          checked_pairs: opts.checkedPairs ?? 16,
          total_pairs: 16,
          synthesized_points: opts.synthesizedPoints ?? resList.filter((r) => r.verdict !== 'incomplete').length,
          synthesis_state: opts.synthesisState ?? (isComplete ? 'complete' : 'incomplete'),
          ...(opts.ruleReviewSteps || {}),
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
      finished_at: opts.status === 'running' ? null : now,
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
      results_version: opts.results_version,
      point_states: opts.point_states,
      remaining_points: opts.remaining_points,
      pending_tables: opts.pending_tables,
      ...(opts.topLevelSteps || {}),
      coverage: opts.legacyCoverage
        ? { state: 'legacy' }
        : {
            state: opts.coverageState ?? (opts.status === 'running' ? 'running' : 'complete'),
            total_segments: 16,
            reviewed_segments: 16,
            total_files: 2,
            reviewed_files: 2,
            files: [
              { id: fileA.id, name: fileA.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
              { id: fileB.id, name: fileB.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
            ],
            rule_review: ruleReview,
          },
    }
  }

  // Dynamic state for P1 (step growth across polls)
  let p1Stage = 0
  let p1ProgressCalls = 0
  let p4RunningProgressCalls = 0

  function p1Progress() {
    if (p1Stage === 0) {
      return {
        status: 'running',
        stage: 'synthesizing',
        stage_label: '跨材料综合',
        percent: 38, // deliberately != 2/4 (50%)
        done_points: 1,
        total_points: 8,
        total_groups: 2,
        review_unit: 'group',
        checked_pairs: 16,
        total_pairs: 16,
        synthesized_points: 1,
        synthesis_state: 'running',
        synthesis_steps_done: 2,
        synthesis_steps_total: 4,
        synthesis_planned_points: 2,
        coverage_state: 'complete',
        rule_review_state: 'running',
        total_segments: 16,
        reviewed_segments: 16,
        total_files: 2,
        reviewed_files: 2,
        results_version: 1,
        remaining_points: 7,
        pending_tables: 0,
        point_states: points.map((p, i) => ({
          point_id: p.id,
          state: i === 0 ? 'completed' : i < 2 ? 'synthesizing' : 'checking',
        })),
        updated_at: now,
        poll_after_ms: 120,
      }
    }
    return {
      status: 'running',
      stage: 'synthesizing',
      stage_label: '跨材料综合',
      percent: 61, // deliberately != 4/10 (40%)
      done_points: 3,
      total_points: 8,
      total_groups: 2,
      review_unit: 'group',
      checked_pairs: 16,
      total_pairs: 16,
      synthesized_points: 3,
      synthesis_state: 'running',
      synthesis_steps_done: 4,
      synthesis_steps_total: 10,
      synthesis_planned_points: 5,
      coverage_state: 'complete',
      rule_review_state: 'running',
      total_segments: 16,
      reviewed_segments: 16,
      total_files: 2,
      reviewed_files: 2,
      results_version: 2,
      remaining_points: 5,
      pending_tables: 0,
      point_states: points.map((p, i) => ({
        point_id: p.id,
        state: i < 3 ? 'completed' : i < 5 ? 'synthesizing' : 'checking',
      })),
      updated_at: now,
      poll_after_ms: 120,
    }
  }

  function p1Detail() {
    const settled = p1Stage === 0 ? 1 : 3
    return buildAuditPayload('layer-p1', {
      title: '合成综合步骤动态增长报告',
      status: 'running',
      coverageState: 'complete',
      ruleReviewState: 'running',
      synthesisState: 'running',
      synthesizedPoints: settled,
      completedPoints: settled,
      results_version: p1Stage === 0 ? 1 : 2,
      remaining_points: 8 - settled,
      pending_tables: 0,
      results: points.slice(0, settled).map((p) => makeResult(p, 'pass')),
      point_states: p1Progress().point_states,
      ruleReviewSteps:
        p1Stage === 0
          ? { synthesis_steps_done: 2, synthesis_steps_total: 4, synthesis_planned_points: 2 }
          : { synthesis_steps_done: 4, synthesis_steps_total: 10, synthesis_planned_points: 5 },
    })
  }

  // P2: steps locally full (4/4), planned 2/8, synthesized 1/8, backend percent=100 -> must cap at 99% and never claim complete/no-issues
  const p2Detail = buildAuditPayload('layer-p2', {
    title: '合成步骤局部走满但未核完报告',
    status: 'running',
    coverageState: 'complete',
    ruleReviewState: 'running',
    synthesisState: 'running',
    synthesizedPoints: 1,
    completedPoints: 1,
    results_version: 1,
    remaining_points: 7,
    pending_tables: 0,
    results: [makeResult(points[0], 'pass')],
    point_states: points.map((p, i) => ({
      point_id: p.id,
      state: i === 0 ? 'completed' : i === 1 ? 'synthesizing' : 'queued',
    })),
    ruleReviewSteps: {
      synthesis_steps_done: 4,
      synthesis_steps_total: 4,
      synthesis_planned_points: 2,
    },
  })

  const p2Progress = {
    status: 'running',
    stage: 'synthesizing',
    stage_label: '跨材料综合',
    percent: 100, // deliberately 100 to verify frontend caps at 99% while incomplete
    done_points: 1,
    total_points: 8,
    total_groups: 2,
    review_unit: 'group',
    checked_pairs: 16,
    total_pairs: 16,
    synthesized_points: 1,
    synthesis_state: 'running',
    synthesis_steps_done: 4,
    synthesis_steps_total: 4,
    synthesis_planned_points: 2,
    coverage_state: 'complete',
    rule_review_state: 'running',
    total_segments: 16,
    reviewed_segments: 16,
    total_files: 2,
    reviewed_files: 2,
    results_version: 1,
    remaining_points: 7,
    pending_tables: 0,
    point_states: p2Detail.point_states,
    updated_at: now,
    poll_after_ms: 400,
  }

  // P3a: terminal failed
  const p3FailedDetail = buildAuditPayload('layer-p3-failed', {
    title: '合成终态失败综合步骤报告',
    status: 'failed',
    coverageState: 'complete',
    ruleReviewState: 'incomplete',
    synthesisState: 'incomplete',
    synthesizedPoints: 2,
    completedPoints: 2,
    results: [
      makeResult(points[0], 'pass'),
      makeResult(points[1], 'fail'),
      ...points.slice(2).map((p) => makeResult(p, 'incomplete', { diagnostic_code: 'layered_evidence_incomplete' })),
    ],
    ruleReviewSteps: {
      synthesis_steps_done: 4,
      synthesis_steps_total: 10,
      synthesis_planned_points: 5,
    },
  })

  // P3b: terminal partial_success with locally full steps 4/4, planned 2/8, synthesized 1/8
  const p3PartialDetail = buildAuditPayload('layer-p3-partial', {
    title: '合成终态部分完成步骤局部走满报告',
    status: 'partial_success',
    coverageState: 'complete',
    ruleReviewState: 'incomplete',
    synthesisState: 'incomplete',
    synthesizedPoints: 1,
    completedPoints: 1,
    results: [
      makeResult(points[0], 'pass'),
      ...points.slice(1).map((p) => makeResult(p, 'incomplete', { diagnostic_code: 'layered_final_invalid' })),
    ],
    ruleReviewSteps: {
      synthesis_steps_done: 4,
      synthesis_steps_total: 4,
      synthesis_planned_points: 2,
    },
  })

  // P3c: terminal completed
  const p3CompletedDetail = buildAuditPayload('layer-p3-completed', {
    title: '合成终态完成综合步骤报告',
    status: 'completed',
    coverageState: 'complete',
    ruleReviewState: 'complete',
    synthesisState: 'complete',
    synthesizedPoints: 8,
    completedPoints: 8,
    results: points.map((p, idx) => makeResult(p, idx === 0 ? 'fail' : 'pass')),
    ruleReviewSteps: {
      synthesis_steps_done: 10,
      synthesis_steps_total: 10,
      synthesis_planned_points: 8,
    },
  })

  const tableOnlyPending = {
    ...p3CompletedDetail, id: 'layer-table-only', status: 'partial_success',
    operation_id: 'op-layer-table-only',
    coverage: { ...p3CompletedDetail.coverage, table_state: 'pending' },
  }

  // P4a: legacy running audit (NO synthesis_steps_* fields)
  const p4LegacyRunningDetail = buildAuditPayload('layer-p4-running', {
    title: '合成旧版无步骤字段运行中报告',
    status: 'running',
    coverageState: 'complete',
    ruleReviewState: 'running',
    synthesisState: 'running',
    synthesizedPoints: 2,
    completedPoints: 2,
    results: points.slice(0, 2).map((p) => makeResult(p, 'pass')),
  })

  const p4LegacyRunningProgress = {
    status: 'running',
    stage: 'synthesizing',
    stage_label: '跨材料综合',
    percent: 45,
    done_points: 2,
    total_points: 8,
    total_groups: 2,
    review_unit: 'group',
    checked_pairs: 16,
    total_pairs: 16,
    synthesized_points: 2,
    synthesis_state: 'running',
    coverage_state: 'complete',
    rule_review_state: 'running',
    total_segments: 16,
    reviewed_segments: 16,
    total_files: 2,
    reviewed_files: 2,
    updated_at: now,
    poll_after_ms: 150,
  }

  // P4b: legacy completed report (NO synthesis_steps_* fields)
  const p4LegacyCompletedDetail = buildAuditPayload('layer-p4-completed', {
    title: '合成旧版无步骤字段已完成报告',
    status: 'completed',
    coverageState: 'complete',
    ruleReviewState: 'complete',
    synthesisState: 'complete',
    synthesizedPoints: 8,
    completedPoints: 8,
    results: points.map((p) => makeResult(p, 'pass')),
  })

  // P4c: legacy snapshot (coverage.state === 'legacy')
  const p4LegacySnapshotDetail = buildAuditPayload('layer-p4-legacy', {
    title: '合成历史快照无步骤字段报告',
    status: 'completed',
    legacyCoverage: true,
    results: points.map((p) => makeResult(p, 'pass')),
  })

  page.on('pageerror', (e) => pageErrors.push(e.message || String(e)))
  page.on('console', (msg) => {
    if (msg.type() === 'error') consoleErrors.push(msg.text())
  })

  await page.addInitScript(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-layer-session'))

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
    if (apiPath === 'approval-projects') return list([{ id: 'proj-1', name: '合成项目', formal: true }])
    if (apiPath === 'operations') return list([])
    if (apiPath.startsWith('approval-source/')) return ok({ has_approval: false })
    if (/^audits\/[^/]+\/lineage$/.test(apiPath)) return ok([])

    if (apiPath === 'ai-tasks') {
      return list([
        {
          id: 'task-layer-active',
          type: 'audit',
          title: '合成抽屉步骤进度任务',
          audit_id: 'layer-p1',
          status: 'running',
          stage: 'synthesizing',
          stage_label: '跨材料综合',
          percent: 61,
          done_points: 3,
          total_points: 8,
          total_groups: 2,
          review_unit: 'group',
          checked_pairs: 16,
          total_pairs: 16,
          synthesized_points: 3,
          synthesis_state: 'running',
          synthesis_steps_done: 4,
          synthesis_steps_total: 10,
          synthesis_planned_points: 5,
          coverage_state: 'complete',
          rule_review_state: 'running',
          total_segments: 16,
          reviewed_segments: 16,
          total_files: 2,
          reviewed_files: 2,
          created_at: now,
          updated_at: now,
        },
        {
          id: 'task-legacy-active',
          type: 'audit',
          title: '合成抽屉旧版无步骤任务',
          audit_id: 'layer-p4-running',
          status: 'running',
          stage: 'verifying',
          stage_label: '逐条比对原文',
          percent: 45,
          done_points: 2,
          total_points: 8,
          coverage_state: 'complete',
          rule_review_state: 'running',
          total_segments: 16,
          reviewed_segments: 16,
          total_files: 2,
          reviewed_files: 2,
          created_at: now,
          updated_at: now,
        },
      ])
    }

    if (apiPath === 'audits/layer-p1') return ok(p1Detail())
    if (apiPath === 'audits/layer-p1/progress') {
      p1ProgressCalls++
      return ok(p1Progress())
    }

    if (apiPath === 'audits/layer-p2') return ok(p2Detail)
    if (apiPath === 'audits/layer-p2/progress') return ok(p2Progress)

    if (apiPath === 'audits/layer-p3-failed') return ok(p3FailedDetail)
    if (apiPath === 'audits/layer-p3-partial') return ok(p3PartialDetail)
    if (apiPath === 'audits/layer-table-only') return ok(tableOnlyPending)
    if (apiPath === 'audits/layer-p3-completed') return ok(p3CompletedDetail)

    if (apiPath === 'audits/layer-p4-running') return ok(p4LegacyRunningDetail)
    if (apiPath === 'audits/layer-p4-running/progress') {
      p4RunningProgressCalls++
      return ok(p4LegacyRunningProgress)
    }
    if (apiPath === 'audits/layer-p4-completed') return ok(p4LegacyCompletedDetail)
    if (apiPath === 'audits/layer-p4-legacy') return ok(p4LegacySnapshotDetail)

    return list([])
  })

  await page.setViewportSize({ width: 1440, height: 900 })

  // =========================================================================
  // P1: Dynamic growth across polls (2/4, 2/8 -> 4/10, 5/8) & backend percent respected
  // =========================================================================
  await page.goto(base + '/audits/layer-p1')
  const p1Task = page.locator('[data-task-progress]').first()
  const p1Steps = p1Task.locator('[data-synthesis-steps]')
  await p1Steps.waitFor()

  const p1Text0 = await p1Steps.innerText()
  const p1Heading0 = await p1Task.locator('.progress-heading').innerText()
  check(
    p1Text0.includes('已核实综合步骤 2 / 当前已规划 4 步') &&
    p1Text0.includes('已纳入规划 2 / 8 条规则') &&
    p1Text0.includes('步骤数随规则进入综合可能继续增长') &&
    p1Text0.includes('步骤完成不等同规则最终结论') &&
    (await p1Steps.getAttribute('data-synthesis-locally-full')) === 'false',
    `P1-poll1: renders 2/4 steps, planned 2/8 rules, and dynamic growth/non-conclusion notice (actual: ${p1Text0})`,
  )
  check(
    p1Heading0.includes('38%') && !p1Heading0.includes('50%'),
    `P1-poll1: uses backend percent=38% verbatim without overriding by 2/4=50% (actual: ${p1Heading0})`,
  )

  // Advance to stage 1: steps grow dynamically to 4/10 and planned 5/8, backend percent=61%
  p1Stage = 1
  await p1Task.locator('[data-synthesis-steps][data-synthesis-steps-total="10"]').waitFor({ timeout: 5000 })
  const p1Text1 = await p1Steps.innerText()
  const p1Heading1 = await p1Task.locator('.progress-heading').innerText()
  check(
    p1Text1.includes('已核实综合步骤 4 / 当前已规划 10 步') &&
    p1Text1.includes('已纳入规划 5 / 8 条规则') &&
    p1Text1.includes('步骤数随规则进入综合可能继续增长') &&
    p1Text1.includes('步骤完成不等同规则最终结论'),
    `P1-poll2: steps dynamically grew to 4/10 and planned 5/8 (actual: ${p1Text1})`,
  )
  check(
    p1Heading1.includes('61%') && !p1Heading1.includes('40%'),
    `P1-poll2: uses backend percent=61% verbatim without overriding by 4/10=40% (actual: ${p1Heading1})`,
  )
  await checkDesktopFit('P1-running-growth')

  // Compact mode check in AITaskDrawer
  await page.locator('[data-ai-tasks]').click()
  const drawerActive = page.locator('[data-task-id="task-layer-active"] [data-task-progress].compact')
  await drawerActive.waitFor()
  const drawerStepEl = drawerActive.locator('[data-synthesis-steps]')
  const drawerStepText = await drawerStepEl.innerText()
  const drawerStepTitle = (await drawerStepEl.getAttribute('title')) || ''
  const drawerPercentText = await drawerActive.locator('.progress-heading').innerText()
  check(
    drawerPercentText.includes('61%') &&
    drawerStepText.includes('已核实综合步骤 4 / 当前已规划 10 步') &&
    drawerStepText.includes('已纳入规划 5 / 8 条规则') &&
    drawerStepText.includes('步骤可增长，非最终结论') &&
    drawerStepTitle.includes('步骤数随规则进入综合可能继续增长') &&
    drawerStepTitle.includes('步骤完成不等同规则最终结论'),
    `P1-compact: AITaskDrawer compact TaskProgress renders concise step info + full tooltip (actual: ${drawerStepText})`,
  )
  const drawerOverflow = await page.evaluate(() => {
    const body = document.querySelector('.el-drawer__body')
    return body ? body.scrollWidth - body.clientWidth : 0
  })
  check(
    drawerOverflow <= 1,
    `P1-compact: AITaskDrawer has zero horizontal overflow with synthesis steps (delta=${drawerOverflow})`,
  )
  check(
    await page.locator('[data-task-id="task-legacy-active"] [data-synthesis-steps]').count() === 0,
    'P1-compact: legacy running task in AITaskDrawer renders no synthesis steps row',
  )
  await checkDesktopFit('P1-compact-drawer')
  await page.keyboard.press('Escape')

  // =========================================================================
  // P2: Locally full steps (4/4, planned 2/8, synthesized 1/8) must NEVER show 100%, complete, or no-issues
  // =========================================================================
  await page.goto(base + '/audits/layer-p2')
  const p2Task = page.locator('[data-task-progress]').first()
  const p2Steps = p2Task.locator('[data-synthesis-steps]')
  await p2Steps.waitFor()

  const p2Heading = await p2Task.locator('.progress-heading').innerText()
  const p2Text = await p2Steps.innerText()
  const p2OverviewText = await page.locator('[data-overview-summary-bar]').innerText()
  check(
    p2Heading.includes('99%') && !p2Heading.includes('100%'),
    `P2: locally full 4/4 steps with 1/8 synthesized caps percent at 99% and never shows 100% (actual: ${p2Heading})`,
  )
  check(
    (await p2Steps.getAttribute('data-synthesis-locally-full')) === 'true' &&
    p2Text.includes('已核实综合步骤 4 / 当前已规划 4 步') &&
    p2Text.includes('已纳入规划 2 / 8 条规则') &&
    p2Text.includes('当前已规划步骤已走完，仍有规则未出最终结论'),
    `P2: locally full 4/4 steps explicitly warns rules still lack final conclusions (actual: ${p2Text})`,
  )
  check(
    !p2OverviewText.includes('未发现待处理问题') &&
    await page.locator('[data-no-issues-state]').count() === 0,
    `P2: locally full steps with only 1 pass rule never triggers 未发现待处理问题 or no-issues state (actual: ${p2OverviewText})`,
  )
  await checkDesktopFit('P2-locally-full-running')

  // =========================================================================
  // P3: Terminal failed / partial_success / completed in AuditCoveragePanel
  // =========================================================================
  // P3a: failed
  await page.goto(base + '/audits/layer-p3-failed')
  const p3aCov = page.locator('[data-audit-coverage]')
  await p3aCov.waitFor()
  const p3aHead = await p3aCov.locator('.coverage-head').innerText()
  const p3aCounts = await p3aCov.locator('[data-strict-counts]').innerText()
  const p3aSteps = await p3aCov.locator('[data-coverage-synthesis-steps]').innerText()
  check(
    p3aHead.includes('核验未完成') &&
    p3aCounts.includes('跨材料综合 2 / 8 项') &&
    p3aSteps.includes('已核实综合步骤 4 / 当前已规划 10 步') &&
    p3aSteps.includes('已纳入规划 5 / 8 条规则') &&
    p3aSteps.includes('步骤完成不等同规则最终结论'),
    `P3a-failed: AuditCoveragePanel separates synthesis steps (4/10) from rule conclusions (2/8) under failed status`,
  )
  await checkDesktopFit('P3a-failed')

  // P3b: partial_success with locally full 4/4 steps & only 1/8 synthesized
  await page.goto(base + '/audits/layer-p3-partial')
  const p3bCov = page.locator('[data-audit-coverage]')
  await p3bCov.waitFor()
  const p3bHead = await p3bCov.locator('.coverage-head').innerText()
  const p3bStepEl = p3bCov.locator('[data-coverage-synthesis-steps]')
  const p3bStepText = await p3bStepEl.innerText()
  check(
    p3bHead.includes('核验未完成') &&
    !p3bHead.includes('核验完成') &&
    (await p3bStepEl.getAttribute('data-synthesis-locally-full')) === 'true' &&
    p3bStepText.includes('已核实综合步骤 4 / 当前已规划 4 步') &&
    p3bStepText.includes('已纳入规划 2 / 8 条规则') &&
    p3bStepText.includes('当前已规划步骤已走完，但尚有规则未形成最终结论，不可视为已完成或无问题') &&
    await page.locator('[data-no-issues-state]').count() === 0,
    `P3b-partial: locally full 4/4 steps under partial_success stays 核验未完成 and warns against treating as complete/no-issues`,
  )
  await checkDesktopFit('P3b-partial')

  // P3c: completed
  await page.goto(base + '/audits/layer-p3-completed')
  const p3cCov = page.locator('[data-audit-coverage]')
  await p3cCov.waitFor()
  const p3cHead = await p3cCov.locator('.coverage-head').innerText()
  const p3cStepEl = p3cCov.locator('[data-coverage-synthesis-steps]')
  const p3cStepText = await p3cStepEl.innerText()
  check(
    p3cHead.includes('核验完成') &&
    (await p3cStepEl.getAttribute('data-synthesis-locally-full')) === 'false' &&
    p3cStepText.includes('已核实综合步骤 10 / 当前已规划 10 步') &&
    p3cStepText.includes('已纳入规划 8 / 8 条规则') &&
    p3cStepText.includes('步骤完成不等同规则最终结论') &&
    !p3cStepText.includes('尚有规则未形成最终结论'),
    `P3c-completed: completed AuditCoveragePanel renders 10/10 steps & 8/8 planned cleanly without unfinished alarm`,
  )
  await checkDesktopFit('P3c-completed')
  await page.goto(base + '/audits/layer-table-only')
  const tableStep = page.locator('[data-coverage-synthesis-steps]')
  await tableStep.waitFor()
  check((await tableStep.getAttribute('data-synthesis-locally-full')) === 'false' &&
    !(await tableStep.innerText()).includes('尚有规则未形成最终结论') &&
    (await page.locator('[data-no-issues-state]').count()) === 0,
    'P3d table gap does not erase 8/8 finished rule conclusions or signal all clear')

  // =========================================================================
  // P4: Legacy compatibility (no new fields in running task, completed report, or legacy snapshot)
  // =========================================================================
  await page.goto(base + '/audits/layer-p4-running')
  const p4RunTask = page.locator('[data-task-progress]').first()
  await p4RunTask.waitFor()
  const p4Deadline = Date.now() + 3000
  while (p4RunningProgressCalls < 1 && Date.now() < p4Deadline) {
    await page.waitForTimeout(40)
  }
  const p4RunText = await p4RunTask.innerText()
  check(
    p4RunText.includes('45%') &&
    await p4RunTask.locator('[data-synthesis-steps]').count() === 0 &&
    !p4RunText.includes('已核实综合步骤') &&
    !p4RunText.includes('0 / 0'),
    `P4a-legacy-running: running task without step fields renders no synthesis steps row or 0/0`,
  )
  await checkDesktopFit('P4a-legacy-running')

  await page.goto(base + '/audits/layer-p4-completed')
  const p4DoneCov = page.locator('[data-audit-coverage]')
  await p4DoneCov.waitFor()
  const p4DoneText = await p4DoneCov.innerText()
  check(
    p4DoneText.includes('核验完成') &&
    await p4DoneCov.locator('[data-coverage-synthesis-steps]').count() === 0 &&
    !p4DoneText.includes('已核实综合步骤') &&
    !p4DoneText.includes('0 / 0'),
    `P4b-legacy-completed: completed report without step fields renders no synthesis steps row or 0/0`,
  )
  await checkDesktopFit('P4b-legacy-completed')

  await page.goto(base + '/audits/layer-p4-legacy')
  const p4SnapCov = page.locator('[data-audit-coverage]')
  await p4SnapCov.waitFor()
  const p4SnapText = await p4SnapCov.innerText()
  check(
    p4SnapText.includes('历史报告未记录每段的核验结果') &&
    await p4SnapCov.locator('[data-coverage-synthesis-steps]').count() === 0 &&
    !p4SnapText.includes('已核实综合步骤'),
    `P4c-legacy-snapshot: legacy coverage snapshot remains 100% compatible without synthesis steps row`,
  )
  await checkDesktopFit('P4c-legacy-snapshot')

  check(p1ProgressCalls >= 2, `P1 polled /progress multiple times (${p1ProgressCalls})`)
  check(unexpectedWrites.length === 0, `zero unexpected write requests (${unexpectedWrites.join(', ')})`)
  check(pageErrors.length === 0, `zero uncaught page errors (${pageErrors.join(' | ')})`)
  check(consoleErrors.length === 0, `zero console errors (${consoleErrors.join(' | ')})`)

  return checks
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  await runPC('LAYER-1223-FE synthesis step progress', testLayer1223Progress)
}
