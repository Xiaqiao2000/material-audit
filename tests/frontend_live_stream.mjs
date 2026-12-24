// Synthetic PC browser regression tests for STREAM-RESUME-1222 Step 1 (incremental live visibility).
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage (standalone CLI - builds frontend into a temporary directory, serves on
// an ephemeral 127.0.0.1 port, launches isolated headless Chromium, and cleans up):
//   node tests/frontend_live_stream.mjs
//
// Or invoke programmatically with an existing Playwright page and local URL:
//   import testLiveStream from './tests/frontend_live_stream.mjs'
//   const checks = await testLiveStream(page, baseUrl)

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testLiveStream(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const forbiddenRuleLibCalls = []
  const now = '2026-12-22T02:35:00Z'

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
    id: 'qa-live-user',
    role: 'user',
    username: 'qa_live',
    display_name: '合成增量验收员',
    status: 'active',
  }

  const model = {
    id: 'live-model-1',
    name: '合成增量模型',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-live-v1',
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
    char_count: 1500,
    pages: 3,
    purpose: 'delivery',
  })

  const fileA = makeFile('live-file-a', '合成交付件甲.docx')
  const fileB = makeFile('live-file-b', '合成交付件乙.pdf')

  const ruleVersions = [
    { version_id: 'v-glb', id: 'v-glb', tag_id: 'global', tag_name: '通用', name: '合成通用 v1', status: 'published', is_global: true },
    { version_id: 'v-spc', id: 'v-spc', tag_id: 'spec', tag_name: '合成专项', name: '合成专项 v2', status: 'published', selection_mode: 'explicit' },
  ]

  const points = [
    { id: 'lp-1', version_id: 'v-glb', code: 'G-01', title: '合成目录完整', category: '通用', rule_type: 'mandatory', severity: 'critical', standard: '目录须与正文章节一致', contract_basis: '', requires_contract_basis: false, suggestion: '补齐目录条目' },
    { id: 'lp-2', version_id: 'v-glb', code: 'G-02', title: '合成日期一致', category: '通用', rule_type: 'mandatory', severity: 'major', standard: '落款日期须保持一致', contract_basis: '', requires_contract_basis: false, suggestion: '统一落款日期' },
    { id: 'lp-3', version_id: 'v-spc', code: 'S-01', title: '合成台账核对', category: '专项', rule_type: 'mandatory', severity: 'major', standard: '台账条目不得缺漏', contract_basis: '', requires_contract_basis: false, suggestion: '补录缺失台账条目' },
    { id: 'lp-4', version_id: 'v-spc', code: 'S-02', title: '合成附件索引', category: '专项', rule_type: 'mandatory', severity: 'normal', standard: '附件索引页码须准确', contract_basis: '', requires_contract_basis: false, suggestion: '修正附件索引页码' },
    { id: 'lp-5', version_id: 'v-spc', code: 'S-03', title: '合成签认核验', category: '专项', rule_type: 'mandatory', severity: 'normal', standard: '关键签认栏须签字', contract_basis: '', requires_contract_basis: false, suggestion: '补齐签认信息' },
    { id: 'lp-6', version_id: 'v-spc', code: 'S-04', title: '合成留痕归档', category: '专项', rule_type: 'mandatory', severity: 'normal', standard: '归档留痕须完整可查', contract_basis: '', requires_contract_basis: false, suggestion: '补传留痕记录' },
  ]

  function makeCitation(file, quote, locator) {
    return {
      snapshot_file_id: file.id,
      display_filename: file.name,
      archive_path: file.name,
      parse_version_id: 'pv-' + file.id,
      segment_id: 'seg-1',
      start: 0,
      end: quote.length,
      locator_type: 'paragraph',
      locator_label: locator,
      quote,
      parse_source: 'text',
    }
  }

  const resultById = {
    'lp-1': { ...points[0], point_id: 'lp-1', verdict: 'fail', method: 'ai', reason: '合成目录缺少第 3 节条目', suggestion: '补齐目录第 3 节', citations: [makeCitation(fileA, '目录仅列至第 2 节', '第 1 页第 2 段')] },
    'lp-2': { ...points[1], point_id: 'lp-2', verdict: 'pass', method: 'ai', reason: '合成落款日期一致', suggestion: '', citations: [] },
    'lp-3': { ...points[2], point_id: 'lp-3', verdict: 'missing', method: 'ai', reason: '合成台账缺少指标对照行', suggestion: '补充指标对照行', citations: [makeCitation(fileB, '台账未列指标行', '第 2 页第 1 段')] },
    'lp-4': { ...points[3], point_id: 'lp-4', verdict: 'pass', method: 'ai', reason: '合成附件索引核对无误', suggestion: '', citations: [] },
    'lp-5': { ...points[4], point_id: 'lp-5', verdict: 'pass', method: 'ai', reason: '合成签认栏完整', suggestion: '', citations: [] },
    'lp-6': { ...points[5], point_id: 'lp-6', verdict: 'doubt', method: 'ai', reason: '合成留痕截图字迹模糊需人工核对', suggestion: '核对原件留痕页', citations: [makeCitation(fileB, '留痕截图模糊', '第 3 页第 4 段')] },
  }

  function buildAuditPayload(id, opts) {
    const resList = opts.results || []
    const countVerdict = (v) => resList.filter((r) => r.verdict === v).length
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
      finished_at: opts.status === 'completed' ? now : null,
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
      coverage: {
        state: opts.status === 'completed' ? 'complete' : 'running',
        total_segments: 12,
        reviewed_segments: 12,
        total_files: 2,
        reviewed_files: 2,
        files: [
          { id: fileA.id, name: fileA.name, contract: false, status: 'complete', total_segments: 6, reviewed_segments: 6 },
          { id: fileB.id, name: fileB.name, contract: false, status: 'complete', total_segments: 6, reviewed_segments: 6 },
        ],
        rule_review: {
          state: opts.status === 'completed' ? 'complete' : 'running',
          review_unit: 'group',
          total_groups: 2,
          total_units: 12,
          total_points: 6,
          completed_points: resList.length,
          local_points: 0,
          checked_pairs: opts.status === 'completed' ? 12 : Math.min(12, resList.length * 2),
          total_pairs: 12,
          synthesized_points: resList.length,
          synthesis_state: opts.status === 'completed' ? 'complete' : 'running',
        },
      },
    }
  }

  // Scenario L1 state machine (controlled step-by-step from test via gates!)
  let l1Stage = 0
  let l1DetailCalls = 0
  let l1FailNextV1Detail = true
  let l1HoldV2Resolve = null
  let l1V2Started = false
  let l1V2Released = false
  let l1ProgressCalls = 0

  // Scenario L3 legacy live counters
  let l3DetailCalls = 0
  let l3ProgressCalls = 0

  function l1DetailForStage(stage) {
    if (stage === 0) {
      return buildAuditPayload('live-l1', {
        title: '合成增量边审边看报告',
        status: 'running',
        results_version: 0,
        remaining_points: 6,
        pending_tables: 1,
        results: [],
        point_states: [
          { point_id: 'lp-1', state: 'checking' },
          { point_id: 'lp-2', state: 'queued' },
          { point_id: 'lp-3', state: 'queued' },
          { point_id: 'lp-4', state: 'queued' },
          { point_id: 'lp-5', state: 'queued' },
          { point_id: 'lp-6', state: 'queued' },
        ],
      })
    }
    if (stage === 1) {
      return buildAuditPayload('live-l1', {
        title: '合成增量边审边看报告',
        status: 'running',
        results_version: 1,
        remaining_points: 4,
        pending_tables: 1,
        results: [resultById['lp-1'], resultById['lp-2']],
        point_states: [
          { point_id: 'lp-1', state: 'completed' },
          { point_id: 'lp-2', state: 'completed' },
          { point_id: 'lp-3', state: 'checking' },
          { point_id: 'lp-4', state: 'queued' },
          { point_id: 'lp-5', state: 'queued' },
          { point_id: 'lp-6', state: 'failed' },
        ],
      })
    }
    if (stage === 2) {
      return buildAuditPayload('live-l1', {
        title: '合成增量边审边看报告',
        status: 'running',
        results_version: 2,
        remaining_points: 3,
        pending_tables: 1,
        results: [resultById['lp-1'], resultById['lp-2'], resultById['lp-4']],
        point_states: [
          { point_id: 'lp-1', state: 'completed' },
          { point_id: 'lp-2', state: 'completed' },
          { point_id: 'lp-3', state: 'synthesizing' },
          { point_id: 'lp-4', state: 'completed' },
          { point_id: 'lp-5', state: 'checking' },
          { point_id: 'lp-6', state: 'failed' },
        ],
      })
    }
    if (stage === 3) {
      return buildAuditPayload('live-l1', {
        title: '合成增量边审边看报告',
        status: 'running',
        results_version: 3,
        remaining_points: 2,
        pending_tables: 0,
        results: [resultById['lp-1'], resultById['lp-2'], resultById['lp-3'], resultById['lp-4']],
        point_states: [
          { point_id: 'lp-1', state: 'completed' },
          { point_id: 'lp-2', state: 'completed' },
          { point_id: 'lp-3', state: 'completed' },
          { point_id: 'lp-4', state: 'completed' },
          { point_id: 'lp-5', state: 'synthesizing' },
          { point_id: 'lp-6', state: 'checking' },
        ],
      })
    }
    return buildAuditPayload('live-l1', {
      title: '合成增量边审边看报告',
      status: 'completed',
      results_version: 4,
      remaining_points: 0,
      pending_tables: 0,
      results: points.map((p) => resultById[p.id]),
      point_states: points.map((p) => ({ point_id: p.id, state: 'completed' })),
    })
  }

  function l1ProgressForStage(stage) {
    if (stage === 0) {
      return {
        status: 'running',
        stage: 'point_review',
        stage_label: '逐条原文核验',
        percent: 15,
        done_points: 0,
        total_points: 6,
        updated_at: now,
        poll_after_ms: 120,
        results_version: 0,
        remaining_points: 6,
        pending_tables: 1,
        point_states: [
          { point_id: 'lp-1', state: 'synthesizing' },
          { point_id: 'lp-2', state: 'checking' },
          { point_id: 'lp-3', state: 'queued' },
          { point_id: 'lp-4', state: 'queued' },
          { point_id: 'lp-5', state: 'queued' },
          { point_id: 'lp-6', state: 'queued' },
        ],
      }
    }
    if (stage === 1) {
      return {
        status: 'running',
        stage: 'point_review',
        stage_label: '逐条原文核验',
        percent: 40,
        done_points: 2,
        total_points: 6,
        updated_at: now,
        poll_after_ms: 120,
        results_version: 1,
        remaining_points: 4,
        pending_tables: 1,
        point_states: [
          { point_id: 'lp-1', state: 'completed' },
          { point_id: 'lp-2', state: 'completed' },
          { point_id: 'lp-3', state: 'checking' },
          { point_id: 'lp-4', state: 'queued' },
          { point_id: 'lp-5', state: 'queued' },
          { point_id: 'lp-6', state: 'failed' },
        ],
      }
    }
    if (stage === 2) {
      return {
        status: 'running',
        stage: 'point_review',
        stage_label: '逐条原文核验',
        percent: 55,
        done_points: 3,
        total_points: 6,
        updated_at: now,
        poll_after_ms: 120,
        results_version: 2,
        remaining_points: 3,
        pending_tables: 1,
        point_states: [
          { point_id: 'lp-1', state: 'completed' },
          { point_id: 'lp-2', state: 'completed' },
          { point_id: 'lp-3', state: 'synthesizing' },
          { point_id: 'lp-4', state: 'completed' },
          { point_id: 'lp-5', state: 'checking' },
          { point_id: 'lp-6', state: 'failed' },
        ],
      }
    }
    if (stage === 3) {
      return {
        status: 'running',
        stage: 'point_review',
        stage_label: '逐条原文核验',
        percent: 75,
        done_points: 4,
        total_points: 6,
        updated_at: now,
        poll_after_ms: 120,
        results_version: 3,
        remaining_points: 2,
        pending_tables: 0,
        point_states: [
          { point_id: 'lp-1', state: 'completed' },
          { point_id: 'lp-2', state: 'completed' },
          { point_id: 'lp-3', state: 'completed' },
          { point_id: 'lp-4', state: 'completed' },
          { point_id: 'lp-5', state: 'synthesizing' },
          { point_id: 'lp-6', state: 'checking' },
        ],
      }
    }
    return {
      status: 'completed',
      stage: 'completed',
      stage_label: '已完成',
      percent: 100,
      done_points: 6,
      total_points: 6,
      updated_at: now,
      poll_after_ms: 120,
      results_version: 4,
      remaining_points: 0,
      pending_tables: 0,
      point_states: points.map((p) => ({ point_id: p.id, state: 'completed' })),
    }
  }

  const l2AllPassSoFar = buildAuditPayload('live-l2', {
    title: '合成进行中暂全通过报告',
    status: 'running',
    results_version: 1,
    remaining_points: 4,
    pending_tables: 0,
    results: [resultById['lp-2'], resultById['lp-4']],
    point_states: [
      { point_id: 'lp-1', state: 'checking' },
      { point_id: 'lp-2', state: 'completed' },
      { point_id: 'lp-3', state: 'queued' },
      { point_id: 'lp-4', state: 'completed' },
      { point_id: 'lp-5', state: 'queued' },
      { point_id: 'lp-6', state: 'queued' },
    ],
  })

  const l3LegacyLive = buildAuditPayload('live-l3', {
    title: '合成旧版无增量字段进行中报告',
    status: 'running',
    results: [],
    results_version: undefined,
    point_states: undefined,
    remaining_points: undefined,
    pending_tables: undefined,
  })

  // L4: combined rerun view + synthesis_incomplete doubt coexistence (point_states covers ONLY rerun points!)
  const l4CombinedLive = {
    ...buildAuditPayload('live-l4', {
      title: '合成合并视图局部重跑进行中报告',
      status: 'running',
      results_version: 1,
      remaining_points: 1,
      pending_tables: 0,
      results: [
        resultById['lp-1'],
        resultById['lp-2'],
        { ...resultById['lp-3'], verdict: 'doubt', synthesis_incomplete: true, reason: '分段综合未完成暂标存疑' },
        resultById['lp-4'],
        resultById['lp-5'],
        resultById['lp-6'],
      ],
      point_states: [
        { point_id: 'lp-1', state: 'completed' },
        { point_id: 'lp-3', state: 'checking' },
      ],
    }),
    mode: 'retry',
    can_combine: true,
    combined: true,
    rerun_point_ids: ['lp-1', 'lp-3'],
  }

  // L5: later findings for the same file sort ahead of the selected doubt, twice.
  let l5Stage = 1
  let l5ReadingPass = false
  function l5Detail() {
    const terminal = l5Stage === 3
    const results = [l5ReadingPass
      ? { ...resultById['lp-6'], verdict: 'pass', reason: '合成留痕核对完成' }
      : resultById['lp-6']]
    if (l5Stage >= 2) results.push(resultById['lp-3'])
    if (terminal) {
      results.push(
        { ...resultById['lp-1'], citations: [makeCitation(fileB, '目录仅列至第 2 节', '第 1 页第 2 段')] },
        resultById['lp-2'], resultById['lp-4'], resultById['lp-5'],
      )
    }
    return buildAuditPayload('live-l5', {
      title: '合成目录事项定位报告',
      status: terminal ? 'completed' : 'running',
      results_version: l5Stage,
      remaining_points: points.length - results.length,
      pending_tables: 0,
      results,
      point_states: points.map(({ id }) => ({
        point_id: id,
        state: results.some((r) => r.point_id === id) ? 'completed' : 'checking',
      })),
    })
  }

  page.on('pageerror', (e) => pageErrors.push(e.message || String(e)))
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      const txt = msg.text()
      // Ignore the intentional HTTP 500 error injected for retry verification in L1.
      if (!txt.includes('500')) consoleErrors.push(txt)
    }
  })

  await page.addInitScript(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-live-session'))

  await page.route(base + '/api/**', async (route) => {
    const req = route.request()
    const url = new URL(req.url())
    const apiPath = url.pathname.split('/api/')[1] || ''
    const ok = (data) => route.fulfill({ json: { code: 0, data } })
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
    if (apiPath === 'approval-projects') return list([{ id: 'proj-1', name: '合成项目', formal: true }])
    if (apiPath === 'operations') return list([])
    if (apiPath.startsWith('approval-source/')) return ok({ has_approval: false })
    if (/^audits\/[^/]+\/lineage$/.test(apiPath)) return ok([])

    // L1: controlled live stream + transient failure + out-of-order stale drop + terminal sync
    if (apiPath === 'audits/live-l1') {
      l1DetailCalls++
      const capturedStage = l1Stage
      if (capturedStage === 1 && l1FailNextV1Detail) {
        l1FailNextV1Detail = false
        return route.fulfill({ status: 500, json: { code: 'temp_error', message: '合成瞬时刷新失败' } })
      }
      if (capturedStage === 2 && !l1V2Started) {
        l1V2Started = true
        await new Promise((resolve) => {
          l1HoldV2Resolve = resolve
        })
        l1V2Released = true
        return ok(l1DetailForStage(2))
      }
      return ok(l1DetailForStage(capturedStage))
    }
    if (apiPath === 'audits/live-l1/progress') {
      l1ProgressCalls++
      return ok(l1ProgressForStage(l1Stage))
    }

    // L2: all-pass-so-far running audit
    if (apiPath === 'audits/live-l2') return ok(l2AllPassSoFar)
    if (apiPath === 'audits/live-l2/progress') {
      return ok({
        status: 'running',
        stage: 'point_review',
        stage_label: '逐条原文核验',
        percent: 35,
        done_points: 2,
        total_points: 6,
        updated_at: now,
        poll_after_ms: 500,
        results_version: 1,
        remaining_points: 4,
        pending_tables: 0,
        point_states: l2AllPassSoFar.point_states,
      })
    }

    // L3: legacy running audit without incremental fields
    if (apiPath === 'audits/live-l3') {
      l3DetailCalls++
      return ok(l3LegacyLive)
    }
    if (apiPath === 'audits/live-l3/progress') {
      l3ProgressCalls++
      return ok({
        status: 'running',
        stage: 'point_review',
        stage_label: '逐条原文核验',
        percent: 30,
        done_points: 0,
        total_points: 6,
        updated_at: now,
        poll_after_ms: 120,
      })
    }

    // L4: combined rerun with synthesis_incomplete doubt + inherited snapshot rules
    if (apiPath === 'audits/live-l4') return ok(l4CombinedLive)
    if (apiPath === 'audits/live-l4/progress') {
      return ok({
        status: 'running',
        stage: 'point_review',
        stage_label: '逐条原文核验',
        percent: 50,
        done_points: 1,
        total_points: 2,
        updated_at: now,
        poll_after_ms: 500,
        results_version: 1,
        remaining_points: 1,
        pending_tables: 0,
        point_states: l4CombinedLive.point_states,
      })
    }

    if (apiPath === 'audits/live-l5') return ok(l5Detail())
    if (apiPath === 'audits/live-l5/progress') {
      const d = l5Detail()
      return ok({
        status: d.status,
        stage: d.status === 'completed' ? 'completed' : 'point_review',
        stage_label: d.status === 'completed' ? '已完成' : '逐条原文核验',
        percent: Math.round(100 * d.results.length / points.length),
        done_points: d.results.length,
        total_points: points.length,
        updated_at: now,
        poll_after_ms: 120,
        results_version: d.results_version,
        remaining_points: d.remaining_points,
        pending_tables: d.pending_tables,
        point_states: d.point_states,
      })
    }

    return list([])
  })

  await page.setViewportSize({ width: 1440, height: 900 })

  // =========================================================================
  // L1: Live 5-state badges, transient 500 retry, out-of-order v2/v3 drop, UI state preserved, terminal sync
  // =========================================================================
  await page.goto(base + '/audits/live-l1')
  const rulesPanel = page.locator('[data-applied-rules-panel]')
  await rulesPanel.waitFor()

  // Wait for stage 0 progress poll (results_version stays 0, point_states flips lp-1 checking -> synthesizing)
  await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"][data-rule-run-state="synthesizing"]').waitFor()
  check(
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"] [data-rule-verdict-badge]').innerText()).includes('综合中') &&
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-2"] [data-rule-verdict-badge]').innerText()).includes('核验中') &&
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-3"] [data-rule-verdict-badge]').innerText()).includes('排队中'),
    'L1: live point_states from /progress immediately renders 综合中/核验中/排队中 badges',
  )
  check(
    l1DetailCalls === 1,
    `L1: no redundant detail fetch when results_version stays 0 (detailCalls=${l1DetailCalls})`,
  )
  check(
    await page.locator('[data-no-issues-state]').count() === 0 &&
    await page.locator('[data-live-stage-banner]').count() === 0,
    'L1: zero-result running state never shows no-issues or premature stage banner',
  )
  for (const key of ['cross', 'noncontract']) {
    const label = await page.locator(`[data-view-tab="${key}"]`).innerText()
    check(label.includes('核验中') && !label.includes('(0)'), `L1: ${key} is still pending, not zero`)
  }

  // Open standard disclosure on lp-1 BEFORE incremental updates arrive to prove zero remount / flicker
  await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"] [data-toggle-standard]').click()
  await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"] [data-rule-standard-detail]').waitFor()

  // Advance to stage 1 (results_version: 1): first silent detail fetch returns HTTP 500, next poll must retry & succeed!
  l1Stage = 1
  await page.locator('[data-live-stage-banner]').waitFor({ timeout: 5000 })
  const stage1Banner = await page.locator('[data-live-stage-banner]').innerText()
  check(
    stage1Banner.includes('已核定 2 / 6 条') &&
    stage1Banner.includes('剩余 4 条') &&
    stage1Banner.includes('待核表格 1 张') &&
    stage1Banner.includes('未核定项不计入通过'),
    'L1: failed v1 refresh did not advance displayed version; retry succeeded and rendered live stage banner',
  )
  check(
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"] [data-rule-verdict-badge]').innerText()).includes('不符') &&
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-2"] [data-rule-verdict-badge]').innerText()).includes('通过') &&
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-6"] [data-rule-verdict-badge]').innerText()).includes('待续跑'),
    'L1: settled rules flip to 不符/通过 while failed rule shows 待续跑 badge',
  )
  check(
    await page.locator('[data-issue-card][data-point-code="G-01"]').isVisible(),
    'L1: live fail issue card G-01 immediately appears in 问题与改法 while audit is running',
  )
  check(
    await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"] [data-rule-standard-detail]').isVisible(),
    'L1: previously expanded rule standard detail stays open across silent live refresh',
  )
  await checkDesktopFit('L1-running-v1')

  // Out-of-order race test: trigger v2 (held in-flight), then advance to v3 (resolves fast), then release stale v2!
  l1Stage = 2
  const v2WaitDeadline = Date.now() + 3000
  while (!l1V2Started && Date.now() < v2WaitDeadline) {
    await page.waitForTimeout(30)
  }
  check(l1V2Started, 'L1: in-flight v2 detail fetch started and held for out-of-order race test')

  // Advance to v3 while v2 is still pending -> v3 resolves immediately
  l1Stage = 3
  await page.locator('[data-issue-card][data-point-code="S-01"]').waitFor({ timeout: 5000 })
  check(
    (await page.locator('[data-live-stage-banner]').innerText()).includes('已核定 4 / 6 条'),
    'L1: v3 resolved ahead of held v2 and rendered 4 / 6 settled rules including S-01',
  )

  // Now release the stale v2 response and give Vue time to process -> v2 MUST be dropped!
  if (l1HoldV2Resolve) l1HoldV2Resolve()
  await page.waitForTimeout(250)
  check(
    l1V2Released &&
    (await page.locator('[data-live-stage-banner]').innerText()).includes('已核定 4 / 6 条') &&
    await page.locator('[data-issue-card][data-point-code="S-01"]').isVisible(),
    'L1: stale delayed v2 response was dropped and did NOT regress v3 view',
  )

  // Transition to terminal completed state -> forced terminal reconciliation without losing expanded standard!
  l1Stage = 4
  await page.locator('[data-audit-coverage]').waitFor({ timeout: 5000 })
  check(
    await page.locator('[data-live-stage-banner]').count() === 0 &&
    await page.locator('[data-issue-card][data-point-code="S-04"]').isVisible() &&
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-6"] [data-rule-verdict-badge]').innerText()).includes('证据不足'),
    'L1: terminal transition forced full reconciliation, removed live banner, and updated final verdicts',
  )
  check(
    await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"] [data-rule-standard-detail]').isVisible(),
    'L1: expanded rule standard survived running -> completed terminal transition without flash',
  )
  for (const key of ['cross', 'noncontract']) {
    const label = await page.locator(`[data-view-tab="${key}"]`).innerText()
    check(!label.includes('核验中'), `L1: ${key} transitions with the completed report`)
  }
  await checkDesktopFit('L1-completed')

  // =========================================================================
  // L2: Live all-pass-so-far audit MUST NOT show "未发现待处理问题" or data-no-issues-state
  // =========================================================================
  await page.goto(base + '/audits/live-l2')
  await page.locator('[data-live-stage-banner]').waitFor()
  const l2Summary = await page.locator('[data-overview-summary-bar]').innerText()
  check(
    l2Summary.includes('审核进行中') &&
    l2Summary.includes('已核定 2 / 6 条') &&
    !l2Summary.includes('未发现待处理问题') &&
    await page.locator('[data-no-issues-state]').count() === 0,
    'L2: all-pass-so-far live audit never claims 未发现待处理问题 or sets data-no-issues-state',
  )
  check(
    (await page.locator('[data-report-overview]').innerText()).includes('已通过 2 项'),
    'L2: settled pass rules are still inspectable in collapsed section during live run',
  )
  await checkDesktopFit('L2-live-pass-so-far')

  // =========================================================================
  // L3: Legacy live audit without results_version / point_states keeps exact legacy behavior
  // =========================================================================
  await page.goto(base + '/audits/live-l3')
  await rulesPanel.waitFor()
  const l3PollDeadline = Date.now() + 3000
  while (l3ProgressCalls < 2 && Date.now() < l3PollDeadline) {
    await page.waitForTimeout(50)
  }
  check(
    l3ProgressCalls >= 2 && l3DetailCalls === 1,
    `L3: legacy live report without results_version makes zero extra detail fetches (polls=${l3ProgressCalls}, details=${l3DetailCalls})`,
  )
  check(
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"] [data-rule-verdict-badge]').innerText()).includes('尚未核定') &&
    (await page.locator('[data-overview-summary-bar]').innerText()).includes('审核中'),
    'L3: legacy live report gracefully displays 尚未核定 and 审核中',
  )
  await checkDesktopFit('L3-legacy-live')

  // =========================================================================
  // L4: Combined rerun view + doubt with synthesis_incomplete=true coexistence
  // =========================================================================
  await page.goto(base + '/audits/live-l4?view=combined')
  await page.locator('[data-live-stage-banner]').waitFor()
  const l4Banner = await page.locator('[data-live-stage-banner]').innerText()
  check(
    l4Banner.includes('本次重跑进行中（本次已核定 1 / 2 条 · 剩余 1 条）'),
    'L4: combined rerun banner counts only current rerun completed point_states (excludes synthesis_incomplete doubt and inherited rules)',
  )
  check(
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-3"] [data-rule-verdict-badge]').innerText()).includes('核验中') &&
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-1"] [data-rule-verdict-badge]').innerText()).includes('不符') &&
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-2"] [data-rule-rerun-tag="inherited"]').isVisible()) &&
    (await rulesPanel.locator('[data-applied-rule-row][data-point-id="lp-2"] [data-rule-verdict-badge]').innerText()).includes('通过'),
    'L4: live doubt with synthesis_incomplete shows 核验中 while inherited snapshot rules keep 沿用快照 and original verdict',
  )
  await checkDesktopFit('L4-combined-rerun-live')

  // =========================================================================
  // L5: keep directory selection and its expanded citation as severity order changes.
  // =========================================================================
  await page.goto(base + '/audits/live-l5')
  await page.locator('[data-view-tab="directory"]').click()
  await page.locator('[data-row-finding]').filter({ hasText: points[5].title }).click()
  const inspector = page.locator('[data-file-inspector]')
  const evidence = inspector.locator(`[data-evidence-file][data-snapshot-file-id="${fileB.id}"]`)
  await inspector.locator('[data-toggle-evidence]').click()
  await evidence.locator('summary').click()
  await page.waitForURL((url) => url.searchParams.get('point') === 'S-04')

  async function checkDirectoryFocus(label, expectedIndex) {
    const active = inspector.locator('[data-finding-idx]')
    const code = await active.getAttribute('data-point-code')
    const query = new URL(page.url()).searchParams
    check(
      code === 'S-04' && await active.getAttribute('data-finding-idx') === String(expectedIndex) &&
      query.get('view') === 'directory' && query.get('file') === fileB.id && query.get('point') === code,
      `L5: ${label} keeps S-04 active at index ${expectedIndex} and URL aligned (actual: ${code}, URL: ${query.get('point')})`,
    )
    check(
      await evidence.getByText('第 3 页第 4 段', { exact: true }).isVisible() &&
      await evidence.locator('[data-verbatim-quote]').isVisible() &&
      (await evidence.locator('[data-verbatim-quote]').innerText()) === '留痕截图模糊',
      `L5: ${label} keeps the original citation expanded at its exact location`,
    )
  }

  await checkDirectoryFocus('initial selection', 0)
  l5Stage = 2
  await inspector.locator('[data-finding-tab="0"][data-point-code="S-01"]').waitFor({ state: 'attached' })
  await checkDirectoryFocus('live insertion of S-01', 1)
  l5Stage = 3
  await inspector.locator('[data-finding-tab="0"][data-point-code="G-01"]').waitFor({ state: 'attached' })
  await checkDirectoryFocus('terminal insertion of G-01', 2)
  await checkDesktopFit('L5-directory-completed')

  // The first actionable result must not take over a pass the user is reading.
  l5Stage = 1
  l5ReadingPass = true
  await page.goto(base + '/audits/live-l5?view=directory&file=' + fileB.id + '&point=S-04')
  await inspector.locator('[data-file-collapsed-passed-summary]').click()
  await inspector.locator('[data-toggle-evidence]').click()
  await evidence.locator('summary').click()
  await checkDirectoryFocus('opened passed item', 0)
  l5Stage = 2
  await inspector.locator('[data-finding-tab="0"][data-point-code="S-01"]').waitFor({ state: 'attached' })
  await checkDirectoryFocus('new issue while reading a pass', 1)
  await inspector.locator('[data-finding-chooser-trigger]').click()
  await inspector.locator('[data-finding-tab="0"]').click()
  await page.waitForURL((url) => url.searchParams.get('point') === 'S-01')
  check(await inspector.locator('[data-finding-idx][data-point-code="S-01"]').isVisible(),
    'L5: user can still select the newly arrived issue')

  l5Stage = 1
  await page.goto(base + '/audits/live-l5?view=directory&file=' + fileB.id + '&point=S-04')
  await inspector.locator('[data-file-collapsed-passed-summary]').waitFor()
  l5Stage = 2
  await page.waitForURL((url) => url.searchParams.get('point') === 'S-01')
  check(await inspector.locator('[data-finding-idx][data-point-code="S-01"]').isVisible(),
    'L5: a closed pass does not hide a new issue or leave the URL pointing to the pass')

  // =========================================================================
  // L6: Global health checks
  // =========================================================================
  check(pageErrors.length === 0, `no uncaught pageerror (${pageErrors.join('; ')})`)
  check(consoleErrors.length === 0, `no console.error (${consoleErrors.join('; ')})`)
  check(unexpectedWrites.length === 0, `no unexpected write requests (${unexpectedWrites.join('; ')})`)
  check(forbiddenRuleLibCalls.length === 0, `zero rule-library lookups (${forbiddenRuleLibCalls.join('; ')})`)

  return checks
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runPC('frontend_live_stream', testLiveStream).catch((err) => {
    console.error('FAIL: frontend_live_stream:', err?.stack || err)
    process.exitCode = 1
  })
}
