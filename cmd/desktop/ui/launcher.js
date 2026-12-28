const $ = (selector) => document.querySelector(selector)
const loginView = $('#login-view')
const devicesView = $('#devices-view')
const consoleView = $('#console-view')
const loginForm = $('#login-form')
const loginButton = $('#login-button')
const serverInput = $('#server')
const usernameInput = $('#username')
const passwordInput = $('#password')
const passwordToggle = $('#password-toggle')
const message = $('#message')
const devicesEl = $('#devices')
const emptyEl = $('#empty')
const emptyText = $('#empty-text')
const devicesSummary = $('#devices-summary')
const searchInput = $('#search')
const filterAll = $('#filter-all')
const filterOnline = $('#filter-online')
const consoleFrame = $('#console')
const consoleLeft = $('#console-left')
const consoleRight = $('#console-right')
const consoleTitle = $('#console-title')
const consoleIcon = $('#console-icon')
const consoleHostBadge = $('#console-host-badge')
const consoleImmersiveBtn = $('#console-immersive')
const consoleRestoreBtn = $('#console-restore')
const consoleReload = $('#console-reload')
const consoleFull = $('#console-full')
const backButton = $('#back')
const logoutButton = $('#logout')
const refreshButton = $('#refresh')
const who = $('#who')
const modeBadge = $('#mode-badge')
const hostPanel = $('.host-setting')
const hostState = $('#host-state')
const hostToggle = $('#host-toggle')
const hostHelp = $('#host-help')
const hostConfirm = $('#host-confirm')
const hostFacts = $('#host-facts')
const factDevice = $('#fact-device')
const factVideo = $('#fact-video')
const factScope = $('#fact-scope')
const shareScreen = $('#share-screen')
const shareWindow = $('#share-window')
const shareHelp = $('#share-help')
const appPicker = $('#app-picker')
const appRefresh = $('#app-refresh')
const appList = $('#app-list')
const appEmpty = $('#app-empty')
const confirmEl = $('#confirm')
const confirmSeconds = $('#confirm-seconds')
const confirmBar = $('#confirm-bar')
const confirmScope = $('#confirm-scope')
const confirmAllow = $('#confirm-allow')
const confirmDeny = $('#confirm-deny')
const pickerEl = $('#window-picker')
const windowList = $('#window-list')
const pickerOk = $('#picker-ok')
const pickerCancel = $('#picker-cancel')
const versionEl = $('#version')
let loggedIn = false
let refreshing = false
let refreshTimer = 0
let host = null // active host session, see startHost()
let localId = '' // this PC's PadRelay device id, marked as 本机 in the list
let lastView = null // last device list, re-rendered on search / filter
let onlineOnly = false
let currentDevice = null
let consoleOrigin = ''
let toastTimer = 0
let appWindows = []
let selectedAppHandle = 0
let loadingApps = false
let consoleImmersive = false
const thumbCache = new Map()
let thumbFetching = false

const defaultHostHelp = '默认关闭。开启后，这台 Windows 电脑会以被控端身份上线，同账号设备可以在自己的设备列表中选择它。'

const ICONS = {
  phone: '<svg viewBox="0 0 24 24"><rect x="7" y="2.5" width="10" height="19" rx="2.5"/><path d="M11 18.5h2"/></svg>',
  tablet: '<svg viewBox="0 0 24 24"><rect x="4" y="3" width="16" height="18" rx="2.5"/><path d="M11 18h2"/></svg>',
  pc: '<svg viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 20h8M12 16v4"/></svg>',
}

const rememberedServer = localStorage.getItem('tapskip.padrelay.server')
const rememberedUser = localStorage.getItem('tapskip.padrelay.username')
if (rememberedServer) serverInput.value = rememberedServer
if (rememberedUser) usernameInput.value = rememberedUser
hostConfirm.checked = localStorage.getItem('tapskip.host.confirm') !== 'off'
hostConfirm.addEventListener('change', () => {
  localStorage.setItem('tapskip.host.confirm', hostConfirm.checked ? 'on' : 'off')
})
let shareMode = localStorage.getItem('tapskip.host.share') === 'window' ? 'window' : 'screen'

function show(view) {
  document.body.dataset.view = view
  loginView.hidden = view !== 'login'
  devicesView.hidden = view !== 'devices'
  consoleView.hidden = view !== 'console'
  if (view !== 'console' && consoleImmersive) setConsoleImmersive(false)
  if (view === 'console') requestAnimationFrame(syncConsoleInsets)
  if (view === 'devices' && lastView) loadDeviceThumbnails(lastView.devices || [])
}

function syncConsoleInsets() {
  if (consoleView.hidden || !consoleOrigin || !consoleFrame.contentWindow) return
  const viewRect = consoleView.getBoundingClientRect()
  const leftRect = consoleLeft ? consoleLeft.getBoundingClientRect() : { right: 0 }
  const rightRect = consoleRight ? consoleRight.getBoundingClientRect() : { left: viewRect.right }
  const left = Math.max(0, Math.ceil(leftRect.right - viewRect.left) + 10)
  const right = Math.max(0, Math.ceil(viewRect.right - rightRect.left) + 10)
  try {
    consoleFrame.contentWindow.postMessage({
      type: 'tapskip:insets',
      left,
      right,
      immersive: consoleImmersive,
    }, consoleOrigin)
  } catch {}
}

function setConsoleImmersive(on) {
  consoleImmersive = !!on
  consoleView.classList.toggle('immersive', consoleImmersive)
  if (consoleImmersiveBtn) consoleImmersiveBtn.setAttribute('aria-pressed', String(consoleImmersive))
  if (consoleRestoreBtn) consoleRestoreBtn.hidden = !consoleImmersive
  syncConsoleInsets()
}

function formatConsoleTitle(device) {
  const name = String(device.name || '').trim()
  const id = String(device.id || '').trim()
  if (!name || name === id) return id || name
  if (id.toLowerCase() === `pc-${name.toLowerCase()}`) return name
  return `${name} · ${id}`
}

// Toast: short status line at the bottom; errors stay a little longer.
function setMessage(text, kind) {
  message.textContent = text || ''
  window.clearTimeout(toastTimer)
  if (!text) {
    message.classList.remove('show', 'error')
    return
  }
  const error = kind === 'error' || (kind === undefined && /失败|错误|无效|无法|断开|拒绝|不支持|请/.test(text))
  message.classList.toggle('error', error)
  message.classList.add('show')
  toastTimer = window.setTimeout(() => message.classList.remove('show'), error ? 6000 : 3500)
}

function loginLocked(locked) {
  loginButton.disabled = locked
  loginButton.classList.toggle('busy', locked)
  serverInput.disabled = locked
  usernameInput.disabled = locked
  passwordInput.disabled = locked
}

function deviceKind(device) {
  if (String(device.id || '').startsWith('pc-')) return 'pc'
  const w = Number(device.width) || 0
  const h = Number(device.height) || 0
  if (w > 0 && h > 0 && Math.max(w, h) / Math.min(w, h) <= 1.72) return 'tablet'
  return 'phone'
}

function renderAppList() {
  appList.replaceChildren()
  if (selectedAppHandle && !appWindows.some((w) => w.handle === selectedAppHandle)) {
    selectedAppHandle = 0
  }
  if (!selectedAppHandle && appWindows.length > 0) {
    selectedAppHandle = appWindows[0].handle
  }
  appList.hidden = appWindows.length === 0
  appEmpty.hidden = appWindows.length > 0
  for (const w of appWindows) {
    const item = document.createElement('li')
    const active = w.handle === selectedAppHandle
    item.setAttribute('role', 'option')
    item.setAttribute('aria-selected', String(active))
    item.tabIndex = 0
    item.dataset.handle = String(w.handle)
    const title = document.createElement('b')
    title.textContent = w.title || '未命名窗口'
    title.title = w.title || ''
    const details = []
    if (w.process) details.push(w.process)
    if (w.rect && w.rect.width > 0 && w.rect.height > 0) details.push(`${w.rect.width} × ${w.rect.height}`)
    if (w.minimized) details.push('已最小化')
    const sub = document.createElement('span')
    sub.textContent = details.join(' · ')
    item.append(title, sub)
    const select = () => {
      if (host) return
      selectedAppHandle = w.handle
      for (const li of appList.children) {
        li.setAttribute('aria-selected', String(li === item))
      }
    }
    item.addEventListener('click', select)
    item.addEventListener('keydown', (e) => {
      if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault()
        select()
      }
    })
    appList.append(item)
  }
}

async function refreshHostWindows(silent = true) {
  if (loadingApps) return
  const api = window.go && window.go.main && window.go.main.Desktop
  if (!api || typeof api.HostWindows !== 'function') {
    appWindows = []
    renderAppList()
    return
  }
  loadingApps = true
  appRefresh.disabled = true
  try {
    const list = await api.HostWindows()
    appWindows = Array.isArray(list) ? list : []
    renderAppList()
  } catch (error) {
    if (!silent) setMessage(String(error), 'error')
  } finally {
    loadingApps = false
    appRefresh.disabled = !!host
  }
}

function setShareMode(mode) {
  shareMode = mode === 'window' ? 'window' : 'screen'
  localStorage.setItem('tapskip.host.share', shareMode)
  shareScreen.classList.toggle('on', shareMode === 'screen')
  shareWindow.classList.toggle('on', shareMode === 'window')
  shareScreen.setAttribute('aria-pressed', String(shareMode === 'screen'))
  shareWindow.setAttribute('aria-pressed', String(shareMode === 'window'))
  appPicker.hidden = shareMode !== 'window'
  shareHelp.textContent = shareMode === 'window'
    ? '直接在下方选择一个运行中的程序：对方只能看到并操作该应用，切换程序的按键（Win、Alt+Tab）会被自动屏蔽。'
    : '对方可以操作你选择的那块显示器。'
  if (shareMode === 'window' && !host) {
    refreshHostWindows(true)
  }
}

function setHostUI() {
  const on = !!host
  const info = host && host.info
  const watching = !!(host && host.watching)
  hostToggle.textContent = on ? '停止被控' : '允许被控'
  hostToggle.classList.toggle('danger', on)
  hostToggle.classList.toggle('primary', !on)
  hostConfirm.disabled = on
  shareScreen.disabled = on
  shareWindow.disabled = on
  appPicker.hidden = shareMode !== 'window'
  appRefresh.disabled = on || loadingApps
  appList.classList.toggle('locked', on)
  const state = !on ? 'off'
    : host.reconnect ? 'reconnecting'
      : watching ? (host.allowed ? 'live' : 'waiting')
        : 'online'
  hostPanel.dataset.state = state
  modeBadge.classList.toggle('hosting', on && state !== 'live')
  modeBadge.classList.toggle('live', state === 'live')
  modeBadge.textContent = !on ? '控制端'
    : host.reconnect ? '控制端 · 重连中'
      : watching ? (host.allowed ? '控制端 · 正在被控制' : host.denied ? '控制端 · 已拒绝' : '控制端 · 等待确认')
        : '控制端 · 被控中'
  if (consoleHostBadge) {
    consoleHostBadge.hidden = !on
    consoleHostBadge.classList.toggle('hosting', on && state !== 'live')
    consoleHostBadge.classList.toggle('live', state === 'live')
    consoleHostBadge.textContent = !on ? ''
      : host.reconnect ? '本机重连中'
        : watching ? (host.allowed ? '本机正在被控' : host.denied ? '本机已拒绝' : '本机待确认')
          : '本机被控中'
    requestAnimationFrame(syncConsoleInsets)
  }
  hostState.textContent = {
    off: '未开启', online: '已上线，等待连接', waiting: host && host.denied ? '已拒绝当前连接' : '等待你确认',
    live: '正在被控制', reconnecting: '连接中断，正在重连',
  }[state]
  hostToggle.dataset.mode = info ? (info.h264 ? 'h264' : 'jpeg') : ''
  hostHelp.classList.toggle('warn', !!(on && (host.reconnect || (info && !info.monitorExact))))
  hostFacts.hidden = !info
  if (!on || !info) {
    hostHelp.textContent = defaultHostHelp
    return
  }
  factDevice.textContent = `${info.name}（${info.id}）`
  factVideo.textContent = info.h264 ? `H.264 实时画面 · ${info.width}×${info.height}` : '快照模式（当前环境不支持 H.264 编码）'
  factScope.textContent = info.monitor
  if (host.reconnect) {
    const r = host.reconnect
    const seconds = Math.max(0, Math.ceil((r.due - Date.now()) / 1000))
    hostHelp.textContent = `与中继的连接中断，${seconds} 秒后进行第 ${r.attempt} 次重连。屏幕共享保持开启；点「停止被控」可以放弃。`
    return
  }
  const confirm = info.confirm ? '每次连入都需本机确认' : '无人值守：连入后直接可操作'
  const scope = info.windowMode ? '这个应用窗口' : '共享的屏幕'
  const status = watching
    ? (host.allowed ? `对方正在查看和操作${scope}，随时可以点「停止被控」。`
      : host.denied ? '已拒绝当前连接，对方只能看到提示画面。' : '有设备请求连接，等待你确认。')
    : `已上线，${confirm}。同账号设备可以在列表里选择本机。`
  const warn = info.monitorExact ? '' : ' 无法确定共享的是哪块屏幕，远程点击位置可能有偏差，建议共享主屏。'
  hostHelp.textContent = status + warn
}

function renderDevices(view) {
  if (view) lastView = view
  view = lastView || { devices: [] }
  const query = searchInput.value.trim().toLowerCase()
  const all = view.devices || []
  const others = all.filter((d) => d.id !== localId)
  const online = others.filter((d) => d.online).length
  devicesSummary.textContent = others.length
    ? `${online} 台在线 · 共 ${others.length} 台（不含本机）`
    : '同账号的在线设备会显示在这里。'
  // Online devices first, offline next, this PC last.
  const rank = (d) => (d.id === localId ? 2 : d.online ? 0 : 1)
  const shown = all.filter((d) => (!onlineOnly || d.online || d.id === localId) &&
    (!query || `${d.name || ''} ${d.id}`.toLowerCase().includes(query)))
    .sort((a, b) => rank(a) - rank(b))
  devicesEl.replaceChildren()
  emptyEl.hidden = shown.length > 0
  emptyText.textContent = all.length && !shown.length
    ? '没有符合条件的设备，换个关键词或筛选试试。'
    : '还没有其他在线设备。在手机上安装 PadRelay 并用同一账号登录，或在另一台电脑上开启「允许被控」。'
  for (const device of shown) {
    const local = !!localId && device.id === localId
    const kind = deviceKind(device)
    const kindName = { phone: '手机', tablet: '平板', pc: '电脑' }[kind]
    const card = document.createElement('article')
    card.className = 'device' + (local ? ' local' : device.online ? '' : ' offline')
    card.dataset.device = device.id
    card.dataset.kind = kind

    // Sculpted screen preview stage with live thumbnail + aurora silhouette fallback
    const stage = document.createElement('div')
    stage.className = 'device-stage'
    const art = document.createElement('div')
    art.className = 'device-art'
    art.setAttribute('aria-hidden', 'true')
    art.innerHTML = ICONS[kind]
    const thumb = document.createElement('img')
    thumb.className = 'device-thumb'
    thumb.alt = ''
    const cached = thumbCache.get(device.id)
    if (cached && cached.url && device.online) {
      thumb.src = cached.url
      card.classList.add('has-thumb')
    }
    const stageTop = document.createElement('div')
    stageTop.className = 'device-stage-top'
    const status = document.createElement('span')
    status.className = 'status ' + (local ? 'local' : device.online ? 'online' : 'offline')
    status.textContent = local ? '本机' : device.online ? '在线' : '离线'
    const resBadge = document.createElement('span')
    resBadge.className = 'stage-res'
    resBadge.textContent = device.width > 0 && device.height > 0 ? `${device.width} × ${device.height}` : kindName
    stageTop.append(status, resBadge)
    stage.append(art, thumb, stageTop)

    const body = document.createElement('div')
    body.className = 'device-body'
    const icon = document.createElement('span')
    icon.className = 'device-icon'
    icon.innerHTML = ICONS[kind]
    const head = document.createElement('div')
    head.className = 'device-head'
    const name = document.createElement('b')
    name.textContent = device.name || device.id
    name.title = device.name || device.id
    head.append(name)
    const sub = document.createElement('div')
    sub.className = 'device-sub'
    const meta = document.createElement('p')
    meta.textContent = `${kindName} ·`
    const id = document.createElement('code')
    id.textContent = device.id
    sub.append(meta, id)
    body.append(icon, head, sub)

    const foot = document.createElement('div')
    foot.className = 'device-foot'
    const tags = document.createElement('div')
    tags.className = 'tags'
    const caps = Array.isArray(device.caps) ? device.caps : []
    for (const [cap, label] of [['h264', 'H.264'], ['snapshot', '快照'], ['touch', '可操作'], ['clip', '剪贴板'], ['file', '文件投递'], ['root', 'root'], ['rtc2', 'P2P']]) {
      if (!caps.includes(cap)) continue
      const tag = document.createElement('span')
      tag.className = 'tag'
      tag.textContent = label
      tags.append(tag)
    }
    const button = document.createElement('button')
    button.type = 'button'
    // Opening this PC's own console would show the screen inside itself.
    button.textContent = local ? '本机，无需打开' : device.online ? '控制这台设备' : '设备离线'
    button.disabled = local || !device.online
    button.addEventListener('click', (event) => {
      event.stopPropagation()
      openConsole(device)
    })
    foot.append(tags, button)

    if (!local && device.online) card.addEventListener('click', () => openConsole(device))
    card.append(stage, body, foot)
    devicesEl.append(card)
  }
  loadDeviceThumbnails(shown)
}

async function loadDeviceThumbnails(shown) {
  if (thumbFetching || devicesView.hidden || document.hidden || !loggedIn) return
  const api = window.go && window.go.main && window.go.main.Desktop
  if (!api || typeof api.PadRelaySnapshot !== 'function') return
  const now = Date.now()
  const queue = (shown || []).filter((d) => {
    if (!d.online || (localId && d.id === localId)) return false
    const c = thumbCache.get(d.id)
    if (c && now - c.at < (c.url ? 25000 : 35000)) return false
    return true
  })
  if (!queue.length) return
  thumbFetching = true
  try {
    for (const d of queue) {
      if (devicesView.hidden || !loggedIn) break
      try {
        const dataUrl = await api.PadRelaySnapshot(d.id)
        if (dataUrl && dataUrl.startsWith('data:image/')) {
          thumbCache.set(d.id, { url: dataUrl, at: Date.now() })
          for (const card of devicesEl.querySelectorAll('.device')) {
            if (card.dataset.device === d.id) {
              const img = card.querySelector('.device-thumb')
              if (img) img.src = dataUrl
              card.classList.add('has-thumb')
            }
          }
        } else {
          thumbCache.set(d.id, { url: '', at: Date.now() })
        }
      } catch {
        thumbCache.set(d.id, { url: '', at: Date.now() })
      }
    }
  } finally {
    thumbFetching = false
  }
}

async function refreshDevices() {
  if (!loggedIn || refreshing || !consoleView.hidden) return
  refreshing = true
  refreshButton.disabled = true
  try {
    const view = await window.go.main.Desktop.PadRelayDevices()
    localId = view.localId || ''
    renderDevices(view)
  } catch (error) {
    setMessage(String(error), 'error')
  } finally {
    refreshing = false
    refreshButton.disabled = false
  }
}

async function openConsole(device) {
  try {
    const snapshot = !Array.isArray(device.caps) || !device.caps.includes('h264')
    const url = await window.go.main.Desktop.PadRelayConsole(device.id, snapshot)
    currentDevice = device
    let embedUrl = url
    try {
      const parsed = new URL(url, location.href)
      consoleOrigin = parsed.origin
      parsed.searchParams.set('embed', '1')
      embedUrl = parsed.toString()
    } catch {
      consoleOrigin = ''
    }
    consoleTitle.textContent = formatConsoleTitle(device)
    consoleTitle.title = `${device.name || device.id} (${device.id})`
    consoleIcon.innerHTML = ICONS[deviceKind(device)]
    backButton.hidden = false
    show('console')
    consoleFrame.src = embedUrl
  } catch (error) {
    setMessage(String(error), 'error')
  }
}

function backToDevices() {
  if (document.fullscreenElement) document.exitFullscreen().catch(() => {})
  consoleOrigin = ''
  consoleFrame.src = 'about:blank'
  consoleTitle.textContent = ''
  currentDevice = null
  backButton.hidden = true
  show('devices')
  refreshDevices()
}

// ---- window picker (single-window mode when the capture is ambiguous)

function pickWindow(candidates) {
  return new Promise((resolve) => {
    let chosen = null
    windowList.replaceChildren()
    pickerOk.disabled = true
    for (const w of candidates) {
      const item = document.createElement('li')
      item.setAttribute('role', 'option')
      item.setAttribute('aria-selected', 'false')
      item.tabIndex = 0
      item.dataset.handle = String(w.handle)
      const title = document.createElement('b')
      title.textContent = w.title
      const size = document.createElement('span')
      size.textContent = `${w.rect.width} × ${w.rect.height}`
      const proc = document.createElement('span')
      proc.textContent = w.process || ''
      item.append(title, size, proc)
      const select = () => {
        chosen = w
        for (const li of windowList.children) li.setAttribute('aria-selected', String(li === item))
        pickerOk.disabled = false
      }
      item.addEventListener('click', select)
      item.addEventListener('keydown', (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); select() } })
      item.addEventListener('dblclick', () => { select(); finish(w) })
      windowList.append(item)
    }
    const finish = (value) => {
      pickerEl.hidden = true
      pickerOk.onclick = null
      pickerCancel.onclick = null
      resolve(value)
    }
    pickerOk.onclick = () => finish(chosen)
    pickerCancel.onclick = () => finish(null)
    pickerEl.hidden = false
    const first = windowList.querySelector('li')
    if (first) first.focus()
  })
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
  const w = Math.max(2, Number(width) || 2)
  const h = Math.max(2, Number(height) || 2)
  const scale = Math.min(1, maxEdge / Math.max(w, h))
  return {
    width: Math.max(2, Math.floor(w * scale + 1e-9) & ~1),
    height: Math.max(2, Math.floor(h * scale + 1e-9) & ~1),
  }
}

let resolvedHardwareAccel = 'no-preference'

function encoderConfig(width, height, level, hw = resolvedHardwareAccel) {
  const q = QUALITY[level] || QUALITY.mid
  return {
    codec: H264_CODEC,
    width,
    height,
    bitrate: q.bitrate,
    framerate: q.fps,
    hardwareAcceleration: hw,
    latencyMode: 'realtime',
    avc: { format: 'annexb' },
  }
}

async function h264Supported(width, height) {
  if (typeof VideoEncoder === 'undefined' || typeof VideoFrame === 'undefined') return false
  for (const hw of ['prefer-hardware', 'no-preference']) {
    try {
      const result = await VideoEncoder.isConfigSupported(encoderConfig(width, height, 'mid', hw))
      if (result && result.supported) {
        resolvedHardwareAccel = hw
        return true
      }
    } catch {}
  }
  return false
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

function sleepNativeLoop(current, ms) {
  return new Promise((resolve) => {
    const timer = window.setTimeout(() => {
      if (current.wakeNativeLoop === wake) current.wakeNativeLoop = null
      resolve()
    }, ms)
    const wake = () => {
      window.clearTimeout(timer)
      if (current.wakeNativeLoop === wake) current.wakeNativeLoop = null
      resolve()
    }
    current.wakeNativeLoop = wake
  })
}
function screenVisible() {
  return !!host && (!host.confirm || host.allowed)
}

async function fetchNativeWindowFrame(current, maxEdge) {
  const resp = await fetch(`/__tapskip/window-frame?max=${Math.round(maxEdge)}`, { cache: 'no-store' })
  if (resp.status === 410) return { closed: true }
  if (resp.status === 204) return { paused: true }
  if (!resp.ok) throw new Error(`读取应用窗口画面失败 (${resp.status})`)
  const width = Number(resp.headers.get('x-frame-width')) || 0
  const height = Number(resp.headers.get('x-frame-height')) || 0
  const rawWidth = Number(resp.headers.get('x-raw-width')) || width
  const rawHeight = Number(resp.headers.get('x-raw-height')) || height
  const buf = await resp.arrayBuffer()
  if (width < 2 || height < 2 || buf.byteLength !== width * height * 4) {
    throw new Error('应用窗口画面数据尺寸不匹配')
  }
  current.captureWidth = rawWidth
  current.captureHeight = rawHeight
  const frame = { ok: true, buf, width, height, rawWidth, rawHeight }
  current.lastNativeFrame = frame
  return frame
}

function paintNativeFrame(context, frame, dstW, dstH) {
  if (typeof VideoFrame !== 'undefined') {
    const vf = new VideoFrame(frame.buf, {
      format: 'BGRA',
      codedWidth: frame.width,
      codedHeight: frame.height,
      timestamp: 0,
    })
    try {
      context.drawImage(vf, 0, 0, dstW, dstH)
      return
    } finally {
      vf.close()
    }
  }
  const src = new Uint8Array(frame.buf)
  const rgba = new Uint8ClampedArray(src.length)
  for (let i = 0; i < src.length; i += 4) {
    rgba[i] = src[i + 2]
    rgba[i + 1] = src[i + 1]
    rgba[i + 2] = src[i]
    rgba[i + 3] = 255
  }
  const imgData = new ImageData(rgba, frame.width, frame.height)
  if (frame.width === dstW && frame.height === dstH) {
    context.putImageData(imgData, 0, 0)
    return
  }
  const scratch = document.createElement('canvas')
  scratch.width = frame.width
  scratch.height = frame.height
  scratch.getContext('2d').putImageData(imgData, 0, 0)
  context.drawImage(scratch, 0, 0, dstW, dstH)
}

async function reportHostSizeIfChanged(current, width, height) {
  if (current.reportedWidth === width && current.reportedHeight === height) return
  current.reportedWidth = width
  current.reportedHeight = height
  try {
    await window.go.main.Desktop.PadRelayHostMeta(width, height)
  } catch {
    // Ignore transient meta send errors if session is closing
  }
}

async function sendHostSnapshot() {
  if (!host || host.snapBusy) return
  const current = host
  if (!current.windowHandle && screenVisible() && (!current.video || current.video.readyState < 2)) return
  current.snapBusy = true
  try {
    const canvas = document.createElement('canvas')
    let size = evenSize(current.captureWidth, current.captureHeight, JPEG_MAX_EDGE)
    canvas.width = size.width
    canvas.height = size.height
    const context = canvas.getContext('2d', { alpha: false })
    if (!screenVisible()) {
      drawPlaceholder(context, size.width, size.height, current.watching ? placeholderText() : '需要被控电脑确认')
    } else if (current.windowHandle) {
      const frame = await fetchNativeWindowFrame(current, JPEG_MAX_EDGE)
      if (host !== current) return
      if (frame.closed) {
        await stopHost()
        setMessage('被控应用窗口已关闭，已停止被控')
        return
      }
      if (frame.paused) {
        drawPlaceholder(context, size.width, size.height, '被控应用已最小化，点击画面即可恢复')
      } else {
        size = { width: frame.width, height: frame.height }
        canvas.width = size.width
        canvas.height = size.height
        paintNativeFrame(context, frame, size.width, size.height)
        if (!current.info || !current.info.h264) {
          await reportHostSizeIfChanged(current, size.width, size.height)
        }
      }
    } else {
      context.drawImage(current.video, 0, 0, size.width, size.height)
    }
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
  if (current.windowHandle) {
    current.nativeLoopActive = true
    current.minimizedCardSent = false
    requestKeyframe()
    ;(async () => {
      while (host === current && current.encoder && current.nativeLoopActive) {
        const fps = (QUALITY[current.level] || QUALITY.mid).fps
        const interval = 1000 / fps
        const started = performance.now()
        if (!screenVisible()) {
          await sleepNativeLoop(current, 120)
          continue
        }
        try {
          const frame = await fetchNativeWindowFrame(current, current.maxEdge || H264_MAX_EDGE)
          if (host !== current || !current.encoder || !current.nativeLoopActive) return
          if (frame.closed) {
            await stopHost()
            setMessage('被控应用窗口已关闭，已停止被控')
            return
          }
          if (frame.paused) {
            if (!current.minimizedCardSent || current.forceKey) {
              current.minimizedCardSent = true
              drawPlaceholder(current.context, current.canvas.width, current.canvas.height, '被控应用已最小化，点击画面即可恢复')
              encodeHostCanvas(true)
            }
            await sleepNativeLoop(current, 240)
            continue
          }
          if (current.minimizedCardSent) {
            current.minimizedCardSent = false
            current.forceKey = true
          }
          if (frame.width !== current.canvas.width || frame.height !== current.canvas.height) {
            current.canvas.width = frame.width
            current.canvas.height = frame.height
            configureEncoder()
            reportHostSizeIfChanged(current, frame.width, frame.height)
          }
          const vf = new VideoFrame(frame.buf, {
            format: 'BGRA',
            codedWidth: frame.width,
            codedHeight: frame.height,
            timestamp: Math.round(performance.now() * 1000),
          })
          try {
            encodeHostCanvas(false, vf)
          } finally {
            vf.close()
          }
        } catch {
          await new Promise((r) => window.setTimeout(r, 200))
          continue
        }
        const elapsed = performance.now() - started
        await sleepNativeLoop(current, Math.max(4, interval - elapsed))
      }
    })()
    return
  }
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
  host.nativeLoopActive = false
  if (host.wakeNativeLoop) host.wakeNativeLoop()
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
  if (host.windowHandle) {
    if (host.minimizedCardSent) {
      drawPlaceholder(host.context, host.canvas.width, host.canvas.height, '被控应用已最小化，点击画面即可恢复')
      encodeHostCanvas(true)
    } else if (host.lastNativeFrame &&
        host.lastNativeFrame.width === host.canvas.width &&
        host.lastNativeFrame.height === host.canvas.height) {
      const vf = new VideoFrame(host.lastNativeFrame.buf, {
        format: 'BGRA',
        codedWidth: host.lastNativeFrame.width,
        codedHeight: host.lastNativeFrame.height,
        timestamp: Math.round(performance.now() * 1000),
      })
      try {
        encodeHostCanvas(true, vf)
      } finally {
        vf.close()
      }
    } else if (host.wakeNativeLoop) {
      host.wakeNativeLoop()
    }
    return
  }
  if (host.video && host.video.readyState >= 2) {
    drawHostFrame(host.video)
    encodeHostCanvas(true)
  }
}

async function applyQuality(level, max) {
  if (!host) return
  host.level = QUALITY[level] ? level : 'mid'
  if (!host.info.h264) return
  const edge = Math.max(H264_MIN_EDGE, Math.min(H264_MAX_EDGE, max > 0 ? max : H264_MAX_EDGE))
  host.maxEdge = edge
  const baseW = host.windowHandle ? host.captureWidth : host.video.videoWidth
  const baseH = host.windowHandle ? host.captureHeight : host.video.videoHeight
  const size = evenSize(baseW, baseH, edge)
  const resized = size.width !== host.canvas.width || size.height !== host.canvas.height
  if (resized) {
    host.canvas.width = size.width
    host.canvas.height = size.height
    host.reportedWidth = size.width
    host.reportedHeight = size.height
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
  confirmScope.textContent = host.info && host.info.windowMode ? `应用 ${host.info.monitor.replace(/^(应用|窗口)\s*/, '')}` : '屏幕'
  confirmBar.style.width = '100%'
  confirmEl.hidden = false
  confirmDeny.focus() // safe default: Enter rejects
  host.confirmTimer = window.setInterval(() => {
    left--
    confirmBar.style.width = `${(left / CONFIRM_SECONDS) * 100}%`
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
    if (/拒绝被控注册|请先登录|客户端已关闭|已经关闭|已关闭/.test(text)) {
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
  let stream = null
  let video = null
  let track = null
  let unsubscribe = null
  try {
    let captureWidth = 0
    let captureHeight = 0
    let windowHandle = 0

    if (shareMode === 'window') {
      if (!selectedAppHandle) await refreshHostWindows(true)
      if (!selectedAppHandle) {
        setMessage('请先在应用列表中选择要被控的应用')
        return
      }
      if (!window.go?.main?.Desktop?.PrepareHostWindow) {
        throw new Error('当前环境不支持原生应用捕获')
      }
      const winInfo = await window.go.main.Desktop.PrepareHostWindow(selectedAppHandle)
      windowHandle = winInfo.handle
      captureWidth = Number(winInfo.rect?.width) || 0
      captureHeight = Number(winInfo.rect?.height) || 0
      if (captureWidth < 16 || captureHeight < 16) throw new Error('所选应用窗口尺寸无效')
    } else {
      if (!navigator.mediaDevices || !navigator.mediaDevices.getDisplayMedia) {
        setMessage('当前窗口不支持屏幕共享，无法开启被控')
        return
      }
      stream = await navigator.mediaDevices.getDisplayMedia({
        video: { frameRate: 30, displaySurface: 'monitor' }, audio: false,
        selfBrowserSurface: 'exclude', monitorTypeSurfaces: 'include',
      })
      track = stream.getVideoTracks()[0]
      const settings = track?.getSettings?.() || {}
      if (settings.displaySurface === 'browser') {
        throw new Error('不支持共享浏览器标签页，请选择「整个屏幕」或使用「单个应用」')
      }
      const pickedWindowInDialog = settings.displaySurface === 'window'
      video = document.createElement('video')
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
      captureWidth = video.videoWidth
      captureHeight = video.videoHeight
      if (pickedWindowInDialog) {
        const match = await window.go.main.Desktop.MatchSharedWindow(track.label || '', captureWidth, captureHeight)
        const chosenWindow = match.exact ? match.window : await pickWindow(match.candidates || [])
        if (!chosenWindow) throw new Error('已取消：没有选择要共享的窗口')
        windowHandle = 0 // stream already comes from getDisplayMedia; confine input to chosenWindow.handle
        captureWidth = video.videoWidth
        captureHeight = video.videoHeight
        // Pass chosenWindow.handle to Go for input confinement while keeping stream capture:
        track.__confinedHandle = chosenWindow.handle
      }
    }

    const h264Size = evenSize(captureWidth, captureHeight, H264_MAX_EDGE)
    const h264 = await h264Supported(h264Size.width, h264Size.height)
    const maxEdge = h264 ? H264_MAX_EDGE : JPEG_MAX_EDGE
    const size = h264 ? h264Size : evenSize(captureWidth, captureHeight, JPEG_MAX_EDGE)
    const canvas = document.createElement('canvas')
    canvas.width = size.width
    canvas.height = size.height
    const context = canvas.getContext('2d', { alpha: false })
    if (!context) throw new Error('无法创建屏幕画布')
    const targetHandle = windowHandle || (track && track.__confinedHandle) || 0
    const request = {
      width: size.width, height: size.height, h264,
      captureWidth, captureHeight, confirm: hostConfirm.checked,
      window: targetHandle,
    }
    host = {
      windowHandle, captureWidth, captureHeight, maxEdge,
      reportedWidth: size.width, reportedHeight: size.height,
      lastNativeFrame: null, nativeLoopActive: false, minimizedCardSent: false,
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
      for (const t of stream.getTracks()) t.stop()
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
  if (current.stream) {
    for (const track of current.stream.getTracks()) track.stop()
  }
  if (current.video) current.video.srcObject = null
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
  setMessage('')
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
    if (shareMode === 'window') refreshHostWindows(true)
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

window.__tapskipResume = async (server, username, session) => {
  const view = await window.go.main.Desktop.PadRelayResume(server, username, session)
  window.clearInterval(refreshTimer)
  loggedIn = true
  localStorage.setItem('tapskip.padrelay.server', server)
  localStorage.setItem('tapskip.padrelay.username', username)
  localId = view.localId || ''
  who.textContent = `${view.username} · ${view.server}`
  logoutButton.hidden = false
  setHostUI()
  if (shareMode === 'window') refreshHostWindows(true)
  renderDevices(view)
  setMessage('')
  show('devices')
  refreshTimer = window.setInterval(refreshDevices, 5000)
  return { ok: true, username: view.username, count: (view.devices || []).length }
}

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
  thumbCache.clear()
  backButton.hidden = true
  logoutButton.hidden = true
  who.textContent = ''
  consoleOrigin = ''
  consoleFrame.src = 'about:blank'
  setMessage('')
  show('login')
})

confirmAllow.addEventListener('click', () => decide(true))
confirmDeny.addEventListener('click', () => decide(false))
document.addEventListener('keydown', (event) => {
  if (event.key === 'Escape' && !confirmEl.hidden) decide(false)
})
passwordToggle.addEventListener('click', () => {
  const visible = passwordInput.type === 'text'
  passwordInput.type = visible ? 'password' : 'text'
  passwordToggle.setAttribute('aria-label', visible ? '显示密码' : '隐藏密码')
  passwordToggle.title = visible ? '显示密码' : '隐藏密码'
})
searchInput.addEventListener('input', () => renderDevices())
for (const [button, value] of [[filterAll, false], [filterOnline, true]]) {
  button.addEventListener('click', () => {
    onlineOnly = value
    filterAll.classList.toggle('on', !value)
    filterOnline.classList.toggle('on', value)
    filterAll.setAttribute('aria-pressed', String(!value))
    filterOnline.setAttribute('aria-pressed', String(value))
    renderDevices()
  })
}
shareScreen.addEventListener('click', () => setShareMode('screen'))
shareWindow.addEventListener('click', () => setShareMode('window'))
appRefresh.addEventListener('click', () => refreshHostWindows(false))
consoleReload.addEventListener('click', () => { if (currentDevice) openConsole(currentDevice) })
consoleFull.addEventListener('click', () => {
  if (document.fullscreenElement) document.exitFullscreen().catch(() => {})
  else consoleView.requestFullscreen().catch(() => setMessage('当前窗口不支持全屏', 'error'))
  try { consoleFrame.focus() } catch {}
})
if (consoleImmersiveBtn) {
  consoleImmersiveBtn.addEventListener('click', () => {
    setConsoleImmersive(true)
    try { consoleFrame.focus() } catch {}
  })
}
if (consoleRestoreBtn) {
  consoleRestoreBtn.addEventListener('click', () => {
    setConsoleImmersive(false)
    try { consoleFrame.focus() } catch {}
  })
}
consoleFrame.addEventListener('load', () => {
  syncConsoleInsets()
  if (!consoleView.hidden) {
    try { consoleFrame.focus() } catch {}
  }
})
window.addEventListener('resize', () => syncConsoleInsets())
if (typeof ResizeObserver === 'function') {
  const ro = new ResizeObserver(() => syncConsoleInsets())
  if (consoleLeft) ro.observe(consoleLeft)
  if (consoleRight) ro.observe(consoleRight)
}

let lastLocalClipSeq = 0
let lastRemoteWrittenText = ''
let nativeDropSeq = 0
const CHUNK_BYTES = 192 * 1024

function bytesToB64(u8) {
  const step = 0x8000
  const parts = []
  for (let i = 0; i < u8.length; i += step) {
    parts.push(String.fromCharCode(...u8.subarray(i, i + step)))
  }
  return btoa(parts.join(''))
}

async function streamClipboardFilesToConsole(files, normX, normY) {
  const api = window.go && window.go.main && window.go.main.Desktop
  if (!api || typeof api.ReadClipboardFileChunk !== 'function') return
  for (const f of files) {
    if (consoleView.hidden || !consoleOrigin || !consoleFrame.contentWindow) break
    const dropId = `cf_${Date.now()}_${++nativeDropSeq}`
    consoleFrame.contentWindow.postMessage({
      type: 'tapskip:native-file:begin',
      dropId,
      name: f.name,
      size: f.size,
      normX,
      normY,
    }, consoleOrigin)
    let offset = 0
    let failed = false
    while (offset < f.size) {
      const len = Math.min(CHUNK_BYTES, f.size - offset)
      try {
        const b64 = await api.ReadClipboardFileChunk(f.path, offset, len)
        offset += len
        consoleFrame.contentWindow.postMessage({
          type: 'tapskip:native-file:chunk',
          dropId,
          b64,
        }, consoleOrigin)
      } catch (err) {
        failed = true
        consoleFrame.contentWindow.postMessage({
          type: 'tapskip:native-file:abort',
          dropId,
          error: String(err),
        }, consoleOrigin)
        break
      }
    }
    if (!failed) {
      consoleFrame.contentWindow.postMessage({
        type: 'tapskip:native-file:end',
        dropId,
      }, consoleOrigin)
    }
  }
}

async function streamDomFilesToConsole(fileList, clientX, clientY) {
  if (consoleView.hidden || !consoleOrigin || !consoleFrame.contentWindow) return
  const rect = consoleFrame.getBoundingClientRect()
  const cssX = clientX - rect.left
  const cssY = clientY - rect.top
  for (const file of Array.from(fileList || [])) {
    if (!file) continue
    const dropId = `df_${Date.now()}_${++nativeDropSeq}`
    consoleFrame.contentWindow.postMessage({
      type: 'tapskip:native-file:begin',
      dropId,
      name: file.name,
      size: file.size,
      cssX,
      cssY,
    }, consoleOrigin)
    let offset = 0
    while (offset < file.size) {
      const end = Math.min(file.size, offset + CHUNK_BYTES)
      const buf = await file.slice(offset, end).arrayBuffer()
      offset = end
      consoleFrame.contentWindow.postMessage({
        type: 'tapskip:native-file:chunk',
        dropId,
        b64: bytesToB64(new Uint8Array(buf)),
      }, consoleOrigin)
    }
    consoleFrame.contentWindow.postMessage({
      type: 'tapskip:native-file:end',
      dropId,
    }, consoleOrigin)
  }
}

async function pollLocalClipboardForConsole(force) {
  if (consoleView.hidden || !consoleOrigin || !consoleFrame.contentWindow) return
  const api = window.go && window.go.main && window.go.main.Desktop
  if (!api) return
  try {
    if (typeof api.GetClipboardSnapshot === 'function') {
      const snap = await api.GetClipboardSnapshot(force ? 0 : lastLocalClipSeq)
      if (!snap || snap.unchanged) return
      lastLocalClipSeq = snap.seq || 0
      if (snap.text && snap.text !== lastRemoteWrittenText && consoleOrigin && consoleFrame.contentWindow) {
        consoleFrame.contentWindow.postMessage({ type: 'tapskip:clip:host-focus', text: snap.text }, consoleOrigin)
      }
      return
    }
    if (typeof api.GetClipboardText === 'function') {
      const text = await api.GetClipboardText()
      if (text && text !== lastRemoteWrittenText && consoleOrigin && consoleFrame.contentWindow) {
        consoleFrame.contentWindow.postMessage({ type: 'tapskip:clip:host-focus', text }, consoleOrigin)
      }
    }
  } catch {}
}

window.setInterval(() => { pollLocalClipboardForConsole(false) }, 450)

document.addEventListener('keydown', async (event) => {
  if (consoleView.hidden) return
  if (event.ctrlKey && event.shiftKey && event.key.toLowerCase() === 'h') {
    event.preventDefault()
    setConsoleImmersive(!consoleImmersive)
    return
  }
  if ((event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key.toLowerCase() === 'v') {
    event.preventDefault()
    if (consoleOrigin && consoleFrame.contentWindow) {
      consoleFrame.contentWindow.postMessage({ type: 'tapskip:outer:paste' }, consoleOrigin)
      try { consoleFrame.focus() } catch {}
    }
  }
})

// Bridge native Windows clipboard & unified cockpit layout to the embedded PadRelay console iframe
// (strictly origin-checked against the active relay origin).
window.addEventListener('message', async (event) => {
  if (!consoleOrigin || event.origin !== consoleOrigin || event.source !== consoleFrame.contentWindow) return
  const data = event.data
  if (!data || typeof data !== 'object') return
  const api = window.go && window.go.main && window.go.main.Desktop
  if (data.type === 'tapskip:clip:get') {
    let text = ''
    try {
      if (api && typeof api.GetClipboardText === 'function') text = await api.GetClipboardText()
    } catch {}
    try {
      consoleFrame.contentWindow.postMessage({ type: 'tapskip:clip:val', reqId: data.reqId, text: text || '' }, consoleOrigin)
    } catch {}
  } else if (data.type === 'tapskip:clip:paste') {
    try {
      if (api && typeof api.GetClipboardSnapshot === 'function') {
        const snap = await api.GetClipboardSnapshot(0)
        lastLocalClipSeq = (snap && snap.seq) || lastLocalClipSeq
        if (snap && Array.isArray(snap.files) && snap.files.length > 0) {
          consoleFrame.contentWindow.postMessage({
            type: 'tapskip:clip:paste-res',
            reqId: data.reqId,
            kind: 'files',
            count: snap.files.length,
          }, consoleOrigin)
          await streamClipboardFilesToConsole(snap.files, data.x, data.y)
          return
        }
        consoleFrame.contentWindow.postMessage({
          type: 'tapskip:clip:paste-res',
          reqId: data.reqId,
          kind: 'text',
          text: (snap && snap.text) || '',
        }, consoleOrigin)
        return
      }
      let text = ''
      if (api && typeof api.GetClipboardText === 'function') text = await api.GetClipboardText()
      consoleFrame.contentWindow.postMessage({
        type: 'tapskip:clip:paste-res',
        reqId: data.reqId,
        kind: 'text',
        text: text || '',
      }, consoleOrigin)
    } catch {
      try {
        consoleFrame.contentWindow.postMessage({ type: 'tapskip:clip:paste-res', reqId: data.reqId, kind: 'text', text: '' }, consoleOrigin)
      } catch {}
    }
  } else if (data.type === 'tapskip:clip:set') {
    try {
      const txt = String(data.text || '')
      lastRemoteWrittenText = txt
      if (api && typeof api.SetClipboardText === 'function') await api.SetClipboardText(txt)
      if (api && typeof api.GetClipboardSnapshot === 'function') {
        const snap = await api.GetClipboardSnapshot(0)
        if (snap) lastLocalClipSeq = snap.seq || lastLocalClipSeq
      }
    } catch {}
  } else if (data.type === 'tapskip:ui:ready') {
    syncConsoleInsets()
    pollLocalClipboardForConsole(true)
  } else if (data.type === 'tapskip:ui:toggle-immersive') {
    setConsoleImmersive(!consoleImmersive)
  }
})

window.addEventListener('focus', () => { pollLocalClipboardForConsole(true) })

// Forward files dropped onto the outer shell header directly into the remote console stage.
window.addEventListener('dragover', (event) => {
  if (event.dataTransfer && Array.from(event.dataTransfer.types || []).includes('Files')) {
    event.preventDefault()
    event.dataTransfer.dropEffect = 'copy'
  }
})
window.addEventListener('drop', (event) => {
  if (event.dataTransfer && Array.from(event.dataTransfer.types || []).includes('Files')) {
    event.preventDefault()
    if (!consoleView.hidden && event.dataTransfer.files && event.dataTransfer.files.length > 0) {
      streamDomFilesToConsole(event.dataTransfer.files, event.clientX, event.clientY)
    }
  }
})

setShareMode(shareMode)

if (window.go && window.go.main && window.go.main.Desktop && window.go.main.Desktop.Version) {
  window.go.main.Desktop.Version().then((v) => { versionEl.textContent = `PC 客户端 v${v}` }).catch(() => {})
}

show('login')

if (window.go && window.go.main && window.go.main.Desktop && typeof window.go.main.Desktop.PadRelayTryRestore === 'function') {
  window.go.main.Desktop.PadRelayTryRestore().then((res) => {
    if (!res || !res.restored || !res.view || loggedIn) return
    const view = res.view
    window.clearInterval(refreshTimer)
    loggedIn = true
    localStorage.setItem('tapskip.padrelay.server', view.server)
    localStorage.setItem('tapskip.padrelay.username', view.username)
    localId = view.localId || ''
    who.textContent = `${view.username} · ${view.server}`
    logoutButton.hidden = false
    setHostUI()
    if (shareMode === 'window') refreshHostWindows(true)
    renderDevices(view)
    setMessage('')
    show('devices')
    refreshTimer = window.setInterval(refreshDevices, 5000)
    if (res.autoHostScreen && !host) {
      hostConfirm.checked = false
      localStorage.setItem('tapskip.host.confirm', 'off')
      setShareMode('screen')
      hostToggle.click()
    }
  }).catch(() => {})
}
