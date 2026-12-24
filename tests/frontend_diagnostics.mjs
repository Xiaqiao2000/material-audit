// Synthetic tasks from the loopback fault cases in test_runtime_log.py.
// The browser only reads existing data, and tests copy with a private clipboard.
export default async function diagnostics(page, base, fixture) {
  if (!/^http:\/\/127\.0\.0\.1:\d+(\/material-audit)?$/.test(base) || !fixture?.token) throw Error('requires disposable fixtures')
  const checks = [], errors = []
  const check = (value, label) => { if (!value) throw Error(label); checks.push(label) }
  page.on('pageerror', err => errors.push(err.message))
  await page.addInitScript(token => {
    sessionStorage.setItem('ai_audit_session_token', token)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async id => { window.copied = id } } })
  }, fixture.token)
  await page.route(base + '/api/**', r => {
    if (r.request().method() === 'GET') return r.continue()
    errors.push('unexpected write')
    return r.abort()
  })
  const open = async key => {
    await page.goto(base + '/rules/contracts?id=' + fixture[key])
    await page.locator('.draft h2').waitFor()
  }
  const panel = page.getByRole('region', { name: '生成规则排查信息' })
  for (const kind of ['wait', 'body', 'parallel', 'invalid']) {
    await open(kind)
    const rows = panel.locator('tbody tr')
    await rows.first().waitFor()
    check(await panel.locator('code').innerText() === fixture[kind], 'visible task ID ' + kind)
    await panel.getByRole('button', { name: '复制排查编号' }).click()
    check(await page.evaluate(id => window.copied === id, fixture[kind]), 'copy task ID ' + kind)
    const text = await panel.innerText()
    check(text.includes('第 1/6 组'), 'correct group ' + kind)
    if (kind === 'wait') {
      check(await rows.count() === 2 && text.includes('等待网关首字节超时') && text.includes('第 2 次') &&
        text.includes('250 ms') && text.includes('无剩余重试次数') && !text.includes('HTTP'), 'timeout and budget')
      await page.reload()
      await panel.locator('tbody tr').first().waitFor()
      check(await rows.count() === 2, 'attempt history survives reload')
    } else if (kind === 'body') {
      check(await rows.count() === 1 && text.includes('读取网关响应超时') && text.includes('HTTP 200'), 'body timeout despite response headers')
    } else if (kind === 'parallel') {
      check(await rows.count() === 3 && text.includes('其他条款组先失败') && text.includes('HTTP 429') &&
        text.includes('网关限流') && text.includes('第 2/6 组'), 'primary failure distinguished from cancelled sibling')
    } else {
      check(text.includes('JSON') && text.includes('HTTP 200') && !text.includes('private-upstream-response'), 'invalid model content is not echoed')
    }
    check(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth+1), 'fits desktop ' + kind)
    if (process.env.AUDIT_TEST_SCREENSHOTS && ['wait','parallel'].includes(kind)) {
      await page.mouse.move(2,2)
      await page.locator('.el-message').first().waitFor({state:'hidden'})
      await page.screenshot({path:process.env.AUDIT_TEST_SCREENSHOTS+'/diagnostics-'+kind+'-'+page.viewportSize().width+'.png',animations:'disabled'})
    }
  }
  await open('valid')
  check(!await panel.count(), 'no notices for a clean success')
  check(!errors.length, errors.join(', ') || 'no browser errors or writes')
  return checks
}
