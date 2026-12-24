import { onBeforeUnmount, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { ApiError, showErrorToast } from '@/api/http'
import { getMaterial, retryCheckboxReview } from '@/api/materials'
import type { ContractFileBrief, MaterialItem, OperationRecordDetail } from '@/api/types'
import { useAuthStore } from '@/stores/auth'
import { isTerminalTaskStatus } from './format'
import { pollParse } from './parseProgress'
import { isWordDocument, resolveMaterialReadability } from './readability'

interface RetryState {
  stop?: () => void
  operation?: string
  record?: OperationRecordDetail
  offline?: boolean
}

// Keep polling outside table rows and the dialog. Pagination, switching the
// selected item and closing the dialog must not cancel a submitted operation.
export function useCheckboxReview(changed: (updated: MaterialItem) => void) {
  const auth = useAuthStore()
  const reviewFile = ref<ContractFileBrief | null>(null)
  const retrying = reactive(new Map<string, RetryState>())

  function reset() {
    reviewFile.value = null
    for (const state of retrying.values()) state.stop?.()
    retrying.clear()
  }
  watch(() => [auth.token, auth.user?.id], reset)
  onBeforeUnmount(reset)

  async function retryIssues(file: ContractFileBrief) {
    const { id, parse_version_id: version } = file
    if (!version || retrying.has(id) || isWordDocument(file)) return
    reviewFile.value = null
    const state = reactive<RetryState>({})
    retrying.set(id, state)
    const active = () => retrying.get(id) === state
    const failed = (error: unknown) => {
      if (!active()) return
      retrying.delete(id)
      showErrorToast(error, '未能更新识读结果，请刷新资料')
    }
    try {
      const { operation_id } = await retryCheckboxReview(id, version)
      if (!active()) return
      state.operation = operation_id
      ElMessage.info('已提交疑点识读，已人工确认的页面保持不变')
      state.stop = pollParse(operation_id, async record => {
        if (!active()) return false
        state.record = record
        if (!isTerminalTaskStatus(record.status)) return
        const updated = await getMaterial(id)
        if (!active()) return false
        retrying.delete(id)
        changed(updated)
        const summary = resolveMaterialReadability(updated)
        if (record.status !== 'completed') {
          ElMessage.warning(record.error_message || '疑点识读未完成，请查看任务记录并核对原件')
        } else if (summary.state !== 'readable') {
          ElMessage.warning(summary.summaryText)
        } else {
          ElMessage.success('疑点识读完成 · ' + summary.summaryText)
        }
        return false
      }, offline => { state.offline = offline }, failed)
    } catch (error) {
      if (!active()) return
      if (error instanceof ApiError && error.httpStatus === 409) {
        try {
          const latest = await getMaterial(id)
          if (active()) changed(latest)
        } catch (refreshError) {
          if (active()) showErrorToast(refreshError, '刷新资料失败')
        }
      }
      failed(error)
    }
  }
  return { reviewFile, retrying, retryIssues }
}
