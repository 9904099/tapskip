// End-to-end test for console.html's new interactions against a real PadRelay
// server: local viewport zoom + coordinate accuracy, Mouse Control Pad (move,
// right/middle/double click, drag-lock, wheel strip), remote pinch zoom, and
// Virtual Keyboard (sticky modifiers, Shift symbols, Fn tab, Chinese text).
import { strict as assert } from 'node:assert'
import { spawn, spawnSync } from 'node:child_process'
import { cp, mkdir, mkdtemp, rm } from 'node:fs/promises'
import { createServer } from 'node:net'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const root = fileURLToPath(new URL('../', import.meta.url))
const oldSrc = process.env.PADRELAY_SERVER || fileURLToPath(new URL('../padrelay/server', import.meta.url))
await mkdir(root + 'build', { recursive: true })
const work = await mkdtemp(root + 'build/console-interactions-')
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
const freePort = () => new Promise((resolve, reject) => {
  const s = createServer()
  s.once('error', reject)
  s.listen(0, '127.0.0.1', () => {
    const { port } = s.address()
    s.close(() => resolve(port))
  })
})

// Tiny valid 1×1 JPEG base64 so mode=snap renders #snapImg immediately.
const TINY_JPG = '/9j/4AAQSkZJRgABAQEASABIAAD/2wBDAP//////////////////////////////////////////////////////////////////////////////////////wgALCAABAAEBAREA/8QAFBABAAAAAAAAAAAAAAAAAAAAAP/aAAgBAQABPxA='

let relay, browser, device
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
      PADRELAY_SECRET: 'console-interactions-test',
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  for (let i = 0; ; i++) {
    try { if ((await fetch(base + '/health')).ok) break } catch {}
    if (i > 80) throw Error('relay did not start')
    await sleep(100)
  }

  const acct = { username: 'interact', password: 'interact-test-only' }
  assert.equal((await fetch(base + '/api/register', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(acct),
  })).status, 200)
  const login = await (await fetch(base + '/api/login', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(acct),
  })).json()

  // Synthetic PC host capturing every control message received on /ws/device.
  const received = []
  device = new WebSocket(`ws://127.0.0.1:${port}/ws/device?s=${encodeURIComponent(login.session)}`)
  await new Promise((resolve, reject) => {
    device.addEventListener('open', resolve, { once: true })
    device.addEventListener('error', reject, { once: true })
  })
  const registered = new Promise((resolve) => {
    device.addEventListener('message', (ev) => {
      const m = JSON.parse(String(ev.data))
      if (m.t === 'registered') resolve()
      else if (m.t === 'cmd' && m.c === 'snapshot') device.send(JSON.stringify({ t: 'snapshot', jpg: TINY_JPG }))
      else received.push(m)
    })
  })
  device.send(JSON.stringify({
    t: 'register', id: 'pc-desk-test', name: '测试台式机', width: 1280, height: 720,
    rooted: false, caps: ['touch', 'snapshot'],
  }))
  await registered
  device.send(JSON.stringify({ t: 'snapshot', jpg: TINY_JPG }))

  const waitMsg = async (pred, label, timeout = 5000) => {
    const end = Date.now() + timeout
    while (Date.now() < end) {
      const hit = received.find(pred)
      if (hit) return hit
      await sleep(30)
    }
    throw new Error(`timeout waiting for ${label}; got: ${JSON.stringify(received.slice(-10))}`)
  }

  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
  const page = await browser.newPage({ viewport: { width: 1280, height: 820 } })
  const errors = []
  page.on('pageerror', (e) => errors.push(e.message))

  // 1. Check logged-in index.html quick device grid.
  await page.goto(`${base}/?login=1`)
  await page.evaluate((s) => { document.cookie = `padrelay_session=${s}; path=/` }, login.session)
  await page.goto(`${base}/console?s=${encodeURIComponent(login.session)}&device=pc-desk-test&mode=snap`)
  await page.waitForFunction(() => {
    const im = document.getElementById('snapImg')
    return im && im.naturalWidth > 0 && getComputedStyle(im).display !== 'none'
  }, null, { timeout: 10000 })

  // 2. Local Zoom In / Reset + zoomed right-click accuracy.
  await page.click('#btnZoomIn')
  await page.click('#btnZoomIn') // 150%
  assert.equal(await page.textContent('#btnZoomReset'), '150%')
  assert(await page.locator('#zoomHud.on').isVisible(), 'zoom HUD visible when zoomed')
  const imgBox = await page.locator('#snapImg').boundingBox()
  received.length = 0
  await page.mouse.click(imgBox.x + imgBox.width * 0.5, imgBox.y + imgBox.height * 0.5, { button: 'right' })
  const rDown = await waitMsg((m) => m.t === 'touch' && m.a === 'down' && m.b === 2, 'zoomed right-click down')
  assert(Math.abs(rDown.x - 0.5) < 0.06 && Math.abs(rDown.y - 0.5) < 0.06, `zoomed coords off: ${JSON.stringify(rDown)}`)
  await page.click('#hudZoomLbl')
  assert.equal(await page.textContent('#btnZoomReset'), '100%')

  // 3. Mouse Control Pad: trackpad move, right/middle/double click, drag-lock, wheel strip.
  await page.click('#btnMousePad')
  assert(await page.locator('#mousePad.on').isVisible(), 'mouse pad opened')
  assert(await page.locator('#vCursor.on').isVisible(), 'virtual cursor visible')
  received.length = 0
  const areaBox = await page.locator('#padArea').boundingBox()
  await page.mouse.move(areaBox.x + 40, areaBox.y + 40)
  await page.mouse.down()
  await page.mouse.move(areaBox.x + 95, areaBox.y + 70, { steps: 4 })
  await page.mouse.up()
  await waitMsg((m) => m.t === 'touch' && m.a === 'move', 'trackpad cursor hover move')

  received.length = 0
  await page.click('#mpDbl')
  await waitMsg((m) => m.t === 'touch' && m.a === 'dblclick', 'mouse pad dblclick')
  await page.click('#mpMid')
  await waitMsg((m) => m.t === 'touch' && m.a === 'click' && m.b === 1, 'mouse pad middle click')
  await page.click('#mpRight')
  await waitMsg((m) => m.t === 'touch' && m.a === 'click' && m.b === 2, 'mouse pad right click')

  received.length = 0
  await page.click('#mpDragLock')
  await waitMsg((m) => m.t === 'touch' && m.a === 'down' && m.b === 0, 'drag-lock down')
  await page.click('#mpDragLock')
  await waitMsg((m) => m.t === 'touch' && m.a === 'up' && m.b === 0, 'drag-lock release')

  received.length = 0
  const wheelBox = await page.locator('#padWheel').boundingBox()
  await page.mouse.move(wheelBox.x + wheelBox.width / 2, wheelBox.y + 20)
  await page.mouse.down()
  await page.mouse.move(wheelBox.x + wheelBox.width / 2, wheelBox.y + 110, { steps: 5 })
  await page.mouse.up()
  await waitMsg((m) => m.t === 'scroll2' && m.dy < 0, 'mouse pad wheel scroll')
  await page.click('#mpClose')

  // 4. Remote Pinch Zoom button.
  await page.click('#btnZoomIn')
  received.length = 0
  await page.click('#hudRemoteIn')
  await waitMsg((m) => m.t === 'pinch' && m.d2 > m.d1, 'remote pinch zoom in')
  await page.click('#btnZoomReset')

  // 5. Virtual Keyboard: sticky Ctrl+c, Shift+'1' -> '!', Fn F5, Chinese text + Enter.
  await page.click('#btnVkbd')
  assert(await page.locator('#vkbd.on').isVisible(), 'virtual keyboard opened')
  received.length = 0
  await page.click('#vkQuickBar [data-vmod="ctrl"]')
  await page.click('#vkPaneMain [data-char="c"]')
  await waitMsg((m) => m.t === 'key' && m.k === 'c' && Array.isArray(m.mods) && m.mods.includes('ctrl'), 'sticky Ctrl+C')

  received.length = 0
  await page.click('#vkQuickBar [data-vmod="shift"]')
  assert.equal(await page.textContent('#vkPaneMain [data-pair="1"]'), '!')
  await page.click('#vkPaneMain [data-pair="1"]')
  await waitMsg((m) => m.t === 'text' && m.text === '!', 'shifted ! symbol')
  assert.equal(await page.textContent('#vkPaneMain [data-pair="1"]'), '1', 'one-shot Shift cleared')

  received.length = 0
  await page.click('#vkTabFn')
  await page.click('#vkPaneFn [data-vkey="f5"]')
  await waitMsg((m) => m.t === 'key' && m.k === 'f5', 'Fn F5 key')

  received.length = 0
  await page.fill('#vkText', '你好 TapSkip')
  await page.click('#vkSendEnter')
  await waitMsg((m) => m.t === 'text' && m.text === '你好 TapSkip', 'Chinese text bar')
  await waitMsg((m) => m.t === 'key' && m.k === 'enter', 'send+enter key')

  assert.deepEqual(errors, [])
  console.log('PASS console interactions: zoom (150% + coords), Mouse Pad (move/dbl/mid/right/dragLock/wheel), remote pinch, Virtual Keyboard (sticky Ctrl+C, Shift !, Fn F5, Chinese IME)')
} finally {
  try { device?.close() } catch {}
  await browser?.close()
  if (relay && relay.exitCode === null) relay.kill('SIGTERM')
  await sleep(200)
  await rm(work, { recursive: true, force: true })
}
