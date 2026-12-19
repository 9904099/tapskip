import { strict as assert } from 'node:assert'
import { createServer } from 'node:http'
import { chromium } from 'playwright-core'

// Desktop UI (cmd/desktop/ui) with fake Wails bindings. The fake console
// endpoint proves that the old PadRelay console is opened inside the PC window.
const consoleRequests = []
const consoleServer = createServer((req, res) => {
  consoleRequests.push(req.url)
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' })
  res.end('<!doctype html><title>console</title><body>console fixture</body>')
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
    ]
    const view = () => ({ username: 'alice', server: 'https://relay.example.test', devices: window.__devices })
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
          PadRelayHostStart: async (width, height, h264) => {
            window.__calls.push(['host-start', width, height, h264])
            return { id: 'pc-test', name: '测试PC', width, height, h264 }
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
  const entry = new URL('../cmd/desktop/ui/index.html', import.meta.url).href
  await page.goto(entry)
  await page.fill('#server', 'https://relay.example.test')
  await page.fill('#username', 'alice')
  await page.fill('#password', 'secret')
  await page.click('#login-button')
  await page.locator('#devices-view:not([hidden])').waitFor()
  assert.equal(await page.locator('.device').count(), 3)
  const controlButtons = page.locator('.device button')
  assert.equal(await controlButtons.nth(0).isDisabled(), false)
  assert.equal(await controlButtons.nth(1).isDisabled(), true)
  assert.match(await page.textContent('#who'), /alice/)
  await controlButtons.nth(0).click()
  await page.locator('#console-view:not([hidden])').waitFor()
  await page.waitForFunction(() => document.querySelector('#console').src.includes('device=phone-01'))
  await page.waitForTimeout(150)
  assert(consoleRequests.some((url) => url.includes('/console?device=phone-01')), consoleRequests.join(','))
  await page.click('#back')
  await page.locator('#devices-view:not([hidden])').waitFor()
  assert.equal(await page.getAttribute('#console', 'src'), 'about:blank')
  await page.click('#refresh')
  await page.waitForTimeout(80)
  await controlButtons.nth(2).click()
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
  assert(start && start[3] === true, `H.264 host expected: ${JSON.stringify(start)}`)
  assert.deepEqual(start.slice(1, 3), [1280, 720])
  assert(hostOn.badge.includes('被控中'))
  assert.equal(hostOn.label, '停止被控')
  assert.equal(hostOn.mode, 'h264')
  assert.equal(await page.evaluate(() => window.__video.length), 0, 'no video before a viewer attaches')

  // Viewer attaches: an IDR with SPS/PPS first, then a continuing stream.
  await page.evaluate(() => window.__emit({ type: 'start', watching: true }))
  await page.waitForFunction(() => window.__video.length >= 10, null, { timeout: 8000 })
  const video = await page.evaluate(() => window.__video)
  for (const n of [7, 8, 5]) assert(video[0].includes(n), `first unit must carry SPS/PPS/IDR: ${video[0]}`)
  assert(video.some((types) => types.includes(1)), 'delta frames expected')
  assert.match(await page.textContent('#mode-badge'), /正在被控制/)

  // Keyframe request: a new IDR arrives promptly.
  const before = video.length
  await page.evaluate(() => window.__emit({ type: 'keyframe', watching: true }))
  await page.waitForFunction((n) => window.__video.slice(n).some((t) => t.includes(5)), before)

  // Quality: long edge 640 → 640×360 meta, encoding continues.
  await page.evaluate(() => window.__emit({ type: 'quality', level: 'low', max: 640, watching: true }))
  await page.waitForFunction(() => window.__calls.some((c) => c[0] === 'host-meta' && c[1] === 640 && c[2] === 360))
  const afterQuality = await page.evaluate(() => window.__video.length)
  await page.waitForFunction((n) => window.__video.slice(n).some((t) => t.includes(5)), afterQuality)

  // Thumbnail request.
  const snaps = await page.evaluate(() => window.__hostFrames)
  await page.evaluate(() => window.__emit({ type: 'snapshot', watching: true }))
  await page.waitForFunction((n) => window.__hostFrames > n, snaps)

  // Last viewer leaves: encoding stops.
  await page.evaluate(() => window.__emit({ type: 'stop', watching: false }))
  await page.waitForTimeout(300)
  const stopped = await page.evaluate(() => window.__video.length)
  await page.waitForTimeout(400)
  assert.equal(await page.evaluate(() => window.__video.length), stopped, 'no encoding without viewers')
  assert.match(await page.textContent('#mode-badge'), /被控中/)

  // Relay connection lost: UI resets without calling HostStop again.
  const stopCalls = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-stop').length)
  await page.evaluate(() => window.__emit({ type: 'closed', error: '被控连接已断开: test' }))
  await page.waitForFunction(() => document.querySelector('#host-toggle').textContent === '允许被控')
  assert.match(await page.textContent('#message'), /被控连接已断开/)
  assert.equal(await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-stop').length), stopCalls)

  // Without WebCodecs: JPEG snapshot mode, periodic frames, explicit stop.
  await page.evaluate(() => {
    window.clearInterval(window.__paint)
    window.VideoEncoder = undefined
  })
  await page.evaluate(fakeScreen)
  const jpegBase = await page.evaluate(() => window.__hostFrames)
  await page.click('#host-toggle')
  await page.waitForFunction((n) => window.__hostFrames >= n + 3, jpegBase, { timeout: 5000 })
  const jpegStart = await page.evaluate(() => window.__calls.filter((c) => c[0] === 'host-start').at(-1))
  assert.equal(jpegStart[3], false, 'fallback must register without H.264')
  assert.equal(await page.evaluate(() => document.querySelector('#host-toggle').dataset.mode), 'jpeg')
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
    'PASS desktop UI: login, devices, console, H.264 host (start/IDR/keyframe/quality/snapshot/stop/closed), JPEG fallback, logout (stubbed bindings)',
  )
} finally {
  await browser.close()
  await new Promise((resolve) => consoleServer.close(resolve))
}
