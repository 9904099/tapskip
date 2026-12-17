// node tests/measure.mjs [rounds per group, default 30]
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { copyFile, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { createInterface } from 'node:readline'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const rounds = Number(process.argv[2] ?? 30)
assert(Number.isSafeInteger(rounds) && rounds > 0 && rounds <= 1000)
const root = fileURLToPath(new URL('../../', import.meta.url))
const artifacts = root + 'build/live/'
const pass = randomBytes(20).toString('hex')
const groups = ['A-static', 'A-motion', 'B-static', 'B-motion']
const report = {
  started: new Date().toISOString(), rounds,
  environment: 'Chromium loopback WS, fresh pages, player, source and connections per case; two authenticated contexts',
  directions: { A: 'phone viewport views desktop', B: 'desktop views phone viewport' },
  sources: '1920x1080 app board or synthetic 30Hz canvas.captureStream with sample and sequence markers',
  timing: 'Viewer performance.now from incoming session/view to first binary, verified canvas drawImage return, second draw and nested rAF. No physical presentation, selector or LAN measurement.',
  statistics: 'Nearest rank, passing cases only. First draw timeout 16000 ms, P95 target 3000 ms.',
  results: [],
}

// Installed before the app. Observe incoming events in the same renderer clock as drawImage.
function observe({ marker, motion }) {
  const stats = window.measure = { draws: 0, unique: 0, packets: 0 }
  const sequences = new Set()
  const text = new TextDecoder()
  let id, approved, timer
  const elapsed = () => +(performance.now() - approved).toFixed(2)
  const fault = reason => { stats.error ??= reason }
  window.WebSocket = class extends WebSocket {
    constructor(...args) {
      super(...args)
      this.addEventListener('message', ({ data }) => {
        const now = performance.now()
        if (typeof data !== 'string') {
          if (!approved || text.decode(new Uint8Array(data, 0, 16)) !== id) return fault('early or stale packet')
          stats.packetMs ??= +(now - approved).toFixed(2)
          stats.packets++
          return
        }
        const m = JSON.parse(data)
        if (m.type !== 'session' || m.role !== 'viewer') return
        if (m.phase === 'pending') id = m.id
        if (m.phase !== 'view') return
        if (!id || m.id !== id || m.source !== (motion ? 'screen' : 'board')) return fault('unexpected approval')
        approved = now
        stats.approved = true
        timer = setTimeout(() => { if (!stats.draws) stats.timeout = true }, 16000)
      })
    }
  }

  // Compare the board's own six-character session label, allowing H.264 edge noise.
  function boardMatches(ctx) {
    const c = document.createElement('canvas')
    c.width = 160; c.height = 48
    const ref = c.getContext('2d')
    ref.font = '28px monospace'
    ref.fillText('#' + id.slice(-6), 0, 32)
    const expected = ref.getImageData(0, 0, 160, 48).data
    const actual = ctx.getImageData(1720, 56, 160, 48).data
    let pixels = 0, diff = 0
    for (let i = 0; i < expected.length; i += 4) {
      const ink = expected[i + 3] > 127
      if (ink) pixels++
      if (ink !== (actual[i] < 137)) diff++
    }
    return pixels > 100 && diff / pixels < 0.08 && ctx.getImageData(960, 540, 1, 1).data[0] > 210
  }

  const draw = CanvasRenderingContext2D.prototype.drawImage
  CanvasRenderingContext2D.prototype.drawImage = function (...args) {
    draw.apply(this, args)
    if (!id || this.canvas.dataset.testid !== 'picture') return
    const t = elapsed()
    if (!stats.packets || !approved) return fault('image before approval or before packet')
    if (this.canvas.width !== 1920 || this.canvas.height !== 1080) return fault('wrong size')
    if (motion) {
      const strip = this.getImageData(0, 16, 768, 1).data
      let bits = 0
      for (let i = 0; i < 24; i++) if (strip[(32 * i + 16) * 4] > 128) bits |= 1 << i
      if ((bits >>> 8) !== marker) return fault('stale motion marker')
      sequences.add(bits & 255)
      stats.unique = sequences.size
    } else if (!boardMatches(this)) return fault('stale or blank board')
    stats.draws++
    if (stats.draws === 1) {
      clearTimeout(timer)
      stats.drawMs = t
      if (t >= 16000) stats.timeout = true
      requestAnimationFrame(() => requestAnimationFrame(() => {
        if (!this.canvas.isConnected || !this.canvas.getClientRects().length) return fault('hidden picture')
        stats.raf2Ms = elapsed()
      }))
    } else if (stats.draws === 2) stats.secondMs = t
  }

  navigator.mediaDevices.getDisplayMedia = async () => {
    if (!motion) throw new Error('unexpected source')
    const c = document.createElement('canvas')
    c.width = 1920; c.height = 1080
    const ctx = c.getContext('2d')
    const stream = c.captureStream(30)
    const track = window.testTrack = stream.getVideoTracks()[0]
    let seq = 0
    function paint() {
      if (track.readyState === 'ended') return
      ctx.fillStyle = `hsl(${seq * 5} 80% 45%)`
      ctx.fillRect(0, 0, c.width, c.height)
      ctx.fillStyle = '#ffe047'
      ctx.fillRect(seq * 36 % 1680, 340, 240, 400)
      const bits = (marker << 8) | (seq++ & 255)
      for (let i = 0; i < 24; i++) {
        ctx.fillStyle = bits & (1 << i) ? 'white' : 'black'
        ctx.fillRect(i * 32, 0, 32, 32)
      }
      setTimeout(paint, 1000 / 30)
    }
    paint()
    return stream
  }
}

const el = (page, id) => page.getByTestId(id)
let desktop, phone, url
async function join(page, mobile, register) {
  page.setDefaultTimeout(6000)
  const me = page.waitForResponse(r => r.url() === url + '/api/me')
  await page.goto(url)
  if ((await me).status() === 401) {
    if (register) await el(page, 'register').click()
    await el(page, 'user').fill('回环测量')
    await el(page, 'pass').fill(pass)
  } else await el(page, 'user').waitFor({ state: 'detached' })
  await el(page, 'name').fill(mobile ? '手机视口' : '电脑视口')
  await el(page, mobile ? 'type-phone' : 'type-desktop').click()
  await el(page, 'submit').click()
  await page.locator('[data-status=online]').waitFor()
}

async function run(group, round) {
  const result = { group, round, status: 'failure' }
  const motion = group.endsWith('motion')
  const pages = await Promise.all([desktop.newPage(), phone.newPage()])
  const [host, viewer] = group.startsWith('A') ? pages : [...pages].reverse()
  const errors = []
  try {
    for (const p of pages) {
      p.on('pageerror', e => errors.push(e.message))
      await p.addInitScript(observe, { motion, marker: report.results.length + 1 })
    }
    if (!report.results.length) {
      await join(pages[0], false, true)
      await join(pages[1], true, false)
    } else await Promise.all(pages.map((p, i) => join(p, i === 1, false)))
    await el(host, 'toggle').click()
    await el(viewer, 'request').click()
    await Promise.all(pages.map(p => p.locator('.room[data-phase=pending][data-frames="0"]').waitFor()))
    assert(await el(viewer, 'picture').evaluate(c => !c.getClientRects().length && !c.getContext('2d').getImageData(960, 540, 1, 1).data[3]), 'old image before consent')
    await el(host, motion ? 'screen' : 'board').click()
    await viewer.waitForFunction(dynamic => {
      const m = window.measure
      return m.error || m.timeout || document.querySelector('[data-phase=ended]') ||
        (m.raf2Ms && m.secondMs && (!dynamic || m.unique >= 15))
    }, motion, { timeout: 17500 })
    Object.assign(result, await viewer.evaluate(() => ({ ...window.measure, codec: document.querySelector('.room')?.dataset.codec })))
    if (result.timeout || (!result.draws && await viewer.getByText(/16 秒内/).count())) result.status = 'timeout'
    assert(!result.error && !result.timeout && result.secondMs && result.raf2Ms, result.error || 'missing confirmed drawing')
    assert(result.codec && (!motion || result.unique >= 15), 'incomplete playback')
    await el(viewer, 'stop').click()
    await Promise.all(pages.map(async p => {
      await p.locator('[data-phase=ended]').waitFor()
      assert.equal(await el(p, 'picture').count(), 0)
    }))
    if (motion) assert.equal(await host.evaluate(() => window.testTrack?.readyState), 'ended')
    assert.deepEqual(errors, [])
    result.status = 'pass'
  } catch (e) {
    result.error = e.message.split('\n')[0]
    console.error(group, round, result.error)
  } finally {
    await Promise.all(pages.map(p => p.close()))
  }
  report.results.push(result)
}

function summarize(group) {
  const cases = report.results.filter(r => r.group === group)
  const passed = cases.filter(r => r.status === 'pass')
  const count = status => cases.filter(r => r.status === status).length
  const row = { group, total: cases.length, passed: passed.length, timeout: count('timeout'), failed: count('failure') }
  for (const field of ['packetMs', 'drawMs', 'secondMs', 'raf2Ms']) {
    const a = passed.map(r => r[field]).sort((x, y) => x - y)
    const rank = p => a[Math.ceil(p * a.length) - 1] ?? null
    row[field] = { p50: rank(.5), p95: rank(.95) }
  }
  return row
}

await mkdir(artifacts, { recursive: true })
const temp = await mkdtemp(artifacts + 'measure-')
let browser, hub, exited
try {
  const binary = temp + '/hub'
  await copyFile(root + 'out/v2/TapSkip-Hub-linux-x64', binary)
  report.hubSha256 = createHash('sha256').update(await readFile(binary)).digest('hex')
  hub = spawn(binary, ['-listen', '127.0.0.1:0', '-signup', '-data', temp + '/accounts'], { stdio: ['ignore', 'pipe', 'inherit'] })
  exited = once(hub, 'exit')
  const [line] = await Promise.race([once(createInterface({ input: hub.stdout }), 'line'), exited.then(() => { throw Error('hub exited') })])
  assert.match(line, /^TAPSKIP_URL=http:\/\/127\.0\.0\.1:\d+$/)
  url = line.split('=')[1]
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
  report.chromium = browser.version()
  desktop = await browser.newContext({ viewport: { width: 1280, height: 850 }, locale: 'zh-CN' })
  phone = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, locale: 'zh-CN' })
  for (let i = 1; i <= rounds; i++) {
    for (const group of groups) await run(group, i)
    report.summary = groups.map(summarize)
    report.updated = new Date().toISOString()
    await writeFile(artifacts + 'measure.json', JSON.stringify(report, null, 2) + '\n')
    console.log(`${i}/${rounds}`, report.summary.map(r => `${r.group} ${r.passed}/${r.total} P95 ${r.drawMs.p95} ms`).join(' | '))
  }
  if (report.summary.some(r => r.passed !== rounds || r.drawMs.p95 > 3000)) process.exitCode = 1
} finally {
  await browser?.close()
  hub?.kill('SIGTERM')
  await exited
  await rm(temp, { recursive: true, force: true })
}
