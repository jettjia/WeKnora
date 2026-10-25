<template>
  <div ref="host" class="tscene">
    <!-- 左侧工具条(参照官方:视角/缩放/巡航/全屏) -->
    <div class="tscene__tools">
      <button class="tscene__tool" :title="t('kg.tw.resetView')" @click="resetView"><t-icon name="refresh" /></button>
      <button class="tscene__tool" :title="t('kg.tw.zoomIn')" @click="dolly(-4)"><t-icon name="add" /></button>
      <button class="tscene__tool" :title="t('kg.tw.zoomOut')" @click="dolly(4)"><t-icon name="remove" /></button>
      <button class="tscene__tool" :title="t('kg.tw.autoRotate')" :class="{ 'is-on': isRotating }" @click="toggleRotate">
        <t-icon name="play-circle" />
      </button>
      <button class="tscene__tool" :title="t('kg.sb.full')" @click="sceneFull"><t-icon name="fullscreen" /></button>
    </div>
    <!-- 顶部中左:视角预设 + 实时 HUD -->
    <div class="tscene__views">
      <button v-for="v in views" :key="v.key" class="tscene__view" :class="{ 'is-on': view === v.key }" @click="flyTo(v.key)">{{ v.label }}</button>
    </div>
    <div class="tscene__hud">
      <div class="tscene__hud-title">产线 A</div>
      <div class="tscene__hud-row"><span>{{ t('kg.tw.hudOnline') }}</span>
        <div class="tscene__hud-bar"><i :style="{ width: hudOnline + '%' }" /></div><b>{{ hudOnline }}%</b></div>
      <div class="tscene__hud-row"><span>OEE</span>
        <div class="tscene__hud-bar is-oee"><i :style="{ width: hudOee + '%' }" /></div><b>{{ hudOee }}%</b></div>
    </div>
    <!-- 右上:2D/3D + 小地图(暗色示意) -->
    <div class="tscene__corner">
      <div class="tscene__mode">
        <button :class="{ 'is-on': mode === '2d' }" @click="setMode('2d')">2D</button>
        <button :class="{ 'is-on': mode === '3d' }" @click="setMode('3d')">3D</button>
      </div>
      <canvas ref="miniEl" class="tscene__mini" width="118" height="68" />
    </div>
    <!-- 浮动徽标层 + 设备详情卡 -->
    <div ref="overlay" class="tscene__overlay">
      <div v-if="cardRow" class="tscene__card" :style="cardStyle">
        <div class="tscene__card-h">
          <span class="tscene__card-dot" :class="`is-${cardStatus}`" />
          <span class="tscene__card-name">{{ cardTitle }}</span>
          <span class="tscene__card-tag" :class="`is-${cardStatus}`">{{ statusText(cardStatus) }}</span>
          <button class="tscene__card-x" @click="closeCard"><t-icon name="close" /></button>
        </div>
        <div class="tscene__card-b">
          <div v-for="kv in cardKvs" :key="kv.k" class="tscene__card-kv">
            <span>{{ kv.k }}</span><span :class="{ 'is-num': kv.num }">{{ kv.v }}</span>
          </div>
        </div>
        <div class="tscene__card-f">
          <button class="is-primary" @click="emit('select', cardRow)">{{ t('kg.tw.viewDetail') }}</button>
          <button @click="emit('analyze', cardRow)">{{ t('kg.tw.relatedAnalysis') }}</button>
        </div>
      </div>
    </div>
    <div v-if="!rows.length" class="tscene__empty">{{ t('kg.tw.sceneEmpty') }}</div>
  </div>
</template>

<script setup lang="ts">
// 3D 产线场景(参照官方工业孪生):明亮车间(浅灰地坪+分缝)+白色 CNC(深色观察窗/
// 蓝色腰线/三色灯柱)+橙色机械臂(围栏+黄色警示条)+冲压/装配工位,中央走廊黄色
// 实线+斑马线,顶部行车桁架+风管+吊灯;徽标带状态图标,详情卡玻璃拟态双按钮。
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(defineProps<{
  rows: Array<Record<string, any>>
  labelAttr?: string
  statusAttr?: string
  warnBelow?: number
  viewMode?: '3d' | '2d'
  autoRotate?: boolean
}>(), { autoRotate: false })
const emit = defineEmits<{
  (e: 'select', row: Record<string, any>): void
  (e: 'analyze', row: Record<string, any>): void
}>()
const { t } = useI18n()

const host = ref<HTMLElement>()
const overlay = ref<HTMLElement>()
const miniEl = ref<HTMLCanvasElement>()
const mode = ref<'3d' | '2d'>('3d')
const cardRow = ref<Record<string, any> | null>(null)
const cardStyle = ref<Record<string, string>>({})
const isRotating = ref(false)
const view = ref('all')
const views = computed(() => [
  { key: 'all', label: t('kg.tw.viewAll') },
  { key: 'east', label: t('kg.tw.viewEast') },
  { key: 'west', label: t('kg.tw.viewWest') },
  { key: 'belt', label: t('kg.tw.viewBelt') },
])
const hudOnline = computed(() => {
  const rows = props.rows || []
  if (!rows.length) return 0
  const online = rows.filter((r) => classify(r) !== 'muted').length
  return Math.round((online / rows.length) * 100)
})
const hudOee = computed(() => {
  const rows = props.rows || []
  let sum = 0
  let n = 0
  for (const r of rows) {
    for (const k of Object.keys(r)) {
      if (/^oee|综合oee|设备oee/i.test(k)) {
        const v = Number(r[k])
        if (!Number.isNaN(v) && v > 0) { sum += v; n++ }
      }
    }
  }
  return n ? Math.round((sum / n) * 10) / 10 : 0
})

let renderer: any = null
let scene: any = null
let camera: any = null
let controls: any = null
let composer: any = null
let roof: any = null
let raf = 0
let ro: ResizeObserver | null = null
let THREE: any = null
let raycaster: any = null
let pointer: any = null
let homePos: any = null
const pickables: any[] = []
const machines: any[] = []
const badges: Array<{ el: HTMLElement; pos: any }> = []
const movers: any[] = []
const agvs: any[] = []
const rams: any[] = []
const arms: any[] = []
const towerLamps: any[] = []
let disposed = false
let cardMachine: any = null
// 镜头飞行(预设切换)
let camTween: any = null
function flyTo(key: string) {
  view.value = key
  if (!camera || !controls) return
  const presets: Record<string, { pos: [number, number, number]; tgt: [number, number, number] }> = {
    all: { pos: [0, 10.5, 27.5], tgt: [0, 0.8, -6] },
    east: { pos: [-15.5, 8.5, 3.5], tgt: [-6, 1.4, -3] },
    west: { pos: [15.5, 8.5, 3.5], tgt: [6, 1.4, -3] },
    belt: { pos: [0, 5.2, 15.5], tgt: [0, 0.9, -1] },
  }
  const p = presets[key]
  if (!p) return
  mode.value = '3d'
  controls.enableRotate = true
  controls.autoRotate = false
  isRotating.value = false
  camTween = {
    t: 0,
    fromPos: camera.position.clone(),
    toPos: new THREE.Vector3(...p.pos),
    fromTgt: controls.target.clone(),
    toTgt: new THREE.Vector3(...p.tgt),
  }
}

const STATUS_COLORS: Record<string, string> = { normal: '#22c55e', warning: '#f59e0b', alert: '#ef4444', muted: '#94a3b8' }
const STATUS_HEX: Record<string, number> = { normal: 0x22c55e, warning: 0xf59e0b, alert: 0xef4444, muted: 0x94a3b8 }

function classify(row: Record<string, any>): string {
  const attr = props.statusAttr || ''
  const v = attr ? row[attr] : undefined
  if (v === undefined || v === null || v === '') return 'normal'
  const num = Number(v)
  if (!Number.isNaN(num) && props.warnBelow !== undefined && props.warnBelow !== null) {
    return num < props.warnBelow ? 'alert' : 'normal'
  }
  const s = String(v)
  if (/故障|报警|急停|error|fail|alarm|down/i.test(s)) return 'alert'
  if (/告警|预警|超|warn|degrad/i.test(s)) return 'warning'
  if (/离线|停机|维保|检修|offline|maintenance|repair/i.test(s)) return 'muted'
  return 'normal'
}
const cardStatus = computed(() => (cardRow.value ? classify(cardRow.value) : 'normal'))
const cardTitle = computed(() => (cardRow.value ? labelOf(cardRow.value, 0) : ''))
const cardKvs = computed(() => {
  const row = cardRow.value
  if (!row) return []
  const pats: Array<[RegExp, boolean]> = [
    [/类型|type/i, false], [/位置|区域|location/i, false], [/状态|status/i, false],
    [/oee/i, true], [/温度|temp/i, true], [/振动|vibration/i, true],
  ]
  const out: Array<{ k: string; v: string; num: boolean }> = []
  const seen = new Set<string>()
  for (const [re, num] of pats) {
    for (const k of Object.keys(row)) {
      if (seen.has(k)) continue
      if (re.test(k) && row[k] !== null && row[k] !== undefined && row[k] !== '') {
        seen.add(k)
        out.push({ k, v: String(row[k]), num })
        break
      }
    }
  }
  return out.slice(0, 6)
})
function statusText(st: string): string {
  const map: Record<string, string> = { normal: t('kg.tw.stNormal'), warning: t('kg.tw.stWarning'), alert: t('kg.tw.stAlert'), muted: t('kg.tw.stMuted') }
  return map[st] || st
}
function labelOf(row: Record<string, any>, i: number): string {
  const la = props.labelAttr
  if (la && row[la] !== undefined && row[la] !== null && row[la] !== '') return String(row[la])
  for (const k of Object.keys(row)) {
    const v = row[k]
    if (typeof v === 'string' && v && !/^[0-9.]+$/.test(v) && !/state|status/i.test(k)) return v
  }
  return `E${i + 1}`
}
function typeOf(row: Record<string, any>): string {
  for (const k of Object.keys(row)) {
    if (/类型|type/i.test(k) && row[k]) return String(row[k])
  }
  return labelOf(row, 0)
}

// ---- 建模原语 ----
function mat(color: number, opts: any = {}): any {
  return new THREE.MeshStandardMaterial({ color, roughness: opts.rough ?? 0.6, metalness: opts.metal ?? 0.3,
    emissive: opts.emissive ?? 0x000000, emissiveIntensity: opts.ei ?? 0, transparent: !!opts.opacity, opacity: opts.opacity ?? 1 })
}
function box(w: number, h: number, d: number, m: any, x = 0, y = 0, z = 0): any {
  const mesh = new THREE.Mesh(new THREE.BoxGeometry(w, h, d), m)
  mesh.position.set(x, y, z)
  return mesh
}
function makeAoTexture(): any {
  const cv = document.createElement('canvas')
  cv.width = cv.height = 128
  const ctx = cv.getContext('2d')!
  const g = ctx.createRadialGradient(64, 64, 18, 64, 64, 62)
  g.addColorStop(0, 'rgba(10, 16, 28, 0.85)')
  g.addColorStop(0.55, 'rgba(10, 16, 28, 0.38)')
  g.addColorStop(1, 'rgba(10, 16, 28, 0)')
  ctx.fillStyle = g
  ctx.fillRect(0, 0, 128, 128)
  return new THREE.CanvasTexture(cv)
}
function stripe(w: number, d: number, x: number, z: number): any {
  const s = new THREE.Mesh(new THREE.PlaneGeometry(w, d), new THREE.MeshBasicMaterial({ color: 0xf5b800 }))
  s.rotation.x = -Math.PI / 2
  s.position.set(x, 0.015, z)
  return s
}

// 三色状态灯柱(工业机床标配):底杆+三段灯,按状态点亮
function buildTower(st: string): any {
  const g = new THREE.Group()
  const pole = new THREE.Mesh(new THREE.CylinderGeometry(0.045, 0.045, 0.55, 8), mat(0x2a3340, { rough: 0.5 }))
  pole.position.y = 0.28
  g.add(pole)
  const mkLamp = (y: number, color: number, lit: boolean) => {
    const lamp = new THREE.Mesh(new THREE.CylinderGeometry(0.11, 0.11, 0.16, 12),
      lit ? mat(color, { emissive: color, ei: 1.0, rough: 0.3 }) : mat(0x5b6470, { rough: 0.6 }))
    lamp.position.y = y
    lamp.userData.isTower = lit
    g.add(lamp)
    if (lit) towerLamps.push(lamp)
    return lamp
  }
  mkLamp(0.62, STATUS_HEX.normal, st === 'normal')
  mkLamp(0.79, STATUS_HEX.warning, st === 'warning' || st === 'alert')
  mkLamp(0.96, STATUS_HEX.alert, st === 'alert')
  if (st === 'muted') g.visible = false
  return g
}

function buildMachine(row: Record<string, any>, st: string, detail = true): any {
  const g = new THREE.Group()
  const ty = typeOf(row)
  const body = mat(0xe3e7ea, { rough: 0.5, metal: 0.2 })   // 白机身
  const dark = mat(0x1a222c, { rough: 0.35, metal: 0.4 })  // 深色窗/缝
  const accent = mat(0x2f6fbf, { rough: 0.45, metal: 0.3 }) // 蓝色腰线
  const plinthM = mat(0x8b949e, { rough: 0.85, metal: 0.1 })

  if (/机器人|机械臂|robot|arm/i.test(ty)) {
    // 橙色关节机械臂 + 灰基座 + 黄色警示条 + 安全围栏
    g.add(box(3.8, 0.42, 3.8, plinthM, 0, 0.21, 0))
    for (const [dx, dz, w, d] of [[0, 1.88, 3.6, 0.12], [0, -1.88, 3.6, 0.12], [1.88, 0, 0.12, 3.6], [-1.88, 0, 0.12, 3.6]] as const) {
      g.add(stripe(w, d, dx, dz))
    }
    const railM = mat(0x9fb0bf, { rough: 0.4, metal: 0.6, opacity: 0.3, emissive: 0x9fb0bf, ei: 0.05 })
    for (const [dx, dz, w, d] of [[0, 1.9, 3.84, 0.04], [0, -1.9, 3.84, 0.04], [1.9, 0, 0.04, 3.84], [-1.9, 0, 0.04, 3.84]] as const) {
      g.add(box(w, 1.7, d, railM, dx, 1.3, dz))
    }
    const postM = mat(0x7c8896, { rough: 0.5, metal: 0.5 })
    for (const dx of [-1.9, 1.9]) for (const dz of [-1.9, 1.9]) g.add(box(0.07, 2.2, 0.07, postM, dx, 1.1, dz))
    const orange = mat(0xe8862a, { rough: 0.45, metal: 0.25 })
    const base = new THREE.Mesh(new THREE.CylinderGeometry(0.55, 0.7, 0.45, 20), mat(0x39424d, { rough: 0.6 }))
    base.position.y = 0.65
    g.add(base)
    const pivot = new THREE.Group()
    pivot.position.y = 0.9
    const column = new THREE.Mesh(new THREE.CylinderGeometry(0.34, 0.42, 0.95, 18), mat(0xe3e7ea, { rough: 0.5 }))
    column.position.y = 0.45
    pivot.add(column)
    const shoulder = new THREE.Mesh(new THREE.SphereGeometry(0.32, 16, 12), orange)
    shoulder.position.y = 1.0
    pivot.add(shoulder)
    const upper = new THREE.Group()
    upper.add(box(0.3, 1.9, 0.3, orange, 0, 0.95, 0))
    const elbow = new THREE.Mesh(new THREE.SphereGeometry(0.24, 14, 10), orange)
    elbow.position.y = 1.9
    upper.add(elbow)
    const fore = new THREE.Group()
    fore.add(box(0.22, 1.5, 0.22, orange, 0, 0.75, 0))
    const wrist = new THREE.Mesh(new THREE.CylinderGeometry(0.09, 0.16, 0.4, 10), mat(0x2a3340))
    wrist.position.y = 1.62
    fore.add(wrist)
    fore.position.y = 1.9
    fore.rotation.z = 0.75
    upper.add(fore)
    upper.position.y = 1.0
    upper.rotation.z = -0.42
    pivot.add(upper)
    g.add(pivot)
    arms.push({ pivot, phase: Math.random() * Math.PI * 2, fore })
    const tower = buildTower(st)
    tower.position.set(1.55, 0.42, 1.55)
    g.add(tower)
  } else if (/冲压|press/i.test(ty)) {
    g.add(box(4.4, 0.4, 3.4, plinthM, 0, 0.2, 0))
    g.add(box(4.0, 3.0, 3.0, body, 0, 1.9, 0))
    g.add(box(4.04, 0.18, 3.04, accent, 0, 1.15, 0))
    g.add(box(2.2, 1.5, 0.1, dark, 0, 1.75, 1.53))
    const ram = box(1.7, 0.8, 1.5, mat(0xcdd5db, { metal: 0.5, rough: 0.4 }), 0, 2.3, 0)
    g.add(ram)
    rams.push({ mesh: ram, baseY: 2.3, phase: Math.random() * Math.PI * 2 })
    const tower = buildTower(st)
    tower.position.set(1.75, 3.4, 1.2)
    g.add(tower)
  } else if (/检测|测量|装配|视觉|assembly|inspect|vision/i.test(ty)) {
    g.add(box(4.2, 0.75, 2.6, mat(0xcdd5db, { rough: 0.6 }), 0, 0.58, 0))
    g.add(box(3.8, 0.1, 2.2, mat(0x39424d, { rough: 0.4, metal: 0.5 }), 0, 1.0, 0))
    for (const dx of [-1.75, 1.75]) g.add(box(0.22, 2.6, 0.22, body, dx, 2.2, 0))
    g.add(box(3.9, 0.26, 0.3, body, 0, 3.5, 0))
    const lamp = new THREE.Mesh(new THREE.CylinderGeometry(0.16, 0.26, 0.4, 12),
      mat(0x22d3ee, { emissive: 0x22d3ee, ei: 0.9 }))
    lamp.position.set(0.7, 3.2, 0)
    g.add(lamp)
    const tower = buildTower(st)
    tower.position.set(1.85, 0.75, 1.1)
    g.add(tower)
  } else {
    // CNC 加工中心:基座+白机身+深色观察窗(内衬蓝光)+蓝腰线+侧面控制柜+灯柱
    g.add(box(4.6, 0.3, 3.8, plinthM, 0, 0.15, 0))
    g.add(box(3.6, 2.7, 3.0, body, 0, 1.75, 0))
    g.add(box(3.64, 0.18, 3.04, accent, 0, 0.95, 0))
    g.add(box(2.1, 1.25, 0.08, dark, 0, 1.9, 1.53))
    g.add(box(1.9, 1.05, 0.02, mat(0x2b6cb0, { emissive: 0x2b6cb0, ei: 0.35 }), 0, 1.9, 1.58))
    g.add(box(0.06, 2.4, 0.04, dark, 0, 1.6, 1.53))
    for (let i = -1; i <= 1; i++) g.add(box(0.7, 0.05, 2.2, dark, i * 1.1, 3.02, 0))
    g.add(box(0.55, 1.5, 1.4, mat(0xcdd5db, { rough: 0.55 }), 2.02, 1.35, 0.4))
    g.add(box(0.05, 0.55, 0.8, mat(0x0f2a44, { emissive: 0x1e88d1, ei: 0.5 }), 2.31, 1.7, 0.4))
    // 顶罩(分级轮廓) + 双门把手 + 脚杯 + 顶部线槽(设备多时降级保帧率)
    if (detail) {
      g.add(box(3.2, 0.5, 2.6, mat(0xd3d8dc, { rough: 0.5 }), 0, 3.25, 0))
      g.add(box(0.7, 0.05, 0.07, mat(0x2a3340, { metal: 0.6 }), -0.62, 1.9, 1.56))
      g.add(box(0.7, 0.05, 0.07, mat(0x2a3340, { metal: 0.6 }), 0.72, 1.9, 1.56))
      for (const fx of [-1.5, 1.5]) for (const fz of [-1.4, 1.4]) {
        g.add(box(0.34, 0.16, 0.34, mat(0x39424d, { rough: 0.6, metal: 0.4 }), fx, 0.08, fz))
      }
      g.add(box(0.14, 0.14, 2.9, mat(0x2a3340, { rough: 0.5, metal: 0.5 }), -1.55, 3.05, 0))
    }
    const tower = buildTower(st)
    tower.position.set(-1.45, 3.55, -1.1)
    g.add(tower)
  }
  return g
}

function makeBadge(text: string, st: string): HTMLElement {
  const el = document.createElement('div')
  el.className = 'tscene__badge'
  const icon = st === 'normal' ? '✓' : st === 'alert' ? '⚠' : st === 'warning' ? '!' : '○'
  const iconColor = STATUS_COLORS[st]
  el.innerHTML = `<span class="tscene__badge-ic" style="color:${iconColor}">${icon}</span><span class="tscene__badge-tx">${text}</span>`
  overlay.value?.appendChild(el)
  return el
}

function drawMinimap() {
  const cv = miniEl.value
  if (!cv) return
  const ctx = cv.getContext('2d')!
  ctx.clearRect(0, 0, cv.width, cv.height)
  ctx.fillStyle = 'rgba(7, 13, 26, 0.82)'
  ctx.fillRect(0, 0, cv.width, cv.height)
  ctx.strokeStyle = 'rgba(72, 140, 255, 0.45)'
  ctx.lineWidth = 1
  ctx.strokeRect(0.5, 0.5, cv.width - 1, cv.height - 1)
  const px = (x: number) => ((x + 26) / 52) * (cv.width - 12) + 6
  const pz = (z: number) => ((z + 20) / 40) * (cv.height - 12) + 6
  ctx.strokeStyle = 'rgba(140, 160, 190, 0.5)'
  ctx.strokeRect(px(-11), pz(-20), px(11) - px(-11), pz(20) - pz(-20))
  ctx.strokeStyle = 'rgba(250, 204, 21, 0.55)'
  ctx.beginPath()
  ctx.moveTo(px(0), pz(-20)); ctx.lineTo(px(0), pz(20))
  ctx.stroke()
  for (const m of machines) {
    ctx.fillStyle = STATUS_COLORS[m.status]
    ctx.beginPath()
    ctx.arc(px(m.mesh.position.x), pz(m.mesh.position.z), 2.2, 0, Math.PI * 2)
    ctx.fill()
  }
}

// 程序化地坪纹理:混凝土噪点 + 分缝(替代平色+网格线)
function makeFloorTexture(): any {
  const cv = document.createElement('canvas')
  cv.width = cv.height = 512
  const ctx = cv.getContext('2d')!
  ctx.fillStyle = '#9aa2ab'
  ctx.fillRect(0, 0, 512, 512)
  for (let i = 0; i < 2800; i++) {
    const g = 60 + Math.random() * 46
    ctx.fillStyle = `rgba(${g | 0}, ${(g + 4) | 0}, ${(g + 10) | 0}, ${0.03 + Math.random() * 0.05})`
    ctx.fillRect(Math.random() * 512, Math.random() * 512, 2, 2)
  }
  for (let i = 0; i < 40; i++) {
    ctx.fillStyle = `rgba(255,255,255,${0.02 + Math.random() * 0.03})`
    ctx.fillRect(Math.random() * 512, Math.random() * 512, 3, 1)
  }
  ctx.strokeStyle = 'rgba(66, 74, 84, 0.5)'
  ctx.lineWidth = 2
  for (const q of [0, 256]) {
    ctx.beginPath(); ctx.moveTo(q, 0); ctx.lineTo(q, 512); ctx.moveTo(0, q); ctx.lineTo(512, q); ctx.stroke()
  }
  const tex = new THREE.CanvasTexture(cv)
  tex.wrapS = tex.wrapT = THREE.RepeatWrapping
  tex.repeat.set(7, 5)
  return tex
}

async function build() {
  if (!host.value || !props.rows.length) return
  if (!THREE) THREE = await import('three')
  const { OrbitControls } = await import('three/examples/jsm/controls/OrbitControls.js')
  const { RoomEnvironment } = await import('three/examples/jsm/environments/RoomEnvironment.js')
  const { EffectComposer } = await import('three/examples/jsm/postprocessing/EffectComposer.js')
  const { RenderPass } = await import('three/examples/jsm/postprocessing/RenderPass.js')
  const { UnrealBloomPass } = await import('three/examples/jsm/postprocessing/UnrealBloomPass.js')
  const w = host.value.clientWidth || 640
  const h = host.value.clientHeight || 380

  scene = new THREE.Scene()
  scene.background = new THREE.Color(0xaebccd)
  scene.fog = new THREE.Fog(0xaebccd, 62, 150)

  camera = new THREE.PerspectiveCamera(46, w / h, 0.1, 500)
  homePos = new THREE.Vector3(0, 10.5, 27.5)
  camera.position.copy(homePos)
  renderer = new THREE.WebGLRenderer({ antialias: true })
  renderer.setSize(w, h)
  renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
  renderer.toneMapping = THREE.ACESFilmicToneMapping
  renderer.toneMappingExposure = 1.2
  renderer.shadowMap.enabled = true
  renderer.shadowMap.type = THREE.PCFSoftShadowMap
  host.value.appendChild(renderer.domElement)

  controls = new OrbitControls(camera, renderer.domElement)
  controls.enableDamping = true
  controls.maxPolarAngle = Math.PI / 2.08
  controls.minDistance = 10
  controls.maxDistance = 90
  controls.target.set(0, 0.8, -6)
  controls.autoRotate = false

  // 环境反射(金属/漆面质感) + 辉光后处理(灯柱/屏幕/灯带泛光)
  const pmrem = new THREE.PMREMGenerator(renderer)
  scene.environment = pmrem.fromScene(new RoomEnvironment(), 0.04).texture
  scene.environmentIntensity = 0.55
  pmrem.dispose()
  composer = new EffectComposer(renderer)
  composer.addPass(new RenderPass(scene, camera))
  composer.addPass(new UnrealBloomPass(new THREE.Vector2(w, h), 0.32, 0.62, 0.86))

  // 明亮车间照明:天光半球 + 主日光 + 青色补光
  scene.add(new THREE.HemisphereLight(0xeaf4ff, 0x8a949f, 1.2))
  const dir = new THREE.DirectionalLight(0xfff2df, 1.5)
  dir.position.set(26, 36, 18)
  dir.castShadow = true
  dir.shadow.mapSize.set(2048, 2048)
  dir.shadow.camera.left = -32
  dir.shadow.camera.right = 32
  dir.shadow.camera.top = 32
  dir.shadow.camera.bottom = -32
  dir.shadow.camera.near = 8
  dir.shadow.camera.far = 90
  dir.shadow.bias = -0.0006
  dir.shadow.radius = 4
  scene.add(dir)
  const fill = new THREE.DirectionalLight(0xa8d4ff, 0.5)
  fill.position.set(-16, 22, -28)
  scene.add(fill)

  // 地坪:浅灰水泥 + 分缝 + 深色区块
  const ground = new THREE.Mesh(
    new THREE.PlaneGeometry(58, 44),
    new THREE.MeshStandardMaterial({ map: makeFloorTexture(), roughness: 0.88, metalness: 0.06 }),
  )
  ground.rotation.x = -Math.PI / 2
  ground.receiveShadow = true
  scene.add(ground)
  const patchM = new THREE.MeshStandardMaterial({ color: 0x8e97a2, roughness: 0.9 })
  for (const [px2, pz2] of [[-14, -8], [14, 4], [-13, 12]] as const) {
    const patch = new THREE.Mesh(new THREE.PlaneGeometry(8, 6), patchM)
    patch.rotation.x = -Math.PI / 2
    patch.position.set(px2, 0.008, pz2)
    scene.add(patch)
  }

  // 车间边界矮墙
  const wallM = mat(0x3d4c5e, { rough: 0.9, metal: 0.05 })
  for (const [x, z, w2, d2] of [[0, -22, 56, 0.6], [-28.5, 0, 0.6, 44], [28.5, 0, 0.6, 44]] as const) {
    scene.add(box(w2, 2.6, d2, wallM, x, 1.3, z))
  }
  // 顶部行车桁架(三榀) + 风管 + 吊灯
  const steel = mat(0x5b6b7c, { rough: 0.55, metal: 0.55 })
  const ductM = mat(0x77848f, { rough: 0.5, metal: 0.45 })
  for (const zt of [-12, 0, 12]) {
    const trussGrp = new THREE.Group()
    trussGrp.add(box(26, 0.22, 0.22, steel, 0, 8.6, zt))
    scene.add(box(26, 0.22, 0.22, steel, 0, 9.8, zt))
    for (let i = -12; i <= 12; i += 2.4) {
      scene.add(box(0.14, 1.2, 0.14, steel, i, 9.2, zt))
      scene.add(box(0.1, 1.45, 0.1, steel, i + 1.2, 9.2, zt))
    }
    for (const dx of [-12, 12]) trussGrp.add(box(0.3, 9.8, 0.3, steel, dx, 4.9, zt))
    trussGrp.traverse((o: any) => { if (o.isMesh) o.castShadow = true })
    scene.add(trussGrp)
  }
  for (const xOff of [-4.5, 4.5]) {
    const duct = new THREE.Mesh(new THREE.CylinderGeometry(0.42, 0.42, 44, 14), ductM)
    duct.rotation.x = Math.PI / 2
    duct.position.set(xOff, 8.2, 0)
    scene.add(duct)
  }
  // 屋顶 + 天窗灯带(厂房封顶,相机在室内)
  roof = new THREE.Mesh(
    new THREE.PlaneGeometry(58, 44),
    mat(0x1d2733, { rough: 0.9, metal: 0.15 }),
  )
  roof.rotation.x = Math.PI / 2
  roof.position.y = 10.6
  scene.add(roof)
  const skyM = mat(0xe4f2ff, { emissive: 0xcfe6ff, ei: 1.35, rough: 0.3 })
  for (const xOff of [-6.6, 6.6]) {
    const sky = box(2.6, 0.1, 40, skyM, xOff, 10.55, 0)
    scene.add(sky)
  }
  // 后墙物流区:托盘堆(木托+蓝缠绕膜)+货架
  const wood = mat(0xa8875c, { rough: 0.85 })
  const wrapM = mat(0x3f6fd8, { rough: 0.35, metal: 0.1, opacity: 0.55, emissive: 0x2b6cb0, ei: 0.08 })
  for (const px2 of [-22, -16.5, 21, 15.5]) {
    const stack = new THREE.Group()
    for (let lv = 0; lv < 3; lv++) {
      const pal = box(1.7, 0.16, 1.4, wood, 0, 0.08 + lv * 0.62, 0)
      stack.add(pal)
      const load = lv === 1 && px2 > 0
        ? box(1.45, 0.42, 1.15, wrapM, 0, 0.38 + lv * 0.62, 0)
        : box(1.45, 0.4, 1.15, mat(0x7d8792, { rough: 0.8 }), 0, 0.36 + lv * 0.62, 0)
      stack.add(load)
    }
    stack.position.set(px2, 0, -19.5)
    stack.rotation.y = px2 > 0 ? 0.12 : -0.08
    stack.traverse((o: any) => { if (o.isMesh) o.castShadow = true })
    scene.add(stack)
  }
  const rackM = mat(0x5f8a4e, { rough: 0.6, metal: 0.3 })
  for (const xSide of [-1, 1]) {
    for (const zr of [-8, 0, 8]) {
      const rack = new THREE.Group()
      for (const dx of [-1.5, 1.5]) rack.add(box(0.14, 4.4, 0.14, rackM, dx, 2.2, 0))
      for (const yb of [1.5, 3.0]) rack.add(box(3.2, 0.1, 1.1, rackM, 0, yb, 0))
      for (const yb of [1.5, 3.0]) {
        rack.add(box(0.9, 0.5, 0.8, mat(0x8b949e, { rough: 0.8 }), -0.8, yb + 0.32, 0))
        rack.add(box(0.9, 0.5, 0.8, mat(0x6d7885, { rough: 0.8 }), 0.7, yb + 0.32, 0))
      }
      rack.position.set(xSide * 12.2, 0, zr)
      rack.traverse((o: any) => { if (o.isMesh) o.castShadow = true })
      scene.add(rack)
    }
  }
  // AGV:走廊两车道双向巡航(车体+安全触边+警示灯)
  for (const lane of [-1.9, 1.9]) {
    const agv = new THREE.Group()
    agv.add(box(1.6, 0.38, 1.1, mat(0x303a48, { rough: 0.5, metal: 0.35 }), 0, 0.33, 0))
    agv.add(box(1.3, 0.12, 0.9, mat(0xe8862a, { rough: 0.45 }), 0, 0.56, 0))
    const mast = box(0.14, 0.65, 0.14, mat(0x2a3340), -0.6, 0.75, -0.35)
    agv.add(mast)
    const beacon = new THREE.Mesh(new THREE.SphereGeometry(0.09, 10, 8),
      mat(0xf59e0b, { emissive: 0xf59e0b, ei: 1.2 }))
    beacon.position.set(-0.6, 1.15, -0.35)
    agv.add(beacon)
    agv.position.set(lane, 0, lane < 0 ? -14 : 14)
    agv.traverse((o: any) => { if (o.isMesh) o.castShadow = true })
    scene.add(agv)
    agvs.push({ g: agv, dir: lane < 0 ? 1 : -1, beacon, lane })
  }
  const lampM = mat(0xf2f7ff, { emissive: 0xdfeaff, ei: 0.85, rough: 0.4 })
  for (let z = -18; z <= 18; z += 7.2) {
    scene.add(box(2.4, 0.12, 0.5, lampM, -6.6, 7.4, z))
    scene.add(box(2.4, 0.12, 0.5, lampM, 6.6, 7.4, z))
  }

  // 黄色标线:走廊实线 + 斑马线
  for (const xOff of [-3.4, 3.4]) {
    const line = new THREE.Mesh(new THREE.PlaneGeometry(0.14, 42), new THREE.MeshBasicMaterial({ color: 0xf5b800 }))
    line.rotation.x = -Math.PI / 2
    line.position.set(xOff, 0.02, 0)
    scene.add(line)
  }
  for (let i = 0; i < 5; i++) scene.add(stripe(1.2, 0.5, -5.4 + i * 2.7, 20.5))

  // 中央滚筒输送线:深色带体 + 流动料箱
  const beltMesh = box(1.9, 0.3, 46, mat(0x2c3542, { rough: 0.8, metal: 0.25 }), 0, 0.55, 0)
  beltMesh.castShadow = true
  beltMesh.receiveShadow = true
  scene.add(beltMesh)
  const legs = mat(0x39424d, { rough: 0.7 })
  for (let z = -21; z <= 21; z += 7) for (const dx of [-0.7, 0.7]) scene.add(box(0.4, 0.42, 0.4, legs, dx, 0.21, z))
  for (let z = -22; z <= 22; z += 1.3) {
    const roller = new THREE.Mesh(new THREE.CylinderGeometry(0.08, 0.08, 1.7, 10), mat(0x74808c, { metal: 0.6, rough: 0.35 }))
    roller.rotation.x = Math.PI / 2
    roller.position.set(0, 0.72, z)
    scene.add(roller)
  }
  for (let i = 0; i < 6; i++) {
    const crate = box(1.0, 0.66, 1.0, mat(0x35526e, { emissive: 0x2b6cb0, ei: 0.14, rough: 0.55 }), 0, 1.1, -19 + i * 7.5)
    scene.add(crate)
    movers.push({ mesh: crate, speed: 1.5 + Math.random() * 0.7, from: -22, to: 22 })
  }

  // 设备双列布置(面向中央走廊) + 机位黄色描边
  const n = props.rows.length
  const per = Math.ceil(n / 2)
  // 密度自适应:≤16 台大间距大机型;>16 台收间距缩机型降细节(官方 128 台满排观感)
  const dense = n > 16
  const zStep = dense ? Math.min(2.62, 40 / per) : 5.0
  const mScale = dense ? 1.02 : 1.32
  const corridorX = dense ? 5.4 : 5.8
  props.rows.forEach((row, i) => {
    void per
    const st = classify(row)
    const side = i % 2
    const col = Math.floor(i / 2)
    const x = side === 0 ? -corridorX : corridorX
    const z = dense ? -19.2 + col * zStep : -17.4 + col * zStep
    const machine = buildMachine(row, st, !dense)
    machine.scale.setScalar(mScale)
    machine.position.set(x, 0, z)
    machine.rotation.y = side === 0 ? Math.PI / 2 : -Math.PI / 2
    machine.userData = { row, st, phase: Math.random() * Math.PI * 2 }
    machine.traverse((o: any) => { if (o.isMesh) { o.castShadow = true; o.receiveShadow = true } })
    scene.add(machine)
    pickables.push(machine)
    machines.push({ mesh: machine, row, status: st, phase: Math.random() * Math.PI * 2 })
    const aoTex = makeAoTexture()
    const ao = new THREE.Mesh(
      new THREE.PlaneGeometry(6.6, 5.6),
      new THREE.MeshBasicMaterial({ map: aoTex, transparent: true, opacity: 0.5, depthWrite: false }),
    )
    ao.rotation.x = -Math.PI / 2
    ao.position.set(x, 0.024, z)
    ao.scale.setScalar(mScale)
    scene.add(ao)
    const half = 2.6
    scene.add(stripe(5.2, 0.12, x, z - half))
    scene.add(stripe(5.2, 0.12, x, z + half))
    scene.add(stripe(0.12, 5.2, x - half, z))
    scene.add(stripe(0.12, 5.2, x + half, z))
    const badge = makeBadge(labelOf(row, i), st)
    badge.addEventListener('click', (ev) => { ev.stopPropagation(); openCard(row, machine) })
    badges.push({ el: badge, pos: new THREE.Vector3(x, dense ? 3.4 : 4.15, z) })
  })
  drawMinimap()

  raycaster = new THREE.Raycaster()
  pointer = new THREE.Vector2()
  let downXY: [number, number] | null = null
  renderer.domElement.addEventListener('pointerdown', (ev: PointerEvent) => { downXY = [ev.clientX, ev.clientY] })
  renderer.domElement.addEventListener('pointerup', (ev: PointerEvent) => {
    if (!downXY) return
    const moved = Math.hypot(ev.clientX - downXY[0], ev.clientY - downXY[1])
    downXY = null
    if (moved > 6) return
    onPick(ev)
  })

  ro = new ResizeObserver(() => {
    if (!host.value || !renderer) return
    const nw = host.value.clientWidth
    const nh = host.value.clientHeight
    if (nw && nh) {
      renderer.setSize(nw, nh)
      composer?.setSize(nw, nh)
      camera.aspect = nw / nh
      camera.updateProjectionMatrix()
    }
  })
  ro.observe(host.value)

  // 扫描环(浅地坪上青色)
  const ring = new THREE.Mesh(
    new THREE.RingGeometry(1, 1.05, 72),
    new THREE.MeshBasicMaterial({ color: 0x0891b2, transparent: true, opacity: 0.45, side: THREE.DoubleSide }),
  )
  ring.rotation.x = -Math.PI / 2
  ring.position.y = 0.06
  scene.add(ring)

  const v3 = new THREE.Vector3()
  const clock = new THREE.Clock()
  const animate = () => {
    if (disposed) return
    raf = requestAnimationFrame(animate)
    const t2 = clock.getElapsedTime()
    for (const m of machines) {
      if (m.status === 'alert') m.mesh.position.y = 0.05 * Math.sin(t2 * 2.4 + m.phase)
    }
    for (const r of rams) r.mesh.position.y = r.baseY + 0.5 * Math.abs(Math.sin(t2 * 2.0 + r.phase))
    for (const a of arms) {
      a.pivot.rotation.y = t2 * 0.5 + a.phase
      a.fore.rotation.z = 0.75 + 0.28 * Math.sin(t2 * 1.4 + a.phase)
    }
    for (const tl of towerLamps) tl.material.emissiveIntensity = 0.72 + 0.32 * Math.sin(t2 * 3)
    for (const c of movers) {
      c.mesh.position.z += c.speed * 0.016
      if (c.mesh.position.z > c.to) c.mesh.position.z = c.from
    }
    for (const a of agvs) {
      a.g.position.z += a.dir * 2.2 * 0.016
      if (a.g.position.z > 19) { a.dir = -1; a.g.rotation.y = Math.PI }
      if (a.g.position.z < -19) { a.dir = 1; a.g.rotation.y = 0 }
      a.beacon.material.emissiveIntensity = 0.6 + 0.6 * Math.abs(Math.sin(t2 * 4))
    }
    const scanR = 3 + ((t2 * 5) % 40)
    ring.scale.set(scanR, scanR, 1)
    ;(ring.material as any).opacity = Math.max(0, 0.4 * (1 - scanR / 42))
    if (camTween) {
      camTween.t = Math.min(1, camTween.t + 0.022)
      const k = 1 - Math.pow(1 - camTween.t, 3)
      camera.position.lerpVectors(camTween.fromPos, camTween.toPos, k)
      controls.target.lerpVectors(camTween.fromTgt, camTween.toTgt, k)
      if (camTween.t >= 1) camTween = null
    }
    controls.update()
    if (composer) composer.render()
    else renderer.render(scene, camera)
    const cw = host.value?.clientWidth || 600
    const ch = host.value?.clientHeight || 360
    const pts = badges.map((b) => {
      v3.copy(b.pos).project(camera)
      return { b, x: (v3.x * 0.5 + 0.5) * cw, y: (-v3.y * 0.5 + 0.5) * ch, vis: v3.z < 1 }
    })
    const kept: Array<{ x: number; y: number }> = []
    for (const p of pts.sort((a, b) => b.y - a.y)) { // 近(屏幕下方)优先
      const clash = kept.some((k) => Math.abs(k.x - p.x) < 110 && Math.abs(k.y - p.y) < 14)
      ;(p as any).hide = clash
      if (!clash) kept.push({ x: p.x, y: p.y })
    }
    for (const p of pts) {
      const show = p.vis && !(p as any).hide
      p.b.el.style.transform = `translate(${p.x.toFixed(1)}px, ${p.y.toFixed(1)}px) translate(-50%, -100%)`
      p.b.el.style.opacity = show ? '1' : '0'
      p.b.el.style.pointerEvents = show ? 'auto' : 'none'
    }
    if (cardRow.value) placeCard()
  }
  animate()
}

function openCard(row: Record<string, any>, machine: any) {
  cardRow.value = row
  cardMachine = machine
  placeCard()
}
function closeCard() { cardRow.value = null; cardMachine = null }
function placeCard() {
  const machine = cardMachine
  if (!machine || !camera) return
  const pv = new THREE.Vector3(machine.position.x, 4.2, machine.position.z).project(camera)
  const cw = host.value?.clientWidth || 600
  const ch = host.value?.clientHeight || 360
  let x = (pv.x * 0.5 + 0.5) * cw
  let y = (-pv.y * 0.5 + 0.5) * ch
  x = Math.max(170, Math.min(cw - 170, x))
  y = Math.max(130, Math.min(ch - 140, y))
  cardStyle.value = { left: x + 'px', top: y + 'px' }
}

function onPick(ev: PointerEvent) {
  if (!renderer || !raycaster) return
  const rect = renderer.domElement.getBoundingClientRect()
  pointer.x = ((ev.clientX - rect.left) / rect.width) * 2 - 1
  pointer.y = -((ev.clientY - rect.top) / rect.height) * 2 + 1
  raycaster.setFromCamera(pointer, camera)
  const hits = raycaster.intersectObjects(pickables, true)
  for (const h of hits) {
    let o: any = h.object
    while (o && !o.userData?.row) o = o.parent
    if (o?.userData?.row) { openCard(o.userData.row, o); return }
  }
}

function resetView() {
  if (!camera || !controls) return
  mode.value = '3d'
  view.value = 'all'
  camera.position.copy(homePos)
  controls.target.set(0, 0.8, -6)
  controls.enableRotate = true
  controls.autoRotate = false
  isRotating.value = false
  controls.update()
}
function setMode(m: '2d' | '3d') {
  mode.value = m
  if (!camera || !controls) return
  if (m === '2d') {
    if (roof) roof.visible = false
    camera.position.set(0, 50, 0.01)
    controls.target.set(0, 0, 0)
    controls.enableRotate = false
    controls.autoRotate = false
    isRotating.value = false
  } else {
    if (roof) roof.visible = true
    resetView()
  }
  controls.update()
}
function dolly(d: number) {
  if (!camera || !controls) return
  const dirV = new THREE.Vector3().subVectors(camera.position, controls.target)
  const len = Math.max(10, Math.min(90, dirV.length() + d))
  camera.position.copy(controls.target).add(dirV.setLength(len))
  controls.update()
}
function toggleRotate() {
  if (!controls) return
  controls.autoRotate = !controls.autoRotate
  isRotating.value = controls.autoRotate
  if (controls.autoRotate) mode.value = '3d'
}
function sceneFull() {
  host.value?.requestFullscreen?.().catch(() => { /* 静默 */ })
}

function dispose() {
  disposed = true
  cancelAnimationFrame(raf)
  ro?.disconnect()
  ro = null
  for (const b of badges) b.el.remove()
  badges.length = 0
  machines.length = 0
  pickables.length = 0
  movers.length = 0
  rams.length = 0
  arms.length = 0
  towerLamps.length = 0
  agvs.length = 0
  try { controls?.dispose() } catch { /* noop */ }
  scene?.traverse((obj: any) => {
    obj.geometry?.dispose?.()
    if (obj.material) {
      const mats = Array.isArray(obj.material) ? obj.material : [obj.material]
      for (const m of mats) { m.map?.dispose?.(); m.dispose?.() }
    }
  })
  composer = null
  roof = null
  camTween = null
  renderer?.dispose?.()
  if (renderer?.domElement?.parentNode === host.value) host.value?.removeChild(renderer.domElement)
  renderer = null
  scene = null
  camera = null
  controls = null
}

onMounted(build)
// 数据刷新会换 rows 引用:去抖+序号守卫,避免高频重建竞态把场景撕成半截
let buildSeq = 0
watch(() => [props.rows, props.viewMode], () => {
  const seq = ++buildSeq
  window.setTimeout(() => {
    if (seq !== buildSeq || disposed) return
    dispose()
    disposed = false
    cardRow.value = null
    build()
  }, 280)
})
onBeforeUnmount(dispose)
</script>

<style lang="less" scoped>
.tscene {
  width: 100%; height: 100%; position: relative; background: #aebccd; overflow: hidden;
  :deep(canvas) { display: block; }
  &__empty { display: flex; align-items: center; justify-content: center; height: 100%; color: #55688a; font-size: 12px; }

  &__tools { position: absolute; left: 10px; top: 12px; z-index: 5; display: flex; flex-direction: column; gap: 4px; }
  &__tool {
    width: 30px; height: 30px; border-radius: 6px; border: 1px solid rgba(72, 140, 255, .45);
    background: rgba(8, 16, 32, .82); color: #9fc3f2; cursor: pointer; display: flex; align-items: center; justify-content: center;
    font-size: 14px; transition: all .2s;
    &:hover { border-color: #38bdf8; color: #38bdf8; box-shadow: 0 0 10px rgba(56, 189, 248, .35); }
    &.is-on { color: #22d3ee; border-color: rgba(34, 211, 238, .6); }
  }
  &__corner { position: absolute; right: 10px; top: 12px; z-index: 5; display: flex; flex-direction: column; align-items: flex-end; gap: 6px; }
  &__views { position: absolute; left: 50px; top: 12px; z-index: 5; display: flex; gap: 4px;
    background: rgba(8, 16, 32, .72); border: 1px solid rgba(72, 140, 255, .4); border-radius: 7px; padding: 3px; }
  &__view {
    border: none; background: transparent; color: #7d93b8; font-size: 11px; font-weight: 600;
    padding: 3px 10px; border-radius: 5px; cursor: pointer;
    &:hover { color: #38bdf8; }
    &.is-on { background: rgba(34, 211, 238, .16); color: #22d3ee; text-shadow: 0 0 8px rgba(34, 211, 238, .5); }
  }
  &__hud {
    position: absolute; left: 10px; bottom: 10px; z-index: 5; width: 190px;
    background: rgba(8, 16, 32, .74); border: 1px solid rgba(72, 140, 255, .42); border-radius: 8px;
    padding: 8px 10px; backdrop-filter: blur(4px);
  }
  &__hud-title { font-size: 12px; font-weight: 700; color: #eaf6ff; margin-bottom: 6px; letter-spacing: 1px;
    &::before { content: '◈'; color: #22d3ee; margin-right: 6px; } }
  &__hud-row { display: flex; align-items: center; gap: 6px; font-size: 10px; color: #9fb4d8; margin-top: 4px;
    span { flex: 0 0 34px; }
    b { flex: 0 0 36px; text-align: right; color: #eaf6ff; font-variant-numeric: tabular-nums; } }
  &__hud-bar { flex: 1; height: 6px; border-radius: 3px; background: rgba(72, 140, 255, .18); overflow: hidden;
    i { display: block; height: 100%; border-radius: 3px;
      background: linear-gradient(90deg, #22c55e, #4ade80); box-shadow: 0 0 6px rgba(34, 197, 94, .5);
      transition: width .8s ease; }
    &.is-oee i { background: linear-gradient(90deg, #0891b2, #22d3ee); box-shadow: 0 0 6px rgba(34, 211, 238, .5); } }
  &__mode {
    display: flex; border: 1px solid rgba(72, 140, 255, .5); border-radius: 6px; overflow: hidden;
    button {
      border: none; background: rgba(8, 16, 32, .85); color: #7d93b8; font-size: 11px; font-weight: 700;
      padding: 4px 12px; cursor: pointer; letter-spacing: 1px;
      &.is-on { background: rgba(34, 211, 238, .18); color: #22d3ee; text-shadow: 0 0 8px rgba(34, 211, 238, .6); }
    }
  }
  &__mini { border: 1px solid rgba(72, 140, 255, .45); border-radius: 6px; }

  &__overlay { position: absolute; inset: 0; z-index: 4; pointer-events: none; overflow: hidden; }
  // 暗角:径向压暗四周,明亮地坪柔和过渡到暗色 UI
  &::after {
    content: ''; position: absolute; inset: 0; pointer-events: none; z-index: 3;
    background: radial-gradient(ellipse 118% 96% at 50% 46%, transparent 55%, rgba(10, 16, 30, .34) 86%, rgba(8, 12, 24, .62) 100%);
  }
  :deep(.tscene__badge) {
    position: absolute; left: 0; top: 0; pointer-events: auto; cursor: pointer;
    display: inline-flex; align-items: center; gap: 6px; white-space: nowrap;
    background: rgba(8, 15, 28, .78); border: 1px solid rgba(82, 138, 214, .55);
    border-radius: 20px; padding: 3px 10px 3px 8px;
    box-shadow: 0 2px 10px rgba(3, 8, 20, .5);
    transition: opacity .2s, box-shadow .2s;
    &:hover { border-color: #48b8f0; box-shadow: 0 0 12px rgba(56, 189, 248, .5); }
  }
  :deep(.tscene__badge-ic) { font-size: 12px; font-weight: 800; line-height: 1; }
  :deep(.tscene__badge)::after {
    content: ''; position: absolute; left: 50%; top: 100%; width: 1px; height: 12px;
    background: linear-gradient(rgba(100, 160, 230, .75), transparent);
  }
  :deep(.tscene__badge-tx) { font-size: 11px; font-weight: 600; color: #eaf2ff; }

  // 玻璃拟态详情卡(青色发光边)
  &__card {
    position: absolute; z-index: 6; width: 216px; pointer-events: auto;
    background: rgba(10, 22, 40, .82);
    backdrop-filter: blur(8px); -webkit-backdrop-filter: blur(8px);
    border: 1px solid rgba(53, 211, 232, .65); border-radius: 10px;
    box-shadow: 0 10px 34px rgba(2, 10, 26, .55), 0 0 20px rgba(34, 180, 220, .28);
    transform: translate(-50%, -105%);
    animation: tsc-pop .18s ease both;
  }
  &__card-h { display: flex; align-items: center; gap: 7px; padding: 9px 10px 7px; border-bottom: 1px solid rgba(53, 211, 232, .25); }
  &__card-dot { width: 9px; height: 9px; border-radius: 50%; flex: 0 0 auto;
    &.is-normal { background: #22c55e; box-shadow: 0 0 8px #22c55e; }
    &.is-warning { background: #f59e0b; box-shadow: 0 0 8px #f59e0b; }
    &.is-alert { background: #ef4444; box-shadow: 0 0 8px #ef4444; animation: tsc-blink 1s infinite; }
    &.is-muted { background: #94a3b8; } }
  &__card-name { font-size: 13px; font-weight: 700; color: #eef6ff; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__card-tag { font-size: 10px; padding: 1px 8px; border-radius: 9px; font-weight: 600;
    &.is-normal { border: 1px solid rgba(34, 197, 94, .55); color: #4ade80; }
    &.is-warning { border: 1px solid rgba(245, 158, 11, .6); color: #fbbf24; }
    &.is-alert { border: 1px solid rgba(239, 68, 68, .65); color: #f87171; }
    &.is-muted { border: 1px solid rgba(148, 163, 184, .6); color: #94a3b8; } }
  &__card-x { border: none; background: transparent; color: #7d93b8; cursor: pointer; padding: 0 2px; &:hover { color: #f87171; } }
  &__card-b { padding: 6px 10px; }
  &__card-kv {
    display: flex; justify-content: space-between; gap: 10px; font-size: 11px; padding: 4px 0;
    border-bottom: 1px dashed rgba(53, 211, 232, .16);
    span:first-child { color: #7d93b8; flex: 0 0 auto; }
    span:last-child { color: #dce8fb; text-align: right; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    span.is-num { font-variant-numeric: tabular-nums; color: #67e8f9; }
  }
  &__card-f { display: flex; gap: 8px; padding: 8px 10px 10px;
    button {
      flex: 1; border: 1px solid rgba(53, 211, 232, .55); background: rgba(34, 180, 220, .12); color: #7de6f4;
      font-size: 11px; padding: 5px 0; border-radius: 6px; cursor: pointer;
      &:hover { background: rgba(34, 180, 220, .25); }
      &.is-primary { border-color: rgba(56, 160, 255, .6); background: rgba(56, 160, 255, .14); color: #9fd4ff; }
    }
  }
}
@keyframes tsc-pop { from { opacity: 0; transform: translate(-50%, -98%) scale(.92); } to { opacity: 1; transform: translate(-50%, -105%) scale(1); } }
@keyframes tsc-blink { 0%, 100% { opacity: 1; } 50% { opacity: .35; } }
</style>
