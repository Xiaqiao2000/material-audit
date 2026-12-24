<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { ApiError } from '@/api/http'
import {
  getMaterial, getCheckboxReview, getCheckboxPreview, saveCheckboxDecision,
  type CheckboxReview, type CheckboxItem, type CheckboxDecision, type ImageGapItem,
} from '@/api/materials'
import type { ContractFileBrief, MaterialItem } from '@/api/types'
import { formatDateTime } from '@/utils/format'
import { formatCheckboxItemLocation, isWordDocument, selectionNote } from '@/utils/readability'

const props = defineProps<{ material: ContractFileBrief }>()
const emit = defineEmits<{ close: []; changed: [MaterialItem]; retry: [ContractFileBrief] }>()
const file = ref<ContractFileBrief>(props.material)
const review = ref<CheckboxReview | null>(null)
const items = computed<CheckboxItem[]>(() => review.value?.items ?? [])
const imageGaps = computed<ImageGapItem[]>(() => {
  if (review.value && Array.isArray(review.value.image_gaps)) return review.value.image_gaps
  return Array.isArray(file.value.image_gaps) ? file.value.image_gaps : []
})
const active = ref<CheckboxItem | null>(null)
const isWordFile = computed(() => isWordDocument(file.value))
const isEmbeddedOfficeFile = computed(() =>
  isWordFile.value || /\.(xlsx|pptx)$/i.test((file.value.name || file.value.archive_path || '').trim()),
)
const canRedetect = computed(() => Boolean(review.value?.can_redetect) && !isEmbeddedOfficeFile.value)
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const imageError = ref('')
const imageURL = ref('')
const imageReady = ref(false)
const fullSize = ref(false)
const frame = ref<HTMLElement | null>(null)
const choice = ref<CheckboxDecision | ''>('')
const states = { checked: '已勾选', unchecked: '明确未勾选', unreadable: '无法辨认（未辨认）', unknown: '待核' }

function itemLocation(item: CheckboxItem): string {
  return formatCheckboxItemLocation(item, file.value)
}

function imageGapLocation(gap: ImageGapItem): string {
  const explicit = (gap.locator_label ?? '').trim()
  if (explicit) return explicit
  const fig = typeof gap.figure_index === 'number' && Number.isSafeInteger(gap.figure_index) && gap.figure_index > 0
    ? gap.figure_index
    : 0
  return fig > 0 ? `嵌入图片 ${fig}` : '嵌入图片'
}

function imageGapFormatLabel(gap: ImageGapItem): string {
  const raw = (gap.format ?? '').trim().replace(/^\./, '').toUpperCase()
  if (raw) return raw
  if (gap.reason_code === 'unsupported_vector_emf') return 'EMF'
  if (gap.reason_code === 'unsupported_vector_wmf') return 'WMF'
  if (gap.reason_code === 'unsupported_vector_svg') return 'SVG'
  return ''
}

function imageGapRemediation(gap: ImageGapItem): string {
  const text = (gap.remediation ?? '').trim()
  return text || '请下载原件核对，或在 Office 中将矢量图转为 PNG/JPG 或导出为 PDF 后重新上传解析。'
}

function itemCategoryMeta(item: CheckboxItem): { label: string; hint: string } | null {
  if (item.reason_code === 'inventory_gap' || item.reason_code === 'unbound_region') {
    return {
      label: '回执不完整',
      hint: '模型或解析返回的复选框清单/位置校验未通过，不等同于明确未勾选或业务未填写。',
    }
  }
  if (item.state === 'unchecked') {
    return {
      label: '明确未勾选',
      hint: '已识别为空选框，不等同于未辨认、待核或回执故障。',
    }
  }
  if (item.reason_code === 'selection_uncertain' || item.state === 'unreadable' || item.machine_state === 'unreadable') {
    return {
      label: '未辨认',
      hint: '视觉无法确认勾选状态，需人工对照原件核对，不按未勾选或业务未填写推定。',
    }
  }
  return null
}
let disposed = false
let previewSeq = 0

function clearPreview() {
  previewSeq++
  if (imageURL.value) URL.revokeObjectURL(imageURL.value)
  imageURL.value = ''
  imageReady.value = false
  fullSize.value = false
  imageError.value = ''
  choice.value = ''
}

async function toggleSize() {
  fullSize.value = !fullSize.value
  await nextTick()
  const el = frame.value
  if (!el) return
  el.scrollTop = (el.scrollHeight - el.clientHeight) / 2
  el.scrollLeft = (el.scrollWidth - el.clientWidth) / 2
}

onBeforeUnmount(() => {
  disposed = true
  clearPreview()
})

function invalidate(e: unknown) {
  clearPreview()
  review.value = null
  active.value = null
  error.value = e instanceof Error ? e.message : '读取疑点失败，请刷新后重试'
}

async function select(item: CheckboxItem) {
  clearPreview()
  active.value = item
  if (!item.can_preview || !review.value) return
  const seq = previewSeq
  try {
    const blob = await getCheckboxPreview(file.value.id, item.id, review.value.parse_version_id)
    if (seq !== previewSeq) return
    imageURL.value = URL.createObjectURL(blob)
  } catch (e) {
    if (seq !== previewSeq) return
    if (e instanceof ApiError && e.httpStatus === 409) invalidate(e)
    else imageError.value = e instanceof Error ? e.message : '未取得原件局部'
  }
}

async function load(refresh = false, keep?: string) {
  loading.value = true
  error.value = ''
  active.value = null
  review.value = null
  clearPreview()
  try {
    if (refresh || !file.value.parse_version_id) {
      const updated = await getMaterial(file.value.id)
      if (disposed) return
      file.value = updated
      emit('changed', updated)
    }
    const version = file.value.parse_version_id
    if (!version) throw new Error('当前解析版本不可用，请等待解析完成后再核对')
    const data = await getCheckboxReview(file.value.id, version)
    if (disposed) return
    if (data.parse_version_id !== version) throw new Error('解析版本已变化，请刷新后重新核对')
    review.value = data
    const item = items.value.find(i => i.id === keep) ??
      items.value.find(i => i.can_confirm && !i.can_revoke) ?? items.value[0]
    if (item) void select(item)
  } catch (e) {
    if (!disposed) invalidate(e)
  } finally {
    loading.value = false
  }
}
onMounted(() => load())

async function save(decision: CheckboxDecision | 'revoke') {
  const item = active.value
  const version = review.value?.parse_version_id
  if (saving.value || !item || !version || loading.value) return
  if (decision === 'revoke' ? !item.can_revoke : (!item.can_confirm || !imageReady.value)) return
  saving.value = true
  try {
    const updated = await saveCheckboxDecision(file.value.id, item.id, version, decision)
    if (disposed) return
    file.value = updated
    emit('changed', updated)
    if (decision === 'unreadable') ElMessage.warning('已记录无法辨认，该选项仍待核实')
    else ElMessage.success(decision === 'revoke' ? '已撤销人工确认' : '已保存人工确认')
    await load(false, item.id)
  } catch (e) {
    // A timeout can hide a committed change. Never replay it against a new version.
    if (!disposed) invalidate(e)
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <el-dialog :model-value="true" title="复选框核对" width="min(960px, 94vw)" top="6vh" append-to-body
    :show-close="!saving" :close-on-click-modal="false" :close-on-press-escape="!saving" @close="emit('close')">
    <section class="review" data-checkbox-dialog v-loading="loading">
      <header>
        <div><strong>{{ file.name }}</strong><div>{{ selectionNote(file) }}</div></div>
        <el-button v-if="canRedetect" size="small" type="primary" plain data-retry-selections
          :disabled="saving || loading" @click="emit('retry', file)">重新识读疑点</el-button>
      </header>
      <div v-if="error" class="error" role="alert">
        {{ error }}
        <el-button link type="primary" @click="load(true)">刷新当前版本</el-button>
      </div>
      <div v-else-if="active" class="workspace">
        <nav :aria-label="isEmbeddedOfficeFile ? '选项和待核图片' : '选项和待核页面'">
          <button v-for="item in items" :key="item.id" type="button" :disabled="saving"
            :aria-pressed="active.id === item.id" @click="select(item)" data-checkbox-option>
            <small>{{ itemLocation(item) }} · {{ item.can_revoke ? '人工确认 · ' + states[item.state] : '待核' }}</small>
            <span>{{ item.label || item.reason || '选项未定位' }}</span>
          </button>
        </nav>
        <article>
          <div class="location" data-checkbox-location>{{ itemLocation(active) }} · {{ active.label || '选项未定位' }}</div>
          <div v-if="itemCategoryMeta(active)" class="state-badge-row" data-checkbox-category>
            <span class="state-chip">{{ itemCategoryMeta(active)?.label }}</span>
            <span>{{ itemCategoryMeta(active)?.hint }}</span>
          </div>
          <div v-if="active.context" class="context">{{ active.context }}</div>
          <div v-if="active.reason">{{ active.reason }}</div>
          <div v-if="imageReady" class="image-label">
            蓝框标出待核位置，请结合选项和表头判断。
            <el-button link type="primary" size="small" @click="toggleSize">{{ fullSize ? '适应窗口' : '原始大小' }}</el-button>
          </div>
          <div v-if="active.can_preview" ref="frame" class="image-frame">
            <div v-if="imageError" role="alert" class="error">
              {{ imageError }}
              <el-button link type="primary" :disabled="saving" @click="select(active)">重试预览</el-button>
            </div>
            <img v-else-if="imageURL" :key="imageURL" :src="imageURL" :class="{ full: fullSize }" alt="原件局部" data-checkbox-preview
              @load="imageReady = true" @error="imageError = '原件局部加载失败'" />
            <span v-else>正在读取原件局部…</span>
          </div>
          <div v-if="active.can_revoke" class="confirmed" data-checkbox-confirmed>
            <div>人工确认 · {{ states[active.state] }}
              <small>{{ active.confirmed_by || '未署名' }} · {{ formatDateTime(active.confirmed_at) }}</small>
            </div>
            <el-button size="small" :disabled="saving" @click="save('revoke')">撤销确认</el-button>
          </div>
          <div v-else-if="active.can_confirm && active.can_preview" class="decide">
            <el-radio-group v-model="choice" :disabled="saving || !imageReady" aria-label="对照原件确认勾选状态">
              <el-radio value="checked">已勾选</el-radio>
              <el-radio value="unchecked">明确未勾选</el-radio>
              <el-radio value="unreadable">无法辨认（未辨认）</el-radio>
            </el-radio-group>
            <el-button type="primary" size="small" :loading="saving" :disabled="!choice || !imageReady"
              @click="choice && save(choice)">保存确认</el-button>
          </div>
          <p v-else>{{ isEmbeddedOfficeFile ? '嵌入图片暂不支持单图重试，当前证据不足以直接确认，请对照原件核对，必要时整体重新解析。' : '当前证据不足，不能直接确认。请重新识读疑点或补充清晰原件。' }}</p>
        </article>
      </div>
      <p v-else-if="review">{{
        imageGaps.length
          ? '当前版本没有可人工确认的复选框选项，另有无法解码的嵌入图片请见下方原件核对提示。'
          : canRedetect
            ? '旧版未保留选项位置，请先重新识读疑点。'
            : '当前版本没有可人工确认的选项。'
      }}</p>
      <div v-if="!error && imageGaps.length" class="image-gaps-notice" role="note" data-checkbox-image-gaps>
        <div class="image-gaps-title">未解码嵌入图片（只读提示 · 需人工核对原件）</div>
        <p class="image-gaps-desc">以下嵌入图片因矢量或格式限制未能离线解码，不作为可确认复选框处理，请结合原件核实：</p>
        <ul>
          <li v-for="(gap, idx) in imageGaps" :key="`${gap.figure_index ?? idx}-${gap.media_part ?? idx}`" data-image-gap-item>
            <div class="image-gap-head">
              <strong>{{ imageGapLocation(gap) }}</strong>
              <span v-if="imageGapFormatLabel(gap)" class="gap-format-chip">{{ imageGapFormatLabel(gap) }}</span>
              <span v-if="gap.reason" class="image-gap-reason">{{ gap.reason }}</span>
              <span v-else class="image-gap-reason">嵌入图片无法直接解码识读</span>
            </div>
            <div class="image-gap-remediation">{{ imageGapRemediation(gap) }}</div>
          </li>
        </ul>
      </div>
      <footer>
        <div class="state-legend" data-checkbox-state-legend>
          状态区分：明确未勾选（已识别为空选框，不等同于待核）｜未辨认（视觉无法确认勾选，需人工核对）｜回执不完整（清单或定位校验未通过）｜业务未填写（表单本身留空，非识读故障）。
        </div>
        无法辨认的选项仍待核实，会阻止自动送审。人工确认只更新当前解析，已有报告保留原快照。
        <div v-if="canRedetect">重新识读仅处理待核扫描页，必要时调用默认视觉模型。已人工确认的页面需先撤销确认。</div>
        <div v-else-if="file.checkbox_review?.confirmed">
          {{ isEmbeddedOfficeFile ? '已人工确认的嵌入图片选项将锁定重新解析，如需整体重新解析请先撤销确认。' : '已人工确认的页面如需重新解析或重新识读，请先撤销确认。' }}
        </div>
      </footer>
    </section>
  </el-dialog>
</template>

<style scoped>
.review { overflow-wrap: anywhere; line-height: 1.55; color: var(--el-text-color-regular); }
header, .confirmed, .decide { display: flex; align-items: center; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
header { padding: 0 0 12px; border-bottom: 1px solid var(--el-border-color-lighter); }
header strong, .location { font-weight: 600; color: var(--el-text-color-primary); }
header > div { flex: 1; min-width: 0; }
.workspace { display: grid; grid-template-columns: 235px minmax(0, 1fr); height: min(55vh, 530px); }
nav, article { overflow: auto; padding: 12px 0; }
nav { padding-right: 8px; border-right: 1px solid var(--el-border-color-lighter); }
nav button { display: block; width: 100%; text-align: left; color: inherit; border: 0; border-left: 3px solid transparent; padding: 9px 12px; background: none; cursor: pointer; font: inherit; overflow-wrap: anywhere; }
nav button:hover { background: var(--el-fill-color-light); }
nav button[aria-pressed="true"] { background: var(--el-color-primary-light-9); border-color: var(--el-color-primary); color: var(--el-color-primary); }
small { font-size: 12px; display: block; color: var(--el-text-color-secondary); }
article { padding-left: 16px; }
.state-badge-row { display: flex; align-items: baseline; gap: 8px; flex-wrap: wrap; margin: 6px 0; font-size: 12px; color: var(--el-text-color-secondary); }
.state-chip { display: inline-flex; align-items: center; padding: 1px 6px; border-radius: 3px; background: var(--el-fill-color-light); border: 1px solid var(--el-border-color); color: var(--el-text-color-primary); font-weight: 600; }
.state-legend { margin-bottom: 4px; font-size: 12px; color: var(--el-text-color-secondary); }
.context { font-size: 13px; white-space: pre-wrap; margin: 4px 0; }
.image-label { margin-top: 8px; color: var(--el-text-color-secondary); font-size: 12px; }
.image-frame { margin: 6px 0 12px; padding: 8px; min-height: 80px; max-height: min(30vh, 300px); overflow: auto; text-align: center; background: var(--el-fill-color-lighter); border: 1px solid var(--el-border-color-lighter); }
img { display: block; max-width: 100%; max-height: min(26vh, 270px); margin: auto; }
img.full { max-width: none; max-height: none; }
footer { border-top: 1px solid var(--el-border-color-lighter); padding-top: 12px; font-size: 13px; }
.image-gaps-notice { margin: 10px 0 12px; padding: 10px 12px; border: 1px solid var(--el-color-warning-light-5); border-left: 3px solid var(--el-color-warning); background: var(--el-color-warning-light-9); border-radius: 4px; font-size: 13px; }
.image-gaps-title { font-weight: 600; color: var(--el-text-color-primary); margin-bottom: 4px; }
.image-gaps-desc { margin: 0 0 6px; font-size: 12px; color: var(--el-text-color-secondary); }
.image-gaps-notice ul { margin: 0; padding-left: 18px; display: grid; gap: 6px; }
.image-gap-head { display: flex; align-items: baseline; gap: 6px; flex-wrap: wrap; }
.gap-format-chip { display: inline-flex; align-items: center; padding: 0 5px; border-radius: 3px; font-size: 11px; font-weight: 600; background: var(--el-bg-color); border: 1px solid var(--el-color-warning-light-3); color: var(--el-color-warning-dark-2); }
.image-gap-reason { color: var(--el-text-color-regular); }
.image-gap-remediation { font-size: 12px; color: var(--el-text-color-secondary); margin-top: 2px; }
.error { padding: 12px 0; color: var(--el-color-danger); }
</style>
