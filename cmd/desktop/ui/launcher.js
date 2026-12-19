const $ = (selector) => document.querySelector(selector)
const loginView = $('#login-view')
const devicesView = $('#devices-view')
const consoleView = $('#console-view')
const loginForm = $('#login-form')
const loginButton = $('#login-button')
const serverInput = $('#server')
const usernameInput = $('#username')
const passwordInput = $('#password')
const message = $('#message')
const devicesEl = $('#devices')
const emptyEl = $('#empty')
const consoleFrame = $('#console')
const consoleTitle = $('#console-title')
const backButton = $('#back')
const logoutButton = $('#logout')
const refreshButton = $('#refresh')
const who = $('#who')
const modeBadge = $('#mode-badge')
const hostToggle = $('#host-toggle')
const hostHelp = $('#host-help')
const hostConfirm = $('#host-confirm')
const confirmEl = $('#confirm')
const confirmSeconds = $('#confirm-seconds')
const confirmAllow = $('#confirm-allow')
const confirmDeny = $('#confirm-deny')
const versionEl = $('#version')
let loggedIn = false
let refreshing = false
let refreshTimer = 0
let host = null // active host session, see startHost()
let localId = '' // this PC's PadRelay device id, marked as 本机 in the list

const defaultHostHelp = '默认关闭。开启后，这台 Windows 电脑会以被控端身份上线，同账号设备可以在自己的设备列表中选择它。'

const rememberedServer = localStorage.getItem('tapskip.padrelay.server')
const rememberedUser = localStorage.getItem('tapskip.padrelay.username')
if (rememberedServer) serverInput.value = rememberedServer
if (rememberedUser) usernameInput.value = rememberedUser
hostConfirm.checked = localStorage.getItem('tapskip.host.confirm') !== 'off'
hostConfirm.addEventListener('change', () => {
  localStorage.setItem('tapskip.host.confirm', hostConfirm.checked ? 'on' : 'off')
})

function show(view) {
  loginView.hidden = view !== 'login'
  devicesView.hidden = view !== 'devices'
  consoleView.hidden = view !== 'console'
}

function setMessage(text) {
  message.textContent = text || ''
}

function loginLocked(locked) {
  loginButton.disabled = locked
  serverInput.disabled = locked
  usernameInput.disabled = locked
  passwordInput.disabled = locked
}

function setHostUI() {
  const on = !!host
  const info = host && host.info
  const watching = !!(host && host.watching)
  hostToggle.textContent = on ? '停止被控' : '允许被控'
  hostToggle.classList.toggle('danger', on)
  hostToggle.classList.toggle('secondary', !on)
  hostConfirm.disabled = on
  modeBadge.classList.toggle('hosting', on)
  modeBadge.textContent = !on ? '控制端'
    : host.reconnect ? '控制端 · 重连中'
      : watching ? (host.allowed ? '控制端 · 正在被控制' : host.denied ? '控制端 · 已拒绝' : '控制端 · 等待确认')
        : '控制端 · 被控中'
  hostToggle.dataset.mode = info ? (info.h264 ? 'h264' : 'jpeg') : ''
  hostHelp.classList.toggle('warn', !!(on && (host.reconnect || (info && !info.monitorExact))))
  if (!on || !info) {
    hostHelp.textContent = defaultHostHelp
    return
  }
  if (host.reconnect) {
    const r = host.reconnect
    const seconds = Math.max(0, Math.ceil((r.due - Date.now()) / 1000))
    hostHelp.textContent = `与中继的连接中断，${seconds} 秒后进行第 ${r.attempt} 次重连。屏幕共享保持开启；点「停止被控」可以放弃。`
    return
  }
  const mode = info.h264 ? 'H.264 实时画面' : '快照模式（当前环境不支持 H.264 编码）'
  const screen = info.monitorExact ? `共享屏幕：${info.monitor}`
    : `共享屏幕：${info.monitor}。无法确定共享的是哪块屏幕，远程点击位置可能有偏差，建议共享主屏`
  const confirm = info.confirm ? '每次连入都需本机确认' : '无人值守：连入后直接可操作'
  const state = watching
    ? (host.allowed ? '有设备正在观看和操作本机。' : host.denied ? '已拒绝当前连接，对方只能看到提示画面。' : '有设备请求连接，等待本机确认。')
    : '同账号设备可在设备列表中选择它。'
  hostHelp.textContent = `本机已作为被控端上线：${info.name}（${info.id}），${mode}。${screen}。${confirm}。${state}`
}

function renderDevices(view) {
  devicesEl.replaceChildren()
  emptyEl.hidden = view.devices.length > 0
  for (const device of view.devices) {
    const local = !!localId && device.id === localId
    const card = document.createElement('article')
    card.className = local ? 'device local' : 'device'
    card.dataset.device = device.id
    const head = document.createElement('div')
    head.className = 'device-head'
    const name = document.createElement('b')
    name.textContent = device.name || device.id
    const status = document.createElement('span')
    status.className = 'status ' + (local ? 'local' : device.online ? 'online' : 'offline')
    status.textContent = local ? '本机' : device.online ? '在线' : '离线'
    head.append(name, status)
    const id = document.createElement('code')
    id.textContent = device.id
    const meta = document.createElement('p')
    const size = device.width > 0 && device.height > 0 ? `${device.width} × ${device.height}` : '尺寸未知'
    const caps = Array.isArray(device.caps) && device.caps.length ? device.caps.join(' · ') : '无能力声明'
    meta.textContent = `${size} · ${caps}`
    const button = document.createElement('button')
    button.type = 'button'
    // Opening this PC's own console would show the screen inside itself.
    button.textContent = local ? '本机，无需打开' : device.online ? '打开控制台' : '设备离线'
    button.disabled = local || !device.online
    button.addEventListener('click', () => openConsole(device))
    card.append(head, id, meta, button)
    devicesEl.append(card)
  }
}

async function refreshDevices() {
  if (!loggedIn || refreshing || !consoleView.hidden) return
  refreshing = true
  try {
    const view = await window.go.main.Desktop.PadRelayDevices()
    localId = view.localId || ''
    renderDevices(view)
  } catch (error) {
    message.textContent = String(error)
  } finally {
    refreshing = false
  }
}

async function openConsole(device) {
  try {
    const snapshot = !Array.isArray(device.caps) || !device.caps.includes('h264')
    const url = await window.go.main.Desktop.PadRelayConsole(device.id, snapshot)
    consoleFrame.src = url
    consoleTitle.textContent = `${device.name || device.id} · ${device.id}`
    show('console')
    backButton.hidden = false
  } catch (error) {
    message.textContent = String(error)
  }
}

function backToDevices() {
  consoleFrame.src = 'about:blank'
  consoleTitle.textContent = ''
  backButton.hidden = true
  show('devices')
  refreshDevices()
}

// ---------------------------------------------------------------- 被控端
// The Go side registers this PC on the PadRelay device channel and forwards
// relay requests as `padrelay:host` events (start / stop / keyframe / quality /
// snapshot / closed). H.264 is encoded here with WebCodecs and sent to Go one
// Annex B access unit at a time; without WebCodecs the host falls back to JPEG
// snapshots.

const HOST_EVENT = 'padrelay:host'
const H264_CODEC = 'avc1.42E028' // constrained baseline, level 4.0 (≤ 1920×1080)
const H264_MAX_EDGE = 1920
const H264_MIN_EDGE = 360
const JPEG_MAX_EDGE = 1280
const JPEG_INTERVAL_MS = 450
const KEY_INTERVAL_MS = 2000
const MAX_PENDING_SENDS = 6
const CONFIRM_SECONDS = 30
const PLACEHOLDER_INTERVAL_MS = 2000
const RECONNECT_DELAYS = [1, 2, 4, 8, 16, 30]
const QUALITY = {
  low: { bitrate: 1_200_000, fps: 20 },
  mid: { bitrate: 3_000_000, fps: 24 },
  high: { bitrate: 6_000_000, fps: 30 },
}

function evenSize(width, height, maxEdge) {
  const scale = Math.min(1, maxEdge / Math.max(width, height))
  return {
    width: Math.max(2, Math.round((width * scale) / 2) * 2),
    height: Math.max(2, Math.round((height * scale) / 2) * 2),
  }
}

function encoderConfig(width, height, level) {
  const q = QUALITY[level] || QUALITY.mid
  return {
    codec: H264_CODEC,
    width,
    height,
    bitrate: q.bitrate,
    framerate: q.fps,
    latencyMode: 'realtime',
    avc: { format: 'annexb' },
  }
}

async function h264Supported(width, height) {
  if (typeof VideoEncoder === 'undefined' || typeof VideoFrame === 'undefined') return false
  try {
    const result = await VideoEncoder.isConfigSupported(encoderConfig(width, height, 'mid'))
    return !!result.supported
  } catch {
    return false
  }
}

function toBase64(bytes) {
  let text = ''
  for (let i = 0; i < bytes.length; i += 0x8000) {
    text += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000))
  }
  return btoa(text)
}

function drawHostFrame(source) {
  host.context.drawImage(source, 0, 0, host.canvas.width, host.canvas.height)
}

// Until the local user approves, viewers get a card instead of the screen.
function placeholderText() {
  return host.denied ? '本机已拒绝本次控制请求' : '等待对方电脑确认…'
}

function drawPlaceholder(context, width, height, text) {
  const font = '"Segoe UI", "Microsoft YaHei UI", sans-serif'
  context.fillStyle = '#163039'
  context.fillRect(0, 0, width, height)
  context.textAlign = 'center'
  context.textBaseline = 'middle'
  context.fillStyle = '#f5f8fa'
  context.font = `600 ${Math.max(12, Math.round(height / 16))}px ${font}`
  context.fillText(text, width / 2, height / 2 - height / 22)
  context.fillStyle = '#9fb4b9'
  context.font = `${Math.max(10, Math.round(height / 32))}px ${font}`
  context.fillText('TapSkip · 被控电脑确认后才会显示屏幕', width / 2, height / 2 + height / 14)
}

// Screen content may be shown only to an approved session (or when the user
// turned confirmation off). Thumbnails between sessions follow the same rule.
function screenVisible() {
  return !!host && (!host.confirm || host.allowed)
}

async function sendHostSnapshot() {
  if (!host || host.snapBusy || host.video.readyState < 2) return
  const current = host
  current.snapBusy = true
  try {
    const canvas = document.createElement('canvas')
    const size = evenSize(current.video.videoWidth, current.video.videoHeight, JPEG_MAX_EDGE)
    canvas.width = size.width
    canvas.height = size.height
    const context = canvas.getContext('2d', { alpha: false })
    if (screenVisible()) context.drawImage(current.video, 0, 0, size.width, size.height)
    else drawPlaceholder(context, size.width, size.height, current.watching ? placeholderText() : '需要被控电脑确认')
    const image = canvas.toDataURL('image/jpeg', 0.6)
    const comma = image.indexOf(',')
    if (comma < 0) throw new Error('屏幕快照编码失败')
    await window.go.main.Desktop.PadRelayHostSnapshot(image.slice(comma + 1))
  } catch (error) {
    if (host === current) {
      await stopHost()
      setMessage(String(error))
    }
  } finally {
    current.snapBusy = false
  }
}

// Video sends are chained so access units reach Go in encoder order. When Go
// falls behind, drop frames until the next keyframe instead of queueing.
function queueVideo(current, bytes, key) {
  if (current.dropUntilKey && !key) return
  if (current.pending >= MAX_PENDING_SENDS) {
    current.dropUntilKey = true
    current.forceKey = true
    return
  }
  if (key) current.dropUntilKey = false
  current.pending++
  current.frames++
  const data = toBase64(bytes)
  current.sending = current.sending
    .then(() => (host === current ? window.go.main.Desktop.PadRelayHostVideo(data) : undefined))
    .catch(async (error) => {
      if (host === current) {
        await stopHost()
        setMessage(String(error))
      }
    })
    .finally(() => {
      current.pending--
    })
}

// Encode `frame` (a VideoFrame already at the encoder size) or, without one,
// the canvas holding the latest scaled picture.
function encodeHostCanvas(forceKey, frame = null) {
  const current = host
  if (!current || !current.encoder || current.encoder.state !== 'configured') return
  const now = performance.now()
  const key = forceKey || current.forceKey || now - current.lastKey >= KEY_INTERVAL_MS
  if (!key && current.encoder.encodeQueueSize > 2) return
  const owned = frame ? null : new VideoFrame(current.canvas, { timestamp: Math.round(now * 1000) })
  try {
    current.encoder.encode(frame || owned, { keyFrame: key })
  } finally {
    if (owned) owned.close()
  }
  current.lastEncode = now
  if (key) {
    current.lastKey = now
    current.forceKey = false
  }
}

function encodeHostSource(source) {
  if (!host || !host.encoder || !screenVisible()) return
  // Pace on an ideal timeline so the average rate matches the target fps even
  // when capture frames arrive at a different cadence (e.g. 60 Hz → 24 fps).
  const interval = 1000 / (QUALITY[host.level] || QUALITY.mid).fps
  const now = performance.now()
  if (!host.forceKey && now < host.nextDue) return
  host.nextDue = Math.max(host.nextDue + interval, now - interval / 2)
  // Same size as the encoder: hand the captured frame over without a canvas copy.
  if (typeof VideoFrame !== 'undefined' && source instanceof VideoFrame &&
      source.displayWidth === host.canvas.width && source.displayHeight === host.canvas.height) {
    encodeHostCanvas(false, source)
    return
  }
  drawHostFrame(source)
  encodeHostCanvas(false)
}

function configureEncoder() {
  host.encoder.configure(encoderConfig(host.canvas.width, host.canvas.height, host.level))
  host.forceKey = true
}

function startEncoder() {
  const current = host
  if (!current || !current.info.h264 || current.encoder) return
  current.encoder = new VideoEncoder({
    output(chunk) {
      if (host !== current || current.encoder === null) return
      const bytes = new Uint8Array(chunk.byteLength)
      chunk.copyTo(bytes)
      queueVideo(current, bytes, chunk.type === 'key')
    },
    async error(error) {
      if (host === current) {
        await stopHost()
        setMessage('H.264 编码失败：' + String(error && error.message ? error.message : error))
      }
    },
  })
  configureEncoder()
  current.lastKey = -Infinity
  current.lastEncode = -Infinity
  current.nextDue = 0
  // Frames arrive only when the screen changes. A processor reads them as they
  // come (not throttled when the window is in the background); otherwise poll
  // the <video> element at the target frame rate.
  const track = current.stream.getVideoTracks()[0]
  if (typeof MediaStreamTrackProcessor !== 'undefined' && track) {
    current.processorTrack = track.clone()
    const reader = new MediaStreamTrackProcessor({ track: current.processorTrack }).readable.getReader()
    current.reader = reader
    ;(async () => {
      for (;;) {
        let result
        try {
          result = await reader.read()
        } catch {
          return
        }
        if (result.done) return
        try {
          if (host === current && current.reader === reader) encodeHostSource(result.value)
        } finally {
          result.value.close()
        }
      }
    })()
  } else {
    current.frameTimer = window.setInterval(() => encodeHostSource(current.video), 1000 / 30)
  }
  requestKeyframe()
}

function stopEncoder() {
  if (!host) return
  if (host.reader) host.reader.cancel().catch(() => {})
  if (host.processorTrack) host.processorTrack.stop()
  window.clearInterval(host.frameTimer)
  if (host.encoder && host.encoder.state !== 'closed') host.encoder.close()
  host.reader = null
  host.processorTrack = null
  host.frameTimer = 0
  host.encoder = null
  host.dropUntilKey = false
}

// Encode the current picture as an IDR right away; a static screen produces no
// new frames, and a new viewer must not wait for the next change.
function requestKeyframe() {
  if (!host || !host.encoder) return
  host.forceKey = true
  if (!screenVisible()) {
    drawPlaceholder(host.context, host.canvas.width, host.canvas.height, placeholderText())
    encodeHostCanvas(true)
    return
  }
  if (host.video.readyState >= 2) {
    drawHostFrame(host.video)
    encodeHostCanvas(true)
  }
}

async function applyQuality(level, max) {
  if (!host) return
  host.level = QUALITY[level] ? level : 'mid'
  if (!host.info.h264) return
  const edge = Math.max(H264_MIN_EDGE, Math.min(H264_MAX_EDGE, max > 0 ? max : H264_MAX_EDGE))
  const size = evenSize(host.video.videoWidth, host.video.videoHeight, edge)
  const resized = size.width !== host.canvas.width || size.height !== host.canvas.height
  if (resized) {
    host.canvas.width = size.width
    host.canvas.height = size.height
    try {
      await window.go.main.Desktop.PadRelayHostMeta(size.width, size.height)
    } catch (error) {
      setMessage(String(error))
    }
  }
  if (host && host.encoder) {
    configureEncoder()
    requestKeyframe()
  }
}

// ---- per-session confirmation

function hideConfirm() {
  confirmEl.hidden = true
  if (host) window.clearInterval(host.confirmTimer)
}

function showConfirm() {
  hideConfirm()
  let left = CONFIRM_SECONDS
  confirmSeconds.textContent = String(left)
  confirmEl.hidden = false
  confirmAllow.focus()
  host.confirmTimer = window.setInterval(() => {
    left--
    if (left <= 0) decide(false)
    else confirmSeconds.textContent = String(left)
  }, 1000)
}

// Keep re-sending the card so viewers that attach later see it too.
function startPlaceholder() {
  window.clearInterval(host.placeholderTimer)
  host.placeholderTimer = window.setInterval(() => {
    if (!host || !host.watching || screenVisible()) return
    if (host.info && host.info.h264) requestKeyframe()
    else sendHostSnapshot()
  }, PLACEHOLDER_INTERVAL_MS)
}

async function decide(allow) {
  hideConfirm()
  if (!host || !host.watching) return
  const current = host
  try {
    await window.go.main.Desktop.PadRelayHostAllow(allow)
  } catch (error) {
    setMessage(String(error))
    return
  }
  if (host !== current) return
  current.allowed = allow
  current.denied = !allow
  if (allow) window.clearInterval(current.placeholderTimer)
  requestKeyframe()
  if (!current.info.h264) await sendHostSnapshot()
  setHostUI()
}

// ---- relay connection loss: keep the shared screen and re-register

function beginReconnect(reason) {
  if (!host) return
  stopEncoder()
  hideConfirm()
  window.clearInterval(host.placeholderTimer)
  window.clearInterval(host.snapTimer)
  host.watching = false
  host.allowed = false
  host.reconnect = { attempt: 0, timer: 0, due: 0, reason }
  scheduleReconnect()
}

function scheduleReconnect() {
  const r = host.reconnect
  const delay = RECONNECT_DELAYS[Math.min(r.attempt, RECONNECT_DELAYS.length - 1)]
  r.attempt++
  r.due = Date.now() + delay * 1000
  window.clearTimeout(r.timer)
  r.timer = window.setTimeout(reconnectHost, delay * 1000)
  setHostUI()
  setMessage(r.reason || '被控连接已断开')
}

async function reconnectHost() {
  const current = host
  if (!current || !current.reconnect) return
  try {
    const info = await window.go.main.Desktop.PadRelayHostStart(current.request)
    if (host !== current) {
      window.go.main.Desktop.PadRelayHostStop().catch(() => {})
      return
    }
    current.info = info
    current.reconnect = null
    setHostUI()
    setMessage('已重新连接中继')
    if (!info.h264) current.snapTimer = window.setInterval(sendHostSnapshot, JPEG_INTERVAL_MS)
    await sendHostSnapshot()
  } catch (error) {
    if (host !== current || !current.reconnect) return
    const text = String(error)
    if (/拒绝被控注册|请先登录|客户端已关闭/.test(text)) {
      await stopHost(false)
      setMessage('无法重新连接，已关闭被控：' + text)
      return
    }
    current.reconnect.reason = '重连失败：' + text
    scheduleReconnect()
  }
}

async function onHostSignal(signal) {
  if (!host || !signal) return
  switch (signal.type) {
    case 'start':
      host.watching = true
      host.allowed = !!signal.allowed
      host.denied = false
      if (!host.allowed && host.confirm) {
        showConfirm()
        startPlaceholder()
      }
      if (host.info.h264) startEncoder()
      else await sendHostSnapshot()
      setHostUI()
      break
    case 'stop':
      host.watching = false
      host.allowed = false
      host.denied = false
      hideConfirm()
      window.clearInterval(host.placeholderTimer)
      stopEncoder()
      setHostUI()
      break
    case 'keyframe':
      requestKeyframe()
      break
    case 'quality':
      await applyQuality(signal.level, signal.max)
      break
    case 'snapshot':
      await sendHostSnapshot()
      break
    case 'closed':
      beginReconnect(signal.error || '被控连接已断开')
      break
  }
}

async function startHost() {
  if (!loggedIn || host) return
  if (!navigator.mediaDevices || !navigator.mediaDevices.getDisplayMedia) {
    setMessage('当前窗口不支持屏幕共享，无法开启被控')
    return
  }
  let stream = null
  let unsubscribe = null
  try {
    stream = await navigator.mediaDevices.getDisplayMedia({
      video: { frameRate: 30, displaySurface: 'monitor' }, audio: false,
      selfBrowserSurface: 'exclude', monitorTypeSurfaces: 'include',
    })
    // Remote input maps onto a whole monitor; a window or tab would not line up.
    const settings = stream.getVideoTracks()[0]?.getSettings?.() || {}
    if (settings.displaySurface && settings.displaySurface !== 'monitor') {
      throw new Error('请在共享窗口里选择「整个屏幕」：远程操作需要共享完整的显示器')
    }
    const video = document.createElement('video')
    video.muted = true
    video.playsInline = true
    video.srcObject = stream
    await new Promise((resolve, reject) => {
      const timeout = window.setTimeout(() => reject(new Error('读取共享画面超时')), 8000)
      video.onloadedmetadata = () => {
        window.clearTimeout(timeout)
        resolve()
      }
      video.onerror = () => {
        window.clearTimeout(timeout)
        reject(new Error('读取共享画面失败'))
      }
    })
    await video.play().catch(() => {})
    if (!video.videoWidth || !video.videoHeight) throw new Error('共享画面尺寸无效')
    const h264Size = evenSize(video.videoWidth, video.videoHeight, H264_MAX_EDGE)
    const h264 = await h264Supported(h264Size.width, h264Size.height)
    const size = h264 ? h264Size : evenSize(video.videoWidth, video.videoHeight, JPEG_MAX_EDGE)
    const canvas = document.createElement('canvas')
    canvas.width = size.width
    canvas.height = size.height
    const context = canvas.getContext('2d', { alpha: false })
    if (!context) throw new Error('无法创建屏幕画布')
    const request = {
      width: size.width, height: size.height, h264,
      captureWidth: video.videoWidth, captureHeight: video.videoHeight, confirm: hostConfirm.checked,
    }
    host = {
      stream, video, canvas, context, info: null, request, confirm: request.confirm,
      level: 'mid', watching: false, allowed: false, denied: false, reconnect: null,
      confirmTimer: 0, placeholderTimer: 0,
      encoder: null, reader: null, processorTrack: null, frameTimer: 0, snapTimer: 0,
      lastKey: -Infinity, lastEncode: -Infinity, nextDue: 0, forceKey: false, dropUntilKey: false,
      pending: 0, frames: 0, sending: Promise.resolve(), snapBusy: false, unsubscribe: null,
      early: [],
    }
    const current = host
    // Subscribe before registering so an immediate start is not missed.
    if (window.runtime && typeof window.runtime.EventsOn === 'function') {
      unsubscribe = window.runtime.EventsOn(HOST_EVENT, (signal) => {
        if (host !== current) return
        if (!current.info) current.early.push(signal) // registration still returning
        else onHostSignal(signal)
      })
      current.unsubscribe = unsubscribe
    } else if (h264) {
      throw new Error('客户端事件通道不可用，无法开启实时画面')
    }
    current.info = await window.go.main.Desktop.PadRelayHostStart(request)
    const track = stream.getVideoTracks()[0]
    if (track) track.addEventListener('ended', () => {
      if (host === current) stopHost().then(() => setMessage('屏幕共享已停止，已关闭被控'))
    })
    setHostUI()
    for (const signal of current.early.splice(0)) await onHostSignal(signal)
    // JPEG: periodic snapshots are the video. H.264: one snapshot for the device
    // list thumbnail; the relay asks for more with `cmd snapshot`.
    if (!h264) current.snapTimer = window.setInterval(sendHostSnapshot, JPEG_INTERVAL_MS)
    await sendHostSnapshot()
    setMessage('')
  } catch (error) {
    if (typeof unsubscribe === 'function') unsubscribe()
    if (stream) {
      for (const track of stream.getTracks()) track.stop()
    }
    const registered = host && host.info
    host = null
    if (registered) window.go.main.Desktop.PadRelayHostStop().catch(() => {})
    setHostUI()
    setMessage(String(error))
  }
}

async function stopHost(notifyGo = true) {
  if (!host) return
  const current = host
  stopEncoder()
  hideConfirm()
  window.clearInterval(current.snapTimer)
  window.clearInterval(current.placeholderTimer)
  if (current.reconnect) window.clearTimeout(current.reconnect.timer)
  if (typeof current.unsubscribe === 'function') current.unsubscribe()
  host = null
  setHostUI()
  for (const track of current.stream.getTracks()) track.stop()
  current.video.srcObject = null
  if (notifyGo) {
    try {
      await window.go.main.Desktop.PadRelayHostStop()
    } catch (error) {
      message.textContent = String(error)
    }
  }
}

loginForm.addEventListener('submit', async (event) => {
  event.preventDefault()
  loginLocked(true)
  setMessage('正在登录中继服务器…')
  try {
    const server = serverInput.value.trim()
    const username = usernameInput.value.trim()
    const view = await window.go.main.Desktop.PadRelayLogin(server, username, passwordInput.value)
    passwordInput.value = ''
    loggedIn = true
    localStorage.setItem('tapskip.padrelay.server', server)
    localStorage.setItem('tapskip.padrelay.username', username)
    localId = view.localId || ''
    who.textContent = `${view.username} · ${view.server}`
    logoutButton.hidden = false
    setHostUI()
    renderDevices(view)
    setMessage('')
    show('devices')
    refreshTimer = window.setInterval(refreshDevices, 5000)
  } catch (error) {
    setMessage(String(error))
  } finally {
    loginLocked(false)
  }
})

hostToggle.addEventListener('click', async () => {
  hostToggle.disabled = true
  try {
    if (host) {
      await stopHost()
    } else {
      await startHost()
    }
  } finally {
    hostToggle.disabled = false
  }
})

backButton.addEventListener('click', backToDevices)
refreshButton.addEventListener('click', refreshDevices)
logoutButton.addEventListener('click', async () => {
  await stopHost()
  try {
    await window.go.main.Desktop.PadRelayLogout()
  } catch (error) {
    setMessage(String(error))
  }
  window.clearInterval(refreshTimer)
  loggedIn = false
  backButton.hidden = true
  logoutButton.hidden = true
  who.textContent = ''
  consoleFrame.src = 'about:blank'
  setMessage('')
  show('login')
})

confirmAllow.addEventListener('click', () => decide(true))
confirmDeny.addEventListener('click', () => decide(false))

if (window.go && window.go.main && window.go.main.Desktop && window.go.main.Desktop.Version) {
  window.go.main.Desktop.Version().then((v) => { versionEl.textContent = `PC 客户端 v${v}` }).catch(() => {})
}

show('login')
