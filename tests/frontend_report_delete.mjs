// Synthetic PC browser regression tests for ENGINE-1223-FE (report delete & records compatibility).
// Pure mocked /api/** on 1440x900 desktop; zero dependency on live backend, DB, models, or real files.
//
// Usage:
//   node tests/frontend_report_delete.mjs

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

const APPROVAL_SOFT_DELETE_NOTICE =
  '移入回收站后可在记录管理恢复；审批链与已签快照永久保留，且不可彻底清理'

export default async function testReportDelete(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const deleteCalls = []
  const restoreCalls = []
  const purgeCalls = []
  const now = '2026-12-23T08:00:00Z'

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
      // Ignore Chromium's expected network log for our 3 intentional 409 Conflict test cases
      if (/status of 409 \(Conflict\)/.test(text)) return
      consoleErrors.push(text)
    }
  })

  await page.addInitScript(() => {
    sessionStorage.setItem('ai_audit_session_token', 'synthetic-report-delete-token')
  })

  const user = {
    id: 'qa-del-user',
    role: 'user',
    username: 'qa_del',
    display_name: '合成报告删除验收员',
    status: 'active',
    workspace_mode: 'shared',
  }

  const model = {
    id: 'del-model-1',
    name: '合成模型',
    enabled: true,
    is_default_audit: true,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-del-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 1,
    max_concurrency: 2,
    supports_json_mode: true,
    temperature: 0,
  }

  const baseFile = {
    id: 'file-del-1',
    snapshot_file_id: 'file-del-1',
    material_id: 'file-del-1',
    name: '合成验收交付件.pdf',
    display_filename: '合成验收交付件.pdf',
    parse_status: 'parsed',
    char_count: 1200,
    pages: 2,
    purpose: 'delivery',
  }

  const basePoint = {
    id: 'pt-del-1',
    version_id: 'ver-del-1',
    code: 'G-01',
    title: '合成必审项',
    category: '通用',
    rule_type: 'mandatory',
    severity: 'major',
    standard: '材料须齐全',
    contract_basis: '',
    requires_contract_basis: false,
    suggestion: '补齐材料',
  }

  const approvals = [
    {
      id: 'app-approved-list',
      project_id: 'proj-1',
      project_name: '合成维保项目甲',
      title: '已签批终态报告',
      source_kind: 'audit',
      source_id: 'aud-del-approved',
      scope_stage: 'post_signature',
      status: 'approved',
      version: 1,
      can_decide: false,
      can_withdraw: false,
      can_resubmit: false,
    },
    {
      id: 'app-pending-approval',
      project_id: 'proj-1',
      project_name: '合成维保项目甲',
      title: '待审批禁止删除报告',
      source_kind: 'audit',
      source_id: 'aud-pending-approval',
      scope_stage: 'standard',
      status: 'pending_approval',
      version: 1,
      assignee_name: '合成经理',
      can_decide: false,
      can_withdraw: true,
      can_resubmit: false,
    },
    {
      id: 'app-pending-assign',
      project_id: 'proj-1',
      project_name: '合成维保项目甲',
      title: '待分派禁止删除报告',
      source_kind: 'audit',
      source_id: 'aud-pending-assign',
      scope_stage: 'standard',
      status: 'pending_assignment',
      version: 1,
      can_decide: false,
      can_withdraw: true,
      can_resubmit: false,
    },
    {
      id: 'app-rec-audit-approved',
      project_id: 'proj-1',
      project_name: '合成维保项目乙',
      title: '记录页已签批可软删报告',
      source_kind: 'audit',
      source_id: 'aud-rec-approved',
      scope_stage: 'post_signature',
      status: 'approved',
      version: 1,
      can_decide: false,
      can_withdraw: false,
      can_resubmit: false,
    },
    {
      id: 'app-doc-approved',
      project_id: 'proj-1',
      project_name: '合成维保项目乙',
      title: '已送审单文档记录',
      source_kind: 'document',
      source_id: 'op-doc-approved',
      scope_stage: 'standard',
      status: 'approved',
      version: 1,
      can_decide: false,
      can_withdraw: false,
      can_resubmit: false,
    },
  ]

  function makeAuditRecord(overrides) {
    return {
      id: overrides.id,
      type: overrides.type || 'audit',
      mode: overrides.type || 'audit',
      title: overrides.title,
      status: overrides.status || 'completed',
      created_at: now,
      updated_at: now,
      deleted_at: overrides.deleted_at ?? null,
      actor: { id: user.id, username: user.username, display_name: user.display_name },
      audit_id: overrides.audit_id,
      material_count: 1,
      contract_count: 0,
      coverage_state: 'complete',
      rule_review_state: 'complete',
      summary: { total: 1, pass: 1, fail: 0, missing: 0, doubt: 0, incomplete: 0 },
      ...overrides,
    }
  }

  // Mutable synthetic store for /api/records
  const recordsStore = [
    // Active audit records for /reports and /records
    makeAuditRecord({
      id: 'op-del-plain',
      audit_id: 'aud-del-plain',
      title: '列表普通可删终态报告',
      can_delete: true,
    }),
    makeAuditRecord({
      id: 'op-del-approved',
      audit_id: 'aud-del-approved',
      title: '列表已签批终态可删报告',
      has_approval: true,
      can_delete: true,
    }),
    makeAuditRecord({
      id: 'op-legacy-no-flag',
      audit_id: 'aud-legacy-no-flag',
      type: 'reaudit',
      title: '列表旧版缺字段报告',
      // intentionally omit can_delete and delete_block_reason
    }),
    makeAuditRecord({
      id: 'op-perm-blocked',
      audit_id: 'aud-perm-blocked',
      title: '列表权限禁止删除报告',
      can_delete: false,
      delete_block_reason: '仅创建人或系统管理员可删除该报告',
    }),
    makeAuditRecord({
      id: 'op-pending-approval',
      audit_id: 'aud-pending-approval',
      title: '列表待审批不可删报告',
      has_approval: true,
      can_delete: false,
      delete_block_reason: '待审批报告不可删除',
    }),
    makeAuditRecord({
      id: 'op-pending-assign-override',
      audit_id: 'aud-pending-assign',
      title: '列表待分派客户端兜底报告',
      has_approval: true,
      // Stale/malformed true must still be blocked by client open-approval guard
      can_delete: true,
    }),
    makeAuditRecord({
      id: 'op-running',
      audit_id: 'aud-running',
      title: '列表运行中不可删报告',
      status: 'running',
      can_delete: false,
      delete_block_reason: '任务执行中不可删除',
    }),
    makeAuditRecord({
      id: 'op-queued-override',
      audit_id: 'aud-queued-override',
      title: '列表排队中客户端兜底报告',
      status: 'queued',
      // Stale/malformed true must still be blocked by client active-status guard
      can_delete: true,
    }),
    makeAuditRecord({
      id: 'op-conflict-list',
      audit_id: 'aud-conflict-list',
      title: '列表409并发冲突报告',
      can_delete: true,
    }),
    // Extra records for /records scenarios
    makeAuditRecord({
      id: 'op-rec-audit-approved',
      audit_id: 'aud-rec-approved',
      title: '记录页已签批终态可软删报告',
      has_approval: true,
      can_delete: true,
    }),
    makeAuditRecord({
      id: 'op-rec-detail-409',
      audit_id: 'aud-rec-detail-409',
      type: 'retry',
      title: '记录详情409刷新报告',
      can_delete: true,
    }),
    {
      id: 'op-doc-approved',
      type: 'doc_review',
      title: '记录页已送审单文档',
      status: 'completed',
      created_at: now,
      updated_at: now,
      deleted_at: null,
      has_approval: true,
      actor: { id: user.id, username: user.username, display_name: user.display_name },
    },
    {
      id: 'op-doc-plain',
      type: 'doc_review',
      title: '记录页未送审单文档',
      status: 'completed',
      created_at: now,
      updated_at: now,
      deleted_at: null,
      has_approval: false,
      actor: { id: user.id, username: user.username, display_name: user.display_name },
    },
    {
      id: 'op-change-retained',
      type: 'change',
      title: '角色授权留痕记录',
      status: 'completed',
      created_at: now,
      updated_at: now,
      deleted_at: null,
      retention_reason: '角色授权和项目经理指派记录须保留',
      actor: { id: user.id, username: user.username, display_name: user.display_name },
    },
    // Trash pre-seeded retained record
    {
      id: 'op-trash-retained',
      type: 'contract_rules',
      title: '回收站审计留痕记录',
      status: 'completed',
      created_at: now,
      updated_at: now,
      deleted_at: now,
      retention_reason: '合同规则留痕记录不可彻底清理',
      actor: { id: user.id, username: user.username, display_name: user.display_name },
    },
  ]

  // Scenario 4 empty-page dataset (activated when emptyPageMode = true; DEFAULT_LIST_PAGE_SIZE = 30)
  let emptyPageMode = false
  const emptyPageStore = [
    ...Array.from({ length: 30 }, (_, i) =>
      makeAuditRecord({
        id: `op-p1-${i + 1}`,
        audit_id: `aud-p1-${i + 1}`,
        title: `第一页留存报告-${i + 1}`,
        can_delete: false,
      }),
    ),
    makeAuditRecord({
      id: 'op-p2-last',
      audit_id: 'aud-p2-last',
      title: '第二页最后一条可删报告',
      can_delete: true,
    }),
  ]

  // Audit detail store for /audits/:id scenarios
  function makeAuditDetail(overrides) {
    return {
      id: overrides.id,
      title: overrides.title,
      mode: overrides.mode || 'audit',
      review_stage: overrides.review_stage || 'standard',
      notes: '',
      status: overrides.status || 'completed',
      operation_id: overrides.operation_id,
      parent_audit_id: '',
      parent_audit: null,
      source_upload_operations: [],
      child_audits: [],
      created_at: now,
      finished_at: now,
      auto_submit: false,
      model,
      materials: [baseFile],
      contracts: [],
      rule_versions: [
        { version_id: 'ver-del-1', id: 'ver-del-1', tag_id: 'global', tag_name: '通用', name: '合成规则 v1', status: 'published', is_global: true },
      ],
      points: [basePoint],
      summary: { total: 1, pass: 1, fail: 0, missing: 0, doubt: 0, incomplete: 0 },
      results: [
        {
          ...basePoint,
          point_id: basePoint.id,
          verdict: 'pass',
          method: 'ai',
          reason: '核对无异常',
          suggestion: '',
          citations: [],
        },
      ],
      cross_findings: [],
      non_contract_items: [],
      coverage: {
        state: 'complete',
        total_segments: 2,
        reviewed_segments: 2,
        total_files: 1,
        reviewed_files: 1,
        files: [{ id: baseFile.id, name: baseFile.name, contract: false, status: 'complete', total_segments: 2, reviewed_segments: 2 }],
        rule_review: {
          state: 'complete',
          review_unit: 'group',
          total_groups: 1,
          total_units: 2,
          total_points: 1,
          completed_points: 1,
          checked_pairs: 1,
          total_pairs: 1,
          synthesized_points: 1,
          synthesis_state: 'complete',
        },
      },
      ...overrides,
    }
  }

  const auditDetails = {
    'aud-detail-legacy': makeAuditDetail({
      id: 'aud-detail-legacy',
      operation_id: 'op-detail-legacy',
      title: '详情旧版无can_delete报告',
      // omit can_delete and delete_block_reason
    }),
    'aud-detail-blocked': makeAuditDetail({
      id: 'aud-detail-blocked',
      operation_id: 'op-detail-blocked',
      title: '详情待分派不可删报告',
      can_delete: false,
      delete_block_reason: '待分派审批单不可删除',
    }),
    'aud-detail-conflict': makeAuditDetail({
      id: 'aud-detail-conflict',
      operation_id: 'op-detail-conflict',
      title: '详情409并发刷新报告',
      can_delete: true,
    }),
    'aud-detail-approved': makeAuditDetail({
      id: 'aud-detail-approved',
      operation_id: 'op-detail-approved',
      title: '详情已签批终态可删报告',
      can_delete: true,
    }),
  }

  const approvalSourceByAudit = {
    'aud-detail-legacy': { has_approval: false, approval: null, project_id: '', can_submit: false },
    'aud-detail-blocked': {
      has_approval: true,
      approval: {
        id: 'app-detail-blocked',
        project_id: 'proj-1',
        project_name: '合成项目',
        title: '详情待分派不可删报告',
        source_kind: 'audit',
        source_id: 'aud-detail-blocked',
        scope_stage: 'standard',
        status: 'pending_assignment',
        version: 1,
        can_decide: false,
        can_withdraw: true,
        can_resubmit: false,
      },
      project_id: 'proj-1',
      can_submit: false,
    },
    'aud-detail-conflict': { has_approval: false, approval: null, project_id: '', can_submit: false },
    'aud-detail-approved': {
      has_approval: true,
      approval: {
        id: 'app-detail-approved',
        project_id: 'proj-1',
        project_name: '合成项目',
        title: '详情已签批终态可删报告',
        source_kind: 'audit',
        source_id: 'aud-detail-approved',
        scope_stage: 'post_signature',
        status: 'approved',
        version: 1,
        can_decide: false,
        can_withdraw: false,
        can_resubmit: false,
      },
      project_id: 'proj-1',
      can_submit: false,
    },
  }

  // Slow DELETE gate controls for duplicate-click tests
  let holdDeleteOpId = ''
  let releaseHoldDelete = null
  let holdDeleteStartedResolve = null
  let holdDeleteStartedPromise = null

  function armHoldDelete(opId) {
    holdDeleteOpId = opId
    releaseHoldDelete = null
    holdDeleteStartedPromise = new Promise((resolve) => {
      holdDeleteStartedResolve = resolve
    })
  }

  await page.route(base + '/api/**', async (route) => {
    const req = route.request()
    const method = req.method()
    const url = new URL(req.url())
    const apiPath = url.pathname.split('/api/')[1] || ''
    const ok = (data) => route.fulfill({ json: { code: 0, data } })
    const list = (items, pageNum = 1, pageSize = 100, totalCount = items.length) =>
      ok({ items, total: totalCount, page: pageNum, page_size: pageSize })

    if (method === 'GET') {
      if (apiPath === 'auth/me') return ok(user)
      if (apiPath === 'auth/config') return ok({ auth_mode: 'local', ad_enabled: false })
      if (apiPath === 'models') return list([model])
      if (apiPath === 'tags') return list([])
      if (apiPath === 'operations') return list([])
      if (apiPath === 'approval-projects') return list([{ id: 'proj-1', name: '合成维保项目甲', formal: true }])
      if (apiPath === 'approvals') return list(approvals)
      if (apiPath.startsWith('approval-source/audit/')) {
        const sid = decodeURIComponent(apiPath.slice('approval-source/audit/'.length))
        return ok(approvalSourceByAudit[sid] || { has_approval: false, approval: null, project_id: '', can_submit: false })
      }
      if (/^audits\/[^/]+\/lineage$/.test(apiPath)) return ok([])
      if (/^audits\/[^/]+$/.test(apiPath)) {
        const aid = decodeURIComponent(apiPath.slice('audits/'.length))
        if (auditDetails[aid]) return ok(auditDetails[aid])
        return route.fulfill({ status: 404, json: { code: 'not_found', message: '报告不存在' } })
      }
      if (apiPath === 'records') {
        const view = url.searchParams.get('view') || 'all'
        const deleted = url.searchParams.get('deleted') === 'true'
        const pageNum = Math.max(1, Number(url.searchParams.get('page') || '1'))
        const pageSize = Math.max(1, Number(url.searchParams.get('page_size') || '20'))
        const pool = emptyPageMode && view === 'audit' && !deleted ? emptyPageStore : recordsStore
        const filtered = pool.filter((r) => {
          const isDel = Boolean(r.deleted_at)
          if (isDel !== deleted) return false
          if (view === 'audit' && !['audit', 'reaudit', 'retry'].includes(r.type)) return false
          return true
        })
        const start = (pageNum - 1) * pageSize
        const slice = filtered.slice(start, start + pageSize)
        return list(slice, pageNum, pageSize, filtered.length)
      }
      if (/^records\/[^/]+$/.test(apiPath)) {
        const id = decodeURIComponent(apiPath.slice('records/'.length))
        const found = recordsStore.find((r) => r.id === id)
        if (!found) {
          return route.fulfill({ status: 404, json: { code: 'not_found', message: '记录不存在' } })
        }
        return ok({ ...found, related_audits: [], source_upload_operations: [], child_audits: [] })
      }
      return ok({})
    }

    // Write endpoints
    const deleteMatch = apiPath.match(/^records\/([^/]+)$/)
    if (method === 'DELETE' && deleteMatch) {
      const opId = decodeURIComponent(deleteMatch[1])
      deleteCalls.push(opId)

      if (holdDeleteOpId === opId) {
        holdDeleteStartedResolve?.()
        await new Promise((resolve) => {
          releaseHoldDelete = resolve
        })
        holdDeleteOpId = ''
      }

      if (opId === 'op-conflict-list') {
        const rec = recordsStore.find((r) => r.id === opId)
        if (rec) {
          rec.can_delete = false
          rec.delete_block_reason = '该报告刚提交审批，当前不可删除'
        }
        return route.fulfill({
          status: 409,
          json: { code: 'conflict', message: '该报告刚提交审批，当前不可删除' },
        })
      }

      if (opId === 'op-rec-detail-409') {
        const rec = recordsStore.find((r) => r.id === opId)
        if (rec) {
          rec.can_delete = false
          rec.delete_block_reason = '记录已进入审批流程，不可删除'
        }
        return route.fulfill({
          status: 409,
          json: { code: 'conflict', message: '记录已进入审批流程，不可删除' },
        })
      }

      if (opId === 'op-detail-conflict') {
        auditDetails['aud-detail-conflict'].can_delete = false
        auditDetails['aud-detail-conflict'].delete_block_reason = '状态已变更为待审批，不可删除'
        approvalSourceByAudit['aud-detail-conflict'] = {
          has_approval: true,
          approval: {
            id: 'app-detail-conflict-now',
            project_id: 'proj-1',
            project_name: '合成项目',
            title: '详情409并发刷新报告',
            source_kind: 'audit',
            source_id: 'aud-detail-conflict',
            scope_stage: 'standard',
            status: 'pending_approval',
            version: 1,
            can_decide: false,
            can_withdraw: true,
            can_resubmit: false,
          },
          project_id: 'proj-1',
          can_submit: false,
        }
        return route.fulfill({
          status: 409,
          json: { code: 'conflict', message: '状态已变更为待审批，不可删除' },
        })
      }

      if (opId === 'op-p2-last') {
        const idx = emptyPageStore.findIndex((r) => r.id === opId)
        if (idx >= 0) emptyPageStore[idx].deleted_at = now
        return ok({ deleted: true })
      }

      const rec = recordsStore.find((r) => r.id === opId)
      if (rec) rec.deleted_at = now
      return ok({ deleted: true })
    }

    const restoreMatch = apiPath.match(/^records\/([^/]+)\/restore$/)
    if (method === 'POST' && restoreMatch) {
      const opId = decodeURIComponent(restoreMatch[1])
      restoreCalls.push(opId)
      const rec = recordsStore.find((r) => r.id === opId)
      if (rec) rec.deleted_at = null
      return ok({ restored: true })
    }

    const purgeMatch = apiPath.match(/^records\/([^/]+)\/purge$/)
    if (method === 'DELETE' && purgeMatch) {
      const opId = decodeURIComponent(purgeMatch[1])
      purgeCalls.push(opId)
      return route.fulfill({
        status: 409,
        json: { code: 'conflict', message: '不应触发受保护记录彻底清理' },
      })
    }

    unexpectedWrites.push(`${method} ${apiPath}`)
    return route.fulfill({ status: 403, json: { code: 'forbidden', message: 'unexpected write' } })
  })

  // Helper to get active visible confirm dialog
  const confirmBox = () => page.locator('.el-message-box:visible').last()

  // =========================================================================
  // S1 & S2: AuditReportsListView (/reports) — visibility, confirm, duplicate click, approved notice
  // =========================================================================
  await page.goto(base + '/reports')
  const reportRow = (name) => page.locator('.el-table__row').filter({ hasText: name }).first()
  await reportRow('列表普通可删终态报告').waitFor()

  check(
    (await reportRow('列表普通可删终态报告').locator('[data-report-row-delete]').count()) === 1,
    'S1 (/reports): can_delete=true terminal report shows executable delete button',
  )
  check(
    (await reportRow('列表已签批终态可删报告').locator('[data-report-row-delete]').count()) === 1,
    'S1 (/reports): approved terminal report with can_delete=true shows executable delete button',
  )
  check(
    (await reportRow('列表旧版缺字段报告').locator('[data-report-row-delete]').count()) === 0 &&
      (await reportRow('列表旧版缺字段报告').locator('[data-report-delete-blocked]').count()) === 0,
    'S1 (/reports): legacy row missing can_delete hides delete button and shows no spurious block hint',
  )
  const permBlocked = reportRow('列表权限禁止删除报告').locator('[data-report-delete-blocked]')
  check(
    (await reportRow('列表权限禁止删除报告').locator('[data-report-row-delete]').count()) === 0 &&
      (await permBlocked.count()) === 1 &&
      (await permBlocked.getAttribute('title')) === '仅创建人或系统管理员可删除该报告',
    'S1 (/reports): permission-blocked row hides delete button and exposes delete_block_reason',
  )
  const pendingApprovalBlocked = reportRow('列表待审批不可删报告').locator('[data-report-delete-blocked]')
  check(
    (await reportRow('列表待审批不可删报告').locator('[data-report-row-delete]').count()) === 0 &&
      (await pendingApprovalBlocked.count()) === 1 &&
      (await pendingApprovalBlocked.getAttribute('title')) === '待审批报告不可删除',
    'S1 (/reports): pending_approval row hides delete button and shows block reason',
  )
  check(
    (await reportRow('列表待分派客户端兜底报告').locator('[data-report-row-delete]').count()) === 0 &&
      (await reportRow('列表待分派客户端兜底报告').locator('[data-report-delete-blocked]').count()) === 1,
    'S1 (/reports): pending_assignment row blocked by client guard even if stale can_delete=true',
  )
  check(
    (await reportRow('列表运行中不可删报告').locator('[data-report-row-delete]').count()) === 0 &&
      (await reportRow('列表运行中不可删报告').locator('[data-report-delete-blocked]').getAttribute('title')) ===
        '任务执行中不可删除',
    'S1 (/reports): running report hides delete button and displays delete_block_reason',
  )
  check(
    (await reportRow('列表排队中客户端兜底报告').locator('[data-report-row-delete]').count()) === 0 &&
      (await reportRow('列表排队中客户端兜底报告').locator('[data-report-delete-blocked]').count()) === 1,
    'S1 (/reports): queued report blocked by client guard even if stale can_delete=true',
  )
  await checkDesktopFit('S1 /reports')

  // Cancel confirmation must not send DELETE
  await reportRow('列表普通可删终态报告').locator('[data-report-row-delete]').click()
  await confirmBox().waitFor()
  const plainConfirmText = await confirmBox().innerText()
  check(
    plainConfirmText.includes('列表普通可删终态报告') && !plainConfirmText.includes('审批链与已签快照永久保留'),
    'S2 (/reports): normal report confirm dialog shows title without approval-history notice',
  )
  await confirmBox().getByRole('button', { name: '取消' }).click()
  await confirmBox().waitFor({ state: 'hidden' })
  check(deleteCalls.length === 0, 'S2 (/reports): cancelling confirm sends zero DELETE requests')

  // Confirm delete on plain report with slow response to verify duplicate-click protection
  armHoldDelete('op-del-plain')
  await reportRow('列表普通可删终态报告').locator('[data-report-row-delete]').click()
  await confirmBox().waitFor()
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await holdDeleteStartedPromise
  const plainBtn = reportRow('列表普通可删终态报告').locator('[data-report-row-delete]')
  const otherBtn = reportRow('列表已签批终态可删报告').locator('[data-report-row-delete]')
  check(
    (await plainBtn.isDisabled()) && (await otherBtn.isDisabled()),
    'S2 (/reports): delete buttons disabled while DELETE request is in flight',
  )
  // Force-click disabled button to verify handler guard as well
  await plainBtn.click({ force: true })
  check(
    deleteCalls.filter((id) => id === 'op-del-plain').length === 1,
    'S2 (/reports): duplicate click during in-flight DELETE does not fire a second request',
  )
  releaseHoldDelete()
  await page.locator('.el-table__row').filter({ hasText: '列表普通可删终态报告' }).waitFor({ state: 'detached' })
  check(
    deleteCalls.includes('op-del-plain'),
    'S2 (/reports): confirmed delete removes row and refreshes list',
  )

  // Approved terminal report delete confirm notice
  await reportRow('列表已签批终态可删报告').locator('[data-report-row-delete]').click()
  await confirmBox().waitFor()
  const approvedConfirmText = await confirmBox().innerText()
  check(
    approvedConfirmText.includes(APPROVAL_SOFT_DELETE_NOTICE),
    'S2 (/reports): approved terminal report confirm dialog shows required approval-history retention notice',
  )
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await page.locator('.el-table__row').filter({ hasText: '列表已签批终态可删报告' }).waitFor({ state: 'detached' })
  check(
    deleteCalls.includes('op-del-approved'),
    'S2 (/reports): approved terminal report soft-deleted via operation_id and removed from list',
  )

  // =========================================================================
  // S3: AuditReportsListView — 409 conflict displays server message & refreshes
  // =========================================================================
  await reportRow('列表409并发冲突报告').locator('[data-report-row-delete]').click()
  await confirmBox().waitFor()
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await reportRow('列表409并发冲突报告').locator('[data-report-delete-blocked]').waitFor()
  const conflictToast = await page.locator('.el-message').last().innerText()
  check(
    conflictToast.includes('该报告刚提交审批，当前不可删除') &&
      (await reportRow('列表409并发冲突报告').locator('[data-report-row-delete]').count()) === 0 &&
      (await reportRow('列表409并发冲突报告').locator('[data-report-delete-blocked]').getAttribute('title')) ===
        '该报告刚提交审批，当前不可删除',
    'S3 (/reports): 409 shows server error and auto-refreshes row to blocked state',
  )

  // =========================================================================
  // S4: AuditReportsListView — empty page fallback (page=2 -> page=1)
  // =========================================================================
  emptyPageMode = true
  await page.goto(base + '/reports?page=2')
  await reportRow('第二页最后一条可删报告').waitFor()
  check(
    new URL(page.url()).searchParams.get('page') === '2' &&
      (await page.locator('.el-table__row').count()) === 1,
    'S4 (/reports): page 2 renders exactly 1 last row before deletion',
  )
  await reportRow('第二页最后一条可删报告').locator('[data-report-row-delete]').click()
  await confirmBox().waitFor()
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await reportRow('第一页留存报告-1').waitFor()
  const afterFallbackUrl = new URL(page.url())
  check(
    afterFallbackUrl.pathname === '/reports' &&
      !afterFallbackUrl.searchParams.get('page') &&
      (await page.locator('.el-table__row').count()) === 30,
    'S4 (/reports): deleting last item on page 2 falls back to page 1 and loads page 1 rows',
  )
  emptyPageMode = false

  // =========================================================================
  // S5: AuditReportView (/audits/:id) — legacy hide, block reason, 409 refresh, approved delete & redirect
  // =========================================================================
  await page.goto(base + '/audits/aud-detail-legacy')
  await page.locator('h1', { hasText: '详情旧版无can_delete报告' }).waitFor()
  check(
    (await page.locator('[data-report-detail-delete]').count()) === 0 &&
      (await page.locator('[data-report-delete-blocked]').count()) === 0,
    'S5 (/audits/:id): legacy detail missing can_delete hides delete button and shows no block hint',
  )
  await checkDesktopFit('S5 legacy detail')

  await page.goto(base + '/audits/aud-detail-blocked')
  await page.locator('h1', { hasText: '详情待分派不可删报告' }).waitFor()
  const detailBlocked = page.locator('[data-report-delete-blocked]')
  await detailBlocked.waitFor()
  check(
    (await page.locator('[data-report-detail-delete]').count()) === 0 &&
      (await detailBlocked.innerText()).includes('待分派审批单不可删除'),
    'S5 (/audits/:id): blocked detail hides delete button and shows delete_block_reason',
  )
  await checkDesktopFit('S5 blocked detail')

  // Detail 409 conflict -> warning + auto-refresh detail
  await page.goto(base + '/audits/aud-detail-conflict')
  await page.locator('[data-report-detail-delete]').waitFor()
  await page.locator('[data-report-detail-delete]').click()
  await confirmBox().waitFor()
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await page.locator('[data-report-delete-blocked]').waitFor()
  const detail409Msg = await page.locator('.el-message').last().innerText()
  check(
    detail409Msg.includes('状态已变更为待审批，不可删除') &&
      (await page.locator('[data-report-detail-delete]').count()) === 0 &&
      (await page.locator('[data-report-delete-blocked]').innerText()).includes('状态已变更为待审批，不可删除') &&
      new URL(page.url()).pathname === '/audits/aud-detail-conflict',
    'S5 (/audits/:id): 409 shows server error, refreshes detail, updates to blocked state, and stays on page',
  )

  // Detail approved terminal delete -> required notice + duplicate-click guard + redirect to /reports
  await page.goto(base + '/audits/aud-detail-approved')
  await page.locator('[data-report-detail-delete]').waitFor()
  // Wait for ApprovalSourceCard to load approved status before clicking delete
  await page.getByText('已批准送签').first().waitFor()
  await checkDesktopFit('S5 approved detail')

  armHoldDelete('op-detail-approved')
  await page.locator('[data-report-detail-delete]').click()
  await confirmBox().waitFor()
  const detailConfirmText = await confirmBox().innerText()
  check(
    detailConfirmText.includes(APPROVAL_SOFT_DELETE_NOTICE),
    'S5 (/audits/:id): approved terminal report detail confirm shows required retention notice',
  )
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await holdDeleteStartedPromise
  check(
    await page.locator('[data-report-detail-delete]').isDisabled(),
    'S5 (/audits/:id): detail delete button disabled while DELETE in flight',
  )
  await page.locator('[data-report-detail-delete]').click({ force: true })
  check(
    deleteCalls.filter((id) => id === 'op-detail-approved').length === 1,
    'S5 (/audits/:id): duplicate click on detail delete button does not send second DELETE',
  )
  releaseHoldDelete()
  await page.waitForURL((u) => u.pathname === '/reports')
  await reportRow('列表旧版缺字段报告').waitFor()
  check(
    new URL(page.url()).pathname === '/reports' && deleteCalls.includes('op-detail-approved'),
    'S5 (/audits/:id): successful detail delete calls softDeleteRecord(operation_id) and redirects to /reports',
  )

  // =========================================================================
  // S6: RecordsView (/records & /records?tab=trash) — compatibility & protections
  // =========================================================================
  await page.goto(base + '/records')
  const recRow = (name) => page.locator('.el-table__row').filter({ hasText: name }).first()
  await recRow('记录页已签批终态可软删报告').waitFor()
  await checkDesktopFit('S6 /records')

  async function closeDrawer() {
    await page.keyboard.press('Escape')
    await drawer.waitFor({ state: 'hidden' })
    await page.locator('.el-overlay:visible').waitFor({ state: 'hidden' }).catch(() => {})
  }

  async function openRowMore(name) {
    // A previous popper can still be fading out. Match this row's
    // trigger so an adjacent locked item is never mistaken for its menu.
    const trigger = recRow(name).getByRole('button', { name: /更多/ })
    await trigger.scrollIntoViewIfNeeded()
    await trigger.click()
    const triggerId = await trigger.getAttribute('id')
    if (!triggerId) throw new Error('record menu has no bound trigger')
    const menu = page.locator(`.el-popper[aria-hidden="false"] .el-dropdown-menu[aria-labelledby="${triggerId}"]`)
    await menu.waitFor({ state: 'visible' })
    return menu
  }

  // 6a. Legacy audit row without can_delete -> no executable delete action in menu or detail drawer
  let menu = await openRowMore('列表旧版缺字段报告')
  check(
    (await menu.locator('[data-record-delete-action]').count()) === 0 &&
      (await menu.locator('[data-record-delete-blocked]').count()) === 0,
    'S6 (/records): legacy audit row missing can_delete hides executable delete in dropdown',
  )
  await menu.getByText('查看记录详情').click()
  const drawer = page.locator('.records-detail-drawer:visible')
  await drawer.waitFor()
  await drawer.getByText('列表旧版缺字段报告').waitFor()
  check(
    (await drawer.locator('[data-record-detail-delete]').count()) === 0 &&
      (await drawer.locator('[data-record-detail-delete-blocked]').count()) === 0,
    'S6 (/records): legacy audit detail drawer hides delete button and shows no block hint',
  )
  await closeDrawer()

  // 6b. Blocked audit row with delete_block_reason -> row hint + dropdown reason + detail drawer reason
  check(
    (await recRow('列表权限禁止删除报告').locator('[data-record-delete-blocked-hint]').getAttribute('title')) ===
      '仅创建人或系统管理员可删除该报告',
    'S6 (/records): blocked audit row displays lock hint tooltip with delete_block_reason',
  )
  menu = await openRowMore('列表权限禁止删除报告')
  check(
    (await menu.locator('[data-record-delete-action]').count()) === 0 &&
      (await menu.locator('[data-record-delete-blocked]').innerText()).includes('仅创建人或系统管理员可删除该报告'),
    'S6 (/records): blocked audit row dropdown hides delete action and displays delete_block_reason',
  )
  await menu.getByText('查看记录详情').click()
  await drawer.waitFor()
  await drawer.locator('[data-record-detail-delete-blocked]').waitFor()
  check(
    (await drawer.locator('[data-record-detail-delete]').count()) === 0 &&
      (await drawer.locator('[data-record-detail-delete-blocked]').innerText()).includes(
        '仅创建人或系统管理员可删除该报告',
      ),
    'S6 (/records): blocked audit detail drawer hides delete button and shows delete_block_reason',
  )
  await closeDrawer()

  // 6c. Record detail drawer delete 409 refresh
  menu = await openRowMore('记录详情409刷新报告')
  await menu.getByText('查看记录详情').click()
  await drawer.waitFor()
  await drawer.locator('[data-record-detail-delete]').waitFor()
  await drawer.locator('[data-record-detail-delete]').click()
  await confirmBox().waitFor()
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await drawer.locator('[data-record-detail-delete-blocked]').waitFor()
  check(
    (await drawer.locator('[data-record-detail-delete]').count()) === 0 &&
      (await drawer.locator('[data-record-detail-delete-blocked]').innerText()).includes(
        '记录已进入审批流程，不可删除',
      ),
    'S6 (/records): 409 in record detail drawer refreshes detail and switches to blocked hint',
  )
  await closeDrawer()

  // 6d. Approved terminal audit record with can_delete=true -> allowed soft delete with required notice
  menu = await openRowMore('记录页已签批终态可软删报告')
  const approvedDelItem = menu.locator('[data-record-delete-action]')
  check(
    (await approvedDelItem.count()) === 1 && !(await approvedDelItem.getAttribute('aria-disabled') === 'true'),
    'S6 (/records): approved terminal audit with can_delete=true exposes executable soft-delete action',
  )
  await approvedDelItem.click()
  await confirmBox().waitFor()
  const recApprovedConfirmText = await confirmBox().innerText()
  check(
    recApprovedConfirmText.includes(APPROVAL_SOFT_DELETE_NOTICE),
    'S6 (/records): approved terminal audit soft-delete confirm shows required retention notice',
  )
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await page.locator('.el-table__row').filter({ hasText: '记录页已签批终态可软删报告' }).waitFor({ state: 'detached' })
  check(
    deleteCalls.includes('op-rec-audit-approved'),
    'S6 (/records): approved terminal audit moved to trash via softDeleteRecord',
  )

  // 6e. Single-document doc_review retains original approval lock & plain delete behavior
  menu = await openRowMore('记录页已送审单文档')
  const docLockedItem = menu.locator('[data-record-delete-action]')
  check(
    (await docLockedItem.count()) === 1 &&
      (await docLockedItem.innerText()).includes('审批锁定不可删除') &&
      (await docLockedItem.getAttribute('aria-disabled')) === 'true',
    'S6 (/records): approved doc_review keeps original approval lock protection',
  )
  await page.keyboard.press('Escape')

  menu = await openRowMore('记录页未送审单文档')
  await menu.locator('[data-record-delete-action]').click()
  await confirmBox().waitFor()
  const docPlainConfirm = await confirmBox().innerText()
  check(
    docPlainConfirm.includes('记录页未送审单文档') && !docPlainConfirm.includes('审批链与已签快照永久保留'),
    'S6 (/records): unapproved doc_review retains original soft-delete confirm flow',
  )
  await confirmBox().getByRole('button', { name: '移入回收站' }).click()
  await page.locator('.el-table__row').filter({ hasText: '记录页未送审单文档' }).waitFor({ state: 'detached' })
  check(deleteCalls.includes('op-doc-plain'), 'S6 (/records): unapproved doc_review soft-deleted normally')

  // 6f. Retained change record retains 审计留痕 protection
  check(
    (await recRow('角色授权留痕记录').locator('[data-retained-record]').count()) === 1 &&
      (await recRow('角色授权留痕记录').getByRole('button', { name: /更多/ }).count()) === 0,
    'S6 (/records): change record with retention_reason keeps 审计留痕 protection',
  )

  // 6g. Trash tab: restore works for approved audit; purge strictly blocked for approved audit & retention_reason
  await page.goto(base + '/records?tab=trash')
  await recRow('记录页已签批终态可软删报告').waitFor()
  await checkDesktopFit('S6 /records?tab=trash')

  const approvedTrashPurge = recRow('记录页已签批终态可软删报告').locator('[data-record-purge-action]')
  check(
    (await approvedTrashPurge.isDisabled()) && (await approvedTrashPurge.innerText()).includes('审批锁定'),
    'S6 (trash): approved audit report in trash strictly blocks purge',
  )
  await approvedTrashPurge.click({ force: true })
  check(purgeCalls.length === 0, 'S6 (trash): forced click on locked purge triggers zero /purge requests')

  check(
    (await recRow('回收站审计留痕记录').locator('[data-retained-record]').count()) === 1 &&
      (await recRow('回收站审计留痕记录').locator('[data-record-purge-action]').count()) === 0,
    'S6 (trash): record with retention_reason strictly blocks purge and shows 审计留痕',
  )

  const plainTrashPurge = recRow('列表普通可删终态报告').locator('[data-record-purge-action]')
  check(
    !(await plainTrashPurge.isDisabled()) && (await plainTrashPurge.innerText()).includes('彻底删除'),
    'S6 (trash): unapproved terminal audit in trash still allows purge button',
  )

  // Restore approved audit report from trash using original restore entry
  await recRow('记录页已签批终态可软删报告').getByRole('button', { name: '恢复' }).click()
  await page.locator('.el-table__row').filter({ hasText: '记录页已签批终态可软删报告' }).waitFor({ state: 'detached' })
  check(
    restoreCalls.includes('op-rec-audit-approved'),
    'S6 (trash): approved audit report restored via existing POST /api/records/:id/restore entry',
  )

  // =========================================================================
  // Global Health Checks
  // =========================================================================
  check(purgeCalls.length === 0, `zero protected purge requests (${purgeCalls.join(', ')})`)
  check(unexpectedWrites.length === 0, `no unexpected writes (${unexpectedWrites.join(', ')})`)
  check(pageErrors.length === 0, `no uncaught pageerror (${pageErrors.join('; ')})`)
  check(consoleErrors.length === 0, `no console.error (${consoleErrors.join('; ')})`)

  return checks
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runPC('frontend_report_delete', testReportDelete).catch((err) => {
    console.error('FAIL: frontend_report_delete:', err?.stack || err)
    process.exitCode = 1
  })
}
