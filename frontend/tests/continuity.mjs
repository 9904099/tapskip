// Run with two independent desktop browser processes. Use only application
// whiteboards, with a dedicated temporary local relay and no desktop access.
import { chromium } from 'playwright-core'
import { strict as assert } from 'node:assert'
import { spawn } from 'node:child_process'
import { randomBytes, createHash } from 'node:crypto'
import { once } from 'node:events'
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { createInterface } from 'node:readline'

const root = fileURLToPath(new URL('../../', import.meta.url))
const work = root + 'build/live/'
const binary = root + 'out/v2/TapSkip-Hub-linux-x64'
await mkdir(work, { recursive: true })
const data = await mkdtemp(work + 'continuous-')
const report = {
  environment:
    'Two Chromium desktop processes, local Go relay, 1080p whiteboard, pointer event to verified canvas pixel',
  hubSha256: createHash('sha256')
    .update(await readFile(binary))
    .digest('hex'),
  groups: [],
}
const hub = spawn(binary, ['-listen', '127.0.0.1:0', '-signup', '-data', data], {
  stdio: ['ignore', 'pipe', 'inherit'],
})
const exit = once(hub, 'exit')
const clients = [],
  browsers = [],
  errors = []
const password = randomBytes(18).toString('hex')
const id = (p, key) => p.getByTestId(key)
const phase = (p, name) => p.locator(`[data-phase="${name}"]`).waitFor()

function instrumentation() {
  const meter = (window.liveStats = { frames: 0, bytes: 0, inputs: [] })
  window.WebSocket = class extends WebSocket {
    send(data) {
      if (typeof data !== 'string') {
        meter.frames++
        meter.bytes += data.byteLength
      }
      return super.send(data)
    }
  }
  document.addEventListener(
    'pointerdown',
    (e) => {
      if (e.target.dataset.testid !== 'picture') return
      const box = e.target.getBoundingClientRect()
      meter.sample = {
        t: performance.now(),
        x: ((e.clientX - box.left) * e.target.width) / box.width,
        y: ((e.clientY - box.top) * e.target.height) / box.height,
      }
    },
    true,
  )
  const draw = CanvasRenderingContext2D.prototype.drawImage
  CanvasRenderingContext2D.prototype.drawImage = function (...args) {
    draw.apply(this, args)
    const sample = meter.sample
    if (!sample || this.canvas.dataset.testid !== 'picture') return
    const end = performance.now()
    const [r, g, b] = this.getImageData(sample.x, sample.y, 1, 1).data
    if (r > 160 && g < 150 && b < 130) {
      meter.inputs.push(+(end - sample.t).toFixed(2))
      meter.sample = null
    }
  }
}
try {
  const [line] = await Promise.race([
    once(createInterface({ input: hub.stdout }), 'line'),
    exit.then(() => {
      throw Error('hub startup failed')
    }),
  ])
  assert.match(line, /^TAPSKIP_URL=http:\/\/127\.0\.0\.1:\d+$/)
  for (const name of ['A', 'B']) {
    const browser = await chromium.launch({
      executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium',
    })
    browsers.push(browser)
    const p = await browser.newPage({ viewport: { width: 1280, height: 920 } })
    p.on('pageerror', (e) => errors.push(e.message))
    p.setDefaultTimeout(8000)
    await p.addInitScript(instrumentation)
    await p.goto(line.split('=')[1])
    if (!clients.length) await id(p, 'register').click()
    await id(p, 'user').fill('桌面回归')
    await id(p, 'pass').fill(password)
    await id(p, 'name').fill('电脑 ' + name)
    await id(p, 'submit').click()
    await id(p, 'toggle').click()
    clients.push(p)
  }
  for (const [host, viewer] of [clients, [...clients].reverse()]) {
    await id(viewer, 'request').click()
    await phase(host, 'pending')
    await id(host, 'board').click()
    await id(viewer, 'ask').click()
    await id(host, 'grant').click()
    await phase(viewer, 'control')
    const c = id(viewer, 'picture'),
      box = await c.boundingBox()
    for (let i = 0; i < 30; i++) {
      await c.click({
        position: { x: (box.width * ((i % 6) + 1)) / 7, y: (box.height * (Math.floor(i / 6) + 1)) / 6 },
      })
      await viewer.waitForFunction((n) => window.liveStats.inputs.length === n, i + 1)
    }
    await id(host, 'revoke').click()
    await phase(viewer, 'view')
    await id(viewer, 'stop').click()
    await Promise.all(clients.map((p) => phase(p, 'ended')))
    const times = await viewer.evaluate(() => window.liveStats.inputs)
    const sorted = [...times].sort((a, b) => a - b)
    const stats = await host.evaluate(() => ({
      frames: window.liveStats.frames,
      bytes: window.liveStats.bytes,
    }))
    assert(stats.frames > 0 && stats.bytes > 0)
    const sample = {
      direction: host === clients[0] ? 'A to B' : 'B to A',
      times,
      p50: sorted[14],
      p95: sorted[28],
      ...stats,
    }
    report.groups.push(sample)
    console.log('PASS', sample.direction, '30 markers; P50 / P95', sample.p50, '/', sample.p95, 'ms')
    for (const p of clients) await id(p, 'home').click()
  }
  const snapshot = () =>
    Promise.all(clients.map((p) => p.evaluate(() => [window.liveStats.frames, window.liveStats.bytes])))
  const begin = await snapshot()
  const stopAt = performance.now()
  await clients[0].waitForTimeout(60000)
  const end = await snapshot()
  assert.deepEqual(end, begin)
  for (const p of clients) {
    await p.locator('[data-status="online"]').waitFor()
    assert.equal(await p.locator('canvas').count(), 0)
  }
  assert.deepEqual(errors, [])
  report.idle = { ms: Math.round(performance.now() - stopAt), before: begin, after: end }
  await writeFile(work + 'continuity.json', JSON.stringify(report, null, 2) + '\n')
  console.log('PASS idle after stop: both still online, no video frames or bytes, 60 seconds')
} finally {
  await Promise.all(browsers.map((b) => b.close()))
  hub.kill('SIGTERM')
  await exit
  await rm(data, { recursive: true, force: true })
}
