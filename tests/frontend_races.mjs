// Invoke with a fresh Playwright page and the URL of a local test build, including
// its deployment prefix. API requests are intercepted. No real credentials needed.
export default async function testFrontendRaces(page, base) {
  if (!/^http:\/\/(127\.0\.0\.1|localhost):\d+(\/[-\w]+)*$/.test(base)) {
    throw new Error('A local URL without a trailing slash is required')
  }
  const prefix = base.replace(/^http:\/\/[^/]+/, '')
  const errors = []
  const checks = []
  const key = 'ai_audit_session_token'
  const user = { id: 'qa', role: 'user', username: 'qa', display_name: 'QA', status: 'active' }
  const model = {
    id: 'fixture', name: 'QA model', enabled: true, is_default_audit: true,
    capabilities: { supports_text: true }, url: 'http://example.invalid/v1/chat/completions',
    has_api_key: true, model_id: 'fixture', max_tokens: 4096, context_window: 32768,
    timeout_sec: 120, max_retries: 1, max_concurrency: 1, temperature: 0,
  }
  function check(condition, label) {
    if (!condition) throw new Error(label)
    checks.push(label)
  }
  function barrier() {
    let release
    const wait = new Promise(resolve => { release = resolve })
    return { release, wait }
  }
  const promptRefresh = barrier()
  let promptReads = 0
  const slowMatch = barrier()
  const slowCombined = barrier()
  let delayCombined = false
  let scanBatch = false
  let scanPolls = 0
  let taskReads = 0
  let recordReads = 0
  const fullReviews = []
  const reconciliations = []
  const submissions = []
  const continuations = []
  const strictStats = {
    total_pairs: 2, checked_pairs: 2, total_points: 2, synthesized_points: 2, synthesis_state: 'complete',
  }
  let offerFlash = false
  const flash = { ...model, id: 'qa-flash', name: 'QA Flash', model_id: 'deepseek-flash',
    url: 'https://api.deepseek.com/v1/chat/completions' }
  const pointChecks = ['support', 'conflict', 'uncertain', 'unrelated', 'local', 'pending'].map((status, index) => ({
    point_id: 'qa-' + index, code: 'QA-' + index, title: 'QA check ' + index, status,
  }))
  const slowTest = barrier()
  const slow401 = barrier()
  const matches = []
  const material = id => ({ id, name: id + '.txt', parse_status: 'parsed', char_count: 50, purpose: 'delivery' })
  const list = items => ({ items, total: items.length, page: 1, page_size: 30 })
  async function respond(route) {
    const req = route.request()
    const path = req.url().split('/api/')[1].split('?')[0]
    const ok = data => route.fulfill({ json: { code: 0, data } })
    if (path === 'auth/me') return ok(user)
    if (path === 'admin/users/import' && req.method() === 'POST' && req.url().endsWith('?mode=preview')) {
      const rows = Array.from({ length: 65 }, (_, i) => ({
        row: i + 2, username: 'preview.' + i, previous_role: '', role: i === 60 ? 'admin' : 'user',
        action: 'created', error: '',
      }))
      return ok({ rows, preview_key: 'preview', created: rows.length, updated: 0, unchanged: 0,
        errors: 0, admin_changes: 1 })
    }
    if (path === 'ai-tasks' && req.method() === 'GET') {
      if (!req.url().includes('recent=1')) return ok({ items: [] })
      if (++taskReads === 1) return route.abort('internetdisconnected')
      const now = new Date().toISOString()
      const base = { status: 'running', created_at: now, updated_at: now, server_time: now }
      return ok({ items: [
        { ...base, id: 'parsing', type: 'upload', title: 'QA parsing',
          parse_progress: { stage: 'extracting', processed_scans: 0, scan_pages: 0 } },
        { ...base, id: 'compare', type: 'contract_rules', title: 'QA contract',
          stage: 'comparing', done: 1, total: 4, model_retries: 2, model_running: 1, model_since: now },
        { ...base, id: 'review', type: 'reaudit', title: 'QA review',
          stage: 'report', done_points: 100, total_points: 100, percent: 98 },
        { ...base, id: 'unread', type: 'audit', title: 'QA coverage', coverage_state: 'incomplete',
          total_files: 1, reviewed_files: 0, total_segments: 76, reviewed_segments: 75,
          stage: 'reading', done_points: 0, total_points: 4, percent: 100 },
        { ...base, id: 'legacy-audit', type: 'audit', title: 'QA historical', coverage_state: 'legacy',
          status: 'completed', stage: 'finished', done_points: 4, total_points: 4, percent: 100 },
        { ...base, id: 'summary-only', type: 'audit', title: 'QA text', coverage_state: 'complete',
          rule_review_state: 'legacy', status: 'completed', total_files: 1, reviewed_files: 1,
          total_segments: 1, reviewed_segments: 1, done_points: 6, total_points: 6, percent: 100 },
        { ...base, id: 'checking', type: 'audit', title: 'QA checking', coverage_state: 'complete',
          rule_review_state: 'running', stage: 'verifying', total_files: 1, reviewed_files: 1,
          total_segments: 1, reviewed_segments: 1, done_points: 6, total_points: 6, percent: 100 },
        { ...base, id: 'first-batch', type: 'reaudit', title: 'QA first batch', coverage_state: 'complete',
          rule_review_state: 'running', stage: 'verifying', checked_batches: 0, done_points: 0, total_points: 4 },
        { ...base, id: 'resuming', type: 'retry', title: 'QA checkpoints', coverage_state: 'complete',
          rule_review_state: 'running', stage: 'verifying', checked_batches: 317, done_points: 2, total_points: 4, percent: 69 },
        { ...base, id: 'reconciling', type: 'retry', title: 'QA reconciling', coverage_state: 'complete',
          rule_review_state: 'running', stage: 'verifying', reconcile_disagreements: true,
          checked_batches: 317, done_points: 1, total_points: 2, percent: 50 },
        { ...base, id: 'fast', type: 'retry', title: 'QA Flash', coverage_state: 'running',
          rule_review_state: 'running', stage: 'verifying', fast_full_text: true,
          checked_batches: 100, done_points: 1, total_points: 2, percent: 50 },
        { ...base, id: 'strict', type: 'retry', title: 'QA strict', coverage_state: 'complete',
          rule_review_state: 'complete', stage: 'synthesizing', ...strictStats,
          synthesized_points: 1, synthesis_state: 'running', total_files: 1, reviewed_files: 1,
          total_segments: 1, reviewed_segments: 1, done_points: 2, percent: 100 },
        { ...base, id: 'old-fast', type: 'audit', title: 'QA screening', coverage_state: 'complete',
          rule_review_state: 'screening', stage: 'finished', fast_full_text: true, status: 'completed', percent: 100 },
      ] })
    }
    if (path === 'audits/summary-only/retry' && req.method() === 'POST') {
      fullReviews.push(req.postDataJSON())
      return ok({ audit_id: 'qa-points', operation_id: 'qa-resumed' })
    }
    if (path === 'audits' && req.method() === 'POST') {
      submissions.push({ path, payload: req.postDataJSON(), key: req.headers()['idempotency-key'] })
      return ok({ audit_id: 'qa-strict-new', operation_id: 'qa-review-job' })
    }
    if (['audits/qa-fast-complete/retry', 'audits/qa-strict-partial/retry'].includes(path) && req.method() === 'POST') {
      continuations.push({ path, payload: req.postDataJSON(), key: req.headers()['idempotency-key'] })
      return ok({ audit_id: path.endsWith('partial/retry') ? 'qa-strict-complete' : 'qa-strict-partial', operation_id: 'qa-strict-job' })
    }
    if (path === 'audits/qa-strict-new/snapshots/qa-combine-text/text' && req.method() === 'GET') {
      return ok(list([{ id: 'qa-strict-text', text: '甲乙', locator_type: 'text_line', locator_label: 'QA line',
        review_parts: [{ start: 0, end: 2, summary: 'QA summary', quote: '甲', point_checks: [
          { ...pointChecks[0], batch_id: 'qa-window', batch: 1, cited: true, reason: 'QA batch evidence' },
          { ...pointChecks[3], batch_id: 'qa-window', batch: 1, cited: false, reason: 'QA unrelated' },
        ] }] }]))
    }
    if (path === 'audits/qa-fast-new/snapshots/qa-combine-text/text' && req.method() === 'GET') {
      return ok(list([{ id: 'qa-fast-text', text: '甲乙', locator_type: 'text_line', locator_label: 'QA line',
        review_parts: [{ start: 0, end: 2, point_checks: pointChecks.slice(0, 2) }] }]))
    }
    if (['audits/qa-combine/retry', 'audits/qa-reconcile-partial/retry'].includes(path) && req.method() === 'POST') {
      reconciliations.push({ path, payload: req.postDataJSON(), key: req.headers()['idempotency-key'] })
      return ok({ audit_id: 'qa-reconcile', operation_id: 'qa-review' })
    }
    if (path === 'audits/qa-reconcile/snapshots/qa-combine-text/text' && req.method() === 'GET') {
      return ok(list([{ id: 'source', text: '甲乙', locator_type: 'text_line', locator_label: 'QA line' }]))
    }
    if (['audits/qa-reconcile', 'audits/qa-reconcile-partial', 'audits/qa-fast-source',
      'audits/qa-strict-new', 'audits/qa-strict-partial', 'audits/qa-strict-complete', 'audits/qa-strict-rule-gap',
      'audits/qa-fast-new', 'audits/qa-fast-complete', 'audits/qa-fast-partial'].includes(path) && req.method() === 'GET') {
      const ruleGap = path.endsWith('rule-gap')
      const partial = path.endsWith('partial') || ruleGap
      const source = path.endsWith('fast-source')
      const fresh = path.endsWith('-new') || ruleGap
      const strict = path.includes('qa-strict')
      const fast = path.includes('qa-fast') && !source
      const file = { ...material('qa-combine-text'), snapshot_file_id: 'qa-combine-text' }
      const original = {
        verdict: 'doubt', diagnostic_code: 'batch_disagreement', reason: 'QA original',
        reason_detail: 'QA earlier comments', suggestion: 'QA verify', suggestion_detail: 'QA earlier advice',
        citations: ['甲', '乙'].map((quote, i) => ({
          snapshot_file_id: file.id, display_filename: file.name, segment_id: 'source',
          start: i, end: i + 1, quote, locator_type: 'text_line', locator_label: 'QA ' + i,
        })),
        batch_findings: partial ? undefined : [
          { batch: 2, verdict: 'pass', reason: 'QA support', citation_indices: [1] },
          { batch: 7, verdict: 'fail', reason: 'QA conflict', suggestion: 'QA advice', citation_indices: [2] },
        ],
      }
      const points = pointChecks.slice(0, 2).map(p => ({
        id: p.point_id, code: p.code, title: p.title, rule_type: 'mandatory', severity: 'normal',
      }))
      return ok({
        id: path.slice('audits/'.length), title: path, mode: fresh || source ? 'audit' : 'retry', status: partial ? 'partial_success' : 'completed',
        parent_audit_id: fresh || source ? '' : fast ? 'qa-fast-source' : 'qa-combine', auto_submit: false,
        ...(strict ? { strict_full_text: !fresh, can_strict_review: !fresh && partial, model }
          : fast || source ? { fast_full_text: fast, can_fast_review: source || partial, can_strict_review: true, model: flash }
          : { reconcile_disagreements: true, can_reconcile: partial, disagreement_count: 1, model }),
        created_at: new Date().toISOString(),
        materials: [file], contracts: [], rule_versions: [], points, summary: { total: 2, pass: 1, incomplete: partial && !ruleGap ? 1 : 0, fail: partial && !ruleGap ? 0 : 1 },
        results: points.map((p, i) => ({ ...p, point_id: p.id, method: 'ai', citations: [],
          verdict: i ? 'pass' : partial ? 'incomplete' : 'fail', reason: i ? 'QA unchanged' : 'QA updated',
          ...(ruleGap && !i && { method: 'rule', verdict: 'fail', diagnostic_code: 'date_order', synthesis_incomplete: true }),
          uniform_check: fast && i ? 'support' : undefined,
          original_result: i || fresh || source ? undefined : original })),
        source_upload_operations: [], child_audits: [], cross_findings: [], non_contract_items: [],
        coverage: { state: 'complete', total_segments: 1, reviewed_segments: 1, total_files: 1, reviewed_files: 1,
          files: [{ id: file.id, name: file.name, contract: false, status: 'complete', total_segments: 1, reviewed_segments: 1 }],
          rule_review: { state: fast ? 'screening' : 'complete', total_points: 2, completed_points: 2, local_points: 0, total_units: fast ? 3 : 1,
            ...(strict && { ...strictStats, synthesized_points: partial ? 1 : 2, synthesis_state: partial ? 'incomplete' : 'complete' }) },
        },
      })
    }
    if (path === 'audits/qa-combine' && req.method() === 'GET') {
      const combined = new URL(req.url()).searchParams.get('view') === 'combined'
      if (combined && delayCombined) await slowCombined.wait
      const file = { ...material('qa-combine-text'), snapshot_file_id: 'qa-combine-text' }
      const points = pointChecks.slice(0, combined ? 2 : 1).map(p => ({
        id: p.point_id, code: p.code, title: p.title, rule_type: 'mandatory', severity: 'normal',
      }))
      return ok({
        id: 'qa-combine', title: 'QA retry', mode: 'retry', status: 'completed', auto_submit: false,
        can_combine: true, can_reconcile: true, disagreement_count: 1,
        ...(combined && { combined: true, rerun_point_ids: ['qa-0'] }),
        review_stage: 'pre_signature', model, created_at: new Date().toISOString(),
        materials: [file], contracts: [], rule_versions: [], points, summary: { total: points.length, pass: points.length - 1, doubt: 1 },
        results: points.map((p, i) => ({ ...p, point_id: p.id, method: 'ai', verdict: i ? 'pass' : 'doubt',
          diagnostic_code: i ? '' : 'batch_disagreement', reason: i ? 'QA unchanged' : 'QA original', citations: [] })),
        source_upload_operations: [], child_audits: [], cross_findings: [], non_contract_items: [],
        coverage: { state: 'complete', total_segments: 1, reviewed_segments: 1, total_files: 1, reviewed_files: 1,
          files: [{ id: file.id, name: file.name, contract: false, status: 'complete', total_segments: 1, reviewed_segments: 1 }],
          rule_review: { state: 'complete', total_points: 2, completed_points: 2, local_points: 0, total_units: 1 },
        },
      })
    }
    if ((path === 'audits/summary-only' || path === 'audits/qa-points') && req.method() === 'GET') {
      const old = path === 'audits/summary-only'
      const file = { ...material('qa-text'), snapshot_file_id: 'qa-text' }
      return ok({
        id: path.slice('audits/'.length), title: path, mode: old ? 'audit' : 'retry', resume_full_text: !old,
        status: old ? 'completed' : 'partial_success', model, created_at: new Date().toISOString(),
        materials: [file], contracts: [], rule_versions: [], points: [], summary: {}, results: [],
        source_upload_operations: [], child_audits: [], cross_findings: [], non_contract_items: [],
        coverage: { state: 'complete', total_segments: 1, reviewed_segments: 1, total_files: 1, reviewed_files: 1,
          files: [{ id: file.id, name: file.name, contract: false, status: 'complete', total_segments: 1, reviewed_segments: 1 }],
          rule_review: old ? { state: 'legacy' } : {
            state: 'incomplete', total_points: 6, completed_points: 4, local_points: 1, total_units: 2,
          },
        },
      })
    }
    if (path === 'audits/qa-points/snapshots/qa-text/text' && req.method() === 'GET') {
      return ok(list([{ id: 'qa-1', text: '甲乙丙丁', locator_type: 'text_line', locator_label: 'QA line',
        review_parts: [
          { start: 2, end: 4, summary: 'QA last', quote: '丙丁', point_checks: pointChecks },
          { start: 0, end: 2, summary: 'QA first', quote: '甲乙', point_checks: pointChecks },
        ],
      }]))
    }
    if (path === 'materials' && scanBatch) {
      return ok(list(['scan', 'next'].map((id, i) => ({
        ...material(id), name: id + '.pdf', pages: 66, char_count: 0,
        parse_operation_id: 'scan-job', parse_status: i ? 'queued' : 'parsing',
      }))))
    }
    if (path === 'records' && req.method() === 'GET') {
      const now = new Date().toISOString()
      const row = { type: 'retry', created_at: now, updated_at: now, coverage_state: 'complete',
        status: 'completed', total_files: 1, reviewed_files: 1, total_segments: 1, reviewed_segments: 1 }
      return ok(list([
        { ...row, id: 'archived-self-record', audit_id: 'qa-strict-complete', title: 'QA archived self',
          strict_full_text: true, rule_review_state: 'complete', ...strictStats, summary: { pass: 1, doubt: 1 } },
        { ...row, id: 'strict-record', audit_id: 'qa-strict-new', title: 'QA unified record',
          rule_review_state: 'complete', ...strictStats, summary: { pass: 1, doubt: 1 } },
        { ...row, id: 'fast-record', audit_id: 'qa-fast-complete', title: 'QA fast record',
          fast_full_text: true, rule_review_state: 'screening', summary: { pass: 2 } },
      ]))
    }
    if (path === 'records/offline' && req.method() === 'GET') {
      if (++recordReads === 1) return route.abort('internetdisconnected')
      const now = new Date().toISOString()
      return ok({ id: 'offline', type: 'upload', title: 'QA-reconnected', status: 'completed',
        created_at: now, updated_at: now, files: [], material_ids: [], related_audits: [] })
    }
    if (path === 'records/scan-job') {
      scanPolls += 1
      return ok({
        id: 'scan-job', type: 'upload', status: 'running',
        files: [{ material_id: 'scan', status: 'parsing' }, { material_id: 'next', status: 'queued' }],
        parse_progress: {
          material_id: 'scan', file_name: 'scan.pdf', stage: 'vision', page: 42, pages: 66,
          processed_scans: 6, scan_pages: 13, review_scans: 1, updated_at: new Date().toISOString(),
        },
      })
    }
    if (path === 'workbench') {
      const doc = { title: 'QA-doc', project_id: 'p', document_id: 'x', kind: 'document', status: 'failed' }
      return ok({ todos: [], projects: [], submissions: [
        { ...doc, id: 'new', kind: 'approval', status: 'pending_approval', updated_at: '2026-12-14T10:00:00Z' },
        { ...doc, id: 'failed', updated_at: '2026-12-13T10:00:00Z' },
        { ...doc, id: 'unrelated', document_id: 'y', updated_at: '2026-12-12T10:00:00Z' },
      ] })
    }
    if (path === 'contract-rule-templates' && req.method() === 'GET') {
      if (++promptReads === 2) await promptRefresh.wait
      return ok({ scope: 'personal', protocol: '固定协议', items: [
        { id: 'general', name: '通用模板', content: '模板正文 ' + promptReads, revision: String(promptReads), builtin: true },
        { id: 'custom', name: '自定义', content: '', revision: 'empty', builtin: true },
      ] })
    }
    if (path === 'models') return ok(list(offerFlash ? [flash, { ...model, is_default_audit: false }] : [model]))
    if (path === 'folders') return ok(list([{ id: 'folder', kind: 'folder', name: 'QA-ZIP' }]))
    if (path === 'models/test') {
      if (req.postDataJSON().url) {
        await slowTest.wait
        return ok({ ok: true, json_ok: true, latency_ms: 1, message: 'old-test-result' })
      }
      await slow401.wait
      return route.fulfill({ status: 401, json: { code: 'session_revoked', message: 'old-401' } })
    }
    if (path === 'approvals/check-selection') {
      const items = Array.from({ length: 200 }, (_, i) => ({
        key: 'point:' + i, title: '合成记录 ' + i, required: true, verdict: 'doubt', citations: [],
      }))
      const decisions = Object.fromEntries(items.slice(0, 199).map(item => [item.key,
        { action: 'verified', note: '已核对合成记录', evidence_file_id: 'source' }]))
      items[199] = { ...items[199], key: 'file:source', title: '复选框待核', verdict: 'incomplete', unverified: true }
      return ok({
        id: 'check-selection', title: '合成复核', status: 'pending_approval', version: 1,
        project_id: 'p', source_kind: 'audit', source_id: 'r', submitter: user, items, decisions,
        files: [{ id: 'source', name: '合成表单.docx', type: 'materials' }],
        history: [], can_view_evidence: true, can_decide: true,
      })
    }
    if (path === 'approvals/old') {
      return ok({
        id: 'old', title: 'QA-OLD-APPROVAL', status: 'pending_approval', version: 1,
        project_id: 'p', source_kind: 'audit', source_id: 'r', submitter: user,
        items: [], files: [], history: [], can_view_evidence: true,
      })
    }
    if (path === 'approvals/missing') {
      return route.fulfill({ status: 404, json: { code: 'not_found', message: 'QA-MISSING' } })
    }
    if (path === 'materials/m1' || path === 'materials/m2') return ok(material(path.slice(-2)))
    if (path === 'audits/recommend') {
      if (req.postDataJSON().folder_ids?.includes('folder')) {
        return ok({
          material_count: 3, contract_count: 0, archive_count: 1,
          matched_tags: [{
            tag_id: 'es', tag_name: 'QA-unpublished', confidence: 0.84,
            available_versions: [], recommended_version_id: '', mandatory_points: [], custom_points: [],
          }],
          global_mandatory_points: [], contract_files: [],
        })
      }
      const count = req.postDataJSON().material_ids.length
      matches.push(count)
      if (count === 2) await slowMatch.wait
      return ok({
        matched_tags: [{
          tag_id: 'tag' + count, tag_name: 'QA-match-' + count, recommended_version_id: 'v1',
          available_versions: [{ id: 'v1', name: 'V1', status: 'published' }],
          mandatory_points: [], custom_points: [],
        }],
        global_mandatory_points: [], contract_files: [],
      })
    }
    if (req.method() !== 'GET') errors.push('unexpected write to ' + path)
    return ok(list([]))
  }
  const go = path => page.evaluate(path => {
    history.pushState({}, '', path)
    dispatchEvent(new PopStateEvent('popstate', { state: history.state }))
  }, prefix + path)
  const settle = async (pattern, gate) => {
    const response = page.waitForResponse(pattern)
    gate.release()
    await (await response).finished()
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))))
  }
  const onError = err => errors.push(err.message)
  const api = base + '/api/**'
  await page.route(api, respond)
  page.on('pageerror', onError)
  try {
    await page.goto(base + '/login')
    await page.evaluate(key => sessionStorage.setItem(key, 'mock-session'), key)
    await page.goto(base + '/workbench')
    const recent = page.locator('[data-workbench-recent-progress]')
    await recent.waitFor()
    check(await recent.locator('tbody tr').count() === 2, 'same-name documents stay separate in recent progress')
    await page.getByRole('button', { name: /^我发起的/ }).first().click()
    const history = page.locator('details.past-attempts')
    await history.locator('summary').click()
    check((await history.locator('a').getAttribute('href')).includes('record_id=failed'),
      'earlier failed attempt is expandable')
    await page.goto(base + '/approvals/old')
    await page.getByText('QA-OLD-APPROVAL').first().waitFor()
    await go('/approvals/missing')
    await page.getByText('无法打开该审批单').waitFor()
    check(!(await page.locator('body').innerText()).includes('QA-OLD-APPROVAL'), 'old approval cleared')

    await go('/approvals/check-selection')
    const managerProgress = page.locator('[data-manager-progress-bar]')
    await managerProgress.waitFor()
    check((await managerProgress.innerText()).includes('199 / 200') &&
      await managerProgress.getByRole('progressbar').getAttribute('aria-valuenow') === '99',
    'one pending form prevents mandatory review rounding up to 100')

    const recommend = '**/api/audits/recommend'
    const pending = page.waitForRequest(recommend)
    await go('/audits/new?material_ids=m1,m2')
    await pending
    await page.locator('[aria-label="移除该验收材料"]').first().click()
    await page.getByText('QA-match-1', { exact: true }).first().waitFor()
    await settle(recommend, slowMatch)
    const body = await page.locator('body').innerText()
    check(matches.join(',') === '2,1' && body.includes('QA-match-1') && !body.includes('QA-match-2'),
      'rule matches belong to the latest selection')

    await page.locator('[aria-label="移除该验收材料"]').first().click()
    await page.locator('.folder-box .el-select').click()
    await page.getByRole('option', { name: 'QA-ZIP' }).click()
    await page.keyboard.press('Escape')
    const uncovered = page.locator('[data-uncovered-tags-card]')
    await uncovered.getByText('QA-unpublished', { exact: true }).waitFor()
    const selected = await page.locator('body').innerText()
    check(selected.includes('验收材料 3 份') && selected.includes('来源压缩包 1 个'),
      'folder automatically counts expanded ZIP members')
    const submit = page.getByRole('button', { name: '开始审核', exact: true })
    check(!await submit.isEnabled(), 'unpublished rules require a choice')
    await uncovered.locator('label').click()
    check(await submit.isEnabled(), 'explicit fallback allows available rules')
    const modeControls = page.locator('[aria-label="审核方式"], [data-fast-review-option], [data-strict-review-option]')
    const oldActions = page.locator('[data-strict-full-text], [data-fast-full-text]')
    const cleanRequest = payload => !('strict_full_text' in payload) && !('fast_full_text' in payload)
    check(!await modeControls.count(), 'no mode picker for ordinary models')
    await page.goto(base + '/audits/new?material_ids=m1&fast_full_text=true&strict_full_text=true')
    await page.getByText('QA-match-1', { exact: true }).first().waitFor()
    const notice = await page.locator('.model-notice').innerText()
    check(['全部可读原文', '逐条核验', '调用费用'].every(t => notice.includes(t)) && !await modeControls.count(),
      'scope and cost are visible before the single review action, including stale links')
    await submit.click()
    await page.waitForURL(base + '/audits/qa-strict-new')
    const strictCoverage = page.locator('[data-audit-coverage]')
    const strictText = await strictCoverage.innerText()
    check(submissions.length === 1 && submissions[0].key && cleanRequest(submissions[0].payload) &&
      submissions[0].payload.auto_submit === false && submissions[0].payload.model_id === model.id,
      'new review has no legacy flags')
    check(['核验完成', '逐段事实核验 1 / 1 段', '逐点逐片回执 2 / 2', '跨材料综合 2 / 2 项'].every(t => strictText.includes(t)) &&
      !await oldActions.count() && !await page.locator('[data-strict-review-scope]').count(),
      'standard report separates three stages without a selectable review mode')
    await strictCoverage.getByRole('button', { name: '查看逐份明细' }).click()
    await strictCoverage.getByRole('button', { name: '查看快照', exact: true }).click()
    const strictSegment = page.locator('[data-segment-review]')
    await strictSegment.locator('summary').first().click()
    const evidence = strictSegment.locator('[data-check-batch]').first()
    check((await evidence.innerText()).includes('第 1 批 · 本片为关键证据') && (await evidence.innerText()).includes('QA batch evidence')
      && await evidence.getAttribute('title') === 'qa-window', 'each strict point includes a traceable batch and evidence flag')
    await strictSegment.getByText(/^无关（1 项）/).click()
    check((await strictSegment.innerText()).includes('QA unrelated'), 'unrelated strict checks retain their own batch note')
    await page.keyboard.press('Escape')
    await page.goto(base + '/audits/qa-strict-rule-gap')
    await page.locator('[data-view-tab="results"]').click()
    const pendingRule = page.locator('[data-result-point][data-verdict="fail"]')
    check((await pendingRule.locator('[data-strict-origin]').innerText()) === '核验未完成' &&
      await pendingRule.locator('[data-rerun-point]').isVisible() &&
      await page.locator('[data-rerun-point]').count() === 1,
      'a confirmed rule violation keeps its verdict and can retry only its unfinished synthesis')
    offerFlash = true
    await page.goto(base + '/audits/new?material_ids=m1')
    await page.getByText('QA-match-1', { exact: true }).first().waitFor()
    check(await submit.isEnabled() && !await modeControls.count(), 'Flash uses the same single review action')
    await submit.click()
    await page.waitForURL(base + '/audits/qa-strict-new')
    offerFlash = false
    const submittedFlash = submissions[1]
    check(submissions.length === 2 && submittedFlash.key && cleanRequest(submittedFlash.payload)
      && submittedFlash.payload.model_id === flash.id && !submittedFlash.payload.project_id &&
      !submittedFlash.payload.auto_submit && submittedFlash.key !== submissions[0].key, 'Flash uses its configured model without screening')
    await strictCoverage.getByText(/跨材料综合 2 \/ 2 项/).waitFor()
    await page.goto(base + '/audits/qa-fast-new')
    const fastScope = page.locator('[data-fast-review-scope]')
    await fastScope.waitFor()
    check((await fastScope.innerText()).includes('历史初筛') && !await oldActions.count(), 'historical screening remains labelled without mode switches')
    await page.locator('[data-audit-coverage]').getByRole('button', { name: '查看逐份明细' }).click()
    await page.locator('[data-audit-coverage]').getByRole('button', { name: '查看快照', exact: true }).click()
    const fastSegment = page.locator('[data-segment-review]')
    await fastSegment.locator('summary').first().click()
    await fastSegment.locator('[data-point-check="support"]').waitFor()
    check((await fastSegment.innerText()).includes('区间展开') &&
      !(await fastSegment.innerText()).includes('模型核验摘要') && !(await fastSegment.innerText()).includes('逐字摘引'),
      'point checks are visible without fabricating missing summaries')
    await page.keyboard.press('Escape')

    scanBatch = true
    await go('/materials')
    const scan = page.locator('.el-table__row').filter({ hasText: 'scan.pdf' }).locator('[data-parse-progress]')
    const next = page.locator('.el-table__row').filter({ hasText: 'next.pdf' }).locator('[data-parse-progress]')
    await scan.getByText(/识读第 42/).waitFor()
    check((await scan.innerText()).includes('42 / 66') && await scan.locator('progress').getAttribute('value') === '6'
      && await scan.locator('progress').getAttribute('max') === '13', 'mixed PDF page and scan counters are independent')
    check((await next.innerText()).includes('排队') && !(await next.locator('progress').count()) && scanPolls === 1,
      'one poll per batch and no borrowed progress on queued rows')
    await page.reload()
    await scan.getByText(/等待模型/).waitFor()
    check((await scan.innerText()).includes('最近进展') && (await scan.innerText()).includes('1 页待复核'),
      'restores scan state and review count after reload')
    scanBatch = false
    await page.locator('[data-ai-tasks]').click()
    await page.locator('.el-drawer .warn').getByText(/正在重连/).waitFor()
    const task = id => page.locator('[data-task-id="' + id + '"]')
    await task('parsing').getByText(/正在提取文字/).waitFor({ timeout: 9000 })
    check(taskReads === 2 && await task('parsing').locator('progress:indeterminate').count() === 1 &&
      !(await task('parsing').innerText()).includes('%'), 'reconnects automatically without inventing progress')
    const contract = await task('compare').innerText()
    check(['1 / 4 组正文', '25%', '等待模型返回', '累计重试 2 次'].every(x => contract.includes(x)),
      'contract progress includes actual group counts and retries')
    const reviewing = await task('review').innerText()
    check(reviewing.includes('生成审核报告') && reviewing.includes('98%') && reviewing.includes('100 / 100 审核点'),
      'report generation is distinct from completed review points')
    const unread = await task('unread').innerText()
    check(unread.includes('75 / 76 段') && unread.includes('0 / 1 份文件') && !unread.includes('100%'),
      'a missing segment prevents a full progress display')
    const historical = await task('legacy-audit').innerText()
    check(historical.includes('全文覆盖未知') && !historical.includes('100%'),
      'legacy reports do not imply verified text coverage')
    const summaryOnly = await task('summary-only').innerText()
    check(summaryOnly.includes('旧版摘要核验') && !summaryOnly.includes('100%'),
      'old summary-only reports never appear fully checked against each rule')
    const checking = await task('checking').innerText()
    check(checking.includes('逐条比对原文') && checking.includes('1 / 1 段') && !checking.includes('100%'),
      'text coverage alone cannot complete rule comparison progress')
    const checkedBatches = id => task(id).locator('[data-checked-batches]')
    check(!(await checkedBatches('checking').count()) && (await checkedBatches('first-batch').innerText()).includes('已校验 0 批'),
      'comparison progress distinguishes absent batch counts from zero')
    const resuming = await task('resuming').innerText()
    check((await checkedBatches('resuming').innerText()) === '原文比对已校验 317 批（含复用）' &&
      resuming.includes('2 / 4 审核点') && resuming.includes('69%'),
      'validated and reused batches stay separate from point counts and overall progress')
    check((await task('reconciling').innerText()).includes('综合复核分歧项') &&
      !await checkedBatches('reconciling').count(), 'reconciliation progress excludes original batch counts')
    const strictTask = await task('strict').innerText()
    check(['AI 跨材料综合', '逐点逐片回执 2 / 2', '跨材料综合 1 / 2 项'].every(t => strictTask.includes(t)) && !strictTask.includes('100%'),
      'synthesis cannot reach full progress with only segment and rule coverage')
    check((await task('old-fast').innerText()).includes('未逐片核验') && !(await task('old-fast').innerText()).includes('%'),
      'old screening reports do not imply strict coverage even with 100 percent stored')
    check((await task('fast').locator('[data-task-progress]').innerText()).includes('历史初筛') &&
      !(await task('fast').innerText()).includes('%') &&
      !await checkedBatches('fast').count(), 'fast review progress excludes original batch counts')
    await page.keyboard.press('Escape')
    // The confirmation uses router.push. Let Vue Router initialize the real
    // history entry instead of pushing an empty popstate for this navigation.
    await page.goto(base + '/audits/summary-only')
    const coverage = page.locator('[data-audit-coverage]')
    await coverage.locator('[data-summary-only]').waitFor()
    check((await coverage.innerText()).includes('检索到的部分原文') &&
      !await page.getByText(/局部重跑|重跑未完成项/).count(), 'old summary reports require full comparison first')
    const upgrade = coverage.locator('[data-resume-full-text]')
    await upgrade.click()
    const confirm = page.locator('.el-message-box')
    await confirm.getByRole('button', { name: '取消' }).click()
    await confirm.waitFor({ state: 'hidden' })
    check(!fullReviews.length, 'cancelling comparison never submits the snapshot')
    await upgrade.click()
    await confirm.getByRole('button', { name: '确认调用模型' }).click()
    const counters = coverage.locator('[data-rule-review]')
    await counters.waitFor()
    check(fullReviews.length === 1 && fullReviews[0].resume_full_text === true &&
      fullReviews[0].auto_submit === false && !('point_ids' in fullReviews[0]),
      'upgrading a summary-only report creates a separate full self-check')
    const counts = await counters.innerText()
    check(['共 6 个审核点', '模型已逐片比对 4 个', '本地判定 1 个', '未完成 1 个', '2 个原文切片'].every(s => counts.includes(s)),
      'local checks and whole-text model checks are reported separately')
    await coverage.getByRole('button', { name: '查看逐份明细' }).click()
    await coverage.getByRole('button', { name: '查看快照' }).click()
    const receipts = page.locator('[data-segment-review]')
    await receipts.locator('summary').first().click()
    await receipts.getByText('QA last', { exact: true }).waitFor()
    const last = receipts.locator('.review-part').last()
    const lastText = await last.innerText()
    check(['QA last', '丙丁', '支持', '冲突', '待核', '本地判定', '待处理'].every(s => lastText.includes(s))
      && !lastText.includes('QA check 3'), 'ordered slices include the final text and its individual point checks')
    await last.getByText(/^无关（1 项）/).click()
    check((await last.innerText()).includes('QA check 3'), 'unrelated points are expandable')
    await page.keyboard.press('Escape')

    await page.goto(base + '/audits/qa-combine?view=combined')
    const scope = page.locator('[data-report-scope]')
    const showCurrent = scope.getByRole('button', { name: '查看本次重跑' })
    const showCombined = scope.getByRole('button', { name: '查看完整报告' })
    await showCurrent.waitFor()
    const scopeText = await scope.innerText()
    check(['只读', '共 2 个审核点', '本次重跑 1 个', '其余 1 个沿用原报告快照'].every(t => scopeText.includes(t)) &&
      !await page.locator('[data-approval-source-card], [data-context-reaudit-snapshot], [data-context-reaudit-materials]').count() &&
      !await page.getByText('发起签章后复核', { exact: false }).count(),
      'direct combined view identifies full scope and hides approval and new review actions')
    await page.locator('[data-view-tab="directory"]').click()
    await page.waitForURL(url => url.searchParams.get('section') === 'directory')
    check(new URL(page.url()).searchParams.get('view') === 'combined', 'directory mode preserves combined report scope')
    await page.locator('[data-view-tab="results"]').click()
    await page.locator('[data-result-origin]').first().waitFor()
    check(await page.locator('[data-result-point]').count() === 2 &&
      (await page.locator('[data-point-id="qa-0"] [data-result-origin]').innerText()) === '本次重跑' &&
      (await page.locator('[data-point-id="qa-1"] [data-result-origin]').innerText()) === '沿用快照' &&
      !await page.locator('.point-select-checkbox, [data-rerun-point]').count(),
      'combined results show per-point origins without rerun selection')
    await showCurrent.click()
    await showCombined.waitFor()
    await page.locator('[data-view-tab="results"]').click()
    check(await page.locator('[data-result-point]').count() === 1 &&
      await page.locator('[data-result-point] .point-select-checkbox').count() === 1 &&
      await page.locator('[data-approval-source-card]').count() === 1,
      'switching the query restores the original rerun results and controls')
    delayCombined = true
    const combinedRequest = '**/api/audits/qa-combine?view=combined'
    const requestedCombined = page.waitForRequest(combinedRequest)
    await showCombined.click()
    await requestedCombined
    await page.goBack()
    await showCombined.waitFor()
    await settle(combinedRequest, slowCombined)
    check(await showCombined.isVisible() && !await showCurrent.count(), 'late combined response cannot replace the current view')
    await showCombined.click()
    await showCurrent.waitFor()
    check(new URL(page.url()).searchParams.get('view') === 'combined', 'same report can switch back to full results')
    const reconcile = page.locator('[data-reconcile-disagreements]')
    check(!await reconcile.count() && (await scope.innerText()).includes('后发起综合复核'),
      'combined reports direct users back to the ordinary view before reconciling')
    await showCurrent.click()
    await reconcile.click()
    const confirmReview = confirm.getByRole('button', { name: '确认调用原模型' })
    await confirmReview.waitFor()
    const warning = await confirm.innerText()
    check(['原判断', '各批证据原文', 'QA model', '额外消耗模型额度', '新的自检报告', '不送审'].every(t => warning.includes(t)),
      'the reconciliation prompt explains the original model, data, cost and separate self-check')
    await confirm.getByRole('button', { name: '取消' }).click()
    await confirm.waitFor({ state: 'hidden' })
    check(!reconciliations.length, 'cancelled reconciliation makes no request')
    await reconcile.click()
    await confirmReview.click()
    const compare = page.locator('[data-show-comparisons]')
    await compare.waitFor()
    const request = reconciliations[0]
    check(reconciliations.length === 1 && request.key && request.payload.reconcile_disagreements === true &&
      request.payload.auto_submit === false && Object.keys(request.payload).length === 2,
      'reconciliation requests an idempotent self-check without a point selection')
    await page.locator('[data-view-tab="results"]').click()
    check(await page.locator('[data-result-point]').count() === 2 &&
      !await page.locator('[data-approval-source-card], .point-select-checkbox, [data-rerun-point]').count() &&
      (await page.locator('[data-point-id="qa-1"] [data-reconcile-origin]').innerText()) === '沿用原结果',
      'reconciliation retains unchanged points without ordinary rerun and approval controls')
    await compare.click()
    const original = page.locator('[data-original-result]')
    await original.locator('summary').click()
    const opinion = await original.innerText()
    check(await page.locator('[data-result-point]').count() === 1 &&
      (await page.locator('[data-result-point]').innerText()).includes('QA updated') &&
      ['QA original', 'QA earlier comments', 'QA earlier advice', '第 7 批', 'QA conflict'].every(t => opinion.includes(t)) &&
      await original.locator('[data-original-citation]').count() === 2,
      'comparison filters changed points and retains each recorded opinion and citation')
    await original.locator('[data-original-batch]').last().getByRole('button', { name: '引文 2' }).click()
    const citedText = page.locator('.el-drawer .quote-highlight')
    await citedText.waitFor()
    check(await citedText.innerText() === '乙' && (await page.locator('.el-drawer .finding h3').innerText()).includes('原判断'),
      'one-based source references open the correct frozen citation with original verdict context')
    await page.keyboard.press('Escape')
    await page.goto(base + '/audits/qa-reconcile-partial')
    await compare.click()
    await original.locator('summary').click()
    check(!await original.locator('[data-original-batch]').count() && (await original.innerText()).includes('QA earlier comments') &&
      await original.locator('[data-original-citation]').count() === 2 && !await page.locator('[data-rerun-point]').count(),
      'older opinions keep all evidence without invented batch numbers')
    await reconcile.click()
    await confirmReview.click()
    await page.waitForURL(base + '/audits/qa-reconcile')
    check(reconciliations.length === 2 && reconciliations[1].path.endsWith('qa-reconcile-partial/retry') &&
      reconciliations[1].payload.reconcile_disagreements === true && reconciliations[1].payload.auto_submit === false &&
      reconciliations[1].key !== request.key, 'only the remaining reconciliation is retried on a new request')
    await page.goto(base + '/audits/qa-fast-source')
    await coverage.waitFor()
    check(!await oldActions.count() && !await page.locator('[data-continue-review]').count(),
      'archived normal reports cannot launch optional screening or change depth')
    await page.goto(base + '/audits/qa-fast-complete')
    await compare.waitFor()
    check(!await page.locator('[data-approval-source-card], [data-reconcile-disagreements], [data-reconcile-scope]').count(),
      'archived screening stays self-check only')
    await compare.click()
    await original.locator('summary').click()
    check(await original.locator('[data-original-batch]').count() === 2 &&
      await original.locator('[data-original-citation]').count() === 2 &&
      (await page.locator('[data-fast-origin]').innerText()) === '初筛结论',
      'fast review preserves prior opinions and evidence')
    const uniformNotice = page.locator('[data-uniform-notice]')
    check((await uniformNotice.innerText()).includes('全部 3 个切片'), 'uniform model output is identified separately from verdicts')
    await uniformNotice.getByRole('button').click()
    await page.locator('[data-uniform-check]').waitFor()
    check(await page.locator('[data-result-point]').count() === 1 &&
      (await page.locator('[data-uniform-check]').innerText()).includes('支持'), 'uniform filter shows only the affected point')
    await page.goto(base + '/audits/qa-fast-partial')
    const startStrict = page.locator('[data-continue-review]')
    await startStrict.getByText('重新审核').waitFor()
    check(!await oldActions.count() && !await page.locator('[data-rerun-point], .point-select-checkbox').count(),
      'unfinished screening has one full restart and no range retry')
    await page.goto(base + '/audits/qa-fast-complete')
    await startStrict.click()
    await confirmReview.waitFor()
    check((await confirm.innerText()).includes('初筛的区间分类不会计入逐片回执') && (await confirm.innerText()).includes('QA Flash'),
      'strict upgrade discloses the source model and exclusion of screening results')
    await confirm.getByRole('button', { name: '取消' }).click()
    await confirm.waitFor({ state: 'hidden' })
    check(continuations.length === 0, 'cancelled upgrade never calls a model')
    await startStrict.click()
    await confirmReview.click()
    await page.waitForURL(base + '/audits/qa-strict-partial')
    await startStrict.getByText('继续审核').waitFor()
    check((await coverage.innerText()).includes('核验未完成') && (await coverage.innerText()).includes('跨材料综合 1 / 2 项') &&
      continuations[0].path === 'audits/qa-fast-complete/retry' && continuations[0].payload.auto_submit === false &&
      continuations[0].payload.resume_full_text === true && Object.keys(continuations[0].payload).length === 2,
      'screening upgrades use original snapshots without inheriting screening coverage or approval')
    await startStrict.click()
    await confirmReview.waitFor()
    check((await confirm.innerText()).includes('复用通过校验的记录'), 'continuation discloses reuse of valid records')
    await confirmReview.click()
    await page.waitForURL(base + '/audits/qa-strict-complete')
    await compare.click()
    await original.locator('summary').click()
    check(continuations[1].key && continuations[1].key !== continuations[0].key &&
      continuations[1].path === 'audits/qa-strict-partial/retry' && continuations[1].payload.auto_submit === false &&
      continuations[1].payload.resume_full_text === true && (await original.innerText()).includes('QA original') &&
      await original.locator('[data-original-citation]').count() === 2 &&
      (await page.locator('[data-strict-origin]').innerText()) === '跨材料综合结论',
      'strict continuation preserves prior evidence and uses an independent request')
    await go('/reports')
    const strictReportRow = page.locator('.el-table__row').filter({ hasText: 'QA unified record' })
    const screeningRow = page.locator('.el-table__row').filter({ hasText: 'QA fast record' })
    check((await strictReportRow.innerText()).includes('跨材料综合 2 / 2 项') &&
      (await screeningRow.innerText()).includes('初筛未见异常') && !(await screeningRow.innerText()).includes('AI 核验已完成'),
      'report list distinguishes historical screening from strict synthesis')
    await go('/audits/summary-only?view=combined')
    await coverage.locator('[data-summary-only]').waitFor()
    check(!await scope.count() && await upgrade.isVisible(), 'ineligible reports keep the original view and permissions')

    await go('/records')
    check((await strictReportRow.innerText()).includes('逐点逐片回执 2 / 2') &&
      (await screeningRow.innerText()).includes('未逐片核验') &&
      (await strictReportRow.innerText()).includes('自检草稿 · 未送审') &&
      (await page.locator('.el-table__row').filter({ hasText: 'QA archived self' }).innerText()).includes('仅自检 · 不送审') &&
      (await screeningRow.innerText()).includes('仅自检 · 不送审'),
      'only archived screening and self-checks retain submission restrictions')
    await go('/records?record_id=offline')
    const record = page.locator('.records-detail-drawer')
    await record.getByText(/正在重连/).waitFor()
    await record.getByText('QA-reconnected', { exact: true }).waitFor({ timeout: 9000 })
    check(recordReads === 2 && !await record.getByText(/正在重连/).count(),
      'record detail retries a failed first read and clears the offline state')
    await page.keyboard.press('Escape')
    await go('/manual?module=admin-users')
    const search = page.getByLabel('搜索使用手册')
    await search.fill('补件')
    const topic = page.locator('#manual-module-title')
    await topic.getByText('退回补件与重送').waitFor()
    const demo = page.locator('[data-manual-demo]')
    await demo.getByRole('button', { name: '下一步', exact: true }).click()
    await demo.getByText('第 2 / 3 步').waitFor()
    await search.fill('单页重试')
    await topic.getByText('资料管理').waitFor()
    await demo.getByText('第 1 / 3 步').waitFor()
    await search.fill('初筛')
    await page.locator('.manual-nav a').filter({ hasText: '审核报告' }).click()
    check((await page.locator('.manual-steps').innerText()).includes('区间标签不计入逐片回执'),
      'manual explains the difference between screening and strict checks')
    await search.clear()
    check(await page.locator('.manual-nav a[href*="admin-users"]').count() === 0,
      'manual search resets the demo and hides admin-only topics')
    await go('/rules/contracts')
    await page.getByRole('button', { name: '使用已有合同生成' }).click()
    const generate = page.getByRole('dialog')
    const prompt = generate.locator('textarea')
    await prompt.fill('仅本次填写')
    await generate.locator('.template-row .el-select').click()
    await page.getByRole('option', { name: '自定义' }).click()
    await page.getByRole('button', { name: '保留当前内容' }).click()
    check(await prompt.inputValue() === '仅本次填写', 'canceling a template change keeps the temporary draft')
    await generate.getByRole('button', { name: '刷新模板' }).click()
    const fetching = page.waitForRequest('**/api/contract-rule-templates')
    await page.getByRole('button', { name: '刷新并替换' }).click()
    await fetching
    const generateButton = generate.getByRole('button', { name: '生成并比对' })
    check(await generateButton.isDisabled(), 'cannot submit stale instructions during a refresh')
    await settle('**/api/contract-rule-templates', promptRefresh)
    check(await prompt.inputValue() === '模板正文 2' && await generateButton.isEnabled(),
      'confirmed refresh uses the latest saved instructions')
    await generate.getByRole('button', { name: '取消' }).click()
    await go('/models')
    await page.locator('[data-open-create]').click()
    const dialog = page.getByRole('dialog')
    const endpoint = dialog.locator('[data-endpoint-input]')
    await endpoint.fill('http://example.invalid/old')
    await dialog.locator('[data-apikey-input]').fill('synthetic-fixture')
    const test = '**/api/models/test'
    const sent = page.waitForRequest(test)
    await dialog.locator('[data-test-form]').click()
    await sent
    await endpoint.fill('http://example.invalid/new')
    await settle(test, slowTest)
    check(!(await dialog.locator('[data-dialog-test-result]').count()), 'old model test discarded')
    await dialog.getByText('取消', { exact: true }).click()
    const saved = page.waitForRequest(test)
    await page.locator('[data-test-saved]').first().click()
    await saved
    await page.evaluate(key => sessionStorage.setItem(key, 'replacement-session'), key)
    await settle(test, slow401)
    check(await page.evaluate(key => sessionStorage.getItem(key) === 'replacement-session', key),
      'late 401 cannot clear the new session')

    user.role = 'admin'
    await page.goto(base + '/admin/users')
    await page.locator('[data-open-user-import]').click()
    const imports = page.getByRole('dialog')
    await imports.getByLabel('选择人员导入文件').setInputFiles({
      name: 'preview.xlsx', mimeType: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
      buffer: Buffer.from('mock workbook'),
    })
    const commit = imports.locator('[data-commit-users]')
    await imports.getByLabel(/只看管理员权限变更/).check()
    await imports.getByText('preview.60', { exact: true }).waitFor()
    check(await imports.locator('tbody tr').count() === 1 && await commit.isDisabled(),
      'admin change on a later page is visible and requires separate confirmation')
    await imports.getByLabel(/我已逐行核对/).check()
    check(await commit.isEnabled() && (await commit.innerText()).includes('整批导入 65 人'),
      'preview filters never reduce the confirmed batch')
    await imports.getByRole('button', { name: '取消', exact: true }).click()
    check(errors.length === 0, 'no page errors or unexpected writes')
    return checks
  } finally {
    promptRefresh.release()
    slowMatch.release()
    slowCombined.release()
    slowTest.release()
    slow401.release()
    await page.unroute(api, respond)
    page.off('pageerror', onError)
    await page.evaluate(key => sessionStorage.removeItem(key), key)
  }
}
