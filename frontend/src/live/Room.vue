<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  Ban,
  ChevronLeft,
  ChevronRight,
  CircleStop,
  Eraser,
  Eye,
  ImagePlus,
  Info,
  MonitorUp,
  MousePointer2,
  PencilLine,
  Send,
  ShieldCheck,
  Maximize2,
  Minimize2,
  Touchpad,
  Hand,
} from 'lucide-vue-next'
import type { Annotation, MediaPort, Session } from './hub'
import { publish, receiver } from './video'

declare global {
  interface Window {
    TapSkipNative?: {
      supportsAVC?: boolean
      startShare: (preferAVC?: boolean) => void
      stopShare: () => void
      input?: (id: string, token: string, event: Record<string, unknown>) => boolean
    }
    tapSkipFrame?: (payload: string, codec: number) => void
    tapSkipEnded?: (reason: string) => void
  }
}

const props = defineProps<{ session: Session; rtt: number | null }>()
const emit = defineEmits<{
  signal: [type: 'decline' | 'accept' | 'ask' | 'grant' | 'revoke', source?: 'board' | 'screen']
  send: [id: string, codec: number, data: Uint8Array]
  mark: [data: Annotation]
  systemSignal: [type: 'sys-request' | 'sys-grant' | 'sys-revoke']
  system: [event: Record<string, unknown>]
  systemRelease: []
  stop: [reason?: string]
}>()
const main = ref<HTMLCanvasElement>()
const markLayer = ref<HTMLCanvasElement>()
const host = computed(() => props.session.role === 'host')
const phase = computed(() => props.session.phase)
const board = computed(() => props.session.source === 'board')
const canWrite = computed(() => host.value || phase.value === 'control')
const native = ref(!!window.TapSkipNative)
const canShare = !!navigator.mediaDevices?.getDisplayMedia
const preview = ref<HTMLVideoElement>()
const usingNative = ref(false)
const pending = ref(false)
const warning = ref('')
const note = ref('')
const displayed = ref('')
const frames = ref(0)
const fps = ref(0)
const first = ref(0)
const codecName = ref('')
const dimensions = ref('')
const viewerStarted = ref(0)
const info = ref(false)
const fileInput = ref<HTMLInputElement>()
const withinScreen = computed(() => host.value && !board.value)
const systemAllowed = computed(() => props.session.system === 'allowed' && props.session.source === 'screen')
const systemRequested = computed(() => props.session.system === 'requested')
const screenSystemReady = computed(() => systemAllowed.value && frames.value > 0)
let closed = false
let stream: MediaStream | undefined
let sending: (() => void) | undefined
let receiving: ReturnType<typeof receiver> | undefined
let initialTimer = 0,
  statsTimer = 0,
  lastCount = 0
let activePointer: number | null = null
let lastPoint = 0
let lastMark: { x: number; y: number; ts: number } | undefined
let picture: ImageBitmap | undefined
let slides: File[] = []
let slideIndex = 0,
  slideVersion = 0
let queuedNative: { codec: number; data: Uint8Array } | undefined
const touchpad = ref(false)
const expanded = ref(false)
const cursor = ref({ x: 0.5, y: 0.5 })
const thumbnail = ref<HTMLCanvasElement>()
let lastThumbnail = 0
let downX = 0,
  downY = 0,
  moved = false
let padX = 0,
  padY = 0
let startedTouch = 0
let source: 'board' | 'screen' | undefined
// Physical key code -> logical key sent to the host. A keyup's `key` can change
// after a modifier is released (Shift+1 then Shift up reports key "1"), but its
// code stays Digit1, so the originally sent key must be remembered.
const heldKeys = new Map<string, string>()
let heldPointer = false
let heldButton = 0
let systemPoint = { x: 0.5, y: 0.5 }
let activeSystemPointer: number | null = null
let lastSystemMove = 0
let pendingSystemMove: { x: number; y: number; button: number } | undefined
let systemMoveTimer: number | undefined
const id = props.session.id

function announceTrack() {
  native.value = !!window.TapSkipNative
}
function close() {
  if (closed) return
  closed = true
  clearTimeout(initialTimer)
  clearInterval(statsTimer)
  window.removeEventListener('tapskipnative', announceTrack)
  delete window.tapSkipFrame
  delete window.tapSkipEnded
  queuedNative = undefined
  slides = []
  slideVersion++
  if (usingNative.value) {
    try {
      window.TapSkipNative?.stopShare()
    } catch {
      /* native surface already closed */
    }
  }
  stream?.getTracks().forEach((t) => t.stop())
  stream = undefined
  sending?.()
  receiving?.stop()
  picture?.close()
  picture = undefined
  if (preview.value) preview.value.srcObject = null
  for (const c of [main.value, markLayer.value, thumbnail.value]) if (c) c.width = c.height = 1
  displayed.value = ''
  note.value = ''
  clearSystemMove()
  releaseHeldKeys()
  if (heldPointer)
    emit('system', { action: 'pointer', phase: 'up', x: systemPoint.x, y: systemPoint.y, button: heldButton })
  heldPointer = false
  heldButton = 0
  activeSystemPointer = null
  if (host.value && props.session.system === 'allowed') emit('systemRelease')
}
function terminate(reason = '本机已结束协助') {
  if (closed) return
  close()
  emit('stop', reason)
}
function visual(codec: number) {
  if (closed) return
  if (!frames.value) {
    clearTimeout(initialTimer)
    first.value = Math.round(performance.now() - viewerStarted.value)
  }
  frames.value++
  codecName.value = codec === 1 ? 'JPEG' : 'H.264'
  const c = main.value
  if (!c) return
  if (!host.value || board.value) dimensions.value = `${c.width} × ${c.height}`
  else if (preview.value?.videoWidth)
    dimensions.value = `${preview.value.videoWidth} × ${preview.value.videoHeight}`
  if (markLayer.value && (markLayer.value.width !== c.width || markLayer.value.height !== c.height)) {
    markLayer.value.width = c.width
    markLayer.value.height = c.height
    lastMark = undefined
  }
  if (!host.value && thumbnail.value && (!lastThumbnail || performance.now() - lastThumbnail >= 1000)) {
    const mini = thumbnail.value
    lastThumbnail = performance.now()
    mini.height = Math.min(210, Math.round((mini.width * c.height) / c.width))
    mini.getContext('2d')?.drawImage(c, 0, 0, mini.width, mini.height)
  }
}
function sendFrame(codec: number, data: Uint8Array) {
  if (closed || phase.value === 'pending') return
  visual(codec)
  emit('send', id, codec, data)
}
function frame(codec: number, data: Uint8Array) {
  if (!closed) receiving?.push(codec, data)
}

function base() {
  const c = main.value!
  const ctx = c.getContext('2d')!
  ctx.fillStyle = '#fbf9f2'
  ctx.fillRect(0, 0, c.width, c.height)
  if (picture) {
    const k = Math.min(c.width / picture.width, c.height / picture.height)
    ctx.drawImage(
      picture,
      (c.width - picture.width * k) / 2,
      (c.height - picture.height * k) / 2,
      picture.width * k,
      picture.height * k,
    )
    ctx.fillStyle = '#12382e'
    ctx.fillRect(c.width - 175, 20, 155, 58)
    ctx.font = '30px sans-serif'
    ctx.fillStyle = '#fff'
    ctx.fillText(`${slideIndex + 1} / ${slides.length}`, c.width - 151, 59)
    return
  }
  ctx.fillStyle = '#d2ddd2'
  for (let y = 20; y < c.height; y += 40)
    for (let x = 20; x < c.width; x += 40) {
      ctx.beginPath()
      ctx.arc(x, y, 2, 0, 2 * Math.PI)
      ctx.fill()
    }
  ctx.fillStyle = '#175945'
  ctx.font = 'bold 42px sans-serif'
  ctx.fillText('TapSkip  /  协作白板', 60, 88)
  ctx.font = '28px monospace'
  ctx.fillText('#' + id.slice(-6), c.width - 200, 88)
}
function annotate(event: Annotation) {
  if (closed) return
  const c = board.value ? main.value : markLayer.value
  if (!c) return
  const ctx = c.getContext('2d')!
  if (event.type === 'page') {
    if (host.value && board.value && slides.length > 1) void showSlide(slideIndex + event.step)
    return
  }
  if (event.type === 'clear') {
    if (board.value) base()
    else ctx.clearRect(0, 0, c.width, c.height)
    displayed.value = ''
    lastMark = undefined
    return
  }
  if (event.type === 'note') {
    displayed.value = event.text
    if (board.value) {
      ctx.fillStyle = '#155945'
      ctx.fillRect(0, c.height - 144, c.width, 144)
      ctx.fillStyle = 'white'
      ctx.font = '36px sans-serif'
      const chars = Array.from(event.text)
      ctx.fillText(chars.slice(0, 60).join(''), 50, c.height - 87, c.width - 100)
      ctx.fillText(chars.slice(60).join(''), 50, c.height - 30, c.width - 100)
    }
    return
  }
  const x = event.x * c.width,
    y = event.y * c.height
  if (!board.value) ctx.clearRect(0, 0, c.width, c.height)
  const color = host.value && localGesture ? '#007b61' : '#e75837'
  ctx.beginPath()
  ctx.fillStyle = color
  ctx.strokeStyle = color
  const size = Math.max(4, c.width / 180)
  if (
    board.value &&
    lastMark &&
    performance.now() - lastMark.ts < 160 &&
    Math.hypot(x - lastMark.x, y - lastMark.y) < c.width * 0.1
  ) {
    ctx.lineWidth = size
    ctx.lineCap = 'round'
    ctx.moveTo(lastMark.x, lastMark.y)
    ctx.lineTo(x, y)
    ctx.stroke()
  }
  ctx.beginPath()
  ctx.arc(x, y, size * (board.value ? 0.8 : 2), 0, Math.PI * 2)
  ctx.fill()
  if (!board.value) {
    ctx.lineWidth = size * 0.45
    ctx.strokeStyle = 'white'
    ctx.stroke()
  }
  lastMark = { x, y, ts: performance.now() }
}
let localGesture = false
function edit(a: Annotation) {
  if (closed || !canWrite.value) return
  if (host.value) {
    localGesture = true
    annotate(a)
    localGesture = false
  } else {
    if (!board.value) annotate(a)
    emit('mark', a)
  }
}
function pointer(ev: PointerEvent) {
  if (!canWrite.value || !frames.value || closed || withinScreen.value) return
  const el = ev.currentTarget as HTMLCanvasElement
  if (ev.type === 'pointerdown') {
    if (activePointer !== null || ev.button !== 0) {
      activePointer = null
      return
    }
    activePointer = ev.pointerId
    el.setPointerCapture(ev.pointerId)
    lastMark = undefined
    downX = ev.clientX
    downY = ev.clientY
    padX = cursor.value.x
    padY = cursor.value.y
    moved = false
    startedTouch = performance.now()
  }
  if (ev.pointerId !== activePointer) return
  const rect = el.getBoundingClientRect()
  if (touchpad.value) {
    const dx = ev.clientX - downX,
      dy = ev.clientY - downY
    if (Math.hypot(dx, dy) > 4) moved = true
    const clamp = (value: number) => Math.max(0, Math.min(1, value))
    if (moved) cursor.value = { x: clamp(padX + dx / rect.width), y: clamp(padY + dy / rect.height) }
    if (ev.type === 'pointerup' && !moved) edit({ type: 'mark', ...cursor.value })
    if (moved && performance.now() - startedTouch > 420 && performance.now() - lastPoint >= 40) {
      lastPoint = performance.now()
      edit({ type: 'mark', ...cursor.value })
    }
    return
  }
  if (ev.type === 'pointerup' || (ev.type === 'pointermove' && performance.now() - lastPoint < 40)) return
  const x = (ev.clientX - rect.left) / rect.width,
    y = (ev.clientY - rect.top) / rect.height
  if (x < 0 || x > 1 || y < 0 || y > 1) return
  lastPoint = performance.now()
  edit({ type: 'mark', x, y })
}

function sysPointer(ev: PointerEvent) {
  if (closed || !screenSystemReady.value || host.value) return
  const c = ev.currentTarget as HTMLCanvasElement
  const r = c.getBoundingClientRect()
  const x = Math.max(0, Math.min(1, (ev.clientX - r.left) / r.width))
  const y = Math.max(0, Math.min(1, (ev.clientY - r.top) / r.height))
  if (ev.type === 'pointerdown') {
    if (ev.button > 2 || activeSystemPointer !== null) return
    systemPoint = { x, y }
    clearSystemMove()
    c.focus()
    c.setPointerCapture(ev.pointerId)
    activeSystemPointer = ev.pointerId
    heldPointer = true
    heldButton = ev.button
    emit('system', { action: 'pointer', phase: 'down', x, y, button: ev.button })
  } else if (ev.type === 'pointerup') {
    if (activeSystemPointer !== null && ev.pointerId !== activeSystemPointer) return
    systemPoint = { x, y }
    clearSystemMove()
    const button = heldPointer ? heldButton : Math.max(0, ev.button)
    activeSystemPointer = null
    heldPointer = false
    heldButton = 0
    emit('system', { action: 'pointer', phase: 'up', x, y, button })
  } else if (ev.type === 'pointermove') {
    if (activeSystemPointer !== null && ev.pointerId !== activeSystemPointer) return
    systemPoint = { x, y }
    queueSystemMove(x, y, heldPointer ? heldButton : 0)
  } else if (ev.type === 'pointercancel') {
    if (activeSystemPointer !== null && ev.pointerId !== activeSystemPointer) return
    clearSystemMove()
    const button = heldPointer ? heldButton : 0
    activeSystemPointer = null
    heldPointer = false
    heldButton = 0
    emit('system', { action: 'pointer', phase: 'cancel', x, y, button })
  }
}
function clearSystemMove() {
  if (systemMoveTimer !== undefined) window.clearTimeout(systemMoveTimer)
  systemMoveTimer = undefined
  pendingSystemMove = undefined
}
function queueSystemMove(x: number, y: number, button: number) {
  const wait = 16 - (performance.now() - lastSystemMove)
  if (wait <= 0) {
    lastSystemMove = performance.now()
    pendingSystemMove = undefined
    emit('system', { action: 'pointer', phase: 'move', x, y, button })
    return
  }
  pendingSystemMove = { x, y, button }
  if (systemMoveTimer !== undefined) return
  systemMoveTimer = window.setTimeout(() => {
    systemMoveTimer = undefined
    const move = pendingSystemMove
    pendingSystemMove = undefined
    if (!move || closed) return
    lastSystemMove = performance.now()
    emit('system', { action: 'pointer', phase: 'move', ...move })
  }, wait)
}
function sysWheel(ev: WheelEvent) {
  if (closed || !screenSystemReady.value || host.value) return
  ev.preventDefault()
  emit('system', { action: 'wheel', deltaX: -ev.deltaX, deltaY: -ev.deltaY })
}
function sysKey(ev: KeyboardEvent) {
  if (closed || !screenSystemReady.value || host.value) return
  if (ev.target instanceof HTMLInputElement || ev.target instanceof HTMLTextAreaElement) return
  ev.preventDefault()
  const identity = ev.code || ev.key
  if (ev.type === 'keydown') {
    const held = heldKeys.get(identity)
    if (held) {
      // Forward browser auto-repeat for ordinary keys; modifiers do not repeat.
      if (!ev.repeat || ['shift', 'control', 'alt', 'meta'].includes(held)) return
      emit('system', { action: 'key', phase: 'down', key: held, down: true })
      return
    }
    if (ev.repeat) return
    const key = keyName(ev)
    if (!key) return
    const alreadyHeld = Array.from(heldKeys.values()).includes(key)
    heldKeys.set(identity, key)
    if (!alreadyHeld) emit('system', { action: 'key', phase: 'down', key, down: true })
  } else {
    const key = heldKeys.get(identity)
    if (!key) return
    heldKeys.delete(identity)
    if (Array.from(heldKeys.values()).includes(key)) return
    emit('system', { action: 'key', phase: 'up', key, down: false })
  }
}
function releaseHeldKeys() {
  for (const key of new Set(heldKeys.values())) {
    emit('system', { action: 'key', phase: 'up', key, down: false })
  }
  heldKeys.clear()
}
function sysText() {
  if (closed || !systemAllowed.value || host.value) return
  const value = note.value.trim()
  if (!value) return
  emit('system', { action: 'text', text: value })
  note.value = ''
}
function keyName(ev: KeyboardEvent) {
  if (ev.key === 'Control') return 'control'
  if (ev.key === 'Shift') return 'shift'
  if (ev.key === 'Alt') return 'alt'
  if (ev.key === 'Meta') return 'meta'
  if (ev.key === 'Delete') return 'delete'
  if (ev.key === 'Backspace') return 'backspace'
  if (ev.key === 'Enter') return 'enter'
  if (ev.key === 'Tab') return 'tab'
  if (ev.key === 'Escape') return 'escape'
  if (ev.key === ' ') return 'space'
  if (ev.key.startsWith('Arrow')) return ev.key.toLowerCase()
  if (ev.key.length === 1) return ev.key
  return ev.key.length <= 20 ? ev.key.toLowerCase() : ''
}
function release() {
  activePointer = null
  lastMark = undefined
}
function releaseSystem() {
  clearSystemMove()
  releaseHeldKeys()
  if (heldPointer) {
    activeSystemPointer = null
    heldPointer = false
    emit('system', {
      action: 'pointer',
      phase: 'cancel',
      x: systemPoint.x,
      y: systemPoint.y,
      button: heldButton,
    })
    heldButton = 0
  }
}
function pageKey(event: KeyboardEvent) {
  if (event.key === 'Escape') {
    expanded.value = false
    release()
    return
  }
  if (
    closed ||
    !canWrite.value ||
    !board.value ||
    event.repeat ||
    event.isComposing ||
    event.target instanceof HTMLInputElement
  )
    return
  if (event.key === 'PageUp' || event.key === 'PageDown') {
    event.preventDefault()
    edit({ type: 'page', step: event.key === 'PageUp' ? -1 : 1 })
  }
}
function text() {
  const value = note.value.trim()
  if (!value) return
  edit({ type: 'note', text: value })
  note.value = ''
}
function loadPicture() {
  const files = Array.from(fileInput.value?.files ?? [])
  if (!files.length || !host.value || !board.value) return
  if (fileInput.value) fileInput.value.value = ''
  if (
    files.length > 20 ||
    files.some((f) => f.size > 8 * 1024 * 1024 || !['image/jpeg', 'image/png', 'image/webp'].includes(f.type))
  ) {
    warning.value = '请选择最多 20 张 PNG、WebP 或 JPEG 图片，每张不超过 8 MB'
    return
  }
  slides = files
  void showSlide(0)
}
async function showSlide(index: number) {
  if (!slides[index]) return
  const version = ++slideVersion
  try {
    const next = await createImageBitmap(slides[index])
    if (closed || slideVersion !== version) {
      next.close()
      return
    }
    slideIndex = index
    picture?.close()
    picture = next
    base()
    displayed.value = ''
    warning.value = ''
  } catch {
    warning.value = '图片读取失败，请更换 PNG 或 JPEG 图片'
  }
}
function confirm(kind: 'board' | 'screen') {
  if (closed || phase.value !== 'pending') return
  source = kind
  emit('signal', 'accept', kind)
}
async function share(kind: 'board' | 'screen') {
  if (pending.value || closed || !host.value || phase.value !== 'pending') return
  pending.value = true
  warning.value = ''
  if (kind === 'board') {
    confirm(kind)
    return
  }
  try {
    if (window.TapSkipNative) {
      usingNative.value = true
      window.tapSkipEnded = (reason) => terminate(reason || '本机系统已停止共享')
      window.tapSkipFrame = (payload, codec) => {
        if (closed || !usingNative.value || ![1, 2, 3].includes(codec) || payload.length > 2800000) return
        if (!source && codec === 3) return
        const bytes = atob(payload),
          data = new Uint8Array(bytes.length)
        for (let i = 0; i < bytes.length; i++) data[i] = bytes.charCodeAt(i)
        if (!source) confirm('screen')
        if (phase.value === 'pending') {
          if (codec !== 3) queuedNative = { codec, data }
          return
        }
        sendFrame(codec, data)
      }
      window.TapSkipNative.startShare(!props.session.peer.jpegOnly && !!window.TapSkipNative.supportsAVC)
      return
    }
    const fresh = await navigator.mediaDevices.getDisplayMedia({
      video: {
        width: { ideal: 1920, max: 1920 },
        height: { ideal: 1080, max: 1080 },
        frameRate: { ideal: 30, max: 30 },
      },
      audio: false,
    })
    if (closed || phase.value !== 'pending') {
      fresh.getTracks().forEach((t) => t.stop())
      return
    }
    stream = fresh
    stream.getVideoTracks()[0].addEventListener('ended', () => terminate('系统已停止共享'), { once: true })
    confirm('screen')
  } catch {
    pending.value = false
    warning.value = '已取消选择或系统不支持此共享方式，可选择白板。'
  }
}
function begin() {
  if (closed || viewerStarted.value) return
  viewerStarted.value = performance.now()
  initialTimer = window.setTimeout(() => terminate('16 秒内未收到可用画面'), 16000)
  statsTimer = window.setInterval(() => {
    fps.value = frames.value - lastCount
    lastCount = frames.value
  }, 1000)
  try {
    if (host.value) {
      if (usingNative.value) {
        if (queuedNative) sendFrame(queuedNative.codec, queuedNative.data)
        queuedNative = undefined
        return
      }
      if (board.value) base()
      else if (stream && preview.value) preview.value.srcObject = stream
      if (!board.value && !stream) {
        terminate('共享源已关闭')
        return
      }
      sending = publish(
        board.value ? main.value! : stream!,
        sendFrame,
        terminate,
        props.session.peer.jpegOnly,
      )
    } else receiving = receiver(main.value!, visual, terminate)
  } catch {
    terminate('当前设备无法打开画面，请检查媒体支持')
  }
}
watch(
  phase,
  (next, prev) => {
    if (next === 'view' && prev === 'pending') begin()
    if (next !== 'control') {
      release()
      note.value = ''
      touchpad.value = false
      if (!board.value) annotate({ type: 'clear' })
    }
  },
  { flush: 'post' },
)
watch(systemAllowed, (allowed) => {
  if (!allowed) releaseSystem()
})
onMounted(() => {
  window.addEventListener('tapskipnative', announceTrack)
  window.addEventListener('blur', releaseSystem)
  window.addEventListener('keydown', pageKey)
})
onBeforeUnmount(() => {
  window.removeEventListener('blur', releaseSystem)
  window.removeEventListener('keydown', pageKey)
  close()
})
defineExpose<MediaPort>({ frame, annotate, close })
</script>

<template>
  <section
    class="room"
    :class="{ expanded }"
    :data-phase="phase"
    :data-role="session.role"
    :data-frames="frames"
    :data-codec="codecName"
  >
    <Teleport to=".workspace .sidebar" v-if="!host && phase !== 'pending' && !expanded"
      ><div class="mini-preview">
        <small>正在查看 · {{ session.peer.name }}</small
        ><canvas ref="thumbnail" width="156" height="88" aria-label="共享画面缩略图" /></div
    ></Teleport>
    <div class="heading session-heading">
      <div>
        <small
          >{{ host ? '本机共享给' : phase === 'pending' ? '正在连接' : '正在查看' }} ·
          {{ id.slice(-6) }}</small
        >
        <h1>{{ session.peer.name }}</h1>
      </div>
      <button class="danger" data-testid="stop" @click="terminate()">
        <CircleStop /> {{ phase === 'pending' ? '取消申请' : '结束协助' }}
      </button>
    </div>
    <p v-if="warning" class="alert">{{ warning }}</p>
    <div class="permission" v-if="phase === 'pending'">
      <ShieldCheck />
      <h2>{{ host ? '对方想查看你的画面' : '等待对方确认' }}</h2>
      <p v-if="!host">请在 {{ session.peer.name }} 上选择要共享的内容。对方同意前不传画面。</p>
      <template v-else>
        <p>选择本次共享范围。先允许查看，标注权限单独确认。</p>
        <div class="actions">
          <button class="secondary" data-testid="decline" @click="emit('signal', 'decline')">婉拒</button>
          <button class="primary" :disabled="pending" data-testid="board" @click="share('board')">
            <PencilLine /> 只共享白板
          </button>
          <button
            v-if="canShare || native"
            class="primary"
            :disabled="pending"
            data-testid="screen"
            @click="share('screen')"
          >
            <MonitorUp /> 选择共享画面
          </button>
        </div>
        <small v-if="!native && !canShare"
          >此浏览器支持查看和白板协作。共享手机屏幕请使用 Android 客户端。</small
        >
        <small v-if="pending">正在等待系统确认和画面…</small>
      </template>
    </div>
    <div v-show="phase !== 'pending'" class="share-live">
      <div class="status-row">
        <span
          ><span class="dot"></span>{{ board ? '协作白板' : '屏幕共享' }} ·
          {{ phase === 'control' ? '可标注' : phase === 'requested' ? '等待标注许可' : '仅查看' }}</span
        >
        <div class="room-tools">
          <button
            v-if="canWrite && !withinScreen"
            :aria-pressed="touchpad"
            data-testid="pad"
            @click="touchpad = !touchpad"
          >
            <Hand v-if="touchpad" /><Touchpad v-else />{{ touchpad ? '切回直触' : '触控板' }}</button
          ><button @click="info = !info" :aria-expanded="info">
            <Info /> {{ codecName || '正在准备' }} <span v-if="fps">· {{ fps }} fps</span></button
          ><button :aria-label="expanded ? '还原' : '放大画面'" @click="expanded = !expanded">
            <Minimize2 v-if="expanded" /><Maximize2 v-else />
          </button>
        </div>
      </div>
      <p v-if="info" class="metrics">
        中继 · {{ dimensions }} · {{ host ? '首个编码包' : '首次绘制' }} {{ first }} ms · 中继往返
        {{ rtt ?? '—' }} ms · 已{{ host ? '生成' : '绘制' }} {{ frames }} 帧
      </p>
      <div class="surface" :class="{ writable: canWrite && !withinScreen }">
        <canvas
          ref="main"
          width="1920"
          height="1080"
          v-show="!withinScreen"
          data-testid="picture"
          @pointerdown="pointer"
          @pointermove="pointer"
          @pointerup="pointer"
          @lostpointercapture="release"
          @pointercancel="release"
        />
        <div
          v-if="systemAllowed && !withinScreen && !board"
          class="system-input-shield"
          tabindex="0"
          aria-label="远程系统画面"
          data-testid="system-surface"
          @pointerdown="sysPointer"
          @pointermove="sysPointer"
          @pointerup="sysPointer"
          @pointercancel="sysPointer"
          @contextmenu.prevent
          @wheel="sysWheel"
          @keydown="sysKey"
          @keyup="sysKey"
        />
        <svg
          class="cursor"
          v-if="touchpad && canWrite"
          viewBox="0 0 100 100"
          preserveAspectRatio="none"
          aria-hidden="true"
        >
          <circle
            :cx="cursor.x * 100"
            :cy="cursor.y * 100"
            r="1.6"
            stroke="white"
            fill="#18725e"
            stroke-width="2"
            vector-effect="non-scaling-stroke"
          />
        </svg>
        <video ref="preview" v-show="withinScreen && !usingNative" muted autoplay playsinline></video>
        <div class="native-on" v-if="withinScreen && usingNative">
          <ShieldCheck /> 系统正在共享画面。可从通知栏停止。
        </div>
        <canvas v-show="!board" class="mark-layer" ref="markLayer" width="1920" height="1080" />
        <p v-if="displayed && !board" class="caption">{{ displayed }}</p>
      </div>
      <div class="toolbar" v-if="phase === 'requested' && host">
        <b>允许 {{ session.peer.name }} {{ board ? '在白板标注、清除和翻页' : '在共享区标注' }}吗？</b>
        <div class="actions">
          <button class="secondary" @click="emit('signal', 'revoke')">保持仅查看</button
          ><button class="primary" data-testid="grant" @click="emit('signal', 'grant')">允许标注</button>
        </div>
      </div>
      <div class="toolbar" v-else>
        <p v-if="!frames">等待本场画面…</p>
        <p v-else-if="phase === 'requested'">等待共享方确认…</p>
        <p v-else-if="touchpad">滑动移动标记，轻点落笔，长按后拖动绘制。</p>
        <p v-else-if="phase === 'control'">
          <MousePointer2 />
          {{
            board ? '拖动绘制或发送文字。共享多张图片时可翻页。' : '点击标记位置。标注仅显示在 TapSkip 内。'
          }}
        </p>
        <p v-else>
          <Eye /> {{ host ? '对方只能查看。你可随时结束共享。' : '申请后可在 TapSkip 共享区标注。' }}
        </p>
        <button
          class="primary"
          data-testid="ask"
          v-if="!host && phase === 'view' && frames"
          @click="emit('signal', 'ask')"
        >
          申请标注
        </button>
        <button
          v-if="!host && !board && session.source === 'screen' && phase !== 'pending'"
          class="secondary"
          data-testid="sys-request"
          :disabled="systemRequested || systemAllowed"
          @click="emit('systemSignal', 'sys-request')"
        >
          {{ systemAllowed ? '系统控制已允许' : systemRequested ? '等待系统控制许可' : '申请系统控制' }}
        </button>
        <button
          v-if="host && !board && session.source === 'screen' && systemRequested"
          class="primary"
          data-testid="sys-grant"
          @click="emit('systemSignal', 'sys-grant')"
        >
          允许系统控制
        </button>
        <button
          v-if="host && !board && session.source === 'screen' && systemAllowed"
          class="secondary"
          data-testid="sys-revoke"
          @click="emit('systemSignal', 'sys-revoke')"
        >
          撤销系统控制
        </button>
        <button
          class="secondary"
          data-testid="revoke"
          v-if="host && phase === 'control'"
          @click="emit('signal', 'revoke')"
        >
          <Ban /> 撤销标注
        </button>
      </div>
      <form v-if="canWrite && !withinScreen" class="editbar" @submit.prevent="text">
        <template v-if="host && board"
          ><input
            ref="fileInput"
            type="file"
            multiple
            accept="image/jpeg,image/png,image/webp"
            hidden
            @change="loadPicture" /><button
            type="button"
            @click="fileInput?.click()"
            aria-label="将图片共享到白板"
          >
            <ImagePlus /></button
        ></template>
        <template v-if="board"
          ><button type="button" @click="edit({ type: 'page', step: -1 })" aria-label="上一张图片">
            <ChevronLeft /></button
          ><button type="button" @click="edit({ type: 'page', step: 1 })" aria-label="下一张图片">
            <ChevronRight /></button
        ></template>
        <button type="button" aria-label="清除标注" @click="edit({ type: 'clear' })"><Eraser /></button>
        <input
          type="text"
          v-model="note"
          maxlength="120"
          placeholder="输入共享区文字"
          aria-label="共享区文字"
        /><button class="primary" :disabled="!note.trim()" type="submit"><Send /> 发送</button>
      </form>
      <form v-if="systemAllowed && !host && !board" class="editbar system-text" @submit.prevent="sysText">
        <input v-model="note" maxlength="256" aria-label="远程系统文字" placeholder="输入要发送到远端系统的文字" />
        <button class="primary" type="submit" :disabled="!note.trim()">发送文字</button>
      </form>
      <output v-if="displayed && board" class="board-status" data-testid="board-note"
        >当前题注 · {{ displayed }}</output
      >
    </div>
  </section>
</template>
