<script setup lang="ts">
import { ArrowRight, Box, Document, Files, Folder, FolderOpened } from '@element-plus/icons-vue'
import type { DirectoryNode } from './reportPackageModel'

defineProps<{
  nodes: DirectoryNode[]
  expandedDirs: Set<string>
  selectedDir: string
  isOverviewSelected: boolean
  allDirsExpanded: boolean
  hasExpandableDirs: boolean
}>()

const emit = defineEmits<{
  'toggle-all': []
  close: []
  'toggle-expand': [dirKey: string]
  'select-node': [node: DirectoryNode]
}>()
</script>

<template>
  <aside class="folders">
    <div class="panel-head">
      <h2>批次与目录</h2>
      <div class="folder-head-actions">
        <button
          v-if="hasExpandableDirs"
          type="button"
          class="report-link-btn"
          @click="emit('toggle-all')"
        >
          {{ allDirsExpanded ? '全部收起' : '全部展开' }}
        </button>
        <button
          v-if="!isOverviewSelected"
          type="button"
          class="report-link-btn"
          @click="emit('close')"
        >
          收起
        </button>
      </div>
    </div>
    <nav class="tree-scroll" aria-label="本次审核材料目录">
      <div
        v-for="node in nodes"
        :key="node.key"
        class="tree-item"
        :class="{
          nested: node.depth > 0,
          'is-overview-node': node.kind === 'overview',
          active:
            node.kind === 'overview'
              ? isOverviewSelected
              : !isOverviewSelected && selectedDir === node.key,
        }"
        :style="{
          '--guide-x': `${16 + Math.max(0, node.depth - 1) * 14}px`,
          paddingLeft: node.depth > 1 ? `${(node.depth - 1) * 14}px` : undefined,
        }"
      >
        <button
          v-if="node.hasChildren"
          type="button"
          class="tree-toggle"
          :style="{
            left: node.depth > 1 ? `${1 + (node.depth - 1) * 14}px` : '1px',
          }"
          :aria-expanded="expandedDirs.has(node.key)"
          :aria-label="`展开或折叠${node.label}`"
          @click.stop="emit('toggle-expand', node.key)"
        >
          <el-icon class="tree-chevron" :class="{ 'is-open': expandedDirs.has(node.key) }">
            <ArrowRight />
          </el-icon>
        </button>

        <button
          type="button"
          class="tree-link"
          :class="{
            'is-archive-node': node.isArchiveNode,
            'is-inner-dir-node': node.isArchiveInnerDir,
          }"
          :title="node.tooltip"
          :aria-pressed="
            node.kind === 'overview'
              ? isOverviewSelected
              : !isOverviewSelected && selectedDir === node.key
          "
          :aria-expanded="node.hasChildren ? expandedDirs.has(node.key) : undefined"
          @click="emit('select-node', node)"
        >
          <el-icon
            class="tree-folder-icon"
            :class="{ 'is-archive-icon': node.isArchiveNode }"
            aria-hidden="true"
          >
            <Files v-if="node.kind === 'overview'" />
            <Document v-else-if="node.kind === 'contract_root'" />
            <Box v-else-if="node.isArchiveNode" />
            <FolderOpened v-else-if="node.hasChildren && expandedDirs.has(node.key)" />
            <Folder v-else />
          </el-icon>
          <span class="tree-node-main">
            <span class="tree-node-label" :title="node.tooltip">{{ node.label }}</span>
            <span v-if="node.typeTag || node.showParentHint" class="tree-node-meta">
              <span
                v-if="node.typeTag"
                class="tree-type-tag"
                :class="node.isArchiveNode ? 'is-archive' : 'is-inner-dir'"
              >
                {{ node.typeTag }}
              </span>
              <em v-if="node.showParentHint" class="tree-parent-hint">{{ node.parentLabel }}</em>
            </span>
          </span>
          <small v-if="node.count !== null">{{ node.count }}</small>
        </button>
      </div>
    </nav>
  </aside>
</template>

<style scoped>
.folders {
  border-right: 1px solid var(--c-line, #dce2e7);
}
.panel-head {
  height: 51px;
  flex: none;
  border-bottom: 1px solid var(--c-line, #dce2e7);
  padding: 0 16px;
  display: flex;
  justify-content: space-between;
  align-items: center;
}
.panel-head h2 {
  margin: 0;
  font-size: 14px;
  font-weight: 650;
  color: var(--c-ink, #233245);
}
.folder-head-actions {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}
.tree-scroll {
  overflow: auto;
  padding: 10px 7px;
  flex: 1;
}
.tree-item {
  position: relative;
  border-radius: 3px;
}
.tree-item.nested::before {
  content: "";
  position: absolute;
  left: var(--guide-x, 16px);
  top: 0;
  bottom: 0;
  width: 1px;
  background: var(--c-line, #dce2e7);
  pointer-events: none;
}
.tree-item.is-overview-node {
  margin-bottom: 2px;
}
.tree-item.is-overview-node .tree-link {
  font-weight: 600;
}
.tree-item.active {
  background: #e6f0f9;
  color: var(--c-blue, var(--brand-primary, #284b9a));
}
.tree-item:hover:not(.active) {
  background: #f3f6f8;
}
.tree-link {
  appearance: none;
  border: 0;
  background: none;
  font: inherit;
  color: inherit;
  padding: 6px 9px 6px 22px;
  width: 100%;
  min-height: 34px;
  display: flex;
  align-items: flex-start;
  gap: 6px;
  text-align: left;
  font-size: 12.5px;
  cursor: pointer;
  user-select: none;
  -webkit-tap-highlight-color: transparent;
}
.tree-link:focus:not(:focus-visible),
.tree-toggle:focus:not(:focus-visible) {
  outline: none;
}
.tree-link:focus-visible,
.tree-toggle:focus-visible {
  outline: 2px solid var(--c-blue, var(--brand-primary, #284b9a));
  outline-offset: -2px;
  border-radius: 3px;
}
.tree-node-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.tree-node-label {
  min-width: 0;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  white-space: normal;
  overflow-wrap: anywhere;
  word-break: break-word;
  line-height: 1.35;
}
.tree-node-meta {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px;
}
.tree-type-tag {
  display: inline-flex;
  align-items: center;
  padding: 0 4px;
  border-radius: 3px;
  font-size: 10px;
  font-weight: 600;
  line-height: 16px;
  letter-spacing: 0.02em;
  white-space: nowrap;
}
.tree-type-tag.is-archive {
  color: var(--c-blue, var(--brand-primary, #284b9a));
  background: var(--brand-primary-soft, #ebf0fa);
  border: 1px solid var(--brand-primary-border, #bac8e8);
}
.tree-type-tag.is-inner-dir {
  color: var(--text-secondary, #3f3f46);
  background: var(--bg-subtle, #f0f2f5);
  border: 1px solid var(--border-light, #d8dce3);
}
.tree-parent-hint {
  font-style: normal;
  font-size: 11px;
  color: var(--c-muted, #586878);
  background: #ffffff;
  border: 1px solid var(--c-line, #dce2e7);
  padding: 0 4px;
  border-radius: 3px;
  overflow-wrap: anywhere;
  word-break: break-word;
}
.tree-link small {
  margin-left: auto;
  margin-top: 2px;
  flex: none;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  color: var(--c-muted, #586878);
}
.tree-item.nested .tree-link {
  padding-left: 34px;
}
.tree-toggle {
  appearance: none;
  border: 0;
  background: none;
  position: absolute;
  left: 1px;
  top: 2px;
  height: 28px;
  width: 20px;
  z-index: 1;
  display: grid;
  place-items: center;
  cursor: pointer;
  color: #728493;
  border-radius: 3px;
  user-select: none;
  -webkit-tap-highlight-color: transparent;
}
.tree-toggle:hover {
  color: var(--c-blue, var(--brand-primary, #284b9a));
  background: transparent;
}
.tree-chevron {
  font-size: 12px;
  transition: transform 0.16s ease;
}
.tree-chevron.is-open {
  transform: rotate(90deg);
}
.tree-folder-icon {
  font-size: 15px;
  flex: none;
  margin-top: 1px;
  color: #607282;
}
.tree-folder-icon.is-archive-icon,
.tree-item.active .tree-folder-icon,
.tree-item.active .tree-toggle {
  color: var(--c-blue, var(--brand-primary, #284b9a));
}
@media (min-width: 801px) and (max-width: 1180px) {
  .tree-link {
    padding-right: 5px;
  }
  .panel-head {
    padding: 0 12px;
  }
}
@media (max-width: 800px) {
  .panel-head {
    height: 45px;
    padding: 0 12px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .tree-chevron {
    transition: none;
  }
}
@media (forced-colors: active) {
  .tree-type-tag {
    forced-color-adjust: none;
    border: 1px solid ButtonText;
  }
}
</style>
