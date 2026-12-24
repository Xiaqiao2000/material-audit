// Synthetic PC browser regression tests for SHARE-1223-FE (running progress shared_evidence display).
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage:
//   node tests/frontend_share1223_progress.mjs

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testShare1223Progress(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const now = '2026-12-23T15:25:00Z'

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
    char_count: 2200,
    pages: 5,
    purpose,
  })

  const contractFile = makeFile('share-contract-1', '合成主合同文本.pdf', 'contract')
  const deliveryFile = makeFile('share-delivery-1', '合成交付验收材料.docx', 'delivery')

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

  const points = Array.from({ length: 8 }, (_, idx) => {
    const n = idx + 1
    return {
      id: `pt-${n}`,
      version_id: 'v-share',
      code: `S-0${n}`,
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

  function makeResult(pt, verdict) {
    return {
      ...pt,
      point_id: pt.id,
      verdict,
      method: 'ai',
      reason: `合成核验说明 ${pt.code}`,
      suggestion: verdict === 'pass' ? '' : pt.suggestion,
      citations: [],
    }
  }

  function buildRunningAudit(id, title, settledCount = 1, extra = {}) {
    const resList = points.slice(0, settledCount).map((p) => makeResult(p, 'pass'))
    return {
      id,
      title,
      mode: 'audit',
      review_stage: 'standard',
      notes: '',
      status: 'running',
      operation_id: 'op-' + id,
      parent_audit_id: '',
      parent_audit: null,
      source_upload_operations: [],
      child_audits: [],
      created_at: now,
      finished_at: null,
      auto_submit: false,
      model,
      materials: [deliveryFile],
      contracts: [contractFile],
      rule_versions: ruleVersions,
      points,
      summary: {
        total: resList.length,
        pass: resList.length,
        fail: 0,
        missing: 0,
        doubt: 0,
        incomplete: 0,
      },
      results: resList,
      cross_findings: [],
      non_contract_items: [],
      results_version: extra.results_version ?? 1,
      remaining_points: points.length - settledCount,
      pending_tables: 0,
      point_states: points.map((p, i) => ({
        point_id: p.id,
        state: i < settledCount ? 'completed' : 'checking',
      })),
      coverage: {
        state: 'running',
        total_segments: 15,
        reviewed_segments: 10,
        total_files: 2,
        reviewed_files: 1,
        files: [
          { id: contractFile.id, name: contractFile.name, contract: true, status: 'complete', total_segments: 6, reviewed_segments: 6 },
          { id: deliveryFile.id, name: deliveryFile.name, contract: false, status: 'pending', total_segments: 9, reviewed_segments: 4 },
        ],
        rule_review: {
          state: 'running',
          review_unit: 'group',
          total_groups: 2,
          total_units: 15,
          total_points: points.length,
          completed_points: settledCount,
          local_points: 0,
          checked_pairs: 8,
          total_pairs: 16,
          synthesized_points: settledCount,
          synthesis_state: 'running',
        },
      },
    }
  }

  function buildRunningProgress(overrides = {}) {
    return {
      status: 'running',
      stage: 'verifying',
      stage_label: 'AI 逐条比对原文',
      percent: 42,
      done_points: 1,
      total_points: points.length,
      total_groups: 2,
      review_unit: 'group',
      checked_pairs: 8,
      total_pairs: 16,
      synthesized_points: 1,
      synthesis_state: 'running',
      coverage_state: 'running',
      rule_review_state: 'running',
      total_segments: 15,
      reviewed_segments: 10,
      total_files: 2,
      reviewed_files: 1,
      results_version: 1,
      remaining_points: points.length - 1,
      pending_tables: 0,
      point_states: points.map((p, i) => ({
        point_id: p.id,
        state: i === 0 ? 'completed' : 'checking',
      })),
      updated_at: now,
      poll_after_ms: 120,
      ...overrides,
    }
  }

  // Dynamic streaming state for S1:
  // stage 0: no shared_evidence
  // stage 1: contract_units + reused_contract_units + delivery_units
  // stage 2: adds fact_count + direct_points (= total_points) and backend percent=100 while still running
  let s1Stage = 0
  let s1ProgressCalls = 0
  const pollCounts = new Map()

  function s1Progress() {
    if (s1Stage === 0) {
      return buildRunningProgress({
        stage: 'reading',
        stage_label: 'AI 逐段核验事实',
        percent: 18,
        done_points: 0,
        synthesized_points: 0,
        remaining_points: 8,
        results_version: 1,
      })
    }
    if (s1Stage === 1) {
      return buildRunningProgress({
        stage: 'verifying',
        stage_label: 'AI 逐条比对原文',
        percent: 42, // deliberately != 4/6 (67%)
        done_points: 1,
        synthesized_points: 1,
        remaining_points: 7,
        results_version: 2,
        shared_evidence: {
          contract_units: 6,
          reused_contract_units: 4,
          delivery_units: 9,
        },
      })
    }
    return buildRunningProgress({
      stage: 'synthesizing',
      stage_label: 'AI 跨材料综合',
      percent: 100, // deliberately 100 while running & 3/8 done -> must cap at 99%
      done_points: 3,
      synthesized_points: 3,
      remaining_points: 5,
      results_version: 3,
      shared_evidence: {
        contract_units: 6,
        reused_contract_units: 6,
        delivery_units: 9,
        fact_count: 14,
        direct_points: 8,
      },
    })
  }

  const malformedCases = {
    'share-bad-null': {
      title: '合成异常值 null 运行态报告',
      progress: buildRunningProgress({ percent: 33, shared_evidence: null }),
    },
    'share-bad-array': {
      title: '合成异常值数组运行态报告',
      progress: buildRunningProgress({ percent: 34, shared_evidence: [6, 4, 9] }),
    },
    'share-bad-zeros': {
      title: '合成全零共享证据运行态报告',
      progress: buildRunningProgress({
        percent: 35,
        shared_evidence: {
          contract_units: 0,
          reused_contract_units: 0,
          delivery_units: 0,
          fact_count: 0,
          direct_points: 0,
        },
      }),
    },
    'share-bad-types': {
      title: '合成负数浮点字符串异常运行态报告',
      progress: buildRunningProgress({
        percent: 36,
        shared_evidence: {
          contract_units: -3,
          reused_contract_units: 1.5,
          delivery_units: '6',
          fact_count: 'NaN',
          direct_points: -1,
        },
      }),
    },
    'share-bad-zero-contract-reused': {
      title: '合成合同零片越界复用运行态报告',
      progress: buildRunningProgress({
        percent: 37,
        shared_evidence: {
          contract_units: 0,
          reused_contract_units: 5,
          delivery_units: 0,
          fact_count: 0,
          direct_points: 0,
        },
      }),
    },
    'share-bad-overflow': {
      title: '合成混合合法与越界非法值运行态报告',
      progress: buildRunningProgress({
        percent: 51,
        shared_evidence: {
          contract_units: 4,
          reused_contract_units: 9, // > contract_units -> must be filtered out
          delivery_units: 5,
          fact_count: -2,
          direct_points: 2.5,
        },
      }),
    },
    'share-legacy-running': {
      title: '合成历史缺字段运行态报告',
      progress: buildRunningProgress({ percent: 48 }),
    },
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
    if (apiPath === 'approval-projects') return list([{ id: 'proj-1', name: '合成项目', formal: true }])
    if (apiPath === 'operations') return list([])
    if (apiPath.startsWith('approval-source/')) return ok({ has_approval: false })
    if (/^audits\/[^/]+\/lineage$/.test(apiPath)) return ok([])

    if (apiPath === 'ai-tasks') {
      return list([
        {
          id: 'task-share-compact',
          type: 'audit',
          title: '合成抽屉共享证据紧致任务',
          audit_id: 'share-s1',
          status: 'running',
          stage: 'synthesizing',
          stage_label: 'AI 跨材料综合',
          percent: 63,
          done_points: 3,
          total_points: 8,
          total_groups: 2,
          review_unit: 'group',
          checked_pairs: 16,
          total_pairs: 16,
          synthesized_points: 3,
          synthesis_state: 'running',
          coverage_state: 'complete',
          rule_review_state: 'running',
          total_segments: 15,
          reviewed_segments: 15,
          total_files: 2,
          reviewed_files: 2,
          shared_evidence: {
            contract_units: 6,
            reused_contract_units: 5,
            delivery_units: 9,
            fact_count: 14,
            direct_points: 8,
          },
          created_at: now,
          updated_at: now,
        },
        {
          id: 'task-share-queued',
          type: 'audit',
          title: '合成抽屉排队静态前态任务',
          audit_id: 'share-legacy-running',
          status: 'queued',
          stage: 'queued',
          stage_label: '排队中',
          shared_evidence: {
            contract_units: 6,
            reused_contract_units: 4,
            delivery_units: 9,
          },
          created_at: now,
          updated_at: now,
        },
        {
          id: 'task-share-fast',
          type: 'audit',
          title: '合成抽屉历史初筛任务',
          audit_id: 'share-legacy-running',
          status: 'running',
          stage: 'verifying',
          fast_full_text: true,
          coverage_state: 'running',
          rule_review_state: 'screening',
          total_files: 2,
          reviewed_files: 1,
          total_segments: 15,
          reviewed_segments: 8,
          shared_evidence: {
            contract_units: 6,
            reused_contract_units: 4,
            delivery_units: 9,
          },
          created_at: now,
          updated_at: now,
        },
        {
          id: 'task-share-legacy',
          type: 'audit',
          title: '合成抽屉旧版口径任务',
          audit_id: 'share-legacy-running',
          status: 'running',
          stage: 'verifying',
          coverage_state: 'legacy',
          rule_review_state: 'legacy',
          shared_evidence: {
            contract_units: 6,
            reused_contract_units: 4,
            delivery_units: 9,
          },
          created_at: now,
          updated_at: now,
        },
        {
          id: 'task-share-missing',
          type: 'audit',
          title: '合成抽屉历史无字段任务',
          audit_id: 'share-legacy-running',
          status: 'running',
          stage: 'verifying',
          percent: 48,
          done_points: 2,
          total_points: 8,
          coverage_state: 'running',
          rule_review_state: 'running',
          total_files: 2,
          reviewed_files: 1,
          total_segments: 15,
          reviewed_segments: 10,
          created_at: now,
          updated_at: now,
        },
        {
          id: 'task-share-nonbatch',
          type: 'contract_rules',
          title: '合成抽屉非批量合同提炼任务',
          status: 'running',
          stage: 'comparing',
          done: 2,
          total: 5,
          percent: 40,
          shared_evidence: {
            contract_units: 6,
            reused_contract_units: 4,
            delivery_units: 9,
          },
          created_at: now,
          updated_at: now,
        },
      ])
    }

    if (apiPath === 'audits/share-s1') {
      const settled = s1Stage === 0 ? 0 : s1Stage === 1 ? 1 : 3
      return ok(buildRunningAudit('share-s1', '合成共享证据流式更新报告', settled, { results_version: s1Stage + 1 }))
    }
    if (apiPath === 'audits/share-s1/progress') {
      s1ProgressCalls++
      return ok(s1Progress())
    }

    for (const [id, spec] of Object.entries(malformedCases)) {
      if (apiPath === `audits/${id}`) {
        return ok(buildRunningAudit(id, spec.title, 1))
      }
      if (apiPath === `audits/${id}/progress`) {
        pollCounts.set(id, (pollCounts.get(id) || 0) + 1)
        return ok(spec.progress)
      }
    }

    return list([])
  })

  await page.setViewportSize({ width: 1440, height: 900 })

  // =========================================================================
  // S1: Streaming polling updates (absent -> contract/delivery -> facts + direct_points)
  // =========================================================================
  await page.goto(base + '/audits/share-s1')
  const s1Task = page.locator('[data-task-progress]').first()
  await s1Task.waitFor()
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-task-progress] .progress-heading')
    return Boolean(el && el.textContent && el.textContent.includes('18%'))
  })

  check(
    (await page.locator('[data-shared-evidence]').count()) === 0,
    'S1-poll0: hides [data-shared-evidence] initially when shared_evidence field is absent',
  )
  await checkDesktopFit('S1-poll0-initial')

  // Stage 1: contract reuse + delivery units appear
  s1Stage = 1
  const s1Shared = s1Task.locator('[data-shared-evidence]')
  await s1Shared.waitFor({ timeout: 5000 })

  const s1Text1 = await s1Shared.innerText()
  const s1Heading1 = await s1Task.locator('.progress-heading').innerText()
  check(
    (await page.locator('[data-shared-evidence]').count()) === 1 &&
      (await page.locator('[data-coverage-shared-evidence]').count()) === 0,
    'S1-poll1: single [data-shared-evidence] slot on screen with zero duplicate rendering',
  )
  check(
    s1Text1.includes('合同原文 6 片（复用已有索引 4 片）') &&
      s1Text1.includes('交付原文 9 片') &&
      !s1Text1.includes('事实线索') &&
      !s1Text1.includes('计划通读全文') &&
      s1Text1.includes('共享证据不代表审核完成或通过') &&
      s1Text1.includes('各规则独立判断'),
    `S1-poll1: renders contract reuse + delivery units with explicit non-pass/per-rule notice (actual: ${s1Text1})`,
  )
  check(
    s1Heading1.includes('42%') && !s1Heading1.includes('67%'),
    `S1-poll1: keeps backend percent=42% untouched by shared_evidence ratio (actual: ${s1Heading1})`,
  )
  await checkDesktopFit('S1-poll1-contract-delivery')

  // Stage 2: fact_count + direct_points (= total_points=8) grow; backend percent=100 while still running
  s1Stage = 2
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-task-progress] [data-shared-evidence]')
    return Boolean(el && el.textContent && el.textContent.includes('事实线索 14 处'))
  }, { timeout: 5000 })

  const s1Text2 = await s1Shared.innerText()
  const s1Heading2 = await s1Task.locator('.progress-heading').innerText()
  const s1Counts2 = await s1Task.locator('[data-strict-counts]').innerText()
  const s1Overview2 = await page.locator('[data-overview-summary-bar]').innerText()

  check(
    (await page.locator('[data-shared-evidence]').count()) === 1,
    'S1-poll2: remains strictly single [data-shared-evidence] element after streaming update',
  )
  check(
    s1Text2.includes('合同原文 6 片（复用已有索引 6 片）') &&
      s1Text2.includes('交付原文 9 片') &&
      s1Text2.includes('事实线索 14 处') &&
      s1Text2.includes('计划通读全文 8 项（非完成数）') &&
      s1Text2.includes('共享证据不代表审核完成或通过') &&
      s1Text2.includes('各规则独立判断'),
    `S1-poll2: streams all 5 shared_evidence metrics with direct_points clearly marked non-completed (actual: ${s1Text2})`,
  )
  check(
    s1Heading2.includes('99%') && !s1Heading2.includes('100%'),
    `S1-poll2: caps percent at 99% when unfinished even with backend percent=100 and direct_points==total_points (actual: ${s1Heading2})`,
  )
  check(
    s1Counts2.includes('3 / 8') &&
      !s1Counts2.includes('8 / 8') &&
      !s1Overview2.includes('未发现待处理问题') &&
      (await page.locator('[data-no-issues-state]').count()) === 0,
    `S1-poll2: never mistakes direct_points=8 for completed rules or all-clear (counts: ${s1Counts2})`,
  )
  await checkDesktopFit('S1-poll2-full-streaming')

  // =========================================================================
  // S2: AI Task Drawer compact mode & guards & zero horizontal overflow
  // =========================================================================
  await page.locator('[data-ai-tasks]').click()
  const drawerCompact = page.locator('[data-task-id="task-share-compact"] [data-task-progress].compact')
  await drawerCompact.waitFor()
  const drawerShared = drawerCompact.locator('[data-shared-evidence]')
  await drawerShared.waitFor()

  const drawerSharedText = await drawerShared.innerText()
  const drawerSharedTitle = (await drawerShared.getAttribute('title')) || ''
  const drawerCompactHeading = await drawerCompact.locator('.progress-heading').innerText()

  check(
    (await drawerCompact.locator('[data-shared-evidence]').count()) === 1 &&
      drawerCompactHeading.includes('63%') &&
      drawerSharedText.includes('共享证据') &&
      drawerSharedText.includes('合同索引复用 5/6 片') &&
      drawerSharedText.includes('交付原文 9 片') &&
      drawerSharedText.includes('事实线索 14 处') &&
      drawerSharedText.includes('计划通读全文 8 项（非完成数）') &&
      drawerSharedText.includes('共享证据，逐条判断') &&
      drawerSharedTitle.includes('共享证据不代表审核完成或通过'),
    `S2-compact: AITaskDrawer renders concise single shared_evidence line + full tooltip (actual: ${drawerSharedText})`,
  )

  for (const hiddenTaskId of [
    'task-share-queued',
    'task-share-fast',
    'task-share-legacy',
    'task-share-missing',
    'task-share-nonbatch',
  ]) {
    check(
      (await page.locator(`[data-task-id="${hiddenTaskId}"] [data-shared-evidence]`).count()) === 0,
      `S2-compact-guard: ${hiddenTaskId} hides [data-shared-evidence]`,
    )
  }

  const drawerOverflowMetrics = await page.evaluate(() => {
    const body = document.querySelector('.el-drawer__body')
    const shared = document.querySelector('[data-task-id="task-share-compact"] [data-shared-evidence]')
    return {
      drawerDelta: body ? body.scrollWidth - body.clientWidth : 0,
      sharedDelta: shared ? shared.scrollWidth - shared.clientWidth : 0,
    }
  })
  check(
    drawerOverflowMetrics.drawerDelta <= 1 && drawerOverflowMetrics.sharedDelta <= 1,
    `S2-compact-fit: AITaskDrawer and compact shared_evidence line have zero horizontal overflow (drawerDelta=${drawerOverflowMetrics.drawerDelta}, sharedDelta=${drawerOverflowMetrics.sharedDelta})`,
  )
  await checkDesktopFit('S2-compact-drawer')
  await page.keyboard.press('Escape')

  // =========================================================================
  // S3: Malformed / invalid shared_evidence payloads & legacy missing-field task
  // =========================================================================
  const hiddenMalformedIds = [
    'share-bad-null',
    'share-bad-array',
    'share-bad-zeros',
    'share-bad-types',
    'share-bad-zero-contract-reused',
    'share-legacy-running',
  ]

  for (const id of hiddenMalformedIds) {
    await page.goto(base + `/audits/${id}`)
    const taskEl = page.locator('[data-task-progress]').first()
    await taskEl.waitFor()
    const expectedPct = `${malformedCases[id].progress.percent}%`
    await page.waitForFunction(
      (pct) => {
        const el = document.querySelector('[data-task-progress] .progress-heading')
        return Boolean(el && el.textContent && el.textContent.includes(pct))
      },
      expectedPct,
      { timeout: 5000 },
    )
    const taskText = await taskEl.innerText()
    check(
      (await page.locator('[data-shared-evidence]').count()) === 0 &&
        !taskText.includes('NaN') &&
        !taskText.includes('undefined') &&
        !taskText.includes('-3') &&
        !taskText.includes('1.5') &&
        !taskText.includes('5/0') &&
        !taskText.includes('复用 5'),
      `S3-${id}: safely hides [data-shared-evidence] and leaks no NaN/negative/float/invalid ratio`,
    )
    await checkDesktopFit(`S3-${id}`)
  }

  // Partial valid + out-of-range reused_contract_units > contract_units + negative + float
  await page.goto(base + '/audits/share-bad-overflow')
  const overflowTask = page.locator('[data-task-progress]').first()
  const overflowShared = overflowTask.locator('[data-shared-evidence]')
  await overflowShared.waitFor({ timeout: 5000 })
  const overflowText = await overflowShared.innerText()
  const overflowHeading = await overflowTask.locator('.progress-heading').innerText()
  check(
    (await page.locator('[data-shared-evidence]').count()) === 1 &&
      overflowHeading.includes('51%') &&
      overflowText.includes('合同原文 4 片') &&
      overflowText.includes('交付原文 5 片') &&
      !overflowText.includes('复用已有索引 9') &&
      !overflowText.includes('9/4') &&
      !overflowText.includes('-2') &&
      !overflowText.includes('2.5') &&
      !overflowText.includes('NaN') &&
      !overflowText.includes('事实线索') &&
      !overflowText.includes('计划通读全文'),
    `S3-share-bad-overflow: keeps valid contract/delivery counts while filtering reused>contract, negative, and float (actual: ${overflowText})`,
  )
  await checkDesktopFit('S3-share-bad-overflow')

  // Global invariants
  check(s1ProgressCalls >= 3, `S1 polled /progress across streaming stages (${s1ProgressCalls})`)
  check(unexpectedWrites.length === 0, `zero unexpected write requests (${unexpectedWrites.join(', ')})`)
  check(pageErrors.length === 0, `zero uncaught page errors (${pageErrors.join(' | ')})`)
  check(consoleErrors.length === 0, `zero console errors (${consoleErrors.join(' | ')})`)

  return checks
}

if (process.argv[1] && pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url) {
  await runPC('SHARE-1223-FE running progress shared_evidence', testShare1223Progress)
}
