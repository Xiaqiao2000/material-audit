// Disposable loopback tenant only. Use a recent synthetic scan with one
// confirmable item. The stale list is simulated; all mutations reach the API.
export default async function checkCheckboxReview(page, base, { token, id, name }) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/material-audit)?$/.test(base) || !token || !id || !name) {
    throw Error('requires a local synthetic fixture')
  }
  const passed = [], errors = [], mutations = []
  const check = (value, label) => { if (!value) throw Error(label); passed.push(label) }
  const material = base + '/api/materials/' + encodeURIComponent(id)
  const review = material + '/checkbox-review'
  const dialog = page.locator('[data-checkbox-dialog]')
  const open = page.locator('[data-view-selections]').first()
  const preview = dialog.locator('img[data-checkbox-preview]')
  const close = async () => {
    await page.keyboard.press('Escape')
    await dialog.waitFor({ state: 'hidden' })
  }
  const checkWidth = async label => check(await page.evaluate(() =>
    document.documentElement.scrollWidth <= innerWidth + 1), label)
  page.on('pageerror', e => errors.push(e.name))
  page.on('request', req => {
    if (req.url().startsWith(material) && req.method() !== 'GET') mutations.push(req.url())
  })
  await page.goto(base + '/login')
  await page.evaluate(t => sessionStorage.setItem('ai_audit_session_token', t), token)

  await page.goto(base + '/audits/new?material_ids=' + encodeURIComponent(id))
  const staleRoute = review + '**'
  const stale = route => route.fulfill({ status: 409, json: { code: 'conflict', message: '模拟版本冲突' } })
  await page.route(staleRoute, stale)
  try {
    await open.click()
    await dialog.getByText(/模拟版本冲突/).first().waitFor()
    check(!await dialog.getByText('保存确认').count(), 'stale audit selection cannot be confirmed')
  } finally {
    await page.unroute(staleRoute, stale)
  }
  await dialog.getByRole('button', { name: '刷新当前版本' }).click()
  await preview.waitFor()
  check((await dialog.innerText()).includes('阻止自动送审'), 'unresolved effect is explicit')
  await checkWidth('execute dialog viewport')
  await close()
  await page.goto(base + '/reaudit')
  await page.getByRole('tab', { name: '从资料库新版复审' }).click()
  await page.locator('.mat-table .el-table__row').filter({ hasText: name }).first()
    .getByRole('button', { name: '加入' }).click()
  await open.click()
  await preview.waitFor()
  check((await dialog.innerText()).includes(name), 'reaudit selection binds to the current material')
  await close()

  await page.goto(base + '/materials')
  const row = page.locator('.el-table__row').filter({ hasText: name }).first()
  const previewResponse = page.waitForResponse(r => r.url().startsWith(review + '/') && r.url().includes('/preview?'))
  await row.locator('[data-view-selections]').click()
  const image = await previewResponse
  await preview.waitFor()
  check(image.status() === 200 && Boolean(image.request().headers().authorization) &&
    (await preview.getAttribute('src')).startsWith('blob:'), 'local preview uses an authenticated blob')
  check((await dialog.locator('[data-checkbox-option][aria-pressed=true]').innerText()).includes('页'), 'physical page visible')
  await checkWidth('material dialog viewport')
  let version = new URL(image.url()).searchParams.get('parse_version_id')
  check(Boolean(version), 'preview pinned to a parse version')
  const save = async (action, state) => {
    const response = page.waitForResponse(r => r.url().startsWith(review + '/') && r.request().method() === 'PUT')
    const refresh = page.waitForResponse(r => r.url().startsWith(review + '?') && r.request().method() === 'GET')
    await dialog.getByRole('button', { name: action === 'confirm' ? '保存确认' : '撤销确认', exact: true }).click()
    const result = await response
    const body = result.request().postDataJSON()
    check(result.status() === 200 && body.action === action && body.state === state && body.parse_version_id === version,
      'write pins latest version for ' + (state || action))
    const info = (await result.json()).data
    const fresh = await refresh
    version = info.parse_version_id
    check(fresh.status() === 200 && version !== body.parse_version_id &&
      new URL(fresh.url()).searchParams.get('parse_version_id') === version, 'fresh list after ' + (state || action))
    return info
  }
  for (const [state, label] of [['unreadable', '无法辨认'], ['checked', '已勾选'], ['unchecked', '未勾选']]) {
    await preview.waitFor()
    await dialog.locator('.el-radio:not(.is-disabled)').filter({ hasText: label }).click()
    const result = await save('confirm', state)
    const confirmed = dialog.locator('[data-checkbox-confirmed]')
    await confirmed.waitFor()
    check((await confirmed.innerText()).includes(label), 'saved state ' + state)
    if (state === 'unreadable') check(result.checkbox_state === 'pending' &&
      (await dialog.innerText()).includes('复选框待核'), 'unreadable remains pending')
    const reverted = await save('revoke')
    check(reverted.checkbox_state === 'pending', 'revoke restores pending ' + state)
  }
  await preview.waitFor()
  const retry = page.waitForResponse(r => r.url() === review + '/retry')
  const refreshed = page.waitForResponse(r => r.url() === material && r.request().method() === 'GET')
  await dialog.locator('[data-retry-selections]').click()
  const queued = await retry
  check(queued.status() === 202 && queued.request().postDataJSON().parse_version_id === version, 'targeted retry is versioned')
  check((await refreshed).status() === 200, 'retry refreshes current detail')
  check(mutations.length === 7 && mutations.every(url => url.startsWith(review + '/')), 'no whole-file retries or duplicate writes')
  check(!errors.length, 'no client exceptions')
  return passed
}
