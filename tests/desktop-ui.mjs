import { strict as assert } from 'node:assert'
import { readFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { dirname, extname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const uiDir = join(dirname(fileURLToPath(import.meta.url)), '..', 'cmd', 'desktop', 'ui')
const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
}

// Synthetic Win32 BGRA window capture state served at /__tapskip/window-frame,
// matching Wails AssetServer.Options.Handler in cmd/desktop/main_windows.go.
const winFrameState = {
  status: 200,
  rawWidth: 1000,
  rawHeight: 640,
  tick: 0,
  requests: [],
}

function makeSyntheticBGRA(outW, outH, tick) {
  const buf = Buffer.alloc(outW * outH * 4)
  const barX = (tick * 24) % Math.max(2, outW - 40)
  for (let y = 0; y < outH; y++) {
    for (let x = 0; x < outW; x++) {
      const i = (y * outW + x) * 4
      const inBar = x >= barX && x < barX + 40 && y >= 40 && y < outH - 40
      buf[i] = inBar ? 245 : 64     // B
      buf[i + 1] = inBar ? 220 : 96 // G
      buf[i + 2] = inBar ? 80 : 28  // R
      buf[i + 3] = 255              // A (forced 0xFF by ForceOpaqueBGRAAndCheckNonBlank)
    }
  }
  return buf
}

// Desktop UI (cmd/desktop/ui) with fake Wails bindings. Serving over HTTP also
// enforces index.html's CSP (including connect-src 'self' for window frames).
const consoleRequests = []
const consoleServer = createServer(async (req, res) => {
  const parsed = new URL(req.url, 'http://127.0.0.1')
  if (parsed.pathname === '/console') {
    consoleRequests.push(req.url)
    res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
    res.end('<!doctype html><title>console</title><body>console fixture</body>')
    return
  }
  if (parsed.pathname === '/__tapskip/window-frame') {
    const maxEdge = Number(parsed.searchParams.get('max')) || 1920
    winFrameState.requests.push(maxEdge)
    if (winFrameState.status === 410 || winFrameState.status === 204) {
      res.writeHead(winFrameState.status)
      res.end()
      return
    }
    const rawW = winFrameState.rawWidth
    const rawH = winFrameState.rawHeight
    const scale = Math.min(1, maxEdge / Math.max(rawW, rawH))
    const outW = Math.max(2, Math.floor(rawW * scale + 1e-9) & ~1)
    const outH = Math.max(2, Math.floor(rawH * scale + 1e-9) & ~1)
    const bgra = makeSyntheticBGRA(outW, outH, ++winFrameState.tick)
    res.writeHead(200, {
      'Content-Type': 'application/octet-stream',
      'Cache-Control': 'no-store',
      'X-Frame-Width': String(outW),
      'X-Frame-Height': String(outH),
      'X-Raw-Width': String(rawW),
      'X-Raw-Height': String(rawH),
    })
    res.end(bgra)
    return
  }
  const rel = parsed.pathname === '/' ? 'index.html' : parsed.pathname.replace(/^\/+/, '')
  if (rel.includes('..')) {
    res.writeHead(400)
    res.end()
    return
  }
  try {
    const body = await readFile(join(uiDir, rel))
    res.writeHead(200, { 'Content-Type': MIME[extname(rel)] || 'application/octet-stream' })
    res.end(body)
  } catch {
    res.writeHead(404)
    res.end('not found')
  }
})
await new Promise((resolve, reject) => {
  consoleServer.once('error', reject)
  consoleServer.listen(0, '127.0.0.1', resolve)
})
const consolePort = consoleServer.address().port
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
try {
  const page = await browser.newPage({ viewport: { width: 1180, height: 820 } })
  page.setDefaultTimeout(5000)
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))
  await page.addInitScript(({ port }) => {
    window.__calls = []
    window.__video = []
    window.__listeners = []
    window.runtime = {
      EventsOn(name, callback) {
        if (name !== 'padrelay:host') throw new Error('unexpected event ' + name)
        window.__listeners.push(callback)
        return () => { window.__listeners = window.__listeners.filter((f) => f !== callback) }
      },
    }
    window.__emit = (signal) => window.__listeners.forEach((callback) => callback(signal))
    window.__devices = [
      { id: 'phone-01', name: '测试手机', width: 1080, height: 2400, online: true, caps: ['h264', 'touch'] },
      { id: 'phone-02', name: '离线手机', width: 720, height: 1600, online: false, caps: [] },
      { id: 'pc-01', name: '测试电脑', width: 1280, height: 720, online: true, caps: ['touch', 'snapshot'] },
      { id: 'pc-self', name: '本机', width: 1920, height: 1080, online: true, caps: ['h264', 'touch', 'snapshot'] },
    ]
    const view = () => ({ username: 'alice', server: 'https://relay.example.test', localId: 'pc-self', devices: window.__devices })
    window.__startFailure = ''
    window.__windows = [
      { handle: 4097, title: '文档 - Word', process: 'WINWORD.EXE', rect: { left: 0, top: 0, width: 1280, height: 720 } },
      { handle: 8194, title: '记事本', process: 'notepad.exe', rect: { left: 40, top: 40, width: 1000, height: 640 }, minimized: true },
    ]
    window.go = {
      main: {
        Desktop: {
          PadRelayLogin: async (server, username, password) => {
            window.__calls.push(['login', server, username, password])
            return view()
          },
          PadRelayDevices: async () => {
            window.__calls.push(['devices'])
            return view()
          },
          PadRelayConsole: async (device, snapshot) => {
            window.__calls.push(['console', device, snapshot])
            return `http://127.0.0.1:${port}/console?device=${encodeURIComponent(device)}${snapshot ? '&mode=snap' : ''}`
          },
          HostWindows: async () => {
            window.__calls.push(['host-windows'])
            return window.__windows
          },
          PrepareHostWindow: async (handle) => {
            window.__calls.push(['prepare-window', handle])
            const found = window.__windows.find((w) => w.handle === handle)
            if (!found) throw new Error('共享的窗口已关闭')
            return { ...found, minimized: false }
          },
          PadRelayHostStart: async (req) => {
            window.__calls.push(['host-start', req])
            if (window.__startFailure) throw new Error(window.__startFailure)
            return {
              id: 'pc-self', name: '测试PC', width: req.width, height: req.height, h264: req.h264,
              confirm: req.confirm, monitorExact: true, windowMode: !!req.window,
              monitor: req.window ? '应用 「记事本」（notepad.exe）' : 'DISPLAY1 1280×720 @ (0,0)，主屏',
            }
          },
          MatchSharedWindow: async (label, width, height) => {
            window.__calls.push(['match-window', label, width, height])
            return {
              exact: false, window: {},
              candidates: [
                { handle: 4097, title: '文档 - Word', process: 'WINWORD.EXE', rect: { left: 0, top: 0, width: 1280, height: 720 } },
                { handle: 8194, title: '记事本', process: 'notepad.exe', rect: { left: 40, top: 40, width: 1280, height: 720 } },
              ],
            }
          },
          PadRelayHostAllow: async (allow) => {
            window.__calls.push(['host-allow', allow])
          },
          PadRelayHostVideo: async (data) => {
            const bin = atob(data)
            const types = []
            for (let i = 2; i + 1 < bin.length; i++) {
              if (bin.charCodeAt(i) === 1 && !bin.charCodeAt(i - 1) && !bin.charCodeAt(i - 2)) {
                types.push(bin.charCodeAt(i + 1) & 31)
              }
            }
            window.__video.push(types)
          },
          PadRelayHostMeta: async (width, height) => {
            window.__calls.push(['host-meta', width, height])
          },
          PadRelayHostSnapshot: async (data) => {
            window.__hostFrames = (window.__hostFrames || 0) + 1
            if (!data) throw new Error('empty snapshot')
          },
          PadRelayHostStop: async () => {
            window.__calls.push(['host-stop'])
          },
          PadRelayLogout: async () => {
            window.__calls.push(['logout'])
          },
        },
      },
    }
  }, { port: consolePort })
  const entry = `http://127.0.0.1:${consolePort}/index.html`
  await page.goto(entry)
  await page.fill('#server', 'https://relay.example.test')
  await page.fill('#username', 'alice')
  await page.fill('#password', 'secret')
  await page.click('#login-button')
  await page.locator('#devices-view:not([hidden])').waitFor()
  assert.equal(await page.locator('.device').count(), 4)
  const orderedIds = await page.locator('.device').evaluateAll((els) => els.map((e) => e.dataset.device))
  assert.deepEqual(orderedIds, ['phone-01', 'pc-01', 'phone-02', 'pc-self'], 'online first, offline next, local last')
  assert.equal(await page.locator('.device[data-device="phone-01"] button').isDisabled(), false)
  assert.equal(await page.locator('.device[data-device="phone-02"] button').isDisabled(), true)
  // This PC itself is marked and cannot be opened (no nested picture).
  assert.equal(await page.locator('.device.local').count(), 1)
  assert.equal(await page.locator('.device[data-device="pc-self"] button').isDisabled(), true)
  assert.match(await page.textContent('.device.local .status'), /本机/)
  assert.match(await page.textContent('#who'), /alice/)
  await page.locator('.device[data-device="phone-01"] button').click()
  await page.locator('#console-view:not([hidden])').waitFor()
  await page.waitForFunction(() => document.querySelector('#console').src.includes('device=phone-01'))
  await page.waitForTimeout(150)
  assert(consoleRequests.some((url) => url.includes('/console?device=phone-01')), consoleRequests.join(','))
  await page.click('#back')
  await page.locator('#devices-view:not([hidden])').waitFor()
  assert.equal(await page.getAttribute('#console', 'src'), 'about:blank')
  await page.click('#refresh')
  await page.waitForTimeout(80)
  await page.locator('.device[data-device="pc-01"] button').click()
  await page.locator('#console-view:not([hidden])').waitFor()
  await page.waitForFunction(() => document.querySelector('#console').src.includes('device=pc-01'))
  assert((await page.getAttribute('#console', 'src')).includes('mode=snap'))
  await page.click('#back')
  await page.locator('#devices-view:not([hidden])').waitFor()
  // A moving 1280×720 canvas stands in for the shared screen.
  const fakeScreen = () => {
    const canvas = document.createElement('canvas')
    canvas.width = 1280
    canvas.height = 720
    const context = canvas.getContext('2d')
    let x = 0
    window.__paint = window.setInterval(() => {
      context.fillStyle = '#0a736a'
      context.fillRect(0, 0, 1280, 720)
      context.fillStyle = '#f5f8fa'
      context.fillRect((x += 16) % 1280, 200, 120, 120)
    }, 33)
    const stream = canvas.captureStream(30)
    const track = stream.getVideoTracks()[0]
    const settings = track.getSettings.bind(track)
    track.getSettings = () => ({ ...settings(), displaySurface: window.__surface || 'monitor' })
    if (!navigator.mediaDevices) {
      Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: {} })
    }
    Object.defineProperty(navigator.mediaDevices, 'getDisplayMedia', {
      configurable: true,
      value: async () => stream,
    })
  }
  await page.evaluate(fakeScreen)
  await page.click('#host-toggle')
  await page.waitForFunction(() => (window.__hostFrames || 0) > 0)
  const hostOn = await page.evaluate(() => ({
    calls: window.__calls,
    badge: document.querySelector('#mode-badge').textContent,
    label: document.querySelector('#host-toggle').textContent,
    mode: document.querySelector('#host-toggle').dataset.mode,
  }))
  const start = hostOn.calls.find((call) => call[0] === 'host-start')
  assert(start && start[1].h264 === true, `H.264 host expected: ${JSON.stringify(start)}`)
  assert.deepEqual([start[1].width, start[1].height, start[1].captureWidth, start[1].captureHeight], [1280, 720, 1280, 720])
  assert.equal(start[1].confirm, true, 'confirmation is on by default')
  assert(hostOn.badge.includes('被控中'))
  assert.equal(hostOn.label, '停止被控')
  assert.equal(hostOn.mode, 'h264')
  assert.match(await page.textContent('#host-help'), /每次连入都需本机确认/)
  assert.match(await page.textContent('#fact-scope'), /DISPLAY1/)
  assert.equal(await page.isDisabled('#host-confirm'), true, 'setting locked while hosting')
  assert.equal(await page.evaluate(() => window.__video.length), 0, 'no video before a viewer attaches')

  // Viewer attaches, not yet approved: dialog + placeholder IDR only.
  await page.evaluate(() => window.__emit({ type: 'start', watching: true, allowed: false }))
  await page.locator('#confirm:not([hidden])').waitFor()
  assert.match(await page.textContent('#mode-badge'), /等待确认/)
  await page.waitForFunction(() => window.__video.length >= 1)
  await page.waitForTimeout(600)
  const pending = await page.evaluate(() => window.__video)
  for (const n of [7, 8, 5]) assert(pending[0].includes(n), `placeholder must be an IDR with SPS/PPS: ${pending[0]}`)
  assert(pending.length <= 3, `no live screen before approval (${pending.length} units)`)
  assert(pending.every((types) => types.includes(5)), 'only placeholder keyframes before approval')

  // Approve: live stream with delta frames.
  await page.click('#confirm-allow')
  await page.locator('#confirm').waitFor({ state: 'hidden' })
  await page.waitForFunction(() => window.__calls.some((c) => c[0] === 'host-allow' && c[1] === true))
  await page.waitForFunction((n) => window.__video.length >= n + 10, pending.length, { timeout: 8000 })
  const video = await page.evaluate(() => window.__video)
  assert(video.slice(pending.length).some((types) => types.includes(1)), 'delta frames expected after approval')
  assert.match(await page.textContent('#mode-badge'), /正在被控制/)

  // Keyframe request: a new IDR arrives promptly.
  const before = video.length
  await page.evaluate(() => window.__emit({ type: 'keyframe', watching: true, allowed: true }))
  await page.waitForFunction((n) => window.__video.slice(n).some((t) => t.includes(5)), before)

  // Quality: long edge 640 → 640×360 meta, encoding continues.
  await page.evaluate(() => window.__emit({ type: 'quality', level: 'low', max: 640, watching: true, allowed: true }))
  await page.waitForFunction(() => window.__calls.some((c) => c[0] === 'host-meta' && c[1] === 640 && c[2] === 360))
  const afterQuality = await page.evaluate(() => window.__video.length)
  await page.waitForFunction((n) => window.__video.slice(n).some((t) => t.includes(5)), afterQuality)

  // Thumbnail request.
  const snaps = await page.evaluate(() => window.__hostFrames)
  await page.evaluate(() => window.__emit({ type: 'snapshot', watching: true, allowed: true }))
  await page.waitForFunction((n) => window.__hostFrames > n, snaps)

  // Last viewer leaves: encoding stops.
  await page.evaluate(() => window.__emit({ type: 'stop', watching: false, allowed: false }))
  await page.waitForTimeout(300)
  const stopped = await page.evaluate(() => window.__video.length)
  await page.waitForTimeout(400)
  assert.equal(await page.evaluate(() => window.__video.length), stopped, 'no encoding without viewers')
  assert.match(await page.textContent('#mode-badge'), /被控中/)

  // A new session asks again; denying keeps the placeholder.
  await page.evaluate(() => window.__emit({ type: 'start', watching: true, allowed: false }))
  await page.locator('#confirm:not([hidden])').waitFor()
  await page.click('#confirm-deny')
  await page.waitForFunction(() => window.__calls.some((c) => c[0] === 'host-allow' && c[1] === false))
  assert.match(await page.textContent('#mode-badge'), /已拒绝/)
  const denied = await page.evaluate(() => window.__video.length)
  await page.waitForTimeout(700)
  assert((await page.evaluate(() => window.__video.length)) - denied <= 2, 'denied session must not stream the screen')
  await page.evaluate(() => window.__emit({ type: 'stop', watching: false, allowed: false }))

  // Relay connection lost: keep sharing, re-register with the same request.
  const starts = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-start').length)
  const stopCalls = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-stop').length)
  await page.evaluate(() => window.__emit({ type: 'closed', error: '被控连接已断开: test' }))
  await page.waitForFunction(() => /重连中/.test(document.querySelector('#mode-badge').textContent))
  assert.match(await page.textContent('#host-help'), /重连/)
  await page.waitForFunction((n) => window.__calls.filter((c) => c[0] === 'host-start').length > n, starts, { timeout: 4000 })
  await page.waitForFunction(() => document.querySelector('#mode-badge').textContent === '控制端 · 被控中')
  const again = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-start').at(-1)[1])
  assert.deepEqual(again, start[1], 'reconnect reuses the original request')
  assert.match(await page.textContent('#message'), /已重新连接/)
  assert.equal(await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-stop').length), stopCalls)

  // Registration refused while reconnecting: give up and reset.
  await page.evaluate(() => { window.__startFailure = 'PadRelay 拒绝被控注册: test' })
  await page.evaluate(() => window.__emit({ type: 'closed', error: '被控连接已断开: test' }))
  await page.waitForFunction(() => document.querySelector('#host-toggle').textContent === '允许被控', null, { timeout: 4000 })
  assert.match(await page.textContent('#message'), /无法重新连接/)
  assert.equal(await page.isDisabled('#host-confirm'), false)
  await page.evaluate(() => { window.__startFailure = '' })

  // Without WebCodecs: JPEG snapshot mode, periodic frames, explicit stop.
  await page.evaluate(() => {
    window.clearInterval(window.__paint)
    window.__SavedVideoEncoder = window.VideoEncoder
    window.__SavedVideoFrame = window.VideoFrame
    window.VideoEncoder = undefined
  })
  await page.evaluate(fakeScreen)
  await page.uncheck('#host-confirm') // unattended
  const jpegBase = await page.evaluate(() => window.__hostFrames)
  await page.click('#host-toggle')
  await page.waitForFunction((n) => window.__hostFrames >= n + 3, jpegBase, { timeout: 5000 })
  const jpegStart = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-start').at(-1))
  assert.equal(jpegStart[1].h264, false, 'fallback must register without H.264')
  assert.equal(jpegStart[1].confirm, false, 'unattended request')
  assert.equal(await page.evaluate(() => document.querySelector('#host-toggle').dataset.mode), 'jpeg')
  await page.evaluate(() => window.__emit({ type: 'start', watching: true, allowed: true }))
  await page.waitForTimeout(150)
  assert.equal(await page.isVisible('#confirm'), false, 'unattended sessions do not ask')
  assert.match(await page.textContent('#mode-badge'), /正在被控制/)
  assert.equal(await page.evaluate(() => localStorage.getItem('tapskip.host.confirm')), 'off')
  await page.click('#host-toggle')
  await page.waitForTimeout(120)
  const hostOff = await page.evaluate(() => ({
    calls: window.__calls,
    badge: document.querySelector('#mode-badge').textContent,
    label: document.querySelector('#host-toggle').textContent,
  }))
  assert(hostOff.calls.some((call) => call[0] === 'host-stop'))
  assert.equal(hostOff.badge, '控制端')
  assert.equal(hostOff.label, '允许被控')
  await page.evaluate(() => window.clearInterval(window.__paint))
  // 1) Native Single-Application Mode (单个应用): direct app list & Win32 frame
  // stream WITHOUT getDisplayMedia!
  await page.evaluate(() => {
    window.VideoEncoder = window.__SavedVideoEncoder
    window.VideoFrame = window.__SavedVideoFrame
    Object.defineProperty(navigator.mediaDevices, 'getDisplayMedia', {
      configurable: true,
      value: async () => { throw new Error('single-app mode must NOT call getDisplayMedia') },
    })
  })
  await page.click('#share-window')
  await page.locator('#app-picker:not([hidden])').waitFor()
  assert.match(await page.textContent('#share-help'), /选择一个运行中的程序/)
  await page.waitForFunction(() => document.querySelectorAll('#app-list li').length === 2)
  assert.match(await page.locator('#app-list li').nth(1).textContent(), /记事本.*notepad\.exe.*1000 × 640.*已最小化/)
  await page.locator('#app-list li').nth(1).click()
  await page.click('#app-refresh')
  await page.waitForFunction(() => document.querySelectorAll('#app-list li')[1]?.getAttribute('aria-selected') === 'true')

  winFrameState.status = 200
  winFrameState.rawWidth = 1000
  winFrameState.rawHeight = 640
  winFrameState.requests.length = 0
  await page.evaluate(() => { window.__video = [] })

  await page.click('#host-toggle')
  await page.waitForFunction(() => document.querySelector('#host-toggle').textContent === '停止被控')
  const appStart = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-start').at(-1)[1])
  assert.equal(appStart.window, 8194, 'request carries directly selected app handle')
  assert.equal(appStart.h264, true, 'single-app mode uses H.264 WebCodecs when available')
  assert.deepEqual([appStart.width, appStart.height], [1000, 640])
  assert(await page.evaluate(() => window.__calls.some((c) => c[0] === 'prepare-window' && c[1] === 8194)))
  assert.match(await page.textContent('#fact-scope'), /记事本/)
  assert.equal(await page.isDisabled('#share-screen'), true, 'scope locked while hosting')
  assert.equal(await page.isDisabled('#app-refresh'), true, 'app refresh locked while hosting')

  // Unattended viewer attaches: live H.264 stream from /__tapskip/window-frame!
  await page.evaluate(() => window.__emit({ type: 'start', watching: true, allowed: true }))
  await page.waitForFunction(() => window.__video.length >= 8, null, { timeout: 8000 })
  const appVideo = await page.evaluate(() => window.__video)
  for (const n of [7, 8, 5]) assert(appVideo[0].includes(n), `single-app stream must begin with SPS/PPS/IDR: ${appVideo[0]}`)
  assert(appVideo.some((types) => types.includes(1)), 'single-app stream must emit H.264 delta frames')
  assert(winFrameState.requests.length >= 8, 'frames fetched from /__tapskip/window-frame')

  // Target application resizes on Windows (1000×640 -> 840×520): PadRelayHostMeta + new IDR!
  const beforeResizeLen = await page.evaluate(() => window.__video.length)
  winFrameState.rawWidth = 840
  winFrameState.rawHeight = 520
  await page.waitForFunction(() => window.__calls.some((c) => c[0] === 'host-meta' && c[1] === 840 && c[2] === 520))
  await page.waitForFunction((n) => window.__video.slice(n).some((t) => t.includes(5)), beforeResizeLen)

  // Target application temporarily minimized (204) -> sends minimized card, then restored (200) -> resumes!
  const beforeMinLen = await page.evaluate(() => window.__video.length)
  winFrameState.status = 204
  await page.waitForFunction((n) => window.__video.slice(n).some((t) => t.includes(5)), beforeMinLen)
  const afterMinLen = await page.evaluate(() => window.__video.length)
  winFrameState.status = 200
  await page.waitForFunction((n) => window.__video.length >= n + 4, afterMinLen, { timeout: 6000 })

  // Target application closed by user (410) -> auto-stops hosting and notifies user!
  winFrameState.status = 410
  await page.waitForFunction(() => document.querySelector('#host-toggle').textContent === '允许被控', null, { timeout: 5000 })
  assert.match(await page.textContent('#message'), /窗口已关闭/)

  // 2) Native Single-Application Mode pure-Canvas JPEG fallback (no VideoEncoder & no VideoFrame).
  winFrameState.status = 200
  winFrameState.rawWidth = 800
  winFrameState.rawHeight = 600
  await page.evaluate(() => {
    window.VideoEncoder = undefined
    window.VideoFrame = undefined
  })
  const appJpegBase = await page.evaluate(() => window.__hostFrames || 0)
  await page.click('#host-toggle')
  await page.waitForFunction((n) => (window.__hostFrames || 0) >= n + 2, appJpegBase, { timeout: 5000 })
  assert.equal(await page.evaluate(() => document.querySelector('#host-toggle').dataset.mode), 'jpeg')
  winFrameState.status = 410
  await page.waitForFunction(() => document.querySelector('#host-toggle').textContent === '允许被控', null, { timeout: 5000 })
  await page.evaluate(() => {
    window.VideoEncoder = window.__SavedVideoEncoder
    window.VideoFrame = window.__SavedVideoFrame
  })

  // 3) Screen mode fallback: if the user chooses a window inside the system
  // screen-share dialog, MatchSharedWindow / #window-picker still confines input;
  // browser tabs are rejected.
  await page.click('#share-screen')
  assert.equal(await page.isVisible('#app-picker'), false)
  await page.evaluate(() => { window.clearInterval(window.__paint); window.__surface = 'window' })
  await page.evaluate(fakeScreen)
  await page.click('#host-toggle')
  await page.locator('#window-picker:not([hidden])').waitFor()
  assert.equal(await page.locator('#window-list li').count(), 2)
  assert.equal(await page.isDisabled('#picker-ok'), true)
  await page.locator('#window-list li').nth(1).click()
  await page.click('#picker-ok')
  await page.waitForFunction(() => document.querySelector('#host-toggle').textContent === '停止被控')
  const windowStart = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-start').at(-1)[1])
  assert.equal(windowStart.window, 8194, 'request carries the chosen window handle')
  const matchCall = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'match-window').at(-1))
  assert.deepEqual(matchCall.slice(2), [1280, 720])
  assert.match(await page.textContent('#fact-scope'), /记事本/)
  await page.click('#host-toggle')
  await page.waitForFunction(() => document.querySelector('#host-toggle').textContent === '允许被控')

  // Cancelling the window picker aborts without registering.
  const startsBefore = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-start').length)
  await page.evaluate(() => window.clearInterval(window.__paint))
  await page.evaluate(fakeScreen)
  await page.click('#host-toggle')
  await page.locator('#window-picker:not([hidden])').waitFor()
  await page.click('#picker-cancel')
  await page.waitForFunction(() => /已取消/.test(document.querySelector('#message').textContent))
  assert.equal(await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-start').length), startsBefore)
  assert.equal(await page.textContent('#host-toggle'), '允许被控')

  // A browser tab cannot be mapped to the desktop.
  await page.evaluate(() => { window.clearInterval(window.__paint); window.__surface = 'browser' })
  await page.evaluate(fakeScreen)
  await page.click('#host-toggle')
  await page.waitForFunction(() => /标签页/.test(document.querySelector('#message').textContent))
  assert.equal(await page.textContent('#host-toggle'), '允许被控')
  await page.evaluate(() => { window.clearInterval(window.__paint); window.__surface = 'monitor' })

  // Search and online filter.
  await page.fill('#search', 'pc-01')
  assert.equal(await page.locator('.device').count(), 1)
  await page.fill('#search', '')
  await page.click('#filter-online')
  assert.equal(await page.locator('.device.offline').count(), 0, 'offline devices hidden')
  await page.click('#filter-all')
  assert.equal(await page.locator('.device').count(), 4)
  assert.equal(await page.getAttribute('.device[data-device="pc-01"]', 'data-kind'), 'pc')
  assert.equal(await page.getAttribute('.device[data-device="phone-01"]', 'data-kind'), 'phone')

  const calls = await page.evaluate(() => window.__calls)
  assert(calls.some((call) => call[0] === 'login' && call[1] === 'https://relay.example.test' &&
    call[2] === 'alice' && call[3] === 'secret'))
  assert(calls.some((call) => call[0] === 'devices'))
  assert(calls.some((call) => call[0] === 'console' && call[1] === 'phone-01'))
  assert(calls.some((call) => call[0] === 'console' && call[1] === 'pc-01' && call[2] === true))
  await page.click('#logout')
  await page.locator('#login-view:not([hidden])').waitFor()
  assert.equal(await page.isVisible('#logout'), false)
  const remembered = await page.evaluate(() => ({
    server: localStorage.getItem('tapskip.padrelay.server'),
    username: localStorage.getItem('tapskip.padrelay.username'),
  }))
  assert.deepEqual(remembered, { server: 'https://relay.example.test', username: 'alice' })
  await page.reload()
  assert.equal(await page.inputValue('#server'), 'https://relay.example.test')
  assert.equal(await page.inputValue('#username'), 'alice')
  assert.deepEqual(errors, [])
  console.log(
    'PASS desktop UI: login, devices (本机 marked), console, H.264 host with per-session confirm (placeholder/allow/deny), keyframe/quality/snapshot/stop, reconnect + give-up, JPEG unattended fallback, single-window mode (picker/cancel/tab rejected), search/filter, logout (stubbed bindings)',
  )
} finally {
  await browser.close()
  await new Promise((resolve) => consoleServer.close(resolve))
}
