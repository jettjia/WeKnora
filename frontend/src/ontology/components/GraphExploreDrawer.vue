<template>
    <!-- 图谱探索全屏抽屉(§5.4,v1.17 纯本域子图):当前域静态锚定,跨域一律不进画布 -->
    <t-drawer :visible="visible" size="100%" @update:visible="emit('update:visible', $event)" :header="t('kg.dw.graphInfo') + ' · ' + (domainName || '')" :footer="false">
        <div class="gx-body">
            <div class="gx-toolbar">
                <t-tag theme="primary" variant="light">{{ t('kg.dw.overview') }}: {{ domainName }}</t-tag>
                <t-input v-model="keyword" class="gx-search" :placeholder="t('kg.common.search')" clearable />
            </div>

            <svg class="gx-canvas" viewBox="0 0 800 480">
                <!-- 空域引导态(设计行为:新建/复制域尚未发布抽取时) -->
                <g v-if="!nodes.length">
                    <text x="400" y="220" text-anchor="middle" class="gx-empty-title">{{ t('kg.common.empty') }}</text>
                    <text x="400" y="248" text-anchor="middle" class="gx-empty-sub">{{ t('kg.engine.note') }}</text>
                </g>
                <g v-for="e in edges" :key="e.id">
                    <line :x1="e.x1" :y1="e.y1" :x2="e.x2" :y2="e.y2" class="gx-edge" />
                </g>
                <g v-for="n in nodes" :key="n.id" :transform="`translate(${n.x},${n.y})`" class="gx-node"
                    @click="selected = n">
                    <circle r="22" class="gx-node__circle" />
                    <text y="4" text-anchor="middle" class="gx-node__label">{{ n.label.slice(0, 4) }}</text>
                    <text y="38" text-anchor="middle" class="gx-node__name">{{ n.label }}</text>
                </g>
            </svg>

            <div v-if="selected" class="gx-detail">
                <div class="gx-detail__head">
                    <b>{{ selected.label }}</b>
                    <t-button variant="text" size="small" @click="selected = null">×</t-button>
                </div>
                <p class="gx-note">{{ t('kg.engine.note') }}</p>
            </div>
        </div>
    </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import * as api from '../api'

const props = defineProps<{ visible: boolean; domainId: string }>()
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>()
const { t } = useI18n()

interface GNode {
    id: string
    label: string
    x: number
    y: number
}
interface GEdge {
    id: string
    x1: number
    y1: number
    x2: number
    y2: number
}

const domainName = ref('')
const keyword = ref('')
const selected = ref<GNode | null>(null)

// 纯本域子图:节点=本域对象(实例抽取批次 7/8 接入后替换为引擎图查询),布局为环形
const nodes = computed<GNode[]>(() => {
    return objects.value.map((o, i) => {
        const angle = (2 * Math.PI * i) / Math.max(objects.value.length, 1)
        return { id: o.id, label: o.name, x: 400 + 170 * Math.cos(angle), y: 240 + 150 * Math.sin(angle) }
    }).filter((n) => !keyword.value || n.label.toLowerCase().includes(keyword.value.toLowerCase()))
})
const edges = computed<GEdge[]>(() => {
    const pos = new Map(nodes.value.map((n) => [n.id, n]))
    return relations.value
        .filter((r) => pos.has(r.fromObjectId) && pos.has(r.toObjectId))
        .map((r) => ({
            id: r.id, x1: pos.get(r.fromObjectId)!.x, y1: pos.get(r.fromObjectId)!.y,
            x2: pos.get(r.toObjectId)!.x, y2: pos.get(r.toObjectId)!.y,
        }))
})

const objects = ref<api.OntObject[]>([])
const relations = ref<api.Relation[]>([])

watch(() => [props.visible, props.domainId], async ([v]) => {
    if (!v) return
    selected.value = null
    const domains = (await api.listDomains()) || []
    domainName.value = domains.find((d) => d.id === props.domainId)?.name || ''
    objects.value = (await api.listObjects(props.domainId)) || []
    relations.value = (await api.listRelations(props.domainId)) || []
})
</script>

<style lang="less" scoped>
.gx-body {
    height: 100%;
    display: flex;
    flex-direction: column;
    gap: 10px;
}

.gx-toolbar {
    display: flex;
    align-items: center;
    gap: 12px;
}

.gx-search {
    width: 260px;
}

.gx-canvas {
    flex: 1;
    border: 1px solid var(--td-component-stroke);
    border-radius: 10px;
    background:
        radial-gradient(circle, var(--td-component-stroke) 1px, transparent 1px) 0 0 / 24px 24px;
}

.gx-node {
    cursor: pointer;

    &__circle {
        fill: color-mix(in srgb, var(--app-accent-purple) 16%, transparent);
        stroke: var(--app-accent-purple);
        stroke-width: 1.4;
    }

    &__label {
        font-size: 11px;
        fill: var(--app-accent-purple);
    }

    &__name {
        font-size: 11px;
        fill: var(--td-text-color-secondary);
    }

    &:hover .gx-node__circle {
        fill: color-mix(in srgb, var(--td-brand-color) 20%, transparent);
        stroke: var(--td-brand-color);
    }
}

.gx-edge {
    stroke: var(--td-component-stroke);
    stroke-width: 1.4;
}

.gx-empty-title {
    fill: var(--td-text-color-secondary);
    font-size: 15px;
}

.gx-empty-sub {
    fill: var(--td-text-color-disabled);
    font-size: 12px;
}

.gx-detail {
    border-top: 1px solid var(--td-component-stroke);
    padding-top: 10px;

    &__head {
        display: flex;
        align-items: center;
        justify-content: space-between;
    }
}

.gx-note {
    color: var(--td-text-color-secondary);
    font-size: 12px;
    margin: 6px 0 0;
}
</style>
