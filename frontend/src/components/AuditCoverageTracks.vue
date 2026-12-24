<script setup lang="ts">
import { computed, ref } from 'vue'
import type {
  AuditCoverage,
  AuditSnapshotFileRef,
  CrossMaterialBridgeEvidence,
} from '@/api/types'
import {
  buildCoverageTracks,
  type CoverageTrackStatus,
} from '@/utils/auditCoverage'
import type { SynthesisStepFields } from '@/utils/synthesisSteps'

const props = defineProps<{
  coverage?: AuditCoverage | null
  synthesisSteps?: SynthesisStepFields | null
  fastReview?: boolean
  unfinished?: boolean
  snapshots?: AuditSnapshotFileRef[]
}>()

defineEmits<{
  (e: 'open-snapshot', snapshot: AuditSnapshotFileRef): void
}>()

const tracks = computed(() =>
  buildCoverageTracks(props.coverage, {
    synthesisSteps: props.synthesisSteps,
    fastReview: props.fastReview,
    unfinished: props.unfinished,
  }),
)

const showCrossDetails = ref(false)

const snapshotsById = computed(() => {
  const map = new Map<string, AuditSnapshotFileRef>()
  for (const item of props.snapshots ?? []) {
    for (const key of [item.snapshot_file_id, item.id, item.material_id]) {
      if (key && !map.has(key)) map.set(key, item)
    }
  }
  return map
})

const fileNameById = computed(() => {
  const map = new Map<string, string>()
  for (const file of props.coverage?.files ?? []) {
    if (file.id && file.name) map.set(file.id, file.name)
  }
  for (const item of props.snapshots ?? []) {
    const name = item.display_filename || item.name
    for (const key of [item.snapshot_file_id, item.id, item.material_id]) {
      if (key && name && !map.has(key)) map.set(key, name)
    }
  }
  return map
})

function resolveFileName(fileId: string, explicitName?: string): string {
  if (explicitName && explicitName.trim()) return explicitName.trim()
  return fileNameById.value.get(fileId) || '关联材料'
}

interface ResolvedBridgeHop {
  fileId: string
  fileName: string
  locatorLabel: string
  quote: string
  role: string
  roleLabel: string
  unit?: number
}

function formatBridgeHopRole(role: string, index: number, total: number): string {
  switch (role) {
    case 'contract':
      return '合同依据'
    case 'duplicate':
      return '疑似重交'
    case 'source':
    case 'claim':
    case 'obligation':
      return '起点依据'
    case 'alias':
    case 'bridge':
    case 'inventory':
    case 'intermediate':
    case 'hop':
      return '中间桥接'
    case 'target':
    case 'execution':
    case 'evidence':
    case 'conflict':
    case 'provided':
      return '对应材料'
    default:
      if (role) return role
      if (total >= 3 && index > 0 && index < total - 1) return '中间桥接'
      return ''
  }
}

function resolveBridgeHops(bridge: CrossMaterialBridgeEvidence): ResolvedBridgeHop[] {
  const rawHops = Array.isArray(bridge.hops)
    ? bridge.hops.filter((h) => Boolean(h && typeof h.file_id === 'string' && h.file_id.trim()))
    : []

  if (rawHops.length > 0) {
    const base = rawHops.map((h) => {
      const fileId = h.file_id.trim()
      return {
        fileId,
        fileName: resolveFileName(fileId, h.file_name || h.name),
        locatorLabel: (h.locator_label ?? '').trim(),
        quote: (h.quote ?? '').trim(),
        role: (h.role ?? '').trim(),
        unit: typeof h.unit === 'number' ? h.unit : undefined,
      }
    })
    const fromId = (bridge.from_file_id ?? '').trim()
    const toId = (bridge.to_file_id ?? '').trim()
    if (fromId && base[0]?.fileId !== fromId) {
      base.unshift({
        fileId: fromId,
        fileName: resolveFileName(fromId),
        locatorLabel: (bridge.locator_label ?? '').trim(),
        quote: '',
        role: 'source',
        unit: undefined,
      })
    } else if (fromId && base[0] && !base[0].locatorLabel && (bridge.locator_label ?? '').trim()) {
      base[0].locatorLabel = (bridge.locator_label ?? '').trim()
    }
    if (toId && toId !== fromId && base[base.length - 1]?.fileId !== toId) {
      base.push({
        fileId: toId,
        fileName: resolveFileName(toId),
        locatorLabel: '',
        quote: '',
        role: 'target',
        unit: undefined,
      })
    }
    return base.map((item, idx) => ({
      ...item,
      roleLabel: formatBridgeHopRole(item.role, idx, base.length),
    }))
  }

  const fallback: Array<Omit<ResolvedBridgeHop, 'roleLabel'>> = []
  const fromId = (bridge.from_file_id ?? '').trim()
  const toId = (bridge.to_file_id ?? '').trim()
  if (fromId) {
    fallback.push({
      fileId: fromId,
      fileName: resolveFileName(fromId),
      locatorLabel: (bridge.locator_label ?? '').trim(),
      quote: '',
      role: 'source',
    })
  }
  if (toId && toId !== fromId) {
    fallback.push({
      fileId: toId,
      fileName: resolveFileName(toId),
      locatorLabel: '',
      quote: '',
      role: 'target',
    })
  }
  return fallback.map((item, idx) => ({
    ...item,
    roleLabel: formatBridgeHopRole(item.role, idx, fallback.length),
  }))
}

function hasDetailedHops(bridge: CrossMaterialBridgeEvidence): boolean {
  if (!Array.isArray(bridge.hops) || bridge.hops.length === 0) return false
  if (resolveBridgeHops(bridge).length >= 3) return true
  return bridge.hops.some((h) => Boolean(h && ((h.locator_label ?? '').trim() || (h.quote ?? '').trim())))
}

function snapshotForFile(fileId: string, fileName: string): AuditSnapshotFileRef | null {
  const trimmed = fileId.trim()
  if (!trimmed) return null
  const existing = snapshotsById.value.get(trimmed)
  if (existing) return existing
  return { id: trimmed, snapshot_file_id: trimmed, name: fileName }
}

const statusLabels: Record<CoverageTrackStatus, string> = {
  complete: '已完成',
  running: '进行中',
  incomplete: '未完成',
  pending: '待开始',
  not_applicable: '不适用',
}

const bridgeStatusLabels: Record<NonNullable<CrossMaterialBridgeEvidence['status']>, string> = {
  matched: '已关联',
  unmatched: '未匹配',
  conflict: '存在矛盾',
  uncertain: '待人工核实',
}

const hasCrossDetails = computed(() =>
  Boolean(
    tracks.value &&
      (tracks.value.track3.unmatchedFiles.length > 0 ||
        tracks.value.track3.bridgeEvidence.length > 0),
  ),
)
</script>

<template>
  <div v-if="tracks" class="coverage-tracks" data-coverage-tracks aria-label="三轨核验进度">
    <div class="track-card" data-coverage-track="source" :data-track-status="tracks.track1.status">
      <div class="track-head">
        <span class="track-index">轨 1</span>
        <strong class="track-title">原文覆盖</strong>
        <span class="track-badge" :class="tracks.track1.status">{{ statusLabels[tracks.track1.status] }}</span>
      </div>
      <div class="track-main tabular-nums">
        <span>{{ tracks.track1.segmentsText }}</span>
        <span v-if="tracks.track1.filesText"> · {{ tracks.track1.filesText }}</span>
      </div>
      <div v-if="tracks.track1.batchesText" class="track-sub tabular-nums" data-coverage-file-batches>
        {{ tracks.track1.batchesText }}
      </div>
      <div class="track-note">{{ tracks.track1.note }}</div>
    </div>

    <div class="track-card" data-coverage-track="rules" :data-track-status="tracks.track2.status">
      <div class="track-head">
        <span class="track-index">轨 2</span>
        <strong class="track-title">各规则回执</strong>
        <span class="track-badge" :class="tracks.track2.status">{{ statusLabels[tracks.track2.status] }}</span>
      </div>
      <div class="track-main tabular-nums">
        <span>{{ tracks.track2.pairsLabel }} {{ tracks.track2.pairsText }}</span>
      </div>
      <div v-if="tracks.track2.methodSplitText" class="track-sub tabular-nums">
        {{ tracks.track2.methodSplitText }}
      </div>
      <div v-if="tracks.track2.pointsText" class="track-note tabular-nums">
        {{ tracks.track2.pointsText }}
      </div>
    </div>

    <div class="track-card" data-coverage-track="cross" :data-track-status="tracks.track3.status">
      <div class="track-head">
        <span class="track-index">轨 3</span>
        <strong class="track-title">跨材料关系与综合进度</strong>
        <span class="track-badge" :class="tracks.track3.status">{{ statusLabels[tracks.track3.status] }}</span>
      </div>
      <div class="track-main tabular-nums">
        <span>{{ tracks.track3.synthesizedText }}</span>
      </div>
      <div v-if="tracks.track3.crossStateLabel || tracks.track3.crossPairsText" class="track-sub tabular-nums" data-coverage-cross-material>
        <span v-if="tracks.track3.crossStateLabel">{{ tracks.track3.crossStateLabel }}</span>
        <span v-if="tracks.track3.crossStateLabel && tracks.track3.crossPairsText"> · </span>
        <span v-if="tracks.track3.crossPairsText">{{ tracks.track3.crossPairsText }}</span>
      </div>
      <div v-if="tracks.track3.stepsText" class="track-note tabular-nums">
        {{ tracks.track3.stepsText }}
      </div>
      <div v-if="hasCrossDetails" class="track-cross-toggle">
        <el-button
          link
          type="primary"
          size="small"
          data-cross-details-toggle
          @click="showCrossDetails = !showCrossDetails"
        >
          {{ showCrossDetails ? '收起跨材料明细' : '查看跨材料明细' }}
          （<template v-if="tracks.track3.unmatchedFiles.length">未匹配 {{ tracks.track3.unmatchedFiles.length }} 份</template><template v-if="tracks.track3.unmatchedFiles.length && tracks.track3.bridgeEvidence.length">，</template><template v-if="tracks.track3.bridgeEvidence.length">桥接 {{ tracks.track3.bridgeEvidence.length }} 条</template>）
        </el-button>
      </div>
    </div>

    <div v-if="showCrossDetails && hasCrossDetails" class="cross-details" data-cross-material-details>
      <div v-if="tracks.track3.unmatchedFiles.length" class="cross-section" data-cross-unmatched-files>
        <div class="cross-section-title">未匹配材料（{{ tracks.track3.unmatchedFiles.length }}）</div>
        <ul class="cross-list">
          <li v-for="(item, idx) in tracks.track3.unmatchedFiles" :key="item.file_id + '-' + idx" class="cross-item">
            <div class="cross-item-head">
              <strong>{{ resolveFileName(item.file_id, item.name) }}</strong>
              <el-button
                v-if="snapshotsById.has(item.file_id)"
                link
                type="primary"
                size="small"
                @click="$emit('open-snapshot', snapshotsById.get(item.file_id)!)"
              >
                查看快照
              </el-button>
            </div>
            <div class="cross-item-body">{{ item.reason }}</div>
          </li>
        </ul>
      </div>

      <div v-if="tracks.track3.bridgeEvidence.length" class="cross-section" data-cross-bridge-evidence>
        <div class="cross-section-title">跨材料桥接线索（{{ tracks.track3.bridgeEvidence.length }}）</div>
        <ul class="cross-list">
          <li v-for="(bridge, idx) in tracks.track3.bridgeEvidence" :key="bridge.id || `${bridge.from_file_id}-${bridge.to_file_id}-${idx}`" class="cross-item">
            <div class="cross-item-head">
              <strong>{{ bridge.label }}</strong>
              <span v-if="bridge.status && bridgeStatusLabels[bridge.status]" class="bridge-status" :class="bridge.status">
                {{ bridgeStatusLabels[bridge.status] }}
              </span>
            </div>
            <div class="cross-item-links" data-bridge-chain>
              <template v-for="(hop, hi) in resolveBridgeHops(bridge)" :key="`${hop.fileId}-${hi}`">
                <span v-if="hi > 0" class="bridge-arrow" aria-hidden="true">→</span>
                <button
                  v-if="snapshotForFile(hop.fileId, hop.fileName)"
                  type="button"
                  class="file-link-btn"
                  :data-bridge-chain-file="hop.fileId"
                  @click="$emit('open-snapshot', snapshotForFile(hop.fileId, hop.fileName)!)"
                >
                  {{ hop.fileName }}
                </button>
                <span v-else :data-bridge-chain-file="hop.fileId">{{ hop.fileName }}</span>
              </template>
              <span v-if="!hasDetailedHops(bridge) && bridge.locator_label" class="bridge-locator">· {{ bridge.locator_label }}</span>
            </div>
            <ol v-if="hasDetailedHops(bridge)" class="bridge-hops" data-bridge-hops>
              <li
                v-for="(hop, hi) in resolveBridgeHops(bridge)"
                :key="`detail-${hop.fileId}-${hi}`"
                class="bridge-hop-row"
                data-bridge-hop
                :data-bridge-hop-file="hop.fileId"
              >
                <div class="bridge-hop-head">
                  <span class="bridge-hop-step">{{ hi + 1 }}</span>
                  <span v-if="hop.roleLabel" class="bridge-hop-role">{{ hop.roleLabel }}</span>
                  <strong class="bridge-hop-file">{{ hop.fileName }}</strong>
                  <span v-if="hop.locatorLabel" class="bridge-locator" data-bridge-hop-locator>· {{ hop.locatorLabel }}</span>
                  <button
                    v-if="snapshotForFile(hop.fileId, hop.fileName)"
                    type="button"
                    class="bridge-hop-open-btn"
                    data-bridge-hop-open
                    @click="$emit('open-snapshot', snapshotForFile(hop.fileId, hop.fileName)!)"
                  >
                    查看快照 ›
                  </button>
                </div>
                <blockquote v-if="hop.quote" class="bridge-quote" data-bridge-hop-quote>{{ hop.quote }}</blockquote>
              </li>
            </ol>
            <blockquote v-if="bridge.quote" class="bridge-quote">{{ bridge.quote }}</blockquote>
          </li>
        </ul>
      </div>
    </div>
  </div>
</template>

<style scoped>
.coverage-tracks {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 8px;
  margin-top: 8px;
}
.track-card {
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-subtle, #fafbfc);
  display: grid;
  gap: 4px;
  align-content: start;
}
.track-head {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}
.track-index {
  font-size: 11px;
  font-weight: 600;
  color: var(--text-muted);
  background: var(--bg-surface);
  border: 1px solid var(--border-light);
  border-radius: 3px;
  padding: 0 5px;
  line-height: 18px;
}
.track-title {
  font-size: 12px;
  color: var(--text-primary);
}
.track-badge {
  margin-left: auto;
  font-size: 11px;
  font-weight: 500;
  padding: 1px 6px;
  border-radius: 10px;
  line-height: 16px;
}
.track-badge.complete {
  color: var(--status-pass, #16653e);
  background: rgba(22, 101, 62, 0.1);
}
.track-badge.running {
  color: var(--brand-primary, #284b9a);
  background: var(--brand-primary-soft, #ebf0fa);
}
.track-badge.incomplete {
  color: var(--status-missing, #925210);
  background: rgba(146, 82, 16, 0.12);
}
.track-badge.pending,
.track-badge.not_applicable {
  color: var(--text-muted);
  background: rgba(100, 105, 115, 0.12);
}
.track-main {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-primary);
  overflow-wrap: anywhere;
}
.track-sub {
  font-size: 12px;
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}
.track-note {
  font-size: 11px;
  color: var(--text-muted);
  overflow-wrap: anywhere;
}
.track-cross-toggle {
  margin-top: 2px;
}
.track-cross-toggle .el-button {
  padding: 0;
  height: auto;
  font-size: 12px;
}
.cross-details {
  grid-column: 1 / -1;
  display: grid;
  gap: 8px;
  padding: 8px 10px;
  border: 1px solid var(--border-light);
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-surface);
}
.cross-section-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-primary);
  margin-bottom: 4px;
}
.cross-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 6px;
}
.cross-item {
  padding: 6px 8px;
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-subtle, #fafbfc);
  border: 1px solid var(--border-light);
  display: grid;
  gap: 3px;
}
.cross-item-head,
.cross-item-links {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  font-size: 12px;
  overflow-wrap: anywhere;
}
.cross-item-body {
  font-size: 12px;
  color: var(--text-secondary);
  overflow-wrap: anywhere;
}
.file-link-btn {
  border: 0;
  padding: 0;
  background: none;
  color: var(--brand-primary);
  cursor: pointer;
  font: inherit;
  text-align: left;
  overflow-wrap: anywhere;
}
.file-link-btn:hover {
  text-decoration: underline;
}
.bridge-arrow,
.bridge-locator {
  color: var(--text-muted);
}
.bridge-status {
  margin-left: auto;
  font-size: 11px;
  padding: 0 6px;
  border-radius: 10px;
}
.bridge-status.matched {
  color: var(--status-pass, #16653e);
  background: rgba(22, 101, 62, 0.1);
}
.bridge-status.conflict {
  color: var(--status-fail, #b42b25);
  background: rgba(180, 43, 37, 0.12);
}
.bridge-status.uncertain,
.bridge-status.unmatched {
  color: var(--status-missing, #925210);
  background: rgba(146, 82, 16, 0.12);
}
.bridge-quote {
  margin: 2px 0 0;
  padding: 4px 8px;
  border-left: 2px solid var(--border-light);
  color: var(--text-muted);
  font-size: 11px;
  overflow-wrap: anywhere;
}
.bridge-hops {
  list-style: none;
  margin: 4px 0 0;
  padding: 6px 8px;
  border-radius: var(--radius-sm, 4px);
  background: var(--bg-surface);
  border: 1px dashed var(--border-light);
  display: grid;
  gap: 5px;
}
.bridge-hop-row {
  display: grid;
  gap: 2px;
}
.bridge-hop-head {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  font-size: 12px;
  overflow-wrap: anywhere;
}
.bridge-hop-step {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  font-size: 10px;
  font-weight: 600;
  color: var(--text-secondary);
  background: var(--bg-subtle, #eef2f5);
  border: 1px solid var(--border-light);
  flex: none;
}
.bridge-hop-role {
  font-size: 10px;
  font-weight: 600;
  padding: 0 5px;
  border-radius: 3px;
  color: var(--brand-primary, #284b9a);
  background: var(--brand-primary-soft, #ebf0fa);
  line-height: 16px;
}
.bridge-hop-file {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-primary);
}
.bridge-hop-open-btn {
  margin-left: auto;
  border: 0;
  padding: 0;
  background: none;
  color: var(--brand-primary);
  cursor: pointer;
  font-size: 11px;
  white-space: nowrap;
}
.bridge-hop-open-btn:hover {
  text-decoration: underline;
}
@media (max-width: 900px) {
  .coverage-tracks {
    grid-template-columns: 1fr;
  }
}
</style>
