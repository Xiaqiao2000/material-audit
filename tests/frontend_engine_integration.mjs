// Driven with synthetic fixtures by test_deletion_workflow. No mocked routes.
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import assert from 'node:assert/strict'
import { loadPlaywright } from './frontend_pc_runner.mjs'

const input = JSON.parse(readFileSync(0, 'utf8'))
const base = process.env.AUDIT_TEST_URL
assert.match(base, /^http:\/\/127\.0\.0\.1:\d+$/)
const { chromium } = loadPlaywright(fileURLToPath(new URL('..', import.meta.url)))
const browser = await chromium.launch({ headless: true })
let stage = '启动'
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } })
  page.setDefaultTimeout(12000)
  const errors = []
  const writes = []
  page.on('pageerror', (e) => errors.push(e.name))
  page.on('response', (response) => {
    const request = response.request()
    const url = new URL(response.url())
    if (url.origin !== base || response.status() >= 400) errors.push(response.status())
    if (request.method() !== 'GET') writes.push([request.method(), url.pathname, response.status()])
  })
  await page.addInitScript(({ base, token }) => {
    if (window.location.origin === base) sessionStorage.setItem('ai_audit_session_token', token)
  }, { base, token: input.session })
  const listRow = (name) => page.locator('.el-table__row').filter({ hasText: name }).first()
  const modal = page.locator('.el-message-box:visible').last()
  const fit = async () => {
    assert(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1))
  }
  const report = input.private
  const out = input.pending
  stage = '列表删除资格'
  await page.goto(base + '/reports')
  await listRow(report.title).locator('[data-report-row-delete]').waitFor()
  await listRow(out.title).locator('[data-report-delete-blocked]').waitFor()
  assert.equal(await listRow(out.title).locator('[data-report-row-delete]').count(), 0)
  await fit()
  stage = '取消删除'
  await listRow(report.title).locator('[data-report-row-delete]').click()
  await modal.getByRole('button', { name: '取消' }).click()
  await modal.waitFor({ state: 'hidden' })
  assert.equal(writes.length, 0)
  stage = '送审中详情保护'
  await page.goto(base + '/audits/' + out.id)
  await page.locator('[data-report-delete-blocked]').waitFor()
  assert.equal(await page.locator('[data-report-detail-delete]').count(), 0)
  await fit()
  stage = '自检详情删除'
  await page.goto(base + '/audits/' + report.id)
  await page.locator('[data-report-detail-delete]').click()
  await modal.getByRole('button', { name: '移入回收站' }).click()
  await page.waitForURL(base + '/reports')
  await listRow(out.title).waitFor()
  assert.equal(await listRow(report.title).count(), 0)
  stage = '回收站恢复'
  await page.goto(base + '/records?tab=trash')
  await listRow(report.title).getByRole('button', { name: '恢复' }).click()
  await listRow(report.title).waitFor({state:'hidden'})
  await page.goto(base + '/reports')
  await listRow(report.title).locator('[data-report-row-delete]').waitFor()
  await fit()
  stage = '停用版删除'
  await page.goto(base + '/rules?tag_id=' + input.tag + '&version_id=' + input.version)
  await page.locator('.workspace-actions [data-delete-rule-version="disabled"]').click()
  await modal.getByRole('button', { name: '确认删除' }).click()
  await page.getByText('停用版本已删除', { exact: true }).first().waitFor()
  await page.locator('.version-child-row').filter({ hasText: input.versionTitle }).waitFor({state:'hidden'})
  await fit()
  stage = '核实请求及页面状态'
  assert.deepEqual(writes, [
    ['DELETE', '/api/records/'+report.operation_id, 200],
    ['POST', '/api/records/'+report.operation_id+'/restore', 200],
    ['DELETE', '/api/rule-versions/'+input.version, 200],
  ])
  assert.deepEqual(errors, [])
  console.log('PASS integrated desktop')
} catch (e) {
  // Authentication and business records stay out of logs.
  console.error(stage, e.name, e.code || '')
  process.exitCode = 1
} finally {
  await browser.close()
}
