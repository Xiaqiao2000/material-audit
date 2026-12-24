<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { Upload } from '@element-plus/icons-vue'
import { commitUsers, downloadUserTemplate, previewUsers, type ImportPreview, type ImportRow, type ImportReceipt } from '@/api/adminUsers'
import { ApiError, showErrorToast } from '@/api/http'
import { formatUserRoleLabel } from '@/utils/approval'
import { triggerBlobDownload } from '@/utils/download'
import { useListPage } from '@/utils/listPagination'
import ListPagination from './ListPagination.vue'

defineProps<{ shared: boolean }>()
const emit = defineEmits<{ saved: [result: ImportReceipt] }>()
const visible = ref(false)
const reading = ref(false)
const saving = ref(false)
const file = ref<File>()
const preview = ref<ImportPreview>()
const error = ref('')
const errorsOnly = ref(false)
const adminOnly = ref(false)
const confirmAdmin = ref(false)
const labels = { created: '新增', updated: '更新', unchanged: '无变更', errors: '需修正' }
const page = useListPage(() => {
  const rows = preview.value?.rows || []
  if (errorsOnly.value) return rows.filter(row => row.error)
  return adminOnly.value ? rows.filter(adminChange) : rows
}, [errorsOnly, adminOnly, preview])
const canSave = computed(() => {
  const p = preview.value
  return !!(p && !p.errors && p.preview_key && p.created + p.updated > 0 && (!p.admin_changes || confirmAdmin.value))
})
function adminChange(row: ImportRow) {
  return row.role !== row.previous_role && (row.role === 'admin' || row.previous_role === 'admin')
}

let seq = 0
function clear() {
  seq++
  error.value = ''
  preview.value = undefined
  file.value = undefined
  confirmAdmin.value = false
  errorsOnly.value = false
  adminOnly.value = false
  reading.value = false
}
onBeforeUnmount(clear)

async function download() {
  try {
    const { blob } = await downloadUserTemplate()
    triggerBlobDownload(blob, '人员导入模板.xlsx')
  } catch (e) {
    showErrorToast(e)
  }
}

async function inspect(next?: File) {
  if (!next || saving.value) return
  clear()
  if (!next.name.toLowerCase().endsWith('.xlsx') || next.size > 2 * 1024 * 1024) {
    error.value = '请选择不超过 2 MiB 的 .xlsx 文件'
    return
  }
  const request = seq
  file.value = next
  reading.value = true
  try {
    const data = await previewUsers(next)
    if (request !== seq) return
    preview.value = data
  } catch (e) {
    if (request === seq) error.value = e instanceof Error ? e.message : '预览失败，请重新选择文件'
  } finally {
    if (request === seq) reading.value = false
  }
}
function selectFile(event: Event) {
  const input = event.target as HTMLInputElement
  void inspect(input.files?.[0])
  input.value = ''
}
function downloadErrors() {
  const lines = preview.value?.rows.filter(r => r.error).map(r => '第 ' + r.row + ' 行　' + r.error)
  triggerBlobDownload(new Blob([lines?.join('\n') || ''], { type: 'text/plain;charset=utf-8' }), '人员导入错误明细.txt')
}
async function save() {
  if (saving.value || !canSave.value || !file.value || !preview.value?.preview_key) return
  const request = seq
  saving.value = true
  try {
    const result = await commitUsers(file.value, preview.value.preview_key, confirmAdmin.value)
    if (request !== seq) return
    visible.value = false
    emit('saved', result)
  } catch (e) {
    if (request !== seq) return
    preview.value = undefined
    confirmAdmin.value = false
    error.value = e instanceof ApiError && e.httpStatus > 0 && e.httpStatus < 500
      ? e.message : '未收到提交结果，请先核对用户列表或操作记录，再重新预览。'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-button type="primary" :icon="Upload" data-open-user-import @click="visible = true">批量导入与赋权</el-button>
  <el-dialog v-model="visible" title="批量导入与赋权" width="min(1080px, 92vw)" top="6vh" append-to-body
    :show-close="!saving" :close-on-press-escape="!saving" :close-on-click-modal="false" destroy-on-close @close="clear">
    <div class="import-body">
      <div class="guide">
        <div>
          <strong>1　按模板填写人员</strong>
          <p>只读取「人员导入」页。账号和角色必填，部门留空保留原值。最多 1000 人、2 MiB。</p>
          <p>{{ shared ? '填写域短账号，姓名以目录为准。新成员首次通过域认证后生效。' : '新增用户须填姓名，导入后请用「重置密码」设置初始密码。' }}请勿填写密码。</p>
        </div>
        <el-button :disabled="saving" @click="download">下载模板和示例</el-button>
      </div>
      <div class="selection">
        <strong>2　上传并核对</strong>
        <label class="choose" :class="{ disabled: saving }">
          选择 Excel 文件
          <input type="file" accept=".xlsx" :disabled="saving" aria-label="选择人员导入文件" @change="selectFile" />
        </label>
        <span class="filename">{{ file?.name || '尚未选择文件' }}</span>
        <el-button v-if="file" link type="primary" :disabled="reading || saving" @click="inspect(file)">重新预览</el-button>
      </div>
      <p v-if="reading" role="status">正在检查人员信息，尚未写入…</p>
      <p v-if="error" role="alert" class="issue">{{ error }}</p>
      <template v-if="preview">
        <div class="summary">
          <span role="status">只读预览　新增 {{ preview.created }}　更新 {{ preview.updated }}　无变更 {{ preview.unchanged }}　
            <b :class="{ issue: preview.errors }">错误 {{ preview.errors }}</b>
          </span>
          <template v-if="preview.errors">
            <label><input v-model="errorsOnly" type="checkbox" /> 只看错误行</label>
            <el-button type="primary" link @click="downloadErrors">下载错误明细</el-button>
          </template>
          <label v-else-if="preview.admin_changes">
            <input v-model="adminOnly" type="checkbox" /> 只看管理员权限变更（{{ preview.admin_changes }}）
          </label>
        </div>
        <div :key="[page.page, page.size, errorsOnly, adminOnly].join('-')" class="table-scroll">
          <table aria-label="人员导入预览">
            <thead><tr><th>行号</th><th>账号</th><th>姓名</th><th>部门</th><th>原角色</th><th>导入后角色</th><th>处理结果</th></tr></thead>
            <tbody>
              <tr v-for="r in page.rows" :key="r.row" :class="{ invalid: r.error }">
                <td>{{ r.row }}</td><td>{{ r.username || '—' }}</td>
                <td><del v-if="r.previous_name && r.previous_name !== r.display_name">{{ r.previous_name }}</del>{{ r.display_name || (shared ? '待域认证' : '—') }}</td>
                <td><del v-if="r.previous_department && r.previous_department !== r.department">{{ r.previous_department }}</del>{{ r.department || '—' }}</td>
                <td>{{ r.previous_role ? formatUserRoleLabel(r.previous_role) : '—' }}</td>
                <td :class="{ privileged: adminChange(r), changed: r.role !== r.previous_role }">{{ r.role ? formatUserRoleLabel(r.role) : '—' }}</td>
                <td :class="{ issue: r.error }">
                  {{ r.error || labels[r.action] }}
                  <small v-if="!r.error && (r.action === 'created' || r.status === 'pending')">{{ shared ? '待域认证' : '待设密码' }}</small>
                  <small v-if="!r.error && r.previous_role === 'manager' && r.role !== 'manager'">失去签批资格，请检查原项目指派</small>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <ListPagination v-model:page="page.page" v-model:size="page.size" :total="page.total" />
        <p v-if="preview.errors" class="issue">存在错误，整批不会导入。请修正原表后重新选择文件。</p>
        <p v-else>3　确认后整批生效。角色变更会使原登录失效。授予经理资格不会自动指派项目，改派请在「维保项目」操作。</p>
      </template>
    </div>
    <template #footer>
      <div class="import-actions">
        <label v-if="preview && !preview.errors && preview.admin_changes" class="privileged">
          <input v-model="confirmAdmin" type="checkbox" :disabled="saving" />
          我已逐行核对并确认 {{ preview.admin_changes }} 项系统管理员权限变更
        </label>
        <div>
          <el-button :disabled="saving" @click="visible = false">取消</el-button>
          <el-button type="primary" :disabled="!canSave" :loading="saving" data-commit-users @click="save">
            {{ adminOnly ? '确认整批导入' : '确认导入' }}{{ preview && !preview.errors ? ' ' + (preview.created + preview.updated) + ' 人' : '' }}
          </el-button>
        </div>
      </div>
    </template>
  </el-dialog>
</template>

<style scoped>
.import-body { display: flex; flex-direction: column; gap: 12px; max-height: min(70vh, calc(90vh - 188px)); overflow: auto; font-size: 13px; line-height: 1.6; color: var(--text-secondary); }
.import-actions { display: flex; align-items: center; justify-content: flex-end; gap: 12px; flex-wrap: wrap; font-size: 13px; }
.import-actions label { margin-right: auto; }
.guide, .selection, .summary { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; }
.guide { padding: 16px; justify-content: space-between; background: var(--brand-primary-soft, #eef4fc); border-radius: 6px; }
.summary span { margin-right: auto; }
strong, th { color: var(--text-primary); }
p { margin: 3px 0 0; }
.filename { overflow-wrap: anywhere; }
.choose { position: relative; color: var(--brand-primary); background: white; padding: 5px 12px; border: 1px solid currentColor; border-radius: 4px; cursor: pointer; }
.choose:focus-within { outline: 2px solid var(--brand-primary); outline-offset: 2px; }
.choose input { opacity: 0; position: absolute; inset: 0; width: 100%; cursor: pointer; }
.choose.disabled { opacity: .5; }
.table-scroll { flex: 0 1 auto; min-height: 90px; max-height: 35vh; overflow: auto; border: 1px solid var(--border-light); }
table { width: 100%; border-collapse: collapse; text-align: left; table-layout: fixed; }
th { position: sticky; top: 0; background: #f1f4f8; }
th:first-child { width: 48px; }
th:last-child { width: 23%; }
th, td { padding: 8px; border-bottom: 1px solid var(--border-light); overflow-wrap: anywhere; }
small, del { display: block; font-size: 12px; color: var(--text-muted); }
.invalid { background: #fff6f5; }
.issue { color: #a72d24; }
.changed { color: var(--brand-primary); font-weight: 600; }
.privileged { color: #925210; font-weight: 600; }
@media (max-height: 800px) {
  .import-body { gap: 8px; }
  .guide { padding: 8px 12px; }
  th, td { padding-block: 5px; }
}
</style>
