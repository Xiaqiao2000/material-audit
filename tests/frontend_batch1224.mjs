// Synthetic PC browser regression tests for BATCH-1224 frontend deliverables:
//   (a) 3-track coverage (Track 1 原文覆盖, Track 2 各规则回执, Track 3 跨材料关系与综合进度 + 3-file bridge snapshot navigation)
//   (b) Strict never-0-contradictions guard + X5/X6 (#116) overview/submit blocking across fast_full_text, legacy,
//       synthesis_incomplete, cross_material running/incomplete, plus positive-control complete submittable report
//   (x6a) 4-doubt + 3-file bridge_evidence (from -> intermediate Asset Inventory hop -> to): overview warning,
//       cross tab never shows (0)/本报告未列出跨材料矛盾, displays [data-cross-bridge-leads] with all 3 files & snapshot jump
//   (c) Legacy v4-v6/SHARE payload compatibility (omitted cross_material & file_batches_* -> zero fabricated counts)
//   (e) Mid-verification manual cancel (5/13 + pending + 1282/3731), running vs final parity,
//       and legacy v6 cancelled report non-fabrication (zero fabricated 文件批次 / 待跨材料核验)
//   (d) RecordsView [data-storage-cleanup-trigger] -> StorageCleanupDrawer full flow + S4 stale out-of-order preview race,
//       scope invalidation on category/older_than_days/close-reopen, clear scope display, formal/temp breakdown,
//       auto_cleanup_enabled=false, 4 protection reasons, zero-reclaimable disabled commit, 409 recovery, Idempotency-Key execute
//
// Pure mocked /api/** on 1440x900 desktop; zero dependency on live backend, DB, models, or real files.
//
// Usage:
//   node tests/frontend_batch1224.mjs

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testBatch1224(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const now = '2026-12-24T10:30:00Z'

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

  page.on('pageerror', (err) => pageErrors.push(err.message))
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      const text = msg.text()
      // Ignore Chromium's expected network log for our intentional 409 Conflict expired-preview test
      if (/status of 409 \(Conflict\)/.test(text)) return
      consoleErrors.push(text)
    }
  })

  await page.addInitScript(() => {
    sessionStorage.setItem('ai_audit_session_token', 'synthetic-batch1224-token')
  })

  const user = {
    id: 'qa-batch1224-user',
    role: 'user',
    username: 'qa_batch1224',
    display_name: '合成BATCH1224验收员',
    status: 'active',
    workspace_mode: 'shared',
  }

  const qaProject = {
    id: 'qaproj',
    name: '合成维保正式项目',
    code: 'QA-PROJ-01',
    formal: true,
    status: 'active',
    manager_id: 'mgr-1',
    manager_name: '责任经理',
  }

  const model = {
    id: 'b1224-model-1',
    name: '合成三轨测试模型',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-b1224-v1',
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
    parse_version_id: `pv-${id}`,
    char_count: 2600,
    pages: 6,
    purpose,
  })

  const contractFile = makeFile('f-contract-1', '合成维保主合同.pdf', 'contract')
  const deliveryFileA = makeFile('f-delivery-a', '合成巡检记录表A.docx', 'delivery')
  const assetLedgerFile = makeFile('f-asset-ledger', '合成资产台账M.xlsx', 'delivery')
  const deliveryFileB = makeFile('f-delivery-b', '合成故障验收单B.pdf', 'delivery')
  const deliveryFileC = makeFile('f-delivery-c', '合成孤立附件C.pdf', 'delivery')

  const ruleVersions = [
    {
      version_id: 'ver-b1224',
      id: 'ver-b1224',
      tag_id: 'spec',
      tag_name: '合成维保专项',
      name: '合成维保专项 v1',
      status: 'published',
      selection_mode: 'explicit',
    },
  ]

  const points = Array.from({ length: 4 }, (_, idx) => {
    const n = idx + 1
    return {
      id: `b1224-pt-${n}`,
      version_id: 'ver-b1224',
      code: `B-0${n}`,
      title: `合成三轨核验规则 ${n}`,
      category: '专项',
      rule_type: 'mandatory',
      severity: n === 1 ? 'critical' : 'normal',
      standard: `合成核验标准 ${n}`,
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: `合成整改建议 ${n}`,
    }
  })

  const cancelPoints41 = Array.from({ length: 41 }, (_, idx) => {
    const n = idx + 1
    return {
      id: `b1224-c41-pt-${n}`,
      version_id: 'ver-b1224',
      code: `C-${String(n).padStart(2, '0')}`,
      title: `合成分批核验规则 ${n}`,
      category: '专项',
      rule_type: 'mandatory',
      severity: n === 1 ? 'critical' : 'normal',
      standard: `合成分批核验标准 ${n}`,
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: `合成分批整改建议 ${n}`,
    }
  })

  const cancelDeliveryFiles17 = Array.from({ length: 17 }, (_, idx) =>
    makeFile(`f-cancel-d-${idx + 1}`, `合成交付件${String(idx + 1).padStart(2, '0')}.pdf`, 'delivery'),
  )
  const cancelCoverageFiles18 = [
    { id: contractFile.id, name: contractFile.name, contract: true, status: 'complete', total_segments: 6, reviewed_segments: 6 },
    ...cancelDeliveryFiles17.map((f) => ({
      id: f.id,
      name: f.name,
      contract: false,
      status: 'complete',
      total_segments: 5,
      reviewed_segments: 5,
    })),
  ]

  function makeResult(pt, verdict, extra = {}) {
    return {
      ...pt,
      point_id: pt.id,
      verdict,
      method: 'ai',
      reason: verdict === 'pass' ? `合成核验通过 ${pt.code}` : `合成核验待核说明 ${pt.code}`,
      suggestion: verdict === 'pass' ? '' : pt.suggestion,
      citations: [],
      ...extra,
    }
  }

  function buildAuditPayload(id, opts) {
    const pts = opts.points ?? points
    const resList = opts.results ?? pts.map((p) => makeResult(p, 'pass'))
    const countVerdict = (v) => resList.filter((r) => r.verdict === v).length
    const isComplete = opts.status === 'completed'

    const defaultRuleReview = {
      state: opts.ruleReviewState ?? (isComplete ? 'complete' : 'incomplete'),
      review_unit: opts.reviewUnit ?? 'group',
      total_groups: opts.totalGroups ?? 3,
      total_units: opts.totalUnits ?? 36,
      total_points: pts.length,
      completed_points: opts.completedPoints ?? resList.filter((r) => r.verdict !== 'incomplete').length,
      local_points: opts.localPoints ?? 1,
      checked_pairs: opts.checkedPairs ?? 12,
      total_pairs: opts.totalPairs ?? 12,
      local_pairs: opts.localPairs ?? 3,
      ai_pairs: opts.aiPairs ?? 9,
      synthesized_points: opts.synthesizedPoints ?? resList.filter((r) => r.verdict !== 'incomplete').length,
      synthesis_state: opts.synthesisState ?? (isComplete ? 'complete' : 'incomplete'),
      ...(opts.file_batches_done != null ? { file_batches_done: opts.file_batches_done } : {}),
      ...(opts.file_batches_total != null ? { file_batches_total: opts.file_batches_total } : {}),
      ...(opts.cross_material_state !== undefined ? { cross_material_state: opts.cross_material_state } : {}),
      ...(opts.shared_evidence ? { shared_evidence: opts.shared_evidence } : {}),
    }

    const coverage = opts.legacyCoverage
      ? { state: 'legacy' }
      : {
          state: opts.coverageState ?? (opts.fast_full_text ? 'screening' : 'complete'),
          total_segments: opts.totalSegments ?? 36,
          reviewed_segments: opts.reviewedSegments ?? 36,
          total_files: opts.totalFiles ?? 4,
          reviewed_files: opts.reviewedFiles ?? 4,
          ...(opts.file_batches_done != null ? { file_batches_done: opts.file_batches_done } : {}),
          ...(opts.file_batches_total != null ? { file_batches_total: opts.file_batches_total } : {}),
          ...(opts.cross_material !== undefined ? { cross_material: opts.cross_material } : {}),
          ...(opts.cross_material_state !== undefined ? { cross_material_state: opts.cross_material_state } : {}),
          files: opts.files ?? [
            { id: contractFile.id, name: contractFile.name, contract: true, status: 'complete', total_segments: 10, reviewed_segments: 10 },
            { id: deliveryFileA.id, name: deliveryFileA.name, contract: false, status: 'complete', total_segments: 10, reviewed_segments: 10 },
            { id: deliveryFileB.id, name: deliveryFileB.name, contract: false, status: 'complete', total_segments: 10, reviewed_segments: 10 },
            { id: deliveryFileC.id, name: deliveryFileC.name, contract: false, status: 'complete', total_segments: 6, reviewed_segments: 6 },
          ],
          rule_review: opts.ruleReview ?? defaultRuleReview,
        }

    return {
      id,
      title: opts.title,
      mode: 'audit',
      review_stage: 'standard',
      project_id: opts.project_id ?? 'qaproj',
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
      fast_full_text: Boolean(opts.fast_full_text),
      model,
      materials: opts.materials ?? [deliveryFileA, deliveryFileB, deliveryFileC],
      contracts: [contractFile],
      rule_versions: ruleVersions,
      points: pts,
      summary: {
        total: resList.length,
        pass: countVerdict('pass'),
        fail: countVerdict('fail'),
        missing: countVerdict('missing'),
        doubt: countVerdict('doubt'),
        incomplete: countVerdict('incomplete'),
        ...(opts.summary_synthesis_incomplete ? { synthesis_incomplete: true } : {}),
        ...(opts.summary_manual_review_required ? { manual_review_required: true } : {}),
      },
      results: resList,
      cross_findings: opts.cross_findings ?? [],
      non_contract_items: [],
      coverage,
    }
  }

  const audits = {
    // (a) Full 3-track complete clean report with matched bridges + unmatched_files + file_batches + 0 contradictions (positive control & submittable)
    'b1224-three-tracks': buildAuditPayload('b1224-three-tracks', {
      title: '合成三轨完整跨材料报告',
      status: 'completed',
      file_batches_done: 3,
      file_batches_total: 3,
      cross_material: {
        state: 'complete',
        compared_pairs: 6,
        total_pairs: 6,
        unmatched_files: [
          {
            file_id: deliveryFileC.id,
            name: deliveryFileC.name,
            reason: '未在主合同交付清单中找到对应条目',
          },
        ],
        bridge_evidence: [
          {
            id: 'br-1',
            label: '合同编号与巡检周期桥接',
            from_file_id: contractFile.id,
            to_file_id: deliveryFileA.id,
            locator_label: '第 2 页 · 维护周期条款',
            quote: '合同要求季度巡检，巡检记录表A覆盖 Q1-Q4 全部 4 次记录。',
            status: 'matched',
          },
          {
            id: 'br-2',
            label: '巡检表与故障验收单编号对应',
            from_file_id: deliveryFileA.id,
            to_file_id: deliveryFileB.id,
            locator_label: '第 3 页 · 故障单号 WO-2026-09',
            quote: '巡检异常项 WO-2026-09 与故障验收单B已完成核对一致。',
            status: 'matched',
          },
        ],
      },
    }),

    // (x6a) 4 doubt results + 3-file bridge_evidence (from -> intermediate Asset Inventory hop -> to)
    'b1224-bridge-3hop': buildAuditPayload('b1224-bridge-3hop', {
      title: '合成三文件桥接线索待核报告',
      status: 'completed',
      materials: [deliveryFileA, assetLedgerFile, deliveryFileB],
      files: [
        { id: contractFile.id, name: contractFile.name, contract: true, status: 'complete', total_segments: 8, reviewed_segments: 8 },
        { id: deliveryFileA.id, name: deliveryFileA.name, contract: false, status: 'complete', total_segments: 10, reviewed_segments: 10 },
        { id: assetLedgerFile.id, name: assetLedgerFile.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
        { id: deliveryFileB.id, name: deliveryFileB.name, contract: false, status: 'complete', total_segments: 10, reviewed_segments: 10 },
      ],
      results: points.map((p) => makeResult(p, 'doubt')),
      summary_manual_review_required: true,
      cross_findings: [],
      file_batches_done: 3,
      file_batches_total: 3,
      cross_material: {
        state: 'complete',
        compared_pairs: 6,
        total_pairs: 6,
        manual_review_required: true,
        blocks_silent_pass: true,
        bridge_evidence: [
          {
            id: 'br-3hop-conflict',
            label: '设备别名跨三文件桥接冲突（巡检表 → 资产台账 → 故障验收单）',
            from_file_id: deliveryFileA.id,
            to_file_id: deliveryFileB.id,
            locator_label: '巡检表第 2 页 · 别名机柜 R-09',
            quote: '三文件串联发现机柜 R-09 经资产台账映射为 SN-88412 后，故障验收单签字状态与巡检记录矛盾。',
            status: 'conflict',
            hops: [
              {
                file_id: deliveryFileA.id,
                file_name: deliveryFileA.name,
                role: 'source',
                locator_label: '第 2 页 · 巡检异常项 R-09',
                quote: '巡检记录表A登记机柜 R-09 存在温控告警未闭环。',
              },
              {
                file_id: assetLedgerFile.id,
                file_name: assetLedgerFile.name,
                role: 'bridge',
                locator_label: 'Sheet1 第 14 行 · 资产台账映射',
                quote: '资产台账M记录别名机柜 R-09 对应设备编号 SN-88412（核心机房B）。',
              },
              {
                file_id: deliveryFileB.id,
                file_name: deliveryFileB.name,
                role: 'target',
                locator_label: '第 1 页 · 验收单结论栏',
                quote: '故障验收单B声明设备 SN-88412 当月零告警，与巡检异常项冲突。',
              },
            ],
          },
        ],
      },
    }),

    // (b1) fast_full_text with 0 cross_findings -> NEVER show (0) or 本报告未列出跨材料矛盾
    'b1224-fast-zero': buildAuditPayload('b1224-fast-zero', {
      title: '合成初筛模式防零矛盾报告',
      status: 'completed',
      fast_full_text: true,
      coverageState: 'screening',
      ruleReviewState: 'screening',
      synthesisState: 'complete',
      cross_findings: [],
    }),

    // (b2) legacy coverage with 0 cross_findings -> NEVER show (0)
    'b1224-legacy-zero': buildAuditPayload('b1224-legacy-zero', {
      title: '合成旧版遗留覆盖防零矛盾报告',
      status: 'completed',
      legacyCoverage: true,
      cross_findings: [],
    }),

    // (b3) summary.synthesis_incomplete === true -> NEVER show (0), overview blocks pass, submit blocked
    'b1224-synth-incomplete': buildAuditPayload('b1224-synth-incomplete', {
      title: '合成综合未完成防零矛盾报告',
      status: 'completed',
      summary_synthesis_incomplete: true,
      cross_findings: [],
    }),

    // (b4) cross_material.state === 'running' -> NEVER show (0), overview blocks pass, submit blocked
    'b1224-cross-running': buildAuditPayload('b1224-cross-running', {
      title: '合成跨材料进行中防零矛盾报告',
      status: 'completed',
      cross_material: {
        state: 'running',
        compared_pairs: 2,
        total_pairs: 6,
      },
      cross_findings: [],
    }),

    // (b5) cross_material.state === 'incomplete' -> NEVER show (0), overview blocks pass, submit blocked
    'b1224-cross-incomplete': buildAuditPayload('b1224-cross-incomplete', {
      title: '合成跨材料未完成防零矛盾报告',
      status: 'completed',
      cross_material: {
        state: 'incomplete',
        compared_pairs: 4,
        total_pairs: 6,
      },
      cross_findings: [],
    }),

    // (c) v4-v6/SHARE payload compatibility: omitted cross_material & file_batches_*
    'b1224-compat-v6': buildAuditPayload('b1224-compat-v6', {
      title: '合成v6共享证据兼容报告',
      status: 'completed',
      materials: [deliveryFileA, deliveryFileB],
      totalFiles: 3,
      reviewedFiles: 3,
      totalSegments: 24,
      reviewedSegments: 24,
      files: [
        { id: contractFile.id, name: contractFile.name, contract: true, status: 'complete', total_segments: 8, reviewed_segments: 8 },
        { id: deliveryFileA.id, name: deliveryFileA.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
        { id: deliveryFileB.id, name: deliveryFileB.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
      ],
      shared_evidence: {
        contract_units: 8,
        reused_contract_units: 6,
        delivery_units: 12,
        fact_count: 10,
        direct_points: 3,
      },
      // intentionally omit file_batches_done, file_batches_total, cross_material, cross_material_state
    }),

    // (e1) Running mid-verification snapshot matching Codex 13:18/13:24 (5/13, pending, 1282/3731) for Running vs Final parity
    'b1224-cancel-mid-running': buildAuditPayload('b1224-cancel-mid-running', {
      title: '合成核验中途运行态对照报告',
      status: 'running',
      points: cancelPoints41,
      results: [],
      materials: cancelDeliveryFiles17,
      files: cancelCoverageFiles18,
      totalFiles: 18,
      reviewedFiles: 18,
      totalSegments: 91,
      reviewedSegments: 91,
      totalGroups: 91,
      totalUnits: 91,
      completedPoints: 0,
      localPoints: 0,
      checkedPairs: 1282,
      totalPairs: 3731,
      localPairs: 0,
      aiPairs: 1282,
      synthesizedPoints: 0,
      ruleReviewState: 'running',
      synthesisState: 'pending',
      file_batches_done: 5,
      file_batches_total: 13,
      cross_material_state: 'pending',
      cross_material: { state: 'pending' },
      cross_findings: [],
    }),

    // (e2) Mid-verifying manual cancel (Codex 13:18/13:24 exact scenario: cancelled, 5/13, pending, 1282/3731)
    'b1224-cancel-mid': buildAuditPayload('b1224-cancel-mid', {
      title: '合成核验中途手动取消报告',
      status: 'cancelled',
      points: cancelPoints41,
      results: cancelPoints41.map((p) => makeResult(p, 'incomplete', { reason: '用户已取消' })),
      materials: cancelDeliveryFiles17,
      files: cancelCoverageFiles18,
      totalFiles: 18,
      reviewedFiles: 18,
      totalSegments: 91,
      reviewedSegments: 91,
      totalGroups: 91,
      totalUnits: 91,
      completedPoints: 0,
      localPoints: 0,
      checkedPairs: 1282,
      totalPairs: 3731,
      localPairs: 0,
      aiPairs: 1282,
      synthesizedPoints: 0,
      ruleReviewState: 'incomplete',
      synthesisState: 'incomplete',
      file_batches_done: 5,
      file_batches_total: 13,
      cross_material_state: 'pending',
      cross_material: { state: 'pending' },
      cross_findings: [],
    }),

    // (e3) Legacy v6 cancelled report: NO file_batches_* and NO cross_material fields -> zero fabricated labels
    'b1224-cancel-legacy': buildAuditPayload('b1224-cancel-legacy', {
      title: '合成旧版v6手动取消报告',
      status: 'cancelled',
      results: points.map((p) => makeResult(p, 'incomplete', { reason: '用户已取消' })),
      materials: [deliveryFileA, deliveryFileB],
      totalFiles: 3,
      reviewedFiles: 3,
      totalSegments: 24,
      reviewedSegments: 24,
      files: [
        { id: contractFile.id, name: contractFile.name, contract: true, status: 'complete', total_segments: 8, reviewed_segments: 8 },
        { id: deliveryFileA.id, name: deliveryFileA.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
        { id: deliveryFileB.id, name: deliveryFileB.name, contract: false, status: 'complete', total_segments: 8, reviewed_segments: 8 },
      ],
      totalGroups: 3,
      totalUnits: 24,
      completedPoints: 0,
      localPoints: 0,
      checkedPairs: 6,
      totalPairs: 12,
      localPairs: 0,
      aiPairs: 6,
      synthesizedPoints: 0,
      ruleReviewState: 'incomplete',
      synthesisState: 'incomplete',
      cross_findings: [],
      // intentionally omit file_batches_done, file_batches_total, cross_material, cross_material_state
    }),
  }

  const auditProgressById = {
    'b1224-cancel-mid-running': {
      id: 'op-b1224-cancel-mid-running',
      type: 'audit',
      status: 'running',
      stage: 'verifying',
      stage_label: 'AI 逐条比对原文',
      percent: 47,
      poll_after_ms: 60000,
      coverage_state: 'complete',
      rule_review_state: 'running',
      review_unit: 'group',
      total_groups: 91,
      total_units: 91,
      total_points: 41,
      done_points: 0,
      checked_pairs: 1282,
      total_pairs: 3731,
      local_pairs: 0,
      ai_pairs: 1282,
      synthesized_points: 0,
      synthesis_state: 'pending',
      total_segments: 91,
      reviewed_segments: 91,
      total_files: 18,
      reviewed_files: 18,
      file_batches_done: 5,
      file_batches_total: 13,
      cross_material_state: 'pending',
      cross_material: { state: 'pending' },
      created_at: now,
      updated_at: now,
      server_time: now,
    },
    'b1224-cancel-mid': {
      id: 'op-b1224-cancel-mid',
      type: 'audit',
      status: 'cancelled',
      stage: 'finished',
      stage_label: '用户已取消',
      percent: 47,
      coverage_state: 'complete',
      rule_review_state: 'incomplete',
      review_unit: 'group',
      total_groups: 91,
      total_units: 91,
      total_points: 41,
      done_points: 0,
      checked_pairs: 1282,
      total_pairs: 3731,
      local_pairs: 0,
      ai_pairs: 1282,
      synthesized_points: 0,
      synthesis_state: 'incomplete',
      total_segments: 91,
      reviewed_segments: 91,
      total_files: 18,
      reviewed_files: 18,
      file_batches_done: 5,
      file_batches_total: 13,
      cross_material_state: 'pending',
      cross_material: { state: 'pending' },
      created_at: now,
      updated_at: now,
      finished_at: now,
      server_time: now,
    },
    'b1224-cancel-legacy': {
      id: 'op-b1224-cancel-legacy',
      type: 'audit',
      status: 'cancelled',
      stage: 'finished',
      stage_label: '用户已取消',
      percent: 50,
      coverage_state: 'complete',
      rule_review_state: 'incomplete',
      review_unit: 'group',
      total_groups: 3,
      total_units: 24,
      total_points: 4,
      done_points: 0,
      checked_pairs: 6,
      total_pairs: 12,
      local_pairs: 0,
      ai_pairs: 6,
      synthesized_points: 0,
      synthesis_state: 'incomplete',
      total_segments: 24,
      reviewed_segments: 24,
      total_files: 3,
      reviewed_files: 3,
      created_at: now,
      updated_at: now,
      finished_at: now,
      server_time: now,
    },
  }

  const nonSubmittableAuditIds = new Set([
    'b1224-cancel-mid-running',
    'b1224-cancel-mid',
    'b1224-cancel-legacy',
  ])

  // Storage cleanup state machine for scenario (d) + S4 race tests
  let storageStatsCalls = 0
  let recordsListCalls = 0
  let previewCallCount = 0
  const executeCalls = []
  let cleanupExecuted = false
  let previewMode = 'zero' // 'zero' | 'valid' | 'hold-stale-trash' | 'race-out-of-order'
  let nextExecuteShouldReturn409 = false

  // Deferred gates for S4 stale out-of-order preview interception
  let heldStaleTrashStarted = false
  let releaseHeldStaleTrash = null
  let heldOutOfOrderFirstStarted = false
  let releaseOutOfOrderFirst = null
  let outOfOrderSeq = 0

  function buildStorageStats() {
    if (cleanupExecuted) {
      return {
        total_bytes: 52428800,
        formal_bytes: 50331648,
        temp_bytes: 2097152,
        reclaimable_bytes: 0,
        categories: [
          { key: 'formal_records', label: '正式审核报告与记录', kind: 'formal', bytes: 20971520, item_count: 12, protected_count: 12, reclaimable_bytes: 0 },
          { key: 'formal_originals', label: '合同与材料原件快照', kind: 'formal', bytes: 29360128, item_count: 28, protected_count: 28, reclaimable_bytes: 0 },
          { key: 'temp_artifacts', label: '失败/中断临时审核产物', kind: 'temporary', bytes: 1048576, item_count: 2, protected_count: 2, reclaimable_bytes: 0 },
          { key: 'trash', label: '回收站过期记录', kind: 'temporary', bytes: 1048576, item_count: 2, protected_count: 2, reclaimable_bytes: 0 },
          { key: 'orphan_blobs', label: '孤立原件与解析缓存', kind: 'temporary', bytes: 0, item_count: 0, protected_count: 0, reclaimable_bytes: 0 },
        ],
        retention_policy: {
          failed_temp_days: 14,
          trash_days: 30,
          auto_cleanup_enabled: false,
        },
      }
    }
    return {
      total_bytes: 67108864,
      formal_bytes: 50331648,
      temp_bytes: 16777216,
      reclaimable_bytes: 12582912,
      categories: [
        { key: 'formal_records', label: '正式审核报告与记录', kind: 'formal', bytes: 20971520, item_count: 12, protected_count: 12, reclaimable_bytes: 0 },
        { key: 'formal_originals', label: '合同与材料原件快照', kind: 'formal', bytes: 29360128, item_count: 28, protected_count: 28, reclaimable_bytes: 0 },
        { key: 'temp_artifacts', label: '失败/中断临时审核产物', kind: 'temporary', bytes: 9437184, item_count: 4, protected_count: 2, reclaimable_bytes: 7340032 },
        { key: 'trash', label: '回收站过期记录', kind: 'temporary', bytes: 5242880, item_count: 3, protected_count: 2, reclaimable_bytes: 3145728 },
        { key: 'orphan_blobs', label: '孤立原件与解析缓存', kind: 'temporary', bytes: 2097152, item_count: 1, protected_count: 0, reclaimable_bytes: 2097152 },
      ],
      retention_policy: {
        failed_temp_days: 14,
        trash_days: 30,
        auto_cleanup_enabled: false,
      },
    }
  }

  const protectedItemsAll4Reasons = [
    {
      id: 'prot-in-flight',
      kind: 'temp_artifacts',
      title: '运行中临时中间产物（受在途保护）',
      bytes: 1048576,
      created_at: now,
      status: 'protected',
      protection_reason: 'in_flight',
      protection_detail: '关联审核任务仍在执行中',
    },
    {
      id: 'prot-approval',
      kind: 'trash',
      title: '已签批关联回收站记录（受审批锁定）',
      bytes: 1048576,
      created_at: now,
      status: 'protected',
      protection_reason: 'approval_locked',
      protection_detail: '已进入审批归档链，禁止物理清理',
    },
    {
      id: 'prot-referenced',
      kind: 'orphan_blob',
      title: '被复审快照引用的文件对象',
      bytes: 1048576,
      created_at: now,
      status: 'protected',
      protection_reason: 'referenced',
      protection_detail: '仍被 2 份有效审核快照引用',
    },
    {
      id: 'prot-retention',
      kind: 'temp_artifacts',
      title: '3 天前失败临时产物（未达保留期）',
      bytes: 1048576,
      created_at: now,
      status: 'protected',
      protection_reason: 'retention_policy',
      protection_detail: '未超过 14 天失败产物保留期',
    },
  ]

  const reclaimableItems = [
    {
      id: 'rec-temp-1',
      kind: 'temp_artifacts',
      title: '30 天前中断任务临时产物',
      bytes: 7340032,
      created_at: '2026-11-20T08:00:00Z',
      status: 'reclaimable',
    },
    {
      id: 'rec-trash-1',
      kind: 'trash',
      title: '已过期回收站无审批记录',
      bytes: 3145728,
      created_at: '2026-11-10T08:00:00Z',
      status: 'reclaimable',
    },
    {
      id: 'rec-orphan-1',
      kind: 'orphan_parse',
      title: '孤立解析缓存文件',
      bytes: 2097152,
      created_at: '2026-11-05T08:00:00Z',
      status: 'reclaimable',
    },
  ]

  const snapshotTextRequests = []

  await page.route('**/api/**', async (route) => {
    const req = route.request()
    const method = req.method().toUpperCase()
    const url = new URL(req.url())
    const pathname = url.pathname

    const ok = (data) =>
      route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ code: 0, message: 'ok', data }),
      })

    if (method === 'GET' && pathname === '/api/auth/me') return ok(user)
    if (method === 'GET' && pathname === '/api/auth/mode') return ok({ auth_mode: 'local' })
    if (method === 'GET' && pathname === '/api/models') return ok({ items: [model] })
    if (method === 'GET' && pathname === '/api/rules/tags') return ok({ items: [] })
    if (method === 'GET' && pathname === '/api/rules/versions') return ok({ items: ruleVersions })
    if (method === 'GET' && pathname === '/api/projects') return ok({ items: [qaProject] })
    if (method === 'GET' && pathname === '/api/approvals') return ok({ items: [] })
    if (method === 'GET' && pathname === '/api/operations/active') return ok({ items: [] })

    if (method === 'GET' && pathname === '/api/records') {
      recordsListCalls += 1
      return ok({
        items: [
          {
            id: 'op-rec-1',
            type: 'audit',
            action: 'create',
            title: '合成历史审核记录',
            status: 'completed',
            audit_id: 'b1224-three-tracks',
            created_at: now,
            updated_at: now,
            actor: user,
          },
        ],
        total: 1,
      })
    }

    // Storage endpoints
    if (method === 'GET' && pathname === '/api/storage/stats') {
      storageStatsCalls += 1
      return ok(buildStorageStats())
    }
    if (method === 'POST' && pathname === '/api/storage/cleanup/preview') {
      previewCallCount += 1
      let body = {}
      try {
        body = req.postDataJSON() || {}
      } catch {}
      const cats = Array.isArray(body.categories) ? body.categories : []

      if (previewMode === 'hold-stale-trash') {
        heldStaleTrashStarted = true
        await new Promise((resolve) => {
          releaseHeldStaleTrash = resolve
        })
        return ok({
          preview_key: 'pk-stale-trash-MUST-NEVER-EXECUTE',
          expires_at: '2026-12-24T23:30:00Z',
          total_reclaimable_bytes: 12582912,
          candidate_count: 3,
          protected_count: 1,
          items: [
            ...reclaimableItems,
            {
              id: 'stale-trash-marker',
              kind: 'trash',
              title: '过期回收站泄漏标记项_STALE_TRASH',
              bytes: 1048576,
              created_at: now,
              status: 'reclaimable',
            },
          ],
        })
      }

      if (previewMode === 'race-out-of-order') {
        outOfOrderSeq += 1
        if (outOfOrderSeq === 1) {
          heldOutOfOrderFirstStarted = true
          await new Promise((resolve) => {
            releaseOutOfOrderFirst = resolve
          })
          return ok({
            preview_key: 'pk-out-of-order-STALE-1',
            expires_at: '2026-12-24T23:30:00Z',
            total_reclaimable_bytes: 9437184,
            candidate_count: 1,
            protected_count: 0,
            items: [
              {
                id: 'stale-race-1',
                kind: 'temp_artifacts',
                title: '乱序旧预览项_STALE_RACE_1',
                bytes: 9437184,
                created_at: now,
                status: 'reclaimable',
              },
            ],
          })
        }
        return ok({
          preview_key: 'pk-out-of-order-FRESH-2',
          expires_at: '2026-12-24T23:30:00Z',
          total_reclaimable_bytes: 2097152,
          candidate_count: 1,
          protected_count: 0,
          items: [
            {
              id: 'fresh-race-2',
              kind: 'orphan_parse',
              title: '最新范围预览项_FRESH_RACE_2',
              bytes: 2097152,
              created_at: now,
              status: 'reclaimable',
            },
          ],
        })
      }

      if (previewMode === 'zero') {
        return ok({
          preview_key: `pk-zero-${previewCallCount}`,
          expires_at: '2026-12-24T23:30:00Z',
          total_reclaimable_bytes: 0,
          candidate_count: 0,
          protected_count: protectedItemsAll4Reasons.length,
          protected_summary: {
            in_flight: 1,
            approval_locked: 1,
            referenced: 1,
            retention_policy: 1,
          },
          items: protectedItemsAll4Reasons,
        })
      }

      const filteredReclaimable = reclaimableItems.filter((item) => {
        if (item.kind === 'trash') return cats.includes('trash')
        if (item.kind === 'temp_artifacts') return cats.includes('temp_artifacts')
        return cats.includes('orphan_blobs')
      })
      const totalBytes = filteredReclaimable.reduce((s, item) => s + item.bytes, 0)
      return ok({
        preview_key: `pk-valid-${previewCallCount}`,
        expires_at: '2026-12-24T23:30:00Z',
        total_reclaimable_bytes: totalBytes,
        candidate_count: filteredReclaimable.length,
        protected_count: protectedItemsAll4Reasons.length,
        protected_summary: {
          in_flight: 1,
          approval_locked: 1,
          referenced: 1,
          retention_policy: 1,
        },
        items: [...filteredReclaimable, ...protectedItemsAll4Reasons],
      })
    }

    if (method === 'POST' && pathname === '/api/storage/cleanup/execute') {
      const headers = req.headers()
      const idemKey = headers['idempotency-key'] || ''
      let body = {}
      try {
        body = req.postDataJSON() || {}
      } catch {}
      executeCalls.push({ idemKey, body })

      if (nextExecuteShouldReturn409) {
        nextExecuteShouldReturn409 = false
        return route.fulfill({
          status: 409,
          contentType: 'application/json',
          body: JSON.stringify({
            code: 40901,
            message: '预览凭证已过期，请重新预览',
            data: null,
          }),
        })
      }
      cleanupExecuted = true
      return ok({
        freed_bytes: 12582912,
        deleted_count: 3,
        skipped_count: 4,
        deleted_items: reclaimableItems.map((i) => ({ id: i.id, kind: i.kind })),
        skipped_items: protectedItemsAll4Reasons.map((i) => ({ id: i.id, reason: i.protection_reason })),
      })
    }

    // Approval source endpoint: cancelled/running audits return can_submit=false; completed X5/X6 controls return can_submit=true
    const approvalSourceMatch = pathname.match(/^\/api\/approval-source\/audit\/([^/]+)$/)
    if (method === 'GET' && approvalSourceMatch) {
      const aid = approvalSourceMatch[1]
      if (nonSubmittableAuditIds.has(aid)) {
        return ok({
          has_approval: false,
          approval: null,
          project_id: 'qaproj',
          can_submit: false,
          block_reason: '审核任务未完成或已取消，暂不可提交审批',
        })
      }
      return ok({
        has_approval: false,
        approval: null,
        project_id: 'qaproj',
        can_submit: true,
      })
    }

    const progressMatch = pathname.match(/^\/api\/audits\/([^/]+)\/progress$/)
    if (method === 'GET' && progressMatch && auditProgressById[progressMatch[1]]) {
      return ok(auditProgressById[progressMatch[1]])
    }

    // Audit detail & auxiliary endpoints
    const snapshotTextMatch = pathname.match(/^\/api\/audits\/([^/]+)\/snapshots\/([^/]+)\/text$/)
    if (method === 'GET' && snapshotTextMatch) {
      const [, aid, fid] = snapshotTextMatch
      snapshotTextRequests.push({ aid, fid })
      return ok({
        parse_version_id: `pv-${fid}`,
        total: 1,
        page: 1,
        page_size: 20,
        items: [
          {
            segment_id: `seg-${fid}-1`,
            index: 1,
            page: 2,
            locator_label: '第 2 页 · 资产与巡检核验条款',
            text: `合成快照原文内容（${fid}）：机柜 R-09 / SN-88412 与 WO-2026-09 桥接核验。`,
          },
        ],
      })
    }

    const auditMatch = pathname.match(/^\/api\/audits\/([^/]+)$/)
    if (method === 'GET' && auditMatch && audits[auditMatch[1]]) {
      return ok(audits[auditMatch[1]])
    }
    if (method === 'GET' && /^\/api\/audits\/[^/]+\/lineage$/.test(pathname)) {
      return ok({ items: [] })
    }
    if (method === 'GET' && /^\/api\/audits\/[^/]+\/table-review$/.test(pathname)) {
      return ok({ state: 'complete', tables: [] })
    }
    if (method === 'GET' && /^\/api\/audits\/[^/]+\/evidence-index$/.test(pathname)) {
      return ok({ version: 1, materials: [], rules: [] })
    }
    if (method === 'GET' && /^\/api\/audits\/[^/]+\/diagnostics$/.test(pathname)) {
      return ok({ items: [] })
    }

    if (method !== 'GET') {
      unexpectedWrites.push(`${method} ${pathname}`)
    }
    return ok({})
  })

  // =========================================================================
  // Scenario A: 3-Track Coverage + Bridge Snapshot Navigation + Complete Submittable Control
  // =========================================================================
  await page.goto(base + '/audits/b1224-three-tracks')
  const coveragePanel = page.locator('[data-audit-coverage]')
  await coveragePanel.waitFor()
  const tracksEl = page.locator('[data-coverage-tracks]')
  await tracksEl.waitFor()

  const coverageText = await coveragePanel.innerText()
  check(
    coverageText.includes('已读原文 4 / 4 份文件') && !coverageText.includes('审完'),
    'A1: coverage header uses 已读原文 X / Y 份文件 and never misleading 审完',
  )

  const track1 = page.locator('[data-coverage-track="source"]')
  const track1Text = await track1.innerText()
  check(
    (await track1.getAttribute('data-track-status')) === 'complete' &&
      track1Text.includes('原文覆盖') &&
      track1Text.includes('36 / 36 段') &&
      track1Text.includes('已读原文 4 / 4 份') &&
      track1Text.includes('文件批次 3 / 3') &&
      track1Text.includes('仅表示正文读取，不代表审核通过') &&
      !track1Text.includes('审完'),
    'A2: Track 1 renders segments, reviewed files, file_batches 3/3, disclaimer, and no 审完',
  )

  const track2 = page.locator('[data-coverage-track="rules"]')
  const track2Text = await track2.innerText()
  check(
    (await track2.getAttribute('data-track-status')) === 'complete' &&
      track2Text.includes('各规则回执') &&
      track2Text.includes('证据组回执 12 / 12') &&
      track2Text.includes('规则完成 4 / 4 项') &&
      !track2Text.includes('逐片'),
    'A3: Track 2 renders group pairs 12/12, completed points 4/4, and no 逐片 leak',
  )

  const track3 = page.locator('[data-coverage-track="cross"]')
  const track3Text = await track3.innerText()
  check(
    (await track3.getAttribute('data-track-status')) === 'complete' &&
      track3Text.includes('跨材料关系与综合进度') &&
      track3Text.includes('综合结论 4 / 4 项') &&
      track3Text.includes('跨材料配对 6 / 6') &&
      track3Text.includes('未匹配 1 份') &&
      track3Text.includes('桥接 2 条'),
    'A4: Track 3 renders synthesized 4/4, cross compared_pairs 6/6, unmatched & bridge counts',
  )

  // Positive control (X5/X6): complete normal report allows [data-submit-for-approval] enabled!
  const submitBtnComplete = page.locator('[data-submit-for-approval]')
  await submitBtnComplete.waitFor()
  check(
    (await submitBtnComplete.isVisible()) && !(await submitBtnComplete.isDisabled()),
    'A5: complete normal report renders enabled [data-submit-for-approval] button for qaproj',
  )

  // Expand cross-material details and verify unmatched_files + bridge cards + snapshot navigation
  await page.locator('[data-cross-details-toggle]').click()
  const crossDetails = page.locator('[data-cross-material-details]')
  await crossDetails.waitFor()
  const crossDetailsText = await crossDetails.innerText()
  check(
    crossDetailsText.includes('合成孤立附件C.pdf') &&
      crossDetailsText.includes('未在主合同交付清单中找到对应条目') &&
      crossDetailsText.includes('合同编号与巡检周期桥接') &&
      crossDetailsText.includes('巡检表与故障验收单编号对应') &&
      crossDetailsText.includes('合成维保主合同.pdf') &&
      crossDetailsText.includes('合成巡检记录表A.docx') &&
      crossDetailsText.includes('合成故障验收单B.pdf') &&
      crossDetailsText.includes('已关联'),
    'A6: cross-material details show unmatched file and bridge_evidence cards',
  )

  const bridgeBtn = page.locator('[data-cross-bridge-evidence] .file-link-btn', {
    hasText: '合成故障验收单B.pdf',
  })
  await bridgeBtn.click()
  await page.waitForFunction(
    () => document.body.innerText.includes('WO-2026-09 桥接核验'),
    null,
    { timeout: 6000 },
  )
  check(
    snapshotTextRequests.some((r) => r.aid === 'b1224-three-tracks' && r.fid === deliveryFileB.id),
    'A7: clicking bridge_evidence file link opens snapshot drawer and fetches snapshot text',
  )
  await page.keyboard.press('Escape')
  await page.waitForTimeout(200)

  // Positive control: truly complete clean report legitimately shows (0) and 本报告未列出跨材料矛盾
  const crossTabComplete = page.locator('[data-view-tab="cross"]')
  check(
    (await crossTabComplete.innerText()).includes('(0)'),
    'A8: truly complete clean report legitimately shows (0) on 跨材料矛盾 tab',
  )
  await crossTabComplete.click()
  await page.waitForFunction(() => document.body.innerText.includes('本报告未列出跨材料矛盾'))
  check(
    (await page.locator('[data-cross-incomplete-empty]').count()) === 0,
    'A9: truly complete clean report displays 本报告未列出跨材料矛盾 without incomplete placeholder',
  )
  await checkDesktopFit('A three-tracks complete')

  // =========================================================================
  // Scenario X6a: 4 Doubt + 3-File Bridge (from -> Asset Inventory hop -> to)
  // =========================================================================
  await page.goto(base + '/audits/b1224-bridge-3hop')
  await page.locator('[data-audit-coverage]').waitFor()
  const bridgeOverviewWarn = page.locator('[data-cross-bridge-warning]')
  await bridgeOverviewWarn.waitFor()
  const bridgeBodyBeforeTab = await page.evaluate(() => document.body.innerText)
  check(
    (await page.locator('[data-no-issues-state]').count()) === 0 &&
      !bridgeBodyBeforeTab.includes('未发现待处理问题'),
    'X6a-1: default Overview on 3-file conflict bridge blocks data-no-issues-state and green pass copy',
  )

  const bridgeCrossTab = page.locator('[data-view-tab="cross"]')
  const bridgeCrossTabText = await bridgeCrossTab.innerText()
  check(
    !bridgeCrossTabText.includes('(0)'),
    `X6a-2: 跨材料矛盾 tab never displays (0) when 3-file bridge lead exists (got: ${bridgeCrossTabText.trim()})`,
  )

  // Navigate to Cross-Material tab via [data-goto-cross] on Overview warning
  await page.locator('[data-goto-cross]').click()
  const bridgeLeadsSection = page.locator('[data-cross-bridge-leads]')
  await bridgeLeadsSection.waitFor()
  const bridgeLeadsText = await bridgeLeadsSection.innerText()
  const bridgeTabBody = await page.evaluate(() => document.body.innerText)
  check(
    !bridgeTabBody.includes('本报告未列出跨材料矛盾') &&
      bridgeLeadsText.includes('待核跨材料桥接线索') &&
      bridgeLeadsText.includes(deliveryFileA.name) &&
      bridgeLeadsText.includes(assetLedgerFile.name) &&
      bridgeLeadsText.includes(deliveryFileB.name) &&
      bridgeLeadsText.includes('Sheet1 第 14 行 · 资产台账映射') &&
      bridgeLeadsText.includes('SN-88412'),
    'X6a-3: Cross-Material tab renders [data-cross-bridge-leads] with ALL 3 files including intermediate Asset Inventory hop and never 本报告未列出跨材料矛盾',
  )
  check(
    (await page.locator(`[data-bridge-hop-file="${deliveryFileA.id}"]`).count()) === 1 &&
      (await page.locator(`[data-bridge-hop-file="${assetLedgerFile.id}"]`).count()) === 1 &&
      (await page.locator(`[data-bridge-hop-file="${deliveryFileB.id}"]`).count()) === 1,
    'X6a-4: all 3 bridge hops (source, middle Asset Inventory, target) have distinct [data-bridge-hop-file] cards',
  )

  // Click snapshot jump on the middle Asset Inventory hop!
  await page.locator(`[data-bridge-hop-file="${assetLedgerFile.id}"] [data-open-bridge-snapshot]`).click()
  await page.waitForFunction(
    () => document.body.innerText.includes('合成快照原文内容（f-asset-ledger）'),
    null,
    { timeout: 6000 },
  )
  check(
    snapshotTextRequests.some((r) => r.aid === 'b1224-bridge-3hop' && r.fid === assetLedgerFile.id),
    'X6a-5: clicking middle Asset Inventory hop snapshot jump opens drawer and fetches f-asset-ledger snapshot',
  )
  await page.keyboard.press('Escape')
  await page.waitForTimeout(200)
  await checkDesktopFit('X6a 3-file bridge')

  // =========================================================================
  // Scenario B + X5/X6 (#116): Never-0-Contradictions + Default Overview & Submit Blocking
  // =========================================================================
  const neverZeroCases = [
    { id: 'b1224-fast-zero', label: 'fast_full_text', blockOverviewAndSubmit: false },
    { id: 'b1224-legacy-zero', label: 'legacy', blockOverviewAndSubmit: false },
    { id: 'b1224-synth-incomplete', label: 'synthesis_incomplete', blockOverviewAndSubmit: true, warnSelector: '[data-synthesis-incomplete-warning]' },
    { id: 'b1224-cross-running', label: 'cross_material=running', blockOverviewAndSubmit: true, warnSelector: '[data-cross-material-incomplete-warning]' },
    { id: 'b1224-cross-incomplete', label: 'cross_material=incomplete', blockOverviewAndSubmit: true, warnSelector: '[data-cross-material-incomplete-warning]' },
  ]

  for (const tc of neverZeroCases) {
    await page.goto(base + '/audits/' + tc.id)
    const tab = page.locator('[data-view-tab="cross"]')
    await tab.waitFor()

    // Check default Overview & [data-submit-for-approval] BEFORE switching tabs (X5/X6 #116)
    if (tc.blockOverviewAndSubmit) {
      await page.locator(tc.warnSelector).waitFor()
      // Give ApprovalSourceCard time to settle its GET /api/approval-source/audit/:id call
      await page.waitForTimeout(250)
      const overviewBodyText = await page.evaluate(() => document.body.innerText)
      const submitLocator = page.locator('[data-submit-for-approval]')
      const submitCount = await submitLocator.count()
      const submitClickable =
        submitCount > 0 && (await submitLocator.first().isVisible()) && !(await submitLocator.first().isDisabled())
      check(
        (await page.locator('[data-no-issues-state]').count()) === 0 &&
          !overviewBodyText.includes('未发现待处理问题（已通过 4 项）') &&
          !overviewBodyText.includes('未发现待处理问题'),
        `X5/X6(${tc.label}): default Overview BEFORE tab switch blocks green 未发现待处理问题 and data-no-issues-state`,
      )
      check(
        !submitClickable,
        `X5/X6(${tc.label}): [data-submit-for-approval] is NOT shown/clickable even when approval-source returns can_submit=true`,
      )
    }

    const tabText = await tab.innerText()
    check(
      !tabText.includes('(0)') && (tabText.includes('未核完') || tabText.includes('核验中')),
      `B(${tc.label}): 跨材料矛盾 tab never displays (0) and shows 未核完/核验中 (got: ${tabText.trim()})`,
    )
    await tab.click()
    const incompletePlaceholder = page.locator('[data-cross-incomplete-empty]')
    await incompletePlaceholder.waitFor()
    const emptyText = await incompletePlaceholder.innerText()
    const bodyText = await page.evaluate(() => document.body.innerText)
    check(
      emptyText.includes('跨材料综合尚未完成') &&
        emptyText.includes('尚不能判断') &&
        !bodyText.includes('本报告未列出跨材料矛盾'),
      `B(${tc.label}): cross tab shows incomplete warning and never 本报告未列出跨材料矛盾`,
    )
    if (tc.id === 'b1224-cross-running' || tc.id === 'b1224-cross-incomplete') {
      const covText = await page.locator('[data-audit-coverage]').innerText()
      const track3Status = await page.locator('[data-coverage-track="cross"]').getAttribute('data-track-status')
      check(
        !covText.includes('核验完成') &&
          (track3Status === 'running' || track3Status === 'incomplete') &&
          (await page.locator('[data-no-issues-state]').count()) === 0,
        `B(${tc.label}): non-terminal cross_material blocks 核验完成 and data-no-issues-state`,
      )
    }
  }
  await checkDesktopFit('B never-0-contradictions + X5/X6')

  // =========================================================================
  // Scenario C: Legacy v4-v6/SHARE Payload Compatibility (Zero Fabricated Counts)
  // =========================================================================
  await page.goto(base + '/audits/b1224-compat-v6')
  await page.locator('[data-coverage-tracks]').waitFor()
  const compatText = await page.locator('[data-audit-coverage]').innerText()
  check(
    (await page.locator('[data-coverage-file-batches]').count()) === 0 &&
      (await page.locator('[data-coverage-cross-material]').count()) === 0 &&
      (await page.locator('[data-cross-details-toggle]').count()) === 0 &&
      compatText.includes('已读原文 3 / 3 份') &&
      compatText.includes('综合结论 4 / 4 项') &&
      !compatText.includes('NaN') &&
      !compatText.includes('undefined') &&
      !compatText.includes('文件批次') &&
      !compatText.includes('跨材料配对'),
    'C1: v6/SHARE payload omitting cross_material & file_batches renders cleanly with zero fabricated counts',
  )
  await page.goto(base + '/audits/b1224-legacy-zero')
  await page.locator('[data-audit-coverage]').waitFor()
  const legacyText = await page.locator('[data-audit-coverage]').innerText()
  check(
    (await page.locator('[data-coverage-tracks]').count()) === 0 &&
      legacyText.includes('历史报告未记录每段的核验结果') &&
      !legacyText.includes('NaN') &&
      !legacyText.includes('undefined'),
    'C2: legacy coverage omits 3-track grid cleanly with zero fabricated counts',
  )
  await checkDesktopFit('C legacy compatibility')

  // =========================================================================
  // Scenario E: Mid-Verifying Manual Cancel (5/13 + pending + 1282/3731),
  // Running vs Final Parity, and Legacy v6 Cancelled Non-Fabrication
  // =========================================================================
  // E1: Running state baseline (TaskProgress from GET /progress)
  await page.goto(base + '/audits/b1224-cancel-mid-running')
  const runningProgressEl = page.locator('[data-task-progress]')
  await runningProgressEl.waitFor()
  await page.waitForFunction(
    () => document.querySelector('[data-task-progress]')?.textContent?.includes('文件批次 5 / 13'),
    null,
    { timeout: 6000 },
  )
  const runningProgressText = await runningProgressEl.innerText()
  const runningCrossTabText = (await page.locator('[data-view-tab="cross"]').innerText()).replace(/\s+/g, ' ').trim()
  check(
    runningProgressText.includes('47%') &&
      runningProgressText.includes('文件批次 5 / 13') &&
      runningProgressText.includes('待跨材料核验') &&
      runningProgressText.includes('1282 / 3731') &&
      runningCrossTabText.includes('跨材料矛盾') &&
      runningCrossTabText.includes('核验中') &&
      !runningCrossTabText.includes('(0)') &&
      (await page.locator('[data-no-issues-state]').count()) === 0 &&
      (await page.locator('[data-submit-for-approval]').count()) === 0,
    'E1: running mid-verifying TaskProgress shows 47%, 文件批次 5 / 13, 待跨材料核验, 1282 / 3731, 跨材料矛盾 (核验中), blocks green pass & submit',
  )

  // E2: Mid-verifying manual cancel final state (AuditReportView -> AuditCoveragePanel -> AuditCoverageTracks)
  await page.goto(base + '/audits/b1224-cancel-mid')
  const cancelCoverageEl = page.locator('[data-audit-coverage]')
  await cancelCoverageEl.waitFor()
  const cancelTracksEl = page.locator('[data-coverage-tracks]')
  await cancelTracksEl.waitFor()
  await page.waitForTimeout(250) // allow ApprovalSourceCard GET /approval-source/audit/b1224-cancel-mid to settle

  const cancelSourceTrack = page.locator('[data-coverage-track="source"]')
  const cancelRulesTrack = page.locator('[data-coverage-track="rules"]')
  const cancelCrossTrack = page.locator('[data-coverage-track="cross"]')
  const cancelSourceText = await cancelSourceTrack.innerText()
  const cancelRulesText = await cancelRulesTrack.innerText()
  const cancelCrossTrackText = await cancelCrossTrack.innerText()
  const cancelCoverageText = await cancelCoverageEl.innerText()
  const cancelOverviewBody = await page.evaluate(() => document.body.innerText)

  check(
    (await cancelTracksEl.isVisible()) &&
      cancelSourceText.includes('文件批次 5 / 13') &&
      (await cancelSourceTrack.locator('[data-coverage-file-batches]').innerText()).includes('文件批次 5 / 13'),
    'E2a: b1224-cancel-mid renders [data-coverage-tracks] cleanly and [data-coverage-track="source"] shows 文件批次 5 / 13',
  )
  check(
    cancelCoverageText.includes('待跨材料核验') &&
      cancelCoverageText.includes('1282 / 3731') &&
      !cancelCoverageText.includes('核验完成') &&
      (await cancelRulesTrack.getAttribute('data-track-status')) === 'incomplete' &&
      cancelRulesText.includes('1282 / 3731') &&
      (await cancelCrossTrack.getAttribute('data-track-status')) === 'incomplete' &&
      cancelCrossTrackText.includes('待跨材料核验') &&
      cancelCrossTrackText.includes('综合结论 0 / 41 项'),
    'E2b: b1224-cancel-mid [data-audit-coverage] shows 待跨材料核验 + 1282 / 3731 matching running parity and never 核验完成',
  )

  const cancelSubmitBtn = page.locator('[data-submit-for-approval]')
  const cancelSubmitClickable =
    (await cancelSubmitBtn.count()) > 0 &&
    (await cancelSubmitBtn.first().isVisible()) &&
    !(await cancelSubmitBtn.first().isDisabled())
  check(
    (await page.locator('[data-no-issues-state]').count()) === 0 &&
      !cancelOverviewBody.includes('未发现待处理问题') &&
      (await page.locator('[data-cross-material-incomplete-warning]').count()) === 1 &&
      !cancelSubmitClickable,
    'E2c: b1224-cancel-mid default Overview blocks [data-no-issues-state], shows cross-material incomplete warning, and blocks [data-submit-for-approval]',
  )

  const cancelCrossTab = page.locator('[data-view-tab="cross"]')
  const cancelCrossTabText = (await cancelCrossTab.innerText()).replace(/\s+/g, ' ').trim()
  check(
    cancelCrossTabText === '跨材料矛盾 (未核完)' && !cancelCrossTabText.includes('(0)'),
    `E2d: b1224-cancel-mid cross tab renders 跨材料矛盾 (未核完) and never (0) (got: ${cancelCrossTabText})`,
  )
  await cancelCrossTab.click()
  await page.locator('[data-cross-incomplete-empty]').waitFor()
  const cancelCrossTabBody = await page.evaluate(() => document.body.innerText)
  check(
    !cancelCrossTabBody.includes('本报告未列出跨材料矛盾'),
    'E2e: b1224-cancel-mid cross tab displays incomplete placeholder and never 本报告未列出跨材料矛盾',
  )
  await checkDesktopFit('E2 mid-verifying manual cancel')

  // E3: Legacy v6 cancelled report (omits file_batches_* and cross_material*) -> zero fabricated labels
  await page.goto(base + '/audits/b1224-cancel-legacy')
  const legacyCancelCoverageEl = page.locator('[data-audit-coverage]')
  await legacyCancelCoverageEl.waitFor()
  await page.locator('[data-coverage-tracks]').waitFor()
  await page.waitForTimeout(250)

  const legacyCancelCoverageText = await legacyCancelCoverageEl.innerText()
  const legacyCancelBodyText = await page.evaluate(() => document.body.innerText)
  const legacyCancelCrossTabText = (await page.locator('[data-view-tab="cross"]').innerText()).replace(/\s+/g, ' ').trim()
  const legacyCancelSubmitBtn = page.locator('[data-submit-for-approval]')
  const legacyCancelSubmitClickable =
    (await legacyCancelSubmitBtn.count()) > 0 &&
    (await legacyCancelSubmitBtn.first().isVisible()) &&
    !(await legacyCancelSubmitBtn.first().isDisabled())
  check(
    (await page.locator('[data-coverage-file-batches]').count()) === 0 &&
      (await page.locator('[data-coverage-cross-material]').count()) === 0 &&
      !legacyCancelCoverageText.includes('文件批次') &&
      !legacyCancelCoverageText.includes('待跨材料核验') &&
      !legacyCancelCoverageText.includes('跨材料配对') &&
      !legacyCancelCoverageText.includes('NaN') &&
      !legacyCancelCoverageText.includes('undefined') &&
      legacyCancelCoverageText.includes('6 / 12') &&
      legacyCancelCrossTabText === '跨材料矛盾 (未核完)' &&
      (await page.locator('[data-no-issues-state]').count()) === 0 &&
      !legacyCancelBodyText.includes('未发现待处理问题') &&
      !legacyCancelSubmitClickable,
    'E3: b1224-cancel-legacy omits file_batches_* & cross_material* with ZERO fabricated 文件批次 or 待跨材料核验 labels and blocks green pass & submit',
  )
  await checkDesktopFit('E3 legacy v6 cancelled')

  // =========================================================================
  // Scenario D + S4: RecordsView -> StorageCleanupDrawer Stale Preview Races & Safe Flow
  // =========================================================================
  await page.goto(base + '/records')
  const triggerBtn = page.locator('[data-storage-cleanup-trigger]')
  await triggerBtn.waitFor()
  check(
    (await triggerBtn.innerText()).includes('存储与清理预览'),
    'D1: RecordsView renders [data-storage-cleanup-trigger] button',
  )
  const recordsCallsBeforeCleanup = recordsListCalls

  await triggerBtn.click()
  const drawerEl = page.locator('[data-storage-cleanup-drawer]')
  await drawerEl.waitFor()
  await page.locator('[data-storage-stats]').waitFor()

  const formalGroup = page.locator('[data-storage-formal-group]')
  const tempGroup = page.locator('[data-storage-temp-group]')
  const policyBar = page.locator('[data-storage-retention-policy]')
  const formalText = await formalGroup.innerText()
  const tempText = await tempGroup.innerText()
  const policyText = await policyBar.innerText()
  check(
    formalText.includes('正式审核报告与记录') &&
      formalText.includes('合同与材料原件快照') &&
      (await formalGroup.locator('input[type="checkbox"]').count()) === 0 &&
      tempText.includes('失败/中断临时审核产物') &&
      tempText.includes('回收站过期记录') &&
      tempText.includes('孤立原件与解析缓存') &&
      (await tempGroup.locator('input[type="checkbox"]').count()) === 3 &&
      policyText.includes('自动清理：已关闭（默认手动预览确认）') &&
      policyText.includes('14 天') &&
      policyText.includes('30 天'),
    'D2: StorageCleanupDrawer separates formal (locked, 0 checkboxes) vs temp (3 checkboxes) and displays auto_cleanup_enabled=false policy badge',
  )

  const previewBtn = page.locator('[data-storage-preview-btn]')
  const executeBtn = page.locator('[data-storage-execute-btn]')
  const trashCheckbox = tempGroup.locator('label.el-checkbox', { hasText: '回收站过期记录' })
  check(await executeBtn.isDisabled(), 'D3: execute button is disabled before preview')

  // --- S4-1: Intercept & hold default 3-category preview -> uncheck trash -> release stale response ---
  previewMode = 'hold-stale-trash'
  await previewBtn.click()
  const holdDeadline = Date.now() + 4000
  while (!heldStaleTrashStarted && Date.now() < holdDeadline) {
    await page.waitForTimeout(25)
  }
  check(heldStaleTrashStarted, 'S4-1a: default 3-category preview request intercepted and held in-flight')

  // Uncheck trash while default preview is still pending!
  await trashCheckbox.click()
  // Release the held stale 3-category preview response
  if (releaseHeldStaleTrash) releaseHeldStaleTrash()
  await page.waitForTimeout(250)
  const drawerTextAfterStale = await drawerEl.innerText()
  check(
    (await page.locator('[data-storage-preview-result]').count()) === 0 &&
      !drawerTextAfterStale.includes('STALE_TRASH') &&
      (await executeBtn.isDisabled()) &&
      executeCalls.length === 0,
    'S4-1b: stale 3-category preview after unchecking trash is discarded, trash does NOT appear, confirm stays disabled, stale preview_key never executed',
  )

  // --- S4-2: Consecutive out-of-order previews -> slower #1 must NOT overwrite faster #2, scope display accurate ---
  previewMode = 'race-out-of-order'
  outOfOrderSeq = 0
  await previewBtn.click()
  const oooDeadline = Date.now() + 4000
  while (!heldOutOfOrderFirstStarted && Date.now() < oooDeadline) {
    await page.waitForTimeout(25)
  }
  check(heldOutOfOrderFirstStarted, 'S4-2a: first preview held for out-of-order race')

  // Change older_than_days to trigger a distinct newer preview (#2) that resolves immediately
  const daysInput = page.locator('[data-storage-older-than-days] input')
  await daysInput.fill('45')
  await daysInput.press('Enter')
  await previewBtn.click()
  await page.locator('[data-storage-preview-result]').waitFor()
  // Release slower stale #1 AFTER #2 has rendered
  if (releaseOutOfOrderFirst) releaseOutOfOrderFirst()
  await page.waitForTimeout(250)
  const raceResultText = await page.locator('[data-storage-preview-result]').innerText()
  const scopeEl = page.locator('[data-storage-preview-scope]')
  const scopeText = await scopeEl.innerText()
  check(
    raceResultText.includes('FRESH_RACE_2') &&
      !raceResultText.includes('STALE_RACE_1') &&
      (await scopeEl.locator('[data-preview-scope-category="temp_artifacts"]').count()) === 1 &&
      (await scopeEl.locator('[data-preview-scope-category="orphan_blobs"]').count()) === 1 &&
      (await scopeEl.locator('[data-preview-scope-category="trash"]').count()) === 0 &&
      scopeText.includes('45 天') &&
      !(await executeBtn.isDisabled()),
    'S4-2b: out-of-order stale preview #1 does NOT overwrite fresh preview #2, and [data-storage-preview-scope] displays exact scope (no trash, 45 天)',
  )

  // --- S4-3: Category change invalidation immediately clears preview & disables confirm ---
  await trashCheckbox.click() // re-check trash
  await page.waitForTimeout(100)
  check(
    (await page.locator('[data-storage-preview-result]').count()) === 0 &&
      (await executeBtn.isDisabled()),
    'S4-3: toggling category immediately invalidates preview and disables confirm button',
  )

  // Clear older_than_days back to default, fetch a valid preview, then verify close/reopen invalidation
  await daysInput.fill('')
  await daysInput.press('Enter')
  previewMode = 'valid'
  await previewBtn.click()
  await page.locator('[data-storage-preview-result]').waitFor()
  check(!(await executeBtn.isDisabled()), 'S4-4a: fresh preview enables confirm before close/reopen test')

  await page.keyboard.press('Escape')
  await page.waitForTimeout(300)
  await triggerBtn.click()
  await drawerEl.waitFor()
  await page.locator('[data-storage-stats]').waitFor()
  check(
    (await page.locator('[data-storage-preview-result]').count()) === 0 &&
      (await executeBtn.isDisabled()),
    'S4-4b: closing and reopening drawer invalidates prior preview and disables confirm button',
  )

  // --- D4: Zero-reclaimable preview -> execute button stays disabled; all 4 protection reasons visible ---
  previewMode = 'zero'
  await previewBtn.click()
  const previewResult = page.locator('[data-storage-preview-result]')
  await previewResult.waitFor()
  const zeroPreviewText = await previewResult.innerText()
  check(
    zeroPreviewText.includes('可清理 0 项') &&
      zeroPreviewText.includes('受保护跳过 4 项') &&
      zeroPreviewText.includes('在途任务') &&
      zeroPreviewText.includes('审批锁定') &&
      zeroPreviewText.includes('仍被引用') &&
      zeroPreviewText.includes('保留策略') &&
      (await executeBtn.isDisabled()),
    'D4: zero-reclaimable preview lists all 4 protection reasons (in_flight/approval_locked/referenced/retention_policy) and keeps execute disabled',
  )

  // --- D5 + D6: Real reclaimable preview -> trigger 409 expired-preview -> warning + disabled ---
  previewMode = 'valid'
  nextExecuteShouldReturn409 = true
  await previewBtn.click()
  await page.waitForFunction(
    () => document.querySelector('[data-storage-preview-result]')?.textContent?.includes('可清理 3 项'),
  )
  check(
    (await page.locator('[data-cleanup-item-status="reclaimable"]').count()) === 3 &&
      (await page.locator('[data-cleanup-item-status="protected"]').count()) === 4 &&
      !(await executeBtn.isDisabled()),
    'D5: reclaimable preview renders 3 reclaimable + 4 protected items and enables execute button',
  )

  await executeBtn.click()
  const confirmBtn409 = page.locator('.el-message-box__btns .el-button--primary')
  await confirmBtn409.waitFor()
  await confirmBtn409.click()

  const previewErrorEl = page.locator('[data-storage-preview-error]')
  await previewErrorEl.waitFor()
  const err409Text = await previewErrorEl.innerText()
  check(
    err409Text.includes('预览凭证已过期') &&
      err409Text.includes('重新点击「预览可清理项」') &&
      (await executeBtn.isDisabled()),
    'D6: 409 expired-preview shows re-preview recovery warning and disables execute button',
  )

  // --- D7 + D8: Re-preview recovery + valid execute with Idempotency-Key + stats & records refresh ---
  const statsCallsBeforeExec = storageStatsCalls
  await previewBtn.click()
  await page.waitForFunction(() => {
    const btn = document.querySelector('[data-storage-execute-btn]')
    return btn && !btn.hasAttribute('disabled') && !btn.classList.contains('is-disabled')
  })
  check(
    (await page.locator('[data-storage-preview-error]').count()) === 0,
    'D7: re-preview clears 409 error and re-enables execute button',
  )

  await executeBtn.click()
  const confirmBtnOk = page.locator('.el-message-box__btns .el-button--primary')
  await confirmBtnOk.waitFor()
  await confirmBtnOk.click()

  const execResultEl = page.locator('[data-storage-execute-result]')
  await execResultEl.waitFor()
  const execResultText = await execResultEl.innerText()
  await page.waitForFunction(
    () => document.querySelector('[data-storage-stats]')?.textContent?.includes('当前可回收 0 B'),
    null,
    { timeout: 6000 },
  )
  const lastExecCall = executeCalls[executeCalls.length - 1]
  check(
    execResultText.includes('清理完成') &&
      execResultText.includes('删除 3 项') &&
      execResultText.includes('保护跳过 4 项') &&
      executeCalls.every((c) => c.body?.preview_key !== 'pk-stale-trash-MUST-NEVER-EXECUTE' && c.body?.preview_key !== 'pk-out-of-order-STALE-1') &&
      Boolean(lastExecCall && typeof lastExecCall.idemKey === 'string' && lastExecCall.idemKey.length >= 8) &&
      Boolean(lastExecCall && typeof lastExecCall.body?.preview_key === 'string' && lastExecCall.body.preview_key.startsWith('pk-valid-')) &&
      storageStatsCalls > statsCallsBeforeExec &&
      recordsListCalls > recordsCallsBeforeCleanup,
    'D8: valid execute sends Idempotency-Key + fresh preview_key (never stale keys), displays success result, refreshes storage stats and RecordsView list',
  )
  await checkDesktopFit('D storage cleanup drawer')

  // Final runtime cleanliness assertions
  check(pageErrors.length === 0, `zero uncaught page errors (got: ${pageErrors.join('; ')})`)
  check(consoleErrors.length === 0, `zero unexpected console errors (got: ${consoleErrors.join('; ')})`)
  check(unexpectedWrites.length === 0, `zero unexpected write calls (got: ${unexpectedWrites.join('; ')})`)

  return checks
}

const isDirectRun =
  process.argv[1] &&
  pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url

if (isDirectRun) {
  runPC('BATCH-1224', testBatch1224).catch((err) => {
    console.error('FAIL:', err)
    process.exit(1)
  })
}
