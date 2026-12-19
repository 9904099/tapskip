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
let loggedIn = false
let refreshing = false
let refreshTimer = 0
let hostOn = false
let hostStream = null
let hostVideo = null
let hostCanvas = null
let hostContext = null
let hostTimer = 0
let hostBusy = false

const defaultHostHelp = '默认关闭。开启后，这台 Windows 电脑会以被控端身份上线，同账号设备可以在自己的设备列表中选择它。'

const rememberedServer = localStorage.getItem('tapskip.padrelay.server')
const rememberedUser = localStorage.getItem('tapskip.padrelay.username')
if (rememberedServer) serverInput.value = rememberedServer
if (rememberedUser) usernameInput.value = rememberedUser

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

function setHostUI(on, info) {
  hostOn = on
  hostToggle.textContent = on ? '停止被控' : '允许被控'
  hostToggle.classList.toggle('danger', on)
  hostToggle.classList.toggle('secondary', !on)
  modeBadge.textContent = on ? '控制端 · 被控中' : '控制端'
  modeBadge.classList.toggle('hosting', on)
  hostHelp.textContent = on && info
    ? `本机正在作为被控端上线：${info.name}（${info.id}），同账号设备可在设备列表中选择它。`
    : defaultHostHelp
}

function renderDevices(view) {
  devicesEl.replaceChildren()
  emptyEl.hidden = view.devices.length > 0
  for (const device of view.devices) {
    const card = document.createElement('article')
    card.className = 'device'
    card.dataset.device = device.id
    const head = document.createElement('div')
    head.className = 'device-head'
    const name = document.createElement('b')
    name.textContent = device.name || device.id
    const status = document.createElement('span')
    status.className = 'status ' + (device.online ? 'online' : 'offline')
    status.textContent = device.online ? '在线' : '离线'
    head.append(name, status)
    const id = document.createElement('code')
    id.textContent = device.id
    const meta = document.createElement('p')
    const size = device.width > 0 && device.height > 0 ? `${device.width} × ${device.height}` : '尺寸未知'
    const caps = Array.isArray(device.caps) && device.caps.length ? device.caps.join(' · ') : '无能力声明'
    meta.textContent = `${size} · ${caps}`
    const button = document.createElement('button')
    button.type = 'button'
    button.textContent = device.online ? '打开控制台' : '设备离线'
    button.disabled = !device.online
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

async function captureHostFrame() {
  if (!hostOn || hostBusy || !hostVideo || !hostCanvas || hostVideo.readyState < 2) return
  hostBusy = true
  try {
    hostContext.drawImage(hostVideo, 0, 0, hostCanvas.width, hostCanvas.height)
    const image = hostCanvas.toDataURL('image/jpeg', 0.6)
    const comma = image.indexOf(',')
    if (comma < 0) throw new Error('屏幕快照编码失败')
    await window.go.main.Desktop.PadRelayHostSnapshot(image.slice(comma + 1))
  } catch (error) {
    if (hostOn) {
      await stopHost()
      setMessage(String(error))
    }
  } finally {
    hostBusy = false
  }
}

async function startHost() {
  if (!loggedIn || hostOn) return
  if (!navigator.mediaDevices || !navigator.mediaDevices.getDisplayMedia) {
    setMessage('当前窗口不支持屏幕共享，无法开启被控')
    return
  }
  hostToggle.disabled = true
  let stream = null
  try {
    stream = await navigator.mediaDevices.getDisplayMedia({ video: true, audio: false })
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
    const scale = Math.min(1, 1280 / Math.max(video.videoWidth, video.videoHeight))
    const width = Math.max(2, Math.round((video.videoWidth * scale) / 2) * 2)
    const height = Math.max(2, Math.round((video.videoHeight * scale) / 2) * 2)
    const info = await window.go.main.Desktop.PadRelayHostStart(width, height)
    const canvas = document.createElement('canvas')
    canvas.width = width
    canvas.height = height
    hostStream = stream
    hostVideo = video
    hostCanvas = canvas
    hostContext = canvas.getContext('2d', { alpha: false })
    if (!hostContext) throw new Error('无法创建屏幕快照画布')
    const track = stream.getVideoTracks()[0]
    if (track) track.addEventListener('ended', () => {
      if (hostOn) stopHost().then(() => setMessage('屏幕共享已停止，已关闭被控'))
    })
    setHostUI(true, info)
    window.clearInterval(hostTimer)
    hostTimer = window.setInterval(captureHostFrame, 450)
    await captureHostFrame()
    setMessage('')
  } catch (error) {
    if (stream) {
      for (const track of stream.getTracks()) track.stop()
    }
    setHostUI(false)
    setMessage(String(error))
  } finally {
    hostToggle.disabled = false
  }
}

async function stopHost() {
  window.clearInterval(hostTimer)
  hostTimer = 0
  const wasOn = hostOn
  setHostUI(false)
  if (hostStream) {
    for (const track of hostStream.getTracks()) track.stop()
  }
  if (hostVideo) hostVideo.srcObject = null
  hostStream = null
  hostVideo = null
  hostCanvas = null
  hostContext = null
  if (wasOn) {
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
    who.textContent = `${view.username} · ${view.server}`
    logoutButton.hidden = false
    setHostUI(false)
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
    if (hostOn) {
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

show('login')
