// End-to-end playback: the real desktop UI encoder (cmd/desktop/ui) publishes
// H.264 through an unmodified PadRelay relay, and PadRelay's own web console
// (JMuxer / MSE) must actually play it. The Go host is emulated in the page by
// bridging the Wails bindings to the relay's /ws/device channel; the Go side
// of that channel is covered separately by compat-padrelay.mjs.
import { strict as assert } from 'node:assert'
import { spawn, spawnSync } from 'node:child_process'
import { cp, mkdir, mkdtemp, readFile, rm } from 'node:fs/promises'
import { createServer as createHttpServer } from 'node:http'
import { createServer } from 'node:net'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const root = fileURLToPath(new URL('../', import.meta.url))
const oldSrc = process.env.PADRELAY_SERVER || fileURLToPath(new URL('../../padrelay/server', import.meta.url))
await mkdir(root + 'build', { recursive: true })
const work = await mkdtemp(root + 'build/console-playback-')
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
const freePort = () => new Promise((resolve, reject) => {
  const server = createServer()
  server.once('error', reject)
  server.listen(0, '127.0.0.1', () => {
    const { port } = server.address()
    server.close(() => resolve(port))
  })
})

let relay, browser, uiServer
try {
  await cp(oldSrc, work + '/old', { recursive: true })
  const build = spawnSync('go', ['build', '-o', 'server', '.'], {
    cwd: work + '/old', encoding: 'utf8', env: { ...process.env, GOTOOLCHAIN: 'local' },
  })
  assert.equal(build.status, 0, `relay build failed: ${build.stderr || build.stdout}`)
  const port = await freePort()
  const base = `http://127.0.0.1:${port}`
  relay = spawn(work + '/old/server', [], {
    cwd: work + '/old',
    env: {
      ...process.env,
      PADRELAY_ADDR: `127.0.0.1:${port}`,
      PADRELAY_ACCOUNTS: work + '/accounts.json',
      PADRELAY_WEB_DIR: work + '/old/web',
      PADRELAY_SECRET: 'console-playback-test',
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  let relayLog = ''
  relay.stdout.on('data', (c) => { relayLog += c })
  relay.stderr.on('data', (c) => { relayLog += c })
  for (let i = 0; ; i++) {
    try { if ((await fetch(base + '/health')).ok) break } catch {}
    if (i > 80) throw Error('relay did not start')
    await sleep(100)
  }
  const acct = { username: 'playback', password: 'playback-test-only' }
  assert.equal((await fetch(base + '/api/register', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(acct),
  })).status, 200)
  const login = await (await fetch(base + '/api/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(acct),
  })).json()
  assert(login.session, 'login session')

  // Serve the UI over loopback HTTP so the page and the relay are both
  // loopback origins (no file:// special cases).
  const uiDir = root + 'cmd/desktop/ui/'
  const types = { '.html': 'text/html; charset=utf-8', '.js': 'text/javascript', '.css': 'text/css' }
  uiServer = createHttpServer(async (req, res) => {
    const name = new URL(req.url, 'http://x').pathname.replace(/^\/+/, '') || 'index.html'
    if (!/^[a-z.-]+$/.test(name)) return res.writeHead(404).end()
    try {
      const body = await readFile(uiDir + name)
      res.writeHead(200, { 'Content-Type': types[name.slice(name.lastIndexOf('.'))] || 'application/octet-stream' })
      res.end(body)
    } catch {
      res.writeHead(404).end()
    }
  })
  await new Promise((resolve) => uiServer.listen(0, '127.0.0.1', resolve))
  const uiBase = `http://127.0.0.1:${uiServer.address().port}`

  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
  const errors = []

  // ---- host: the real UI, bindings bridged to /ws/device
  // The UI's CSP forbids page-side sockets (in the app Go owns the channel);
  // only this emulated bridge needs to bypass it.
  const host = await (await browser.newContext({ bypassCSP: true })).newPage()
  host.on('pageerror', (e) => errors.push('host: ' + e.message))
  await host.addInitScript(({ wsBase, session }) => {
    window.__listeners = []
    window.__sent = 0
    window.runtime = { EventsOn(_n, cb) { window.__listeners.push(cb); return () => {} } }
    const emit = (signal) => window.__listeners.forEach((cb) => cb(signal))
    let ws = null
    const ok = async () => {}
    window.go = { main: { Desktop: {
      PadRelayLogin: async () => ({ username: 'playback', server: 'relay', devices: [] }),
      PadRelayDevices: async () => ({ username: 'playback', server: 'relay', devices: [] }),
      PadRelayConsole: async () => 'about:blank',
      PadRelayLogout: ok,
      PadRelayHostAllow: async () => {},
      PadRelayHostStart: ({ width, height, h264, confirm }) => new Promise((resolve, reject) => {
        ws = new WebSocket(`${wsBase}/ws/device?s=${encodeURIComponent(session)}`)
        ws.binaryType = 'arraybuffer'
        ws.onopen = () => ws.send(JSON.stringify({
          t: 'register', id: 'pc-playback', name: 'Playback PC', width, height, rooted: false,
          caps: h264 ? ['h264', 'h264-au', 'touch', 'snapshot'] : ['touch', 'snapshot'],
        }))
        ws.onerror = () => reject(new Error('device ws error'))
        ws.onmessage = (event) => {
          const m = JSON.parse(event.data)
          if (m.t === 'registered') resolve({ id: 'pc-playback', name: 'Playback PC', width, height, h264, confirm, monitor: 'test', monitorExact: true })
          else if (m.t === 'error') reject(new Error(m.msg))
          else if (m.t === 'start') { emit({ type: 'start', watching: true, allowed: !confirm }); emit({ type: 'keyframe', watching: true }) }
          else if (m.t === 'stop') emit({ type: 'stop', watching: false })
          else if (m.t === 'keyframe') emit({ type: 'keyframe', watching: true })
          else if (m.t === 'quality') emit({ type: 'quality', level: m.level || 'mid', max: m.max || 0, watching: true })
          else if (m.t === 'cmd' && m.c === 'snapshot') emit({ type: 'snapshot', watching: true })
        }
      }),
      PadRelayHostVideo: async (data) => {
        const bin = atob(data)
        const bytes = new Uint8Array(bin.length)
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
        ws.send(bytes)
        window.__sent++
      },
      PadRelayHostSnapshot: async (jpg) => ws.send(JSON.stringify({ t: 'snapshot', jpg })),
      PadRelayHostMeta: async (width, height) => ws.send(JSON.stringify({ t: 'meta', width, height })),
      PadRelayHostStop: async () => ws && ws.close(),
    } } }
  }, { wsBase: base.replace('http', 'ws'), session: login.session })
  await host.goto(uiBase + '/index.html')
  await host.fill('#server', base)
  await host.fill('#username', acct.username)
  await host.fill('#password', acct.password)
  await host.click('#login-button')
  await host.locator('#devices-view:not([hidden])').waitFor()
  await host.evaluate(() => {
    const canvas = document.createElement('canvas')
    canvas.width = 1280
    canvas.height = 720
    const g = canvas.getContext('2d')
    let x = 0
    setInterval(() => {
      g.fillStyle = 'rgb(220,40,40)'
      g.fillRect(0, 0, 1280, 720)
      g.fillStyle = '#fff'
      g.fillRect((x += 12) % 1200, 300, 80, 80)
    }, 33)
    const stream = canvas.captureStream(30)
    if (!navigator.mediaDevices) Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: {} })
    Object.defineProperty(navigator.mediaDevices, 'getDisplayMedia', { configurable: true, value: async () => stream })
  })
  await host.click('#host-toggle')
  await host.waitForFunction(() => document.querySelector('#host-toggle').dataset.mode === 'h264', null, { timeout: 10000 })
    .catch(async (error) => {
      throw new Error(`host did not start: ${await host.textContent('#message')} ${errors.join(';')} ${error.message}`)
    })

  // ---- controller: PadRelay's own console
  const viewer = await browser.newPage()
  viewer.on('pageerror', (e) => errors.push('console: ' + e.message))
  await viewer.goto(`${base}/console?s=${encodeURIComponent(login.session)}&device=pc-playback`)
  const picture = () => viewer.evaluate(() => {
    const v = document.getElementById('player')
    const c = document.createElement('canvas')
    c.width = 32
    c.height = 18
    const g = c.getContext('2d')
    g.drawImage(v, 0, 0, 32, 18)
    const [r, gr, b] = g.getImageData(2, 2, 1, 1).data
    return { width: v.videoWidth, height: v.videoHeight, time: v.currentTime, r, g: gr, b }
  })
  // Before local approval the console shows the placeholder card, not the screen.
  await host.locator('#confirm:not([hidden])').waitFor({ timeout: 10000 })
  await viewer.waitForFunction(() => document.getElementById('player')?.videoWidth > 0, null, { timeout: 15000 })
  await sleep(500)
  const waiting = await picture()
  assert(waiting.r < 80 && waiting.g < 90, `placeholder expected before approval: ${JSON.stringify(waiting)}`)

  await host.click('#confirm-allow')
  await viewer.waitForFunction(() => {
    const v = document.getElementById('player')
    return v && v.videoWidth > 0 && v.currentTime > 0.5
  }, null, { timeout: 15000 })
  const t1 = await viewer.evaluate(() => document.getElementById('player').currentTime)
  await sleep(1500)
  const played = await picture()
  assert(played.time > t1 + 0.8, `console video must keep playing: ${t1} -> ${played.time}`)
  assert(played.width >= 640 && played.width % 2 === 0, `decoded width ${played.width}`)
  assert(played.r > 150 && played.g < 100 && played.b < 100, `decoded picture should be red: ${JSON.stringify(played)}`)

  // Leaving the console stops encoding on the host (relay sends stop).
  await viewer.close()
  await host.waitForFunction(() => !/正在被控制/.test(document.querySelector('#mode-badge').textContent), null, { timeout: 8000 })
  const sentAtStop = await host.evaluate(() => window.__sent)
  await sleep(800)
  assert.equal(await host.evaluate(() => window.__sent), sentAtStop, 'host must stop sending after the last viewer leaves')
  assert.deepEqual(errors, [], `${errors.join('\n')}\n${relayLog.slice(-800)}`)
  console.log(`PASS console playback: placeholder until local approval, then UI H.264 → unmodified PadRelay → PadRelay console (${played.width}x${played.height}, playing, red), stop on detach`)
} finally {
  await browser?.close()
  uiServer?.close()
  if (relay && relay.exitCode === null) relay.kill('SIGTERM')
  await sleep(200)
  await rm(work, { recursive: true, force: true })
}
