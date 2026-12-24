// An isolated loopback service seeded with test_table_workflow data only.
export default async function verifyScores(page, base, fixture) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+$/.test(base)) throw Error('requires a local service')
  const errors = [], checks = []
  const check = (x, msg) => { if (!x) throw Error(msg); checks.push(msg) }
  const fits = () => page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)
  page.on('pageerror', e => errors.push(e.message))
  await page.goto(base + '/login')
  await page.evaluate(token => sessionStorage.setItem('ai_audit_session_token', token), fixture.token)
  await page.goto(base + '/materials')
  await page.locator('.el-table__row').filter({hasText: fixture.ok.name}).first().locator('[data-open-text-btn]').click()
  const preview = page.locator('.preview-wrap')
  const cells = preview.locator('[data-table-cells]').filter({hasText:'合并自第 3 行'}).first()
  await cells.locator('summary').click()
  check((await cells.innerText()).includes('A | 😃'), 'merged origin belongs to previous row')
  check((await cells.innerText()).includes('样本二'), 'physical column value')
  check(await fits(), 'library width')
  const panel = page.locator('[data-score-panel]')
  const lines = panel.locator('[data-score-line]')
  for (const k of ['ok','matrix','matrixbad','badheader']) {
    await page.goto(base + fixture[k].url)
    await panel.locator(':scope > summary').click()
    const text = await panel.innerText()
    const note = page.locator('[data-score-review-note]')
    if (k !== 'matrix') {
      check(!(await page.locator('body').innerText()).includes('未能完整识读'), 'a readable score issue is separate from unreadable originals ' + k)
      const expected = { ok: '佐证存疑', matrixbad: '计分差异', badheader: '表格核验待补充' }
      check((await note.innerText()).includes(expected[k]), 'overview explains ' + k)
    }
    if (k === 'badheader') {
      check(text.includes('待核'), 'missing mapping is explicit')
      check((await page.locator('[data-audit-coverage]').innerText()).includes('核验未完成'), 'no false full completion')
      check(!await page.locator('[data-no-issues-state]').count(), 'incomplete report not all clear')
    } else if (k === 'ok') {
      check(await lines.count() === 3, 'three independent scores')
      check(text.includes('乙 · 按分推导') && text.includes('10 分'), 'computed level and amount')
      check(text.includes('佐证矛盾'), 'independent evidence concern')
      await panel.getByText('只看差异和疑点').click()
      check(await lines.count() === 1, 'issue filter')
      await lines.first().getByRole('button').first().click()
      const drawer = page.locator('.audit-evidence-drawer')
      await drawer.locator('.quote-highlight').first().waitFor()
      check((await drawer.locator('.quote-highlight').first().innerText()).includes('样本一'), 'score item locator')
      await drawer.getByRole('group',{name:'切换证据来源'}).getByRole('button').filter({hasText:'record.txt'}).first().click()
      await drawer.locator('.quote-highlight').filter({hasText:'明细仅巡检一次'}).waitFor()
      check((await drawer.innerText()).includes('明细仅巡检一次'), 'independent evidence locator')
      await page.keyboard.press('Escape')
    } else {
      check(await lines.count() === 13, 'all lanes accounted for')
      check(text.includes('93 分'), 'matrix sum')
      const mapping = panel.locator('[data-score-columns]')
      await mapping.locator('summary').click()
      const roles = await mapping.innerText()
      check(roles.includes('3 组计分列') && roles.includes('第 17 列') && roles.includes('5 项'), 'physical columns and counts')
      check(text.includes(k === 'matrix' ? '引用一致' : '引用有误'), 'formula status')
      const total = panel.getByRole('button').filter({hasText:'总分 R4C19'}).first()
      await total.click()
      const quote = page.locator('.audit-evidence-drawer .quote-highlight').first()
      await quote.waitFor()
      check((await quote.innerText()) === '93', 'total points to source cell')
      await page.keyboard.press('Escape')
    }
    check(await fits(), 'report width ' + k)
  }
  for (const k of ['legend', 'nolegend']) {
    await page.goto(base + fixture[k].url)
    await panel.locator(':scope > summary').click()
    const groups = panel.locator('[data-table-symbol]')
    check(await groups.count() === 2, 'two distinct column symbols ' + k)
    const circle = groups.filter({hasText: '「○」'})
    check((await circle.innerText()).includes('9 处') &&
      (await groups.filter({hasText:'「√」'}).innerText()).includes('8 处'), 'no header counted as an answer ' + k)
    await circle.locator('summary').click()
    check((await circle.innerText()).includes('11、12、13、14、15、16、17、18、19'), 'original rows ' + k)
    if (k === 'legend') {
      for (const [name, expected] of [['图例 R2C2', '○内勤'], ['查看首处 R11C2', '○']]) {
        await circle.getByRole('button').filter({ hasText: name }).click()
        const quote = page.locator('.audit-evidence-drawer .quote-highlight').first()
        await quote.waitFor()
        check((await quote.innerText()) === expected, 'symbol location ' + name)
        await page.keyboard.press('Escape')
      }
    } else {
      check((await circle.innerText()).includes('图例待核'), 'unexplained symbols stay pending')
      check((await page.locator('[data-audit-coverage]').innerText()).includes('核验未完成'), 'no false full completion on symbol gap')
    }
    check(await fits(), 'symbol summary fits ' + k)
  }
  await page.goto(base + fixture.long.url)
  await panel.locator(':scope > summary').click()
  const obs = panel.locator('[data-score-observations]').first()
  await obs.locator('summary').click()
  const decisions = await obs.innerText()
  check(decisions.includes('有佐证') && decisions.includes('佐证矛盾'), 'both sides of a conflict retained')
  await obs.getByRole('button', { name: '本批依据' }).last().click()
  const linked = page.locator('.audit-evidence-drawer .quote-highlight').first()
  await linked.waitFor()
  check((await linked.innerText()).includes('明细仅巡检一次'), 'window-local reference opens the right original')
  await page.keyboard.press('Escape')
  await page.goto(base + fixture.regular.url)
  const inPlace = fixture.regular.can_resume_in_place === true
  const resume = page.locator(inPlace ? '[data-resume-in-place]' : '[data-resume-full-text]')
  check((await page.locator('[data-audit-coverage] strong').first().innerText()).includes('表格核验待补充'), 'completed text with table gap has its own heading')
  check((await resume.innerText()).includes(inPlace ? '继续完成剩余项' : '补审表格与全文'), 'regular scoring retry present')
  if (inPlace) {
    check(!(await page.locator('[data-resume-full-text]').count()), 'new attempts expose only one retry entry')
    check((await page.locator('[data-resume-in-place-bar]').innerText()).includes('不自动送审'), 'no automatic submission')
  }
  await resume.click()
  const confirm = page.locator('.el-message-box')
  check((await confirm.innerText()).includes(inPlace ? '不会自动送审' : '不自动送审'), 'regular retry is self-check')
  await confirm.getByRole('button', {name:'取消'}).click()
  await page.goto(base + fixture.center)
  await panel.locator(':scope > summary').click()
  check(await lines.count() === 3, 'single-document scoring details')
  const single = await panel.innerText()
  check(single.includes('表内复算 3 项') && single.includes('单文档只核对表内分值'), 'single-document scope')
  check(!single.includes('已核对佐证') && !single.includes('有佐证'), 'no cross-document claim in workbench')
  const drawer = page.getByRole('dialog', { name: '文档工作台' })
  await drawer.getByRole('tab', { name: '提取文本' }).click()
  const origin = drawer.locator('[data-table-cells]').filter({ hasText: '合并自第 3 行' }).first()
  await origin.locator('summary').click()
  check((await origin.innerText()).includes('样本二'), 'single-document frozen preview')
  check(await fits(), 'workbench width')
  check(errors.length === 0, 'no page exceptions')
  return checks
}
