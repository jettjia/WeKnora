<template>
  <div ref="host" class="tscene">
    <div v-if="!rows.length" class="tscene__empty">{{ t('kg.tw.sceneEmpty') }}</div>
  </div>
</template>

<script setup lang="ts">
// 3D 场景组件(three.js 程序化几何,免素材):设备实体盒体 + 状态着色(告警脉冲) +
// 标签 Sprite + 轨道控制器 + 射线拾取点击回调。实体自动网格布局;卸载全量释放。
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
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
let renderer: any = null
let scene: any = null
let camera: any = null
let controls: any = null
let raf = 0
let ro: ResizeObserver | null = null
let THREE: any = null
let raycaster: any = null
let pointer: any = null
const pickables: any[] = []
const meshes: any[] = []
let disposed = false

function statusOf(row: Record<string, any>): 'normal' | 'alert' | 'muted' {
  const attr = props.statusAttr || ''
  if (!attr) return 'normal'
  const v = row[attr]
  if (v === undefined || v === null || v === '') return 'muted'
  const num = Number(v)
  if (!Number.isNaN(num) && props.warnBelow !== undefined && props.warnBelow !== null) {
    return num < props.warnBelow ? 'alert' : 'normal'
  }
  const s = String(v)
  if (/停机|故障|告警|异常|报警|alert|fail|error/i.test(s)) return 'alert'
  return 'normal'
}

function labelOf(row: Record<string, any>, i: number): string {
  const la = props.labelAttr
  if (la && row[la] !== undefined && row[la] !== null && row[la] !== '') return String(row[la])
  for (const k of Object.keys(row)) {
    const v = row[k]
    if (typeof v === 'string' && v && !/^[0-9.]+$/.test(v)) return v
  }
  return `E${i + 1}`
}

function makeLabelSprite(text: string, color: string): any {
  const canvas = document.createElement('canvas')
  canvas.width = 256
  canvas.height = 64
  const ctx = canvas.getContext('2d')!
  ctx.fillStyle = 'rgba(10,16,28,0.82)'
  ctx.roundRect?.(2, 2, 252, 60, 12)
  ctx.fill()
  ctx.strokeStyle = color
  ctx.lineWidth = 2
  ctx.roundRect?.(2, 2, 252, 60, 12)
  ctx.stroke()
  ctx.font = '600 30px "PingFang SC", "Microsoft YaHei", sans-serif'
  ctx.fillStyle = '#e8f0ff'
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  ctx.fillText(text.slice(0, 12), 128, 34)
  const tex = new THREE.CanvasTexture(canvas)
  const mat = new THREE.SpriteMaterial({ map: tex, transparent: true, depthTest: false })
  const sprite = new THREE.Sprite(mat)
  sprite.scale.set(6, 1.5, 1)
  return sprite
}

async function build() {
  if (!host.value || !props.rows.length) return
  if (!THREE) THREE = await import('three')
  const { OrbitControls } = await import('three/examples/jsm/controls/OrbitControls.js')
  const w = host.value.clientWidth || 640
  const h = host.value.clientHeight || 360

  scene = new THREE.Scene()
  scene.background = new THREE.Color(0x0a1220)
  scene.fog = new THREE.Fog(0x0a1220, 60, 140)

  camera = new THREE.PerspectiveCamera(50, w / h, 0.1, 400)
  camera.position.set(0, 26, 34)
  renderer = new THREE.WebGLRenderer({ antialias: true })
  renderer.setSize(w, h)
  renderer.setPixelRatio(Math.min(window.devicePixelRatio, 2))
  host.value.appendChild(renderer.domElement)

  controls = new OrbitControls(camera, renderer.domElement)
  controls.enableDamping = true
  controls.maxPolarAngle = Math.PI / 2.05

  scene.add(new THREE.AmbientLight(0x8899bb, 1.1))
  const dir = new THREE.DirectionalLight(0xffffff, 1.6)
  dir.position.set(18, 30, 12)
  scene.add(dir)
  const grid = new THREE.GridHelper(60, 30, 0x1f3355, 0x14243c)
  scene.add(grid)
  const ground = new THREE.Mesh(
    new THREE.PlaneGeometry(60, 60),
    new THREE.MeshStandardMaterial({ color: 0x0d1728, roughness: 0.95 }),
  )
  ground.rotation.x = -Math.PI / 2
  ground.position.y = -0.02
  scene.add(ground)

  // 实体网格布局
  const n = props.rows.length
  const cols = Math.max(2, Math.ceil(Math.sqrt(n)))
  const spacing = 6.5
  const colors = { normal: 0x10b981, alert: 0xef4444, muted: 0x4b5a72 }
  props.rows.forEach((row, i) => {
    const st = statusOf(row)
    const cx = (i % cols - (cols - 1) / 2) * spacing
    const cz = (Math.floor(i / cols) - (Math.ceil(n / cols) - 1) / 2) * spacing
    const mat = new THREE.MeshStandardMaterial({
      color: colors[st], emissive: colors[st], emissiveIntensity: st === 'alert' ? 0.55 : 0.18,
      roughness: 0.55, metalness: 0.15, transparent: st === 'muted', opacity: st === 'muted' ? 0.55 : 1,
    })
    const mesh = new THREE.Mesh(new THREE.BoxGeometry(3.4, 2.4, 3.4), mat)
    mesh.position.set(cx, 1.2, cz)
    mesh.userData = { row, baseY: 1.2, st, phase: Math.random() * Math.PI * 2 }
    scene.add(mesh)
    pickables.push(mesh)
    meshes.push(mesh)
    // 立柱底座增强"设备"感
    const base = new THREE.Mesh(
      new THREE.CylinderGeometry(1.6, 1.9, 0.5, 24),
      new THREE.MeshStandardMaterial({ color: 0x16233c, roughness: 0.9 }),
    )
    base.position.set(cx, 0.25, cz)
    scene.add(base)
    const sprite = makeLabelSprite(labelOf(row, i), st === 'alert' ? '#ff8a8a' : '#7fe3c0')
    sprite.position.set(cx, 4.6, cz)
    scene.add(sprite)
  })

  raycaster = new THREE.Raycaster()
  pointer = new THREE.Vector2()
  renderer.domElement.addEventListener('pointerdown', onPointerDown)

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

  // 扫描环:雷达式扩散圆环
  const ring = new THREE.Mesh(
    new THREE.RingGeometry(1, 1.06, 64),
    new THREE.MeshBasicMaterial({ color: 0x22d3ee, transparent: true, opacity: 0.5, side: THREE.DoubleSide }),
  )
  ring.rotation.x = -Math.PI / 2
  ring.position.y = 0.05
  scene.add(ring)

  const clock = new THREE.Clock()
  const animate = () => {
    if (disposed) return
    raf = requestAnimationFrame(animate)
    const t = clock.getElapsedTime()
    for (const m of meshes) {
      if (m.userData.st === 'alert') {
        m.material.emissiveIntensity = 0.4 + 0.35 * Math.sin(t * 3 + m.userData.phase)
        m.position.y = m.userData.baseY + 0.12 * Math.sin(t * 2 + m.userData.phase)
      }
    }
    // 扫描环扩散:半径 2→34 循环,透明度随半径衰减
    const scanR = 2 + ((t * 6) % 32)
    ring.scale.set(scanR, scanR, 1)
    ;(ring.material as any).opacity = Math.max(0, 0.5 * (1 - scanR / 34))
    if (props.autoRotate) controls.autoRotate = true
    controls.autoRotateSpeed = 0.8
    controls.update()
    renderer.render(scene, camera)
  }
  animate()
}

function onPointerDown(ev: PointerEvent) {
  if (!renderer || !raycaster) return
  const rect = renderer.domElement.getBoundingClientRect()
  pointer.x = ((ev.clientX - rect.left) / rect.width) * 2 - 1
  pointer.y = -((ev.clientY - rect.top) / rect.height) * 2 + 1
  raycaster.setFromCamera(pointer, camera)
  const hits = raycaster.intersectObjects(pickables, false)
  if (hits.length) {
    emit('select', hits[0].object.userData.row)
  }
}

function dispose() {
  disposed = true
  cancelAnimationFrame(raf)
  ro?.disconnect()
  ro = null
  renderer?.domElement.removeEventListener('pointerdown', onPointerDown)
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
  pickables.length = 0
  meshes.length = 0
}

onMounted(build)
watch(() => [props.rows, props.viewMode], () => { dispose(); disposed = false; build() })
onBeforeUnmount(dispose)
</script>

<style lang="less" scoped>
.tscene { width: 100%; height: 100%; position: relative; background: #0a1220; border-radius: 8px; overflow: hidden;
  :deep(canvas) { display: block; }
  &__empty { display: flex; align-items: center; justify-content: center; height: 100%; color: var(--td-text-color-placeholder); font-size: 12px; }
}
</style>
