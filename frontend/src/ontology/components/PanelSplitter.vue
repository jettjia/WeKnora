<template>
  <div class="psplit" :class="{ 'is-active': dragging }" @pointerdown.stop.prevent="start" />
</template>

<script setup lang="ts">
// 分栏拖拽手柄:side='l' 表示被调面板在手柄右侧(拖右变宽),side='r' 表示在手柄左侧(拖左变宽)。
import { ref } from 'vue'

const props = withDefaults(defineProps<{
  width: number
  min?: number
  max?: number
  side?: 'l' | 'r'
}>(), { min: 200, max: 560, side: 'l' })
const emit = defineEmits<{ (e: 'resize', w: number): void }>()

const dragging = ref(false)

function start(ev: PointerEvent) {
  const startX = ev.clientX
  const orig = props.width
  const dir = props.side === 'l' ? 1 : -1
  dragging.value = true
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
  const onMove = (e: PointerEvent) => {
    const w = orig + dir * (e.clientX - startX)
    emit('resize', Math.round(Math.max(props.min, Math.min(props.max, w))))
  }
  const onUp = () => {
    dragging.value = false
    document.body.style.cursor = ''
    document.body.style.userSelect = ''
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
  }
  window.addEventListener('pointermove', onMove)
  window.addEventListener('pointerup', onUp)
}
</script>

<style lang="less" scoped>
.psplit {
  flex: 0 0 5px;
  width: 5px;
  cursor: col-resize;
  position: relative;
  z-index: 6;
  background: transparent;
  transition: background .15s;
  &::after {
    content: '';
    position: absolute; top: 0; bottom: 0; left: 1.5px; width: 2px;
    background: var(--td-component-stroke, #e7e7e7);
  }
  &:hover::after, &.is-active::after { background: var(--app-accent-purple, #7c4dff); }
}
</style>
