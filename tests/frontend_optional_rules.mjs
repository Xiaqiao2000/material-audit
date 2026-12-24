// PC only. Intercept every API request, including audit submissions, with synthetic fixtures.
export default async function optionalRules(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/material-audit)?$/.test(base)) throw Error('requires a local build')
  const checks = [], errors = []
  const check = (ok, label) => { if (!ok) throw Error(label); checks.push(label) }
  const model = { id: 'model', name: '合成模型', enabled: true, is_default_audit: true, capabilities: { supports_text: true } }
  const files = ['验收记录.txt', '巡检清单.txt'].map((name, index) => ({
    id: 'file' + index, name, purpose: 'delivery', char_count: 45, parse_status: 'parsed', size: 123, pages: 1,
  }))
  const tags = ['通用', '服务专项', '培训专项', '停用专项'].map((name, i) => ({
    id: ['g', 'a', 'b', 'd'][i], name, is_global: i === 0, status: i === 3 ? 'disabled' : 'active',
  }))
  const version = (id, name, status = 'published') => ({ id, name, tag_id: id[0], status, is_latest: status === 'published' })
  const versions = [version('g1', '通用规则'), version('a2', '服务现版'), version('a1', '服务旧版', 'archived'),
    version('b0', '培训草稿', 'draft'), version('b1', '培训现版'), version('d1', '停用规则')]
  const point = (id, title, standard = title) => ({
    id, title, standard, version_id: id.slice(0, 2), code: 'CHECK-' + id.toUpperCase(), category: '完整性',
    rule_type: id.endsWith('m') ? 'mandatory' : 'custom', requires_contract_basis: false, severity: 'normal',
  })
  const baseline = id => ['日期必审', '齐备必审', '范围必审', '一致性必审'].map((title, n) =>
    point(id + n + 'm', (id === 'g2' ? '新版' : '') + title))
  const points = {
    g2: [...baseline('g2'), point('g2x', '新版日期附件')],
    g1: [...baseline('g1'), point('g1x', '日期附件'), point('g1y', '签署地点')],
    a2: [point('a2m', '服务必审'), point('a2x', '工单反馈', '核对双方回执'), point('a2y', '巡检记录')],
    a1: [point('a1m', '旧版必审'), point('a1x', '旧版回访'), point('a1y', '旧版投诉')],
    b1: [point('b1m', '培训必审'), point('b1x', '培训签到'), point('b1y', '培训照片')],
    b0: [point('b0x', '未发布项目')], d1: [point('d1x', '停用项目')],
  }
  let noOptions = false, expired = false, archiveOnly = false, disabled = false
  const mandatoryOnly = Array.from({ length: 30 }, (_, i) => point('a2-' + i + 'm', '专项检查第' + (i + 1) + '条'))
  const getPoints = id => noOptions && id === 'a2' ? mandatoryOnly : points[id].filter(p => !noOptions || p.rule_type === 'mandatory')
  let globalMandatory = points.g1.slice(0, 4)
  let noMatch = false
  page.on('pageerror', e => errors.push(e.message))
  await page.addInitScript(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-session'))
  await page.route(base + '/api/**', route => {
    const req = route.request()
    const url = new URL(req.url())
    const path = url.pathname.split('/api/')[1]
    const ok = data => route.fulfill({ json: { code: 0, data } })
    const list = items => ok({ items, total: items.length, page: 1, page_size: 100 })
    if (path === 'auth/me') return ok({ id: 'user', username: 'test', display_name: '合成用户', role: 'user', status: 'active' })
    if (path === 'models') return list([model])
    if (path === 'approval-projects') return list([{ id: 'project', name: '合成项目', formal: true }])
    if (path === 'approvals/returned') return ok({ id: 'returned', title: '合成退回单', status: 'returned',
      can_resubmit: true, project_id: 'project', project_name: '合成项目', source_kind: 'audit', source_id: 'history',
      version: 1, submitter: {}, items: [], files: [], history: [] })
    if (path === 'materials') return list(files)
    if (path.startsWith('materials/')) return ok(files.find(f => f.id === path.split('/')[1]))
    if (path === 'tags') return list(tags)
    if (path === 'rules/mandatory') return list(globalMandatory)
    const available = versions.filter(v => (!expired || v.id !== 'a1') &&
      (!archiveOnly || v.id !== 'a2') && (!disabled || v.tag_id !== 'a'))
    if (path === 'rule-versions') {
      const tag = url.searchParams.get('tag_id')
      return list(available.filter(v => !tag || tag === v.tag_id))
    }
    if (/^rule-versions\/\w+\/points$/.test(path)) return list(getPoints(path.split('/')[1]))
    if (path === 'audits/recommend') {
      const { material_ids } = req.postDataJSON()
      return ok({ material_count: material_ids.length, contract_count: 0, archive_count: 0, contract_files: [],
        global_mandatory_points: globalMandatory,
        matched_tags: noMatch ? [] : [{ tag_id: 'a', tag_name: '服务专项', recommended_version_id: archiveOnly ? '' : 'a2',
          available_versions: available.filter(v => v.tag_id === 'a'),
          mandatory_points: getPoints('a2').filter(p => p.rule_type === 'mandatory'),
          custom_points: getPoints('a2').filter(p => p.rule_type === 'custom') }] })
    }
    if (path === 'audits/history') return ok({ id: 'history', status: 'completed', title: '历史合成报告',
      mode: 'audit', model, materials: [files[0]], contracts: [], rule_versions: versions.filter(v => ['g1','a1'].includes(v.id)),
      points: [...points.g1.slice(0, 5), ...points.a1.slice(0, 2)] })
    if (path === 'approval-source/audit/history') return ok({ has_approval: false })
    if (req.method() === 'POST' && (path === 'audits' || path === 'audits/history/reaudit')) {
      if (globalMandatory[0].version_id === 'g2' && req.postDataJSON().selections.some(s => s.version_id === 'g1')) {
        return route.fulfill({ status: 409, json: { code: 'rules_changed', message: '通用版本已更新',
          details: { invalid_version_ids: ['g1'], invalid_point_ids: [] } } })
      }
      if (expired && req.postDataJSON().selections.some(s => s.version_id === 'a1')) {
        return route.fulfill({ status: 409, json: { code: 'rules_changed', message: '旧版已停用',
          details: { invalid_version_ids: ['a1'], invalid_point_ids: ['a1x'] } } })
      }
      // Keep the form mounted to compare successive choices without creating any jobs.
      return route.fulfill({ status: 503, json: { code: 'service_unavailable', message: '合成提交' } })
    }
    if (req.method() !== 'GET') errors.push('unexpected write ' + path)
    return list([])
  })

  const button = name => page.getByRole('button', { name, exact: true })
  const drawer = page.getByRole('dialog', { name: '审核规则', exact: true })
  const picker = page.locator('.optional-picker')
  const search = picker.locator('input[placeholder="搜索规则名称、编号、分类或标准"]')
  const row = title => picker.locator('.optional-row .el-checkbox').filter({ hasText: title })
  const checked = title => row(title).getByRole('checkbox').isChecked()
  const open = async () => {
    await page.locator('[data-edit-rules]').click()
    await picker.waitFor()
  }
  const close = async () => {
    await drawer.getByRole('button', { name: '完成' }).click()
    await drawer.waitFor({ state: 'hidden' })
  }
  const ready = async () => page.locator('[data-execute-submit]:not([disabled])').waitFor()
  const submit = page.locator('[data-execute-submit]')
  const summary = page.locator('.rules-summary')
  const send = async (action = submit, path = 'audits', confirm = false) => {
    const response = page.waitForResponse(r => r.url() === base + '/api/' + path && r.request().method() === 'POST')
    await action.click()
    if (confirm) await button('继续提交').click()
    return (await response).request().postDataJSON()
  }
  const expectSelections = (body, expected, label) => {
    const actual = body.selections.map(s => [s.tag_id, s.version_id, ...s.point_ids.slice().sort()].join('/')).sort()
    check(JSON.stringify(actual) === JSON.stringify(expected) && body.selections.every(s =>
      s.tag_id === 'g' ? !('selection_mode' in s) : s.selection_mode === 'explicit'), label)
  }
  const start = async () => {
    await page.goto(base + '/audits/new?material_ids=file0')
    await ready()
    await open()
  }
  await start()
  check(await summary.getByText('已选 4 项', { exact: true }).isVisible(), 'initial count is the four global mandatory points')
  check(!await checked('日期附件') && !await checked('工单反馈'), 'global and matched custom choices start unchecked')
  check(!await row('日期必审').count() && !await row('齐备必审').count() &&
    !await row('范围必审').count() && !await row('一致性必审').count(), 'all four global mandatory rules stay locked')
  check(!await checked('服务必审'), 'component mandatory point is available and starts unchecked')
  await row('服务必审').click()
  await search.fill('双方回执')
  await row('工单反馈').waitFor()
  check(await picker.locator('.optional-row').count() === 1, 'search matches the rule standard')
  await button('全选当前结果').click()
  await search.fill('CHECK-G1X')
  await row('日期附件').click()
  await search.fill('')
  check(await checked('工单反馈') && await checked('日期附件') && !await checked('巡检记录'),
    'select filtered matches and combine with a global rule by code')
  await picker.locator('.el-select').click()
  await page.getByRole('option', { name: '服务专项' }).click()
  check(await picker.locator('.optional-row').count() === 3 && await checked('服务必审'), 'group filter includes all component types')
  await button('取消当前结果').click()
  check(!await checked('工单反馈') && !await checked('服务必审'), 'clear current results only')
  await row('工单反馈').click()
  await button('浏览其他专项').click()
  await row('培训签到').waitFor()
  check(!await row('停用项目').count() && !await row('未发布项目').count(), 'disabled tags and drafts stay unavailable')
  await row('培训签到').click()
  check(!await checked('培训必审'), 'choosing an unmatched group does not force its mandatory point')
  await row('培训必审').click()
  await picker.getByText('只看已选', { exact: true }).click()
  check(await picker.locator('.optional-row').count() === 4 && await checked('培训签到') && await checked('培训必审'),
    'selected filter spans global, matched and newly added groups')
  await row('工单反馈').click()
  check(await picker.locator('.optional-row').count() === 3, 'individual deselection removes one filtered row')
  await close()
  check(await summary.getByText('已选 7 项', { exact: true }).isVisible(), 'summary counts four global and three chosen points')
  expectSelections(await send(), ['a/a2', 'b/b1/b1m/b1x', 'g/g1/g1x'], 'only checked IDs are submitted in explicit component mode')

  await button('从资料库选择').click()
  const dialog = page.locator('.el-dialog:visible')
  await dialog.locator('.el-table__row').filter({ hasText: files[1].name }).locator('.el-checkbox').first().click()
  const refreshed = page.waitForResponse(r => r.url() === base + '/api/audits/recommend')
  await dialog.getByRole('button', { name: /加入所选/ }).click()
  await refreshed
  await ready()
  const rematched = await send()
  check(rematched.material_ids.slice().sort().join() === 'file0,file1', 'both files are in the same audit')
  expectSelections(rematched, ['a/a2', 'b/b1/b1m/b1x', 'g/g1/g1x'], 'rematch preserves manual group and deselections')
  await open()
  await row('巡检记录').click()
  await row('服务必审').click()
  await drawer.locator('.tag-card').filter({ hasText: '服务专项' }).locator('.version-bar .el-select').click()
  await page.getByRole('option', { name: /服务旧版/ }).click()
  await row('旧版回访').waitFor()
  check(!await row('巡检记录').count() && !await row('服务必审').count() && !await checked('旧版必审') &&
    !await checked('旧版回访') && await checked('培训签到') && await checked('培训必审'),
    'version switch drops prior IDs and keeps other groups')
  await row('旧版回访').click()
  await row('旧版必审').click()
  await close()
  expired = true
  expectSelections(await send(), ['a/a1/a1m/a1x', 'b/b1/b1m/b1x', 'g/g1/g1x'], 'submission pins chosen archived version')
  await summary.getByText(/旧版已停用/).waitFor()
  check(await submit.isDisabled(), 'stale rule cannot be submitted again')
  await button('重试匹配').click()
  await ready()
  expectSelections(await send(), ['a/a2', 'b/b1/b1m/b1x', 'g/g1/g1x'], 'refresh drops expired version and stale point only')
  await open()
  await search.fill('培训')
  await button('清空自选').click()
  await close()
  check(await summary.getByText('已选 4 项', { exact: true }).isVisible(), 'clear while filtered keeps only global mandatory points')
  expectSelections(await send(), ['a/a2', 'b/b1'], 'clear removes hidden choices and keeps applied groups')
  expired = false
  noOptions = true
  await start()
  check(!await checked('专项检查第1条'), 'all-mandatory component starts unchecked')
  await button('全选当前结果').click()
  await close()
  check(await summary.getByText('已选 34 项', { exact: true }).isVisible(), 'selecting 30 component points adds all to the four global checks')
  expectSelections(await send(), ['a/a2/' + mandatoryOnly.map(p => p.id).sort().join('/')], 'all mandatory component IDs are explicitly submitted')
  await open()
  await button('清空自选').click()
  await row('专项检查第1条').click()
  await close()
  check(await summary.getByText('已选 5 项', { exact: true }).isVisible(), 'one component selection adds one to the four global checks')
  expectSelections(await send(), ['a/a2/a2-0m'], 'one mandatory point can be selected independently')
  await open()
  await button('清空自选').click()
  await close()
  check(await summary.getByText('已选 4 项', { exact: true }).isVisible(), 'clearing an all-mandatory component restores the global baseline')
  expectSelections(await send(), ['a/a2'], 'all component points can be cleared without dropping the version')
  noMatch = true
  await start()
  await picker.getByText(/^当前没有自选规则/).waitFor()
  check(!await picker.locator('.optional-row').count(), 'global-only mandatory baseline shows an explicit empty state')
  await close()
  expectSelections(await send(), [], 'global mandatory-only audit is still available')

  noMatch = false
  noOptions = false
  archiveOnly = true
  await page.goto(base + '/audits/new?material_ids=file0')
  const uncovered = page.locator('[data-uncovered-tags-card]')
  await uncovered.waitFor()
  check(await submit.isDisabled(), 'no recommended version requires acknowledgement or an explicit version')
  await open()
  await button('浏览其他专项').click()
  await row('旧版回访').click()
  await close()
  await ready()
  expectSelections(await send(), ['a/a1/a1x'], 'explicit archived group resolves the uncovered match')
  await open()
  await drawer.locator('.tag-card').getByRole('button', { name: '移除' }).click()
  await close()
  await uncovered.waitFor()
  check(await submit.isDisabled(), 'removing the archived group restores the uncovered warning')
  archiveOnly = false
  await page.goto(base + '/reaudit?parent_audit_id=history')
  const report = button('基于父报告发起复审')
  await row('旧版回访').waitFor()
  check(await checked('旧版必审') && await checked('旧版回访') && !await checked('旧版投诉') &&
    await checked('日期附件') && !await checked('签署地点'),
    'parent snapshot restores the frozen component mandatory and custom points')
  expectSelections(await send(report, 'audits/history/reaudit'), ['a/a1/a1m/a1x', 'g/g1/g1x'],
    'snapshot reaudit explicitly sends the entire frozen selection')
  await row('旧版必审').click()
  await row('日期附件').click()
  expectSelections(await send(report, 'audits/history/reaudit'), ['a/a1/a1x'], 'snapshot reaudit uses the original valid version')
  await page.getByRole('tab', { name: '从资料库新版复审' }).click()
  const add = async file => {
    const matched = page.waitForResponse(r => r.url() === base + '/api/audits/recommend')
    await page.locator('.mat-table .el-table__row').filter({ hasText: file.name }).first()
      .getByRole('button', { name: '加入' }).click()
    await matched
    await page.locator('.submit-footer-bar button:not([disabled])').waitFor()
  }
  await add(files[0])
  check(!await checked('工单反馈') && !await checked('服务必审') && !await checked('日期附件'), 'library starts independently of the parent report')
  await row('工单反馈').click()
  await row('服务必审').click()
  await row('签署地点').click()
  await add(files[1])
  const library = await send(button('按最新解析发起全量复审'), 'audits', true)
  check(library.mode === 'reaudit' && library.material_ids.length === 2, 'library reaudit preserves mode and file selection')
  expectSelections(library, ['a/a2/a2m/a2x', 'g/g1/g1y'], 'library rematch preserves both component types and chosen global options')
  await page.getByRole('tab', { name: '按历史快照复审' }).click()
  check(await checked('旧版回访') && !await checked('旧版必审') && !await checked('日期附件') && !await checked('签署地点'),
    'library choices do not leak into the report tab')
  await page.getByRole('tab', { name: '从资料库新版复审' }).click()
  check(await checked('工单反馈') && await checked('服务必审') && await checked('签署地点'), 'switching back retains library choices')
  archiveOnly = true
  await button('刷新规则与模型').click()
  await page.getByText(/未覆盖专项规则 · 服务专项/).waitFor()
  check(await button('按最新解析发起全量复审').isDisabled() && !await row('旧版回访').count(),
    'losing the published version does not silently select a different archive')
  await button('浏览其他专项').click()
  await row('旧版回访').click()
  check(await button('按最新解析发起全量复审').isEnabled(), 'explicit archive restores coverage on library reaudit')
  archiveOnly = false
  disabled = true
  await button('刷新规则与模型').click()
  await page.getByText(/未覆盖专项规则 · 服务专项/).waitFor()
  check(await button('按最新解析发起全量复审').isDisabled(), 'refresh does not silently drop the last usable version')
  disabled = false
  await button('浏览其他专项').click()
  await row('工单反馈').click()
  check(await button('按最新解析发起全量复审').isEnabled(), 'restoring the matched group clears the warning')
  await page.goto(base + '/audits/new?supersedes_id=returned&auto_submit=false')
  await ready()
  await open()
  check(await checked('旧版必审') && await checked('旧版回访') && await checked('日期附件') && !await checked('旧版投诉'),
    'returned report restores only the original options')
  await row('旧版回访').click()
  await close()
  const supplement = await send()
  expectSelections(supplement, ['a/a1/a1m', 'g/g1/g1x'], 'returned report keeps only the still selected component and global options')
  check(supplement.supersedes_id === 'returned' && supplement.project_id === 'project' && !supplement.auto_submit,
    'returned audit keeps the submission link and routing')
  noMatch = true
  await start()
  await row('日期附件').click()
  await button('浏览其他专项').click()
  await row('培训签到').click()
  await close()
  globalMandatory = points.g2.slice(0, 4)
  expectSelections(await send(), ['b/b1/b1x', 'g/g1/g1x'], 'unmatched audit uses explicitly chosen groups')
  await summary.getByText(/通用版本已更新/).waitFor()
  check(await submit.isDisabled(), 'global version conflict blocks resubmission')
  await button('重试匹配').click()
  await ready()
  await open()
  check(!await checked('新版日期附件') && await checked('培训签到'), 'new baseline does not inherit IDs from the previous version')
  await close()
  expectSelections(await send(), ['b/b1/b1x'], 'after publication only valid choices are submitted')
  check(!errors.length, errors.join(', ') || 'no page errors or unexpected writes')
  return checks
}
