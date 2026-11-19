<script setup lang="ts">
/**
 * 证据面板：回答下方固定区，把口径/范围/数据版本/引用/步骤/用量
 * 从既有事件流里组装出来（utils/evidence.ts 纯函数，不改后端）。
 * agent 时间线的收尾处挂载；纯聊天轮次（buildEvidence 返回 null）不渲染。
 */
import { computed, ref } from 'vue'
import { buildEvidence, formatTokens, type Evidence } from '@/utils/evidence'

const props = defineProps<{ session: any }>()

const evidence = computed<Evidence | null>(() => buildEvidence(props.session))

const expanded = ref(true)
const toggle = () => {
  expanded.value = !expanded.value
}

const COVERAGE_LABEL: Record<string, string> = {
  full: '返回页全量',
  partial: '部分（还有更多行）',
  unknown: '覆盖未知',
}

const caliberText = computed(() => {
  const c = evidence.value?.caliber
  if (!c) return ''
  const parts: string[] = []
  if (c.metrics?.length) parts.push(c.metrics.join(' · '))
  if (c.rowCoverage) parts.push(COVERAGE_LABEL[c.rowCoverage] || c.rowCoverage)
  return parts.join(' · ')
})

const scopeText = computed(() => {
  const c = evidence.value?.caliber
  if (!c) return ''
  const parts = [...c.rowScope]
  if (parts.length) parts.push('行级策略已应用')
  if (c.scopeNote) parts.push(c.scopeNote)
  return parts.join('；')
})

const dataText = computed(() => {
  const c = evidence.value?.caliber
  if (!c) return ''
  const parts: string[] = []
  if (c.modelVersion) parts.push(`模型版本 ${c.modelVersion.slice(0, 8)}`)
  if (c.observedAt) parts.push(`观察于 ${c.observedAt}`)
  return parts.join(' · ')
})

const usageText = computed(() => {
  const u = evidence.value?.usage
  const parts: string[] = []
  const tokens = (u?.promptTokens || 0) + (u?.completionTokens || 0)
  if (tokens > 0) parts.push(`${formatTokens(tokens)} tokens`)
  const totalMs = evidence.value?.totalMs
  if (totalMs && totalMs > 0) parts.push(totalMs >= 1000 ? `${(totalMs / 1000).toFixed(1)}s` : `${totalMs}ms`)
  return parts.join(' · ')
})

const stepTitle = (step: Evidence['steps'][number]): string => {
  const args = step.argsHuman.slice(0, 2).join(' · ')
  return args || step.tool
}

const stepMeta = (step: Evidence['steps'][number]): string => {
  const parts: string[] = []
  if (typeof step.rowCount === 'number') parts.push(`${step.rowCount} 行`)
  if (typeof step.durationMs === 'number') {
    parts.push(step.durationMs >= 1000 ? `${(step.durationMs / 1000).toFixed(1)}s` : `${step.durationMs}ms`)
  }
  return parts.join(' · ')
}
</script>

<template>
  <div v-if="evidence" class="evidence-panel" data-testid="evidence-panel">
    <button type="button" class="evidence-header" :aria-expanded="expanded" @click.stop="toggle">
      <span class="evidence-title">证据</span>
      <span v-if="caliberText && !expanded" class="evidence-brief">{{ caliberText }}</span>
      <svg class="evidence-chevron" :class="{ 'is-open': expanded }" viewBox="0 0 16 16" width="14" height="14">
        <path d="M3 6l5 5 5-5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
      </svg>
    </button>
    <div v-if="expanded" class="evidence-body">
      <div v-if="caliberText" class="evidence-row">
        <span class="evidence-key">口径</span>
        <span class="evidence-value">{{ caliberText }}</span>
      </div>
      <div v-if="scopeText" class="evidence-row">
        <span class="evidence-key">范围</span>
        <span class="evidence-value">{{ scopeText }}</span>
      </div>
      <div v-if="dataText" class="evidence-row">
        <span class="evidence-key">数据</span>
        <span class="evidence-value">{{ dataText }}</span>
      </div>
      <div v-if="evidence.citations.length" class="evidence-row">
        <span class="evidence-key">引用</span>
        <span class="evidence-value">
          <span v-for="(c, i) in evidence.citations" :key="i" class="evidence-citation">《{{ c.title }}》</span>
        </span>
      </div>
      <div v-if="evidence.steps.length" class="evidence-row evidence-steps">
        <span class="evidence-key">步骤</span>
        <ul class="evidence-step-list">
          <li v-for="s in evidence.steps" :key="s.toolCallId" :class="{ 'is-failed': !s.ok }">
            <span class="evidence-step-dot" :class="s.ok ? 'ok' : 'fail'"></span>
            <span class="evidence-step-tool">{{ s.tool }}</span>
            <span class="evidence-step-args">{{ stepTitle(s) }}</span>
            <span v-if="stepMeta(s)" class="evidence-step-meta">{{ stepMeta(s) }}</span>
            <span v-if="!s.ok && s.error" class="evidence-step-error">
              {{ s.error.code ? `${s.error.code}：` : '' }}{{ s.error.message }}
            </span>
          </li>
        </ul>
      </div>
      <div v-if="usageText" class="evidence-row">
        <span class="evidence-key">用量</span>
        <span class="evidence-value">{{ usageText }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped lang="less">
.evidence-panel {
  margin: 8px 0 4px 30px;
  border: 1px solid var(--td-border-level-1-color, #e7e7e7);
  border-radius: 8px;
  background: var(--td-bg-color-secondarycontainer, #fafafa);
  font-size: 12px;
  overflow: hidden;
}

.evidence-header {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 7px 10px;
  border: none;
  background: transparent;
  cursor: pointer;
  color: var(--td-text-color-secondary);
  text-align: left;

  &:hover {
    color: var(--td-text-color-primary);
  }
}

.evidence-title {
  font-weight: 600;
  color: var(--td-text-color-primary);
}

.evidence-brief {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.evidence-chevron {
  margin-left: auto;
  transition: transform 0.15s ease;

  &.is-open {
    transform: rotate(180deg);
  }
}

.evidence-body {
  padding: 2px 10px 8px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.evidence-row {
  display: flex;
  align-items: baseline;
  gap: 8px;
  line-height: 20px;
}

.evidence-key {
  flex: none;
  width: 30px;
  color: var(--td-text-color-secondary);
}

.evidence-value {
  color: var(--td-text-color-primary);
  word-break: break-all;
}

.evidence-citation + .evidence-citation {
  margin-left: 6px;
}

.evidence-steps {
  align-items: flex-start;
}

.evidence-step-list {
  flex: 1;
  margin: 0;
  padding: 0;
  list-style: none;
  display: flex;
  flex-direction: column;
  gap: 2px;

  li {
    display: flex;
    align-items: baseline;
    gap: 6px;
    flex-wrap: wrap;
  }

  .is-failed .evidence-step-tool,
  .is-failed .evidence-step-args {
    color: var(--td-error-color);
  }
}

.evidence-step-dot {
  flex: none;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  align-self: center;

  &.ok {
    background: var(--td-success-color);
  }

  &.fail {
    background: var(--td-error-color);
  }
}

.evidence-step-tool {
  font-family: monospace;
  color: var(--td-text-color-secondary);
}

.evidence-step-args {
  color: var(--td-text-color-primary);
  max-width: 420px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.evidence-step-meta {
  margin-left: auto;
  color: var(--td-text-color-placeholder);
}

.evidence-step-error {
  color: var(--td-error-color);
}
</style>
