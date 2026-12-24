<template>
  <div class="page-container materials-page">
    <header class="page-header materials-header">
      <div class="page-header-left">
        <h1>资料库</h1>
      </div>
      <div class="page-header-actions">
        <el-button :icon="Refresh" :loading="folderLoading || loading" @click="refreshAll">刷新</el-button>
        <el-button :icon="RefreshRight" data-header-reaudit-btn @click="launchContextReaudit">
          新版材料复核
        </el-button>
        <el-button :icon="Promotion" data-header-launch-audit-btn @click="launchContextAudit">
          发起审核
        </el-button>
        <el-button type="primary" :icon="Upload" @click="openUpload">上传资料 / ZIP</el-button>
      </div>
    </header>

    <div class="materials-layout">
      <MaterialFolderSidebar
        :folders="folders"
        :loading="folderLoading"
        :ready="folderTreeReady"
        :selected-folder-id="selectedFolderId"
        :is-compact-viewport="isCompactViewport"
        :account-epoch="accountEpochRef"
        @select="onFolderSelect"
        @created="onFolderCreated"
        @updated="onFolderUpdated"
        @deleted="onFolderDeleted"
      />

      <!-- Main material list -->
      <section class="surface-card materials-main">
        <div class="filter-section" role="search" aria-label="资料筛选条件">
          <div class="filter-bar materials-filters-primary">
            <el-input
              v-model="query.q"
              class="filter-control is-keyword"
              data-filter-keyword
              aria-label="搜索文件名、正文或路径"
              placeholder="文件名 / 正文 / 路径"
              clearable
              :prefix-icon="Search"
              @input="scheduleFilterDebounce"
              @keyup.enter="search"
              @clear="search"
            />
            <el-select
              v-model="query.purpose"
              class="filter-control is-purpose"
              data-filter-purpose
              placeholder="全部用途"
              clearable
              filterable
              allow-create
              default-first-option
              @change="search"
            >
              <el-option
                v-for="opt in MATERIAL_PURPOSE_OPTIONS"
                :key="opt.value"
                :label="opt.label"
                :value="opt.value"
              />
            </el-select>
            <el-select
              v-model="query.parse_status"
              class="filter-control is-status"
              data-filter-parse-status
              placeholder="解析状态"
              clearable
              @change="search"
            >
              <el-option
                v-for="s in PARSE_STATUS_VALUES"
                :key="s"
                :label="PARSE_STATUS_META[s]?.label ?? s"
                :value="s"
              />
            </el-select>
            <el-select
              v-model="query.readability"
              class="filter-control is-readability"
              data-filter-readability
              placeholder="正文可读性"
              clearable
              @change="search"
            >
              <el-option
                v-for="opt in READABILITY_FILTER_OPTIONS"
                :key="opt.value"
                :label="opt.label"
                :value="opt.value"
              />
            </el-select>

            <div class="filter-actions">
              <el-button
                :icon="Filter"
                data-filter-more-toggle
                :type="showMoreFilters || activeSecondaryFilterCount > 0 ? 'primary' : 'default'"
                :plain="showMoreFilters || activeSecondaryFilterCount > 0"
                :aria-expanded="showMoreFilters"
                @click="showMoreFilters = !showMoreFilters"
              >
                <span>更多筛选</span>
                <span v-if="activeSecondaryFilterCount > 0" class="mono-text tabular-nums ml-4">
                  ({{ activeSecondaryFilterCount }})
                </span>
              </el-button>
              <el-button type="primary" class="query-button" data-filter-search-btn @click="search">查询</el-button>
              <el-button text data-filter-reset-btn @click="resetFilters">重置</el-button>
            </div>
          </div>

          <div v-show="showMoreFilters" class="materials-filters-secondary">
            <el-select
              v-model="query.tag_id"
              class="filter-control is-tag"
              data-filter-tag
              placeholder="全部标签"
              clearable
              filterable
              @change="search"
            >
              <el-option v-for="t in tags" :key="t.id" :label="t.name" :value="t.id" />
            </el-select>
            <el-input
              v-model="query.archive_name"
              class="filter-control is-archive"
              data-filter-archive
              placeholder="来源 ZIP 名称"
              clearable
              :prefix-icon="Box"
              @input="scheduleFilterDebounce"
              @keyup.enter="search"
              @clear="search"
            />
            <el-date-picker
              v-model="dateRange"
              class="filter-control is-daterange"
              type="datetimerange"
              range-separator="至"
              start-placeholder="上传起始"
              end-placeholder="上传截止"
              @change="search"
            />
          </div>
        </div>

        <!-- Scope summary & batch actions toolbar -->
        <div
          class="batch-bar"
          :class="{
            'is-selecting': selection.length > 0,
            'has-adopt-action': showBatchAdoptBtn && selection.length === 0,
          }"
          data-materials-toolbar
        >
          <div class="batch-telemetry" data-scope-summary>
            <span class="scope-folder-wrap">
              当前目录：<strong data-scope-folder>{{ selectedFolderPathLabel }}</strong>
            </span>
            <span class="dot-sep">·</span>
            <span class="scope-total-wrap" data-scope-total>
              共 <strong class="mono-text tabular-nums">{{ total }}</strong> 份<template v-if="pageCount > 1">（跨 <strong class="mono-text tabular-nums">{{ pageCount }}</strong> 页）</template>
            </span>

            <template v-if="activeFilterChips.length > 0">
              <span class="dot-sep">·</span>
              <span
                v-for="chip in activeFilterChips"
                :key="chip.key"
                class="swiss-chip is-brand active-filter-chip"
                data-active-filter-chip
                :data-filter-key="chip.key"
                :title="chip.label"
              >
                <span class="active-filter-chip-text">{{ chip.label }}</span>
                <button
                  type="button"
                  class="pill-clear-btn"
                  data-clear-filter-chip
                  :aria-label="`清除${chip.ariaName}筛选`"
                  @click="clearSingleFilter(chip.key)"
                >
                  ×
                </button>
              </span>
            </template>

            <template
              v-if="
                !query.readability &&
                (pageReadabilityAttention.unreadable > 0 || pageReadabilityAttention.partial > 0)
              "
            >
              <span class="dot-sep">·</span>
              <button
                v-if="pageReadabilityAttention.unreadable > 0"
                type="button"
                class="telemetry-quick-filter is-danger mono-text tabular-nums"
                @click="applyQuickReadability('unreadable')"
              >
                <el-icon><Warning /></el-icon>
                <span>未取得正文 {{ pageReadabilityAttention.unreadable }} 份</span>
              </button>
              <button
                v-if="pageReadabilityAttention.partial > 0"
                type="button"
                class="telemetry-quick-filter is-warning mono-text tabular-nums"
                @click="applyQuickReadability('partial')"
              >
                <el-icon><Warning /></el-icon>
                <span>部分未识读 {{ pageReadabilityAttention.partial }} 份</span>
              </button>
            </template>

            <template v-if="selection.length > 0">
              <span class="dot-sep">·</span>
              <span class="batch-selected-count" data-selected-count>
                已选 <strong class="mono-text tabular-nums">{{ selection.length }}</strong> 项
              </span>
              <el-button
                link
                size="small"
                type="primary"
                data-clear-selection-btn
                @click="clearSelection"
              >
                取消选择
              </el-button>
            </template>
          </div>

          <div class="toolbar-right-cluster">
            <div class="anomaly-sort-cluster">
              <span
                class="anomaly-count-pill mono-text tabular-nums"
                :class="{ 'has-anomaly': pageAnomalyCount > 0 }"
                data-page-anomaly-count
              >
                当前页异常 {{ pageAnomalyCount }}
              </span>
              <button
                type="button"
                class="anomaly-sort-switch"
                data-anomaly-sort-toggle
                :aria-pressed="anomalyFirstSort"
                :title="
                  anomalyFirstSort
                    ? '当前优先展示解析异常资料，点击切换为按原顺序'
                    : '当前按原顺序展示，点击切换为解析异常优先'
                "
                @click="anomalyFirstSort = !anomalyFirstSort"
              >
                <span class="sort-mode-opt" :class="{ 'is-on': anomalyFirstSort }">异常优先</span>
                <span class="sort-mode-sep" aria-hidden="true">/</span>
                <span class="sort-mode-opt" :class="{ 'is-on': !anomalyFirstSort }">按原顺序</span>
              </button>
            </div>

            <div v-if="showBatchAdoptBtn || selection.length > 0" class="batch-actions">
              <el-button
                v-if="showBatchAdoptBtn"
                size="small"
                type="primary"
                class="batch-adopt-btn"
                data-batch-adopt-btn
                :data-batch-adopt-mode="adoptPlan.mode"
                :data-batch-adopt-count="adoptPlan.count"
                :icon="MagicStick"
                :loading="batchAdopting"
                :disabled="isBatchAdoptDisabled"
                @click="submitBatchAdopt"
              >
                {{ adoptPlan.label }}
              </el-button>
              <template v-if="selection.length > 0">
                <el-button size="small" :icon="FolderOpened" @click="openBatch('move')">
                  批量移动文件夹
                </el-button>
                <el-button size="small" :icon="PriceTag" @click="openBatch('tag')">批量打标签</el-button>
                <el-button size="small" type="danger" plain :icon="Delete" @click="batchDelete">
                  批量删除
                </el-button>
                <el-button
                  size="small"
                  type="primary"
                  plain
                  :icon="RefreshRight"
                  data-batch-reaudit-btn
                  @click="launchContextReaudit"
                >
                  新版材料复核
                </el-button>
                <el-button
                  size="small"
                  type="primary"
                  :plain="showBatchAdoptBtn"
                  :icon="Promotion"
                  @click="launchAudit"
                >
                  用所选材料发起审核
                </el-button>
              </template>
            </div>
          </div>
        </div>

        <!-- Inline recoverable error banner for suggestion adoption -->
        <div
          v-if="lastFailedAdopt"
          class="adopt-error-banner"
          data-adopt-error-banner
          role="alert"
        >
          <div class="adopt-error-main">
            <el-icon class="adopt-error-icon"><Warning /></el-icon>
            <span class="adopt-error-text" data-adopt-error-text>
              {{ lastFailedAdopt.message }}
            </span>
          </div>
          <div class="adopt-error-actions">
            <el-button
              size="small"
              type="danger"
              plain
              data-retry-adopt
              :loading="batchAdopting || isRetryingSingleAdopt"
              :disabled="isRetryAdoptDisabled"
              @click="retryFailedAdopt"
            >
              重试采纳（{{ lastFailedAdopt.count }} 份）
            </el-button>
            <el-button
              size="small"
              data-refresh-after-adopt-error
              :loading="loading"
              :disabled="batchAdopting || isRetryingSingleAdopt"
              @click="refreshAfterAdoptError"
            >
              刷新列表
            </el-button>
            <button
              type="button"
              class="adopt-error-dismiss"
              data-dismiss-adopt-error
              aria-label="关闭采纳失败提示"
              @click="lastFailedAdopt = null"
            >
              关闭
            </button>
          </div>
        </div>

        <div class="table-shell" tabindex="0" role="region" aria-label="资料资产明细表">
          <el-table
            ref="tableRef"
            v-loading="loading"
            :data="displayRows"
            row-key="id"
            class="materials-table"
            @selection-change="onSelectionChange"
          >
            <el-table-column type="selection" width="36" reserve-selection />
            <el-table-column label="资料名称" min-width="206">
              <template #default="{ row }">
                <div class="name-cell">
                  <div class="name-row">
                    <span class="name-main" :title="row.notes ? `${row.name}（备注：${row.notes}）` : row.name">
                      {{ row.name }}
                    </span>
                    <el-tooltip
                      v-if="priorRevisionsNewestFirst(row).length > 0"
                      :content="`含 ${priorRevisionsNewestFirst(row).length} 个历史修订，点击查看 SHA-256 修订历史`"
                      placement="top"
                    >
                      <button
                        type="button"
                        class="revision-link mono-text tabular-nums"
                        @click.stop="openRevisions(row)"
                      >
                        <el-icon><Clock /></el-icon>
                        <span>v{{ revisionVersionNumber(row) }}</span>
                      </button>
                    </el-tooltip>
                  </div>

                  <div class="name-meta-subline">
                    <span class="meta-size mono-text tabular-nums">{{ formatFileSize(row.size) }}</span>
                    <span class="dot-sep" aria-hidden="true">·</span>
                    <span
                      class="mono-text tabular-nums"
                      :class="resolveMaterialReadability(row).state === 'unreadable' ? 'metrics-unreadable' : 'muted'"
                    >
                      {{ formatMaterialReadoutLine(row, reparsingIds.has(row.id)) }}
                    </span>
                    <template v-if="authStore.isSharedWorkspace">
                      <span class="dot-sep" aria-hidden="true">·</span>
                      <span
                        class="upload-actor-text"
                        data-material-uploaded-by
                        :title="formatActorTitle(row.uploaded_by) || undefined"
                      >
                        {{ formatActorLabel(row.uploaded_by) || '—' }}
                      </span>
                      <span class="dot-sep" aria-hidden="true">·</span>
                      <span class="mono-text tabular-nums upload-time-sub" data-material-uploaded-at>
                        {{ formatDateTime(row.uploaded_at || row.created_at) }}
                      </span>
                    </template>
                    <template v-else>
                      <span class="dot-sep" aria-hidden="true">·</span>
                      <span class="mono-text tabular-nums timestamp-text">
                        {{ formatDateTime(row.uploaded_at || row.created_at) }}
                      </span>
                    </template>
                  </div>

                  <span
                    v-if="shouldShowArchiveSubline(row)"
                    class="name-sub mono-text"
                    data-row-archive-subline
                    :title="formatArchiveSource(row)"
                  >
                    <el-icon>
                      <Box v-if="row.archive_name" />
                      <FolderOpened v-else />
                    </el-icon>
                    <span>{{ formatArchiveSource(row) }}</span>
                  </span>

                  <div
                    v-if="!isParsing(row) && resolveMaterialReadability(row).manualReviewPageLabel"
                    class="manual-review-pages"
                    data-manual-review-pages
                  >
                    {{ resolveMaterialReadability(row).manualReviewPageLabel }}待人工复核
                  </div>
                  <div v-else-if="!isParsing(row) && hasUnconfirmedBlankCandidates(row)" class="manual-review-pages">
                    存在疑似空白页待人工复核
                  </div>
                  <span
                    v-else-if="
                      !isParsing(row) &&
                      !reparseDiagnoses.has(row.id) &&
                      resolveMaterialReadability(row).explicitReason &&
                      (resolveMaterialReadability(row).state === 'unreadable' ||
                        resolveMaterialReadability(row).state === 'partial' ||
                        row.parse_status === 'failed')
                    "
                    class="readability-reason-sub"
                    :title="resolveMaterialReadability(row).explicitReason"
                  >
                    {{ resolveMaterialReadability(row).explicitReason }}
                  </span>

                  <CheckboxReviewActions
                    v-if="!isParsing(row) || retrying.has(row.id)"
                    :file="row"
                    :busy="retrying.has(row.id)"
                    :offline="retrying.get(row.id)?.offline"
                    @open="reviewFile = $event"
                    @retry="retryIssues"
                  />
                  <span v-if="row.blank_page_reviews?.length" class="confirmed-page-note">
                    <el-icon aria-hidden="true"><CircleCheck /></el-icon>
                    已确认 {{ row.blank_page_reviews.length }} 页空白
                  </span>

                  <div
                    v-if="hasRowSuggestion(row)"
                    class="suggestion-inline"
                    data-row-suggestion
                    :data-material-id="row.id"
                  >
                    <span class="suggestion-hint" :title="`建议：${rowSuggestionText(row)}`">
                      <el-icon><MagicStick /></el-icon>
                      <span class="suggestion-hint-text" data-row-suggestion-text>
                        建议：{{ rowSuggestionText(row) }}
                      </span>
                    </span>
                    <el-button
                      link
                      size="small"
                      class="adopt-link-btn"
                      data-row-adopt-btn
                      :data-material-id="row.id"
                      :icon="Check"
                      :loading="adoptingIds.has(row.id)"
                      :disabled="adoptingIds.has(row.id) || batchAdopting"
                      @click.stop="adoptSuggestion(row)"
                    >
                      采纳
                    </el-button>
                  </div>

                  <div v-if="reparseDiagnoses.has(row.id)" class="reparse-diag-box" role="status">
                    <div class="reparse-diag-head">
                      <span class="reparse-diag-title">
                        <el-icon><Warning /></el-icon>
                        <span>{{ reparseDiagnoses.get(row.id)!.title }}</span>
                      </span>
                      <button
                        type="button"
                        class="reparse-diag-close"
                        aria-label="关闭诊断提示"
                        @click.stop="reparseDiagnoses.delete(row.id)"
                      >
                        关闭
                      </button>
                    </div>
                    <div class="reparse-diag-line">
                      <strong>原因：</strong>{{ reparseDiagnoses.get(row.id)!.reason }}
                    </div>
                    <div class="reparse-diag-line">
                      <strong>下一步：</strong>{{ reparseDiagnoses.get(row.id)!.nextStep }}
                    </div>
                  </div>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="用途 / 标签" width="142">
              <template #default="{ row }">
                <div class="purpose-tags-cell">
                  <span
                    v-if="isContractPurpose(row.purpose)"
                    class="purpose-text is-contract"
                    data-row-purpose
                    :title="concisePurposeLabel(row.purpose)"
                  >
                    <el-icon><Stamp /></el-icon>
                    <span class="truncate-text">{{ concisePurposeLabel(row.purpose) }}</span>
                  </span>
                  <span
                    v-else
                    class="purpose-text"
                    data-row-purpose
                    :class="{ 'is-empty': !row.purpose }"
                    :title="concisePurposeLabel(row.purpose)"
                  >
                    {{ concisePurposeLabel(row.purpose) }}
                  </span>
                  <div v-if="validTagIds(row.tag_ids).length" class="tag-chips">
                    <span v-for="tid in validTagIds(row.tag_ids)" :key="tid" class="tag-pill">
                      {{ tagName(tid) }}
                    </span>
                  </div>
                </div>
              </template>
            </el-table-column>

            <el-table-column label="解析与识读" width="146">
              <template #default="{ row }">
                <ParseProgress
                  v-if="isParsing(row)"
                  data-row-readability
                  compact
                  :record="parseRecord(row)"
                  :material-id="row.id"
                  :file-name="row.name"
                  :disconnected="retrying.get(row.id)?.offline || disconnected.has(parseId(row))"
                />
                <el-tooltip
                  v-else
                  :disabled="!readabilityTooltipLines(row).length"
                  placement="top"
                  :show-after="150"
                >
                  <template #content>
                    <div class="warning-tip">
                      <div v-for="(w, i) in readabilityTooltipLines(row)" :key="i">• {{ w }}</div>
                    </div>
                  </template>
                  <span
                    v-if="rowStatusBadge(row).quietOk"
                    class="parse-quiet-ok"
                    data-row-readability
                  >
                    <el-icon><CircleCheck /></el-icon>
                    <span>{{ rowStatusBadge(row).label }}</span>
                  </span>
                  <span
                    v-else
                    class="swiss-chip"
                    data-row-readability
                    :class="[
                      rowStatusBadge(row).variant,
                      { 'has-tooltip': readabilityTooltipLines(row).length > 0 },
                    ]"
                    :title="rowStatusBadge(row).title"
                    :tabindex="readabilityTooltipLines(row).length > 0 ? 0 : undefined"
                  >
                    <el-icon>
                      <component :is="rowStatusBadge(row).icon" />
                    </el-icon>
                    <span :class="{ 'tabular-nums': rowStatusBadge(row).tabular }">{{ rowStatusBadge(row).label }}</span>
                  </span>
                </el-tooltip>
              </template>
            </el-table-column>

            <el-table-column label="操作" width="214" :fixed="isCompactViewport ? false : 'right'">
              <template #default="{ row }">
                <div class="row-actions" data-row-actions>
                  <el-button
                    v-if="!isParsing(row) && hasPendingManualReviewPages(row) && (!hasSelectionReview(row) || resolveMaterialReadability(row).manualReviewPageLabel)"
                    link
                    type="warning"
                    data-direct-blank-review
                    @click="blankReviewMaterial = row"
                  >
                    复核扫描页
                  </el-button>
                  <el-button
                    v-else-if="shouldShowDirectReparse(row) && !hasSelectionReview(row)"
                    link
                    type="primary"
                    data-direct-reparse
                    :loading="reparsingIds.has(row.id)"
                    :disabled="isParsing(row)"
                    @click="onReparse(row)"
                  >
                    {{ reparsingIds.has(row.id) ? '解析中' : '重新解析' }}
                  </el-button>
                  <el-button link type="primary" data-open-text-btn @click="openExtractedText(row)">
                    查看文本
                  </el-button>
                  <button
                    type="button"
                    class="row-icon-button"
                    aria-label="下载原件"
                    title="下载原件"
                    @click="onDownload(row)"
                  >
                    <el-icon aria-hidden="true"><Download /></el-icon>
                  </button>
                  <el-dropdown trigger="click" @command="(cmd: string) => onRowCommand(cmd, row)">
                    <button type="button" class="row-icon-button" aria-label="更多操作" title="更多操作">
                      <el-icon aria-hidden="true"><MoreFilled /></el-icon>
                    </button>
                    <template #dropdown>
                      <el-dropdown-menu>
                        <el-dropdown-item
                          v-if="hasPendingManualReviewPages(row) || row.blank_page_reviews?.length"
                          command="blank-pages"
                          :disabled="isParsing(row)"
                          :icon="CircleCheck"
                        >
                          复核扫描页
                        </el-dropdown-item>
                        <el-dropdown-item
                          v-if="resolveMaterialReadability(row).manualReviewPageLabel || hasPendingManualReviewPages(row)"
                          command="vision-model"
                          :icon="View"
                        >
                          检查默认视觉模型
                        </el-dropdown-item>
                        <el-dropdown-item command="edit" :icon="Edit">编辑元信息</el-dropdown-item>
                        <el-dropdown-item command="revisions" :icon="Clock">
                          <span>修订历史</span>
                          <span
                            v-if="priorRevisionsNewestFirst(row).length > 0"
                            class="mono-text tabular-nums ml-4"
                          >
                            (v{{ revisionVersionNumber(row) }})
                          </span>
                        </el-dropdown-item>
                        <el-dropdown-item
                          command="reparse"
                          :icon="RefreshRight"
                          :disabled="isParsing(row) || Boolean(row.checkbox_review?.confirmed)"
                          :title="row.checkbox_review?.confirmed ? '重新解析前需先撤销人工确认' : undefined"
                        >
                          {{ reparsingIds.has(row.id) ? '解析中…' : '重新解析' }}
                        </el-dropdown-item>
                        <el-dropdown-item command="delete" :icon="Delete" divided>
                          <span class="text-danger">删除</span>
                        </el-dropdown-item>
                      </el-dropdown-menu>
                    </template>
                  </el-dropdown>
                </div>
              </template>
            </el-table-column>

            <template #empty>
              <div class="empty-placeholder">
                <div>暂无匹配资料</div>
              </div>
            </template>
          </el-table>
        </div>

        <div class="pagination-bar">
          <el-pagination
            background
            :small="isCompactViewport"
            :layout="isCompactViewport ? 'total, sizes, prev, pager, next' : 'total, sizes, prev, pager, next, jumper'"
            :total="total"
            :current-page="query.page"
            :page-size="query.page_size"
            :page-sizes="LIST_PAGE_SIZES"
            @current-change="onPageChange"
            @size-change="onSizeChange"
          />
        </div>
      </section>
    </div>

    <MaterialUploadDialog
      v-if="uploadDialogMounted"
      v-model:visible="uploadDialogVisible"
      :default-folder-id="selectedFolderId !== ROOT_KEY ? selectedFolderId : ''"
      :folder-options="folderOptions"
      :is-compact-viewport="isCompactViewport"
      :disconnected="disconnected"
      :account-epoch="accountEpochRef"
      @connection-change="setConnection"
      @operation-change="onUploadOperationChange"
      @batch-progress="syncBatchRows"
      @upload-finished="onUploadFinished"
      @closed-while-running="load({ silent: true })"
    />

    <MaterialBatchDialog
      v-if="batchDialog.visible"
      v-model:visible="batchDialog.visible"
      :mode="batchDialog.mode"
      :selection-count="selection.length"
      :default-folder-id="selectedFolderId !== ROOT_KEY ? selectedFolderId : ''"
      :folder-options="folderOptions"
      :tags="tags"
      :running="batchRunning"
      :is-compact-viewport="isCompactViewport"
      @submit="submitBatch"
    />

    <MaterialEditDialog
      v-if="editDialog.visible"
      v-model:visible="editDialog.visible"
      :material="editDialog.source"
      :folder-options="folderOptions"
      :tags="tags"
      :tags-loaded="tagsLoaded"
      :suggested-tag-ids="suggestedTagIds"
      :has-suggestion="hasRowSuggestion(editDialog.source)"
      :adopting="Boolean(editDialog.source && adoptingIds.has(editDialog.source.id))"
      :batch-adopting="batchAdopting"
      :is-compact-viewport="isCompactViewport"
      :valid-tag-ids="validTagIds"
      :tag-name="tagName"
      :ensure-tags-loaded="loadTags"
      @saved="onEditSaved"
      @adopt="adoptSuggestion"
    />

    <MaterialPreviewDrawer
      v-if="preview.visible"
      v-model:visible="preview.visible"
      :material="preview.material"
      :is-shared-workspace="authStore.isSharedWorkspace"
      :is-compact-viewport="isCompactViewport"
      :is-parsing="Boolean(preview.material && isParsing(preview.material))"
      :is-reparsing="Boolean(preview.material && reparsingIds.has(preview.material.id))"
      :is-reparse-disabled="Boolean(preview.material && isParsing(preview.material))"
      :parse-record="preview.material ? parseRecord(preview.material) : undefined"
      :is-disconnected="Boolean(preview.material && disconnected.has(parseId(preview.material)))"
      :retrying-busy="Boolean(preview.material && retrying.has(preview.material.id))"
      :retrying-offline="preview.material ? retrying.get(preview.material.id)?.offline : false"
      :refresh-seq="preview.refreshSeq"
      :reset-page-on-refresh="preview.resetPage"
      @open-revisions="openRevisions"
      @download="onDownload"
      @reparse="onReparse"
      @open-checkbox-review="reviewFile = $event"
      @retry-checkbox="retryIssues"
    />

    <MaterialRevisionDrawer
      v-if="revisionDrawer.visible"
      v-model:visible="revisionDrawer.visible"
      :material="revisionDrawer.material"
      :is-compact-viewport="isCompactViewport"
    />

    <CheckboxReviewDialog
      v-if="reviewFile"
      :key="reviewFile.id"
      :material="reviewFile"
      @close="reviewFile = null"
      @changed="onReviewChanged"
      @retry="retryIssues"
    />
    <BlankPageReviewDialog
      v-if="blankReviewMaterial"
      :key="blankReviewMaterial.id"
      :material="blankReviewMaterial"
      @close="blankReviewMaterial = null"
      @changed="onReviewChanged"
      @download="onDownload"
      @retry="onReparse"
    />
  </div>
</template>

<script setup lang="ts">
import '@/components/materials/materials-shared.css'
import { computed, defineAsyncComponent, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  Box, Check, CircleCheck, Clock, Delete, Download, Edit, Filter, FolderOpened, MagicStick,
  MoreFilled, PriceTag, Promotion, Refresh, RefreshRight, Search, Stamp, Upload, View, Warning,
} from '@element-plus/icons-vue'
import BlankPageReviewDialog from '@/components/BlankPageReviewDialog.vue'
import CheckboxReviewActions from '@/components/CheckboxReviewActions.vue'
import CheckboxReviewDialog from '@/components/CheckboxReviewDialog.vue'
import ParseProgress from '@/components/ParseProgress.vue'
import type { BatchSubmitPayload } from '@/components/materials/MaterialBatchDialog.vue'
import MaterialFolderSidebar from '@/components/materials/MaterialFolderSidebar.vue'
import {
  BoundedLruMap, MATERIAL_CACHE_MAX_ENTRIES, PARSE_STATUS_VALUES, READABILITY_FILTER_OPTIONS, ROOT_KEY,
  buildFolderTree, flattenFolderOptions, formatArchiveSource, formatMaterialReadoutLine,
  hasPendingManualReviewPages, hasUnconfirmedBlankCandidates, materialAnomalyTier,
  priorRevisionsNewestFirst, readabilityFilterShortLabel, readabilityTooltipLines,
  resolveMaterialStatusBadge, revisionVersionNumber,
  type ActiveFilterChip, type ActiveFilterKey, type FailedAdoptState, type ReadabilityFilterValue, type SelectOption,
} from '@/components/materials/materialsShared'
import {
  adoptMaterialSuggestions, deleteMaterial, downloadMaterial, getMaterial,
  listFolders, listMaterials, reparseMaterial, retryMaterialPage, updateMaterial,
} from '@/api/materials'
import { listTags } from '@/api/rules'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { useViewport } from '@/composables/useViewport'
import { useAuthStore } from '@/stores/auth'
import type { FolderItem, MaterialItem, OperationRecordDetail, ParseStatus, TagItem } from '@/api/types'
import { useCheckboxReview } from '@/utils/checkboxReview'
import {
  MATERIAL_PURPOSE_OPTIONS, PARSE_STATUS_META, formatActorLabel, formatActorTitle,
  formatDateTime, formatFileSize, isContractPurpose, isTerminalTaskStatus,
} from '@/utils/format'
import { DEFAULT_LIST_PAGE_SIZE, LIST_PAGE_SIZES } from '@/utils/listPagination'
import {
  buildAdoptScopeKey, computeBatchAdoptPlan, concisePurposeLabel, dedupeMaterialIds,
  formatConciseSuggestionText, hasActionableSuggestion, shouldShowArchiveSubline, type BatchAdoptMode,
} from '@/utils/materialSuggestions'
import { pollParse } from '@/utils/parseProgress'
import {
  formatReparseStillZeroDiagnosis, hasSelectionReview, resolveMaterialReadability, type ReparseZeroDiagnosis,
} from '@/utils/readability'

const MaterialBatchDialog = defineAsyncComponent(() => import('@/components/materials/MaterialBatchDialog.vue'))
const MaterialEditDialog = defineAsyncComponent(() => import('@/components/materials/MaterialEditDialog.vue'))
const MaterialPreviewDrawer = defineAsyncComponent(() => import('@/components/materials/MaterialPreviewDrawer.vue'))
const MaterialRevisionDrawer = defineAsyncComponent(() => import('@/components/materials/MaterialRevisionDrawer.vue'))
const MaterialUploadDialog = defineAsyncComponent(() => import('@/components/materials/MaterialUploadDialog.vue'))

const router = useRouter()
const authStore = useAuthStore()

// ---------------- Responsive viewport (< 960px) ----------------
const isCompactViewport = useViewport('(max-width: 959.98px)')

// ---------------- Pollers ----------------
const stoppers = new Set<() => void>()
function track(stop: () => void): () => void {
  stoppers.add(stop)
  return () => {
    stop()
    stoppers.delete(stop)
  }
}

function stopActivePollers(): void {
  for (const stop of Array.from(stoppers)) {
    try {
      stop()
    } catch {
      // ignore
    }
  }
  stoppers.clear()
}

// ---------------- Folders ----------------
const folders = ref<FolderItem[]>([])
const folderLoading = ref(false)
const folderTreeReady = ref(false)
const selectedFolderId = ref<string>(ROOT_KEY)
const folderTree = computed(() => buildFolderTree(folders.value))
const folderOptions = computed<SelectOption[]>(() => flattenFolderOptions(folderTree.value))
const folderItemMap = computed(() => new Map(folders.value.map((f) => [f.id, f])))

const selectedFolderPathLabel = computed(() => {
  if (selectedFolderId.value === ROOT_KEY) return '全部资料'
  const map = folderItemMap.value
  const segments: string[] = []
  const visited = new Set<string>()
  let curId: string | undefined = selectedFolderId.value
  while (curId && !visited.has(curId)) {
    visited.add(curId)
    const item = map.get(curId)
    if (!item) break
    segments.push(item.name)
    curId = item.parent_id || undefined
  }
  return segments.length > 0 ? segments.reverse().join(' / ') : '—'
})

let folderReqSeq = 0

async function loadFolders(): Promise<void> {
  const seq = ++folderReqSeq
  folderLoading.value = true
  try {
    const nextFolders = await listFolders()
    if (seq !== folderReqSeq) return
    folders.value = nextFolders
    if (selectedFolderId.value !== ROOT_KEY && !folderItemMap.value.has(selectedFolderId.value)) {
      selectedFolderId.value = ROOT_KEY
      search()
    }
  } catch (e) {
    if (seq !== folderReqSeq) return
    ElMessage.error(errMsg(e, '加载目录失败'))
  } finally {
    if (seq === folderReqSeq) {
      folderLoading.value = false
      folderTreeReady.value = true
    }
  }
}

function onFolderSelect(folderId: string): void {
  selectedFolderId.value = folderId
  search()
}

async function onFolderCreated(folderId: string): Promise<void> {
  selectedFolderId.value = folderId
  await loadFolders()
  search()
}

async function onFolderUpdated(): Promise<void> {
  await loadFolders()
}

async function onFolderDeleted(folderId: string): Promise<void> {
  const wasCurrent = selectedFolderId.value === folderId
  if (wasCurrent) selectedFolderId.value = ROOT_KEY
  await loadFolders()
  if (wasCurrent) search()
}

// ---------------- Tags ----------------
const tags = ref<TagItem[]>([])
const tagsLoaded = ref(false)
const tagMap = computed(() => new Map(tags.value.map((t) => [t.id, t.name])))
const suggestedTagIds = computed<ReadonlySet<string>>(
  () => new Set(tags.value.filter((tag) => !tag.is_global && tag.status !== 'disabled').map((tag) => tag.id)),
)

function validTagIds(ids: string[] | undefined | null): string[] {
  if (!tagsLoaded.value) return dedupeMaterialIds(ids ?? [])
  return dedupeMaterialIds((ids ?? []).filter((id) => Boolean(id && tagMap.value.has(id))))
}

function tagName(id: string): string {
  return tagMap.value.get(id) ?? ''
}

let tagReqSeq = 0

async function loadTags(): Promise<void> {
  const seq = ++tagReqSeq
  try {
    const nextTags = await listTags()
    if (seq !== tagReqSeq) return
    tags.value = nextTags
    tagsLoaded.value = true
    if (query.tag_id && !tagMap.value.has(query.tag_id)) {
      query.tag_id = ''
      search()
    }
  } catch (e) {
    if (seq !== tagReqSeq) return
    ElMessage.error(errMsg(e, '加载标签失败'))
  }
}

// ---------------- Material list, bounded LRU cache & filters ----------------
const loading = ref(false)
const rows = ref<MaterialItem[]>([])
const anomalyFirstSort = ref(true)
const pageAnomalyCount = computed(() => rows.value.filter((r) => materialAnomalyTier(r) <= 3).length)
const displayRows = computed<MaterialItem[]>(() => {
  if (!anomalyFirstSort.value) return rows.value
  return rows.value
    .map((item, idx) => ({ item, idx, tier: materialAnomalyTier(item) }))
    .sort((a, b) => (a.tier !== b.tier ? a.tier - b.tier : a.idx - b.idx))
    .map((entry) => entry.item)
})
const total = ref(0)
const selection = ref<MaterialItem[]>([])
const materialCacheById = new BoundedLruMap<string, MaterialItem>(MATERIAL_CACHE_MAX_ENTRIES)
const scopeSuggestionIds = ref<string[]>([])
const serverProvidedSuggestionIds = ref(false)
const scopeSuggestionReady = ref(false)
const committedFilterSignature = ref('')
const lastSubmittedFilterSignature = ref('')
const showMoreFilters = ref(false)
const dateRange = ref<[Date, Date] | null>(null)
const query = reactive({
  q: '',
  purpose: '',
  tag_id: '',
  parse_status: '' as ParseStatus | '',
  readability: '' as ReadabilityFilterValue,
  archive_name: '',
  page: 1,
  page_size: DEFAULT_LIST_PAGE_SIZE,
})

let listReqSeq = 0
let adoptReqSeq = 0
let accountEpoch = 0
const accountEpochRef = ref(0)
let filterDebounceTimer: ReturnType<typeof setTimeout> | null = null

const accountKey = computed(() => `${authStore.token || ''}::${authStore.user?.id ?? ''}`)
const pageCount = computed(() => Math.max(1, Math.ceil(total.value / query.page_size)))

const currentFilterSignature = computed(() => {
  const [from, to] = dateRange.value ?? []
  return JSON.stringify([
    accountKey.value,
    selectedFolderId.value !== ROOT_KEY ? selectedFolderId.value : '',
    query.q.trim(),
    query.purpose || '',
    query.tag_id || '',
    query.parse_status || '',
    query.readability || '',
    query.archive_name.trim(),
    from ? new Date(from).toISOString() : '',
    to ? new Date(to).toISOString() : '',
  ])
})

const hasUncommittedFilterInput = computed(
  () => !committedFilterSignature.value || currentFilterSignature.value !== committedFilterSignature.value,
)

function cancelFilterDebounce(): void {
  if (filterDebounceTimer !== null) {
    clearTimeout(filterDebounceTimer)
    filterDebounceTimer = null
  }
}

function scheduleFilterDebounce(): void {
  cancelFilterDebounce()
  lastFailedAdopt.value = null
  if (
    currentFilterSignature.value === lastSubmittedFilterSignature.value &&
    (loading.value || scopeSuggestionReady.value)
  ) {
    return
  }
  filterDebounceTimer = setTimeout(() => {
    filterDebounceTimer = null
    if (
      currentFilterSignature.value !== committedFilterSignature.value &&
      currentFilterSignature.value !== lastSubmittedFilterSignature.value
    ) {
      search()
    }
  }, 300)
}

function formatShortDate(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

const activeFilterChips = computed<ActiveFilterChip[]>(() => {
  const chips: ActiveFilterChip[] = []
  const kw = query.q.trim()
  if (kw) chips.push({ key: 'q', label: `关键词：${kw}`, ariaName: '关键词' })
  if (query.purpose) chips.push({ key: 'purpose', label: `用途：${concisePurposeLabel(query.purpose)}`, ariaName: '用途' })
  if (query.parse_status) {
    chips.push({
      key: 'parse_status',
      label: `状态：${PARSE_STATUS_META[query.parse_status]?.label ?? query.parse_status}`,
      ariaName: '解析状态',
    })
  }
  if (query.readability) {
    chips.push({
      key: 'readability',
      label: `可读性：${readabilityFilterShortLabel(query.readability)}`,
      ariaName: '正文可读性',
    })
  }
  if (query.tag_id) chips.push({ key: 'tag_id', label: `标签：${tagName(query.tag_id) || query.tag_id}`, ariaName: '标签' })
  const arch = query.archive_name.trim()
  if (arch) chips.push({ key: 'archive_name', label: `ZIP：${arch}`, ariaName: '来源 ZIP' })
  if (dateRange.value && dateRange.value.length === 2) {
    const [start, end] = dateRange.value
    chips.push({
      key: 'dateRange',
      label: `时间：${formatShortDate(new Date(start))} ~ ${formatShortDate(new Date(end))}`,
      ariaName: '上传时间范围',
    })
  }
  return chips
})

function clearSingleFilter(key: ActiveFilterKey): void {
  if (key === 'q') query.q = ''
  else if (key === 'purpose') query.purpose = ''
  else if (key === 'parse_status') query.parse_status = ''
  else if (key === 'readability') query.readability = ''
  else if (key === 'tag_id') query.tag_id = ''
  else if (key === 'archive_name') query.archive_name = ''
  else if (key === 'dateRange') dateRange.value = null
  search()
}

const activeSecondaryFilterCount = computed<number>(() => {
  let count = 0
  if (query.tag_id) count += 1
  if (query.archive_name.trim()) count += 1
  if (dateRange.value && dateRange.value.length === 2) count += 1
  return count
})

const pageReadabilityAttention = computed(() => {
  let unreadable = 0
  let partial = 0
  for (const r of rows.value) {
    const rd = resolveMaterialReadability(r)
    if (rd.state === 'unreadable') unreadable += 1
    else if (rd.state === 'partial') partial += 1
  }
  return { unreadable, partial }
})

function applyQuickReadability(next: ReadabilityFilterValue): void {
  if (query.readability === next) return
  query.readability = next
  search()
}

function upsertMaterialCache(items: MaterialItem[]): void {
  if (!items.length) return
  for (const item of items) {
    if (item?.id) materialCacheById.set(item.id, item)
  }
  if (selection.value.length > 0) {
    let changed = false
    const nextSel = selection.value.map((sel) => {
      const fresh = materialCacheById.get(sel.id)
      if (fresh && fresh !== sel) {
        changed = true
        return fresh
      }
      return sel
    })
    if (changed) selection.value = nextSel
  }
}

async function load(options?: { silent?: boolean }): Promise<void> {
  const seq = ++listReqSeq
  if (!options?.silent) loading.value = true
  const reqFilterSig = currentFilterSignature.value
  lastSubmittedFilterSignature.value = reqFilterSig
  try {
    const [from, to] = dateRange.value ?? []
    const baseParams = {
      folder_id: selectedFolderId.value !== ROOT_KEY ? selectedFolderId.value : undefined,
      q: query.q.trim() || undefined,
      purpose: query.purpose || undefined,
      tag_id: query.tag_id || undefined,
      parse_status: query.parse_status || undefined,
      readability: query.readability || undefined,
      archive_name: query.archive_name.trim() || undefined,
      from: from ? new Date(from).toISOString() : undefined,
      to: to ? new Date(to).toISOString() : undefined,
      include_suggestions: 1 as const,
    }

    let data = await listMaterials({ ...baseParams, page: query.page, page_size: query.page_size })
    if (seq !== listReqSeq) return

    if (!(data.items?.length) && (data.total ?? 0) > 0 && query.page > 1) {
      const fallbackPage = Math.max(1, Math.ceil((data.total ?? 0) / query.page_size))
      if (fallbackPage !== query.page) {
        query.page = fallbackPage
        data = await listMaterials({ ...baseParams, page: query.page, page_size: query.page_size })
        if (seq !== listReqSeq) return
      }
    }

    const items = data.items ?? []
    rows.value = items
    total.value = data.total ?? 0
    upsertMaterialCache(items)
    serverProvidedSuggestionIds.value = Array.isArray(data.suggestion_ids)
    scopeSuggestionIds.value = dedupeMaterialIds(data.suggestion_ids ?? [])
    committedFilterSignature.value = reqFilterSig
    scopeSuggestionReady.value = true
  } catch (e) {
    if (seq !== listReqSeq) return
    lastSubmittedFilterSignature.value = committedFilterSignature.value
    ElMessage.error(errMsg(e, '加载资料列表失败'))
  } finally {
    if (seq === listReqSeq) loading.value = false
  }
}

function search(): void {
  cancelFilterDebounce()
  clearSelection()
  scopeSuggestionReady.value = false
  lastFailedAdopt.value = null
  query.page = 1
  void load()
}

function resetFilters(): void {
  cancelFilterDebounce()
  query.q = ''
  query.purpose = ''
  query.tag_id = ''
  query.parse_status = ''
  query.readability = ''
  query.archive_name = ''
  dateRange.value = null
  search()
}

function onPageChange(p: number): void {
  cancelFilterDebounce()
  scopeSuggestionReady.value = false
  lastFailedAdopt.value = null
  query.page = p
  void load()
}

function onSizeChange(s: number): void {
  cancelFilterDebounce()
  scopeSuggestionReady.value = false
  lastFailedAdopt.value = null
  query.page_size = s
  query.page = 1
  void load()
}

function refreshAll(): void {
  cancelFilterDebounce()
  scopeSuggestionReady.value = false
  lastFailedAdopt.value = null
  void loadFolders()
  void loadTags()
  void load()
}

const tableRef = ref<{
  clearSelection: () => void
  toggleRowSelection: (row: MaterialItem, selected?: boolean) => void
}>()

function onSelectionChange(list: MaterialItem[]): void {
  selection.value = list.map((item) => materialCacheById.get(item.id) ?? item)
}

function clearSelection(): void {
  tableRef.value?.clearSelection()
  selection.value = []
}

// ---------------- Batch operations ----------------
const batchDialog = reactive({ visible: false, mode: 'move' as 'move' | 'tag' })
const batchRunning = ref(false)

function openBatch(mode: 'move' | 'tag'): void {
  batchDialog.mode = mode
  batchDialog.visible = true
}

async function runSequential(
  items: MaterialItem[],
  actionLabel: string,
  fn: (item: MaterialItem) => Promise<unknown>,
): Promise<void> {
  const failures: string[] = []
  let ok = 0
  for (const item of items) {
    try {
      await fn(item)
      ok += 1
    } catch (e) {
      failures.push(`${item.name}：${errMsg(e, '失败')}`)
    }
  }
  if (!failures.length) {
    ElMessage.success(`${actionLabel}完成：成功 ${ok} 项`)
  } else {
    await ElMessageBox.alert(
      `成功 ${ok} 项，失败 ${failures.length} 项：\n${failures.join('\n')}`,
      `${actionLabel}结果`,
      { type: ok ? 'warning' : 'error', confirmButtonText: '知道了', customStyle: { whiteSpace: 'pre-wrap' } },
    ).catch(() => undefined)
  }
}

async function submitBatch(payload: BatchSubmitPayload): Promise<void> {
  const items = [...selection.value]
  if (!items.length) return
  if (payload.mode === 'tag' && !payload.tag_ids.length && payload.tagMode === 'append') {
    ElMessage.warning('请选择要追加的标签')
    return
  }
  batchRunning.value = true
  try {
    if (payload.mode === 'move') {
      const folderId = payload.folder_id || ''
      await runSequential(items, '批量移动', (m) => updateMaterial(m.id, { folder_id: folderId }))
    } else {
      if (!tagsLoaded.value) await loadTags()
      const chosen = validTagIds(payload.tag_ids)
      const replace = payload.tagMode === 'replace'
      await runSequential(items, '批量打标签', (m) =>
        updateMaterial(m.id, {
          tag_ids: replace ? chosen : Array.from(new Set([...validTagIds(m.tag_ids), ...chosen])),
        }),
      )
    }
    batchDialog.visible = false
    clearSelection()
    await load()
  } finally {
    batchRunning.value = false
  }
}

async function batchDelete(): Promise<void> {
  const items = [...selection.value]
  if (!items.length) return
  try {
    await ElMessageBox.confirm(
      `确定删除选中的 ${items.length} 份资料吗？已完成审核记录中的历史快照不受影响。`,
      '批量删除确认',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  const delSeq = ++listReqSeq
  loading.value = true
  try {
    await runSequential(items, '批量删除', (m) => deleteMaterial(m.id))
  } finally {
    if (delSeq === listReqSeq) loading.value = false
  }
  for (const item of items) materialCacheById.delete(item.id)
  clearSelection()
  await load()
}

function buildSelectedMaterialQuery(): Record<string, string> {
  const contractIds: string[] = []
  const materialIds: string[] = []
  for (const m of selection.value) {
    const latest = materialCacheById.get(m.id) ?? m
    if (isContractPurpose(latest.purpose)) contractIds.push(latest.id)
    else materialIds.push(latest.id)
  }
  const q: Record<string, string> = {}
  if (contractIds.length) q.contract_ids = contractIds.join(',')
  if (materialIds.length) q.material_ids = materialIds.join(',')
  return q
}

function launchAudit(): void {
  void router.push({ path: '/audits/new', query: buildSelectedMaterialQuery() })
}

function launchContextAudit(): void {
  if (selection.value.length > 0) {
    launchAudit()
    return
  }
  void router.push('/audits/new')
}

function launchContextReaudit(): void {
  if (selection.value.length > 0) {
    void router.push({ path: '/audits/new', query: { mode: 'reaudit', ...buildSelectedMaterialQuery() } })
    return
  }
  void router.push({ path: '/reaudit', query: { tab: 'library' } })
}

// ---------------- Row actions ----------------
async function onDownload(row: MaterialItem): Promise<void> {
  try {
    await downloadMaterial(row.id, row.name)
  } catch (e) {
    ElMessage.error(errMsg(e, '下载失败'))
  }
}

function onRowCommand(cmd: string, row: MaterialItem): void {
  if (cmd === 'edit') openEdit(row)
  else if (cmd === 'revisions') openRevisions(row)
  else if (cmd === 'blank-pages') blankReviewMaterial.value = row
  else if (cmd === 'vision-model') void router.push({ name: 'models' })
  else if (cmd === 'reparse') void onReparse(row)
  else if (cmd === 'delete') void removeMaterial(row)
}

async function removeMaterial(row: MaterialItem): Promise<void> {
  try {
    await ElMessageBox.confirm(
      `确定删除「${row.name}」吗？已完成审核记录中的历史快照不受影响。`,
      '删除确认',
      { type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消' },
    )
  } catch {
    return
  }
  try {
    await deleteMaterial(row.id)
    ElMessage.success('已删除')
    tableRef.value?.toggleRowSelection(row, false)
    selection.value = selection.value.filter((item) => item.id !== row.id)
    materialCacheById.delete(row.id)
    scopeSuggestionIds.value = scopeSuggestionIds.value.filter((id) => id !== row.id)
    if (preview.material?.id === row.id) preview.visible = false
    if (revisionDrawer.material?.id === row.id) revisionDrawer.visible = false
    await load()
  } catch (e) {
    ElMessage.error(errMsg(e, '删除失败'))
  }
}

// ---------------- Batch & single suggestion adoption ----------------
const adoptingIds = reactive(new Set<string>())
const batchAdopting = ref(false)
const lastFailedAdopt = ref<FailedAdoptState | null>(null)

const serverSuggestionIdSet = computed<ReadonlySet<string> | null>(() =>
  serverProvidedSuggestionIds.value ? new Set(scopeSuggestionIds.value) : null,
)

const suggestionEvalOptions = computed(() => ({
  knownTagIds: suggestedTagIds.value,
  tagsLoaded: tagsLoaded.value,
  serverSuggestionIds: serverSuggestionIdSet.value,
}))

const adoptPlan = computed(() =>
  computeBatchAdoptPlan({
    selection: selection.value,
    materialCache: materialCacheById,
    scopeSuggestionIds: scopeSuggestionIds.value,
    serverProvidedSuggestionIds: serverProvidedSuggestionIds.value,
    knownTagIds: suggestedTagIds.value,
    tagsLoaded: tagsLoaded.value,
  }),
)

const showBatchAdoptBtn = computed(() => batchAdopting.value || adoptPlan.value.count > 0)

const isBatchAdoptDisabled = computed(
  () =>
    loading.value ||
    !scopeSuggestionReady.value ||
    hasUncommittedFilterInput.value ||
    batchAdopting.value ||
    adoptPlan.value.count === 0,
)

const currentSelectionIds = computed(() => dedupeMaterialIds(selection.value.map((m) => m.id)))

const currentAdoptScopeKey = computed(() => {
  const [from, to] = dateRange.value ?? []
  return buildAdoptScopeKey({
    accountKey: accountKey.value,
    folderId: selectedFolderId.value !== ROOT_KEY ? selectedFolderId.value : '',
    q: query.q.trim(),
    purpose: query.purpose || '',
    tagId: query.tag_id || '',
    parseStatus: query.parse_status || '',
    readability: query.readability || '',
    archiveName: query.archive_name.trim(),
    fromIso: from ? new Date(from).toISOString() : '',
    toIso: to ? new Date(to).toISOString() : '',
    page: query.page,
    pageSize: query.page_size,
    mode: adoptPlan.value.mode,
    selectionIds: currentSelectionIds.value,
  })
})

watch(currentAdoptScopeKey, (nextKey) => {
  if (lastFailedAdopt.value && lastFailedAdopt.value.scopeKey !== nextKey) {
    lastFailedAdopt.value = null
  }
})

const isRetryingSingleAdopt = computed(() => {
  const failed = lastFailedAdopt.value
  if (!failed || failed.mode !== 'single' || failed.targetIds.length !== 1) return false
  return adoptingIds.has(failed.targetIds[0]!)
})

const isRetryAdoptDisabled = computed(
  () =>
    batchAdopting.value ||
    isRetryingSingleAdopt.value ||
    loading.value ||
    !scopeSuggestionReady.value ||
    hasUncommittedFilterInput.value,
)

function hasRowSuggestion(row: MaterialItem | null | undefined): boolean {
  return hasActionableSuggestion(row, suggestionEvalOptions.value)
}

function rowSuggestionText(row: MaterialItem | null | undefined): string {
  return formatConciseSuggestionText(row, tagName, suggestionEvalOptions.value)
}

function syncMaterialSuggestionMembership(fresh: MaterialItem): void {
  const stillActionable = hasActionableSuggestion(fresh, {
    knownTagIds: suggestedTagIds.value,
    tagsLoaded: tagsLoaded.value,
  })
  const hasId = scopeSuggestionIds.value.includes(fresh.id)
  if (stillActionable && !hasId) {
    scopeSuggestionIds.value = [...scopeSuggestionIds.value, fresh.id]
  } else if (!stillActionable && hasId) {
    scopeSuggestionIds.value = scopeSuggestionIds.value.filter((id) => id !== fresh.id)
  }
}

function applyFreshMaterialToState(fresh: MaterialItem): void {
  upsertMaterialCache([fresh])
  const rowIdx = rows.value.findIndex((r) => r.id === fresh.id)
  if (rowIdx >= 0) rows.value[rowIdx] = fresh
  if (preview.material?.id === fresh.id) preview.material = fresh
  if (revisionDrawer.material?.id === fresh.id) revisionDrawer.material = fresh
  if (editDialog.visible && editDialog.source?.id === fresh.id) editDialog.source = fresh
}

async function refreshOpenViewsForIds(adoptedSet: ReadonlySet<string>): Promise<void> {
  const openIds = new Set<string>()
  if (preview.visible && preview.material?.id && adoptedSet.has(preview.material.id)) {
    openIds.add(preview.material.id)
  }
  if (revisionDrawer.visible && revisionDrawer.material?.id && adoptedSet.has(revisionDrawer.material.id)) {
    openIds.add(revisionDrawer.material.id)
  }
  if (editDialog.visible && editDialog.source?.id && adoptedSet.has(editDialog.source.id)) {
    openIds.add(editDialog.source.id)
  }
  if (openIds.size === 0) return

  const reqEpoch = accountEpoch
  for (const id of openIds) {
    try {
      const fresh = await getMaterial(id)
      if (reqEpoch !== accountEpoch) return
      applyFreshMaterialToState(fresh)
    } catch {
      // Ignore if concurrently removed
    }
  }
}

async function executeBatchAdopt(targetIds: string[], mode: BatchAdoptMode): Promise<void> {
  const ids = dedupeMaterialIds(targetIds)
  if (!ids.length) return
  if (batchAdopting.value || loading.value || !scopeSuggestionReady.value || hasUncommittedFilterInput.value) return

  const reqSeq = ++adoptReqSeq
  const reqEpoch = accountEpoch
  const reqScopeKey = currentAdoptScopeKey.value
  batchAdopting.value = true
  lastFailedAdopt.value = null
  try {
    const res = await adoptMaterialSuggestions({ material_ids: ids })
    if (reqSeq !== adoptReqSeq || reqEpoch !== accountEpoch) return
    const adoptedSet = new Set(ids)
    scopeSuggestionIds.value = scopeSuggestionIds.value.filter((id) => !adoptedSet.has(id))
    const appliedCount = typeof res?.applied === 'number' ? res.applied : ids.length
    ElMessage.success(appliedCount > 0 ? `已采纳 ${appliedCount} 份资料建议` : '所选资料建议已是最新状态')
    await load()
    if (reqSeq !== adoptReqSeq || reqEpoch !== accountEpoch) return
    await refreshOpenViewsForIds(adoptedSet)
  } catch (e) {
    if (reqSeq !== adoptReqSeq || reqEpoch !== accountEpoch) return
    const isNotFound = e instanceof ApiError && e.httpStatus === 404
    const rawMsg = errMsg(e, '批量采纳建议失败')
    const fullMsg = isNotFound
      ? `${rawMsg}（存在已失效或无权操作的资料，可先点击「刷新列表」剔除失效项）`
      : rawMsg
    if (currentAdoptScopeKey.value === reqScopeKey) {
      lastFailedAdopt.value = {
        scopeKey: reqScopeKey,
        mode,
        targetIds: ids,
        count: ids.length,
        message: fullMsg,
        isNotFound,
      }
    } else {
      ElMessage.error(fullMsg)
    }
  } finally {
    if (reqSeq === adoptReqSeq) batchAdopting.value = false
  }
}

async function submitBatchAdopt(): Promise<void> {
  if (isBatchAdoptDisabled.value) return
  const plan = adoptPlan.value
  if (!plan.targetIds.length) return
  await executeBatchAdopt(plan.targetIds, plan.mode)
}

async function adoptSuggestion(row: MaterialItem): Promise<void> {
  if (!row?.id || adoptingIds.has(row.id) || batchAdopting.value) return
  const reqEpoch = accountEpoch
  const reqScopeKey = currentAdoptScopeKey.value
  adoptingIds.add(row.id)
  if (lastFailedAdopt.value?.mode === 'single' && lastFailedAdopt.value.targetIds[0] === row.id) {
    lastFailedAdopt.value = null
  }
  try {
    await adoptMaterialSuggestions({ material_ids: [row.id] })
    if (reqEpoch !== accountEpoch) return
    scopeSuggestionIds.value = scopeSuggestionIds.value.filter((id) => id !== row.id)
    if (lastFailedAdopt.value?.targetIds.includes(row.id)) lastFailedAdopt.value = null
    ElMessage.success('已采纳建议')
    let fetched = false
    try {
      const updated = await getMaterial(row.id)
      if (reqEpoch !== accountEpoch) return
      applyFreshMaterialToState(updated)
      fetched = true
    } catch {
      // Fallback to silent reload below
    }
    if (reqEpoch !== accountEpoch) return
    if (!fetched || query.purpose || query.tag_id) void load({ silent: true })
  } catch (e) {
    if (reqEpoch !== accountEpoch) return
    const isNotFound = e instanceof ApiError && e.httpStatus === 404
    const rawMsg = errMsg(e, '采纳建议失败')
    const fullMsg = isNotFound ? `${rawMsg}（该资料可能已删除或无权操作，可先刷新列表）` : rawMsg
    if (currentAdoptScopeKey.value === reqScopeKey) {
      lastFailedAdopt.value = {
        scopeKey: reqScopeKey,
        mode: 'single',
        targetIds: [row.id],
        count: 1,
        message: fullMsg,
        isNotFound,
      }
      if (editDialog.visible) ElMessage.error(fullMsg)
    } else {
      ElMessage.error(fullMsg)
    }
  } finally {
    adoptingIds.delete(row.id)
  }
}

async function retryFailedAdopt(): Promise<void> {
  const failed = lastFailedAdopt.value
  if (!failed || isRetryAdoptDisabled.value) return
  if (failed.mode === 'single' && failed.targetIds.length === 1) {
    const id = failed.targetIds[0]!
    const item =
      rows.value.find((r) => r.id === id) ??
      materialCacheById.get(id) ??
      (editDialog.source?.id === id ? editDialog.source : null)
    if (item) {
      await adoptSuggestion(item)
      return
    }
  }
  await executeBatchAdopt(failed.targetIds, failed.mode === 'selected' ? 'selected' : 'all')
}

async function refreshAfterAdoptError(): Promise<void> {
  if (batchAdopting.value || isRetryingSingleAdopt.value) return
  const reqEpoch = accountEpoch
  cancelFilterDebounce()
  lastFailedAdopt.value = null
  scopeSuggestionReady.value = false
  await load()
  if (reqEpoch !== accountEpoch) return

  if (selection.value.length > 0) {
    const knownExistingIds = new Set<string>([...rows.value.map((r) => r.id), ...scopeSuggestionIds.value])
    const invalidIds = new Set<string>()
    for (const sel of selection.value) {
      if (knownExistingIds.has(sel.id)) continue
      try {
        const fresh = await getMaterial(sel.id)
        if (reqEpoch !== accountEpoch) return
        upsertMaterialCache([fresh])
      } catch (e) {
        if (e instanceof ApiError && (e.httpStatus === 404 || e.httpStatus === 403)) invalidIds.add(sel.id)
      }
    }
    if (invalidIds.size > 0 && reqEpoch === accountEpoch) {
      for (const item of selection.value) {
        if (invalidIds.has(item.id)) {
          tableRef.value?.toggleRowSelection(item, false)
          materialCacheById.delete(item.id)
        }
      }
      selection.value = selection.value.filter((item) => !invalidIds.has(item.id))
    }
  }
}

// ---------------- Drawers & dialogs state ----------------
const uploadDialogVisible = ref(false)
const uploadDialogMounted = ref(false)
const activeUploadOpId = ref('')
const activeUploadRecord = ref<OperationRecordDetail | null>(null)
const syncedBatchKeys = new Set<string>()

function openUpload(): void {
  uploadDialogMounted.value = true
  uploadDialogVisible.value = true
}

function rowStatusBadge(row: MaterialItem) {
  return resolveMaterialStatusBadge(row, {
    isReparsing: reparsingIds.has(row.id),
    checkPendingPages: true,
    checkNonArchiveRaw: true,
  })
}

function onUploadOperationChange(opId: string, record: OperationRecordDetail | null): void {
  if (opId !== activeUploadOpId.value) syncedBatchKeys.clear()
  activeUploadOpId.value = opId
  activeUploadRecord.value = record
}

function onUploadFinished(): void {
  syncedBatchKeys.clear()
  void loadFolders()
  void load()
}

const revisionDrawer = reactive({ visible: false, material: null as MaterialItem | null })
function openRevisions(row: MaterialItem): void {
  revisionDrawer.material = materialCacheById.get(row.id) ?? row
  revisionDrawer.visible = true
}

const editDialog = reactive({ visible: false, source: null as MaterialItem | null })
function openEdit(row: MaterialItem): void {
  editDialog.source = materialCacheById.get(row.id) ?? row
  editDialog.visible = true
}

function onEditSaved(updated: MaterialItem): void {
  const prevFolder = editDialog.source?.folder_id || ''
  applyFreshMaterialToState(updated)
  syncMaterialSuggestionMembership(updated)
  const movedOutOfFolder =
    selectedFolderId.value !== ROOT_KEY && (updated.folder_id || '') !== prevFolder
  if (movedOutOfFolder || query.q.trim() || query.purpose || query.tag_id) {
    void load({ silent: true })
  }
}

const preview = reactive({
  visible: false,
  material: null as MaterialItem | null,
  refreshSeq: 0,
  resetPage: false,
})

function openExtractedText(row: MaterialItem): void {
  preview.material = materialCacheById.get(row.id) ?? row
  preview.visible = true
}

function triggerPreviewRefresh(resetPage: boolean): void {
  preview.resetPage = resetPage
  preview.refreshSeq += 1
}

// ---------------- Reparse & parse progress polling ----------------
const reparsingIds = reactive(new Map<string, string>())
const parseRecords = reactive(new Map<string, OperationRecordDetail>())
const disconnected = reactive(new Set<string>())
const reparseDiagnoses = reactive(new Map<string, ReparseZeroDiagnosis>())

function setConnection(id: string, offline: boolean): void {
  if (offline) disconnected.add(id)
  else disconnected.delete(id)
}

function parseId(row: MaterialItem): string {
  return reparsingIds.get(row.id) || row.parse_operation_id || ''
}

function isParsing(row: MaterialItem): boolean {
  return (
    !!row.parse_operation_id ||
    retrying.has(row.id) ||
    reparsingIds.has(row.id) ||
    resolveMaterialReadability(row).state === 'processing'
  )
}

function shouldShowDirectReparse(row: MaterialItem): boolean {
  return materialAnomalyTier(row) <= 3 || reparsingIds.has(row.id)
}

function parseRecord(row: MaterialItem): OperationRecordDetail | undefined {
  const id = parseId(row)
  if (id && id === activeUploadOpId.value) return activeUploadRecord.value ?? undefined
  return retrying.get(row.id)?.record ?? parseRecords.get(id)
}

async function onReparse(row: MaterialItem, page?: number): Promise<void> {
  if (isParsing(row)) return
  const epoch = accountEpoch
  reparsingIds.set(row.id, '')
  reparseDiagnoses.delete(row.id)
  let operationId = ''
  try {
    const res =
      page === undefined
        ? await reparseMaterial(row.id)
        : await retryMaterialPage(row.id, page, row.parse_version_id)
    if (epoch !== accountEpoch) return
    operationId = res.operation_id
    reparsingIds.set(row.id, operationId)
  } catch (e) {
    if (epoch !== accountEpoch) return
    reparsingIds.delete(row.id)
    ElMessage.error(errMsg(e, '提交重新解析失败'))
    return
  }
  ElMessage.info(page ? `已提交第 ${page} 页重新识读` : `「${row.name}」已提交重新解析`)
  let untrack: () => void = () => undefined
  const finish = (): void => {
    reparsingIds.delete(row.id)
    parseRecords.delete(operationId)
    disconnected.delete(operationId)
    untrack()
  }
  untrack = track(
    pollParse(
      operationId,
      async (detail) => {
        if (!isTerminalTaskStatus(detail.status)) {
          parseRecords.set(operationId, detail)
          return
        }
        finish()
        let updated: MaterialItem | null = null
        try {
          updated = await getMaterial(row.id)
        } catch {
          // Fallback to refreshed list item below
        }
        if (epoch !== accountEpoch) return false
        if (updated) {
          applyFreshMaterialToState(updated)
          syncMaterialSuggestionMembership(updated)
        }
        if (!updated || query.parse_status || query.readability || query.q.trim()) {
          await load({ silent: Boolean(updated) })
        }
        if (epoch !== accountEpoch) return false
        const fresh = updated ?? rows.value.find((r) => r.id === row.id) ?? row
        const rd = resolveMaterialReadability(fresh)

        if (page !== undefined) {
          if (detail.status !== 'completed') {
            ElMessage.warning(`第 ${page} 页重试失败，${detail.error_message || '请查看任务记录'}`)
          } else if (fresh.checkbox_review?.pending_pages?.includes(page)) {
            ElMessage.warning(`第 ${page} 页仍有复选框待核，请查看并确认`)
          } else {
            ElMessage.success(`第 ${page} 页已重新识读，可在查看文本中核对原文`)
          }
        } else if (detail.status !== 'completed' || fresh.parse_status === 'failed' || rd.state === 'unreadable') {
          const diag = formatReparseStillZeroDiagnosis(fresh, detail.error_message)
          reparseDiagnoses.set(row.id, diag)
          ElMessage.warning(`「${fresh.name}」${diag.title}：${diag.reason}`)
        } else if (rd.state === 'partial') {
          reparseDiagnoses.delete(row.id)
          ElMessage.warning(`「${fresh.name}」已完成重跑识读：${rd.summaryText}`)
        } else {
          reparseDiagnoses.delete(row.id)
          ElMessage.success(`「${fresh.name}」重新解析完成（${rd.summaryText}）`)
        }

        if (preview.visible && preview.material?.id === row.id) {
          preview.material = fresh
          triggerPreviewRefresh(true)
        }
        if (revisionDrawer.visible && revisionDrawer.material?.id === row.id) {
          revisionDrawer.material = fresh
        }
        return false
      },
      (offline) => setConnection(operationId, offline),
      (e) => {
        finish()
        ElMessage.error(errMsg(e, '查询解析进度失败'))
      },
    ),
  )
}

const blankReviewMaterial = ref<MaterialItem | null>(null)
const { reviewFile, retrying, retryIssues } = useCheckboxReview(onReviewChanged)

function onReviewChanged(updated: MaterialItem): void {
  reparseDiagnoses.delete(updated.id)
  applyFreshMaterialToState(updated)
  if (preview.visible && preview.material?.id === updated.id) {
    triggerPreviewRefresh(false)
  }
  if (query.readability || query.parse_status) void load({ silent: true })
}

// Refresh newly finished batch rows at most once per (operation, material, status)
function syncBatchRows(detail: OperationRecordDetail): void {
  const current = detail.parse_progress?.material_id
  const newlyFinished: string[] = []
  for (const file of detail.files ?? []) {
    if (!file.material_id || file.material_id === current) continue
    if (['queued', 'parsing'].includes(file.status)) continue
    const key = `${detail.id}:${file.material_id}:${file.status}`
    if (syncedBatchKeys.has(key)) continue
    if (rows.value.some((row) => row.id === file.material_id && row.parse_operation_id === detail.id)) {
      newlyFinished.push(key)
    }
  }
  if (newlyFinished.length && !loading.value) {
    for (const k of newlyFinished) syncedBatchKeys.add(k)
    void load({ silent: true })
  }
}

// Rejoin jobs started before a reload or in another tab.
const visibleParseIds = computed(() => {
  const visible = [...rows.value]
  if (preview.visible && preview.material) visible.push(preview.material)
  const tracked = new Set([
    activeUploadOpId.value,
    ...reparsingIds.values(),
    ...Array.from(retrying.values(), (s) => s.operation),
  ])
  return [
    ...new Set(
      visible.map((row) => row.parse_operation_id).filter((id): id is string => !!id && !tracked.has(id)),
    ),
  ].sort()
})

let visibleParseStops: Array<() => void> = []

function stopVisibleParsePollers(): void {
  for (const stop of visibleParseStops) {
    try {
      stop()
    } catch {
      // ignore
    }
  }
  visibleParseStops = []
}

watch(
  () => visibleParseIds.value.join(','),
  (_, __, onCleanup) => {
    const ids = visibleParseIds.value
    const epoch = accountEpoch
    const stops = ids.map((id) =>
      pollParse(
        id,
        async (detail) => {
          if (epoch !== accountEpoch) return false
          if (!isTerminalTaskStatus(detail.status)) {
            parseRecords.set(id, detail)
            syncBatchRows(detail)
            return
          }
          parseRecords.delete(id)
          const open = preview.visible && preview.material?.parse_operation_id === id ? preview.material : null
          await load({ silent: true })
          if (open && epoch === accountEpoch && preview.material === open) {
            const updated = await getMaterial(open.id)
            if (epoch !== accountEpoch || preview.material !== open) return false
            applyFreshMaterialToState(updated)
            triggerPreviewRefresh(false)
          }
          return false
        },
        (offline) => setConnection(id, offline),
        (error) => ElMessage.error(errMsg(error, '查询解析进度失败')),
      ),
    )
    visibleParseStops = stops
    onCleanup(() => {
      stops.forEach((stop) => stop())
      if (visibleParseStops === stops) visibleParseStops = []
      ids.forEach((id) => {
        parseRecords.delete(id)
        disconnected.delete(id)
      })
    })
  },
)

// ---------------- Account switch isolation & lifecycle ----------------
function teardownRuntimeState(): void {
  cancelFilterDebounce()
  blankReviewMaterial.value = null
  accountEpoch += 1
  accountEpochRef.value = accountEpoch
  listReqSeq += 1
  folderReqSeq += 1
  tagReqSeq += 1
  adoptReqSeq += 1
  stopActivePollers()
  stopVisibleParsePollers()
  materialCacheById.clear()
  parseRecords.clear()
  disconnected.clear()
  reparsingIds.clear()
  reparseDiagnoses.clear()
  syncedBatchKeys.clear()
}

watch(accountKey, (nextKey, prevKey) => {
  if (nextKey === prevKey) return
  teardownRuntimeState()
  loading.value = false
  folderLoading.value = false
  folderTreeReady.value = false
  tagsLoaded.value = false
  clearSelection()
  rows.value = []
  anomalyFirstSort.value = true
  total.value = 0
  folders.value = []
  tags.value = []
  selectedFolderId.value = ROOT_KEY
  scopeSuggestionIds.value = []
  serverProvidedSuggestionIds.value = false
  scopeSuggestionReady.value = false
  committedFilterSignature.value = ''
  lastSubmittedFilterSignature.value = ''
  adoptingIds.clear()
  batchAdopting.value = false
  lastFailedAdopt.value = null
  activeUploadOpId.value = ''
  activeUploadRecord.value = null
  Object.assign(query, { q: '', purpose: '', tag_id: '', parse_status: '', readability: '', archive_name: '', page: 1 })
  dateRange.value = null
  uploadDialogVisible.value = false
  uploadDialogMounted.value = false
  batchDialog.visible = false
  editDialog.visible = false
  editDialog.source = null
  preview.visible = false
  preview.material = null
  revisionDrawer.visible = false
  revisionDrawer.material = null

  if (authStore.isAuthenticated) {
    void loadFolders()
    void loadTags()
    void load()
  }
})

onMounted(() => {
  void loadFolders()
  void loadTags()
  void load()
})

onUnmounted(() => {
  teardownRuntimeState()
})
</script>

<style scoped>
.materials-page { gap: 14px; }
.materials-header { padding-bottom: 2px; }
.materials-layout { display: grid; grid-template-columns: 232px minmax(0, 1fr); gap: 14px; align-items: start; }

/* ---------------- Main workspace & progressive filters ---------------- */
.materials-main { min-width: 0; padding: 14px 16px; border-color: var(--border-light, #d8dce3); }
.filter-section { display: flex; flex-direction: column; gap: 8px; margin-bottom: 10px; container-type: inline-size; }
.materials-filters-primary {
  display: grid;
  grid-template-columns: minmax(150px, 1.8fr) minmax(94px, 1fr) minmax(98px, 0.9fr) minmax(110px, 1fr) auto;
  align-items: center;
  margin-bottom: 0;
  gap: 8px;
}
.materials-filters-primary > .filter-control { width: 100%; min-width: 0; }

@container (max-width: 760px) {
  .materials-filters-primary { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .materials-filters-primary .is-keyword { grid-column: 1 / 3; }
  .materials-filters-primary .filter-actions { grid-row: 1; grid-column: 3; }
}
@container (min-width: 550px) and (max-width: 760px) {
  .materials-filters-primary { grid-template-columns: 1fr 1fr minmax(200px, 1fr); }
}
@container (max-width: 549px) {
  .materials-filters-primary { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .materials-filters-primary .is-keyword { grid-column: auto; }
  .materials-filters-primary .filter-actions { grid-row: auto; grid-column: 1 / -1; }
}

.materials-filters-secondary {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 12px;
  background: var(--bg-subtle, #f0f2f5);
  border: 1px solid var(--border-light, #d8dce3);
  border-radius: var(--radius-sm, 4px);
}
.filter-control.is-tag { width: 168px; }
.filter-control.is-archive { width: 184px; }
.filter-control.is-daterange { width: 340px; }
.filter-actions { display: inline-flex; align-items: center; gap: 6px; justify-content: flex-end; }
.filter-actions .el-button { padding-inline: 10px; }
.filter-actions [data-filter-reset-btn] { padding-inline: 6px; color: var(--text-muted); }
.filter-actions .el-button + .el-button { margin-left: 0; }

/* ---------------- Scope summary & batch bar ---------------- */
.batch-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  min-height: 34px;
  margin: 0 0 10px;
  padding: 5px 8px;
  border: 1px solid transparent;
  border-radius: var(--radius-sm, 4px);
  transition: background-color 0.14s ease, border-color 0.14s ease, padding 0.14s ease;
}
.batch-bar.has-adopt-action { background: var(--bg-subtle, #f0f2f5); border-color: var(--border-light, #d8dce3); }
.batch-bar.is-selecting {
  padding: 7px 10px;
  background: var(--brand-primary-soft, #ebf0fa);
  border-color: var(--brand-primary-border, #bac8e8);
}
.batch-telemetry {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  min-width: 0;
  flex: 1 1 auto;
  font-size: 12.5px;
  color: var(--text-muted, #646973);
}
.batch-telemetry strong { color: var(--text-primary, #18181b); font-weight: 600; }
.scope-folder-wrap { display: inline-flex; align-items: center; max-width: 360px; min-width: 0; }
.scope-folder-wrap strong,
.active-filter-chip-text,
.name-main,
.name-sub,
.readability-reason-sub,
.suggestion-hint-text,
.upload-actor-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.scope-total-wrap { white-space: nowrap; }
.active-filter-chip { max-width: 240px; padding-right: 4px; }
.batch-selected-count,
.batch-selected-count strong { color: var(--brand-primary, #284b9a); }

.telemetry-quick-filter {
  appearance: none;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 1px 7px;
  border-radius: var(--radius-sm, 4px);
  font-size: 12px;
  font-weight: 600;
  cursor: pointer;
  transition: filter 0.14s ease;
}
.telemetry-quick-filter.is-danger {
  color: var(--status-fail, #b42b25);
  background: var(--status-fail-bg, #fceceb);
  border: 1px solid var(--status-fail-bd, #f0c0bd);
}
.telemetry-quick-filter.is-warning {
  color: var(--status-missing, #925210);
  background: var(--status-missing-bg, #fdf4e6);
  border: 1px solid var(--status-missing-bd, #ebd1a7);
}
.telemetry-quick-filter:hover { filter: brightness(0.97); }
.pill-clear-btn {
  appearance: none;
  background: transparent;
  border: 0;
  color: inherit;
  font-size: 13px;
  font-weight: 700;
  line-height: 1;
  padding: 0 3px;
  cursor: pointer;
  flex-shrink: 0;
}

.toolbar-right-cluster,
.batch-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; flex-shrink: 0; }
.toolbar-right-cluster { gap: 8px; }
.batch-actions .el-button + .el-button,
.adopt-error-actions .el-button + .el-button { margin-left: 0; }
.batch-adopt-btn { font-weight: 600; }

.anomaly-sort-cluster { display: inline-flex; align-items: center; gap: 6px; }
.anomaly-count-pill {
  display: inline-flex;
  align-items: center;
  padding: 2px 7px;
  border-radius: var(--radius-sm, 4px);
  border: 1px solid var(--border-light, #d8dce3);
  background: var(--bg-subtle, #f0f2f5);
  color: var(--text-muted, #646973);
  font-size: 12px;
  line-height: 1.45;
  white-space: nowrap;
}
.anomaly-count-pill.has-anomaly {
  color: var(--status-missing, #925210);
  background: var(--status-missing-bg, #fdf4e6);
  border-color: var(--status-missing-bd, #ebd1a7);
  font-weight: 600;
}
.anomaly-sort-switch {
  appearance: none;
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: var(--radius-sm, 4px);
  border: 1px solid var(--border-light, #d8dce3);
  background: var(--bg-surface, #ffffff);
  font: inherit;
  font-size: 12px;
  line-height: 1.45;
  color: var(--text-muted, #646973);
  cursor: pointer;
  white-space: nowrap;
  transition: border-color 0.14s ease, background-color 0.14s ease;
}
.anomaly-sort-switch:hover { border-color: var(--brand-primary-border, #bac8e8); }
.sort-mode-opt.is-on { color: var(--brand-primary, #284b9a); font-weight: 600; }
.sort-mode-sep { color: var(--border-strong, #b8bfc9); }

/* ---------------- Inline adopt error banner ---------------- */
.adopt-error-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 12px;
  margin: 0 0 10px;
  padding: 8px 12px;
  border-radius: var(--radius-sm, 4px);
  background: var(--status-fail-bg, #fceceb);
  border: 1px solid var(--status-fail-bd, #f0c0bd);
  color: var(--text-primary, #18181b);
  font-size: 12.5px;
}
.adopt-error-main { display: flex; align-items: center; gap: 6px; min-width: 0; flex: 1 1 280px; }
.adopt-error-icon { color: var(--status-fail, #b42b25); font-size: 15px; flex-shrink: 0; }
.adopt-error-text { color: var(--status-fail, #b42b25); font-weight: 500; line-height: 1.45; word-break: break-word; }
.adopt-error-actions { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 6px; flex-shrink: 0; }
.adopt-error-dismiss {
  appearance: none;
  background: transparent;
  border: 0;
  padding: 2px 6px;
  font-size: 12px;
  color: var(--text-muted, #646973);
  cursor: pointer;
  border-radius: var(--radius-sm, 4px);
}
.adopt-error-dismiss:hover { color: var(--text-primary, #18181b); text-decoration: underline; }

/* ---------------- Table cells ---------------- */
.name-cell { display: flex; flex-direction: column; gap: 3px; min-width: 0; }
.name-row { display: flex; align-items: center; gap: 6px; min-width: 0; }
.name-main { font-weight: 600; color: var(--text-primary, #18181b); }
.revision-link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 0 5px;
  height: 20px;
  font-size: 11px;
  font-weight: 600;
  color: var(--text-secondary, #3f3f46);
  background: var(--bg-subtle, #f0f2f5);
  border: 1px solid var(--border-light, #d8dce3);
  border-radius: var(--radius-sm, 4px);
  cursor: pointer;
  flex-shrink: 0;
  transition: border-color 0.14s ease, color 0.14s ease;
}
.revision-link:hover { color: var(--brand-primary, #284b9a); border-color: var(--brand-primary-border, #bac8e8); }

.name-meta-subline { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 6px; font-size: 12px; line-height: 1.35; }
.purpose-tags-cell { display: flex; flex-direction: column; align-items: flex-start; gap: 4px; min-width: 0; }
.name-sub { display: inline-flex; align-items: center; gap: 4px; font-size: 11.5px; color: var(--text-muted, #646973); }
.readability-reason-sub { font-size: 11.5px; color: var(--status-missing, #925210); }
.confirmed-page-note,
.manual-review-pages { display: flex; align-items: center; gap: 5px; font-size: 12px; line-height: 18px; }
.confirmed-page-note { color: var(--text-muted, #646973); }
.manual-review-pages { color: var(--status-missing, #925210); }

.suggestion-inline { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 8px; margin-top: 2px; font-size: 12px; line-height: 1.4; }
.suggestion-hint { display: inline-flex; align-items: center; gap: 4px; color: var(--status-missing, #925210); min-width: 0; }
.adopt-link-btn { font-size: 12px; font-weight: 600; color: var(--brand-primary, #284b9a); padding: 0; height: auto; }

.reparse-diag-box {
  margin-top: 4px;
  padding: 7px 10px;
  border-radius: var(--radius-sm, 4px);
  background: var(--status-fail-bg, #fceceb);
  border: 1px solid var(--status-fail-bd, #f0c0bd);
  font-size: 12px;
  line-height: 1.55;
  color: var(--text-secondary, #3f3f46);
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.reparse-diag-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.reparse-diag-title { display: inline-flex; align-items: center; gap: 4px; font-weight: 600; color: var(--status-fail, #b42b25); }
.reparse-diag-close {
  appearance: none;
  background: transparent;
  border: 0;
  padding: 0 2px;
  font-size: 11.5px;
  color: var(--text-muted, #646973);
  cursor: pointer;
}
.reparse-diag-close:hover { color: var(--text-primary, #18181b); text-decoration: underline; }
.reparse-diag-line strong { color: var(--text-primary, #18181b); }

.metrics-unreadable { color: var(--status-fail, #b42b25); font-weight: 600; font-size: 12px; }
.purpose-text {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 13px;
  color: var(--text-secondary, #3f3f46);
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.purpose-text.is-contract { color: var(--brand-primary, #284b9a); font-weight: 600; }
.purpose-text.is-empty { color: var(--text-muted, #646973); }
.tag-chips { display: flex; flex-wrap: wrap; gap: 4px; }
.warning-tip { max-width: 360px; line-height: 1.6; }
.meta-size { color: var(--text-primary, #18181b); font-weight: 500; }
.timestamp-text { font-size: 12px; color: var(--text-secondary, #3f3f46); }
.upload-actor-text { font-size: 12.5px; font-weight: 500; color: var(--text-primary, #18181b); }
.upload-time-sub { font-size: 11.5px; color: var(--text-muted, #646973); }

.row-actions { display: flex; align-items: center; gap: 3px; white-space: nowrap; }
.row-actions :deep(.el-button.is-link) { padding: 3px 4px; font-size: 12.5px; margin-left: 0; }
.row-icon-button {
  display: inline-grid;
  place-items: center;
  width: 26px;
  height: 26px;
  padding: 0;
  border: 0;
  border-radius: 4px;
  background: transparent;
  color: var(--text-muted, #646973);
  font-size: 15px;
  cursor: pointer;
}
.row-icon-button:hover,
.row-icon-button:focus-visible { background: var(--bg-subtle, #f0f2f5); color: var(--brand-primary, #284b9a); }
.row-icon-button:focus-visible { outline: 2px solid currentColor; outline-offset: -2px; }

/* ---------------- Forced colors & responsive ---------------- */
@media (forced-colors: active) {
  .revision-link,
  .telemetry-quick-filter,
  .reparse-diag-box,
  .adopt-error-banner,
  .batch-bar.has-adopt-action,
  .batch-bar.is-selecting { border: 1px solid CanvasText; }
}

@media (max-width: 1380px) and (min-width: 961px) {
  .materials-layout { grid-template-columns: 202px minmax(0, 1fr); gap: 12px; }
  .materials-main { padding: 12px 14px; }
}

@media (max-width: 960px) {
  .materials-layout { grid-template-columns: 1fr; }
  .materials-main { padding: 14px; }
  .materials-filters-secondary { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .filter-control.is-keyword,
  .filter-control.is-purpose,
  .filter-control.is-status,
  .filter-control.is-readability,
  .filter-control.is-tag,
  .filter-control.is-archive { width: 100%; }
  .filter-control.is-daterange { grid-column: 1 / -1; width: 100%; }
  .batch-bar.is-selecting { flex-direction: column; align-items: stretch; }
  .batch-actions { width: 100%; }
}

@media (max-width: 600px) {
  .materials-filters-secondary { grid-template-columns: 1fr; }
}
</style>
