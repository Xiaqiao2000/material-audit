<template>
  <aside class="surface-card folder-panel" aria-label="资料目录与材料集导航">
    <div class="surface-card-header folder-panel-head">
      <span class="surface-card-title">目录 / 材料集</span>
      <div class="folder-panel-actions">
        <button
          type="button"
          class="tree-expand-toggle"
          :disabled="folders.length === 0"
          :title="isTreeExpanded ? '收起子目录' : '展开全部目录'"
          @click="toggleExpandAll"
        >
          {{ isTreeExpanded ? '全部收起' : '全部展开' }}
        </button>
        <el-dropdown trigger="click" @command="(k: FolderKind) => openFolderCreate(k)">
          <el-button size="small" type="primary" plain :icon="FolderAdd">新建</el-button>
          <template #dropdown>
            <el-dropdown-menu>
              <el-dropdown-item command="folder" :icon="Folder">新建目录</el-dropdown-item>
              <el-dropdown-item command="collection" :icon="Collection">新建材料集</el-dropdown-item>
            </el-dropdown-menu>
          </template>
        </el-dropdown>
      </div>
    </div>

    <el-tree
      ref="treeRef"
      v-loading="loading && !ready"
      :data="folderTree"
      node-key="id"
      :current-node-key="selectedFolderId"
      :default-expanded-keys="defaultExpandedKeys"
      :expand-on-click-node="false"
      :indent="0"
      :icon="ArrowRight"
      :props="{ label: 'label', children: 'children' }"
      highlight-current
      class="folder-tree"
      @node-click="onFolderClick"
      @node-expand="onTreeNodeExpandChange"
      @node-collapse="onTreeNodeExpandChange"
    >
      <template #default="{ node, data }">
        <div class="folder-node" :class="{ 'is-open-branch': node.expanded && !node.isLeaf }">
          <el-icon class="folder-node-icon" :class="[`is-${data.kind}`, { 'is-open': data.kind !== 'root' && node.expanded && !node.isLeaf }]">
            <Files v-if="data.kind === 'root'" />
            <FolderOpened v-else-if="node.expanded && !node.isLeaf" />
            <Folder v-else />
          </el-icon>
          <span class="folder-node-label" :title="data.label">{{ data.label }}</span>
          <span v-if="data.kind === 'collection'" class="folder-kind-label">材料集</span>
          <el-dropdown v-if="data.kind !== 'root'" trigger="click" @command="(cmd: string) => onFolderCommand(cmd, data)" @click.stop>
            <button type="button" class="folder-node-more" aria-label="目录操作" @click.stop>
              <el-icon><MoreFilled /></el-icon>
            </button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="child-folder" :icon="Folder">新建子目录</el-dropdown-item>
                <el-dropdown-item command="child-collection" :icon="Collection">新建子材料集</el-dropdown-item>
                <el-dropdown-item command="edit" :icon="Edit" divided>重命名 / 调整父级</el-dropdown-item>
                <el-dropdown-item command="delete" :icon="Delete"><span class="text-danger">删除</span></el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </template>
    </el-tree>

    <div class="folder-panel-foot mono-text tabular-nums">
      <span>目录 {{ folderStats.folders }}</span>
      <span class="dot-sep">·</span>
      <span>材料集 {{ folderStats.collections }}</span>
    </div>

    <el-dialog
      v-model="folderDialog.visible"
      :title="folderDialog.mode === 'create' ? (folderDialog.kind === 'collection' ? '新建材料集' : '新建目录') : '重命名 / 调整父级'"
      :width="isCompactViewport ? '92vw' : '460px'"
      append-to-body
      destroy-on-close
    >
      <el-form label-width="84px" @submit.prevent>
        <el-form-item label="名称" required>
          <el-input v-model="folderDialog.name" maxlength="100" show-word-limit placeholder="请输入名称" />
        </el-form-item>
        <el-form-item label="类型">
          <el-radio-group v-model="folderDialog.kind">
            <el-radio-button value="folder">目录</el-radio-button>
            <el-radio-button value="collection">材料集</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="父级">
          <el-select v-model="folderDialog.parent_id" filterable style="width: 100%">
            <el-option label="（根目录）" value="" />
            <el-option v-for="opt in parentOptions" :key="opt.value" :label="opt.label" :value="opt.value" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="folderDialog.visible = false">取消</el-button>
        <el-button type="primary" :loading="folderSaving" @click="submitFolder">保存</el-button>
      </template>
    </el-dialog>
  </aside>
</template>

<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox, type ElTree } from 'element-plus'
import { ArrowRight, Collection, Delete, Edit, Files, Folder, FolderAdd, FolderOpened, MoreFilled } from '@element-plus/icons-vue'
import { ApiError, getErrorMessage as errMsg } from '@/api/http'
import { createFolder, deleteFolder, updateFolder } from '@/api/materials'
import type { FolderItem } from '@/api/types'
import { ROOT_KEY, buildFolderTree, flattenFolderOptions, type FolderKind, type FolderTreeNode, type SelectOption } from './materialsShared'

interface TreeStoreMapNode {
  expanded: boolean
  isLeaf?: boolean
  childNodes: TreeStoreMapNode[]
  expand: (callback?: (() => void) | null, expandParent?: boolean) => void
  collapse: () => void
}

const props = defineProps<{
  folders: FolderItem[]
  loading: boolean
  ready: boolean
  selectedFolderId: string
  isCompactViewport: boolean
  accountEpoch: number
}>()

const emit = defineEmits<{
  select: [folderId: string]
  created: [folderId: string]
  updated: []
  deleted: [folderId: string]
}>()

const treeRef = ref<InstanceType<typeof ElTree>>()
const expandedKeysSet = reactive(new Set<string>([ROOT_KEY]))
let treeExpansionSeeded = false
let prevFolderIds = new Set<string>()
let lastAutoExpandId = ''
let lastAutoExpandAt = 0

const folderStats = computed(() => {
  let folders = 0
  let collections = 0
  for (const f of props.folders) {
    if (f.kind === 'collection') collections += 1
    else folders += 1
  }
  return { folders, collections }
})

const folderTree = computed<FolderTreeNode[]>(() => buildFolderTree(props.folders))

const collapsibleFolderIds = computed<string[]>(() => {
  const ids: string[] = []
  const walk = (list: FolderTreeNode[]): void => {
    for (const n of list) {
      if (n.id !== ROOT_KEY && n.children.length > 0) ids.push(n.id)
      if (n.children.length > 0) walk(n.children)
    }
  }
  walk(folderTree.value)
  return ids
})

const defaultExpandedKeys = computed<string[]>(() => Array.from(expandedKeysSet))
const isTreeExpanded = computed<boolean>(() =>
  collapsibleFolderIds.value.length > 0
    ? collapsibleFolderIds.value.some((id) => expandedKeysSet.has(id))
    : expandedKeysSet.has(ROOT_KEY),
)

const getTreeNodesMap = () =>
  (treeRef.value as unknown as { store?: { nodesMap?: Record<string, TreeStoreMapNode> } } | undefined)?.store?.nodesMap

function setNodeExpanded(map: Record<string, TreeStoreMapNode> | undefined, id: string, expand: boolean, expandParent = false): void {
  const target = map?.[id]
  if (expand) {
    if (target) { target.expanded = true; target.expand(null, expandParent) }
    expandedKeysSet.add(id)
  } else {
    if (target) { target.collapse(); target.expanded = false }
    expandedKeysSet.delete(id)
  }
}

function onTreeNodeExpandChange(): void {
  void nextTick(() => {
    const map = getTreeNodesMap()
    if (!map) return
    expandedKeysSet.clear()
    for (const [key, n] of Object.entries(map)) if (n.expanded) expandedKeysSet.add(key)
  })
}

function toggleExpandAll(): void {
  const map = getTreeNodesMap()
  const branchIds = collapsibleFolderIds.value
  if (branchIds.length > 0) {
    const shouldExpand = !isTreeExpanded.value
    setNodeExpanded(map, ROOT_KEY, true)
    for (const id of branchIds) setNodeExpanded(map, id, shouldExpand, shouldExpand)
  } else {
    setNodeExpanded(map, ROOT_KEY, !expandedKeysSet.has(ROOT_KEY))
  }
}

function onFolderClick(data: FolderTreeNode, node: TreeStoreMapNode): void {
  const wasSelected = props.selectedFolderId === data.id
  const hasChildren = !node.isLeaf && node.childNodes.length > 0
  const now = Date.now()
  if (data.id === ROOT_KEY) {
    if (!node.expanded && hasChildren) { node.expanded = true; node.expand(); expandedKeysSet.add(ROOT_KEY) }
  } else if (hasChildren) {
    if (!node.expanded) {
      node.expanded = true; node.expand(null, true); expandedKeysSet.add(data.id)
      lastAutoExpandId = data.id; lastAutoExpandAt = now
    } else if (wasSelected && !(lastAutoExpandId === data.id && now - lastAutoExpandAt < 320)) {
      node.collapse(); node.expanded = false; expandedKeysSet.delete(data.id)
    }
  }
  if (!wasSelected) emit('select', data.id)
}

async function applyTreeExpansion(nextFolders: FolderItem[]): Promise<void> {
  if (!treeExpansionSeeded && props.ready) {
    expandedKeysSet.add(ROOT_KEY)
    for (const id of collapsibleFolderIds.value) expandedKeysSet.add(id)
    treeExpansionSeeded = true
  } else if (treeExpansionSeeded) {
    const validIds = new Set<string>([ROOT_KEY, ...nextFolders.map((f) => f.id)])
    for (const existing of Array.from(expandedKeysSet)) if (!validIds.has(existing)) expandedKeysSet.delete(existing)
    for (const f of nextFolders) {
      if (!prevFolderIds.has(f.id) && f.parent_id) {
        expandedKeysSet.add(ROOT_KEY); expandedKeysSet.add(f.parent_id)
      }
    }
  }
  prevFolderIds = new Set(nextFolders.map((f) => f.id))
  await nextTick()
  const map = getTreeNodesMap()
  if (map) {
    for (const [key, n] of Object.entries(map)) {
      if (expandedKeysSet.has(key) && !n.isLeaf && !n.expanded) { n.expanded = true; n.expand(null, true) }
    }
  }
  treeRef.value?.setCurrentKey(props.selectedFolderId)
}

watch([() => props.folders, () => props.ready], ([nextFolders]) => { void applyTreeExpansion(nextFolders) }, { flush: 'post' })
watch(() => props.selectedFolderId, (id) => { void nextTick(() => treeRef.value?.setCurrentKey(id)) })
watch(() => props.accountEpoch, () => {
  treeExpansionSeeded = false; prevFolderIds = new Set()
  expandedKeysSet.clear(); expandedKeysSet.add(ROOT_KEY); folderDialog.visible = false
})

const folderDialog = reactive({ visible: false, mode: 'create' as 'create' | 'edit', id: '', name: '', parent_id: '', kind: 'folder' as FolderKind })
const folderSaving = ref(false)

const parentOptions = computed<SelectOption[]>(() => {
  if (folderDialog.mode !== 'edit' || !folderDialog.id) return flattenFolderOptions(folderTree.value)
  const exclude = new Set<string>([folderDialog.id])
  let grew = true
  while (grew) {
    grew = false
    for (const f of props.folders) {
      if (f.parent_id && exclude.has(f.parent_id) && !exclude.has(f.id)) { exclude.add(f.id); grew = true }
    }
  }
  return flattenFolderOptions(folderTree.value, exclude)
})

function openFolderCreate(kind: FolderKind, parentId?: string): void {
  Object.assign(folderDialog, {
    mode: 'create', id: '', name: '', kind,
    parent_id: parentId ?? (props.selectedFolderId !== ROOT_KEY ? props.selectedFolderId : ''),
    visible: true,
  })
}

function openFolderEdit(node: FolderTreeNode): void {
  Object.assign(folderDialog, {
    mode: 'edit', id: node.id, name: node.label,
    kind: node.kind === 'collection' ? 'collection' : 'folder',
    parent_id: node.parent_id, visible: true,
  })
}

async function submitFolder(): Promise<void> {
  const name = folderDialog.name.trim()
  if (!name) { ElMessage.warning('请输入名称'); return }
  folderSaving.value = true
  try {
    const payload = { name, parent_id: folderDialog.parent_id, kind: folderDialog.kind }
    if (folderDialog.mode === 'create') {
      const created = await createFolder(payload)
      ElMessage.success('已创建')
      folderDialog.visible = false
      emit('created', created.id)
    } else {
      await updateFolder(folderDialog.id, payload)
      ElMessage.success('已保存')
      folderDialog.visible = false
      emit('updated')
    }
  } catch (e) {
    ElMessage.error(errMsg(e, '保存失败'))
  } finally {
    folderSaving.value = false
  }
}

async function removeFolder(node: FolderTreeNode): Promise<void> {
  const kind = node.kind === 'collection' ? '材料集' : '目录'
  try {
    await ElMessageBox.confirm(`确定删除${kind}「${node.label}」吗？请先移出其中的文件和子目录。`, '删除' + kind, {
      type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消',
    })
  } catch { return }
  try {
    await deleteFolder(node.id)
    ElMessage.success('已删除')
    emit('deleted', node.id)
  } catch (e) {
    if (e instanceof ApiError && e.httpStatus === 409) {
      await ElMessageBox.alert(e.message || '该目录非空：请先移走或删除其中的子目录与资料后再删除。', '无法删除非空目录', {
        type: 'warning', confirmButtonText: '知道了',
      }).catch(() => undefined)
    } else {
      ElMessage.error(errMsg(e, '删除失败'))
    }
  }
}

function onFolderCommand(cmd: string, node: FolderTreeNode): void {
  if (cmd === 'child-folder') openFolderCreate('folder', node.id)
  else if (cmd === 'child-collection') openFolderCreate('collection', node.id)
  else if (cmd === 'edit') openFolderEdit(node)
  else if (cmd === 'delete') void removeFolder(node)
}
</script>

<style scoped>
.folder-panel {
  position: sticky; top: 16px; max-height: calc(100vh - 124px);
  display: flex; flex-direction: column; padding: 14px; border-color: var(--border-light, #d8dce3);
}
.folder-panel-head { padding-bottom: 10px; margin-bottom: 8px; border-bottom: 1px solid var(--border-light, #d8dce3); gap: 8px; }
.folder-panel-actions { display: inline-flex; align-items: center; gap: 6px; }
.tree-expand-toggle {
  appearance: none; background: transparent; border: 1px solid transparent; border-radius: var(--radius-sm, 4px);
  padding: 3px 6px; font-size: 12px; line-height: 1.4; color: var(--text-muted, #646973); cursor: pointer; white-space: nowrap;
  transition: color 0.14s ease, background-color 0.14s ease, border-color 0.14s ease;
}
.tree-expand-toggle:focus:not(:focus-visible) { outline: none; }
.tree-expand-toggle:hover:not(:disabled) {
  color: var(--brand-primary, #284b9a); background: var(--brand-primary-soft, #ebf0fa); border-color: var(--brand-primary-border, #bac8e8);
}
.tree-expand-toggle:disabled { opacity: 0.45; cursor: not-allowed; }

.folder-tree { background: transparent; flex: 1; overflow: auto; }
.folder-tree :deep(.el-tree-node__content) {
  height: 34px; padding-right: 4px; border-radius: var(--radius-sm, 4px); border-left: 2px solid transparent;
  background-color: transparent; cursor: pointer; user-select: none; transition: background-color 0.14s ease, color 0.14s ease;
}
.folder-tree :deep(.el-tree-node:not(.is-current) > .el-tree-node__content:hover) { background-color: var(--bg-subtle, #f0f2f5); }
.folder-tree :deep(.el-tree-node.is-current > .el-tree-node__content),
.folder-tree :deep(.el-tree-node.is-current > .el-tree-node__content:hover) {
  background-color: var(--brand-primary-soft, #ebf0fa); border-left-color: var(--brand-primary, #284b9a);
}
.folder-tree :deep(.is-current > .el-tree-node__content .folder-node-label) { color: var(--brand-primary, #284b9a); font-weight: 600; }
.folder-tree :deep(.el-tree-node__expand-icon) {
  width: 22px; height: 22px; padding: 0; margin-right: 2px; font-size: 14px; color: var(--text-muted, #646973);
  border-radius: var(--radius-sm, 4px); flex-shrink: 0; transition: transform 0.16s ease, color 0.14s ease;
}
.folder-tree :deep(.el-tree-node__expand-icon:hover) { color: var(--brand-primary, #284b9a); background-color: transparent; }
.folder-tree :deep(.el-tree-node__expand-icon.expanded) { transform: rotate(90deg); color: var(--text-secondary, #3f3f46); }
.folder-tree :deep(.el-tree-node__expand-icon.is-leaf) { color: transparent; pointer-events: none; visibility: hidden; }
.folder-tree :deep(.el-tree-node__children) { margin-left: 11px; padding-left: 9px; border-left: 1px solid var(--border-light, #d8dce3); }

.folder-node { display: flex; align-items: center; gap: 6px; flex: 1; min-width: 0; padding-right: 2px; }
.folder-node-icon { color: var(--text-muted, #646973); font-size: 15px; flex-shrink: 0; transition: color 0.14s ease; }
.folder-node-icon.is-folder { color: var(--text-secondary, #3f3f46); }
.folder-node-icon.is-collection, .folder-node-icon.is-root, .folder-node-icon.is-open { color: var(--brand-primary, #284b9a); }
.folder-node-label { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; color: var(--text-primary, #18181b); }
.folder-kind-label {
  padding: 0 5px; font-size: 11px; line-height: 1.5; color: var(--text-muted, #646973);
  border: 1px solid var(--border-light, #d8dce3); border-radius: var(--radius-sm, 4px); flex-shrink: 0;
}
.folder-node-more {
  display: inline-flex; align-items: center; justify-content: center; background: transparent; border: 0;
  color: var(--text-muted, #646973); opacity: 0; transition: opacity 0.14s ease, color 0.14s ease;
  cursor: pointer; padding: 3px; border-radius: var(--radius-sm, 4px);
}
.folder-node-more:hover, .folder-node-more:focus-visible { color: var(--text-primary, #18181b); opacity: 1; }
.folder-tree :deep(.el-tree-node__content:hover) .folder-node-more,
.folder-tree :deep(.is-current > .el-tree-node__content) .folder-node-more { opacity: 1; }

.folder-panel-foot {
  margin-top: 10px; padding-top: 8px; border-top: 1px solid var(--border-light, #d8dce3);
  font-size: 11.5px; color: var(--text-muted, #646973); display: flex; align-items: center; gap: 6px;
}

@media (forced-colors: active) {
  .tree-expand-toggle { border: 1px solid CanvasText; }
  .folder-tree :deep(.el-tree-node__children) { border-left-color: GrayText; }
  .folder-tree :deep(.is-current > .el-tree-node__content) { outline: 1px solid Highlight; border-left-color: Highlight; }
}
@media (max-width: 1380px) and (min-width: 961px) {
  .folder-panel { padding: 10px; }
  .folder-panel-head { gap: 4px; }
  .folder-panel-head .surface-card-title { font-size: 13.5px; }
}
@media (max-width: 960px) { .folder-panel { position: static; max-height: 260px; } }
</style>
