<script setup lang="ts">
import { ref } from 'vue'
import {
  CircleCheckFilled,
  CircleCloseFilled,
  Document,
  Download,
  Folder,
  FolderOpened,
  Search,
  WarningFilled,
} from '@element-plus/icons-vue'
import type { AuditSnapshotFileRef } from '@/api/types'
import { displayRuleTitle, verdictPill } from '@/utils/ruleDisplay'
import ListPagination from '@/components/ListPagination.vue'
import {
  MAX_INLINE_ACTIONABLE_FINDINGS,
  VERIFY_FILTER_OPTIONS,
  contractReadBadgeMeta,
  snapshotFileId,
  snapshotName,
  type DirectoryNode,
  type FileVerifyKey,
  type LinkedFinding,
  type PackageFileItem,
} from './reportPackageModel'

const props = defineProps<{
  isContractDirSelected: boolean
  deliveryCount: number
  contractCount: number
  showDirTreeInCheck: boolean
  activeSubDirLabel: string
  selectedDir: string
  filteredCount: number
  rawZipContainers: AuditSnapshotFileRef[]
  downloadingId: string
  keyword: string
  verifyFilter: FileVerifyKey
  verifyFilterCountMap: Record<FileVerifyKey, number>
  hasActiveCheckFilters: boolean
  allDirectoryNodes: DirectoryNode[]
  unlinkedPackageFindings: LinkedFinding[]
  pageRows: PackageFileItem[]
  page: number
  size: number
  total: number
  selectedFileUid: string
  hasDetailOpen: boolean
  duplicateFilenameCountMap: Map<string, number>
}>()

const emit = defineEmits<{
  'switch-partition': [partition: 'delivery' | 'contract']
  'toggle-dir-tree': []
  'clear-subdir': []
  'download-snapshot': [fileId: string, name: string]
  'update:keyword': [value: string]
  'update:verifyFilter': [value: FileVerifyKey]
  'reset-filters': []
  'select-directory': [dirKey: string]
  'open-results': [verdictKey: string]
  'select-file': [uid: string]
  'open-file-finding': [uid: string, findingIndex: number, expandText?: boolean]
  'open-overview': []
  'update:page': [value: number]
  'update:size': [value: number]
}>()

const fileScrollRef = ref<HTMLElement | null>(null)

function shouldShowDisambigDir(file: PackageFileItem): boolean {
  if (props.keyword.trim().length > 0) return true
  const k = file.name.trim().toLowerCase()
  return (props.duplicateFilenameCountMap.get(k) ?? 0) > 1
}

function scrollToTop(): void {
  if (fileScrollRef.value) fileScrollRef.value.scrollTop = 0
}

defineExpose({ scrollToTop })
</script>

<template>
  <section
    class="files"
    :class="{ 'is-detail-open': hasDetailOpen }"
    aria-labelledby="files-title"
  >
    <div class="panel-head dir-check-head">
      <div class="dir-check-head-left">
        <div class="partition-switch" role="group" aria-label="切换验收材料与合同依据">
          <button
            type="button"
            class="partition-btn"
            data-partition="delivery"
            :class="{ active: !isContractDirSelected }"
            :aria-pressed="!isContractDirSelected"
            @click="emit('switch-partition', 'delivery')"
          >
            <span>验收材料</span>
            <b class="tabular-nums">{{ deliveryCount }}</b>
          </button>
          <button
            type="button"
            class="partition-btn"
            data-partition="contract"
            :class="{ active: isContractDirSelected }"
            :aria-pressed="isContractDirSelected"
            @click="emit('switch-partition', 'contract')"
          >
            <span>合同依据</span>
            <b class="tabular-nums">{{ contractCount }}</b>
          </button>
        </div>

        <button
          type="button"
          class="dir-tree-toggle-btn"
          data-toggle-dir-tree
          :class="{ active: showDirTreeInCheck }"
          :aria-expanded="showDirTreeInCheck"
          @click="emit('toggle-dir-tree')"
        >
          <el-icon>
            <FolderOpened v-if="showDirTreeInCheck" />
            <Folder v-else />
          </el-icon>
          <span>{{ showDirTreeInCheck ? '收起目录树' : '目录树' }}</span>
        </button>

        <span v-if="activeSubDirLabel" class="active-subdir-pill" :title="selectedDir">
          <span class="subdir-text">子目录：{{ activeSubDirLabel }}</span>
          <button
            type="button"
            class="subdir-clear-btn"
            aria-label="返回根目录全部文件"
            @click="emit('clear-subdir')"
          >
            ×
          </button>
        </span>

        <span id="files-title" class="dir-count-caption tabular-nums">
          显示 {{ filteredCount }} 份
        </span>

        <template v-if="!isContractDirSelected && rawZipContainers.length">
          <button
            v-for="zc in rawZipContainers"
            :key="snapshotFileId(zc) || snapshotName(zc)"
            type="button"
            class="report-link-btn inline-zip-dl-btn"
            :title="`下载原始压缩包（不计入验收件）：${snapshotName(zc)}`"
            :disabled="!snapshotFileId(zc) || downloadingId === snapshotFileId(zc)"
            @click="emit('download-snapshot', snapshotFileId(zc), snapshotName(zc))"
          >
            <el-icon><Download /></el-icon>
            <span>原始包</span>
          </button>
        </template>
      </div>

      <div class="dir-check-tools">
        <label class="search">
          <el-icon class="search-icon"><Search /></el-icon>
          <input
            :value="keyword"
            type="search"
            :placeholder="
              isContractDirSelected
                ? '搜索合同名、路径或引用条款'
                : '搜索文件名、目录、问题、定位或摘句'
            "
            :aria-label="
              isContractDirSelected
                ? '搜索合同名、路径或引用条款'
                : '搜索文件名、目录、问题、定位或摘句'
            "
            @input="emit('update:keyword', ($event.target as HTMLInputElement).value)"
          />
        </label>

        <select
          v-if="!isContractDirSelected"
          :value="verifyFilter"
          class="verify-select"
          aria-label="按核验情况筛选"
          @change="emit('update:verifyFilter', ($event.target as HTMLSelectElement).value as FileVerifyKey)"
        >
          <option v-for="opt in VERIFY_FILTER_OPTIONS" :key="opt.key" :value="opt.key">
            {{ opt.label }} ({{ verifyFilterCountMap[opt.key] }})
          </option>
        </select>

        <button
          v-if="hasActiveCheckFilters"
          type="button"
          class="report-link-btn reset-dir-filter-btn"
          @click="emit('reset-filters')"
        >
          重置
        </button>

        <label class="mobile-folder">
          目录
          <select
            :value="selectedDir"
            aria-label="选择材料目录"
            @change="emit('select-directory', ($event.target as HTMLSelectElement).value)"
          >
            <option v-for="node in allDirectoryNodes" :key="node.key" :value="node.key">
              {{
                node.kind === 'overview'
                  ? '本次审核（总览）'
                  : node.depth === 1
                    ? node.label
                    : node.key.replace(/\//g, ' / ')
              }}
            </option>
          </select>
        </label>
      </div>
    </div>

    <div
      v-if="!isContractDirSelected && unlinkedPackageFindings.length"
      class="pkg-unlinked-strip"
      role="status"
    >
      <span class="pkg-unlinked-lead">
        <el-icon><WarningFilled /></el-icon>
        <span>整批未定位到单文件（{{ unlinkedPackageFindings.length }} 项）：</span>
      </span>
      <div class="pkg-unlinked-items">
        <button
          v-for="pf in unlinkedPackageFindings.slice(0, 3)"
          :key="pf.uid"
          type="button"
          class="pkg-unlinked-chip"
          :title="pf.reason || pf.title || pf.code"
          @click="emit('open-results', '__issues__')"
        >
          <span class="pill" :class="verdictPill(pf.verdict).cls">
            <span>{{ verdictPill(pf.verdict).label }}</span>
          </span>
          <span>{{ displayRuleTitle(pf.title, pf.code) }}</span>
        </button>
        <button
          type="button"
          class="report-link-btn"
          @click="emit('open-results', '__issues__')"
        >
          逐点核验明细 ›
        </button>
      </div>
    </div>

    <div ref="fileScrollRef" class="file-scroll" tabindex="0" role="region" aria-label="材料文件核查清单">
      <table v-if="filteredCount > 0" class="compact-dir-table">
        <thead>
          <tr v-if="isContractDirSelected">
            <th scope="col" class="col-file-identity">合同文件</th>
            <th scope="col" class="col-file-findings">引用条款与定位</th>
            <th scope="col" class="col-file-status">读取状态</th>
          </tr>
          <tr v-else>
            <th scope="col" class="col-file-identity">文件</th>
            <th scope="col" class="col-file-findings">审核事项</th>
            <th scope="col" class="col-file-status">文件状态</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="file in pageRows"
            :key="file.uid"
            :data-row-uid="file.uid"
            :data-disposition="file.dispositionKey || 'contract'"
            :class="{ selected: selectedFileUid === file.uid }"
            @click="emit('select-file', file.uid)"
          >
            <th scope="row" class="col-file-identity">
              <button
                type="button"
                class="file-button"
                :data-file-uid="file.uid"
                :aria-pressed="selectedFileUid === file.uid"
                @click.stop="emit('select-file', file.uid)"
              >
                <span aria-hidden="true" class="file-icon" :class="`ext-${file.extKey}`">
                  {{ file.extLabel }}
                </span>
                <span class="file-copy">
                  <strong class="file-name-full" :title="file.name">{{ file.name }}</strong>
                  <span
                    v-if="shouldShowDisambigDir(file)"
                    class="folder-disambig-tag"
                    :title="file.subPathDisplay"
                  >
                    <el-icon><Folder /></el-icon>
                    <span>{{ file.shortDisambigDir }}</span>
                  </span>
                </span>
              </button>
            </th>

            <template v-if="file.bucket === 'contract'">
              <td class="col-file-findings">
                <div
                  v-if="
                    file.resolvedReadability.state === 'unreadable' ||
                    file.readabilityKey === 'failed'
                  "
                  class="row-nonissue-state is-unread"
                >
                  <span class="pill review">
                    <el-icon class="pill-icon"><WarningFilled /></el-icon>
                    <span>依据受限</span>
                  </span>
                  <span class="row-state-desc">
                    {{
                      file.resolvedReadability.explicitReason ||
                      file.resolvedReadability.reason ||
                      '未取得可读正文，点开查看详情或下载原件'
                    }}
                  </span>
                </div>
                <div v-else-if="file.basisCitations.length" class="row-finding-inline-bar">
                  <div
                    v-for="bc in file.basisCitations.slice(0, MAX_INLINE_ACTIONABLE_FINDINGS)"
                    :key="bc.uid"
                    class="row-basis-entry"
                  >
                    <span class="row-entry-head">
                      <span class="pill is-basis-pill">
                        <span>条款对照</span>
                      </span>
                      <span
                        class="row-finding-summary"
                        :title="displayRuleTitle(bc.pointTitle, bc.pointCode)"
                      >
                        <strong class="row-finding-title" data-row-locator>{{
                          displayRuleTitle(bc.pointTitle, bc.pointCode)
                        }}</strong>
                      </span>
                      <span
                        v-if="bc.citation.locator_label"
                        class="row-locator-pill mono-text tabular-nums"
                        :title="bc.citation.locator_label"
                      >
                        {{ bc.citation.locator_label }}
                      </span>
                    </span>
                  </div>
                  <span
                    v-if="file.basisCitations.length > 1"
                    class="row-more-hint muted tabular-nums"
                  >
                    另 {{ file.basisCitations.length - 1 }} 处 ›
                  </span>
                </div>
                <span v-else class="row-quiet-note">
                  合同正文已解析 · 本轮核验未引用具体段落
                </span>
              </td>

              <td class="col-file-status">
                <div class="status-cell-stack">
                  <span class="pill is-basis-pill">
                    <el-icon class="pill-icon"><Document /></el-icon>
                    <span>合同依据</span>
                  </span>
                  <small class="tabular-nums" :class="contractReadBadgeMeta(file).cls">
                    {{ contractReadBadgeMeta(file).label }}
                    <template v-if="file.shortVolumeText">
                      · {{ file.shortVolumeText }}
                    </template>
                  </small>
                </div>
              </td>
            </template>

            <template v-else>
              <td class="col-file-findings">
                <div v-if="file.actionableFindings.length" class="row-finding-inline-bar">
                  <button
                    v-for="sf in file.actionableFindings.slice(0, MAX_INLINE_ACTIONABLE_FINDINGS)"
                    :key="sf.uid"
                    type="button"
                    class="row-finding-entry"
                    :class="{ 'has-clause': Boolean(sf.reason || sf.suggestion) }"
                    data-row-finding
                    :data-finding-idx="sf.indexInFile"
                    @click.stop="emit('open-file-finding', file.uid, sf.indexInFile, Boolean(sf.reasonNeedsExpand || sf.suggestionNeedsExpand))"
                  >
                    <span class="row-entry-head">
                      <span
                        v-if="sf.fileCheck"
                        class="pill"
                        :class="verdictPill(sf.fileCheck.verdict).cls"
                        data-row-file-check
                        :data-file-check-status="sf.fileCheck.verdict"
                      >
                        本文件{{ verdictPill(sf.fileCheck.verdict).label }}
                      </span>
                      <span class="pill" :class="sf.hasFileScope ? 'neutral' : verdictPill(sf.verdict).cls">
                        <el-icon class="pill-icon">
                          <component :is="verdictPill(sf.verdict).icon" />
                        </el-icon>
                        <span>{{ sf.hasFileScope ? '全批' : '' }}{{ verdictPill(sf.verdict).label }}</span>
                      </span>

                      <span class="row-finding-locator" :title="displayRuleTitle(sf.title, sf.code)" data-row-locator>
                        {{ displayRuleTitle(sf.title, sf.code) }}
                      </span>

                      <span v-if="sf.reasonNeedsExpand || sf.suggestionNeedsExpand" class="row-detail-link">展开详情</span>
                      <i class="chevron row-entry-chevron" aria-hidden="true" />
                    </span>

                    <span
                      v-if="sf.fileCheck?.reason || sf.reason"
                      class="row-finding-reason"
                      :class="{ 'is-over-limit': sf.reasonNeedsExpand }"
                      data-finding-reason
                    >{{ sf.fileCheck?.reason || sf.reason }}</span>

                    <span v-if="sf.suggestion" class="row-finding-suggestion">
                      <em class="row-inline-tag">{{ sf.hasFileScope ? '全批建议' : '改法' }}</em>
                      <span
                        class="row-finding-suggestion-text"
                        :class="{ 'is-over-limit': sf.suggestionNeedsExpand }"
                        data-finding-suggestion
                      >{{ sf.suggestion }}</span>
                    </span>
                  </button>

                  <button
                    v-if="file.actionableFindings.length > 1"
                    type="button"
                    class="row-more-findings tabular-nums"
                    data-more-findings
                    @click.stop="emit('open-file-finding', file.uid, 1)"
                  >
                    另 {{ file.actionableFindings.length - 1 }} 项 ›
                  </button>

                  <span
                    v-if="
                      file.readabilityKey === 'failed' ||
                      file.resolvedReadability.state === 'unreadable' ||
                      file.resolvedReadability.state === 'partial'
                    "
                    class="row-read-warn-inline"
                    :title="file.resolvedReadability.statusLabel"
                  >
                    <el-icon><WarningFilled /></el-icon>
                    <span>{{ file.resolvedReadability.statusLabel }}</span>
                  </span>
                </div>

                <div
                  v-else-if="file.dispositionKey === 'unread_failed'"
                  class="row-nonissue-state is-unread"
                >
                  <span class="pill fail">
                    <el-icon class="pill-icon"><CircleCloseFilled /></el-icon>
                    <span>{{ file.resolvedReadability.showZeroChars ? '0 字未识读' : '读取失败' }}</span>
                  </span>
                  <span class="row-state-desc">
                    {{
                      file.resolvedReadability.explicitReason ||
                      file.resolvedReadability.reason ||
                      '未能提取可读正文，请点开查看或下载原件核查'
                    }}
                  </span>
                </div>

                <div
                  v-else-if="file.dispositionKey === 'manual_review'"
                  class="row-nonissue-state is-partial"
                >
                  <span class="pill review">
                    <el-icon class="pill-icon"><WarningFilled /></el-icon>
                    <span>{{ file.resolvedReadability.statusLabel }}</span>
                  </span>
                  <span class="row-state-desc">
                    {{ file.warnings[0] || '存在未识读扫描页，建议抽查原件确认' }}
                  </span>
                </div>

                <button
                  v-else-if="file.dispositionKey === 'pass_only' && file.passFindings.length"
                  type="button"
                  class="row-pass-summary"
                  data-row-finding
                  :data-finding-idx="file.passFindings[0]!.indexInFile"
                  @click.stop="emit('open-file-finding', file.uid, file.passFindings[0]!.indexInFile, Boolean(file.passFindings[0]!.reasonNeedsExpand))"
                >
                  <span
                    v-if="file.passFindings[0]!.fileCheck"
                    class="pill"
                    :class="verdictPill(file.passFindings[0]!.fileCheck!.verdict).cls"
                    data-row-file-check
                    :data-file-check-status="file.passFindings[0]!.fileCheck!.verdict"
                  >
                    本文件{{ verdictPill(file.passFindings[0]!.fileCheck!.verdict).label }}
                  </span>
                  <span v-else-if="file.passFindings[0]!.hasFileScope" class="pill neutral" data-row-batch-only>仅全批结论</span>
                  <span v-else class="pill pass">
                    <el-icon class="pill-icon"><CircleCheckFilled /></el-icon>
                    <span>{{ verdictPill('pass').label }}</span>
                  </span>
                  <span
                    class="row-pass-title"
                    data-row-locator
                    :title="displayRuleTitle(file.passFindings[0]!.title, file.passFindings[0]!.code)"
                  >{{ displayRuleTitle(file.passFindings[0]!.title, file.passFindings[0]!.code) }}</span>
                  <span
                    v-if="file.passFindings[0]!.fileCheck?.reason || file.passFindings[0]!.reason"
                    class="row-pass-reason"
                    :class="{ 'is-over-limit': file.passFindings[0]!.reasonNeedsExpand }"
                    data-finding-reason
                  >{{ file.passFindings[0]!.fileCheck?.reason || file.passFindings[0]!.reason }}</span>
                  <span v-if="file.passFindings[0]!.reasonNeedsExpand" class="row-detail-link">展开详情</span>
                  <span v-if="file.passFindings.length > 1" class="muted tabular-nums row-pass-more">
                    另 {{ file.passFindings.length - 1 }} 项 ›
                  </span>
                </button>

                <span v-else-if="file.dispositionKey === 'raw_only'" class="row-quiet-note">
                  仅原件留档，未提取正文参与自动核验
                </span>

                <span v-else class="row-quiet-note">
                  {{
                    file.notApplicableCount > 0
                      ? `正文已解析 · 仅关联 ${file.notApplicableCount} 项不适用审核点`
                      : '正文已解析 · 本轮未引用'
                  }}
                </span>
              </td>

              <td class="col-file-status">
                <div class="status-cell-stack">
                  <span v-if="file.dispositionBadge" class="disp-badge" :class="file.dispositionBadge.cls">
                    <el-icon class="inline-state-icon">
                      <component :is="file.dispositionBadge.icon" />
                    </el-icon>
                    <span>{{ file.dispositionBadge.label }}</span>
                  </span>
                  <small class="tabular-nums muted">{{ file.shortVolumeText }}</small>
                </div>
              </td>
            </template>
          </tr>
        </tbody>
      </table>

      <div v-else class="empty-files">
        <p>{{ isContractDirSelected ? '当前批次无合同依据文件' : '没有匹配的验收材料' }}</p>
        <button
          v-if="!isContractDirSelected"
          type="button"
          class="report-link-btn"
          @click="emit('reset-filters')"
        >
          查看全部验收材料
        </button>
        <button v-else type="button" class="report-link-btn" @click="emit('open-overview')">
          返回本次审核总览
        </button>
      </div>
    </div>
    <ListPagination
      :page="page"
      :size="size"
      :total="total"
      @update:page="emit('update:page', $event)"
      @update:size="emit('update:size', $event)"
    />
  </section>
</template>

<style scoped>
.panel-head {
  flex: none;
  border-bottom: 1px solid var(--c-line, #dce2e7);
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.dir-check-head {
  height: auto;
  min-height: 44px;
  padding: 6px 14px;
  gap: 8px;
  flex-wrap: wrap;
}
.dir-check-head-left {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  min-width: 0;
}
.partition-switch {
  display: inline-flex;
  align-items: center;
  padding: 2px;
  border: 1px solid var(--c-line, #dce2e7);
  border-radius: 4px;
  background: #f4f7f9;
}
.partition-btn {
  appearance: none;
  border: 1px solid transparent;
  background: transparent;
  border-radius: 3px;
  padding: 4px 10px;
  font: inherit;
  font-size: 12.5px;
  color: var(--c-muted, #586878);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  white-space: nowrap;
  -webkit-tap-highlight-color: transparent;
}
.partition-btn:focus:not(:focus-visible),
.dir-tree-toggle-btn:focus:not(:focus-visible),
.file-button:focus:not(:focus-visible),
.row-finding-entry:focus:not(:focus-visible),
.row-pass-summary:focus:not(:focus-visible) {
  outline: none;
}
.partition-btn:hover:not(.active) {
  color: var(--c-ink, #233245);
}
.partition-btn.active {
  background: #ffffff;
  border-color: #cbd5df;
  color: var(--c-blue, var(--brand-primary, #284b9a));
  font-weight: 620;
}
.partition-btn b {
  font-weight: 650;
  font-size: 11.5px;
}
.dir-tree-toggle-btn {
  appearance: none;
  height: 30px;
  padding: 0 10px;
  border: 1px solid var(--c-line, #dce2e7);
  border-radius: 4px;
  background: #ffffff;
  font: inherit;
  font-size: 12px;
  color: var(--c-ink, #233245);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  white-space: nowrap;
  -webkit-tap-highlight-color: transparent;
}
.dir-tree-toggle-btn:hover {
  border-color: var(--c-blue, var(--brand-primary, #284b9a));
  color: var(--c-blue, var(--brand-primary, #284b9a));
  background: #f6f9fd;
}
.dir-tree-toggle-btn.active {
  border-color: var(--brand-primary-border, #bac8e8);
  background: var(--brand-primary-soft, #ebf0fa);
  color: var(--c-blue, var(--brand-primary, #284b9a));
  font-weight: 600;
}
.active-subdir-pill {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: 260px;
  padding: 2px 8px;
  border-radius: 4px;
  border: 1px solid var(--brand-primary-border, #bac8e8);
  background: var(--brand-primary-soft, #ebf0fa);
  color: var(--c-blue, var(--brand-primary, #284b9a));
  font-size: 12px;
}
.subdir-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.subdir-clear-btn {
  appearance: none;
  border: 0;
  background: none;
  padding: 0 2px;
  font: inherit;
  font-size: 14px;
  line-height: 1;
  color: var(--c-blue, var(--brand-primary, #284b9a));
  cursor: pointer;
}
.dir-count-caption {
  font-size: 12px;
  color: var(--c-muted, #586878);
  white-space: nowrap;
}
.inline-zip-dl-btn {
  font-size: 11.5px;
  margin-left: 2px;
}
.dir-check-tools {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1 1 360px;
  justify-content: flex-end;
  min-width: 0;
}
.verify-select,
.search,
.mobile-folder select {
  height: 32px;
  border: 1px solid #cdd6df;
  background: #ffffff;
  border-radius: 4px;
  font: inherit;
  color: inherit;
}
.verify-select,
.mobile-folder select {
  padding: 0 8px;
  font-size: 12px;
  cursor: pointer;
  flex: none;
}
.search {
  min-width: 170px;
  max-width: 300px;
  flex: 1 1 200px;
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 0 9px;
}
.search:focus-within {
  border-color: var(--c-blue, var(--brand-primary, #284b9a));
}
.search-icon {
  color: #788898;
  font-size: 13px;
  flex: none;
}
.search input {
  width: 100%;
  padding: 0;
  border: 0;
  background: transparent;
  outline: 0;
  font: inherit;
  font-size: 12px;
  color: inherit;
}
.reset-dir-filter-btn {
  padding: 0 4px;
}
.mobile-folder {
  display: none;
}
.pkg-unlinked-strip {
  padding: 7px 16px;
  border-bottom: 1px solid #ebd9b8;
  background: #fdf9f1;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 12px;
  flex: none;
}
.pkg-unlinked-lead {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-weight: 600;
  color: #8a4b0e;
}
.pkg-unlinked-items {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.pkg-unlinked-chip {
  appearance: none;
  border: 1px solid #e5cfa4;
  background: #ffffff;
  border-radius: 4px;
  padding: 2px 7px;
  font: inherit;
  font-size: 12px;
  color: var(--c-ink, #233245);
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.pkg-unlinked-chip:hover {
  border-color: var(--c-blue, var(--brand-primary, #284b9a));
  color: var(--c-blue, var(--brand-primary, #284b9a));
}
.file-scroll {
  min-height: 0;
  overflow: auto;
  flex: 1;
  scrollbar-gutter: stable;
  scrollbar-width: thin;
}
.compact-dir-table {
  table-layout: fixed;
  border-collapse: separate;
  border-spacing: 0;
  width: 100%;
  min-width: 560px;
  font-size: 12.5px;
}
.compact-dir-table thead th {
  position: sticky;
  top: 0;
  z-index: 2;
  background: #f5f7f9;
  border-bottom: 1px solid var(--c-line, #dce2e7);
  font-weight: 600;
  font-size: 12px;
  color: var(--c-muted, #586878);
  height: 31px;
  text-align: left;
  padding: 0 10px;
  white-space: nowrap;
}
.compact-dir-table th.col-file-identity,
.compact-dir-table td.col-file-identity {
  width: 28%;
  min-width: 200px;
  padding-left: 14px;
  padding-right: 10px;
  vertical-align: middle;
}
.compact-dir-table th.col-file-findings,
.compact-dir-table td.col-file-findings {
  width: 58%;
  min-width: 300px;
  padding: 5px 10px;
  white-space: normal;
  vertical-align: middle;
}
.compact-dir-table th.col-file-status,
.compact-dir-table td.col-file-status {
  width: 14%;
  min-width: 132px;
  padding: 5px 14px 5px 8px;
  white-space: nowrap;
  vertical-align: middle;
}
.files.is-detail-open .compact-dir-table {
  min-width: 0;
}
.files.is-detail-open .compact-dir-table .col-file-identity {
  width: 34%;
  min-width: 0;
}
.files.is-detail-open .compact-dir-table .col-file-findings {
  width: 66%;
  min-width: 0;
}
.files.is-detail-open .compact-dir-table .col-file-status {
  display: none;
}
.compact-dir-table tbody th,
.compact-dir-table tbody td {
  border-bottom: 1px solid var(--c-soft, #edf1f4);
  text-align: left;
}
.compact-dir-table tbody tr {
  cursor: pointer;
}
.compact-dir-table tbody tr:hover {
  background: #f6f9fc;
}
.compact-dir-table tbody tr.selected {
  background: var(--c-selected, #edf5fc);
}
.compact-dir-table tr.selected th:first-child {
  box-shadow: inset 3px 0 #2474b7;
}
.file-button {
  appearance: none;
  border: 0;
  background: none;
  font: inherit;
  color: inherit;
  display: flex;
  align-items: flex-start;
  gap: 8px;
  text-align: left;
  padding: 5px 0;
  width: 100%;
  min-height: 34px;
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
}
.file-copy {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  flex: 1;
}
.file-name-full {
  font-size: 12.5px;
  font-weight: 560;
  line-height: 1.36;
  color: var(--c-ink, #233245);
  white-space: normal;
  overflow-wrap: anywhere;
  word-break: break-word;
}
.selected .file-name-full {
  color: #0f568e;
  font-weight: 650;
}
.folder-disambig-tag {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  width: fit-content;
  max-width: 100%;
  padding: 0 5px;
  border-radius: 3px;
  border: 1px solid var(--c-line, #dce2e7);
  background: #f4f7f9;
  color: var(--c-muted, #586878);
  font-size: 11px;
  line-height: 1.35;
}
.folder-disambig-tag span {
  overflow-wrap: anywhere;
  word-break: break-word;
}
.row-finding-inline-bar {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  min-width: 0;
  width: 100%;
}
.row-finding-entry,
.row-basis-entry {
  appearance: none;
  flex: 1 1 auto;
  width: auto;
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: 3px;
  padding: 4px 8px;
  min-height: 26px;
  border: 1px solid #e3e9ef;
  border-radius: 4px;
  background: #f9fbfd;
  font: inherit;
  text-align: left;
  line-height: 1.34;
  overflow: hidden;
}
.row-finding-entry {
  cursor: pointer;
  -webkit-tap-highlight-color: transparent;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}
.row-finding-entry:hover {
  border-color: #a9c4de;
  background: #eef5fc;
}
.row-entry-head {
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  min-width: 0;
  width: 100%;
}
.row-entry-head .pill {
  flex: none;
}
.row-finding-summary {
  display: inline-flex;
  align-items: baseline;
  flex: 1 1 auto;
  min-width: 80px;
  overflow: hidden;
  white-space: nowrap;
}
.row-finding-title {
  font-size: 12px;
  font-weight: 590;
  color: var(--c-ink, #233245);
  flex: 0 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.row-detail-link {
  color: var(--c-blue, var(--brand-primary, #284b9a));
  white-space: nowrap;
}
.row-pass-reason.is-over-limit,
.row-finding-reason.is-over-limit,
.row-finding-suggestion-text.is-over-limit {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
.row-finding-locator {
  flex: 1 1 auto;
  min-width: 0;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--c-muted, #586878);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.row-finding-reason {
  display: block;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
  font-size: 12.5px;
  font-weight: 500;
  line-height: 1.45;
  color: var(--c-ink, #233245);
  min-width: 0;
  max-width: 100%;
}
.row-finding-suggestion {
  display: flex;
  align-items: baseline;
  gap: 5px;
  min-width: 0;
  max-width: 100%;
  font-size: 12px;
  line-height: 1.4;
  color: #2f5b49;
}
.row-inline-tag {
  font-style: normal;
  font-size: 10.5px;
  font-weight: 600;
  padding: 0 4px;
  border-radius: 3px;
  background: #eaf4ef;
  border: 1px solid #c6e0d2;
  color: #21573b;
  flex: none;
}
.row-finding-suggestion-text {
  display: block;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
  min-width: 0;
  flex: 1 1 auto;
}
.row-locator-pill {
  display: inline-flex;
  align-items: center;
  flex: none;
  max-width: 168px;
  padding: 0 5px;
  border-radius: 3px;
  font-size: 11px;
  line-height: 17px;
  color: #304457;
  background: #ffffff;
  border: 1px solid #ced8e2;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.chevron {
  border: solid #84929e;
  border-width: 0 1.4px 1.4px 0;
  display: inline-block;
  width: 6px;
  height: 6px;
  transform: rotate(-45deg);
  margin-left: auto;
  margin-right: 1px;
  flex: none;
}
.row-more-findings {
  appearance: none;
  flex: none;
  margin-top: 2px;
  border: 1px solid #d2dfec;
  background: #f3f8fc;
  border-radius: 3px;
  padding: 2px 7px;
  font: inherit;
  font-size: 11px;
  font-weight: 560;
  line-height: 18px;
  color: var(--c-blue, var(--brand-primary, #284b9a));
  cursor: pointer;
  white-space: nowrap;
  -webkit-tap-highlight-color: transparent;
}
.row-more-findings:hover {
  border-color: var(--c-blue, var(--brand-primary, #284b9a));
  background: #e7f1fb;
}
.row-more-hint {
  flex: none;
  font-size: 11px;
  white-space: nowrap;
}
.row-read-warn-inline {
  display: inline-flex;
  align-items: center;
  flex: none;
  gap: 3px;
  font-size: 11px;
  color: #8a4b0e;
  white-space: nowrap;
}
.row-nonissue-state {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 12px;
  line-height: 1.38;
}
.row-state-desc {
  color: var(--c-ink, #233245);
  overflow-wrap: anywhere;
}
.row-pass-summary {
  appearance: none;
  width: 100%;
  min-width: 0;
  border: 1px solid transparent;
  border-radius: 4px;
  background: transparent;
  padding: 2px 6px 2px 0;
  font: inherit;
  display: flex;
  align-items: center;
  flex-wrap: nowrap;
  gap: 6px;
  text-align: left;
  cursor: pointer;
  overflow: hidden;
  -webkit-tap-highlight-color: transparent;
}
.row-pass-summary:hover {
  background: #f1f6f3;
  border-color: #cde3d6;
  padding-left: 6px;
}
.row-pass-summary .pill {
  flex: none;
}
.row-pass-title {
  font-size: 11.5px;
  color: var(--c-muted, #586878);
  font-weight: 500;
  flex: 0 1 auto;
  min-width: 0;
  max-width: 45%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.row-pass-reason {
  font-size: 12px;
  color: #395548;
  flex: 1 1 auto;
  min-width: 0;
  display: block;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  word-break: break-word;
}
.row-pass-more {
  flex: none;
  font-size: 11px;
  margin-left: auto;
}
.row-quiet-note {
  font-size: 12px;
  color: var(--c-muted, #586878);
}
.status-cell-stack {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
}
.status-cell-stack small {
  font-size: 11px;
}
.inline-state-icon {
  font-size: 12px;
  flex: none;
}
.read-ok {
  color: #3d6856;
}
.read-partial {
  color: #88611d;
}
.read-failed {
  color: #a44828;
}
.read-raw {
  color: #586878;
}
.empty-files {
  text-align: center;
  padding: 40px 12px;
  color: var(--c-muted, #586878);
}
.empty-files p {
  margin: 0;
}
.empty-files button {
  margin-top: 9px;
}
@media (min-width: 801px) and (max-width: 1180px) {
  .file-button {
    gap: 7px;
  }
  .compact-dir-table th.col-file-identity,
  .compact-dir-table td.col-file-identity {
    padding-left: 12px;
  }
  .dir-check-head {
    padding: 8px 12px;
  }
}
@media (max-width: 800px) {
  .mobile-folder {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    color: var(--c-muted, #586878);
  }
  .mobile-folder select {
    max-width: 150px;
    height: 28px;
  }
  .dir-tree-toggle-btn {
    display: none;
  }
  .dir-check-tools {
    width: 100%;
    flex-wrap: wrap;
    justify-content: flex-start;
  }
  .compact-dir-table {
    min-width: 480px;
  }
  .compact-dir-table th.col-file-identity,
  .compact-dir-table td.col-file-identity {
    padding-left: 10px;
  }
  .file-button {
    gap: 6px;
  }
  .file-name-full {
    font-size: 12px;
  }
  .file-button .file-icon {
    width: 20px;
    height: 25px;
  }
  .row-finding-inline-bar,
  .row-finding-entry,
  .row-basis-entry,
  .row-pass-summary {
    flex-wrap: wrap;
  }
}
@media (forced-colors: active) {
  .file-scroll tbody tr.selected {
    forced-color-adjust: none;
    border: 1px solid ButtonText;
  }
}
</style>
