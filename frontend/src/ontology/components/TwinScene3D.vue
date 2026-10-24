<template>
  <div ref="host" class="tscene" :class="{ 'is-2d': mode === '2d' }">
    <!-- 左侧工具条 -->
    <div class="tscene__tools">
      <button class="tscene__tool" :title="t('kg.tw.resetView')" @click="resetView"><t-icon name="refresh" /></button>
      <button class="tscene__tool" :title="t('kg.tw.zoomIn')" @click="dolly(-4)"><t-icon name="add" /></button>
      <button class="tscene__tool" :title="t('kg.tw.zoomOut')" @click="dolly(4)"><t-icon name="remove" /></button>
      <button class="tscene__tool" :title="t('kg.tw.autoRotate')" :class="{ 'is-on': autoRotate }" @click="toggleRotate">
        <t-icon name="play-circle" />
      </button>
    </div>
    <!-- 右上:2D/3D 切换 + 小地图 -->
    <div class="tscene__corner">
      <div class="tscene__mode">
        <button :class="{ 'is-on': mode === '2d' }" @click="setMode('2d')">2D</button>
        <button :class="{ 'is-on': mode === '3d' }" @click="setMode('3d')">3D</button>
      </div>
      <canvas ref="miniEl" class="tscene__mini" width="118" height="68" />
    </div>
    <!-- 浮动徽标层 + 设备详情卡(由 three 投影驱动) -->
    <div ref="overlay" class="tscene__overlay">
      <div v-if="cardRow" ref="cardEl" class="tscene__card" :style="cardStyle">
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
          <button @click="emit('select', cardRow)">{{ t('kg.tw.viewDetail') }}</button>
          <button class="is-ghost" @click="closeCard">{{ t('kg.common.close') }}</button>
        </div>
      </div>
    </div>
    <div v-if="!rows.length" class="tscene__empty">{{ t('kg.tw.sceneEmpty') }}</div>
  </div>
</template>

<script setup lang="ts">
// 3D 产线场景(three.js 程序化建模,免素材):车间地面+黄色车道线+中央传送带+
// 设备形体按类型变体(CNC/冲压/机械臂/装配检测)+状态发光与告警脉冲+HTML 浮动徽标
// (投影驱动)+点击详情卡+小地图+2D/3D 视角切换。卸载全量释放。
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = withDefaults(defineProps<{
  rows: Array<Record<string, any>>
  labelAttr?: string
  statusAttr?: string
  warnBelow?: number
  viewMode?: '3d' | '2d'
  autoRotate?: boolean
}>(), { autoRotate: true })
const emit = defineEmits<{ (e: 'select', row: Record<string, any>): void }>()
const { t } = useI18n()

const host = ref<HTMLElement>()
const overlay = ref<HTMLElement>()
const miniEl = ref<HTMLCanvasElement>()
const mode = ref<'3d' | '2d'>('3d')
const cardRow = ref<Record<string, any> | null>(null)
const cardStyle = ref<Record<string, string>>({})
const cardEl = ref<HTMLElement>()
let cardMachine: any = null

let renderer: any = null
let scene: any = null
let camera: any = null
let controls: any = null
let raf = 0
let ro: ResizeObserver | null = null
let THREE: any = null
let raycaster: any = null
let pointer: any = null
let homePos: any = null
const pickables: any[] = []
const machines: any[] = [] // {mesh(group), row, status, phase, baseY}
const badges: Array<{ el: HTMLElement; pos: any }> = []
const movers: any[] = [] // 传送带上的动件
const rams: any[] = [] // 冲压头
const arms: any[] = [] // 机械臂
let disposed = false

const STATUS_COLORS: Record<string, number> = { normal: 0x10b981, warning: 0xf59e0b, alert: 0xef4444, muted: 0x64748b }
const STATUS_HEX: Record<string, string> = { normal: '#10b981', warning: '#f59e0b', alert: '#ef4444', muted: '#64748b' }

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
    [/oee/i, true], [/温度|temp/i, true], [/振动|vibration/i, true], [/编号|code|id$/i, false],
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
  return out.slice(0, 5)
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
  return new THREE.MeshStandardMaterial({ color, roughness: opts.rough ?? 0.6, metalness: opts.metal ?? 0.35,
    emissive: opts.emissive ?? 0x000000, emissiveIntensity: opts.ei ?? 0, transparent: !!opts.opacity, opacity: opts.opacity ?? 1 })
}
function box(w: number, h: number, d: number, m: any, x = 0, y = 0, z = 0): any {
  const mesh = new THREE.Mesh(new THREE.BoxGeometry(w, h, d), m)
  mesh.position.set(x, y, z)
  return mesh
}

// 设备形体:按类型关键字出不同机体,状态色以发光条带呈现
function buildMachine(row: Record<string, any>, st: string): any {
  const g = new THREE.Group()
  const ty = typeOf(row)
  const accent = STATUS_COLORS[st]
  const bodyC = 0x24344f
  const dark = 0x182338
  const accentMat = mat(accent, { emissive: accent, ei: st === 'muted' ? 0.08 : 0.85, rough: 0.4 })
  const bodyMat = mat(bodyC, { rough: 0.55, metal: 0.45 })
  const darkMat = mat(dark, { rough: 0.7, metal: 0.3 })

  if (/机器人|机械臂|robot|arm/i.test(ty)) {
    // 关节机械臂:基座+大臂+小臂+腕
    const base = new THREE.Mesh(new THREE.CylinderGeometry(0.9, 1.1, 0.5, 24), darkMat)
    base.position.y = 0.25
    g.add(base)
    const column = new THREE.Mesh(new THREE.CylinderGeometry(0.5, 0.6, 1.1, 20), bodyMat)
    column.position.y = 1.05
    g.add(column)
    const shoulder = new THREE.Mesh(new THREE.SphereGeometry(0.55, 18, 14), accentMat)
    shoulder.position.y = 1.75
    g.add(shoulder)
    const upper = new THREE.Group()
    const upperArm = box(0.5, 2.3, 0.5, bodyMat, 0, 1.15, 0)
    upper.add(upperArm)
    upper.position.y = 1.75
    upper.rotation.z = -0.5
    g.add(upper)
    const elbow = new THREE.Mesh(new THREE.SphereGeometry(0.4, 16, 12), accentMat)
    elbow.position.set(0, 2.25, 0)
    upper.add(elbow)
    const fore = new THREE.Group()
    fore.add(box(0.36, 1.8, 0.36, bodyMat, 0, 0.9, 0))
    const wrist = new THREE.Mesh(new THREE.CylinderGeometry(0.16, 0.28, 0.5, 12), accentMat)
    wrist.position.y = 1.95
    fore.add(wrist)
    fore.position.y = 2.25
    fore.rotation.z = 0.9
    upper.add(fore)
    arms.push({ pivot: upper, base: g, phase: Math.random() * Math.PI * 2, fore })
  } else if (/冲压|press/i.test(ty)) {
    // 框式冲压机:立柱+横梁+往复冲头
    g.add(box(3.2, 0.4, 2.4, darkMat, 0, 0.2, 0))
    for (const dz of [-0.95, 0.95]) {
      g.add(box(0.45, 3.2, 0.45, bodyMat, -1.3, 1.8, dz))
      g.add(box(0.45, 3.2, 0.45, bodyMat, 1.3, 1.8, dz))
    }
    g.add(box(3.2, 0.7, 2.4, bodyMat, 0, 3.55, 0))
    const ram = box(1.8, 0.9, 1.6, mat(0x33455f, { metal: 0.6, rough: 0.4 }), 0, 2.5, 0)
    g.add(ram)
    rams.push({ mesh: ram, baseY: 2.5, phase: Math.random() * Math.PI * 2 })
    const die = box(1.6, 0.5, 1.4, darkMat, 0, 0.65, 0)
    g.add(die)
    g.add(box(0.5, 0.12, 0.12, accentMat, -1.3, 3.3, 1.28))
    g.add(box(0.5, 0.12, 0.12, accentMat, 0.8, 3.3, 1.28))
  } else if (/检测|测量|装配|视觉|assembly|inspect|vision/i.test(ty)) {
    // 装配/检测工位:工作台+龙门+扫描灯
    g.add(box(3.6, 0.9, 2, darkMat, 0, 0.45, 0))
    g.add(box(3.2, 0.12, 1.7, mat(0x2c3e5c, { rough: 0.4, metal: 0.5 }), 0, 0.95, 0))
    for (const dx of [-1.5, 1.5]) g.add(box(0.28, 2.4, 0.28, bodyMat, dx, 2.1, 0))
    g.add(box(3.4, 0.3, 0.34, bodyMat, 0, 3.3, 0))
    const lamp = new THREE.Mesh(new THREE.CylinderGeometry(0.22, 0.34, 0.5, 14),
      mat(accent, { emissive: accent, ei: 0.8 }))
    lamp.position.set(0.6, 3.0, 0)
    g.add(lamp)
    const belt = box(3.0, 0.1, 0.8, mat(0x1b2740, { rough: 0.9 }), 0, 1.03, 0.3)
    g.add(belt)
    g.add(box(3.6, 0.1, 0.12, accentMat, 0, 0.94, -0.95))
  } else {
    // CNC/机床:机身+主轴头+操作屏
    g.add(box(0.4, 0.5, 3.4, darkMat, -1.2, 0.25, 0))
    g.add(box(0.4, 0.5, 3.4, darkMat, 1.2, 0.25, 0))
    g.add(box(3.0, 1.2, 3.6, bodyMat, 0, 0.9, 0))
    g.add(box(2.4, 0.9, 1.6, darkMat, 0, 1.9, -0.4))
    const spindle = new THREE.Mesh(new THREE.CylinderGeometry(0.28, 0.34, 1.1, 16), mat(0x33455f, { metal: 0.6 }))
    spindle.position.set(0, 2.3, 0.35)
    g.add(spindle)
    const panel = box(0.14, 1.1, 0.9, mat(0x101b2e), 1.62, 2.0, 0.9)
    g.add(panel)
    const screen = box(0.05, 0.7, 0.6, mat(0x22d3ee, { emissive: 0x22d3ee, ei: 0.9 }), 1.71, 2.05, 0.9)
    g.add(screen)
    g.add(box(3.0, 0.14, 0.14, accentMat, 0, 1.56, 1.85))
  }
  // 底座 + 状态光环
  const baseRing = new THREE.Mesh(new THREE.RingGeometry(1.7, 1.95, 40),
    new THREE.MeshBasicMaterial({ color: accent, transparent: true, opacity: st === 'muted' ? 0.15 : 0.4, side: THREE.DoubleSide }))
  baseRing.rotation.x = -Math.PI / 2
  baseRing.position.y = 0.03
  g.add(baseRing)
  return g
}

function makeBadge(text: string, st: string): HTMLElement {
  const el = document.createElement('div')
  el.className = 'tscene__badge'
  el.innerHTML = `<span class="tscene__badge-dot" style="background:${STATUS_HEX[st]};box-shadow:0 0 8px ${STATUS_HEX[st]}"></span>${text}`
  overlay.value?.appendChild(el)
  return el
}

function drawMinimap() {
  const cv = miniEl.value
  if (!cv) return
  const ctx = cv.getContext('2d')!
  ctx.clearRect(0, 0, cv.width, cv.height)
  ctx.fillStyle = 'rgba(8, 15, 30, 0.78)'
  ctx.strokeStyle = 'rgba(72, 140, 255, 0.5)'
  ctx.lineWidth = 1
  ctx.fillRect(0.5, 0.5, cv.width - 1, cv.height - 1)
  ctx.strokeRect(0.5, 0.5, cv.width - 1, cv.height - 1)
  // 地图坐标:世界 x∈[-28,28] z∈[-16,16]
  const px = (x: number) => ((x + 26) / 52) * (cv.width - 12) + 6
  const pz = (z: number) => ((z + 20) / 40) * (cv.height - 12) + 6
  ctx.strokeStyle = 'rgba(250, 204, 21, 0.5)'
  ctx.setLineDash([3, 3])
  ctx.beginPath()
  ctx.moveTo(px(0), 6); ctx.lineTo(px(0), cv.height - 6)
  ctx.stroke()
  ctx.setLineDash([])
  for (const m of machines) {
    const p = m.mesh.position
    ctx.fillStyle = STATUS_HEX[m.status]
    ctx.beginPath()
    ctx.arc(px(p.x), pz(p.z), 2.4, 0, Math.PI * 2)
    ctx.fill()
  }
}

async function build() {
  if (!host.value || !props.rows.length) return
  if (!THREE) THREE = await import('three')
  const { OrbitControls } = await import('three/examples/jsm/controls/OrbitControls.js')
  const w = host.value.clientWidth || 640
  const h = host.value.clientHeight || 380

  scene = new THREE.Scene()
  scene.background = new THREE.Color(0x070e1a)
  scene.fog = new THREE.Fog(0x070e1a, 70, 150)

  camera = new THREE.PerspectiveCamera(44, w / h, 0.1, 500)
  homePos = new THREE.Vector3(0, 12, 27)
  camera.position.copy(homePos)
  renderer = new THREE.WebGLRenderer({ antialias: true })
  renderer.setSize(w, h)
  renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
  host.value.appendChild(renderer.domElement)

  controls = new OrbitControls(camera, renderer.domElement)
  controls.enableDamping = true
  controls.maxPolarAngle = Math.PI / 2.08
  controls.minDistance = 12
  controls.maxDistance = 90
  controls.target.set(0, 1, -5)
  controls.autoRotate = props.autoRotate && mode.value === '3d'
  controls.autoRotateSpeed = 0.5

  // 灯光:冷色环境 + 主方向光 + 两盏蓝色点光
  scene.add(new THREE.AmbientLight(0x9db3d6, 1.15))
  scene.add(new THREE.HemisphereLight(0x4a6ea8, 0x0c1526, 0.7))
  const dir = new THREE.DirectionalLight(0xfff4e0, 1.6)
  dir.position.set(24, 34, 14)
  scene.add(dir)
  const fill = new THREE.DirectionalLight(0x8ab6ff, 0.55)
  fill.position.set(-14, 22, -26)
  scene.add(fill)
  for (const [x, z] of [[-6, -12], [6, 10]]) {
    const pt = new THREE.PointLight(0x38bdf8, 0.9, 46)
    pt.position.set(x, 9, z)
    scene.add(pt)
  }

  // 地面 + 网格
  const ground = new THREE.Mesh(
    new THREE.PlaneGeometry(56, 36),
    new THREE.MeshStandardMaterial({ color: 0x0c1526, roughness: 0.94, metalness: 0.1 }),
  )
  ground.rotation.x = -Math.PI / 2
  scene.add(ground)
  const grid = new THREE.GridHelper(56, 28, 0x1d3050, 0x131f36)
  ;(grid.material as any).transparent = true
  ;(grid.material as any).opacity = 0.5
  scene.add(grid)

  // 黄色车道线(中央通道两侧虚线) + 斑马线
  const laneMat = new THREE.MeshBasicMaterial({ color: 0xfacc15 })
  for (const xOff of [-3.6, 3.6]) {
    for (let z = -26; z <= 26; z += 4.4) {
      const seg = new THREE.Mesh(new THREE.PlaneGeometry(0.18, 2.4), laneMat)
      seg.rotation.x = -Math.PI / 2
      seg.position.set(xOff, 0.02, z)
      scene.add(seg)
    }
  }
  for (let i = 0; i < 5; i++) {
    const zeb = new THREE.Mesh(new THREE.PlaneGeometry(1.4, 0.5), laneMat)
    zeb.rotation.x = -Math.PI / 2
    zeb.position.set(-5.6 + i * 2.8, 0.02, 24)
    scene.add(zeb)
  }
  // 车间立柱
  const postMat = mat(0x1b2a45, { rough: 0.8 })
  for (const x of [-11.5, 11.5]) {
    for (const z of [-15, 15]) {
      scene.add(box(0.8, 10, 0.8, postMat, x, 5, z))
      scene.add(box(0.7, 0.3, 0.7, mat(0x1d5f7a, { emissive: 0x22d3ee, ei: 0.35 }), x, 9.2, z))
    }
  }

  // 中央传送带:带体+支脚+滚筒+流动料箱
  const beltLen = 52
  const belt = box(2.2, 0.32, beltLen, mat(0x16233c, { rough: 0.85, metal: 0.2 }), 0, 0.62, 0)
  scene.add(belt)
  const beltTop = box(1.7, 0.06, beltLen - 0.6, mat(0x0e1930, { rough: 0.95 }), 0, 0.81, 0)
  scene.add(beltTop)
  for (const dz of [-23, -11.5, 0, 11.5, 23]) {
    for (const dx of [-0.8, 0.8]) scene.add(box(0.5, 0.5, 0.5, postMat, dx, 0.25, dz))
  }
  for (let z = -24; z <= 24; z += 1.4) {
    const roller = new THREE.Mesh(new THREE.CylinderGeometry(0.09, 0.09, 1.9, 10), mat(0x2b3d5e, { metal: 0.6, rough: 0.35 }))
    roller.rotation.x = Math.PI / 2
    roller.position.set(0, 0.78, z)
    scene.add(roller)
  }
  for (let i = 0; i < 6; i++) {
    const crate = box(1.05, 0.7, 1.05, mat(0x2f4a6e, { emissive: 0x38bdf8, ei: 0.18, rough: 0.5 }), 0, 1.2, -21 + i * 8)
    scene.add(crate)
    movers.push({ mesh: crate, speed: 1.6 + Math.random() * 0.8, from: -24, to: 24, axis: 'z' })
  }

  // 设备双排布置
  const n = props.rows.length
  const per = Math.ceil(n / 2)
  props.rows.forEach((row, i) => {
    const st = classify(row)
    const side = i % 2 // 0 左列 1 右列
    const col = Math.floor(i / 2)
    const x = side === 0 ? -6.4 : 6.4
    const z = -18.2 + col * 5.2
    const machine = buildMachine(row, st)
    machine.position.set(x, 0, z)
    machine.rotation.y = side === 0 ? Math.PI / 2 : -Math.PI / 2 // 面向中央传送带
    machine.userData = { row, st, phase: Math.random() * Math.PI * 2 }
    scene.add(machine)
    pickables.push(machine)
    machines.push({ mesh: machine, row, status: st, phase: Math.random() * Math.PI * 2 })
    const badge = makeBadge(labelOf(row, i), st)
    badge.addEventListener('click', (ev) => { ev.stopPropagation(); openCard(row, machine) })
    badges.push({ el: badge, pos: new THREE.Vector3(x, 5.6, z) })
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
    if (moved > 6) return // 拖拽视角,不算点击
    onPick(ev)
  })

  ro = new ResizeObserver(() => {
    if (!host.value || !renderer) return
    const nw = host.value.clientWidth
    const nh = host.value.clientHeight
    if (nw && nh) {
      renderer.setSize(nw, nh)
      camera.aspect = nw / nh
      camera.updateProjectionMatrix()
    }
  })
  ro.observe(host.value)

  // 扫描环
  const ring = new THREE.Mesh(
    new THREE.RingGeometry(1, 1.05, 72),
    new THREE.MeshBasicMaterial({ color: 0x22d3ee, transparent: true, opacity: 0.5, side: THREE.DoubleSide }),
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
      if (m.status === 'alert') {
        m.mesh.position.y = 0.06 * Math.sin(t2 * 2.4 + m.phase)
      }
    }
    for (const r of rams) r.mesh.position.y = r.baseY + 0.55 * Math.abs(Math.sin(t2 * 2.1 + r.phase))
    for (const a of arms) {
      a.base.rotation.y = t2 * 0.5 + a.phase
      a.pivot.rotation.z = -0.5 + 0.22 * Math.sin(t2 * 1.4 + a.phase)
      a.fore.rotation.z = 0.9 + 0.3 * Math.sin(t2 * 1.4 + a.phase + 1)
    }
    for (const c of movers) {
      c.mesh.position.z += c.speed * 0.016
      if (c.mesh.position.z > c.to) c.mesh.position.z = c.from
    }
    const scanR = 3 + ((t2 * 5) % 40)
    ring.scale.set(scanR, scanR, 1)
    ;(ring.material as any).opacity = Math.max(0, 0.42 * (1 - scanR / 42))
    controls.update()
    renderer.render(scene, camera)
    // 徽标投影(每帧 15 台,代价可忽略)
    const rect = renderer.domElement.getBoundingClientRect()
    const cw = host.value?.clientWidth || rect.width
    const ch = host.value?.clientHeight || rect.height
    for (const b of badges) {
      v3.copy(b.pos).project(camera)
      const x = (v3.x * 0.5 + 0.5) * cw
      const y = (-v3.y * 0.5 + 0.5) * ch
      const vis = v3.z < 1
      b.el.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px) translate(-50%, -100%)`
      b.el.style.opacity = vis ? '1' : '0'
      b.el.style.pointerEvents = vis ? 'auto' : 'none'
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
  const pv = new THREE.Vector3(machine.position.x, 5.2, machine.position.z).project(camera)
  const cw = host.value?.clientWidth || 600
  const ch = host.value?.clientHeight || 360
  let x = (pv.x * 0.5 + 0.5) * cw
  let y = (-pv.y * 0.5 + 0.5) * ch
  x = Math.max(170, Math.min(cw - 170, x))
  y = Math.max(120, Math.min(ch - 130, y))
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
  camera.position.copy(homePos)
  controls.target.set(0, 1, -5)
  controls.enableRotate = true
  controls.autoRotate = props.autoRotate
  controls.update()
}
function setMode(m: '2d' | '3d') {
  mode.value = m
  if (!camera || !controls) return
  if (m === '2d') {
    camera.position.set(0, 52, 0.01)
    controls.target.set(0, 0, 0)
    controls.enableRotate = false
    controls.autoRotate = false
  } else {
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
  if (controls.autoRotate) mode.value = '3d'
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
  try { controls?.dispose() } catch { /* noop */ }
  scene?.traverse((obj: any) => {
    obj.geometry?.dispose?.()
    if (obj.material) {
      const mats = Array.isArray(obj.material) ? obj.material : [obj.material]
      for (const m of mats) { m.map?.dispose?.(); m.dispose?.() }
    }
  })
  renderer?.dispose?.()
  if (renderer?.domElement?.parentNode === host.value) host.value?.removeChild(renderer.domElement)
  renderer = null
  scene = null
  camera = null
  controls = null
}

onMounted(build)
watch(() => [props.rows, props.viewMode], () => {
  dispose()
  disposed = false
  cardRow.value = null
  build()
})
watch(() => props.autoRotate, (v) => { if (controls && mode.value === '3d') controls.autoRotate = v })
onBeforeUnmount(dispose)
</script>

<style lang="less" scoped>
.tscene {
  width: 100%; height: 100%; position: relative; background: #070e1a; overflow: hidden;
  :deep(canvas) { display: block; }
  &__empty { display: flex; align-items: center; justify-content: center; height: 100%; color: #55688a; font-size: 12px; }

  &__tools {
    position: absolute; left: 10px; top: 12px; z-index: 5; display: flex; flex-direction: column; gap: 4px;
  }
  &__tool {
    width: 30px; height: 30px; border-radius: 6px; border: 1px solid rgba(72, 140, 255, .35);
    background: rgba(10, 20, 40, .78); color: #9fc3f2; cursor: pointer; display: flex; align-items: center; justify-content: center;
    font-size: 14px; transition: all .2s;
    &:hover { border-color: #38bdf8; color: #38bdf8; box-shadow: 0 0 10px rgba(56, 189, 248, .3); }
    &.is-on { color: #22d3ee; border-color: rgba(34, 211, 238, .6); }
  }
  &__corner { position: absolute; right: 10px; top: 12px; z-index: 5; display: flex; flex-direction: column; align-items: flex-end; gap: 6px; }
  &__mode {
    display: flex; border: 1px solid rgba(72, 140, 255, .4); border-radius: 6px; overflow: hidden;
    button {
      border: none; background: rgba(10, 20, 40, .8); color: #7d93b8; font-size: 11px; font-weight: 700;
      padding: 4px 12px; cursor: pointer; letter-spacing: 1px;
      &.is-on { background: rgba(34, 211, 238, .16); color: #22d3ee; text-shadow: 0 0 8px rgba(34, 211, 238, .6); }
    }
  }
  &__mini { border: 1px solid rgba(72, 140, 255, .4); border-radius: 6px; }

  &__overlay { position: absolute; inset: 0; z-index: 4; pointer-events: none; overflow: hidden; }
  :deep(.tscene__badge) {
    position: absolute; left: 0; top: 0; pointer-events: auto; cursor: pointer;
    display: inline-flex; align-items: center; gap: 5px; white-space: nowrap;
    font-size: 11px; font-weight: 600; color: #dbe9ff;
    background: rgba(9, 17, 34, .82); border: 1px solid rgba(72, 140, 255, .4);
    border-radius: 20px; padding: 3px 9px 3px 7px;
    box-shadow: 0 2px 10px rgba(3, 8, 20, .6);
    transition: opacity .2s, box-shadow .2s;
    &:hover { border-color: #38bdf8; box-shadow: 0 0 12px rgba(56, 189, 248, .45); }
  }
  :deep(.tscene__badge-dot) { width: 7px; height: 7px; border-radius: 50%; flex: 0 0 auto; }

  &__card {
    position: absolute; z-index: 6; width: 216px; pointer-events: auto;
    background: linear-gradient(165deg, rgba(16, 30, 56, .97), rgba(11, 21, 42, .97));
    border: 1px solid rgba(72, 140, 255, .55); border-radius: 10px;
    box-shadow: 0 10px 34px rgba(2, 8, 22, .8), 0 0 18px rgba(34, 100, 200, .25);
    transform: translate(-50%, -105%);
    animation: tsc-pop .18s ease both;
  }
  &__card-h { display: flex; align-items: center; gap: 7px; padding: 9px 10px 7px; border-bottom: 1px solid rgba(72, 140, 255, .25); }
  &__card-dot { width: 9px; height: 9px; border-radius: 50%; flex: 0 0 auto;
    &.is-normal { background: #10b981; box-shadow: 0 0 8px #10b981; }
    &.is-warning { background: #f59e0b; box-shadow: 0 0 8px #f59e0b; }
    &.is-alert { background: #ef4444; box-shadow: 0 0 8px #ef4444; animation: tsc-blink 1s infinite; }
    &.is-muted { background: #64748b; } }
  &__card-name { font-size: 13px; font-weight: 700; color: #e8f3ff; flex: 1; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  &__card-tag { font-size: 10px; padding: 1px 7px; border-radius: 9px;
    &.is-normal { background: rgba(16, 185, 129, .16); color: #34d399; }
    &.is-warning { background: rgba(245, 158, 11, .16); color: #fbbf24; }
    &.is-alert { background: rgba(239, 68, 68, .18); color: #f87171; }
    &.is-muted { background: rgba(100, 116, 139, .18); color: #94a3b8; } }
  &__card-x { border: none; background: transparent; color: #7d93b8; cursor: pointer; padding: 0 2px; &:hover { color: #f87171; } }
  &__card-b { padding: 6px 10px; }
  &__card-kv {
    display: flex; justify-content: space-between; gap: 10px; font-size: 11px; padding: 4px 0;
    border-bottom: 1px dashed rgba(72, 140, 255, .14);
    span:first-child { color: #7d93b8; flex: 0 0 auto; }
    span:last-child { color: #dce8fb; text-align: right; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    span.is-num { font-variant-numeric: tabular-nums; color: #7fe3ff; }
  }
  &__card-f { display: flex; gap: 8px; padding: 8px 10px 10px;
    button {
      flex: 1; border: 1px solid rgba(56, 160, 255, .5); background: rgba(56, 160, 255, .14); color: #9fd4ff;
      font-size: 11px; padding: 5px 0; border-radius: 6px; cursor: pointer;
      &:hover { background: rgba(56, 160, 255, .28); }
      &.is-ghost { border-color: rgba(125, 147, 184, .4); background: transparent; color: #7d93b8; }
    }
  }
}
@keyframes tsc-pop { from { opacity: 0; transform: translate(-50%, -98%) scale(.92); } to { opacity: 1; transform: translate(-50%, -105%) scale(1); } }
@keyframes tsc-blink { 0%, 100% { opacity: 1; } 50% { opacity: .35; } }
</style>
