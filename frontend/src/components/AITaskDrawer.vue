<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Timer } from '@element-plus/icons-vue'
import { requestData } from '@/api/http'
import type { AITask } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { startPoller } from '@/utils/polling'
import { retryableProgressError } from '@/utils/parseProgress'
import { formatDateTime } from '@/utils/format'
import {
  formatSourceCoverageText,
  hasPointReview,
  hasValidGroupCount,
  isCrossMaterialBlocking,
  pointReviewComplete,
  pointReviewCounts,
  reviewLabel,
  reviewModeLabel,
  reviewUnitKind,
} from '@/utils/auditCoverage'
import { selectionIssue } from '@/utils/readability'
import TaskProgress from './TaskProgress.vue'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()
const visible = ref(false)
const tasks = ref<AITask[]>([])
const ready = ref(false)
const offline = ref(false)
const error = ref('')
const active = computed(() => tasks.value.filter(t => ['running', 'queued'].includes(t.status)))
const recent = computed(() => tasks.value.filter(t => !['running', 'queued'].includes(t.status)))
const groups = computed(() => [
  { name: '正在执行和排队', items: active.value },
  { name: '最近提交的已结束任务', items: recent.value },
])
const kind: Record<string, string> = {
  upload: '资料解析', reparse: '重新解析', contract_rules: '合同提取', doc_review: '单文档',
  audit: '批量审核', reaudit: '复审', retry: '局部重跑',
}
const status: Record<string, string> = {
  running: '执行中', queued: '排队中', failed: '失败', completed: '已完成',
  cancelled: '已取消', interrupted: '中断', partial_success: '部分完成',
}
function taskIncomplete(task: AITask): boolean {
  if (task.status !== 'completed') return false
  if (task.table_state === 'pending' || selectionIssue(task) || isCrossMaterialBlocking(task)) return true
  if (reviewUnitKind(task) === 'unknown') return true
  if (!task.fast_full_text && (hasPointReview(task) || reviewUnitKind(task) === 'group')) {
    return task.coverage_state !== 'complete' || task.rule_review_state !== 'complete' || !pointReviewComplete(task)
  }
  return Boolean(task.coverage_state && (task.coverage_state !== 'complete' || task.rule_review_state !== 'complete'))
}
function taskLabel(task: AITask) {
  if (task.table_state === 'pending' && ['completed', 'partial_success'].includes(task.status)) return '表格待核'
  if (['completed', 'partial_success'].includes(task.status) && selectionIssue(task)) return selectionIssue(task)
  if (task.fast_full_text && task.status === 'completed') return '仅初筛 · 未逐片核验'
  if (hasPointReview(task) && task.status === 'completed') {
    return task.coverage_state === 'complete' && task.rule_review_state === 'complete' && pointReviewComplete(task) && !isCrossMaterialBlocking(task)
      ? '材料核验完成' : '材料核验未完成'
  }
  if (task.status === 'completed' && reviewUnitKind(task) === 'unknown') return '材料核验未完成'
  if (task.reconcile_disagreements && task.status === 'completed') return '综合复核完成'
  if (task.status === 'completed' && ['audit', 'reaudit', 'retry'].includes(task.type)) {
    return reviewLabel(task.coverage_state, task.rule_review_state)
  }
  return status[task.status] || task.status
}

let stop: (() => void) | undefined
let seq = 0
function sync() {
  stop?.()
  const version = ++seq
  if (!auth.user || document.hidden) return
  const includeRecent = visible.value
  stop = startPoller({
    onTick: async () => {
      try {
        const data = await requestData<{ items: AITask[] }>({
          method: 'GET', url: '/api/ai-tasks', params: includeRecent ? { recent: 1 } : {}, timeout: 10000,
        })
        if (seq !== version) return false
        tasks.value = data.items
        ready.value = true
        offline.value = false
        error.value = ''
        if (active.value.length) return includeRecent ? 1500 : 3500
        return includeRecent ? 8000 : 15000
      } catch (e) {
        if (seq !== version) return false
        if (retryableProgressError(e)) {
          offline.value = true
          return 4000
        }
        tasks.value = []
        error.value = '无法读取任务，请刷新重试'
        return false
      }
    },
  })
}
watch(() => auth.user?.id, () => {
  tasks.value = []
  ready.value = false
  visible.value = false
  offline.value = false
  error.value = ''
  sync()
}, { flush: 'sync' })
watch(visible, open => {
  if (open) ready.value = false
  sync()
})
watch(() => route.fullPath, () => {
  if (visible.value) visible.value = false
})
onMounted(() => {
  document.addEventListener('visibilitychange', sync)
  sync()
})
onBeforeUnmount(() => {
  seq++
  stop?.()
  document.removeEventListener('visibilitychange', sync)
})

function openTask(task: AITask) {
  visible.value = false
  if (task.audit_id) return router.push({ name: 'audit-report', params: { id: task.audit_id } })
  if (task.document_id) return router.push({ name: 'center-documents', query: { document_id: task.document_id, review_id: task.id } })
  if (task.type === 'contract_rules') return router.push({ name: 'contract-rules', query: { id: task.id } })
  return router.push({ name: 'records', query: { record_id: task.id } })
}
</script>

<template>
  <button class="task-link" type="button" data-ai-tasks @click="visible = true">
    <el-icon :size="16"><Timer /></el-icon>AI 任务
    <b v-if="active.length">{{ active.length }}</b>
    <span v-if="offline" title="正在重连">·</span>
  </button>
  <el-drawer v-model="visible" title="我的 AI 任务" size="480px" append-to-body destroy-on-close>
    <div class="drawer-intro">
      <span>仅显示本人发起的任务，离开页面后仍可跟踪。</span>
      <el-button link type="primary" @click="sync">刷新</el-button>
    </div>
    <p v-if="offline || error" class="warn" role="status">{{ error || '进度暂未同步，正在重连' }}</p>
    <p v-else-if="!ready && !tasks.length" role="status">正在获取进度…</p>
    <el-empty v-else-if="!tasks.length" description="暂无 AI 任务" />
    <section v-for="group in groups" :key="group.name" class="task-group">
      <h3 v-if="group.items.length">{{ group.name }} · {{ group.items.length }}</h3>
      <article v-for="task in group.items" :key="task.id" :data-task-id="task.id">
        <div class="task-line">
          <span>{{ reviewModeLabel(task, kind[task.type]) }}</span>
          <span :class="taskIncomplete(task) ? 'partial_success' : task.status">
            {{ taskLabel(task) }}
          </span>
        </div>
        <button type="button" class="task-title" @click="openTask(task)">{{ task.title }}</button>
        <TaskProgress v-if="['queued', 'running'].includes(task.status)" :task="task" compact :disconnected="offline" />
        <template v-else>
          <span v-if="task.total_files && task.coverage_state !== 'legacy'" class="completed-meta tabular-nums">
            {{ formatSourceCoverageText(task) }}
          </span>
          <div v-if="hasPointReview(task)" class="completed-meta tabular-nums">
            {{ pointReviewCounts(task) }}<template v-if="reviewUnitKind(task) === 'group' && hasValidGroupCount(task.total_groups)"> · 每点 {{ task.total_groups }} 个证据组</template><template v-else-if="reviewUnitKind(task) === 'group' && ((task.total_pairs ?? 0) > 0 || task.total_groups != null)"> · 证据组数待统计</template><template v-else-if="reviewUnitKind(task) === 'unknown'"> · 核验粒度未识别</template>
          </div>
          <div v-else-if="reviewUnitKind(task) === 'unknown'" class="completed-meta">核验粒度未识别</div>
          <div class="completed-meta">
            <span>提交 {{ formatDateTime(task.created_at) }}</span>
            <span v-if="task.elapsed_ms != null">用时 {{ Math.ceil(task.elapsed_ms / 1000) }} 秒</span>
            <span v-if="task.model_retries">重试 {{ task.model_retries }} 次</span>
          </div>
        </template>
      </article>
    </section>
  </el-drawer>
</template>

<style scoped>
.task-link, .task-title { cursor: pointer; border: 0; background: none; color: var(--brand-primary); font: inherit; }
.task-link { display: inline-flex; align-items: center; white-space: nowrap; gap: 6px; padding: 7px 10px; border-radius: 5px; font-size: 13px; }
.task-link:hover { background: var(--brand-primary-soft); }
.task-link b { padding: 1px 6px; background: var(--brand-primary); border-radius: 12px; color: white; }
.task-title { padding: 0; display: block; text-align: left; font-size: 14px; font-weight: 600; line-height: 1.55; overflow-wrap: anywhere; }
.task-title:hover { text-decoration: underline; }
.drawer-intro, .task-line, .completed-meta { display: flex; align-items: center; gap: 6px; justify-content: space-between; color: var(--text-muted); font-size: 12px; }
.task-group h3 { margin: 20px 0 2px; color: var(--text-primary); font-size: 14px; }
.task-group article { display: grid; gap: 6px; border-bottom: 1px solid var(--border-light); padding: 14px 0; }
.running { color: var(--brand-primary); }
.completed { color: var(--status-pass, #16653e); }
.failed, .interrupted, .warn { color: var(--status-fail, #b42b25); }
.partial_success { color: var(--status-missing, #925210); }
</style>
