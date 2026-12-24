// PC workflow against synthetic, intercepted responses. Never submit to a live project.
export default async function execute(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/material-audit)?$/.test(base)) throw Error('requires a local build')
  const checks = [], errors = [], sent = [], uploads = []
  const check = (value, label) => { if (!value) throw Error(label); checks.push(label) }
  const actor = { id: 'user', username: 'test', display_name: '验收人员', role: 'user', status: 'active' }
  const project = { id: 'p', name: '维保验收', manager_name: '责任经理', formal: true }
  const model = { id: 'm', name: '测试文本模型', enabled: true, is_default_audit: true,
    capabilities: { supports_text: true }, model_id: 'fixture', url: 'https://gateway.example/v1/chat/completions' }
  const file = id => ({
    id, name: ({ a: '巡检报告.docx', b: '服务总结.pdf', c: '服务合同.pdf', x: '待核合同.pdf' })[id],
    revision_id: 'new', purpose: ['c', 'x'].includes(id) ? 'contract' : 'delivery',
    char_count: id === 'x' ? 0 : 1200, parse_status: id === 'x' ? 'failed' : 'parsed', size: 600, pages: 3,
  })
  const point = id => ({ id, title: id, severity: 'normal', category: '核对',
    rule_type: id === '自选项' ? 'custom' : 'mandatory', version_id: id === '通用项' ? 'g' : 'v' })
  const tag = { tag_id: 'tag', tag_name: '服务核验', recommended_version_id: 'v',
    available_versions: [{ id: 'v', name: '维保规则', status: 'published', is_latest: true }],
    mandatory_points: [point('必审项')], custom_points: [point('自选项')] }
  const trace = 'f'.repeat(32)
  let conflict = false, disconnect = false
  page.on('pageerror', e => errors.push(e.message))
  await page.addInitScript(() => sessionStorage.setItem('ai_audit_session_token', 'synthetic-session'))
  await page.route(base + '/api/**', async route => {
    const req = route.request()
    const path = req.url().split('/api/')[1].split('?')[0]
    const ok = data => route.fulfill({ json: { code: 0, data } })
    const list = items => ok({ items, total: items.length, page: 1, page_size: 30 })
    if (path === 'auth/me') return ok(actor)
    if (path === 'models') return list([model])
    if (path === 'approval-projects') return list([project])
    if (path === 'folders') return list([{ id: 'f', name: '指定存入目录' }])
    if (path === 'materials') return list(['a','b','c'].map(file))
    if (path === 'materials/upload') {
      const data = req.postDataBuffer().toString()
      const id = data.includes('name="purpose"\r\n\r\ncontract') ? 'c' : 'a'
      uploads.push({ id, stored: data.includes('name="folder_id"\r\n\r\nf') })
      return ok({ operation_id: 'op-' + id, files: [{ material_id: id }] })
    }
    if (path.startsWith('materials/')) return ok(file(path.split('/')[1]))
    if (path.startsWith('records/op-')) {
      const id = path.at(-1)
      return ok({ id: path.slice(8), type: 'upload', status: 'completed', material_ids: [id],
        files: [{ material_id: id, name: file(id).name, action: 'created', status: 'parsed' }] })
    }
    if (path === 'approvals/old') return ok({ id: 'old', title: '历史单', status: 'returned', version: 1,
      can_resubmit: true, project_id: 'p', project_name: project.name, source_kind: 'audit', source_id: 'r',
      scope_stage: 'pre_signature', submitter: actor, items: [], files: [], history: [] })
    if (path === 'audits/r') return ok({ id: 'r', title: '退回补件', review_stage: 'pre_signature', model,
      materials: [{ material_id: 'a', name: file('a').name, revision_id: 'old' }], contracts: [], points: [], rule_versions: [] })
    if (path === 'audits/recommend') {
      const { material_ids: ids, contract_material_ids: contracts } = req.postDataJSON()
      return ok({ material_count: ids.length, contract_count: contracts.length, archive_count: 0,
        contract_files: contracts.map(file), global_mandatory_points: [point('通用项')], matched_tags: [tag] })
    }
    if (path === 'audits') {
      sent.push({ body: req.postDataJSON(), key: req.headers()['idempotency-key'], action: req.headers()['x-audit-action-id'] })
      if (disconnect) return route.abort('connectionreset')
      return route.fulfill({ status: conflict ? 409 : 503, headers: { 'x-request-id': trace },
        json: conflict ? { code: 'conflict', message: '测试版本失效', details: { invalid_version_ids: ['v'] } } :
          { code: 'service_unavailable', message: '测试暂不可用' } })
    }
    if (req.method() !== 'GET') errors.push('unexpected request ' + path)
    return list([])
  })
  const button = name => page.getByRole('button', { name, exact: true })
  const submit = page.locator('[data-execute-submit]')
  const drawer = page.getByRole('dialog', { name: '审核规则', exact: true })
  const ready = async () => page.locator('[data-execute-submit]:not([disabled])').waitFor()
  const go = async query => {
    await page.goto(base + '/audits/new' + query)
    await page.locator('.audit-execute:not(.el-loading-parent--relative)').waitFor()
    await page.getByText(model.name, { exact: true }).first().waitFor()
  }
  const hasOnlyReview = body => !('strict_full_text' in body) && !('fast_full_text' in body)
  const send = async () => {
    await ready()
    const response = page.waitForResponse(r => r.url() === base + '/api/audits')
    await submit.click()
    await response
    check(hasOnlyReview(sent.at(-1).body), 'no selectable review depth is submitted')
    return sent.at(-1)
  }
  const selectProject = async () => {
    await page.locator('[data-execute-approval-panel] .el-select').click()
    await page.getByRole('option', { name: /维保验收/ }).click()
  }
  await go('?review_stage=post_signature')
  check(await submit.isDisabled(), 'empty batch is blocked')
  check(!await page.getByText('签章后复核', { exact: true }).count(), 'new review has no separate signature workflow')
  await page.locator('.directory-link').click()
  await page.locator('.el-popover:visible .el-select').click()
  await page.getByRole('option', { name: '指定存入目录' }).click()
  const transfer = await page.evaluateHandle(() => {
    const d = new DataTransfer()
    d.items.add(new File(['synthetic'], '巡检报告.txt', { type: 'text/plain' }))
    return d
  })
  await button('上传验收材料').dispatchEvent('drop', { dataTransfer: transfer })
  await transfer.dispose()
  await ready()
  check(uploads.length === 1 && uploads[0].stored && uploads[0].id === 'a', 'drag uploads to chosen folder')
  const chooser = page.waitForEvent('filechooser')
  await button('上传合同').click()
  await (await chooser).setFiles({ name: 'synthetic.txt', mimeType: 'text/plain', buffer: Buffer.from('fixture') })
  await page.locator('[aria-label="已选合同依据"]').getByText('服务合同.pdf', { exact: true }).waitFor()
  await ready()
  check(uploads.length === 2 && uploads[1].id === 'c' && uploads[1].stored, 'contract uploaded as contract')
  check(await page.locator('.rules-summary').getByText('已选 1 项', { exact: true }).isVisible(), 'matching starts with the global baseline only')
  await page.locator('[data-edit-rules]').click()
  await drawer.locator('.optional-row .el-checkbox').filter({ hasText: '必审项' }).click()
  await drawer.locator('.optional-row .el-checkbox').filter({ hasText: '自选项' }).click()
  await drawer.getByRole('button', { name: '完成' }).click()
  await drawer.waitFor({ state: 'hidden' })
  check(await page.locator('.rules-summary').getByText('已选 3 项').isVisible(), 'rule summary includes mandatory and custom points')
  await button('标题与备注').click()
  await page.getByLabel('批次审核标题').fill('自定标题')
  await page.getByLabel('任务备注').fill('自定备注')
  await button('收起').first().click()
  await page.locator('[data-edit-rules]').click()
  await drawer.getByRole('button', { name: '清空自选', exact: true }).click()
  await drawer.getByRole('button', { name: '完成' }).click()
  await drawer.waitFor({ state: 'hidden' })
  const first = await send()
  check(first.body.review_stage === 'standard' && first.body.title === '自定标题' && first.body.notes === '自定备注', 'new run ignores legacy query and keeps optional edits')
  check(first.body.material_ids.join() === 'a' && first.body.contract_material_ids.join() === 'c', 'payload keeps separate purposes')
  check(first.body.selections.length === 1 && first.body.selections[0].tag_id === 'tag' &&
    first.body.selections[0].selection_mode === 'explicit' && first.body.selections[0].point_ids.length === 0 &&
    first.body.selections[0].version_id === 'v', 'clearing both component point types keeps an explicit empty version selection')
  check(!first.body.project_id && first.body.auto_submit === false && !first.body.strict_full_text, 'ordinary review defaults to self-check without project')
  await page.getByText('测试暂不可用（排查编号 ' + trace + '）', { exact: true }).first().waitFor()
  check(first.key && (await send()).key === first.key, 'transient retry reuses submission key')
  disconnect = true
  await submit.click()
  const lost = page.getByText(/请求排查编号 [a-f0-9]{32}，未收到服务端编号/)
  await lost.first().waitFor()
  const disconnected = sent.at(-1)
  check(disconnected.key === first.key && disconnected.action !== first.action &&
    (await lost.first().innerText()).includes(disconnected.action), 'client timeouts can be correlated without reusing a business key')
  disconnect = false
  await selectProject()
  check((await submit.innerText()).includes('自动送审'), 'formal project explicitly shows auto submission')
  conflict = true
  const formal = await send()
  check(formal.key !== first.key && formal.body.project_id === 'p' && formal.body.auto_submit, 'project choice creates a distinct request')
  await page.locator('.rules-summary [role=alert]').getByText(/测试版本失效/).waitFor()
  check(await submit.isDisabled() && !await drawer.isVisible(), 'stale version cannot be sent again behind a drawer')
  await button('重试匹配').click()
  await ready()
  check(await page.locator('.title-preview').getByText(/自定标题/).isVisible(), 'retry keeps batch edits')
  conflict = false
  await go('')
  await button('从资料库选择').click()
  const dialog = page.locator('.el-dialog:visible')
  for (const name of ['巡检报告.docx','服务总结.pdf','服务合同.pdf']) {
    await dialog.locator('.el-table__row').filter({ hasText:name }).locator('.el-checkbox').first().click()
  }
  await dialog.getByRole('button', { name:/加入所选/ }).click()
  await ready()
  const deliveries = page.locator('[aria-label="已选验收材料"]')
  const contracts = page.locator('[aria-label="已选合同依据"]')
  check((await contracts.innerText()).includes('服务合同.pdf') && !(await deliveries.innerText()).includes('服务合同.pdf'), 'mixed selection routes marked contract to basis')
  await deliveries.getByText('移至合同').first().click()
  const basisLabels = contracts.locator('.material-meta')
  check(await basisLabels.getByText('合同依据', { exact: true }).count() === 1 &&
    await basisLabels.getByText('验收材料', { exact: true }).count() === 0,
    'moved file displays its purpose for this audit')
  await contracts.getByText('移至验收').click()
  await ready()
  check((await deliveries.innerText()).includes('巡检报告.docx'), 'user-selected purpose can move both ways')
  check(await submit.innerText() === '开始审核' && await submit.count() === 1, 'one primary review action')
  check(!await page.locator('[aria-label="审核方式"], [data-strict-review-option], [data-fast-review-option], [data-execute-auto-submit]').count(),
    'no review mode picker and no approval switch when unassigned')
  await selectProject()
  const routing = page.locator('[data-execute-auto-submit]')
  const autoSubmit = routing.getByRole('checkbox', { name: '审核完成后自动送审' })
  check(await autoSubmit.isChecked() && !await page.locator('[data-execute-approval-panel] [type=radio]').count(),
    'one approval checkbox, selected by default for a formal project')
  await routing.getByText('审核完成后自动送审', { exact: true }).click()
  check(!await autoSubmit.isChecked() && await submit.innerText() === '开始审核',
    'turning off submission keeps the single audit action')
  const self = await send()
  check(!self.body.auto_submit && self.body.project_id === 'p' && !self.body.strict_full_text, 'project self-check stays on the same review')
  await routing.getByText('审核完成后自动送审', { exact: true }).click()
  const auto = await send()
  check(auto.key !== self.key && auto.body.auto_submit && auto.body.project_id === 'p', 'routing change gets a separate idempotency key')
  check(JSON.stringify({ ...auto.body, auto_submit: false }) === JSON.stringify(self.body), 'only approval routing changes')
  await go('?material_ids=a&contract_ids=x')
  const warning = page.locator('[aria-label="合同依据识读状态提示"]')
  await warning.locator('label').waitFor()
  check(await submit.isDisabled(), 'unreadable contract requires acknowledgement')
  await warning.locator('label').click()
  await ready()
  check(await submit.isEnabled(), 'acknowledgement permits self-check')
  await go('?supersedes_id=old&review_stage=post_signature&auto_submit=false')
  const changes = page.locator('[data-supersedes-changes-card]')
  await changes.locator('label').waitFor()
  check(await submit.isDisabled() && !(await page.locator('[data-strict-review-option]').count()), 'revised supplement needs acknowledgement and keeps scope')
  await changes.locator('label').click()
  const supplement = await send()
  check(supplement.body.review_stage === 'pre_signature' && supplement.body.supersedes_id === 'old' &&
    supplement.body.project_id === 'p' && !supplement.body.auto_submit, 'resubmission retains the original stage, project and approval')
  check(!errors.length, errors.join(', ') || 'no browser errors or unrelated writes')
  return checks
}
