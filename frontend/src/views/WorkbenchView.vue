<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Calendar, CircleCheck, Document, FolderOpened, Plus, Refresh } from '@element-plus/icons-vue'
import { getWorkbench, type Workbench, type WorkbenchItem, type WorkbenchProject } from '@/api/workbench'
import ListPagination from '@/components/ListPagination.vue'
import { useAuthStore } from '@/stores/auth'
import { getApprovalStatusMeta } from '@/utils/approval'
import { formatDateTime, TASK_STATUS_META } from '@/utils/format'
import { useListPage } from '@/utils/listPagination'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const data = ref<Workbench>()
const busy = ref(false)
const error = ref('')
const sections = [
  { key: 'todos', label: '待我处理', icon: Calendar },
  { key: 'submissions', label: '我发起的', icon: Document },
  { key: 'projects', label: '我的项目', icon: FolderOpened },
] as const
type Section = typeof sections[number]['key']
const section = computed<Section>(() => sections.find((s) => s.key === route.query.section)?.key ?? 'todos')
const project = computed(() => data.value?.projects.find((p) => p.id === route.query.project))
const description = computed(() => {
  if (auth.user?.role === 'manager') return '确认合同规则，签批分配给你的审核报告。'
  if (auth.user?.role === 'admin') return '处理待指派的审批，跟进自己发起的事项。'
  return '查看自己发起的审核进度，处理退回整改。'
})
const kindLabels = { approval: '报告审批', contract: '合同规则', audit: '材料审核', document: '文档审核' }
const actionLabels = { confirm: '确认规则', decide: '签批报告', rectify: '查看整改意见', assign: '指派经理' }
const viewLabels = { approval: '查看审批', contract: '查看草稿', audit: '查看报告', document: '查看记录' }
const contractStatus: Record<string, string> = { review: '待经理确认', confirmed: '已确认', comparing: '正在比对' }

const filteredTodos = computed(() =>
  (data.value?.todos ?? []).filter((r) => !project.value || r.project_id === project.value.id),
)
// The API sorts by latest activity. Only fold older unsuccessful attempts.
// Each independent approval and every actionable item stays visible.
const progress = computed(() => {
  const latest = new Map<string, string>()
  const attempts = new Map<string, WorkbenchItem[]>()
  const rows = (data.value?.submissions ?? []).filter((row) => {
    if (project.value && row.project_id !== project.value.id) return false
    if (!row.document_id) return true
    const key = row.project_id + ':' + row.document_id
    const parent = latest.get(key)
    if (!parent) latest.set(key, row.id)
    if (!parent || row.kind !== 'document' || !['failed', 'cancelled', 'interrupted'].includes(row.status)) return true
    if (!attempts.has(parent)) attempts.set(parent, [])
    attempts.get(parent)!.push(row)
    return false
  })
  return { rows, attempts }
})
const filteredSubmissions = computed(() => progress.value.rows)
const recentProgressRows = computed(() => filteredSubmissions.value.slice(0, 6))

const items = computed(() =>
  section.value === 'submissions' ? filteredSubmissions.value : filteredTodos.value,
)
const pager = useListPage(() => items.value, [section, () => project.value?.id])

function sectionCount(key: Section) {
  const result = data.value
  if (!result) return 0
  if (key === 'submissions') return filteredSubmissions.value.length
  if (key === 'projects' || !project.value) return result[key].length
  const id = project.value.id
  return result[key].filter((item) => item.project_id === id).length
}
const projectPager = useListPage(() => data.value?.projects ?? [])
const todoCounts = computed(() => {
  const counts = new Map<string, number>()
  for (const row of data.value?.todos ?? []) counts.set(row.project_id, (counts.get(row.project_id) ?? 0) + 1)
  return counts
})
function openSection(next: Section, projectId = '') {
  void router.push({
    path: '/workbench',
    query: {
      section: next === 'todos' ? undefined : next,
      project: next === 'projects' ? undefined : projectId || undefined,
    },
  })
}
function openProject(p: WorkbenchProject) {
  openSection(todoCounts.value.has(p.id) ? 'todos' : 'submissions', p.id)
}
function destination(row: WorkbenchItem) {
  switch (row.kind) {
    case 'approval': return { name: 'approval-detail', params: { id: row.id } }
    case 'audit': return { name: 'audit-report', params: { id: row.id } }
    case 'document': return { name: 'records', query: { record_id: row.id } }
    case 'contract': return { name: 'contract-rules', query: { id: row.id } }
  }
}
function statusLabel(row: WorkbenchItem) {
  if (row.kind === 'approval') return getApprovalStatusMeta(row).shortLabel
  if (row.kind === 'contract' && contractStatus[row.status]) return contractStatus[row.status]
  return TASK_STATUS_META[row.status]?.label || row.status
}
function statusChipClass(row: WorkbenchItem, isTodo: boolean): string {
  if (row.kind === 'approval') return getApprovalStatusMeta(row).chipClass
  if (row.kind === 'contract') {
    if (row.status === 'confirmed') return 'is-pass'
    if (row.status === 'review' || row.status === 'comparing') return 'is-brand'
    if (row.status === 'failed' || row.status === 'interrupted') return 'is-fail'
    return isTodo ? 'is-brand' : 'is-neutral'
  }
  if (row.status === 'failed' || row.status === 'interrupted') return 'is-fail'
  if (row.status === 'partial_success') return 'is-missing'
  if (row.status === 'running') return 'is-brand'
  if (row.status === 'queued') return 'is-incomplete'
  return isTodo ? 'is-brand' : 'is-neutral'
}
async function load() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    data.value = await getWorkbench()
  } catch (e) {
    error.value = e instanceof Error ? e.message : '工作台加载失败，请重试'
  } finally {
    busy.value = false
  }
}
onMounted(load)
</script>

<template>
  <div class="page-container" data-workbench>
    <header class="page-header">
      <div class="page-header-left">
        <h1>我的工作台</h1>
        <p>{{ description }}</p>
      </div>
      <div class="page-header-actions">
        <el-button :icon="Refresh" :loading="busy" @click="load">刷新</el-button>
        <el-button type="primary" :icon="Plus" @click="router.push('/audits/new')">发起审核</el-button>
      </div>
    </header>

    <div v-if="error" class="surface-card load-error" role="alert">
      <span>{{ error }}</span><el-button @click="load">重试</el-button>
    </div>
    <section v-else-if="data" :aria-busy="busy">
      <nav class="section-switcher" aria-label="工作台视图">
        <button
          v-for="s in sections"
          :key="s.key"
          type="button"
          class="section-button"
          :aria-pressed="section === s.key"
          @click="openSection(s.key, project?.id)"
        >
          <el-icon aria-hidden="true"><component :is="s.icon" /></el-icon>
          <span>{{ s.label }}</span><strong>{{ sectionCount(s.key) }}</strong>
        </button>
      </nav>
      <div class="surface-card list-panel">
        <template v-if="section === 'projects'">
          <table aria-label="我的项目">
            <thead>
              <tr>
                <th>项目名称</th>
                <th>与我的关系</th>
                <th>我的待办</th>
                <th>操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="p in projectPager.rows" :key="p.id">
                <td class="item-title">{{ p.name }}</td>
                <td>{{ p.relation }}</td>
                <td class="tabular-nums">{{ todoCounts.get(p.id) ?? 0 }} 项</td>
                <td>
                  <div class="project-row-actions">
                    <button class="action" type="button" @click="openProject(p)">查看事项</button>
                    <router-link
                      class="action"
                      :to="{ path: '/audits/new', query: { project_id: p.id } }"
                      :data-workbench-project-batch="p.id"
                    >
                      批量审核
                    </router-link>
                    <router-link
                      class="action"
                      :to="{ path: '/document-center/documents', query: { project_id: p.id } }"
                      :data-workbench-project-doc="p.id"
                    >
                      单文档审核
                    </router-link>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
          <p v-if="!projectPager.total" class="empty">暂无与你关联的项目。</p>
          <ListPagination
            v-model:page="projectPager.page"
            v-model:size="projectPager.size"
            :total="projectPager.total"
          />
        </template>

        <template v-else>
          <div v-if="project" class="project-filter">
            <span class="project-filter-title">当前项目 <b>{{ project.name }}</b></span>
            <div class="project-filter-actions">
              <router-link
                class="project-launch-pill"
                :to="{ path: '/audits/new', query: { project_id: project.id } }"
                data-filter-project-batch
              >
                批量审核
              </router-link>
              <router-link
                class="project-launch-pill"
                :to="{ path: '/document-center/documents', query: { project_id: project.id } }"
                data-filter-project-doc
              >
                单文档审核
              </router-link>
              <button type="button" class="action" @click="openSection(section)">
                查看全部项目事项
              </button>
            </div>
          </div>

          <template v-if="pager.total > 0">
            <table :aria-label="section === 'todos' ? '待我处理' : '我发起的'">
              <thead>
                <tr>
                  <th>事项</th>
                  <th>所属项目</th>
                  <th>状态</th>
                  <th>更新时间</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="row in pager.rows" :key="row.kind + row.id">
                  <td>
                    <div class="item-title">{{ row.title }}</div>
                    <details v-if="section === 'submissions' && progress.attempts.has(row.id)" class="past-attempts">
                      <summary>早期未完成记录（{{ progress.attempts.get(row.id)?.length }}）</summary>
                      <router-link v-for="item in progress.attempts.get(row.id)" :key="item.id" :to="destination(item)">
                        {{ formatDateTime(item.updated_at) }} · {{ statusLabel(item) }}
                      </router-link>
                    </details>
                    <div class="item-submeta">
                      <span>
                        {{ kindLabels[row.kind] }}<template v-if="row.kind === 'contract' && row.clause_count != null"> · {{ row.clause_count }} 条规则候选</template>
                      </span>
                      <span
                        v-if="row.submitter_name?.trim()"
                        class="item-submitter"
                        data-workbench-submitter
                      >
                        提交人：{{ row.submitter_name.trim() }}
                      </span>
                    </div>
                    <div
                      v-if="row.return_note?.trim()"
                      class="item-return-note"
                      :title="row.return_note.trim()"
                      data-workbench-return-note
                    >
                      退回要求：{{ row.return_note.trim() }}
                    </div>
                  </td>
                  <td>{{ row.project_name || '未关联项目' }}</td>
                  <td>
                    <span class="swiss-chip" :class="statusChipClass(row, section === 'todos')">
                      {{ statusLabel(row) }}
                    </span>
                  </td>
                  <td class="time tabular-nums">{{ formatDateTime(row.updated_at) }}</td>
                  <td>
                    <router-link class="action" :to="destination(row)">
                      {{ section === 'todos' && row.action ? actionLabels[row.action] : viewLabels[row.kind] }}
                    </router-link>
                  </td>
                </tr>
              </tbody>
            </table>
            <ListPagination
              v-model:page="pager.page"
              v-model:size="pager.size"
              :total="pager.total"
            />
          </template>

          <template v-else-if="section === 'todos'">
            <div class="todos-calm-notice" data-workbench-no-todos>
              <el-icon class="calm-notice-icon" aria-hidden="true"><CircleCheck /></el-icon>
              <span>{{ project ? '当前项目没有待我处理的事项。' : '当前没有待我处理的事项。' }}</span>
              <span v-if="!recentProgressRows.length" class="calm-notice-sub">
                可点击右上角发起新审核，或切换项目发起批量审核 / 单文档审核。
              </span>
            </div>

            <div
              v-if="recentProgressRows.length"
              class="recent-progress-panel"
              data-workbench-recent-progress
            >
              <div class="recent-progress-head">
                <div class="recent-progress-title-group">
                  <h2 class="recent-progress-title">最近进展</h2>
                  <span class="recent-progress-badge tabular-nums">
                    最新 {{ recentProgressRows.length }} 条
                  </span>
                </div>
                <button
                  type="button"
                  class="action recent-view-all-btn"
                  data-workbench-view-all-submissions
                  @click="openSection('submissions', project?.id)"
                >
                  查看全部我发起的（{{ filteredSubmissions.length }}）
                </button>
              </div>

              <table aria-label="最近进展">
                <thead>
                  <tr>
                    <th>事项</th>
                    <th>所属项目</th>
                    <th>状态</th>
                    <th>更新时间</th>
                    <th>操作</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="row in recentProgressRows" :key="'recent-' + row.kind + row.id">
                    <td>
                      <div class="item-title">{{ row.title }}</div>
                      <div class="item-submeta">
                        <span>
                          {{ kindLabels[row.kind] }}<template v-if="row.kind === 'contract' && row.clause_count != null"> · {{ row.clause_count }} 条规则候选</template>
                        </span>
                        <span
                          v-if="row.submitter_name?.trim()"
                          class="item-submitter"
                          data-workbench-submitter
                        >
                          提交人：{{ row.submitter_name.trim() }}
                        </span>
                      </div>
                      <div
                        v-if="row.return_note?.trim()"
                        class="item-return-note"
                        :title="row.return_note.trim()"
                        data-workbench-return-note
                      >
                        退回要求：{{ row.return_note.trim() }}
                      </div>
                    </td>
                    <td>{{ row.project_name || '未关联项目' }}</td>
                    <td>
                      <span class="swiss-chip" :class="statusChipClass(row, false)">
                        {{ statusLabel(row) }}
                      </span>
                    </td>
                    <td class="time tabular-nums">{{ formatDateTime(row.updated_at) }}</td>
                    <td>
                      <router-link class="action" :to="destination(row)">
                        {{ viewLabels[row.kind] }}
                      </router-link>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </template>

          <div v-else class="empty">
            <p>暂无你发起的事项。</p>
          </div>
        </template>
      </div>
    </section>
    <div v-else class="surface-card empty" role="status">正在加载工作台…</div>
  </div>
</template>

<style scoped>
.past-attempts { margin-top: 4px; font-size: 12px; }
.past-attempts summary { cursor: pointer; color: var(--text-secondary); }
.past-attempts a { display: block; padding-top: 4px; color: var(--brand-primary); }
.section-switcher {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin-bottom: 16px;
}
.section-button {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 16px 18px;
  color: var(--text-secondary);
  background: var(--bg-surface);
  border: 1px solid var(--border-light);
  border-radius: var(--radius-md);
  cursor: pointer;
  font: inherit;
}
.section-button:hover {
  border-color: var(--brand-primary-border);
}
.section-button[aria-pressed='true'] {
  color: var(--brand-primary);
  border-color: var(--brand-primary);
  background: var(--brand-primary-soft);
}
.section-button strong {
  margin-left: auto;
  font-size: 23px;
  font-variant-numeric: tabular-nums;
}
.list-panel {
  overflow-x: auto;
}
table {
  border-collapse: collapse;
  width: 100%;
  font-size: 13px;
  text-align: left;
}
th,
td {
  padding: 12px;
  border-bottom: 1px solid var(--border-light);
  vertical-align: middle;
}
th {
  background: var(--table-head-bg);
  color: var(--text-secondary);
  white-space: nowrap;
  font-weight: 600;
}
td:first-child {
  width: 38%;
  overflow-wrap: anywhere;
}
td:last-child,
.time {
  white-space: nowrap;
}
tbody tr:hover {
  background: var(--table-row-hover);
}
.item-title {
  font-weight: 600;
  line-height: 1.5;
  color: var(--text-primary);
}
.item-submeta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 10px;
  margin-top: 2px;
  font-size: 12px;
  color: var(--text-muted);
}
.item-submitter {
  color: var(--text-secondary);
  font-weight: 500;
}
.item-return-note {
  margin-top: 5px;
  padding: 4px 8px;
  border-radius: 3px;
  border: 1px solid var(--status-fail-bd, #f0c0bd);
  border-left: 3px solid var(--status-fail, #b42b25);
  background: var(--status-fail-bg, #fceceb);
  color: var(--status-fail, #b42b25);
  font-size: 12px;
  line-height: 1.45;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
small,
.time,
.empty {
  color: var(--text-muted);
}
.action {
  font: inherit;
  border: 0;
  padding: 0;
  background: none;
  color: var(--brand-primary);
  text-decoration: none;
  cursor: pointer;
  font-weight: 500;
}
.action:hover {
  text-decoration: underline;
}
.project-row-actions {
  display: inline-flex;
  align-items: center;
  gap: 14px;
  white-space: nowrap;
}
.empty {
  padding: 25px 8px;
  text-align: center;
}
.project-filter,
.load-error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.project-filter {
  font-size: 13px;
  margin-bottom: 12px;
  padding: 8px 12px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--brand-primary-border);
  background: var(--brand-primary-soft);
}
.project-filter-title {
  color: var(--text-primary);
}
.project-filter-actions {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}
.project-launch-pill {
  display: inline-flex;
  align-items: center;
  padding: 3px 9px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--brand-primary-border);
  background: var(--bg-surface);
  color: var(--brand-primary);
  font-size: 12.5px;
  font-weight: 600;
  text-decoration: none;
  white-space: nowrap;
}
.project-launch-pill:hover {
  border-color: var(--brand-primary);
  color: var(--brand-primary-hover);
}
.todos-calm-notice {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  padding: 10px 14px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border-light);
  background: var(--bg-subtle);
  color: var(--text-secondary);
  font-size: 13px;
}
.calm-notice-icon {
  color: var(--status-pass);
  font-size: 15px;
  flex-shrink: 0;
}
.calm-notice-sub {
  color: var(--text-muted);
  font-size: 12.5px;
}
.recent-progress-panel {
  margin-top: 14px;
}
.recent-progress-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}
.recent-progress-title-group {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}
.recent-progress-title {
  margin: 0;
  font-size: 14.5px;
  font-weight: 600;
  color: var(--text-primary);
}
.recent-progress-badge {
  display: inline-flex;
  align-items: center;
  padding: 1px 7px;
  border-radius: 3px;
  border: 1px solid var(--border-light);
  background: var(--bg-subtle);
  color: var(--text-muted);
  font-size: 11.5px;
  font-weight: 500;
}
.recent-view-all-btn {
  font-size: 12.5px;
  font-weight: 600;
}
</style>
