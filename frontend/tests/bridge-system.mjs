import { chromium } from 'playwright-core'
import { strict as assert } from 'node:assert'
import { spawn, spawnSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { mkdir, mkdtemp, rm } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { createInterface } from 'node:readline'

// A real browser on the controlled workstation opens the workspace through
// the loopback bridge, while a remote Hub relays signaling and validates the
// session token. Real X11 ButtonPress/KeyPress events prove local execution.
const root = fileURLToPath(new URL('../../', import.meta.url))
const artifacts = root + 'build/system-input/'
await mkdir(artifacts, { recursive: true })
const data = await mkdtemp(artifacts + 'bridge-browser-')
const display = process.env.DISPLAY
const env = { ...process.env, TAPSKIP_NATIVE_INPUT: '1' }
const xev = spawn('xev', ['-geometry', '300x120+20+20', '-name', 'TapSkipBridgeFixture'], { env, stdio: ['ignore', 'pipe', 'pipe'] })
let xlog = ''
xev.stdout.on('data', (b) => (xlog += b.toString()))
await new Promise((r) => setTimeout(r, 500))
const hub = spawn(root + 'out/v2/TapSkip-Hub-linux-x64', ['-listen', '127.0.0.1:0', '-signup', '-data', data], { stdio: ['ignore', 'pipe', 'inherit'], env })
const hubExit = once(hub, 'exit')
let bridge
let browser
const faults = []
const pass = randomBytes(20).toString('hex')
const el = (p, id) => p.getByTestId(id)
const state = async (p, phase) => {
  await p.locator(`[data-phase="${phase}"]`).waitFor()
  assert.equal(await p.getByRole('alert').count(), 0)
}
const ready = async (p) => p.locator('[data-status="online"]').waitFor()
async function join(url, name, register) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 850 }, locale: 'zh-CN' })
  const p = await ctx.newPage()
  p.setDefaultTimeout(10000)
  p.on('pageerror', (e) => faults.push(e.message))
  await p.goto(url)
  if (register) await el(p, 'register').click()
  await el(p, 'user').fill('bridge-system')
  await el(p, 'pass').fill(pass)
  await el(p, 'name').fill(name)
  await el(p, 'type-desktop').click()
  await el(p, 'submit').click()
  await ready(p)
  return p
}
const waitX = (needle, start = 0) => {
  const deadline = Date.now() + 6000
  return new Promise((resolve, reject) => {
    const tick = () => {
      if (xlog.indexOf(needle, start) >= 0) return resolve()
      if (Date.now() > deadline) return reject(new Error(`xev missing ${needle}: ${xlog.slice(-500)}`))
      setTimeout(tick, 40)
    }
    tick()
  })
}
try {
  const [line] = await Promise.race([
    once(createInterface({ input: hub.stdout }), 'line'),
    hubExit.then(() => { throw new Error('Hub exited') }),
  ])
  const url = line.slice('TAPSKIP_URL='.length)
  assert.match(url, /^http:\/\/127\.0\.0\.1:\d+$/)
  const bridgeProc = spawn(root + 'build/bridge2', ['-upstream', url, '-assets', root + 'frontend/dist2'], { stdio: ['ignore', 'pipe', 'inherit'], env: { ...env, DISPLAY: display } })
  bridge = bridgeProc
  const bridgeExit = once(bridgeProc, 'exit')
  const [bridgeLine] = await Promise.race([
    once(createInterface({ input: bridgeProc.stdout }), 'line'),
    bridgeExit.then(() => { throw new Error('bridge exited') }),
  ])
  assert.match(bridgeLine, /^TAPSKIP_URL=http:\/\/127\.0\.0\.1:\d+$/)
  const local = bridgeLine.slice('TAPSKIP_URL='.length)

  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
  // Host and viewer both open the loopback bridge; only the bridge machine
  // executes native input. The remote Hub is invoked for token validation.
  const host = await join(local, '受控工作站', true)
  const viewer = await join(local, '查看端', false)
  if (await el(viewer, 'request').isDisabled()) await el(host, 'toggle').click()
  await el(viewer, 'request').click()
  await Promise.all([state(viewer, 'pending'), state(host, 'pending')])
  await host.evaluate(() => {
    navigator.mediaDevices.getDisplayMedia = async () => {
      const c = document.createElement('canvas'); c.width = 640; c.height = 360
      const ctx = c.getContext('2d'); ctx.fillStyle = '#0a5cba'; ctx.fillRect(0, 0, c.width, c.height)
      return c.captureStream(12)
    }
  })
  await el(host, 'screen').click()
  await state(viewer, 'view')
  await viewer.waitForFunction(() => Number(document.querySelector('.room')?.dataset.frames) > 0)
  await el(viewer, 'sys-request').click()
  await el(host, 'sys-grant').waitFor()
  await el(host, 'sys-grant').click()
  await el(viewer, 'system-surface').waitFor()
  let inputFetches = 0,
    inputInFlight = 0,
    maxInputInFlight = 0
  await host.route('**/api/native-input', async (route) => {
    inputFetches++
    inputInFlight++
    maxInputInFlight = Math.max(maxInputInFlight, inputInFlight)
    try {
      await new Promise((resolve) => setTimeout(resolve, 30))
      await route.continue()
    } finally {
      inputInFlight--
    }
  })

  const search = spawnSync('xdotool', ['search', '--name', 'TapSkipBridgeFixture'], { env })
  assert.equal(search.status, 0, search.stderr.toString())
  const wid = search.stdout.toString().trim().split(/\s+/)[0]
  spawnSync('xdotool', ['windowfocus', '--sync', wid], { env })
  const box = await el(viewer, 'system-surface').boundingBox()
  const screenPoint = (x, y) => ({
    x: box.x + (x / 640) * box.width,
    y: box.y + (y / 360) * box.height,
  })
  const hoverStart = xlog.length
  const hover = screenPoint(90, 75)
  await viewer.mouse.move(hover.x, hover.y)
  await waitX('MotionNotify', hoverStart)
  assert(!xlog.slice(hoverStart).includes('ButtonPress'), 'bridged hover pressed a button')
  const dragFrom = screenPoint(130, 70)
  const dragTo = screenPoint(230, 95)
  await viewer.mouse.move(dragFrom.x, dragFrom.y)
  const dragStart = xlog.length
  await viewer.mouse.down()
  await viewer.mouse.move(dragTo.x, dragTo.y, { steps: 4 })
  await viewer.mouse.up()
  await waitX('ButtonPress', dragStart)
  await waitX('ButtonRelease', dragStart)
  await waitX('MotionNotify', dragStart)
  assert(/MotionNotify[\s\S]*state 0x100/.test(xlog.slice(dragStart)), 'bridged drag lost held button')
  const start = xlog.length
  await el(viewer, 'system-surface').click({ position: { x: 80, y: 60 } })
  await waitX('ButtonPress', start)
  spawnSync('xdotool', ['windowfocus', '--sync', wid], { env })
  await viewer.keyboard.press('b')
  await waitX('KeyPress', start)
  await viewer.getByLabel('远程系统文字').fill('桥接 系统输入')
  await viewer.getByRole('button', { name: '发送文字' }).click()
  await viewer.waitForTimeout(350)
  assert(xlog.indexOf('KeyPress', start) >= 0)
  const presses = (xlog.match(/ButtonPress/g) || []).length
  await el(host, 'sys-revoke').click()
  await viewer.waitForFunction(() => document.querySelector('[data-testid=system-surface]') === null)
  await viewer.mouse.click(400, 300)
  await viewer.waitForTimeout(300)
  assert.equal((xlog.match(/ButtonPress/g) || []).length, presses, 'input after revoke')
  assert(inputFetches >= 4, 'bridged input route was not exercised')
  assert.equal(maxInputInFlight, 1, 'bridged native input requests overlapped')
  assert.equal(faults.length, 0, faults.join('; '))
  console.log('PASS bridged browser to real X11 input, remote token validation, revoke stop')
} finally {
  await browser?.close()
  xev.kill('SIGTERM')
  hub.kill('SIGTERM')
  bridge?.kill('SIGTERM')
  await Promise.race([hubExit, new Promise((r) => setTimeout(r, 2000))])
  await rm(data, { recursive: true, force: true })
}
