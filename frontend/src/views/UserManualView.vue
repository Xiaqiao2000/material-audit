<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowRight, Search } from '@element-plus/icons-vue'
import { useAuthStore } from '@/stores/auth'
import ManualWalkthrough from '@/components/ManualWalkthrough.vue'
import { adminManualModule, manualModules, type ManualRole } from './manualContent'
import { caseTitle, manualDemos } from './manualCase'

const auth = useAuthStore()
const route = useRoute()
const router = useRouter()
const openedInNewTab = Boolean(window.opener)
if (openedInNewTab) window.opener = null
const modules = computed(() => auth.isAdmin
  ? [...manualModules, adminManualModule(auth.isSharedWorkspace)]
  : manualModules)
const byName = computed(() => new Map<string, string>(modules.value.map(item => [item.name, item.title])))
const roles: ManualRole[] = ['经办人', '项目经理', '管理员']
const role = ref<ManualRole | ''>('')
const query = ref('')
const selectedResult = ref('')
watch([query, role], () => { selectedResult.value = '' })
const flow = [
  ['center-projects', '登记项目', '经理 / 管理员'],
  ['materials', '归集资料', '经办人'],
  ['contract-rules', '确认合同规则', '项目经理'],
  ['audit-execute', '执行自检', '经办人'],
  ['audit-reports', '核证送审', '经办人'],
  ['approvals', '签批或退回', '项目经理'],
] as const

function normalize(text: string) {
  return text.toLowerCase().replace(/\s+/g, '')
}
const matched = computed(() => {
  const words = query.value.trim().split(/\s+/).map(normalize)
  const matches = modules.value.filter(item => {
    if (role.value && !item.roles.includes(role.value)) return false
    const text = normalize([item.title, item.entry, item.before, item.done, ...item.steps, ...item.faq,
      ...item.roles, ...item.related.map(([, description]) => description), caseTitle, ...manualDemos[item.name].flat()].join(' '))
    return words.every(word => text.includes(word))
  })
  const titleMatch = (title: string) => Number(words.every(word => normalize(title).includes(word)))
  return matches.sort((a, b) => titleMatch(b.title) - titleMatch(a.title))
})
const current = computed(() => {
  let name = query.value.trim() ? selectedResult.value : route.query.module
  if (name === 'audit-report') name = 'audit-reports'
  if (name === 'contract-templates') name = 'rules'
  if (name === 'approval-detail') name = 'approvals'
  return matched.value.find(item => item.name === name) ?? matched.value[0]
})
function reset() {
  role.value = ''
  query.value = ''
}
function openTopic(name: string) {
  reset()
  void router.push({ name: 'user-manual', query: { module: name } })
}
function closeManual() {
  window.close()
}
const content = ref<HTMLElement>()
watch(() => current.value?.name, () => {
  if (content.value && content.value.getBoundingClientRect().top < 0) {
    content.value.scrollIntoView({ block: 'start' })
  }
}, { flush: 'post' })
</script>

<template>
  <article class="page-container manual-page">
    <header class="page-header">
      <div class="page-header-left"><h1>使用手册</h1></div>
      <el-button v-if="openedInNewTab" @click="closeManual">关闭手册，返回原页</el-button>
      <router-link v-else to="/workbench">返回工作台</router-link>
    </header>

    <section class="surface-card process" aria-labelledby="process-title">
      <div class="process-title">
        <h2 id="process-title">项目验收流程</h2>
        <span>点击步骤查看操作说明</span>
      </div>
      <ol class="flow">
        <li v-for="([name, title, owner], index) in flow" :key="name">
          <button type="button" :class="{ selected: current?.name === name }" @click="openTopic(name)">
            <strong>{{ title }}</strong><small>{{ owner }}</small>
          </button>
          <el-icon v-if="index < flow.length - 1" aria-hidden="true"><ArrowRight /></el-icon>
        </li>
      </ol>
      <div class="branches">
        <span>退回整改 → <button type="button" @click="openTopic('supplement')">补件重送</button> → 经理复核</span>
        <span>初审批准 → 上传签章终稿 → <button type="button" @click="openTopic('reaudit')">新版材料复核</button></span>
        <span>单份文件 → <button type="button" @click="openTopic('center-documents')">文档审核</button> → 手动送审</span>
      </div>
    </section>

    <div class="manual-tools">
      <div role="group" aria-label="按角色查看">
        <button type="button" :aria-pressed="!role" @click="role = ''">全部</button>
        <button v-for="r in roles" :key="r" type="button" :aria-pressed="role === r" @click="role = r">{{ r }}</button>
      </div>
      <el-input v-model="query" clearable :prefix-icon="Search" placeholder="搜索操作、问题或案例" aria-label="搜索使用手册" />
    </div>
    <div class="manual-layout">
      <nav aria-label="手册模块" class="manual-nav surface-card">
        <h2>操作目录 <span>{{ matched.length }}</span></h2>
        <router-link v-for="item in matched" :key="item.name"
          :to="{ name: 'user-manual', query: { module: item.name } }"
          @click="selectedResult = item.name"
          :aria-current="item.name === current?.name ? 'page' : undefined"
          :class="{ selected: item.name === current?.name }">
          {{ item.title }}
        </router-link>
      </nav>
      <section v-if="current" ref="content" class="surface-card manual-content" aria-labelledby="manual-module-title">
        <header class="module-header">
          <h2 id="manual-module-title">{{ current.title }}</h2>
          <router-link class="business-link" :to="{ name: current.route || current.name }">
            打开{{ byName.get(current.route || current.name) }} <el-icon aria-hidden="true"><ArrowRight /></el-icon>
          </router-link>
        </header>
        <dl class="context">
          <dt>操作入口</dt><dd>{{ current.entry }}</dd>
          <dt>开始前</dt><dd>{{ current.before }}</dd>
        </dl>
        <ol class="manual-steps">
          <li v-for="step in current.steps" :key="step">{{ step }}</li>
        </ol>
        <div class="finish"><strong>完成标志</strong><span>{{ current.done }}</span></div>
        <ManualWalkthrough :key="current.name" :name="current.name" />
        <section class="faq">
          <h3>常见问题</h3>
          <strong>{{ current.faq[0] }}</strong>
          <p>{{ current.faq[1] }}</p>
        </section>
        <section class="related">
          <h3>关联操作</h3>
          <dl>
            <template v-for="[name, explanation] in current.related" :key="name">
              <dt><button type="button" @click="openTopic(name)">{{ byName.get(name) }}</button></dt>
              <dd>{{ explanation }}</dd>
            </template>
          </dl>
        </section>
      </section>
      <div v-else class="surface-card no-match">
        <el-empty description="未找到匹配的操作，试试其他关键词或角色">
          <el-button @click="reset">清空筛选</el-button>
        </el-empty>
      </div>
    </div>
  </article>
</template>

<style scoped>
.manual-page { max-width: 1280px; margin-inline: auto; }
.manual-page a, .manual-page button { color: var(--brand-primary); }
.manual-page button { cursor: pointer; border: 0; background: none; padding: 0; font: inherit; }
.manual-page button:hover { text-decoration: underline; text-underline-offset: 3px; }
.process { padding: 15px 20px; }
.process-title, .manual-tools, .module-header { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.process h2, .manual-nav h2, .manual-content h3 { font-size: 14px; margin: 0; }
.process-title span, small, .manual-nav h2 span { color: var(--text-muted); font-size: 12px; }
.flow { margin: 12px 0; padding: 0; list-style: none; display: flex; }
.flow li { display: flex; flex: 1; align-items: center; min-width: 0; }
.flow li:last-child { flex: 0.88; }
.flow .el-icon { margin: 0 3px; color: var(--text-muted); }
.flow button { display: grid; flex: 1; gap: 5px; padding: 9px 2px; background: var(--bg-subtle); border-radius: 5px; font-size: 13px; color: var(--text-primary); }
.flow button:hover, .flow button.selected { background: var(--brand-primary-soft); color: var(--brand-primary); text-decoration: none; box-shadow: inset 0 0 0 1px #bed0ed; }
.branches { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 6px 12px; font-size: 12px; color: var(--text-secondary); }
.branches button, .related button { font-weight: 600; }
.manual-tools [role="group"] { display: flex; gap: 3px; border: 1px solid var(--border-light); padding: 3px; border-radius: 6px; background: white; }
.manual-tools button { border-radius: 4px; padding: 5px 14px; color: var(--text-secondary); font-size: 13px; white-space: nowrap; }
.manual-tools button[aria-pressed="true"] { color: white; background: var(--brand-primary); }
.manual-tools .el-input { max-width: 330px; }
.manual-layout { display: grid; grid-template-columns: 184px minmax(0, 1fr); gap: 16px; align-items: start; }
.manual-nav { display: grid; padding: 12px; gap: 2px; position: sticky; top: 8px; max-height: calc(100vh - 96px); overflow: auto; }
.manual-nav h2 { padding: 4px 10px 9px; color: var(--text-secondary); display: flex; justify-content: space-between; }
.manual-nav a { padding: 7px 10px; border-radius: var(--radius-sm); font-size: 13px; color: var(--text-secondary); text-decoration: none; }
.manual-nav a:hover { background: var(--bg-subtle); }
.manual-nav a.selected { color: var(--brand-primary); font-weight: 600; background: var(--brand-primary-soft); }
.manual-content { padding: 20px 24px; font-size: 14px; line-height: 1.65; scroll-margin-top: 12px; }
.module-header h2 { margin: 0; font-size: 19px; }
.business-link { display: inline-flex; align-items: center; gap: 4px; font-size: 13px; text-decoration: none; }
dl { display: grid; grid-template-columns: max-content 1fr; gap: 6px 16px; margin: 12px 0 0; font-size: 13px; }
dt { color: var(--text-muted); }
dd { margin: 0; color: var(--text-secondary); }
.manual-steps { margin: 14px 0; padding-left: 22px; }
.manual-steps li { padding-left: 4px; margin: 6px 0; }
.manual-steps li::marker { color: var(--brand-primary); font-weight: 600; }
.finish { display: flex; gap: 12px; padding: 9px 12px; margin: 10px 0 16px; border-radius: 4px; font-size: 13px; color: #1c654a; background: #edf8f3; }
.finish strong { white-space: nowrap; }
.faq, .related { border-top: 1px solid var(--border-light); padding-top: 14px; margin-top: 16px; font-size: 13px; }
.faq h3 { margin-bottom: 8px; }
.faq p { margin: 4px 0 0; color: var(--text-secondary); }
</style>
