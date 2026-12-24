// Supply two local synthetic reports created by test_checkbox_workflow.CheckboxReview.
// The disposable session is never logged. No writes from the browser.
export default async function checkSelections(page, base, fixture) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+$/.test(base)) throw Error('requires local test build')
  const { token, resolved, pending } = fixture
  const passed = []
  const errors = []
  const check = (value, label) => { if (!value) throw Error(label); passed.push(label) }
  const widthOK = () => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)
  page.on('pageerror', e => errors.push(e.message))
  await page.goto(base + '/login')
  await page.evaluate(t => sessionStorage.setItem('ai_audit_session_token', t), token)
  await page.goto(base + '/materials')
  const row = item => page.locator('.el-table__row').filter({hasText:item.name}).first()
  await row(pending).locator('[data-row-readability]').waitFor()
  check((await row(pending).innerText()).includes('复选框待核'), 'library shows a specific form warning')
  await row(pending).locator('[data-open-text-btn]').click()
  const preview = page.locator('.preview-wrap')
  const note = await preview.locator('[data-checkbox-note]').innerText()
  check(['已勾选 2', '未勾选 2', '状态不明 1'].every(s => note.includes(s)), 'counts on the parsed material')
  await preview.getByText(/☐正常\s+☑异常/).first().waitFor()
  check((await preview.innerText()).includes('【复选框待核】'), 'unknown stays visible at the original position')
  check(await widthOK(), 'library viewport')
  await page.keyboard.press('Escape')
  await page.goto(base + pending.url)
  const panel = page.locator('[data-audit-coverage]')
  await panel.locator('[data-checkbox-warning]').waitFor()
  const label = await panel.innerText()
  check(label.includes('核验未完成') && !label.includes('100%') && label.includes('重新解析原件'),
    'unknown does not display full coverage')
  check((await panel.locator('[data-checkbox-note]').first().innerText()).includes('状态不明 1'), 'pending file and count')
  check(!(await page.locator('[data-no-issues-state]').count()), 'unresolved cannot use all-clear overview')
  check(await widthOK(), 'pending report viewport')
  await page.locator('[data-ai-tasks]').click()
  const task = page.locator('[data-task-id="'+pending.operation+'"]')
  await task.waitFor()
  check((await task.innerText()).includes('复选框待核') && !(await task.innerText()).includes('100%'), 'task drawer prevents false completion')
  await page.keyboard.press('Escape')
  await page.goto(base + resolved.url)
  await panel.getByRole('button', { name: '查看逐份明细' }).click()
  const resolvedRow = panel.locator('[data-coverage-file]').filter({hasText:resolved.name})
  check((await resolvedRow.innerText()).includes('已勾选 2，未勾选 2'), 'complete file counts')
  await resolvedRow.getByRole('button', { name: '查看快照', exact: true }).click()
  const parts = page.locator('[data-segment-review]')
  await parts.nth(2).locator('summary').first().click()
  check((await parts.nth(2).locator('[data-checkbox-receipt]').innerText()).includes('☐ 未勾选、☑ 已勾选'),
    'snapshot receipt shows original ordering')
  check(await widthOK(), 'receipt viewport')
  check(errors.length === 0, 'no client exceptions')
  return passed
}
