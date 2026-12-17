// Linux: node tests/soak.mjs [--seconds 60]  (24h: --seconds 86400). Ctrl-C saves a partial report.
// One Hub, two isolated contexts. A short board session per interval, otherwise idle online.
import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { createHash, randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { copyFile, mkdir, mkdtemp, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { createInterface } from 'node:readline'
import { setTimeout as delay } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'
import { chromium } from 'playwright-core'

const { values } = parseArgs({ options: { seconds: { type: 'string', default: '60' }, pin: { type: 'string' } } })
const seconds = Number(values.seconds)
assert(/^\d+$/.test(values.seconds) && seconds >= 20 && seconds <= 86400, '--seconds 20..86400')
if (values.pin !== undefined) assert(/^pin-[A-Za-z0-9]{8}$/.test(values.pin))
const root = fileURLToPath(new URL('../../', import.meta.url))
const artifacts = root + 'build/soak/'
const source = values.pin ? artifacts + values.pin + '/Hub' : root + 'out/v2/TapSkip-Hub-linux-x64'
const hz = Number(execFileSync('getconf', ['CLK_TCK']))
const now = () => Math.round(performance.now())
const started = now()
const report = {
  started: new Date().toISOString(), seconds, status: 'running', stage: 'setup',
  scope: 'Loopback app board only. Hub PID RSS/HWM and user+system CPU only (100% = one core). WS binary messages exclude heartbeats. Viewer draws from room data-frames.',
  plannedCycles: Math.max(2, Math.ceil(seconds / 1800)), cycles: [], renewals: [],
  samples: 0, maxSampleGapMs: 0, pageErrors: 0,
}
const abort = new AbortController()
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(signal, () => abort.abort(signal))
const pass = randomBytes(24).toString('hex')
const el = (p, id) => p.getByTestId(id)
let hub, closed, browser, url, host, viewer, baseline, begin, previous, saved
process.umask(0o077)
await mkdir(artifacts, { recursive: true })
const temp = await mkdtemp(artifacts + 'run-')
const path = temp + '.json'
async function save() {
  report.updated = new Date().toISOString()
  await writeFile(path + '.tmp', JSON.stringify(report, null, 2) + '\n')
  await rename(path + '.tmp', path)
  saved = now()
}

// Keep counts in the renderer. No frame buffers, payloads, session IDs or account details in artifacts.
function observe() {
  const stats = window.soak = { sockets: 0, closed: 0, sent: 0, received: 0, late: 0, faults: 0, pongs: 0 }
  navigator.mediaDevices.getDisplayMedia = async () => { stats.faults++; throw Error('board only') }
  let active = false, last
  window.WebSocket = class extends WebSocket {
    constructor(address) {
      if (address !== `ws://${location.host}/api/live`) throw Error('unexpected endpoint')
      super(address)
      stats.sockets++
      this.addEventListener('close', () => stats.closed++)
      this.addEventListener('message', ({ data }) => {
        if (typeof data !== 'string') { stats.received++; return }
        const m = JSON.parse(data)
        if (m.type === 'pong') stats.pongs++
        if (m.type === 'error') stats.faults++
        if (m.type !== 'session') return
        active = !['pending', 'ended'].includes(m.phase)
        if (!active) last = undefined
        if (active && m.source !== 'board') stats.faults++
      })
    }
    send(data) {
      if (typeof data === 'string') {
        if (JSON.parse(data).type === 'stop') active = false
      } else {
        stats.sent++
        if (!active) stats.late++
      }
      super.send(data)
    }
  }
  // A new room may be mounted with data-frames already set, so reset on session events above.
  new MutationObserver(([change]) => {
    if (!active || !stats.received) return
    const t = performance.now()
    if (last && +change.target.dataset.frames > 1) stats.maxDrawGapMs = Math.max(stats.maxDrawGapMs || 0, Math.round(t - last))
    last = t
  }).observe(document, { subtree: true, attributeFilter: ['data-frames'] })
}

async function join(ctx, register, sharing) {
  const p = await ctx.newPage()
  p.setDefaultTimeout(8000)
  p.on('pageerror', () => report.pageErrors++)
  await p.route('**/*', route => new URL(route.request().url()).origin === url ? route.continue() : route.abort())
  await p.addInitScript(observe)
  await p.goto(url)
  if (register) await el(p, 'register').click()
  await el(p, 'user').fill('白板短测')
  await el(p, 'pass').fill(pass)
  await el(p, 'name').fill(sharing ? '白板端' : '查看端')
  await el(p, sharing ? 'type-desktop' : 'type-phone').click()
  await el(p, 'submit').click()
  await p.locator('[data-status=online]').waitFor()
  return p
}

async function sample(phase) {
  abort.signal.throwIfAborted()
  const [a, b] = await Promise.all([host, viewer].map(p => p.evaluate(() => {
    const room = document.querySelector('.room')
    return { ...window.soak, online: !!document.querySelector('[data-status=online]'),
      phase: document.querySelector('[data-phase]')?.dataset.phase || 'idle',
      frames: Number(room?.dataset.frames || 0), codec: room?.dataset.codec }
  })))
  report.peers = [a, b]
  for (const p of report.peers) {
    assert(p.online && p.sockets === 1 && !p.closed && !p.faults && !p.late && !report.pageErrors, 'connection')
    assert.equal(p.phase, phase)
  }
  const proc = `/proc/${hub.pid}/`
  const [stat, status] = await Promise.all(['stat', 'status'].map(f => readFile(proc + f, 'utf8')))
  const fields = stat.slice(stat.lastIndexOf(')') + 2).split(' ')
  const ticks = Number(fields[11]) + Number(fields[12]) // /proc/<pid>/stat fields 14 and 15
  const rss = Number(status.match(/^VmRSS:\s+(\d+)/m)[1])
  const t = now()
  baseline ??= { t, ticks, rss }
  report.hub = { startRssKiB: baseline.rss, rssKiB: rss, peakRssKiB: Number(status.match(/^VmHWM:\s+(\d+)/m)[1]),
    windowMs: t - baseline.t, cpuSeconds: (ticks - baseline.ticks) / hz,
    meanCpuPercent: +((ticks - baseline.ticks) * 100000 / hz / Math.max(1, t - baseline.t)).toFixed(3) }
  report.maxSampleGapMs = Math.max(report.maxSampleGapMs, t - (previous ?? t))
  previous = t
  report.samples++
  report.elapsedMs = t - begin
  if (!saved || t - saved >= 30000) await save()
  return [a, b]
}

async function hold(phase, until) {
  report.stage = phase
  const [a, b] = await sample(phase)
  let last = b.frames, result = [a, b]
  while (now() < until) {
    const wait = Math.min(phase === 'view' ? 2000 : 5000, until - now())
    await delay(wait, undefined, { signal: abort.signal })
    result = await sample(phase)
    const [h, v] = result
    if (phase === 'view') {
      if (wait >= 1000) assert(v.frames > last, 'stalled viewer')
      last = v.frames
    } else assert(h.sent === a.sent && v.received === b.received, 'binary traffic while idle')
  }
  return result
}

const both = selector => Promise.all([host, viewer].map(p => p.locator(selector).waitFor()))
async function cycle(i) {
  const interval = seconds * 1000 / report.plannedCycles
  const end = begin + (i + 1) * interval
  const row = { startMs: now() - begin }
  report.cycles.push(row)
  const [a, b] = await hold('idle', end - Math.min(65000, interval * 0.55))
  row.idleMs = now() - begin - row.startMs
  assert(a.pongs && b.pongs, 'missing heartbeat')
  report.stage = 'pending'
  if (await el(viewer, 'request').isDisabled()) await el(host, 'toggle').click()
  await el(viewer, 'request').click()
  await both('.room[data-phase=pending][data-frames="0"]')
  const [pendingHost, pendingViewer] = await sample('pending')
  assert(pendingHost.sent === a.sent && pendingViewer.received === b.received)
  report.stage = 'board'
  await el(host, 'board').click()
  await both('.room[data-phase=view]')
  await viewer.waitForFunction(() => +document.querySelector('.room')?.dataset.frames >= 3)
  const viewStart = now()
  await hold('view', Math.max(viewStart + 1000, end - 4500))
  report.stage = 'revoke'
  await el(viewer, 'ask').click()
  await el(host, 'grant').click()
  await both('.room[data-phase=control]')
  await viewer.getByLabel('共享区文字').waitFor()
  await el(host, 'revoke').click()
  await both('.room[data-phase=view]')
  await viewer.getByLabel('共享区文字').waitFor({ state: 'detached' })
  const [, v] = await sample('view')
  row.revoked = true
  row.viewToRevokeMs = now() - viewStart
  row.viewerDrawsBeforeStop = v.frames
  row.codec = v.codec
  report.stage = 'stop'
  await el(host, 'stop').click()
  await both('[data-phase=ended]')
  for (const p of [host, viewer]) assert.equal(await el(p, 'picture').count(), 0)
  const stopped = now()
  const [h, r] = await hold('ended', Math.max(end, stopped + 2000))
  row.quietMs = now() - stopped
  row.hostSent = h.sent - a.sent
  row.viewerReceived = r.received - b.received
  row.lateSends = h.late
  assert(row.hostSent > 0 && row.viewerReceived > 0 && row.viewerDrawsBeforeStop > 3)
  for (const p of [host, viewer]) await el(p, 'home').click()
  await both('[data-testid=device]')
  await sample('idle')
  row.endMs = now() - begin
  await save()
  console.log(`cycle ${i + 1}/${report.plannedCycles}: ${row.hostSent} sent, ${row.viewerDrawsBeforeStop} drawn before stop, ${row.quietMs} ms quiet`)
}

try {
  const binary = temp + '/hub'
  await copyFile(source, binary)
  report.hubSha256 = createHash('sha256').update(await readFile(binary)).digest('hex')
  const env = { PATH: process.env.PATH, HOME: temp, TMPDIR: temp, LANG: 'C.UTF-8' }
  process.env.TMPDIR = temp
  hub = spawn(binary, ['-listen', '127.0.0.1:0', '-signup', '-data', temp + '/accounts'],
    { cwd: temp, env, stdio: ['ignore', 'pipe', 'ignore'] })
  closed = new Promise(resolve => hub.once('close', resolve))
  hub.on('error', () => {})
  const [line] = await Promise.race([
    once(createInterface({ input: hub.stdout }), 'line', { signal: AbortSignal.timeout(8000) }),
    closed.then(() => { throw Error('Hub exited') }),
  ])
  assert.match(line, /^TAPSKIP_URL=http:\/\/127\.0\.0\.1:[1-9]\d{0,4}$/)
  url = line.split('=')[1]
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium', env,
    args: ['--no-proxy-server', '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1'],
    handleSIGINT: false, handleSIGTERM: false, handleSIGHUP: false })
  report.chromium = browser.version()
  const contexts = await Promise.all([true, false].map(() => browser.newContext({ locale: 'zh-CN', serviceWorkers: 'block' })))
  report.stage = 'login'
  host = await join(contexts[0], true, true)
  viewer = await join(contexts[1], false, false)
  await both('[data-testid=device]')
  begin = now()
  for (let i = 0; i < report.plannedCycles; i++) {
    // Login expires at 24h. Account for a planned gap; never splice separate runs together.
    if (seconds >= 23 * 3600 && i === Math.floor(report.plannedCycles / 2)) {
      report.stage = 'renew'
      const renewal = { atMs: now() - begin, peers: report.peers }
      report.renewals.push(renewal)
      for (const p of [host, viewer]) {
        await el(p, 'logout').click()
        await el(p, 'user').waitFor()
        await p.close()
      }
      host = await join(contexts[0], false, true)
      viewer = await join(contexts[1], false, false)
      await both('[data-testid=device]')
      renewal.gapMs = now() - begin - renewal.atMs
    }
    await cycle(i)
  }
  report.stage = 'complete'
  report.status = 'pass'
} catch (error) {
  // Playwright error text and call logs may contain filled input values.
  report.failure = { name: error?.name || 'error', line: error?.stack?.match(/soak\.mjs:(\d+)/)?.[1] }
  report.status = 'failed'
} finally {
  report.observedMs = begin === undefined ? 0 : now() - begin
  const cleanup = report.cleanup = {}
  if (hub?.pid) {
    hub.kill('SIGTERM')
    const timer = setTimeout(() => hub.kill('SIGKILL'), 3000)
    await closed
    clearTimeout(timer)
  }
  cleanup.hubClosed = true
  await browser?.close().catch(() => { cleanup.browserError = true })
  cleanup.browserClosed = !browser?.isConnected()
  await rm(temp, { recursive: true, force: true, maxRetries: 3 }).catch(() => { cleanup.removeError = true })
  cleanup.tempRemoved = !cleanup.removeError
  if (abort.signal.aborted) { report.status = 'interrupted'; report.signal = abort.signal.reason }
  if (cleanup.browserError || !cleanup.browserClosed || cleanup.removeError) report.status = 'cleanup failed'
  report.totalMs = now() - started
  await save()
  console.log(report.status, report.stage, report.observedMs, 'ms observed;', path)
  if (report.status !== 'pass') process.exitCode = report.status === 'interrupted' ? 130 : 1
}
