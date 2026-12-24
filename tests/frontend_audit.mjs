// From the project root, use the existing frontend build tools.
// frontend/node_modules/.bin/esbuild tests/frontend_audit.mjs --bundle --platform=node --alias:@=./frontend/src | node
import assert from 'node:assert/strict'
import test from 'node:test'
import { formatIssueDetailLines } from '../frontend/src/utils/modelDiagnostics'
import {
  classifyApprovalFiles, evaluateApprovalGates, evaluateManagerDispositionProgress,
  isActionableReturnedApproval, isSupersedableApproval,
} from '../frontend/src/utils/approval'
import { isTableHeaderOnlyCitation } from '../frontend/src/utils/format'
import {
  canRetrySelections,
  formatCheckboxItemLocation,
  formatContractPartialWarning,
  formatManualReviewLocations,
  hasSelectionReview,
  resolveMaterialReadability,
  selectionIssue,
  selectionNote,
  summarizeContractReadability,
} from '../frontend/src/utils/readability'
import {
  auditStageLabel, canRetryPoints, formatLocalReadingNote, hasPointReview, hasSourceGap, pointReviewComplete, pointReviewCounts, tableReviewIssues,
  pointReviewMethodSplit, pointReviewScopeNote, resumeReviewNotice, reviewUnitKind, segmentReviewUnitKind,
} from '../frontend/src/utils/auditCoverage'
import { getAuditConclusionBadges, getTaskRunBadgeMeta } from '../frontend/src/utils/batchTitle'
import { resolveEvidenceIndex } from '../frontend/src/utils/evidenceIndex'
import { buildAppliedRulesSnapshot, fileCheckFor, formatCheckMethodLabel, hasFileConflict } from '../frontend/src/utils/auditRules'
import {
  normalizeResultsVersion,
  resolvePointRunStates,
  shouldApplyLiveDetailResponse,
  shouldRefreshLiveDetail,
  summarizeLiveProgress,
} from '../frontend/src/utils/liveAuditStream'
import {
  auditTableState, formatTableReviewProgress,
  hasPendingTables,
  isArithmeticScoreMode,
  isScoreLineIssue,
  pendingTableBlockReason,
  pendingTableCount,
  scoreLineSupportState,
} from '../frontend/src/utils/tableReview'

test('初筛仅供参考，不得显示逐片完成或普通重跑入口', () => {
  assert.equal(canRetryPoints('complete', 'screening', 76, 76), false)
  assert.equal(getTaskRunBadgeMeta('completed', 'complete', 'screening').label, '仅初筛 · 未逐片核验')
  const [badge] = getAuditConclusionBadges({
    summary: { pass: 41 }, coverageState: 'complete', ruleReviewState: 'screening', taskStatus: 'completed',
  })
  assert.equal(badge.label, '初筛未见异常')
})

test('新审核按核验进度显示回执，历史自检与旧初筛保持原语义', () => {
  assert.equal(hasPointReview({ synthesis_state: 'running' }), true)
  assert.equal(hasPointReview({ synthesis_state: 'incomplete', strict_full_text: false }), true)
  assert.equal(hasPointReview({ strict_full_text: true }), true)
  assert.equal(hasPointReview({ strict_full_text: false }), false)
  assert.equal(hasPointReview(undefined), false)
})

test('缺少逐片判定或综合结论时，材料审核不得计满', () => {
  const review = { total_points: 4, synthesized_points: 4, total_pairs: 304, checked_pairs: 304, synthesis_state: 'complete' }
  assert.equal(pointReviewComplete(review), true)
  for (const changes of [{ checked_pairs: 303 }, { synthesized_points: 3 }, { synthesis_state: 'running' },
    { synthesis_state: 'incomplete' }, { total_pairs: 0, checked_pairs: 0 }, { total_points: undefined }]) {
    assert.equal(pointReviewComplete({ ...review, ...changes }), false)
  }
})

test('TXT 首行不误报表头，有表格定位时区分首行和数据区', () => {
  for (const [filename, type, label, meta, expected] of [
    ['记录.txt', 'text_line', '第 1 行', { line: 1 }, false],
    ['签收.txt', 'text_line', '第 1 行', { row: 1 }, false],
    ['说明.md', 'paragraph', '第 1 行', null, false],
    ['巡检.xlsx', 'xlsx_cell', '台账!A1:B1', { sheet: '台账', row: 1 }, true],
    ['巡检.xlsx', 'xlsx_cell', '台账!A1:B5', { sheet: '台账' }, false],
    ['巡检.xlsx', 'xlsx_cell', '台账!A2:B2', { sheet: '台账', row: 2 }, false],
    ['巡检.xlsx', 'xlsx_cell', '台账!A1:B1', { row: 1, is_header: false }, false],
  ]) {
    assert.equal(isTableHeaderOnlyCitation({
      display_filename: filename, locator_type: type, locator_label: label, locator_meta: meta,
    }), expected, filename + label)
  }
})

test('审批快照与选材统计保持一致，嵌套压缩包单列', () => {
  const result = classifyApprovalFiles([
    {id: 'z', name: '交付.zip', parse_status: 'raw_only'},
    {id: 'inner', name: '分卷.zip', archive_name: '交付.zip', archive_path: '分卷.zip', is_archive: true},
    {id: 'a', name: '报告.txt', archive_name: '分卷.zip', type: 'materials'},
    {id: 'b', name: '合同.txt', type: 'contracts'},
  ])
  assert.deepEqual(result.archiveFiles.map(f => f.id), ['z', 'inner'])
  assert.deepEqual(result.materialFiles.map(f => f.id), ['a'])
  assert.deepEqual(result.contractFiles.map(f => f.id), ['b'])
})

test('历史退回单保留，但不能再次发起整改', () => {
  assert.equal(isActionableReturnedApproval({status: 'returned'}), true)
  const old = {status: 'returned', next_id: 'new'}
  assert.equal(isActionableReturnedApproval(old), false)
  assert.equal(isSupersedableApproval(old), false)
  assert.equal(isSupersedableApproval({status: 'returned', replacement_pending: true}), false)
})

const verified = {action: 'verified', note: '已核实', evidence_file_id: 'a'}
const form = {
  items: [{key: 'issue', title: '凭证', required: true}], files: [{id: 'a'}],
  openPriorExceptions: [], decisions: {}, priorDecisions: {}, note: '总体意见', savedNote: '总体意见',
}

test('部分填报、证据失效、未核验例外均阻止批准，完成后实时更新且可标记未保存', () => {
  for (const decision of [
    undefined, {action: 'verified'}, {...verified, note: ' '}, {...verified, evidence_file_id: 'old'},
    {action: 'exception', stage: 'standard', note: '临时接受', owner: '甲'},
  ]) {
    const state = {...form, decisions: {issue: decision}}
    assert.equal(evaluateManagerDispositionProgress(state).completedMandatory, 0)
    assert.equal(evaluateApprovalGates(state).canApprove, false)
  }
  const exception = {action: 'exception', stage: 'standard', note: '临时接受'}
  const unverified = {...form, items: [{...form.items[0], unverified: true}], decisions: {issue: exception}}
  assert.equal(evaluateManagerDispositionProgress(unverified).completedMandatory, 0)
  assert.equal(evaluateApprovalGates(unverified).canApprove, false)
  assert.equal(evaluateApprovalGates({...form, decisions: {issue: {action: 'rectify'}}}).canApprove, false)
  const state = {...form, decisions: {issue: verified}}
  const progress = evaluateManagerDispositionProgress(state)
  assert.equal(progress.completedMandatory, 1)
  assert.equal(progress.totalUnsavedCount, 1)
  assert.equal(progress.nextPendingTarget, null)
  assert.equal(evaluateApprovalGates(state).canApprove, true)
  assert.equal(evaluateApprovalGates({...state, note: ' '}).canApprove, false)
  assert.equal(evaluateManagerDispositionProgress({...state, savedDecisions: state.decisions}).totalUnsavedCount, 0)
})

test('历史例外核销需要本次证据，待办索引随填报切换', () => {
  const state = {...form, openPriorExceptions: [{id: 'old', title: '上期整改'}]}
  assert.deepEqual(evaluateManagerDispositionProgress(state).nextPendingTarget, {kind: 'prior', id: 'old'})
  assert.equal(evaluateApprovalGates({...state, decisions: {issue: verified}}).canApprove, false)
  const closed = {...state, priorDecisions: {old: {...verified, action: 'close'}}}
  assert.deepEqual(evaluateManagerDispositionProgress(closed).nextPendingTarget, {kind: 'item', key: 'issue'})
  assert.equal(evaluateApprovalGates({...closed, decisions: {issue: verified}}).canApprove, true)
})

test('文件与合同显示勾选信息，已读文字不能消除待核或旧版提示', () => {
  const counts = { version: 1, checked: 1, unchecked: 2, unknown: 0 }
  const base = { name: '合同.docx', parse_status: 'parsed', char_count: 32, readability: { state: 'readable' } }
  const confirmed = { ...base, checkbox_review: counts, checkbox_state: 'complete' }
  assert.equal(selectionNote(confirmed), '复选框 · 已勾选 1，未勾选 2')
  assert.equal(resolveMaterialReadability(confirmed).state, 'readable')
  assert.equal(selectionNote({ ...base, checkbox_state: 'legacy' }), '旧版未核对复选框')
  for (const item of [
    { ...base, checkbox_state: 'legacy' },
    { ...confirmed, checkbox_review: { ...counts, unknown: 1 } },
    { ...confirmed, checkbox_review: { ...counts, pending_images: 1 } },
    { ...base, checkbox_state: 'pending' },
  ]) {
    const resolved = resolveMaterialReadability(item)
    assert.equal(resolved.state, 'partial')
    assert.ok(resolved.statusLabel.includes('复选框'))
    const summary = summarizeContractReadability([item])
    assert.equal(summary.badgeLabel, '复选框待核')
    assert.ok(summary.detailLines[0].includes('复选框'))
    assert.ok(!summary.detailLines[0].includes('扫描页未识读'))
  }
})

test('有评分差异或缺少独立佐证时不显示全部通过', () => {
  for (const [key, expected] of [['score_differences', '计分存在差异'], ['score_doubts', '评分依据存疑']]) {
    const found = getAuditConclusionBadges({
      summary: { pass: 4, manual_review_required: true, [key]: 1 },
      coverageState: 'complete', ruleReviewState: 'complete', taskStatus: 'completed',
    })
    assert.ok(found.some(v => v.label === expected))
    assert.ok(!found.some(v => v.key === 'pass'))
  }
})

test('已有本地不符但综合未完成时保留业务结论，不误报原件识读异常', () => {
  const badges = getAuditConclusionBadges({ taskStatus: 'partial_success', coverageState: 'complete',
    ruleReviewState: 'incomplete', summary: { fail: 1, manual_review_required: true, synthesis_incomplete: true } })
  assert.ok(badges.some(b => b.key === 'fail'))
  assert.equal(badges.filter(b => b.label === '综合未完成').length, 1)
  assert.ok(!badges.some(b => b.key === 'manual_review_pages' || b.key === 'pass'))
})

test('表格核验有缺口时，不把正常识读的原件报为解析失败', () => {
  const state = { summary: { pass: 1, manual_review_required: true }, coverageState: 'incomplete',
    ruleReviewState: 'complete', taskStatus: 'completed' }
  const badges = getAuditConclusionBadges({ ...state, tableState: 'pending' })
  assert.ok(badges.some(b => b.label === '表格核验待补充'))
  assert.ok(!badges.some(b => b.key === 'pass' || b.label === '原件待人工复核'))
  assert.equal(getTaskRunBadgeMeta('completed', 'incomplete', 'complete', 'pending').label, '表格核验待补充')
  assert.ok(getAuditConclusionBadges(state).some(b => b.label === '原件待人工复核'))
})

test('解析失败的合同按无可读依据确认，未知状态的 ZIP 容器不误报', () => {
  const failed = { name:'无法解析.pdf', parse_status:'failed', readability:{ state:'unavailable' } }
  const zip = { name:'合同包.zip', parse_status:'raw_only', readability:{ state:'unavailable' } }
  const both = summarizeContractReadability([failed, zip])
  assert.deepEqual(both.unreadableItems, [failed])
  assert.deepEqual(both.unavailableItems, [zip])
  assert.equal(both.requiresExplicitAck, true)
  assert.equal(summarizeContractReadability([failed]).allUnreadable, true)
  assert.equal(summarizeContractReadability([zip]).requiresExplicitAck, false)
})


function scanFixture(pages, review = {}) {
  const warnings = pages.map(page => `第 ${page} 页复选框待核（识读）：清单不一致`)
  return {
    id: 'synthetic', name: '合成合同.pdf', parse_status: 'parsed_with_warning', parse_version_id: 'synthetic-v1',
    char_count: 3200, pages: 70, warnings, checkbox_state: 'pending',
    readability: { state: 'partial', reason: warnings[0], pending_scan_pages: pages.length, manual_review_pages: pages },
    checkbox_review: { version: 1, checked: 0, unchecked: 0, unknown: 0, pending_images: pages.length, ...review },
  }
}

test('旧版逐页疑点仅汇总页数，保留详情，不把页数当选项数', () => {
  const pages = Array.from({length: 64}, (_, i) => i + 1).filter(p => p <= 37 || (p >= 39 && p <= 40) || (p >= 45 && p <= 48) || p >= 52)
  const item = scanFixture(pages)
  const resolved = resolveMaterialReadability(item)
  const summary = summarizeContractReadability([item])
  assert.equal(resolved.warnings.length, 56)
  assert.equal(resolved.manualReviewPageLabel, '')
  assert.equal(resolved.explicitReason, '')
  assert.ok(canRetrySelections(item) && hasSelectionReview(item))
  for (const line of [selectionNote(item), resolved.summaryText, summary.headline, summary.detailLines[0]]) {
    assert.match(line, /旧版识读有 56 页需要重新核对，选项数量待确认/)
    assert.doesNotMatch(line, /1–37|56 幅图像|56 处|待人工复核|重新解析|清单不一致/)
  }
  assert.match(summary.headline, /重新识读疑点/)
  assert.equal(summary.requiresExplicitAck, false)
})

test('新版多页疑点折叠长页码，未知选项不显示零个已确认', () => {
  const pages = [1, 4, 7, 11, 22, 32, 42, 55, 63]
  const item = scanFixture(pages, { pending_pages: pages, can_redetect: true, pending_items: 0 })
  const summary = summarizeContractReadability([item])
  assert.match(summary.headline, /9 页.*选项数量待确认/)
  assert.doesNotMatch(summary.headline, /旧版|1、4、7|已勾选 0|未勾选 0|0 处|待人工复核/)
  assert.equal(summary.entries[0].resolved.warnings.length, pages.length)
  assert.equal(summary.badgeLabel, '复选框待核')
})

test('已定位疑点显示物理页与选项数，独立的同页和异页告警仍可见', () => {
  const item = scanFixture([8, 13], { pending_pages:[8, 13], pending_items:2, unknown:2, can_redetect:true })
  const summary = summarizeContractReadability([item])
  assert.match(summary.headline, /第 8、13 页有 2 处选项待确认/)
  assert.match(summary.headline, /查看并确认/)
  assert.doesNotMatch(summary.headline, /待人工复核|清单不一致|已勾选 0/)
  item.warnings.push('第 8 页扫描内容待人工复核：部分正文缺失', '第 30 页解析异常：扫描页渲染超限')
  item.readability.manual_review_pages = [8, 13, 30]
  const mixed = summarizeContractReadability([item])
  assert.match(mixed.headline, /第 8、30 页待人工复核/)
  assert.match(mixed.detailLines[0], /部分正文缺失/)
  assert.ok(mixed.entries[0].resolved.warnings.some(w => w.includes('扫描页渲染超限')))
})

test('无正文需显式确认，无法辨认不解除待核，正常识读保持简洁', () => {
  const item = scanFixture([2], { pending_pages:[2], pending_items:1, unknown:1, confirmed:1, can_redetect:false })
  assert.ok(hasSelectionReview(item) && !canRetrySelections(item))
  assert.doesNotMatch(summarizeContractReadability([item]).headline, /重新识读疑点/)
  const unreadable = summarizeContractReadability([{...item, char_count:0}])
  assert.equal(unreadable.requiresExplicitAck, true)
  assert.equal(unreadable.allUnreadable, true)
  assert.match(unreadable.headline, /未取得可读正文/)
  assert.match(unreadable.entries[0].resolved.summaryText, /0 字.*复选框待核/)
  const ok = {name:'合成合同.pdf', parse_status:'parsed', char_count:3200, checkbox_state:'complete',
    checkbox_review:{version:1,checked:4,unchecked:10,unknown:0,pending_images:0,pending_pages:[],pending_items:0,confirmed:0,can_redetect:false}}
  assert.equal(selectionNote(ok), '复选框 · 已勾选 4，未勾选 10')
  assert.equal(summarizeContractReadability([ok]).headline, '')
  assert.equal(hasSelectionReview(ok), false)
})

test('reviewUnitKind 区分旧版逐片、证据分组与未知粒度', () => {
  for (const input of [
    undefined, null, {}, { review_unit: '' }, { review_unit: '   ' }, { review_unit: '\t\n' },
    { review_unit: 'unit' }, { review_unit: ' unit ' },
  ]) {
    assert.equal(reviewUnitKind(input), 'unit')
  }
  assert.equal(reviewUnitKind({ review_unit: 'group' }), 'group')
  assert.equal(reviewUnitKind({ review_unit: ' group ' }), 'group')
  for (const unknown of ['section', 'future_v4', 'chapter', 'paragraph', ' future ', 123, true, {}]) {
    assert.equal(reviewUnitKind({ review_unit: unknown }), 'unknown', String(unknown))
  }
})

test('hasPointReview 对非初筛证据分组缺 synthesis_state 仍开启完成门槛，初筛保持豁免', () => {
  assert.equal(hasPointReview({ review_unit: 'group' }), true)
  assert.equal(hasPointReview({ review_unit: ' group ', total_pairs: 6, checked_pairs: 6 }), true)
  assert.equal(hasPointReview({ review_unit: 'group', fast_full_text: true }), false)
  assert.equal(hasPointReview({ review_unit: 'group', state: 'screening' }), false)
  assert.equal(hasPointReview({ review_unit: 'group', rule_review_state: 'screening' }), false)
  assert.equal(hasPointReview({ review_unit: 'unit', strict_full_text: false }), false)
  assert.equal(hasPointReview({ review_unit: '   ' }), false)
  assert.equal(hasPointReview(null), false)
})

test('pointReviewComplete 校验分组组数与对数自洽，且对未知粒度 fail-closed', () => {
  const unitReview = {
    review_unit: 'unit', total_points: 2, synthesized_points: 2,
    total_pairs: 6, checked_pairs: 6, synthesis_state: 'complete',
  }
  assert.equal(pointReviewComplete(unitReview), true)
  assert.equal(pointReviewComplete({ ...unitReview, checked_pairs: 5 }), false)

  const groupReview = {
    review_unit: 'group', total_groups: 3, total_points: 2, synthesized_points: 2,
    total_pairs: 6, checked_pairs: 6, synthesis_state: 'complete',
  }
  assert.equal(pointReviewComplete(groupReview), true)
  for (const changes of [
    { total_groups: 0 },
    { total_groups: undefined },
    { total_groups: -1 },
    { total_groups: 1.5, total_pairs: 3, checked_pairs: 3 },
    { total_groups: 1.5 },
    { total_groups: 2.5, total_pairs: 5, checked_pairs: 5 },
    { checked_pairs: 5 },
    { total_pairs: 5, checked_pairs: 5 },
    { total_pairs: 8, checked_pairs: 8 },
    { synthesized_points: 1 },
    { synthesis_state: 'running' },
    { synthesis_state: 'incomplete' },
    { synthesis_state: undefined },
    { total_points: 0, total_pairs: 0, checked_pairs: 0, synthesized_points: 0 },
  ]) {
    assert.equal(pointReviewComplete({ ...groupReview, ...changes }), false, JSON.stringify(changes))
  }

  for (const unknown of ['future', 'section', 'chapter']) {
    assert.equal(pointReviewComplete({ ...groupReview, review_unit: unknown }), false, unknown)
    assert.equal(pointReviewComplete({ ...unitReview, review_unit: unknown }), false, unknown)
  }
})

test('pointReviewCounts 与 pointReviewScopeNote 精确区分逐片、证据组与未知粒度', () => {
  const base = { total_points: 2, synthesized_points: 2, total_pairs: 6, checked_pairs: 6, synthesis_state: 'complete' }
  assert.equal(pointReviewCounts(base), '逐点逐片回执 6 / 6 · 跨材料综合 2 / 2 项')
  assert.equal(pointReviewCounts({ ...base, review_unit: 'unit' }), '逐点逐片回执 6 / 6 · 跨材料综合 2 / 2 项')
  assert.equal(pointReviewCounts({}), '逐点逐片回执 待统计 · 跨材料综合 待统计')

  const groupCounts = pointReviewCounts({ ...base, review_unit: 'group', total_groups: 3 })
  assert.equal(groupCounts, '规则与证据组核验 6 / 6 · 跨材料综合 2 / 2 项')
  assert.ok(!groupCounts.includes('逐片'))
  const groupPending = pointReviewCounts({ review_unit: 'group' })
  assert.equal(groupPending, '规则与证据组核验 待统计 · 跨材料综合 待统计')
  assert.ok(!groupPending.includes('逐片'))

  const unknownCounts = pointReviewCounts({ ...base, review_unit: 'future_v4' })
  assert.equal(unknownCounts, '规则核验回执 6 / 6 · 跨材料综合 2 / 2 项')
  assert.ok(!unknownCounts.includes('逐片') && !unknownCounts.includes('证据组'))

  assert.equal(pointReviewScopeNote(undefined), '')
  assert.equal(pointReviewScopeNote({ total_points: 0, total_units: 10 }), '')
  assert.equal(pointReviewScopeNote({ total_points: 4, total_units: 12 }), '共 4 个审核点，每点 12 个切片')
  assert.equal(pointReviewScopeNote({ review_unit: 'unit', total_points: 4, total_units: 12 }), '共 4 个审核点，每点 12 个切片')
  assert.equal(pointReviewScopeNote({ total_points: 4 }), '')

  const groupWithUnits = pointReviewScopeNote({ review_unit: 'group', total_points: 4, total_groups: 3, total_units: 12 })
  assert.equal(groupWithUnits, '共 4 个审核点，每点 3 个证据组（覆盖 12 个原文切片）')
  assert.ok(!groupWithUnits.includes('逐片'))

  const groupOnly = pointReviewScopeNote({ review_unit: 'group', total_points: 4, total_groups: 3 })
  assert.equal(groupOnly, '共 4 个审核点，每点 3 个证据组')
  assert.ok(!groupOnly.includes('逐片'))

  for (const missingGroup of [
    { review_unit: 'group', total_points: 4, total_units: 12 },
    { review_unit: 'group', total_points: 4, total_groups: 0, total_units: 12 },
    { review_unit: 'group', total_points: 4, total_groups: 1.5, total_units: 12 },
  ]) {
    const note = pointReviewScopeNote(missingGroup)
    assert.equal(note, '共 4 个审核点，证据组数待统计')
    assert.ok(!note.includes('逐片') && !note.includes('0 个证据组') && !note.includes('1.5 个证据组') && !note.includes('12 个切片'))
  }

  const unknownScope = pointReviewScopeNote({ review_unit: 'chapter', total_points: 4, total_groups: 3, total_units: 12 })
  assert.equal(unknownScope, '共 4 个审核点，核验粒度未识别，请以原文核对为准')
  assert.ok(!unknownScope.includes('逐片') && !unknownScope.includes('证据组'))
})

test('resumeReviewNotice 与 segmentReviewUnitKind 准确反映证据分组与未知粒度', () => {
  const legacyNotice = resumeReviewNotice('合成模型', false)
  assert.ok(legacyNotice.includes('每条规则逐片核对全部可读原文'))
  assert.ok(legacyNotice.includes('「合成模型」'))
  assert.equal(resumeReviewNotice('合成模型', false, 'unit'), legacyNotice)

  const groupNotice = resumeReviewNotice('合成模型', false, 'group')
  assert.ok(groupNotice.includes('每条规则按连续证据组核对全部可读原文'))
  assert.ok(groupNotice.includes('「合成模型」'))
  assert.ok(!groupNotice.includes('逐片'))

  const unknownNotice = resumeReviewNotice('合成模型', false, 'future')
  assert.ok(unknownNotice.includes('每条规则核对全部可读原文'))
  assert.ok(!unknownNotice.includes('逐片') && !unknownNotice.includes('证据组'))

  for (const unit of [undefined, 'unit', 'group', 'future']) {
    const resumed = resumeReviewNotice('合成模型', true, unit)
    assert.ok(resumed.includes('将复用通过校验的记录，继续未完成的核验或综合。'))
    assert.ok(!resumed.includes('逐片'))
  }

  assert.equal(segmentReviewUnitKind([]), 'unit')
  assert.equal(segmentReviewUnitKind([{}, { point_checks: [] }]), 'unit')
  assert.equal(segmentReviewUnitKind([{ point_checks: [{}, { review_unit: '' }, { review_unit: 'unit' }] }]), 'unit')
  assert.equal(segmentReviewUnitKind([{ point_checks: [{ review_unit: 'group' }] }]), 'group')
  assert.equal(segmentReviewUnitKind([
    { point_checks: [{ review_unit: 'unit' }] },
    { point_checks: [{ review_unit: 'group' }] },
  ]), 'group')
  assert.equal(segmentReviewUnitKind([{ point_checks: [{ review_unit: 'group' }, { review_unit: 'chapter' }] }]), 'unknown')
  assert.equal(segmentReviewUnitKind([{ point_checks: [{ review_unit: 'future_v4' }] }]), 'unknown')
})

test('证据组失败和重试保留中文原因及校验子码', () => {
  for (const [code, label] of [
    ['checks_group_invalid', '证据组回执无效'],
    ['group_source_duplicate', '同一审核点重复引用原片'],
    ['group_source_range', '原片号无效或越组'],
  ]) {
    const lines = formatIssueDetailLines({ validation_code: code, retry_of_reason: 'validation_failed', retry_of_code: code })
    for (const text of [lines.validationCode, lines.retryOrigin]) {
      assert.ok(text.includes(label))
      assert.ok(text.includes(code))
    }
    assert.ok(formatIssueDetailLines({ retry_of_reason: code }).retryOrigin.includes(label))
  }
  assert.ok(formatIssueDetailLines({ retry_of_reason: 'payment_required' }).retryOrigin.includes('额度'))
  assert.equal(formatIssueDetailLines({ validation_code: 'legacy_code' }).validationCode, '校验子码：legacy_code')
})

test('resolveEvidenceIndex 兼容缺失、未知版本、v1 规则映射与 1-based 材料越界防护', () => {
  assert.equal(resolveEvidenceIndex(undefined).state, 'absent')
  assert.equal(resolveEvidenceIndex(null).state, 'absent')

  const future = resolveEvidenceIndex({ version: 2, source_units: 100, source_files: 3, rules: [], families: [] })
  assert.equal(future.state, 'unsupported')
  assert.equal(future.version, 2)
  assert.equal(future.rules.length, 0)

  const v1 = resolveEvidenceIndex(
    {
      version: 1,
      source_units: 321,
      source_files: 3,
      rules: [
        { point_id: 'pt_internal_1', checked_units: 321, related_units: 18, conflict_units: 4, uncertain_units: 2 },
        { point_id: 'orphan_secret_id_99', checked_units: 321, related_units: 3, conflict_units: 0, uncertain_units: 1 },
      ],
      families: [
        { file_refs: [1, 3, 99], shared_units: 120, variant_units: 45 },
      ],
    },
    [{ id: 'pt_internal_1', code: 'SYN-01', title: '合成交付一致性' }],
    [{ point_id: 'pt_internal_1', code: 'SYN-01', title: '合成交付一致性' }],
    [
      { id: 'mat-1', display_filename: '合成文档甲.docx' },
      { id: 'mat-2', display_filename: '合成文档乙.pdf' },
      { id: 'mat-3', display_filename: '合成清册丙.xlsx' },
    ],
  )
  assert.equal(v1.state, 'v1')
  assert.equal(v1.sourceUnits, 321)
  assert.equal(v1.sourceFiles, 3)
  assert.equal(v1.rules.length, 2)
  assert.equal(v1.rules[0].code, 'SYN-01')
  assert.equal(v1.rules[0].title, '合成交付一致性')
  assert.equal(v1.rules[0].hasLink, true)
  assert.equal(v1.rules[1].title, '审核点 #2')
  assert.ok(!v1.rules[1].displayLabel.includes('orphan_secret_id_99'))
  assert.equal(v1.rules[1].hasLink, false)
  assert.equal(v1.rulesByPointId.get('pt_internal_1')?.conflictUnits, 4)

  assert.equal(v1.families.length, 1)
  assert.equal(v1.families[0].fileRefs[0].label, '合成文档甲.docx')
  assert.equal(v1.families[0].fileRefs[0].resolved, true)
  assert.equal(v1.families[0].fileRefs[1].label, '合成清册丙.xlsx')
  assert.equal(v1.families[0].fileRefs[1].resolved, true)
  assert.equal(v1.families[0].fileRefs[2].resolved, false)
  assert.ok(v1.families[0].fileRefs[2].label.includes('#99'))
  assert.equal(v1.families[0].sharedUnits, 120)
  assert.equal(v1.families[0].variantUnits, 45)
})

test('buildAppliedRulesSnapshot 按冻结快照分组且不以 rule_type=mandatory 推定通用', () => {
  const globalPts = Array.from({ length: 4 }, (_, i) => ({
    id: `g-${i + 1}`, version_id: 'v-global', code: `GLB-0${i + 1}`, title: `通用项${i + 1}`,
    rule_type: 'mandatory', category: '通用', standard: `通用标准${i + 1}`, severity: 'major',
  }))
  const specPts = Array.from({ length: 7 }, (_, i) => ({
    id: `s-${i + 1}`, version_id: 'v-spec', code: `SPC-0${i + 1}`, title: `专项项${i + 1}`,
    rule_type: 'mandatory', category: '专项', standard: `专项标准${i + 1}`, severity: 'normal',
  }))

  const snap = buildAppliedRulesSnapshot({
    mode: 'audit',
    rule_versions: [
      { version_id: 'v-global', tag_id: 'g', tag_name: '通用', name: '通用 v1', status: 'published' },
      { version_id: 'v-spec', tag_id: 's', tag_name: '合成专项', name: '专项 v2', status: 'published', selection_mode: 'explicit' },
    ],
    points: [...globalPts, ...specPts],
    results: [
      { point_id: 'g-1', code: 'GLB-01', title: '通用项1', verdict: 'pass' },
      { point_id: 's-1', code: 'SPC-01', title: '专项项1', verdict: 'fail' },
    ],
  })
  assert.equal(snap.totalPoints, 11)
  assert.equal(snap.globalCount, 4)
  assert.equal(snap.specialtyCount, 7)
  assert.equal(snap.unrecordedCount, 0)
  assert.equal(snap.pendingVerdictCount, 9)
  assert.equal(snap.groups.map(g => `${g.kind}:${g.count}`).join(','), 'global:4,specialty:7')

  // Missing rule_versions must never classify mandatory points as global
  const noVersions = buildAppliedRulesSnapshot({
    mode: 'audit',
    rule_versions: [],
    points: [...globalPts.slice(0, 2), ...specPts.slice(0, 2)],
    results: [],
  })
  assert.equal(noVersions.globalCount, 0)
  assert.equal(noVersions.specialtyCount, 0)
  assert.equal(noVersions.unrecordedCount, 4)
  assert.equal(noVersions.pendingVerdictCount, 4)
  assert.equal(noVersions.hasUnrecordedVersions, true)

  // Results-only legacy fallback
  const resultsOnly = buildAppliedRulesSnapshot({
    mode: 'audit',
    rule_versions: [],
    points: [],
    results: [
      { point_id: 'old-1', code: 'OLD-01', title: '旧记录规则', rule_type: 'mandatory', verdict: 'doubt' },
    ],
  })
  assert.equal(resultsOnly.sourceMode, 'results_fallback')
  assert.equal(resultsOnly.isResultsFallback, true)
  assert.equal(resultsOnly.globalCount, 0)
  assert.equal(resultsOnly.unrecordedCount, 1)
  assert.equal(resultsOnly.items[0].verdict, 'doubt')
})

test('已使用的规则按真实快照字段区分改名通用版、专项和项目合同，重号不串结果', () => {
  const report = {
    rule_versions: [
      { id: 'baseline', tag_id: 't0', name: '春季基线' },
      { id: 'component', tag_id: 't1', tag_name: '巡检', name: '通用模板导入' },
      { id: 'clause', name: '项目合同 · 合成样本', project_id: 'project', contract: { id: 'file' } },
    ],
    points: [
      { id: 'global', version_id: 'baseline', code: 'timeline', builtin: 'timeline', title: '时间核对' },
      { id: 's1', version_id: 'component', code: 'X-01', title: '期间', rule_type: 'mandatory' },
      { id: 's2', version_id: 'component', code: 'X-01', title: '期间', requires_contract_basis: true },
      { id: 'c', version_id: 'clause', code: 'HT-01', title: '确认条款' },
    ],
    results: [
      { point_id: 's2', verdict: 'doubt', diagnostic_code: 'contract_required' },
      { point_id: 's1', verdict: 'pass' },
    ],
  }
  const snapshot = buildAppliedRulesSnapshot(report)
  assert.deepEqual(snapshot.groups.map(g => [g.kind, g.count]), [['global', 1], ['specialty', 2], ['contract', 1]])
  assert.equal(snapshot.contractCount, 1)
  assert.equal(snapshot.items[0].code, '')
  assert.equal(snapshot.items[1].verdict, 'pass')
  assert.equal(snapshot.items[2].verdict, 'doubt')
  assert.equal(snapshot.items[2].needsContract, true)
  assert.equal(snapshot.items[3].hasResult, false)
})

test('liveAuditStream 版本递增、过期响应丢弃、失败不推进与五态合并', () => {
  assert.equal(normalizeResultsVersion(undefined), null)
  assert.equal(normalizeResultsVersion(-1), null)
  assert.equal(normalizeResultsVersion(1.5), null)
  assert.equal(normalizeResultsVersion(0), 0)
  assert.equal(normalizeResultsVersion(3), 3)

  // Legacy without results_version never triggers redundant refreshes
  assert.equal(shouldRefreshLiveDetail(null, null), false)
  assert.equal(shouldRefreshLiveDetail(null, 0), false)
  assert.equal(shouldRefreshLiveDetail(null, 1), true)
  assert.equal(shouldRefreshLiveDetail(0, 0), false)
  assert.equal(shouldRefreshLiveDetail(0, 1), true)
  assert.equal(shouldRefreshLiveDetail(2, 2), false)
  assert.equal(shouldRefreshLiveDetail(2, 1), false)
  assert.equal(shouldRefreshLiveDetail(2, 3), true)

  const baseCtx = {
    expectedAuditId: 'a1',
    expectedView: '',
    expectedEpoch: 1,
    currentAuditId: 'a1',
    currentView: '',
    currentEpoch: 1,
    displayedVersion: 2,
    responseAuditId: 'a1',
  }
  // Drop stale / equal / unversioned live response, accept newer or forced terminal
  assert.equal(shouldApplyLiveDetailResponse({ ...baseCtx, responseVersion: 1 }), false)
  assert.equal(shouldApplyLiveDetailResponse({ ...baseCtx, responseVersion: 2 }), false)
  assert.equal(shouldApplyLiveDetailResponse({ ...baseCtx, responseVersion: null }), false)
  assert.equal(shouldApplyLiveDetailResponse({ ...baseCtx, responseVersion: 3 }), true)
  assert.equal(shouldApplyLiveDetailResponse({ ...baseCtx, responseVersion: 1, forceTerminal: true }), true)
  // Drop cross-audit / cross-epoch responses even if forceTerminal
  assert.equal(shouldApplyLiveDetailResponse({ ...baseCtx, currentAuditId: 'a2', responseVersion: 3, forceTerminal: true }), false)
  assert.equal(shouldApplyLiveDetailResponse({ ...baseCtx, currentEpoch: 2, responseVersion: 3, forceTerminal: true }), false)

  // Progress point_states override detail point_states, ignoring invalid phases
  const merged = resolvePointRunStates(
    [
      { point_id: 'p1', state: 'synthesizing' },
      { point_id: 'p2', state: 'failed' },
      { point_id: 'p3', state: 'unknown_phase' },
    ],
    [
      { point_id: 'p1', state: 'checking' },
      { point_id: 'p4', state: 'queued' },
    ],
  )
  assert.equal(merged.get('p1'), 'synthesizing')
  assert.equal(merged.get('p2'), 'failed')
  assert.equal(merged.has('p3'), false)
  assert.equal(merged.get('p4'), 'queued')

  // Unsettled / incomplete / synthesis_incomplete items never count as settled doneCount
  const summaryFallback = summarizeLiveProgress({
    totalPoints: 6,
    results: [
      { verdict: 'pass' },
      { verdict: 'fail' },
      { verdict: 'incomplete' },
      { verdict: 'doubt', synthesis_incomplete: true },
    ],
    progress: { remaining_points: 4, pending_tables: 1 },
  })
  assert.deepEqual(summaryFallback, {
    doneCount: 2,
    totalCount: 6,
    remainingPoints: 4,
    pendingTables: 1,
    hasStageResults: true,
    isCombinedRerunScope: false,
  })

  // With detail.point_states present, doneCount follows same-version detail.point_states === 'completed'
  // and version skew (progress v2 ahead of detail v1) never mixes v2 remaining_points into v1 detail!
  const skewed = summarizeLiveProgress({
    totalPoints: 6,
    results: [
      { point_id: 'p1', verdict: 'pass' },
      { point_id: 'p2', verdict: 'doubt', synthesis_incomplete: true },
    ],
    progress: { results_version: 2, remaining_points: 3, pending_tables: 0 },
    detail: {
      results_version: 1,
      remaining_points: 5,
      pending_tables: 1,
      point_states: [
        { point_id: 'p1', state: 'completed' },
        { point_id: 'p2', state: 'checking' },
        { point_id: 'p3', state: 'queued' },
        { point_id: 'p4', state: 'queued' },
        { point_id: 'p5', state: 'queued' },
        { point_id: 'p6', state: 'queued' },
      ],
    },
  })
  assert.deepEqual(skewed, {
    doneCount: 1,
    totalCount: 6,
    remainingPoints: 5,
    pendingTables: 1,
    hasStageResults: true,
    isCombinedRerunScope: false,
  })

  // Ahead progress must not prematurely mark a point completed before detail catches up
  const skewStates = resolvePointRunStates(
    [
      { point_id: 'p1', state: 'completed' },
      { point_id: 'p2', state: 'completed' },
      { point_id: 'p3', state: 'synthesizing' },
    ],
    [
      { point_id: 'p1', state: 'completed' },
      { point_id: 'p2', state: 'checking' },
      { point_id: 'p3', state: 'queued' },
    ],
    { progressVersion: 2, detailVersion: 1 },
  )
  assert.equal(skewStates.get('p1'), 'completed')
  assert.equal(skewStates.get('p2'), 'checking')
  assert.equal(skewStates.get('p3'), 'synthesizing')

  // Combined view scopes live progress to current rerun point_states (inherited rules excluded)
  const combinedLive = summarizeLiveProgress({
    totalPoints: 6,
    results: [
      { point_id: 'p1', verdict: 'pass' },
      { point_id: 'p2', verdict: 'doubt', synthesis_incomplete: true },
      { point_id: 'p3', verdict: 'pass' },
      { point_id: 'p4', verdict: 'fail' },
    ],
    progress: { results_version: 1, remaining_points: 1, pending_tables: 0 },
    detail: {
      results_version: 1,
      combined: true,
      remaining_points: 1,
      pending_tables: 0,
      point_states: [
        { point_id: 'p1', state: 'completed' },
        { point_id: 'p2', state: 'checking' },
      ],
    },
  })
  assert.deepEqual(combinedLive, {
    doneCount: 1,
    totalCount: 2,
    remainingPoints: 1,
    pendingTables: 0,
    hasStageResults: true,
    isCombinedRerunScope: true,
  })
})

test('tableReview 待核表数、总数待定、行级 pending 不算有佐证与送审阻断', () => {
  // pending=true must NEVER render 有佐证 even if judgment=support, and must stay in issue filter
  const pendingLine = {
    cell: 'B4', row: 4, item: '指标甲', actual: '5', limit: '5',
    judgment: 'support', pending: true, reason: '跨页合并行待核', citations: [],
  }
  const supportLine = {
    cell: 'B5', row: 5, item: '指标乙', actual: '5', limit: '5',
    judgment: 'support', citations: [],
  }
  assert.deepEqual(scoreLineSupportState(pendingLine), { label: '待核', alert: true, pending: true })
  assert.deepEqual(scoreLineSupportState(supportLine), { label: '有佐证', alert: false, pending: false })
  assert.equal(isScoreLineIssue(pendingLine, false), true)
  assert.equal(isScoreLineIssue(pendingLine, true), true)
  assert.equal(isScoreLineIssue(supportLine, false), false)

  // total_items_known=false must omit denominator / total_items and still block submission
  const unknownTotalReview = {
    state: 'pending',
    total_items: 4,
    total_items_known: false,
    reviewed_items: 4,
    pending_tables: 1,
    tables: [
      { file_id: 'f1', id: 't1', name: '表一', state: 'pending', pending: ['数字列未映射'] },
      { file_id: 'f1', id: 't2', name: '表二', state: 'complete', items: [supportLine, pendingLine] },
    ],
  }
  assert.equal(pendingTableCount(unknownTotalReview), 1)
  const unknownProg = formatTableReviewProgress(unknownTotalReview)
  assert.equal(unknownProg.denominatorKnown, false)
  assert.equal(unknownProg.text, '已核对佐证 4 项')
  assert.ok(!unknownProg.text.includes('/ 4'))
  assert.equal(hasPendingTables(unknownTotalReview), true)
  assert.ok(pendingTableBlockReason(unknownTotalReview).includes('1 张待核表格'))

  const legacyPartial = { ...unknownTotalReview, total_items_known: undefined }
  assert.equal(formatTableReviewProgress(legacyPartial).denominatorKnown, false)
  assert.equal(hasPendingTables({ ...legacyPartial, state: 'complete', pending_tables: 0, tables: [], total_items: 6 }, 'complete'), true)

  // Known denominator includes located-but-pending items; still blocks submission when pending_tables > 0
  const knownTotalReview = {
    state: 'pending',
    total_items: 5,
    total_items_known: true,
    reviewed_items: 3,
    pending_tables: 1,
    tables: [{ file_id: 'f1', id: 't1', name: '表一', state: 'pending' }],
  }
  const knownProg = formatTableReviewProgress(knownTotalReview)
  assert.equal(knownProg.denominatorKnown, true)
  assert.equal(knownProg.text, '已核对佐证 3 / 5 项')
  assert.equal(hasPendingTables(knownTotalReview), true)

  // Complete tables with zero pending rows allow submission
  const completeReview = {
    state: 'complete',
    total_items: 5,
    total_items_known: true,
    reviewed_items: 5,
    pending_tables: 0,
    tables: [{ file_id: 'f1', id: 't1', name: '表一', state: 'complete', items: [supportLine] }],
  }
  assert.equal(hasPendingTables(completeReview, 'complete'), false)
  assert.equal(pendingTableBlockReason(completeReview, 'complete'), '')

  // Complete tables with a single pending=true line still block submission
  const pendingRowOnlyReview = {
    state: 'complete',
    total_items: 2,
    total_items_known: true,
    reviewed_items: 1,
    pending_tables: 0,
    tables: [{ file_id: 'f1', id: 't1', name: '表一', state: 'complete', items: [supportLine, pendingLine] }],
  }
  assert.equal(hasPendingTables(pendingRowOnlyReview, 'complete'), true)
  assert.ok(pendingTableBlockReason(pendingRowOnlyReview, 'complete').length > 0)
})

test('本地进度含零计数时不声称模型已执行，缺失回执不能显示完整', () => {
  for (const stage of ['reading', 'verifying', 'synthesizing']) {
    assert.equal(auditStageLabel({ stage }), '')
    for (const fields of [{ local_units: 0 }, { local_units: 5 }, { local_pairs: 0, ai_pairs: 0 }]) {
      const label = auditStageLabel({ stage, ...fields })
      assert.ok(label && !/AI|模型/.test(label))
    }
  }
  const complete = { total_points: 2, synthesized_points: 2, total_pairs: 4, checked_pairs: 4, synthesis_state: 'complete' }
  assert.equal(pointReviewComplete({ ...complete, local_pairs: 4, ai_pairs: 0 }), true)
  assert.equal(pointReviewComplete({ ...complete, local_pairs: 2, ai_pairs: 1 }), false)
  assert.equal(hasSourceGap({ state: 'legacy' }), false)
  assert.equal(hasSourceGap({ state: 'complete', total_segments: 12, reviewed_segments: 11 }), true)
  assert.equal(hasSourceGap({ state: 'complete', files: [{ status: 'complete', pending_ranges: ['2-3'] }] }), true)
})

test('表格待核会扣减已审文件数，原文缺口仍按原片单独判定', () => {
  const file = { status: 'manual', table_state: 'pending', total_segments: 4, reviewed_segments: 4 }
  const coverage = { state: 'incomplete', total_files: 1, reviewed_files: 0, table_state: 'pending',
    total_segments: 4, reviewed_segments: 4, files: [file] }
  assert.equal(hasSourceGap(coverage), false)
  assert.equal(hasSourceGap({ ...coverage, files: [{ ...file, pending_ranges: ['4'] }] }), true)
  assert.equal(hasSourceGap({ ...coverage, reviewed_segments: 3 }), true)
  assert.equal(hasSourceGap({ ...coverage, total_files: 2 }), true)
  assert.equal(hasSourceGap({ ...coverage, files: [{ ...file, table_state: undefined }] }), true)
})

test('文件核验按快照标识关联，独立于全批结论，重复记录优先暴露问题', () => {
  const checks = [{ file_id: 'f10', verdict: 'pass' }, { file_id: 'f1', verdict: 'pass' }, { file_id: 'f1', verdict: 'fail' }]
  assert.equal(fileCheckFor(checks, 'f1').verdict, 'fail')
  assert.equal(fileCheckFor(checks, 'f10').verdict, 'pass')
  assert.equal(fileCheckFor(checks, 'f2'), null)
  assert.equal(fileCheckFor(undefined, 'f2'), null)
  assert.equal(fileCheckFor([{ file_id: 'f1', verdict: 'unknown' }], 'f1'), null)
  assert.equal(hasFileConflict({ verdict: 'pass', file_checks: checks }), true)
  assert.equal(hasFileConflict({ verdict: 'not_applicable', file_checks: checks }), true)
  assert.equal(hasFileConflict({ verdict: 'pass' }), false)
})

test('算术模式忽略历史佐证疑点，续跑的表格缺口仍阻断', () => {
  assert.equal(tableReviewIssues({ score_mode: 'arithmetic', doubts: 4, differences: 1 }), '计分差异 1 处')
  assert.equal(tableReviewIssues({ score_mode: 'evidence', doubts: 4 }), '佐证存疑 4 项')
  assert.equal(tableReviewIssues({ doubts: 4 }), '佐证存疑 4 项')
  for (const gap of [{ pending_tables: 1 }, { table_state: 'pending' }, { table_state: 'running' }]) {
    const state = auditTableState({ ...gap, coverage: { table_state: 'complete' } })
    assert.ok(hasPendingTables({ state: 'complete', tables: [] }, state))
  }
})

test('TEN-1222 算术评分模式、本地结构化取证、覆盖拆分与规则分组方式', () => {
  // Arithmetic score mode: no judgment column/doubts, keeps pending/differences/blocking
  assert.equal(isArithmeticScoreMode({ score_mode: 'arithmetic' }), true)
  assert.equal(isArithmeticScoreMode({ scope: 'document' }), true)
  assert.equal(isArithmeticScoreMode({ score_mode: 'evidence' }), false)
  assert.equal(isArithmeticScoreMode({}), false)

  const cleanNoJudgment = { cell: 'B2', row: 2, item: '指标一', actual: '5', limit: '5', citations: [] }
  const diffNoJudgment = { cell: 'B3', row: 3, item: '指标二', actual: '6', limit: '5', differences: ['实得超上限'], citations: [] }
  const pendingNoJudgment = { cell: 'B4', row: 4, item: '指标三', actual: '3', limit: '5', pending: true, reason: '合计待核', citations: [] }
  assert.equal(isScoreLineIssue(cleanNoJudgment, true), false)
  assert.equal(isScoreLineIssue(diffNoJudgment, true), true)
  assert.equal(isScoreLineIssue(pendingNoJudgment, true), true)

  const arithUnknown = {
    score_mode: 'arithmetic',
    state: 'pending',
    total_items: 3,
    total_items_known: false,
    reviewed_items: 2,
    pending_tables: 1,
    tables: [{ file_id: 'f1', id: 't1', name: '评分表', state: 'pending' }],
  }
  const arithProg = formatTableReviewProgress(arithUnknown)
  assert.equal(arithProg.denominatorKnown, false)
  assert.equal(arithProg.text, '已核算 2 项')
  assert.ok(!arithProg.text.includes('佐证') && !arithProg.text.includes('/ 3'))
  assert.equal(hasPendingTables(arithUnknown), true)

  const arithDone = {
    score_mode: 'arithmetic',
    state: 'complete',
    total_items: 3,
    total_items_known: true,
    reviewed_items: 3,
    pending_tables: 0,
    tables: [{ file_id: 'f1', id: 't1', name: '评分表', state: 'complete', items: [cleanNoJudgment] }],
  }
  assert.equal(formatTableReviewProgress(arithDone).text, '表内核算 3 项')
  assert.equal(hasPendingTables(arithDone), false)

  // Local reading & local_pairs / ai_pairs never claim AI audited
  const localNote = formatLocalReadingNote(8)
  assert.ok(localNote.includes('本地结构化取证 8 个原片') && !localNote.includes('AI 已审核'))
  assert.equal(formatLocalReadingNote(0), '')
  const split = pointReviewMethodSplit({ local_pairs: 5, ai_pairs: 7 })
  assert.ok(split.includes('本地分析 5') && split.includes('模型核验 7') && !split.includes('逐片模型审核'))
  assert.equal(pointReviewMethodSplit({}), '')

  // check_method & review_group in applied rules
  assert.equal(formatCheckMethodLabel('local'), '本地分析')
  assert.equal(formatCheckMethodLabel('hybrid'), '本地+模型')
  assert.equal(formatCheckMethodLabel('ai'), '模型核验')
  assert.equal(formatCheckMethodLabel('unknown'), '')

  const snap = buildAppliedRulesSnapshot({
    rule_versions: [{ version_id: 'vg', tag_name: '通用', name: '通用 v1', is_global: true }],
    points: [
      { id: 'p1', version_id: 'vg', code: 'R-01', title: '材料核对', review_group: '材料与引用', standard: 's1' },
      { id: 'p2', version_id: 'vg', code: 'R-02', title: '日期核对', review_group: '日期与频次', standard: 's2' },
    ],
    results: [
      { point_id: 'p1', verdict: 'pass', check_method: 'local' },
      { point_id: 'p2', verdict: 'fail', check_method: 'hybrid' },
    ],
  })
  assert.deepEqual(snap.reviewGroups, ['材料与引用', '日期与频次'])
  assert.equal(snap.items[0].checkMethod, 'local')
  assert.equal(snap.items[1].checkMethod, 'hybrid')
})

test('BATCH-1224-NEXT Word 嵌入图片人工确认、pending_figures、image_gaps 与旧版兼容', () => {
  // 1. Word .docx hasSelectionReview true on pending_items / confirmed / pending_figures / pending_images,
  //    while canRetrySelections stays strictly false (even if legacy can_redetect: true).
  const docxPending = {
    id: 'w1',
    name: '验收记录.docx',
    parse_status: 'parsed_with_warning',
    char_count: 880,
    pages: 0,
    warnings: ['嵌入图片 1复选框待核（识读）：勾选痕迹模糊'],
    checkbox_state: 'pending',
    checkbox_review: {
      version: 1,
      checked: 2,
      unchecked: 1,
      unknown: 2,
      pending_images: 2,
      pending_items: 2,
      pending_figures: [1, 3],
      confirmed: 0,
      can_redetect: true,
    },
  }
  assert.equal(hasSelectionReview(docxPending), true)
  assert.equal(canRetrySelections(docxPending), false)
  assert.equal(selectionIssue(docxPending), '复选框待核')

  const docxNote = selectionNote(docxPending)
  assert.match(docxNote, /嵌入图片 1、3/)
  assert.match(docxNote, /2 处选项待确认/)
  assert.doesNotMatch(docxNote, /第\s*\d+\s*页/)

  const docxResolved = resolveMaterialReadability(docxPending)
  assert.equal(docxResolved.state, 'partial')
  assert.equal(docxResolved.usesImageLocators, true)
  assert.equal(docxResolved.selectionHint, '请点「查看并确认」对照嵌入图片核对选项。')
  assert.match(docxResolved.summaryText, /嵌入图片 1、3/)
  assert.doesNotMatch(docxResolved.summaryText, /第\s*\d+\s*页/)
  assert.match(formatContractPartialWarning(docxResolved), /请点「查看并确认」对照嵌入图片核对选项。/)

  // Confirmed-only .docx (0 pending) still exposes 查看人工确认, never retry
  const docxConfirmedOnly = {
    id: 'w2',
    name: '已核对记录.docx',
    parse_status: 'parsed',
    char_count: 600,
    checkbox_state: 'complete',
    checkbox_review: {
      version: 1,
      checked: 3,
      unchecked: 1,
      unknown: 0,
      pending_images: 0,
      pending_items: 0,
      pending_figures: [],
      confirmed: 1,
    },
  }
  assert.equal(hasSelectionReview(docxConfirmedOnly), true)
  assert.equal(canRetrySelections(docxConfirmedOnly), false)
  assert.equal(selectionIssue(docxConfirmedOnly), '')

  // Legacy .docx with only pending_images (no pending_figures / pending_items)
  const docxLegacyPending = {
    id: 'w3',
    name: '旧版记录.docx',
    parse_status: 'parsed_with_warning',
    char_count: 500,
    checkbox_state: 'pending',
    checkbox_review: { version: 1, checked: 0, unchecked: 0, unknown: 0, pending_images: 1 },
  }
  assert.equal(hasSelectionReview(docxLegacyPending), true)
  assert.equal(canRetrySelections(docxLegacyPending), false)

  // Clean .docx with no pending or confirmed items -> false
  const docxClean = {
    id: 'w4',
    name: '干净文档.docx',
    parse_status: 'parsed',
    char_count: 500,
    checkbox_state: 'complete',
    checkbox_review: { version: 1, checked: 2, unchecked: 3, unknown: 0 },
  }
  assert.equal(hasSelectionReview(docxClean), false)
  assert.equal(canRetrySelections(docxClean), false)

  // Legacy .doc stays false; .xlsx/.pptx support embedded review when items/figures exist, never retry
  assert.equal(
    hasSelectionReview({ ...docxPending, name: '旧版.doc' }),
    false,
  )
  assert.equal(
    canRetrySelections({ ...docxPending, name: '旧版.doc' }),
    false,
  )
  const xlsxEmbedded = {
    id: 'x1',
    name: '检查表.xlsx',
    parse_status: 'parsed_with_warning',
    char_count: 420,
    checkbox_state: 'pending',
    checkbox_review: { version: 1, checked: 0, unchecked: 0, unknown: 1, pending_items: 1, pending_figures: [2] },
  }
  assert.equal(hasSelectionReview(xlsxEmbedded), true)
  assert.equal(canRetrySelections(xlsxEmbedded), false)
  assert.match(selectionNote(xlsxEmbedded), /嵌入图片 2/)
  assert.doesNotMatch(selectionNote(xlsxEmbedded), /第\s*2\s*页/)
  assert.equal(
    hasSelectionReview({ id: 'x2', name: '纯表.xlsx', parse_status: 'parsed', char_count: 420 }),
    false,
  )

  // 2. formatCheckboxItemLocation prefers locator_label -> figure_index -> embedded fallback; NEVER "第 N 页" for Word/embedded
  assert.equal(
    formatCheckboxItemLocation({ page: 0, locator_label: '嵌入图片 1', figure_index: 1 }, docxPending),
    '嵌入图片 1',
  )
  assert.equal(
    formatCheckboxItemLocation({ page: 0, figure_index: 3 }, docxPending),
    '嵌入图片 3',
  )
  assert.equal(
    formatCheckboxItemLocation(
      { page: 0, figure_index: 6 },
      { name: '演练.docx', warnings: ['嵌入图片 6（验收意见表）复选框待核（识读）'] },
    ),
    '嵌入图片 6（验收意见表）',
  )
  assert.equal(formatCheckboxItemLocation({ page: 0 }, docxPending), '嵌入图片')
  assert.equal(formatCheckboxItemLocation({ page: 4 }, docxPending), '嵌入图片 4')
  assert.equal(formatCheckboxItemLocation({ page: 0 }, xlsxEmbedded), '嵌入图片')
  assert.equal(formatCheckboxItemLocation({ page: 6 }, { name: '扫描件.pdf' }), '第 6 页')
  assert.equal(formatCheckboxItemLocation({ page: 0 }, { name: '扫描件.pdf' }), '未定位页面')

  // 3. Undecodable EMF/WMF/SVG image_gaps: explicit remediation, NO fake checkbox controls, NO "第 N 页"
  const docxImageGapsOnly = {
    id: 'w-gap',
    name: '矢量截图说明.docx',
    parse_status: 'parsed_with_warning',
    char_count: 320,
    pages: 0,
    warnings: [
      '嵌入图片 1无法解码（EMF 矢量图暂不支持离线直接识读），请核对原件或将矢量图转为 PNG/JPG 或导出 PDF 后重新解析。',
      '嵌入图片 2无法解码（SVG 矢量图暂不支持离线直接识读），请核对原件或将矢量图转为 PNG/JPG 或导出 PDF 后重新解析。',
    ],
    checkbox_state: 'complete',
    checkbox_review: { version: 1, checked: 0, unchecked: 0, unknown: 0 },
    readability: { state: 'partial', char_count: 320, pages: 0 },
    image_gaps: [
      {
        figure_index: 1,
        locator_label: '嵌入图片 1',
        media_part: 'word/media/image1.emf',
        format: 'emf',
        state: 'unknown',
        reason_code: 'unsupported_vector_emf',
        reason: 'EMF 矢量图暂不支持离线直接识读',
        remediation: '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。',
      },
      {
        figure_index: 2,
        locator_label: '嵌入图片 2',
        media_part: 'word/media/image2.svg',
        format: 'svg',
        state: 'unknown',
        reason_code: 'unsupported_vector_svg',
        reason: 'SVG 矢量图暂不支持离线直接识读',
      },
    ],
  }
  assert.equal(selectionIssue(docxImageGapsOnly), '')
  assert.equal(hasSelectionReview(docxImageGapsOnly), false)
  assert.equal(canRetrySelections(docxImageGapsOnly), false)

  const gapResolved = resolveMaterialReadability(docxImageGapsOnly)
  assert.equal(gapResolved.state, 'partial')
  assert.equal(gapResolved.usesImageLocators, true)
  assert.equal(gapResolved.imageGaps.length, 2)
  assert.match(gapResolved.imageGapHint, /PNG\/JPG/)
  assert.equal(gapResolved.manualReviewPageLabel, '嵌入图片 1–2')
  assert.match(gapResolved.summaryText, /嵌入图片 1–2/)
  assert.match(gapResolved.summaryText, /EMF\/SVG/)
  assert.match(gapResolved.summaryText, /待人工复核/)
  assert.doesNotMatch(gapResolved.summaryText, /复选框待核|第\s*\d+\s*页/)

  const gapContractWarn = formatContractPartialWarning(gapResolved)
  assert.match(gapContractWarn, /EMF\/SVG/)
  assert.match(gapContractWarn, /PNG\/JPG/)
  assert.doesNotMatch(gapContractWarn, /复选框待核|第\s*\d+\s*页/)
  assert.equal(summarizeContractReadability([docxImageGapsOnly]).badgeLabel, '部分图片未识读')
  assert.equal(formatManualReviewLocations(docxImageGapsOnly), '嵌入图片 1–2')

  // 4. Mixed .docx with both a real pending checkbox figure and a separate undecodable image gap
  const docxMixed = {
    ...docxPending,
    checkbox_review: { ...docxPending.checkbox_review, pending_figures: [1], pending_items: 1, unknown: 1 },
    image_gaps: [
      {
        figure_index: 2,
        locator_label: '嵌入图片 2',
        format: 'wmf',
        reason_code: 'unsupported_vector_wmf',
        reason: 'WMF 矢量图暂不支持离线直接识读',
      },
    ],
  }
  const mixedResolved = resolveMaterialReadability(docxMixed)
  assert.equal(hasSelectionReview(docxMixed), true)
  assert.equal(canRetrySelections(docxMixed), false)
  assert.equal(mixedResolved.selectionHint, '请点「查看并确认」对照嵌入图片核对选项。')
  assert.equal(mixedResolved.manualReviewPageLabel, '嵌入图片 2')
  assert.equal(mixedResolved.imageGaps.length, 1)
  assert.match(mixedResolved.imageGapHint, /PNG\/JPG/)
})
