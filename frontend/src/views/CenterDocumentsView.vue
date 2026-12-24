<script setup lang="ts">
import ListPagination from '@/components/ListPagination.vue'
import { DEFAULT_LIST_PAGE_SIZE } from '@/utils/listPagination'
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  centerGet,
  centerWrite,
  allProjects,
  conclusions,
  statuses,
  type Project,
  type CenterDocument,
} from '@/api/documentCenter'
import { fetchAllPages, showErrorToast, type PaginatedData } from '@/api/http'
import { listApprovalProjects, listApprovals } from '@/api/approvals'
import type { ApprovalProjectItem, ApprovalSummary, MaterialItem } from '@/api/types'
import {
  buildLatestApprovalBySourceMap,
  getApprovalStatusMeta,
  type ApprovalBadgeMeta,
} from '@/utils/approval'
import DocumentWorkbench from '@/components/document-center/DocumentWorkbench.vue'
import '@/styles/document-center.css'

const route = useRoute(),
  router = useRouter()
const projects = ref<Project[]>([]),
  rows = ref<CenterDocument[]>([]),
  approvals = ref<ApprovalSummary[]>([]),
  page = ref(1),
  pageSize = ref(DEFAULT_LIST_PAGE_SIZE),
  total = ref(0)
const docApprovalMap = computed(() =>
  buildLatestApprovalBySourceMap(approvals.value, 'document'),
)
const query = ref(''),
  project = ref(''),
  status = ref(''),
  conclusion = ref('')
const filters = ref({ q: '', project_id: '', status: '', conclusion: '' })
const current = computed({
  get: () => (typeof route.query.document_id === 'string' ? route.query.document_id : ''),
  set: (id: string) => {
    void router.replace({ query: {
      ...route.query, document_id: id || undefined, review_id: undefined, supersedes_id: undefined,
    } })
  },
})
const dialog = ref<'' | 'upload' | 'link'>(''),
  targetProject = ref(''),
  source = ref(''),
  file = ref<File>()
const library = ref<MaterialItem[]>([]),
  saving = ref(false),
  loading = ref(false)
let listSeq = 0
const approvalUnavailable = ref(false)

function rowApproval(row: CenterDocument): ApprovalSummary | undefined {
  return row.latest_review_id ? docApprovalMap.value.get(row.latest_review_id) : undefined
}
function rowApprovalMeta(row: CenterDocument): ApprovalBadgeMeta {
  return getApprovalStatusMeta(rowApproval(row), { taskStatus: row.status, hasApproval: row.has_approval, unavailable: approvalUnavailable.value })
}
function aiStatusChipClass(s: string): string {
  if (s === 'running') return 'is-brand'
  if (s === 'failed' || s === 'interrupted') return 'is-fail'
  if (s === 'queued' || s === 'pending') return 'is-incomplete'
  return 'is-neutral'
}
function aiConclusionChipClass(c: string): string {
  if (c === 'pass') return 'is-brand'
  if (c === 'fail') return 'is-fail'
  if (c === 'review') return 'is-doubt'
  return 'is-neutral'
}
function openApproval(approvalId: string) {
  if (!approvalId) return
  void router.push(`/approvals/${encodeURIComponent(approvalId)}`)
}
async function load(p = page.value, size = pageSize.value) {
  const seq = ++listSeq
  loading.value = true
  try {
    const [res, approvalItems] = await Promise.all([
      centerGet<PaginatedData<CenterDocument>>('/documents', {
        page: p,
        page_size: size,
        ...filters.value,
      }),
      listApprovals().catch(() => null),
    ])
    if (seq === listSeq) {
      rows.value = res.items
      total.value = res.total
      page.value = p
      pageSize.value = size
      approvalUnavailable.value = approvalItems === null
      approvals.value = approvalItems ?? []
    }
  } catch (e) {
    showErrorToast(e)
  } finally {
    if (seq === listSeq) loading.value = false
  }
}
function applyFilter() {
  filters.value = { q: query.value.trim(), project_id: project.value, status: status.value, conclusion: conclusion.value }
  if ((route.query.project_id ?? '') !== project.value) {
    void router.replace({ query: { ...route.query, project_id: project.value || undefined } })
  } else void load(1)
}
async function add(mode: 'upload' | 'link') {
  targetProject.value = project.value === 'unassigned' ? '' : project.value
  source.value = ''
  file.value = undefined
  dialog.value = mode
  if (mode === 'link') {
    try {
      library.value = (await fetchAllPages<MaterialItem>('/api/materials')).filter((m) =>
        /\.(docx|pdf|txt|md)$/i.test(m.name),
      )
    } catch (e) {
      showErrorToast(e)
    }
  }
}
async function save() {
  if (saving.value) return
  saving.value = true
  try {
    let result: CenterDocument
    if (dialog.value === 'upload' && file.value) {
      const data = new FormData()
      data.append('file', file.value)
      data.append('project_id', targetProject.value)
      result = await centerWrite('/documents', 'POST', data)
    } else if (dialog.value === 'link' && source.value) {
      result = await centerWrite('/documents/link', 'POST', {
        material_id: source.value,
        project_id: targetProject.value,
      })
    } else return
    dialog.value = ''
    await load(1)
    current.value = result.id
  } catch (e) {
    showErrorToast(e)
  } finally {
    saving.value = false
  }
}
async function remove(row: CenterDocument) {
  try {
    await ElMessageBox.confirm('从文档审核列表移除「' + row.name + '」？资料库原件会保留。', '移除文档', {
      type: 'warning',
    })
  } catch {
    return
  }
  try {
    await centerWrite('/documents/' + row.id, 'DELETE')
    await load(rows.value.length === 1 ? Math.max(1, page.value - 1) : page.value)
    ElMessage.success('已移除')
  } catch (e) {
    showErrorToast(e)
  }
}
watch(
  () => route.query.project_id,
  (v) => {
    project.value = typeof v === 'string' ? v : ''
    filters.value.project_id = project.value
    void load(1)
  },
  { immediate: true },
)
function mergeProjects(dcList: Project[], formalList: ApprovalProjectItem[]): Project[] {
  const merged = new Map<string, Project>()
  for (const p of dcList) {
    if (p.id) merged.set(p.id, p)
  }
  for (const fp of formalList) {
    if (!fp.id || merged.has(fp.id)) continue
    merged.set(fp.id, {
      id: fp.id,
      name: fp.name,
      contract_number: '',
      manager: fp.manager_name || fp.manager || '',
      client_name: '',
      provider_name: '',
      service_system: '',
      service_location: '',
      service_frequency: '',
      description: '',
      contract_start: '',
      contract_end: '',
      status: fp.status || 'active',
    })
  }
  return Array.from(merged.values())
}
onMounted(async () => {
  const [dcRes, formalRes] = await Promise.allSettled([
    allProjects(),
    listApprovalProjects(),
  ])
  if (dcRes.status === 'rejected') {
    showErrorToast(dcRes.reason)
  }
  projects.value = mergeProjects(
    dcRes.status === 'fulfilled' ? dcRes.value : [],
    formalRes.status === 'fulfilled' ? formalRes.value : [],
  )
})
</script>
<template>
  <section class="page-container dc-page">
    <header class="page-header">
      <div>
        <h1>文档审核</h1>
        <p>按文档维护审核提示词，查看问题、改法和对应原文。</p>
      </div>
      <div class="dc-actions">
        <el-button @click="add('link')">从资料库选择</el-button
        ><el-button type="primary" @click="add('upload')">上传文档</el-button>
      </div>
    </header>
    <div class="dc-surface" v-loading="loading">
      <form class="dc-toolbar" aria-label="筛选文档" @submit.prevent="applyFilter">
        <input v-model="query" type="search" aria-label="文档名称" placeholder="搜索文档名称" />
        <select v-model="project" aria-label="项目筛选">
          <option value="">全部项目</option>
          <option value="unassigned">未归属项目</option>
          <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
        </select>
        <select v-model="status" aria-label="AI 执行状态">
          <option value="">全部 AI 状态</option>
          <option v-for="(label, k) in statuses" :key="k" :value="k">{{ label }}</option>
        </select>
        <select v-model="conclusion" aria-label="AI 初核结论">
          <option value="">全部 AI 初核结论</option>
          <option v-for="(label, k) in conclusions" :key="k" :value="k">{{ label }}</option>
        </select>
        <el-button native-type="submit">查询</el-button>
      </form>
      <table class="dc-table">
        <thead>
          <tr>
            <th>文档名称</th>
            <th>所属项目</th>
            <th>上传人</th>
            <th>AI 执行状态</th>
            <th>AI 初核结论</th>
            <th>人工签批状态</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.id">
            <td>
              <button class="dc-link" @click="current = row.id">{{ row.name }}</button>
            </td>
            <td>{{ row.project_name || '未归属' }}</td>
            <td>{{ row.uploader || '—' }}</td>
            <td data-doc-list-status-col>
              <span class="dc-chip" :class="aiStatusChipClass(row.status)">
                {{ statuses[row.status] || row.status }}
              </span>
            </td>
            <td data-doc-list-ai-col>
              <span
                v-if="row.conclusion && conclusions[row.conclusion]"
                class="dc-chip"
                :class="aiConclusionChipClass(row.conclusion)"
              >
                {{ conclusions[row.conclusion] }}
              </span>
              <span v-else class="dc-subtle">—</span>
            </td>
            <td data-doc-list-approval-col>
              <div class="dc-approval-cell">
                <button
                  v-if="rowApproval(row)"
                  type="button"
                  class="dc-approval-btn"
                  :title="rowApprovalMeta(row).nextStep"
                  @click="openApproval(rowApproval(row)!.id)"
                >
                  <span class="dc-chip" :class="rowApprovalMeta(row).chipClass">
                    {{ rowApprovalMeta(row).shortLabel }}
                  </span>
                </button>
                <span
                  v-else
                  class="dc-chip"
                  :class="rowApprovalMeta(row).chipClass"
                  :title="rowApprovalMeta(row).nextStep"
                >
                  {{ rowApprovalMeta(row).shortLabel }}
                </span>
                <span
                  v-if="rowApproval(row)?.self_approved"
                  class="dc-self-tag"
                  title="提交人与初审项目经理为同一人（自审留痕）"
                >
                  自审
                </span>
              </div>
            </td>
            <td>
              <el-button link type="primary" @click="current = row.id">{{ row.latest_review_id ? '查看结果' : '打开审核' }}</el-button>
              <el-button link @click="remove(row)">移除</el-button>
            </td>
          </tr>
        </tbody>
      </table>
      <div v-if="!rows.length" class="dc-empty">暂无匹配的审核文档</div>
      <div class="dc-pager">
        <ListPagination
          :page="page" :size="pageSize" :total="total"
          @update:page="load($event)" @update:size="load(1, $event)"
        />
      </div>
    </div>
    <el-dialog
      :model-value="!!dialog"
      :title="dialog === 'upload' ? '上传文档' : '从资料库选择'"
      width="530px"
      @close="dialog = ''"
    >
      <form v-if="dialog" class="dc-form" @submit.prevent="save">
        <label class="dc-field dc-full"
          >所属项目<select v-model="targetProject">
            <option value="">未归属项目</option>
            <option v-for="p in projects" :key="p.id" :value="p.id">{{ p.name }}</option>
          </select></label
        >
        <label v-if="dialog === 'upload'" class="dc-field dc-full"
          >文档（DOCX、PDF、TXT、MD） *<input
            type="file"
            accept=".docx,.pdf,.txt,.md"
            required
            @change="file = ($event.target as HTMLInputElement).files?.[0]"
        /></label>
        <label v-else class="dc-field dc-full"
          >资料库文档 *<select v-model="source" required>
            <option value="">选择一份文档</option>
            <option v-for="m in library" :key="m.id" :value="m.id">
              {{ [m.archive_name, m.archive_path || m.name].filter(Boolean).join(' / ') }}
            </option>
          </select></label
        >
        <small v-if="dialog === 'upload'" class="dc-full">扫描页和内嵌图片可能发送至已配置的视觉模型或 OCR 服务。</small>
        <div class="dc-actions dc-full">
          <el-button @click="dialog = ''">取消</el-button
          ><el-button type="primary" native-type="submit" :loading="saving">{{
            dialog === 'upload' ? '上传并打开' : '关联并打开'
          }}</el-button>
        </div>
      </form>
    </el-dialog>
    <el-drawer :model-value="!!current" title="文档工作台" size="72%" @close="current = ''"
      ><DocumentWorkbench
        v-if="current"
        :key="[current, route.query.supersedes_id, route.query.review_id].join(':')"
        :id="current"
        :projects="projects"
        :review-id="typeof route.query.review_id === 'string' ? route.query.review_id : ''"
        :supersedes-id="typeof route.query.supersedes_id === 'string' ? route.query.supersedes_id : ''"
        @changed="load()"
    /></el-drawer>
  </section>
</template>
<style scoped>
.dc-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 12px;
  font-weight: 500;
  line-height: 18px;
  border: 1px solid var(--border-light, #D8DCE3);
  background: var(--bg-subtle, #F0F2F5);
  color: var(--text-secondary, #3F3F46);
  white-space: nowrap;
}
.dc-chip.is-pass {
  color: var(--status-pass, #16653E);
  background: var(--status-pass-bg, #EAF6EF);
  border-color: var(--status-pass-bd, #B6DFC7);
}
.dc-chip.is-fail {
  color: var(--status-fail, #B42B25);
  background: var(--status-fail-bg, #FCECEB);
  border-color: var(--status-fail-bd, #F0C0BD);
}
.dc-chip.is-missing {
  color: var(--status-missing, #925210);
  background: var(--status-missing-bg, #FDF4E6);
  border-color: var(--status-missing-bd, #EBD1A7);
}
.dc-chip.is-doubt {
  color: var(--status-doubt, #7C5800);
  background: var(--status-doubt-bg, #FEF9E7);
  border-color: var(--status-doubt-bd, #F3DF99);
}
.dc-chip.is-incomplete {
  color: var(--status-incomplete, #475569);
  background: var(--status-incomplete-bg, #EEF1F4);
  border-color: var(--status-incomplete-bd, #CBD2DC);
}
.dc-chip.is-brand {
  color: var(--brand-primary, #284B9A);
  background: var(--brand-primary-soft, #EBF0FA);
  border-color: var(--brand-primary-border, #BAC8E8);
}
.dc-chip.is-neutral {
  color: var(--text-secondary, #3F3F46);
  background: var(--bg-subtle, #F0F2F5);
  border-color: var(--border-light, #D8DCE3);
}
.dc-approval-cell {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
}
.dc-approval-btn {
  appearance: none;
  border: 0;
  background: transparent;
  padding: 0;
  font: inherit;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
}
.dc-approval-btn:hover .dc-chip {
  filter: brightness(0.97);
  text-decoration: underline;
}
.dc-self-tag {
  display: inline-flex;
  align-items: center;
  padding: 0 5px;
  border-radius: 3px;
  font-size: 11px;
  font-weight: 600;
  line-height: 18px;
  color: var(--status-missing, #925210);
  background: var(--status-missing-bg, #FDF4E6);
  border: 1px solid var(--status-missing-bd, #EBD1A7);
  white-space: nowrap;
}
</style>
