// Synthetic PC browser regression tests for ENGINE-1223-FE (disabled rule version deletion).
// Zero dependency on live backend services, databases, models, or real user data.
//
// Usage:
//   node tests/frontend_rule_delete.mjs

import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { runPC } from './frontend_pc_runner.mjs'

export default async function testRuleVersionDelete(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local loopback URL without a trailing slash is required')
  }

  const checks = []
  const pageErrors = []
  const consoleErrors = []
  const unexpectedWrites = []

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

  const now = '2026-12-23T10:30:00Z'

  const tags = [
    {
      id: 'tag-global',
      name: '通用',
      keywords: [],
      description: '系统全局必审基线',
      status: 'active',
      is_global: true,
      can_delete: false,
    },
    {
      id: 'tag-spec',
      name: '数据库专项',
      keywords: ['数据库', '巡检'],
      description: '合成数据库运维专项',
      status: 'active',
      is_global: false,
      can_delete: false,
    },
    {
      id: 'tag-solo',
      name: '单版本停用专项',
      keywords: ['单版'],
      description: '用于验证删除最后版本后清空选中态',
      status: 'active',
      is_global: false,
      can_delete: false,
    },
    {
      id: 'tag-legacy',
      name: '旧端兼容专项',
      keywords: ['兼容'],
      description: '模拟旧端未下发 can_delete 字段',
      status: 'active',
      is_global: false,
      can_delete: false,
    },
  ]

  let versions = [
    // Global tag
    {
      id: 'v-glb-pub',
      tag_id: 'tag-global',
      name: '通用基线 v2',
      status: 'published',
      is_latest: true,
      can_delete: false,
      updated_at: now,
    },
    {
      id: 'v-glb-dis-prot',
      tag_id: 'tag-global',
      name: '通用内置保护停用版',
      status: 'disabled',
      is_latest: false,
      can_delete: false,
      updated_at: now,
    },
    {
      id: 'v-glb-dis-409',
      tag_id: 'tag-global',
      name: '通用停用冲突版',
      status: 'disabled',
      is_latest: false,
      can_delete: true,
      updated_at: now,
    },

    // Specialty tag
    {
      id: 'v-sp-pub',
      tag_id: 'tag-spec',
      name: '数据库现行版 v3',
      status: 'published',
      is_latest: true,
      can_delete: false,
      updated_at: now,
    },
    {
      id: 'v-sp-arch',
      tag_id: 'tag-spec',
      name: '数据库归档版 v2',
      status: 'archived',
      is_latest: false,
      can_delete: false,
      updated_at: now,
    },
    {
      id: 'v-sp-dis-latest',
      tag_id: 'tag-spec',
      name: '数据库异常当前停用版',
      status: 'disabled',
      is_latest: true,
      can_delete: true,
      updated_at: now,
    },
    {
      id: 'v-sp-dis-ok',
      tag_id: 'tag-spec',
      name: '数据库停用旧版 v1',
      status: 'disabled',
      is_latest: false,
      can_delete: true,
      updated_at: now,
    },
    {
      id: 'v-sp-draft',
      tag_id: 'tag-spec',
      name: '数据库草稿 v4',
      status: 'draft',
      is_latest: false,
      can_delete: true,
      updated_at: now,
    },
    {
      id: 'v-sp-dis-gone409',
      tag_id: 'tag-spec',
      name: '数据库并发已删停用版',
      status: 'disabled',
      is_latest: false,
      can_delete: true,
      updated_at: now,
    },

    // Solo tag (only one disabled version)
    {
      id: 'v-solo-dis',
      tag_id: 'tag-solo',
      name: '唯一停用版 v1',
      status: 'disabled',
      is_latest: false,
      can_delete: true,
      updated_at: now,
    },

    // Legacy tag (without can_delete property)
    {
      id: 'v-leg-draft',
      tag_id: 'tag-legacy',
      name: '旧端草稿 v1',
      status: 'draft',
      is_latest: false,
      updated_at: now,
    },
    {
      id: 'v-leg-dis',
      tag_id: 'tag-legacy',
      name: '旧端停用版 v0',
      status: 'disabled',
      is_latest: false,
      updated_at: now,
    },
  ]

  const makePoint = (id, versionId, code, title, ruleType = 'mandatory') => ({
    id,
    version_id: versionId,
    code,
    title,
    rule_type: ruleType,
    category: '合成核验',
    severity: 'major',
    standard: `${title}判定标准`,
    evidence_guidance: '',
    contract_basis: '',
    requires_contract_basis: false,
    suggestion: '按规范补齐材料',
  })

  const pointsByVersion = {
    'v-glb-pub': [
      makePoint('p-gp-1', 'v-glb-pub', 'GLB-01', '通用齐备性必审'),
      makePoint('p-gp-2', 'v-glb-pub', 'GLB-02', '通用时间链必审'),
    ],
    'v-glb-dis-prot': [makePoint('p-gdp-1', 'v-glb-dis-prot', 'GLB-OLD-01', '内置必审受保护点')],
    'v-glb-dis-409': [makePoint('p-g409-1', 'v-glb-dis-409', 'GLB-409-01', '刷新前通用停用点')],
    'v-sp-pub': [makePoint('p-sp-1', 'v-sp-pub', 'DB-301', '现行版备份策略核对')],
    'v-sp-arch': [makePoint('p-sa-1', 'v-sp-arch', 'DB-201', '归档版巡检核对')],
    'v-sp-dis-latest': [makePoint('p-sdl-1', 'v-sp-dis-latest', 'DB-L01', '异常当前版核对点')],
    'v-sp-dis-ok': [
      makePoint('p-sdo-1', 'v-sp-dis-ok', 'DB-101', '旧停用版主备切换核对'),
      makePoint('p-sdo-2', 'v-sp-dis-ok', 'DB-102', '旧停用版慢查询核对', 'custom'),
    ],
    'v-sp-draft': [makePoint('p-sd-1', 'v-sp-draft', 'DB-401', '草稿新增容灾核对', 'custom')],
    'v-sp-dis-gone409': [makePoint('p-sg-1', 'v-sp-dis-gone409', 'DB-G01', '并发已删旧要点')],
    'v-solo-dis': [makePoint('p-solo-1', 'v-solo-dis', 'SOLO-01', '唯一停用版审核点')],
    'v-leg-draft': [makePoint('p-ld-1', 'v-leg-draft', 'LEG-01', '旧端草稿审核点', 'custom')],
    'v-leg-dis': [makePoint('p-l0-1', 'v-leg-dis', 'LEG-00', '旧端停用审核点')],
  }

  const deleteCalls = []
  const versionListCalls = []
  const pointListCalls = []
  let delayedDeleteGate = null

  page.on('pageerror', (err) => pageErrors.push(err.message))
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      const text = msg.text()
      // Ignore Chromium's default network-layer log for intentional 409 conflict mocks
      if (!text.includes('status of 409')) {
        consoleErrors.push(text)
      }
    }
  })

  await page.addInitScript(() => {
    sessionStorage.setItem('ai_audit_session_token', 'synthetic-rule-delete-token')
  })

  await page.route(base + '/api/**', async (route) => {
    const req = route.request()
    const method = req.method()
    const url = new URL(req.url())
    const apiPath = url.pathname.split('/api/')[1] || ''
    const ok = (data) => route.fulfill({ status: 200, json: { code: 0, message: 'ok', data } })
    const list = (items) => ok({ items, total: items.length, page: 1, page_size: 100 })

    if (method === 'GET' && apiPath === 'auth/me') {
      return ok({
        id: 'qa-rules-user',
        username: 'qa_rules',
        display_name: '规则验收员',
        role: 'user',
        status: 'active',
      })
    }
    if (method === 'GET' && apiPath === 'tags') {
      return list(tags)
    }
    if (method === 'GET' && apiPath === 'rules/mandatory') {
      return list(pointsByVersion['v-glb-pub'] ?? [])
    }
    if (method === 'GET' && apiPath === 'rule-versions') {
      const tagId = url.searchParams.get('tag_id') || ''
      versionListCalls.push(tagId)
      const matched = versions.filter((v) => !tagId || v.tag_id === tagId)
      return list(matched)
    }
    const pointsMatch = method === 'GET' && apiPath.match(/^rule-versions\/([^/]+)\/points$/)
    if (pointsMatch) {
      const verId = decodeURIComponent(pointsMatch[1])
      pointListCalls.push(verId)
      return list(pointsByVersion[verId] ?? [])
    }

    const delMatch = method === 'DELETE' && apiPath.match(/^rule-versions\/([^/]+)$/)
    if (delMatch) {
      const verId = decodeURIComponent(delMatch[1])
      deleteCalls.push(verId)

      if (verId === 'v-glb-dis-409') {
        // Backend rejects with 409 global mandatory baseline protection and updates authoritative state
        versions = versions.map((v) =>
          v.id === 'v-glb-dis-409' ? { ...v, can_delete: false } : v,
        )
        pointsByVersion['v-glb-dis-409'] = [
          makePoint('p-g409-2', 'v-glb-dis-409', 'GLB-409-02', '409刷新后最新受保护点'),
        ]
        return route.fulfill({
          status: 409,
          json: { code: 'conflict', message: '通用必审基线受保护，无法删除' },
        })
      }

      if (verId === 'v-sp-dis-gone409') {
        // Simulate concurrent deletion by another operator before this request arrived
        versions = versions.filter((v) => v.id !== 'v-sp-dis-gone409')
        delete pointsByVersion['v-sp-dis-gone409']
        return route.fulfill({
          status: 409,
          json: { code: 'conflict', message: '该规则版本状态已变更或已删除，请刷新' },
        })
      }

      if (verId === 'v-sp-dis-ok' && delayedDeleteGate) {
        await delayedDeleteGate.promise
      }

      versions = versions.filter((v) => v.id !== verId)
      delete pointsByVersion[verId]
      return ok({ id: verId, deleted: true })
    }

    if (method !== 'GET') {
      unexpectedWrites.push(`${method} ${apiPath}`)
      return route.fulfill({ status: 500, json: { code: 'unexpected', message: 'unexpected write' } })
    }

    return list([])
  })

  // Helper locators
  const tagRow = (tagName) => page.locator('.tag-tree-row').filter({ hasText: tagName }).first()
  const versionRow = (verName) => page.locator('.version-child-row').filter({ hasText: verName }).first()
  const workspaceCrumb = page.locator('.crumb-version')
  const workspaceActions = page.locator('.workspace-actions')
  const disabledDeleteBtn = workspaceActions.locator('[data-delete-rule-version="disabled"]')
  const moreBtn = workspaceActions.locator('[data-version-more-btn]')

  async function ensureTagExpanded(tagName) {
    const row = tagRow(tagName)
    await row.waitFor()
    const expanded = await row.getAttribute('aria-expanded')
    if (expanded !== 'true') {
      await row.click()
    }
  }

  async function selectVersion(tagName, verName) {
    await ensureTagExpanded(tagName)
    const child = versionRow(verName)
    await child.waitFor()
    await child.click()
    await workspaceCrumb.filter({ hasText: verName }).waitFor()
  }

  async function assertNoDeleteExposed(label) {
    check((await disabledDeleteBtn.count()) === 0, `${label}: no disabled delete button in toolbar`)
    await moreBtn.click()
    const visibleMenu = page.locator('.el-dropdown-menu:visible').last()
    await visibleMenu.waitFor()
    const menuText = await visibleMenu.innerText()
    check(
      !menuText.includes('删除草稿') && !menuText.includes('删除停用版本') && !menuText.includes('删除版本'),
      `${label}: no delete option inside dropdown menu`,
    )
    await page.keyboard.press('Escape')
    await page.waitForTimeout(80)
  }

  // Navigate with initial query pointing to the disabled version we will later delete (tests URL cleanup too)
  await page.goto(base + '/rules?tag_id=tag-spec&version_id=v-sp-dis-ok')
  await workspaceCrumb.filter({ hasText: '数据库停用旧版 v1' }).waitFor()
  await checkDesktopFit('initial-disabled-version')

  // =========================================================================
  // 1. Visibility Matrix: published / archived / is_latest / can_delete:false / legacy disabled
  // =========================================================================
  await selectVersion('通用', '通用基线 v2')
  await assertNoDeleteExposed('global published latest baseline')

  await selectVersion('通用', '通用内置保护停用版')
  await assertNoDeleteExposed('disabled with can_delete:false (builtin protected)')

  await selectVersion('数据库专项', '数据库现行版 v3')
  await assertNoDeleteExposed('specialty published latest')

  await selectVersion('数据库专项', '数据库归档版 v2')
  await assertNoDeleteExposed('specialty archived')

  await selectVersion('数据库专项', '数据库异常当前停用版')
  await assertNoDeleteExposed('disabled with is_latest:true (defensive)')

  await selectVersion('旧端兼容专项', '旧端停用版 v0')
  await assertNoDeleteExposed('legacy disabled missing can_delete')

  // =========================================================================
  // 2. 409 Conflict (Global Mandatory Baseline Protection) + Auto Refresh
  // =========================================================================
  await selectVersion('通用', '通用停用冲突版')
  await page.locator('.points-table').getByText('刷新前通用停用点', { exact: true }).waitFor()
  check(await disabledDeleteBtn.isVisible(), 'disabled version with can_delete:true shows delete button')

  const vCallsBefore409 = versionListCalls.length
  const pCallsBefore409 = pointListCalls.length
  await disabledDeleteBtn.click()
  const confirmBox409 = page.locator('.el-message-box')
  await confirmBox409.waitFor()
  const confirmText409 = await confirmBox409.innerText()
  check(
    confirmText409.includes('将从管理列表移除整版及下属全部审核点；原有历史审核报告与合同追溯记录将完整保留'),
    'disabled delete confirm dialog displays exact scope and retention notice',
  )
  await confirmBox409.getByRole('button', { name: '确认删除' }).click()
  await page.locator('.el-message--error').filter({ hasText: '通用必审基线受保护，无法删除' }).waitFor()
  check(true, '409 server error toast shown for protected baseline')

  // Wait for auto-refresh of versions and points
  await page.locator('.points-table').getByText('409刷新后最新受保护点', { exact: true }).waitFor()
  check(
    versionListCalls.slice(vCallsBefore409).includes('tag-global'),
    '409 failure triggers version list refresh for current tag',
  )
  check(
    pointListCalls.slice(pCallsBefore409).includes('v-glb-dis-409'),
    '409 failure triggers points refresh for active valid version',
  )
  check(
    (await disabledDeleteBtn.count()) === 0,
    'after 409 refresh flips can_delete to false, delete button disappears',
  )

  // =========================================================================
  // 3. Cancel Confirmation + Double-Click Prevention + Disabled Delete Success + State Cleanup
  // =========================================================================
  await selectVersion('数据库专项', '数据库停用旧版 v1')
  await page.locator('.points-table').getByText('旧停用版主备切换核对').waitFor()

  // Apply a local keyword filter to verify cleanup after deleting the selected version
  const pointSearchInput = page.locator('.keyword-filter input')
  await pointSearchInput.fill('主备切换')
  check((await pointSearchInput.inputValue()) === '主备切换', 'local point filter set before delete')

  // Open & close RuleImportDialog to ensure it mounts before delete
  await page.getByRole('button', { name: '导入审核规则' }).click()
  const importDialog = page.getByRole('dialog', { name: '导入审核规则' })
  await importDialog.waitFor()
  await importDialog.getByRole('button', { name: '取消' }).click()
  await importDialog.waitFor({ state: 'hidden' })

  // Test Cancel: must not send DELETE
  const delCountBeforeCancel = deleteCalls.length
  await disabledDeleteBtn.click()
  const cancelBox = page.locator('.el-message-box')
  await cancelBox.waitFor()
  await cancelBox.getByRole('button', { name: '取消' }).click()
  await cancelBox.waitFor({ state: 'hidden' })
  check(deleteCalls.length === delCountBeforeCancel, 'canceling disabled version delete sends no DELETE request')

  // Test Double-Click Prevention during in-flight DELETE
  let releaseDelete
  delayedDeleteGate = {
    promise: new Promise((resolve) => {
      releaseDelete = resolve
    }),
  }

  await disabledDeleteBtn.click()
  const okBox = page.locator('.el-message-box')
  await okBox.waitFor()
  const okBoxText = await okBox.innerText()
  check(
    okBoxText.includes('数据库停用旧版 v1') &&
      okBoxText.includes('将从管理列表移除整版及下属全部审核点；原有历史审核报告与合同追溯记录将完整保留'),
    'disabled delete confirm dialog includes version name and full retention scope',
  )

  const delCallsBefore = deleteCalls.filter((id) => id === 'v-sp-dis-ok').length
  await okBox.getByRole('button', { name: '确认删除' }).click()
  await okBox.waitFor({ state: 'hidden' })

  // Wait until the DELETE request is in flight and verify button is disabled/loading
  await page.waitForFunction(() => {
    const btn = document.querySelector('[data-delete-rule-version="disabled"]')
    return Boolean(btn && (btn.hasAttribute('disabled') || btn.classList.contains('is-disabled')))
  })
  check(await disabledDeleteBtn.isDisabled(), 'delete button is disabled while DELETE request is in flight')

  // Force-click attempt while in-flight must NOT fire a duplicate DELETE
  await disabledDeleteBtn.click({ force: true })
  await page.waitForTimeout(80)
  const delCallsDuring = deleteCalls.filter((id) => id === 'v-sp-dis-ok').length
  check(delCallsDuring === delCallsBefore + 1, 'duplicate click during in-flight DELETE sends only 1 request')

  // Release the in-flight DELETE and verify transition to recommended remaining version
  const pCallsBeforeSwitch = pointListCalls.length
  releaseDelete()
  delayedDeleteGate = null

  await page.locator('.el-message--success').filter({ hasText: '停用版本已删除' }).waitFor()
  await workspaceCrumb.filter({ hasText: '数据库现行版 v3' }).waitFor()
  await page.locator('.points-table').getByText('现行版备份策略核对').waitFor()
  check(
    (await versionRow('数据库停用旧版 v1').count()) === 0,
    'deleted disabled version is removed from tag tree',
  )
  check(
    pointListCalls.slice(pCallsBeforeSwitch).includes('v-sp-pub'),
    'deleting selected disabled version switches to recommended remaining version and refreshes points',
  )
  check(
    (await pointSearchInput.inputValue()) === '',
    'stale local point filter is cleared after deleting selected version',
  )
  check(
    !new URL(page.url()).searchParams.has('version_id'),
    'stale version_id query param is cleaned after deleting that version',
  )
  await checkDesktopFit('after-disabled-delete-switch')

  // =========================================================================
  // 4. 409 When Version Already Vanished on Server -> Auto Switch & Cleanup
  // =========================================================================
  await selectVersion('数据库专项', '数据库并发已删停用版')
  await page.locator('.points-table').getByText('并发已删旧要点').waitFor()
  await disabledDeleteBtn.click()
  const goneBox = page.locator('.el-message-box')
  await goneBox.waitFor()
  await goneBox.getByRole('button', { name: '确认删除' }).click()
  await page.locator('.el-message--error').filter({ hasText: '该规则版本状态已变更或已删除' }).waitFor()
  await workspaceCrumb.filter({ hasText: '数据库现行版 v3' }).waitFor()
  await page.locator('.points-table').getByText('现行版备份策略核对').waitFor()
  check(
    (await versionRow('数据库并发已删停用版').count()) === 0,
    '409 vanished version is dropped on refresh and selection switches to valid version',
  )

  // =========================================================================
  // 5. Draft Delete Original Behavior (can_delete: true)
  // =========================================================================
  await selectVersion('数据库专项', '数据库草稿 v4')
  await page.locator('.points-table').getByText('草稿新增容灾核对').waitFor()
  check((await disabledDeleteBtn.count()) === 0, 'draft does not render disabled-version delete button')
  await moreBtn.click()
  const draftDeleteItem = page.locator('.el-dropdown-menu:visible [data-delete-rule-version="draft"]').last()
  await draftDeleteItem.waitFor()
  await draftDeleteItem.click()
  const draftBox = page.locator('.el-message-box')
  await draftBox.waitFor()
  const draftBoxText = await draftBox.innerText()
  check(
    draftBoxText.includes('确定删除草稿「数据库草稿 v4」及其全部要点吗？'),
    'draft delete retains original confirmation message',
  )
  await draftBox.getByRole('button', { name: '删除', exact: true }).click()
  await page.locator('.el-message--success').filter({ hasText: '草稿已删除' }).waitFor()
  await workspaceCrumb.filter({ hasText: '数据库现行版 v3' }).waitFor()
  check(
    (await versionRow('数据库草稿 v4').count()) === 0 && deleteCalls.includes('v-sp-draft'),
    'draft delete removes version and switches to remaining version',
  )

  // =========================================================================
  // 6. Legacy Missing can_delete: Draft Still Deletable, Disabled Still Hidden
  // =========================================================================
  await selectVersion('旧端兼容专项', '旧端草稿 v1')
  await page.locator('.points-table').getByText('旧端草稿审核点').waitFor()
  await moreBtn.click()
  const legacyDraftDeleteItem = page
    .locator('.el-dropdown-menu:visible [data-delete-rule-version="draft"]')
    .last()
  await legacyDraftDeleteItem.waitFor()
  await legacyDraftDeleteItem.click()
  const legDraftBox = page.locator('.el-message-box')
  await legDraftBox.waitFor()
  await legDraftBox.getByRole('button', { name: '删除', exact: true }).click()
  await page.locator('.el-message--success').filter({ hasText: '草稿已删除' }).waitFor()
  await workspaceCrumb.filter({ hasText: '旧端停用版 v0' }).waitFor()
  check(
    (await versionRow('旧端草稿 v1').count()) === 0 && deleteCalls.includes('v-leg-draft'),
    'legacy draft without can_delete remains deletable and falls back to remaining version',
  )
  await assertNoDeleteExposed('legacy disabled after draft delete still hides delete')

  // Verify RuleImportDialog after draft deletion no longer offers deleted draft
  await page.getByRole('button', { name: '导入审核规则' }).click()
  const importDialogAfter = page.getByRole('dialog', { name: '导入审核规则' })
  await importDialogAfter.waitFor()
  const importText = await importDialogAfter.innerText()
  check(!importText.includes('旧端草稿 v1'), 'import dialog does not retain deleted draft version')
  await importDialogAfter.getByRole('button', { name: '取消' }).click()
  await importDialogAfter.waitFor({ state: 'hidden' })

  // =========================================================================
  // 7. Delete Last Remaining Version in Tag -> Empty Selection & Cleared Points
  // =========================================================================
  await selectVersion('单版本停用专项', '唯一停用版 v1')
  await page.locator('.points-table').getByText('唯一停用版审核点').waitFor()
  await disabledDeleteBtn.click()
  const soloBox = page.locator('.el-message-box')
  await soloBox.waitFor()
  await soloBox.getByRole('button', { name: '确认删除' }).click()
  await page.locator('.el-message--success').filter({ hasText: '停用版本已删除' }).waitFor()
  await page.locator('.workspace-panel').getByText('暂无规则版本，发布后才会用于审核').waitFor()
  check(
    (await page.locator('.points-table').count()) === 0,
    'deleting last version in tag clears selected version and points table',
  )
  check(
    (await page.locator('.workspace-panel').innerText()).includes('单版本停用专项') &&
      !(await page.locator('.workspace-panel').innerText()).includes('唯一停用版 v1') &&
      !(await page.locator('.workspace-panel').innerText()).includes('唯一停用版审核点'),
    'no stale deleted version name or points remain after emptying tag',
  )
  await checkDesktopFit('after-last-version-deleted')

  // =========================================================================
  // 8. Global Health Checks
  // =========================================================================
  check(pageErrors.length === 0, `no uncaught pageerror (${pageErrors.join('; ')})`)
  check(consoleErrors.length === 0, `no unexpected console.error (${consoleErrors.join('; ')})`)
  check(unexpectedWrites.length === 0, `no unexpected write requests (${unexpectedWrites.join('; ')})`)

  return checks
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  runPC('frontend_rule_delete', testRuleVersionDelete).catch((err) => {
    console.error('FAIL: frontend_rule_delete:', err?.stack || err)
    process.exitCode = 1
  })
}
