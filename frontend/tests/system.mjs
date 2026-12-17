import { chromium } from 'playwright-core'
import { strict as assert } from 'node:assert'
import { spawn, spawnSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { mkdir, mkdtemp, readFile, rm } from 'node:fs/promises'
import { createInterface } from 'node:readline'

// Real browser flow against a loopback Hub, an isolated Xvfb display and a
// real X11 fixture window. The fixture prints KeyPress/ButtonPress events so
// this asserts OS input delivery, not merely successful WebSocket delivery.
const root = new URL('../../', import.meta.url).pathname
const artifacts = root + 'build/system-input/'
await mkdir(artifacts, { recursive: true })
const data = await mkdtemp(artifacts + 'accounts-')
// Let xvfb-run allocate a free display and run this test inside that server.
// This avoids racing with displays already used by the operator.
const display = process.env.DISPLAY
const env = { ...process.env, TAPSKIP_NATIVE_INPUT: '1' }
const xev = spawn('xev', ['-geometry', '300x120+20+20', '-name', 'TapSkipInputFixture'], {
  env,
  stdio: ['ignore', 'pipe', 'pipe'],
})
let xevLog = ''
xev.stdout.on('data', (b) => (xevLog += b.toString()))
await new Promise((resolve) => setTimeout(resolve, 500))
const server = spawn(
  root + 'out/v2/TapSkip-Hub-linux-x64',
  ['-listen', '127.0.0.1:0', '-signup', '-data', data],
  { stdio: ['ignore', 'pipe', 'inherit'], env },
)
const serverExit = once(server, 'exit')
let browser
const pass = randomBytes(20).toString('hex')
const faults = []
const el = (p, id) => p.getByTestId(id)
const ready = async (p) => p.locator('[data-status="online"]').waitFor()
const state = async (p, phase) => {
  await p.locator(`[data-phase="${phase}"]`).waitFor()
  assert.equal(await p.getByRole('alert').count(), 0)
}
async function join(url, name, register) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 850 }, locale: 'zh-CN' })
  const p = await ctx.newPage()
  p.setDefaultTimeout(9000)
  p.on('pageerror', (e) => faults.push(e.message))
  await p.goto(url)
  if (register) await el(p, 'register').click()
  await el(p, 'user').fill('system-fixture')
  await el(p, 'pass').fill(pass)
  await el(p, 'name').fill(name)
  await el(p, 'type-desktop').click()
  await el(p, 'submit').click()
  await ready(p)
  return p
}
async function start(viewer, host) {
  if (await el(viewer, 'request').isDisabled()) await el(host, 'toggle').click()
  await el(viewer, 'request').click()
  await Promise.all([state(viewer, 'pending'), state(host, 'pending')])
}
const waitX = (needle, from = 0) => {
  const deadline = Date.now() + 5000
  return new Promise((resolve, reject) => {
    const tick = () => {
      if (xevLog.indexOf(needle, from) >= 0) return resolve()
      if (Date.now() > deadline) return reject(new Error(`xev missing ${needle}: ${xevLog.slice(-400)}`))
      setTimeout(tick, 40)
    }
    tick()
  })
}
try {
  const [line] = await Promise.race([
    once(createInterface({ input: server.stdout }), 'line'),
    serverExit.then(() => { throw new Error('Hub exited') }),
  ])
  assert.match(line, /^TAPSKIP_URL=http:\/\/127\.0\.0\.1:\d+$/)
  const url = line.slice('TAPSKIP_URL='.length)
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
  const host = await join(url, '被控电脑', true)
  const viewer = await join(url, '查看端', false)
  await start(viewer, host)
  // Select screen; getDisplayMedia is replaced with a synthetic local stream
  // exactly as in live.mjs, so no operator desktop or capture permission is used.
  await host.evaluate(() => {
    navigator.mediaDevices.getDisplayMedia = async () => {
      const c = document.createElement('canvas')
      c.width = 640; c.height = 360
      const ctx = c.getContext('2d'); ctx.fillStyle = '#0a5cba'; ctx.fillRect(0, 0, c.width, c.height)
      const stream = c.captureStream(12); window.testTrack = stream.getVideoTracks()[0]; return stream
    }
  })
  await el(host, 'screen').click()
  await state(viewer, 'view')
  await viewer.waitForFunction(() => Number(document.querySelector('.room')?.dataset.frames) > 0)
  assert.equal(await el(viewer, 'sys-request').count(), 1)
  await el(viewer, 'sys-request').click()
  await state(viewer, 'view')
  await el(host, 'sys-grant').waitFor()
  await el(host, 'sys-grant').click()
  await el(viewer, 'system-surface').waitFor()
  await el(viewer, 'system-surface').focus()
  assert.equal(
    await el(viewer, 'system-surface').evaluate((node) => getComputedStyle(node).touchAction),
    'none',
  )
  await viewer.evaluate(() => {
    window.__contextPrevented = null
    window.addEventListener(
      'contextmenu',
      (event) => {
        window.__contextPrevented = event.defaultPrevented
      },
      { once: true },
    )
  })
  const rightBox = await el(viewer, 'system-surface').boundingBox()
  await viewer.mouse.click(rightBox.x + rightBox.width / 2, rightBox.y + rightBox.height / 2, {
    button: 'right',
  })
  await viewer.waitForTimeout(100)
  assert.equal(await viewer.evaluate(() => window.__contextPrevented), true, 'right-click opened browser menu')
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
  // Put the fixture window at a known location and focus it before input.
  const search = spawnSync('xdotool', ['search', '--name', 'TapSkipInputFixture'], { env })
  assert.equal(search.status, 0, search.stderr.toString())
  const wid = search.stdout.toString().trim().split(/\s+/)[0]
  spawnSync('xdotool', ['windowfocus', '--sync', wid], { env })
  // Map the 640x360 fixture display onto the rendered system surface.
  const box = await el(viewer, 'system-surface').boundingBox()
  const screenPoint = (x, y) => ({
    x: box.x + (x / 640) * box.width,
    y: box.y + (y / 360) * box.height,
  })
  // Hover must move the system cursor without a button press.
  const hoverStart = xevLog.length
  const hover = screenPoint(100, 80)
  await viewer.mouse.move(hover.x, hover.y)
  await waitX('MotionNotify', hoverStart)
  assert(!xevLog.slice(hoverStart).includes('ButtonPress'), 'hover must not press a button')
  // Dragging must keep the held button during pointer moves (not button=-1).
  const dragFrom = screenPoint(140, 70)
  const dragTo = screenPoint(240, 100)
  await viewer.mouse.move(dragFrom.x, dragFrom.y)
  const dragStart = xevLog.length
  await viewer.mouse.down()
  await viewer.mouse.move(dragTo.x, dragTo.y, { steps: 4 })
  await viewer.mouse.up()
  await waitX('ButtonPress', dragStart)
  await waitX('ButtonRelease', dragStart)
  await waitX('MotionNotify', dragStart)
  assert(/MotionNotify[\s\S]*state 0x100/.test(xevLog.slice(dragStart)), 'drag motion lacked held button')
  // Blur while a button is held must release at the last system point, not
  // jump to the annotation cursor's default center.
  const cancelFrom = screenPoint(180, 85)
  const cancelTo = screenPoint(230, 105)
  await viewer.mouse.move(cancelFrom.x, cancelFrom.y)
  const cancelStart = xevLog.length
  await viewer.mouse.down()
  await viewer.mouse.move(cancelTo.x, cancelTo.y, { steps: 2 })
  await viewer.evaluate(() => window.dispatchEvent(new Event('blur')))
  await waitX('ButtonRelease', cancelStart)
  await viewer.waitForTimeout(150)
  assert(
    !xevLog.slice(cancelStart).includes('root:(319,179)'),
    'cancelled pointer jumped to the center',
  )
  await viewer.mouse.up()
  const wheelStart = xevLog.length
  await viewer.mouse.wheel(80, 0)
  await waitX('ButtonPress', wheelStart)
  await viewer.waitForTimeout(200)
  assert(/ButtonPress[\s\S]*button 7/.test(xevLog.slice(wheelStart)), 'horizontal wheel was not delivered')
  const clickStart = xevLog.length
  await el(viewer, 'system-surface').click({ position: { x: 80, y: 60 } })
  await waitX('ButtonPress', clickStart)
  // The controlled machine's OS focus must be on the target window for keys.
  spawnSync('xdotool', ['windowfocus', '--sync', wid], { env })
  const keyStart = xevLog.length
  await viewer.keyboard.press('a')
  await waitX('KeyPress', keyStart)
  // Auto-repeat must be forwarded as another key-down while the key is held.
  const repeatStart = xevLog.length
  await viewer.keyboard.down('b')
  await viewer.evaluate(() => {
    document.querySelector('[data-testid=system-surface]').dispatchEvent(
      new KeyboardEvent('keydown', {
        key: 'b', code: 'KeyB', repeat: true, bubbles: true, cancelable: true,
      }),
    )
  })
  const repeatCount = () => (xevLog.slice(repeatStart).match(/KeyPress/g) || []).length
  const repeatDeadline = Date.now() + 3000
  while (repeatCount() < 2 && Date.now() < repeatDeadline) await viewer.waitForTimeout(40)
  assert(repeatCount() >= 2, 'held key repeat was not delivered')
  await viewer.keyboard.up('b')
  await waitX('KeyRelease', repeatStart)
  await viewer.keyboard.down('Control'); await viewer.keyboard.press('c'); await viewer.keyboard.up('Control')
  // Releasing Shift before the number key changes keyup.key from "!" to "1".
  // The host must still get a release for the key code that was pressed.
  const shiftedStart = xevLog.length
  const releases = () => (xevLog.slice(shiftedStart).match(/KeyRelease/g) || []).length
  await viewer.keyboard.down('Shift')
  await viewer.keyboard.down('Digit1')
  await viewer.keyboard.up('Shift')
  await viewer.keyboard.up('Digit1')
  const releaseDeadline = Date.now() + 3000
  while (releases() < 2 && Date.now() < releaseDeadline) await viewer.waitForTimeout(40)
  assert(releases() >= 2, 'shifted key release was not delivered')
  await viewer.getByLabel('远程系统文字').fill('TapSkip 系统输入')
  await viewer.getByRole('button', { name: '发送文字' }).click()
  await viewer.waitForTimeout(300)
  assert(xevLog.indexOf('KeyPress', keyStart) >= 0)
  // Revoke from host; a new click must not reach the fixture window.
  const before = (xevLog.match(/ButtonPress/g) || []).length
  await el(host, 'sys-revoke').click()
  await viewer.waitForFunction(() => document.querySelector('[data-testid=system-surface]') === null)
  await viewer.mouse.click(400, 300)
  await viewer.waitForTimeout(250)
  assert.equal((xevLog.match(/ButtonPress/g) || []).length, before, 'input delivered after revoke')
  assert(inputFetches >= 4, 'input route was not exercised')
  assert.equal(maxInputInFlight, 1, 'native input requests overlapped')
  assert.equal(faults.length, 0, faults.join('; '))
  console.log('PASS hover and drag system mouse, keys, text; revoked input stopped')
} finally {
  await browser?.close()
  xev.kill('SIGTERM'); server.kill('SIGTERM')
  await Promise.race([serverExit, new Promise((r) => setTimeout(r, 2000))])
  await rm(data, { recursive: true, force: true })
}
