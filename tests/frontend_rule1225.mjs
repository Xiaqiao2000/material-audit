// Synthetic PC browser E2E tests for RULE-1225 frontend deliverables:
//   1. Both entry points (/materials upload dialog + /rules/contracts existing-contract dialog)
//      default to `delivery` ("精简履约验收（送签前）") with "默认" badge, no stale template across
//      close/reopen; /rules/contract-templates displays "默认" tag on builtin `delivery`.
//   2. Layered filtering, multi-citation expansion, unverified diagnostic + strict button guard,
//      search-scoped batch accept ("采纳当前筛选中的已覆盖项"), reference folding/restoration,
//      and safe confirm POST JSON payload verification on `/rules/contracts?id=draft-opt`.
//   3. ContractRuleTransferDialog consistency: strictly verified+accepted rows only (no folded
//      ignored reference or unverified rows), multi-citation rendering, and search-scoped select-all.
//   4. Legacy snapshot compatibility (`/rules/contracts?id=draft-legacy`): no review_tier / no
//      citations / extraction_prompt.legacy=true -> all rows in main table, no reference drawer,
//      normal confirm flow, 0 console/page errors.
//
// Pure mocked /api/** on 1440x900 desktop; zero dependency on live backend, DB, models, or real files.
//
// Usage:
//   node tests/frontend_rule1225.mjs

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testRule1225(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []
  const confirmPayloads = {}
  const now = '2026-12-25T10:00:00Z'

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
      consoleErrors.push(msg.text())
    }
  })

  await page.addInitScript(() => {
    sessionStorage.setItem('ai_audit_session_token', 'synthetic-rule1225-token')
  })

  // =========================================================================
  // Pure Synthetic Fixtures
  // =========================================================================
  const user = {
    id: 'qa-rule1225-mgr',
    role: 'manager',
    username: 'qa_rule1225',
    display_name: '合成RULE1225经理',
    status: 'active',
    workspace_mode: 'shared',
  }

  const project = {
    id: 'proj-r1225',
    name: '合成维保履约项目',
    code: 'R1225-01',
    formal: true,
    status: 'active',
    manager_id: user.id,
    manager_name: user.display_name,
  }

  const model = {
    id: 'model-r1225',
    name: '合成规则提取模型',
    enabled: true,
    is_default_audit: true,
    is_default_vision: false,
    capabilities: { supports_text: true, supports_vision: false, supports_embedding: false },
    base_url: 'http://example.invalid/v1',
    url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true,
    model_id: 'synthetic-rule1225-v1',
    max_tokens: 4096,
    context_window: 32768,
    timeout_sec: 120,
    max_retries: 1,
    max_concurrency: 2,
    supports_json_mode: true,
    temperature: 0,
  }

  // Intentionally place `general` BEFORE `delivery` (default: true) so tests prove
  // the frontend honors `t.default` instead of blindly selecting index 0.
  const promptLibrary = {
    scope: 'shared',
    protocol: '系统只读协议：所有提取条目必须附带原文逐字引文与位置标签，输出标准 JSON。',
    items: [
      {
        id: 'general',
        name: '全量通用提取',
        content: '提取合同中全部义务条款、管理要求及附随约定。',
        builtin: true,
        modified: false,
        default: false,
        revision: 'rev-general-1',
      },
      {
        id: 'delivery',
        name: '精简履约验收（送签前）',
        content: '聚焦本期送签履约验收核心义务，保留人数/岗位/每班人数配置及适用条件，通用保密/管理/付款等作为参考分层。',
        builtin: true,
        modified: false,
        default: true,
        revision: 'rev-delivery-1',
      },
      {
        id: 'custom',
        name: '空白自定义',
        content: '',
        builtin: true,
        modified: false,
        default: false,
        revision: 'rev-custom-1',
      },
    ],
  }

  const tags = [
    {
      id: 'tag-global',
      name: '通用强制规则',
      is_global: true,
      status: 'active',
      keywords: ['通用'],
    },
    {
      id: 'tag-ops',
      name: '运维专项组件',
      is_global: false,
      status: 'active',
      keywords: ['巡检', '运维'],
    },
  ]

  const ruleVersions = [
    {
      id: 'rv-pub-1',
      tag_id: 'tag-ops',
      name: 'v1.0',
      status: 'published',
    },
    {
      id: 'rv-draft-1',
      tag_id: 'tag-ops',
      name: 'v2.0-草稿',
      status: 'draft',
    },
  ]

  const basePoints = [
    {
      id: 'bp-1',
      version_id: 'rv-pub-1',
      code: 'OPS-01',
      title: '季度巡检交付规范',
      category: '巡检',
      rule_type: 'mandatory',
      severity: 'major',
      standard: '每季度结束前提交签字确认的季度巡检报告。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补交季度巡检报告',
    },
    {
      id: 'bp-2',
      version_id: 'rv-pub-1',
      code: 'OPS-02',
      title: '月度运维总结归档',
      category: '月报',
      rule_type: 'mandatory',
      severity: 'normal',
      standard: '每月5日前提交经双方确认的月度运维总结报告。',
      contract_basis: '',
      requires_contract_basis: false,
      suggestion: '补交月度运维总结',
    },
  ]

  const contractMaterial = {
    id: 'mat-contract-r1225',
    name: '合成年度维保主合同.pdf',
    display_filename: '合成年度维保主合同.pdf',
    purpose: 'contract',
    parse_status: 'parsed',
    parse_version_id: 'pv-r1225-c1',
    size: 204800,
    pages: 12,
    char_count: 9600,
    tag_ids: ['tag-ops'],
    created_at: now,
    uploaded_at: now,
    uploaded_by: { id: user.id, username: user.username, display_name: user.display_name },
  }

  const legacyMaterial = {
    id: 'mat-contract-legacy',
    name: '合成历史旧版维保合同.pdf',
    display_filename: '合成历史旧版维保合同.pdf',
    purpose: 'contract',
    parse_status: 'parsed',
    parse_version_id: 'pv-r1225-leg',
    size: 102400,
    pages: 6,
    char_count: 4200,
    tag_ids: ['tag-ops'],
    created_at: '2026-10-01T08:00:00Z',
    uploaded_at: '2026-10-01T08:00:00Z',
    uploaded_by: { id: user.id, username: user.username, display_name: user.display_name },
  }

  const draftsStore = {
    'draft-opt': {
      id: 'draft-opt',
      own_workspace: true,
      status: 'completed',
      stage: 'review',
      project_name: project.name,
      manager_name: user.display_name,
      created_at: now,
      extraction_prompt: {
        template_id: 'delivery',
        template_name: '精简履约验收（送签前）',
        content: promptLibrary.items[1].content,
        system_prompt: promptLibrary.items[1].content + '\n\n' + promptLibrary.protocol,
        legacy: false,
      },
      contract: contractMaterial,
      base_points: basePoints,
      can_confirm: true,
      unmatched: [],
      warnings_reviewed: false,
      rows: [
        {
          id: 'row-cov-1',
          title: '季度巡检报告',
          standard: '每季度结束后5个工作日内提交季度巡检报告，并附签字盖章的设备巡检明细表。',
          relation: 'covered',
          target_id: 'bp-1',
          review_tier: 'mandatory',
          tier_reason: '本期送签必交履约交付物',
          quote: '乙方应于每季度结束后5个工作日内提交季度巡检报告。',
          difference: '已有规则已覆盖主交付物，附件二补充签字明细表要求',
          verified: true,
          merged_count: 2,
          citation: {
            locator_label: '第 3 页 · 正文第 4.1 条',
            parse_source: 'native',
            quote: '乙方应于每季度结束后5个工作日内提交季度巡检报告。',
            display_filename: '合成年度维保主合同.pdf',
          },
          citations: [
            {
              locator_label: '第 3 页 · 正文第 4.1 条',
              parse_source: 'native',
              quote: '乙方应于每季度结束后5个工作日内提交季度巡检报告。',
              display_filename: '合成年度维保主合同.pdf',
              context: '第四条 交付成果：乙方应于每季度结束后5个工作日内提交季度巡检报告。',
            },
            {
              locator_label: '第 11 页 · 附件二 巡检明细表',
              parse_source: 'native',
              quote: '季度巡检报告须附带签字盖章的设备巡检明细表。',
              display_filename: '合成年度维保主合同.pdf',
              context: '附件二验收要求：季度巡检报告须附带签字盖章的设备巡检明细表。',
            },
          ],
        },
        {
          id: 'row-cov-2',
          title: '月度运维总结',
          standard: '每月5日前向甲方提交经双方确认的月度运维总结。',
          relation: 'covered',
          target_id: 'bp-2',
          review_tier: 'mandatory',
          tier_reason: '月度常规履约交付物',
          quote: '乙方应于每月5日前向甲方提交上月运维总结报告。',
          difference: '与已有规则要求一致',
          verified: true,
          citation: {
            locator_label: '第 4 页 · 正文第 4.2 条',
            parse_source: 'native',
            quote: '乙方应于每月5日前向甲方提交上月运维总结报告。',
            display_filename: '合成年度维保主合同.pdf',
          },
        },
        {
          id: 'row-cond-1',
          title: '重大活动增派人数',
          standard: '遇重大活动保障期间，每班增派不少于2名驻场工程师。',
          relation: 'new',
          review_tier: 'conditional',
          tier_reason: '仅在重大活动保障场景下触发核验',
          quote: '遇重大活动保障期间，乙方每班应增派不少于2名驻场工程师现场值守。',
          difference: '合同新增条件触发的人力配置要求',
          verified: true,
          citation: {
            locator_label: '第 5 页 · 正文第 5.3 条',
            parse_source: 'native',
            quote: '遇重大活动保障期间，乙方每班应增派不少于2名驻场工程师现场值守。',
            display_filename: '合成年度维保主合同.pdf',
          },
        },
        {
          id: 'row-unv-1',
          title: '驻场值守人数下限',
          standard: '日常驻场运维人员不超过3人。',
          relation: 'partial',
          review_tier: 'review_needed',
          tier_reason: '自动校验发现约束方向异常，须经理复核或忽略',
          quote: '日常驻场运维团队不少于3名持证工程师。',
          difference: '待人工核实方向一致性',
          verified: false,
          verification_issues: ['标准反转了原文的上下限约束方向（如不少于改写为不超过）'],
          verification_codes: ['constraint_direction_reversed'],
          citation: {
            locator_label: '第 5 页 · 正文第 5.1 条',
            parse_source: 'native',
            quote: '日常驻场运维团队不少于3名持证工程师。',
            display_filename: '合成年度维保主合同.pdf',
          },
        },
        {
          id: 'row-ref-1',
          title: '通用保密条款',
          standard: '双方对合同履约期间知悉的商业秘密履行三年保密义务。',
          relation: 'new',
          review_tier: 'reference',
          tier_reason: '通用法务保密约定，非本期交付验收核验项',
          quote: '双方应对履行本合同期间知悉的商业秘密严格保密，期限为合同终止后三年。',
          difference: '通用法务参考条款',
          verified: true,
          citation: {
            locator_label: '第 8 页 · 正文第 9.1 条',
            parse_source: 'native',
            quote: '双方应对履行本合同期间知悉的商业秘密严格保密，期限为合同终止后三年。',
            display_filename: '合成年度维保主合同.pdf',
          },
        },
        {
          id: 'row-ref-2',
          title: '人员纪律与简历',
          standard: '派驻人员须遵守甲方现场管理制度并在入场前提交个人简历备案。',
          relation: 'new',
          review_tier: 'reference',
          tier_reason: '通用现场人员管理约定，默认折叠免逐条确认',
          quote: '乙方派驻人员应服从甲方现场管理制度，并于入场前提交个人简历。',
          difference: '通用人员管理参考条款',
          verified: true,
          citation: {
            locator_label: '第 9 页 · 正文第 10.2 条',
            parse_source: 'native',
            quote: '乙方派驻人员应服从甲方现场管理制度，并于入场前提交个人简历。',
            display_filename: '合成年度维保主合同.pdf',
          },
        },
      ],
    },
    'draft-legacy': {
      id: 'draft-legacy',
      own_workspace: true,
      status: 'completed',
      stage: 'review',
      project_name: project.name,
      manager_name: user.display_name,
      created_at: '2026-10-01T09:00:00Z',
      extraction_prompt: {
        template_id: 'legacy',
        template_name: '历史固定提示词',
        content: '提取合同中所有义务条款与交付节点。',
        system_prompt: '',
        legacy: true,
      },
      contract: legacyMaterial,
      base_points: basePoints,
      can_confirm: true,
      unmatched: [],
      warnings_reviewed: false,
      rows: [
        {
          id: 'leg-row-1',
          title: '旧版年度验收报告',
          standard: '年末提交签字版年度验收报告。',
          relation: 'covered',
          target_id: 'bp-1',
          quote: '乙方应于年末提交年度验收报告。',
          difference: '已有规则已覆盖',
          verified: true,
          context: '旧版上下文：乙方应于年末提交年度验收报告，并经甲方签字确认。',
          citation: {
            locator_label: '第 2 页 · 第三条',
            parse_source: 'native',
            quote: '乙方应于年末提交年度验收报告。',
          },
        },
        {
          id: 'leg-row-2',
          title: '旧版备品备件清单',
          standard: '随货提供完整备品备件清单。',
          relation: 'new',
          quote: '乙方须随货提供备品备件清单并签收归档。',
          difference: '合同新增条款',
          verified: true,
          citation: {
            locator_label: '第 5 页 · 第六条',
            parse_source: 'native',
            quote: '乙方须随货提供备品备件清单并签收归档。',
          },
        },
      ],
    },
  }

  const draftSummaries = [
    {
      id: 'draft-opt',
      project_id: project.id,
      contract_id: contractMaterial.id,
      purpose: 'contract',
      own_workspace: true,
      name: contractMaterial.name,
      status: 'completed',
      stage: 'review',
      project_name: project.name,
      created_at: now,
    },
    {
      id: 'draft-legacy',
      project_id: project.id,
      contract_id: legacyMaterial.id,
      purpose: 'contract',
      own_workspace: true,
      name: legacyMaterial.name,
      status: 'completed',
      stage: 'review',
      project_name: project.name,
      created_at: '2026-10-01T09:00:00Z',
    },
  ]

  // =========================================================================
  // Mock /api/** Route Interceptor
  // =========================================================================
  await page.route(base + '/api/**', async (route) => {
    const req = route.request()
    const method = req.method().toUpperCase()
    const url = new URL(req.url())
    const apiPath = url.pathname.split('/api/')[1] || ''
    const ok = (data) => route.fulfill({ json: { code: 0, message: 'ok', data } })
    const paged = (items) =>
      ok({ items, total: items.length, page: 1, page_size: Math.max(100, items.length) })

    if (method === 'GET') {
      if (apiPath === 'auth/me') return ok(user)
      if (apiPath === 'auth/mode') return ok({ mode: 'local' })
      if (apiPath === 'auth/config') return ok({ auth_mode: 'local', ad_enabled: false })
      if (apiPath === 'approval-projects') return ok({ items: [project] })
      if (apiPath === 'models') return paged([model])
      if (apiPath === 'tags') return paged(tags)
      if (apiPath === 'rule-versions') return paged(ruleVersions)
      if (/^rule-versions\/[^/]+\/points$/.test(apiPath)) return paged([])
      if (apiPath === 'folders') return paged([])
      if (apiPath === 'materials') {
        const purpose = url.searchParams.get('purpose')
        const all = [contractMaterial, legacyMaterial]
        const filtered = purpose ? all.filter((m) => m.purpose === purpose) : all
        return ok({ items: filtered, total: filtered.length, page: 1, page_size: 30, suggestion_ids: [] })
      }
      if (apiPath === 'operations' || apiPath === 'operations/active') return paged([])
      if (apiPath === 'records') return paged([])
      if (apiPath === 'approvals') return paged([])
      if (apiPath === 'contract-rule-templates') return ok(promptLibrary)
      if (apiPath === 'contract-rules') return ok({ items: draftSummaries })
      const draftMatch = apiPath.match(/^contract-rules\/([^/]+)$/)
      if (draftMatch) {
        const id = decodeURIComponent(draftMatch[1])
        if (draftsStore[id]) return ok(draftsStore[id])
        return route.fulfill({ status: 404, json: { code: 'not_found', message: '草稿不存在' } })
      }
      return ok({})
    }

    const confirmMatch = apiPath.match(/^contract-rules\/([^/]+)\/confirm$/)
    if (method === 'POST' && confirmMatch) {
      const id = decodeURIComponent(confirmMatch[1])
      const body = JSON.parse(req.postData() || '{}')
      confirmPayloads[id] = body
      const target = draftsStore[id]
      if (!target) {
        return route.fulfill({ status: 404, json: { code: 'not_found', message: '草稿不存在' } })
      }
      const decisionById = new Map((body.decisions || []).map((d) => [d.id, d]))
      target.stage = 'confirmed'
      target.can_confirm = false
      target.confirmed_at = now
      target.confirmed_by = { id: user.id, username: user.username, display_name: user.display_name }
      target.warnings_reviewed = Boolean(body.warnings_reviewed)
      target.rows = (target.rows || []).map((r) => {
        const d = decisionById.get(r.id)
        if (!d) return r
        return {
          ...r,
          decision: {
            action: d.action,
            standard: d.standard,
            note: d.note,
            relation: d.relation,
            target_id: d.target_id,
          },
        }
      })
      const summary = draftSummaries.find((s) => s.id === id)
      if (summary) summary.stage = 'confirmed'
      return ok({ id })
    }

    unexpectedWrites.push(`${method} ${apiPath}`)
    return route.fulfill({ status: 403, json: { code: 'forbidden', message: 'unexpected write' } })
  })

  // Helper to read/select Element Plus el-select inside a labeled el-form-item
  const formItemByLabel = (scope, label) =>
    scope
      .locator('.el-form-item')
      .filter({ has: page.locator('.el-form-item__label', { hasText: label }) })
      .first()

  async function selectDropdownOption(selectTrigger, optionText) {
    await selectTrigger.click()
    const popper = page.locator('.el-select-dropdown:visible').last()
    await popper.waitFor({ state: 'visible' })
    const item = popper.locator('.el-select-dropdown__item').filter({ hasText: optionText }).first()
    await item.waitFor({ state: 'visible' })
    await item.click()
  }

  // =========================================================================
  // Scenario 1: 两入口默认精简履约 + 模板管理页默认标记
  // =========================================================================

  // --- 入口 A: /materials -> 上传资料 -> 资料用途选「合同主文」 ---
  await page.goto(base + '/materials')
  await page.getByRole('button', { name: '上传资料 / ZIP' }).waitFor()
  await page.getByRole('button', { name: '上传资料 / ZIP' }).click()

  const uploadDialog = page.locator('.el-dialog:visible').filter({ hasText: '上传资料 / ZIP / 文件夹' }).last()
  await uploadDialog.waitFor({ state: 'visible' })

  const purposeSelect = formItemByLabel(uploadDialog, '资料用途').locator('.el-select__wrapper')
  await selectDropdownOption(purposeSelect, '合同主文')

  const uploadTemplateItem = formItemByLabel(uploadDialog, '提取模板')
  const uploadPromptTextarea = formItemByLabel(uploadDialog, '本次提示词').locator('textarea')
  await uploadTemplateItem.waitFor({ state: 'visible' })
  await page.waitForFunction(
    (expected) => {
      const ta = document.querySelector('.el-dialog textarea')
      return ta && ta.value.includes(expected)
    },
    '聚焦本期送签履约验收核心义务',
  )

  const uploadSelectedText = await uploadTemplateItem.locator('.el-select__wrapper').innerText()
  check(
    uploadSelectedText.includes('精简履约验收（送签前）'),
    'S1 (入口 A /materials): default template auto-selects delivery ("精简履约验收（送签前）") despite general being first',
  )
  check(
    (await uploadPromptTextarea.inputValue()).includes('聚焦本期送签履约验收核心义务'),
    'S1 (入口 A /materials): prompt textarea populated with delivery template content',
  )

  // Open template dropdown to verify "默认" badge on delivery & switch to general before close/reopen test
  await uploadTemplateItem.locator('.el-select__wrapper').click()
  const tplPopperA = page.locator('.el-select-dropdown:visible').last()
  await tplPopperA.waitFor({ state: 'visible' })
  const deliveryOptA = tplPopperA.locator('.el-select-dropdown__item').filter({ hasText: '精简履约验收（送签前）' }).first()
  const generalOptA = tplPopperA.locator('.el-select-dropdown__item').filter({ hasText: '全量通用提取' }).first()
  check(
    (await deliveryOptA.locator('.template-badge').innerText()).trim() === '默认' &&
      (await generalOptA.locator('.template-badge').count()) === 0,
    'S1 (入口 A /materials): delivery option displays "默认" badge and non-default option does not',
  )

  // Switch to general, close dialog, reopen, choose 合同主文 -> must reset cleanly to delivery
  await generalOptA.click()
  await page.waitForFunction(
    (expected) => {
      const ta = document.querySelector('.el-dialog textarea')
      return ta && ta.value.includes(expected)
    },
    '提取合同中全部义务条款',
  )
  check(
    (await uploadTemplateItem.locator('.el-select__wrapper').innerText()).includes('全量通用提取'),
    'S1 (入口 A /materials): switched temporarily to non-default template "全量通用提取"',
  )

  await uploadDialog.getByRole('button', { name: '取消' }).click()
  await uploadDialog.waitFor({ state: 'hidden' })

  await page.getByRole('button', { name: '上传资料 / ZIP' }).click()
  await uploadDialog.waitFor({ state: 'visible' })
  await selectDropdownOption(formItemByLabel(uploadDialog, '资料用途').locator('.el-select__wrapper'), '合同主文')
  await uploadTemplateItem.waitFor({ state: 'visible' })
  await page.waitForFunction(
    (expected) => {
      const ta = document.querySelector('.el-dialog textarea')
      return ta && ta.value.includes(expected)
    },
    '聚焦本期送签履约验收核心义务',
  )
  check(
    (await uploadTemplateItem.locator('.el-select__wrapper').innerText()).includes('精简履约验收（送签前）') &&
      (await uploadPromptTextarea.inputValue()).includes('聚焦本期送签履约验收核心义务'),
    'S1 (入口 A /materials): closing & reopening upload dialog resets to default delivery without stale template',
  )
  await checkDesktopFit('S1 /materials upload dialog')
  await uploadDialog.getByRole('button', { name: '取消' }).click()
  await uploadDialog.waitFor({ state: 'hidden' })

  // --- 入口 B: /rules/contracts -> 使用已有合同生成 ---
  await page.goto(base + '/rules/contracts?id=draft-opt')
  await page.getByRole('button', { name: '使用已有合同生成' }).waitFor()
  await page.getByRole('button', { name: '使用已有合同生成' }).click()

  const createDialog = page.locator('.el-dialog:visible').filter({ hasText: '从已有合同生成规则' }).last()
  await createDialog.waitFor({ state: 'visible' })
  const createTemplateItem = formItemByLabel(createDialog, '提取模板')
  const createPromptTextarea = formItemByLabel(createDialog, '本次提示词').locator('textarea')
  await createTemplateItem.waitFor({ state: 'visible' })
  await page.waitForFunction(
    (expected) => {
      const ta = document.querySelector('.el-dialog textarea')
      return ta && ta.value.includes(expected)
    },
    '聚焦本期送签履约验收核心义务',
  )
  check(
    (await createTemplateItem.locator('.el-select__wrapper').innerText()).includes('精简履约验收（送签前）') &&
      (await createPromptTextarea.inputValue()).includes('聚焦本期送签履约验收核心义务'),
    'S1 (入口 B /rules/contracts): existing-contract dialog auto-selects delivery ("精简履约验收（送签前）")',
  )
  await createTemplateItem.locator('.el-select__wrapper').click()
  const tplPopperB = page.locator('.el-select-dropdown:visible').last()
  await tplPopperB.waitFor({ state: 'visible' })
  check(
    (await tplPopperB.locator('.el-select-dropdown__item').filter({ hasText: '精简履约验收（送签前）' }).first().locator('.template-badge').innerText()).trim() === '默认',
    'S1 (入口 B /rules/contracts): delivery option displays "默认" badge in dropdown',
  )
  // Close dropdown & dialog
  await page.keyboard.press('Escape')
  await createDialog.getByRole('button', { name: '取消' }).click()
  await createDialog.waitFor({ state: 'hidden' })

  // --- 模板管理页: /rules/contract-templates ---
  await page.goto(base + '/rules/contract-templates')
  const tplNav = page.locator('nav[aria-label="模板列表"]')
  await tplNav.waitFor({ state: 'visible' })
  const deliveryNavBtn = tplNav.locator('button').filter({ hasText: '精简履约验收（送签前）' }).first()
  const generalNavBtn = tplNav.locator('button').filter({ hasText: '全量通用提取' }).first()
  check(
    (await deliveryNavBtn.getAttribute('aria-pressed')) === 'true' &&
      (await deliveryNavBtn.locator('.default-tag').innerText()).trim() === '默认' &&
      (await generalNavBtn.locator('.default-tag').count()) === 0,
    'S1 (/rules/contract-templates): builtin delivery is auto-selected and carries "默认" badge',
  )
  check(
    (await page.locator('.editor-header .default-tag').innerText()).trim() === '默认模板' &&
      (await page.locator('.default-note').innerText()).includes('精简履约验收'),
    'S1 (/rules/contract-templates): editor displays "默认模板" tag and delivery usage note',
  )
  await checkDesktopFit('S1 /rules/contract-templates')

  // =========================================================================
  // Scenario 2: 分层筛选、多引文、校验拦截、批量仅当前筛选、参考折叠/恢复与安全确认
  // =========================================================================
  await page.goto(base + '/rules/contracts?id=draft-opt')
  const compTable = page.locator('table[aria-label="合同条款对照表"]')
  await compTable.waitFor({ state: 'visible' })
  const clauseRows = compTable.locator('tbody tr.clause-row')
  const rowByTitle = (title) => clauseRows.filter({ hasText: title }).first()

  await rowByTitle('季度巡检报告').waitFor()
  check(
    (await clauseRows.count()) === 4,
    'S2 (draft-opt): main table initially renders strictly 4 active rows (2 reference rows folded)',
  )
  check(
    (await rowByTitle('通用保密条款').count()) === 0 && (await rowByTitle('人员纪律与简历').count()) === 0,
    'S2 (draft-opt): reference rows are absent from main table by default',
  )

  // Tier filter bar checks
  const tierGroup = page.locator('[aria-label="按验收决定分层筛选"]')
  await tierGroup.waitFor({ state: 'visible' })
  const tierBarText = await tierGroup.innerText()
  check(
    tierBarText.includes('全部核验项') &&
      tierBarText.includes('4') &&
      tierBarText.includes('本期必审') &&
      tierBarText.includes('条件触发') &&
      tierBarText.includes('待确认'),
    'S2 (draft-opt): tier filter bar displays 全部核验项/本期必审/条件触发/待确认 with active counts',
  )

  // Verify tier filtering works
  await tierGroup.locator('button').filter({ hasText: '条件触发' }).click()
  check(
    (await clauseRows.count()) === 1 && (await rowByTitle('重大活动增派人数').count()) === 1,
    'S2 (draft-opt): clicking 条件触发 filters main table to 1 conditional row ("重大活动增派人数")',
  )
  await tierGroup.locator('button').filter({ hasText: '待确认' }).click()
  check(
    (await clauseRows.count()) === 1 && (await rowByTitle('驻场值守人数下限').count()) === 1,
    'S2 (draft-opt): clicking 待确认 filters main table to 1 review_needed row',
  )
  await tierGroup.locator('button').filter({ hasText: '全部核验项' }).click()
  check((await clauseRows.count()) === 4, 'S2 (draft-opt): returning to 全部核验项 restores 4 active rows')

  // Reference <details> folded by default & does not block confirm count
  const refDrawer = page.locator('details.reference-drawer')
  await refDrawer.waitFor({ state: 'visible' })
  const refSummaryText = (await refDrawer.locator(':scope > summary').innerText()).trim()
  const refIsOpenInitially = await refDrawer.evaluate((el) => el.hasAttribute('open'))
  check(
    !refIsOpenInitially && refSummaryText === '仅供参考（默认跳过，免逐条确认）2 条',
    `S2 (draft-opt): reference drawer is collapsed by default with exact summary ("${refSummaryText}")`,
  )

  const confirmBtn = page.locator('footer button').filter({ hasText: '确认项目规则' }).first()
  check(
    (await confirmBtn.isDisabled()) &&
      (await confirmBtn.innerText()).includes('已处理 0 / 4，另 2 条参考默认跳过'),
    'S2 (draft-opt): confirm button counts only 4 active rows and notes 2 reference rows skipped by default',
  )

  // Expand "季度巡检报告" -> verify "合并 2 处引文" + all 2 citations (locator + quote)
  const qRow = rowByTitle('季度巡检报告')
  check(
    (await qRow.locator('.merged-badge').innerText()).includes('合并 2 处引文'),
    'S2 (draft-opt): "季度巡检报告" displays "合并 2 处引文" badge',
  )
  await qRow.locator('button.open-row').click()
  const detailRow = compTable.locator('tbody tr.details-row').first()
  await detailRow.waitFor({ state: 'visible' })
  const citationCards = detailRow.locator('.citation-card')
  const detailText = await detailRow.innerText()
  check(
    (await citationCards.count()) === 2 &&
      detailText.includes('合并引文明细（2 处）') &&
      detailText.includes('第 3 页 · 正文第 4.1 条') &&
      detailText.includes('乙方应于每季度结束后5个工作日内提交季度巡检报告。') &&
      detailText.includes('第 11 页 · 附件二 巡检明细表') &&
      detailText.includes('季度巡检报告须附带签字盖章的设备巡检明细表。'),
    'S2 (draft-opt): expanding "季度巡检报告" renders both main-text and appendix citations with locators & quotes',
  )
  await qRow.locator('button.open-row').click()

  // Unverified row diagnostics & strict disabled buttons
  const unvRow = rowByTitle('驻场值守人数下限')
  const unvAcceptBtn = unvRow.locator('.decision-buttons button.accept')
  const unvEditBtn = unvRow.locator('.decision-buttons button.edit')
  const unvIgnoreBtn = unvRow.locator('.decision-buttons button.ignore')
  check(
    (await unvRow.locator('.validation-list').innerText()).includes(
      '标准反转了原文的上下限约束方向（如不少于改写为不超过）',
    ),
    'S2 (draft-opt): unverified row displays specific verification_issues diagnostic',
  )
  check(
    (await unvAcceptBtn.isDisabled()) &&
      (await unvEditBtn.isDisabled()) &&
      !(await unvIgnoreBtn.isDisabled()),
    'S2 (draft-opt): unverified row strictly disables 采纳/修改 and keeps 忽略 enabled',
  )
  // Force-click disabled accept/edit to ensure handler guard also rejects
  await unvAcceptBtn.click({ force: true })
  await unvEditBtn.click({ force: true })
  check(
    (await unvAcceptBtn.getAttribute('aria-pressed')) === 'false' &&
      (await unvEditBtn.getAttribute('aria-pressed')) === 'false',
    'S2 (draft-opt): forced clicks on disabled 采纳/修改 do not mutate decision state',
  )

  // Batch accept ONLY current search filter ("巡检")
  const searchInput = page.locator('input[aria-label="搜索对照表"]')
  await searchInput.fill('巡检')
  await page.waitForFunction(
    () => document.querySelectorAll('table[aria-label="合同条款对照表"] tbody tr.clause-row').length === 1,
  )
  const batchAcceptBtn = page.locator('.table-bottom button').filter({ hasText: '采纳当前筛选中的已覆盖项' }).first()
  check(
    (await batchAcceptBtn.innerText()).trim() === '采纳当前筛选中的已覆盖项 (1)' &&
      !(await batchAcceptBtn.isDisabled()),
    'S2 (draft-opt): search "巡检" narrows table to 1 row and batch button shows "(1)"',
  )
  await batchAcceptBtn.click()

  // Clear search -> assert ONLY "季度巡检报告" became accept; "月度运维总结", unverified, and references untouched
  await searchInput.fill('')
  await page.waitForFunction(
    () => document.querySelectorAll('table[aria-label="合同条款对照表"] tbody tr.clause-row').length === 4,
  )
  const mRow = rowByTitle('月度运维总结')
  const condRow = rowByTitle('重大活动增派人数')
  check(
    (await rowByTitle('季度巡检报告').locator('.decision-buttons button.accept').getAttribute('aria-pressed')) === 'true',
    'S2 (draft-opt): "季度巡检报告" is marked accept after filtered batch accept',
  )
  check(
    (await mRow.locator('.decision-buttons button.accept').getAttribute('aria-pressed')) === 'false' &&
      (await mRow.locator('.decision-buttons button.edit').getAttribute('aria-pressed')) === 'false' &&
      (await mRow.locator('.decision-buttons button.ignore').getAttribute('aria-pressed')) === 'false',
    'S2 (draft-opt): "月度运维总结" remains unselected (not batch-accepted out of filter scope!)',
  )
  check(
    (await condRow.locator('.decision-buttons button.accept').getAttribute('aria-pressed')) === 'false' &&
      (await unvIgnoreBtn.getAttribute('aria-pressed')) === 'false' &&
      (await refDrawer.locator(':scope > summary').innerText()).trim() === '仅供参考（默认跳过，免逐条确认）2 条',
    'S2 (draft-opt): conditional, unverified, and folded reference rows remain completely unaffected by filtered batch accept',
  )

  // Expand reference drawer -> restore first item ("通用保密条款") to active table
  await refDrawer.locator(':scope > summary').click()
  const refItems = refDrawer.locator('.reference-item')
  await refItems.first().waitFor({ state: 'visible' })
  check(
    (await refItems.count()) === 2 &&
      (await refItems.nth(0).innerText()).includes('通用保密条款') &&
      (await refItems.nth(1).innerText()).includes('人员纪律与简历'),
    'S2 (draft-opt): expanding reference drawer reveals both reference items',
  )
  await refItems.nth(0).getByRole('button', { name: '恢复到待核验' }).click()
  await page.waitForFunction(
    () => document.querySelectorAll('table[aria-label="合同条款对照表"] tbody tr.clause-row').length === 5,
  )
  check(
    (await clauseRows.count()) === 5 &&
      (await rowByTitle('通用保密条款').count()) === 1 &&
      (await refDrawer.locator(':scope > summary').innerText()).trim() === '仅供参考（默认跳过，免逐条确认）1 条' &&
      (await refDrawer.locator('.reference-item').count()) === 1,
    'S2 (draft-opt): restoring first reference moves "通用保密条款" to main table (5 active, 1 folded reference left)',
  )

  // Decide restored reference + remaining active rows, then confirm
  await rowByTitle('通用保密条款').locator('.decision-buttons button.accept').click()
  await mRow.locator('.decision-buttons button.accept').click()
  await condRow.locator('.decision-buttons button.accept').click()
  await unvIgnoreBtn.click()

  check(
    !(await confirmBtn.isDisabled()) &&
      (await confirmBtn.innerText()).includes('已处理 5 / 5，另 1 条参考默认跳过'),
    'S2 (draft-opt): confirm button enabled once all 5 active rows decided (1 reference still folded)',
  )
  await checkDesktopFit('S2 /rules/contracts?id=draft-opt')

  await confirmBtn.click()
  // Wait for reload into confirmed state
  const transferBtn = page.getByRole('button', { name: '转入审核规则库' })
  await transferBtn.waitFor({ state: 'visible' })

  const optPayload = confirmPayloads['draft-opt']
  check(Boolean(optPayload && Array.isArray(optPayload.decisions)), 'S2 (draft-opt): intercepted POST /api/contract-rules/draft-opt/confirm JSON payload')
  const byId = Object.fromEntries(optPayload.decisions.map((d) => [d.id, d]))
  check(
    byId['row-ref-2']?.action === 'ignore',
    `S2 (draft-opt confirm payload): un-restored 2nd reference row ("人员纪律与简历") submitted as action="ignore" (got "${byId['row-ref-2']?.action}")`,
  )
  check(
    byId['row-ref-1']?.action === 'accept',
    `S2 (draft-opt confirm payload): restored 1st reference row ("通用保密条款") submitted as action="accept" (got "${byId['row-ref-1']?.action}")`,
  )
  check(
    byId['row-unv-1']?.action === 'ignore',
    `S2 (draft-opt confirm payload): unverified error row submitted as action="ignore" (got "${byId['row-unv-1']?.action}")`,
  )
  check(
    byId['row-cov-1']?.action === 'accept' &&
      byId['row-cov-2']?.action === 'accept' &&
      byId['row-cond-1']?.action === 'accept',
    'S2 (draft-opt confirm payload): active accepted rows submitted as action="accept"',
  )

  // =========================================================================
  // Scenario 3: 转入规则库一致性 (ContractRuleTransferDialog)
  // =========================================================================
  await transferBtn.click()
  const transferDialog = page.locator('.el-dialog:visible').filter({ hasText: '转入审核规则库' }).last()
  await transferDialog.waitFor({ state: 'visible' })
  const transferTable = transferDialog.locator('table[aria-label="可转入的合同规则"]')
  await transferTable.waitFor({ state: 'visible' })
  const transferRows = transferTable.locator('tbody tr')

  const transferTableText = await transferTable.innerText()
  check(
    (await transferRows.count()) === 4 &&
      transferTableText.includes('季度巡检报告') &&
      transferTableText.includes('月度运维总结') &&
      transferTableText.includes('重大活动增派人数') &&
      transferTableText.includes('通用保密条款'),
    'S3 (transfer dialog): shows strictly the 4 verified & accepted rows',
  )
  check(
    !transferTableText.includes('人员纪律与简历') && !transferTableText.includes('驻场值守人数下限'),
    'S3 (transfer dialog): folded ignored reference and unverified rows never appear in transfer list',
  )

  // Multi-citation verification inside transfer dialog
  const transferQRow = transferRows.filter({ hasText: '季度巡检报告' }).first()
  check(
    (await transferQRow.locator('.citation-count').innerText()).includes('含 2 处引文'),
    'S3 (transfer dialog): "季度巡检报告" displays multi-citation badge ("含 2 处引文")',
  )
  await transferQRow.locator('details > summary').click()
  const transferCitations = transferQRow.locator('.citation-item')
  const transferQText = await transferQRow.innerText()
  check(
    (await transferCitations.count()) === 2 &&
      transferQText.includes('第 3 页 · 正文第 4.1 条') &&
      transferQText.includes('第 11 页 · 附件二 巡检明细表') &&
      transferQText.includes('季度巡检报告须附带签字盖章的设备巡检明细表。'),
    'S3 (transfer dialog): expanding "季度巡检报告" details lists both citations',
  )

  // Search filter + select-all only selects filtered result
  const transferSearch = transferDialog.locator('input[aria-label="搜索已采纳条款"]')
  await transferSearch.fill('巡检')
  await page.waitForFunction(
    () => document.querySelectorAll('table[aria-label="可转入的合同规则"] tbody tr').length === 1,
  )
  const selectAllCheckbox = transferDialog.locator('.toolbar .el-checkbox').first()
  check(
    (await selectAllCheckbox.innerText()).includes('全选筛选结果（1）'),
    'S3 (transfer dialog): search "巡检" narrows list to 1 row and labels checkbox "全选筛选结果（1）"',
  )
  await selectAllCheckbox.click()
  check(
    (await transferDialog.locator('.toolbar strong').innerText()).trim() === '已选 1 / 4',
    'S3 (transfer dialog): select-all under search selects strictly 1 / 4',
  )

  // Clear search -> assert only "季度巡检报告" is checked, other 3 remain unchecked
  await transferSearch.fill('')
  await page.waitForFunction(
    () => document.querySelectorAll('table[aria-label="可转入的合同规则"] tbody tr').length === 4,
  )
  const checkedRowsCount = await transferTable.locator('tbody tr.selected').count()
  check(
    (await transferDialog.locator('.toolbar strong').innerText()).trim() === '已选 1 / 4' &&
      checkedRowsCount === 1 &&
      (await transferTable.locator('tbody tr.selected').first().innerText()).includes('季度巡检报告'),
    'S3 (transfer dialog): after clearing search, only "季度巡检报告" remains selected (1 / 4)',
  )

  await transferDialog.getByRole('button', { name: '取消' }).click()
  await transferDialog.waitFor({ state: 'hidden' })

  // =========================================================================
  // Scenario 4: 旧快照兼容 (/rules/contracts?id=draft-legacy)
  // =========================================================================
  await page.goto(base + '/rules/contracts?id=draft-legacy')
  await compTable.waitFor({ state: 'visible' })
  await rowByTitle('旧版年度验收报告').waitFor()

  check(
    (await clauseRows.count()) === 2 &&
      (await rowByTitle('旧版年度验收报告').count()) === 1 &&
      (await rowByTitle('旧版备品备件清单').count()) === 1,
    'S4 (draft-legacy): all 2 legacy rows render in main table',
  )
  check(
    (await page.locator('.tier-bar').count()) === 0 &&
      (await page.locator('details.reference-drawer').count()) === 0,
    'S4 (draft-legacy): no tier filter bar and no reference folding drawer rendered for legacy snapshot',
  )
  await page.locator('details.prompt-snapshot > summary').click()
  check(
    (await page.locator('details.prompt-snapshot').innerText()).includes('此草稿生成于模板功能上线前'),
    'S4 (draft-legacy): legacy extraction prompt notice renders cleanly',
  )

  const legacyConfirmBtn = page.locator('footer button').filter({ hasText: '确认项目规则' }).first()
  check(
    (await legacyConfirmBtn.isDisabled()) && (await legacyConfirmBtn.innerText()).trim() === '确认项目规则（0 / 2）',
    'S4 (draft-legacy): confirm button displays legacy format "确认项目规则（0 / 2）"',
  )

  await rowByTitle('旧版年度验收报告').locator('.decision-buttons button.accept').click()
  await rowByTitle('旧版备品备件清单').locator('.decision-buttons button.accept').click()
  check(
    !(await legacyConfirmBtn.isDisabled()) && (await legacyConfirmBtn.innerText()).trim() === '确认项目规则（2 / 2）',
    'S4 (draft-legacy): confirm button enables once all legacy rows decided',
  )

  await legacyConfirmBtn.click()
  await page.getByRole('button', { name: '转入审核规则库' }).waitFor({ state: 'visible' })
  const legacyPayload = confirmPayloads['draft-legacy']
  check(
    Boolean(legacyPayload) &&
      legacyPayload.decisions.length === 2 &&
      legacyPayload.decisions.every((d) => d.action === 'accept'),
    'S4 (draft-legacy): legacy draft confirms cleanly with expected POST JSON payload',
  )
  await checkDesktopFit('S4 /rules/contracts?id=draft-legacy')

  // =========================================================================
  // Global Health Checks
  // =========================================================================
  check(unexpectedWrites.length === 0, `no unexpected writes (${unexpectedWrites.join(', ')})`)
  check(pageErrors.length === 0, `no uncaught pageerror (${pageErrors.join('; ')})`)
  check(consoleErrors.length === 0, `no console.error (${consoleErrors.join('; ')})`)

  return checks
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runPC('frontend_rule1225', testRule1225).catch((err) => {
    console.error('FAIL: frontend_rule1225:', err?.stack || err)
    process.exitCode = 1
  })
}
