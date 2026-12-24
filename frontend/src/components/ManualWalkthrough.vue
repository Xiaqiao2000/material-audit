<script setup lang="ts">
import { computed, ref } from 'vue'
import { caseTitle, manualDemos } from '@/views/manualCase'

const props = defineProps<{ name: keyof typeof manualDemos }>()
const steps = computed(() => manualDemos[props.name])
const step = ref(0)
const current = computed(() => steps.value[step.value]!)
</script>

<template>
  <section class="walkthrough" data-manual-demo aria-label="脱敏案例分步演示">
    <header><h3>{{ caseTitle }}</h3><span>脱敏演示 · 不提交数据</span></header>
    <div class="scene">
      <nav aria-label="演示步骤">
        <button v-for="([title], index) in steps" :key="title" type="button"
          :aria-current="index === step ? 'step' : undefined" @click="step = index">
          <i>{{ index + 1 }}</i>{{ title }}
        </button>
      </nav>
      <div class="frame" aria-live="polite">
        <div class="example"><strong>{{ current[1] }}</strong><span>{{ current[2] }}</span></div>
        <p>{{ current[3] }}</p>
        <div class="controls">
          <span>第 {{ step + 1 }} / {{ steps.length }} 步</span>
          <el-button size="small" :disabled="!step" @click="step--">上一步</el-button>
          <el-button size="small" type="primary" plain @click="step = (step + 1) % steps.length">
            {{ step === steps.length - 1 ? '重新演示' : '下一步' }}
          </el-button>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.walkthrough { border: 1px solid var(--brand-primary-border, #c4d2eb); border-radius: 6px; overflow: hidden; background: #f4f7fc; }
header, .example, .controls { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
header { padding: 12px 16px 10px; justify-content: space-between; }
h3 { font-size: 14px; color: var(--brand-primary); margin: 0; }
header span, .controls span { color: var(--text-muted); font-size: 12px; }
.scene { display: grid; grid-template-columns: minmax(158px, 25%) 1fr; gap: 12px; padding: 0 12px 12px; }
nav { display: grid; align-content: center; gap: 4px; }
nav button { display: flex; align-items: center; text-align: left; gap: 8px; padding: 8px; color: var(--text-secondary); font: inherit; font-size: 13px; background: none; border: none; border-radius: 4px; cursor: pointer; }
i { display: grid; place-items: center; font-size: 11px; font-style: normal; width: 19px; height: 19px; border-radius: 50%; background: #fff; border: 1px solid var(--brand-primary-border, #c4d2eb); }
nav button:hover, nav button[aria-current] { color: var(--brand-primary); background: #e1eafb; font-weight: 600; }
nav button[aria-current] i { background: var(--brand-primary); color: #fff; border-color: transparent; }
.frame { background: #fff; border: 1px solid var(--border-light); border-radius: 5px; padding: 12px 14px; display: grid; grid-template-rows: auto 1fr auto; }
.example { justify-content: space-between; }
.example span { font-size: 12px; color: var(--brand-primary); padding: 1px 7px; background: var(--brand-primary-soft); border-radius: 4px; }
.frame p { font-size: 13px; margin: 8px 0 12px; color: var(--text-secondary); }
.controls span { margin-right: auto; }
.controls .el-button { margin: 0; }
</style>
