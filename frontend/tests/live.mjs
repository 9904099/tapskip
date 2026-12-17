import { chromium } from 'playwright-core'
import { strict as assert } from 'node:assert'
import { spawn } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { once } from 'node:events'
import { mkdir, mkdtemp, rm } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { createInterface } from 'node:readline'

// Two independent browser profiles, one local binary, one disposable data directory.
const root = fileURLToPath(new URL('../../', import.meta.url))
const artifacts = root + 'build/live/'
await mkdir(artifacts, { recursive: true })
const data = await mkdtemp(artifacts + 'accounts-')
const server = spawn(
  root + 'out/v2/TapSkip-Hub-linux-x64',
  ['-listen', '127.0.0.1:0', '-signup', '-data', data],
  { stdio: ['ignore', 'pipe', 'inherit'] },
)
const serverExit = once(server, 'exit')
let browser
const pages = [],
  faults = []
const pass = randomBytes(20).toString('hex')
const screenshot = async (p, name) =>
  p.screenshot({ path: artifacts + name + '.png', fullPage: true, animations: 'disabled' })
const el = (p, id) => p.getByTestId(id)
const state = async (p, phase) => {
  await p.locator(`[data-phase="${phase}"]`).waitFor()
  assert.equal(await p.getByRole('alert').count(), 0)
  assert(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `layout ${phase}`)
}
const ready = async (p) => p.locator('[data-status="online"]').waitFor()
const drawing = async (p) =>
  p.waitForFunction(() => Number(document.querySelector('.room')?.dataset.frames) > 2)
const frameCount = (p) => p.locator('.room').evaluate((e) => Number(e.dataset.frames))
async function start(viewer, host) {
  const request = el(viewer, 'request')
  if (await request.isDisabled()) await el(host, 'toggle').click()
  await request.click()
  await Promise.all([state(viewer, 'pending'), state(host, 'pending')])
  assert.equal(await el(viewer, 'board').count(), 0)
  assert.equal(await frameCount(viewer), 0)
}
async function finish(a, b) {
  for (const p of [a, b]) {
    await state(p, 'ended')
    assert.equal(await el(p, 'picture').count(), 0)
    await el(p, 'home').click()
  }
}
async function join(url, name, register, mobile = false, username = '工作室') {
  const ctx = await browser.newContext({
    viewport: mobile ? { width: 390, height: 844 } : { width: 1280, height: 850 },
    locale: 'zh-CN',
    hasTouch: mobile,
  })
  const p = await ctx.newPage()
  pages.push(p)
  p.setDefaultTimeout(7500)
  p.on('pageerror', (e) => {
    console.error('browser:', e.message)
    faults.push(e.message)
  })
  p.on('console', (m) => {
    if (m.type() === 'error' && !/401|favicon/.test(m.text()))
      console.error('console:', m.text().slice(0, 160))
  })
  await p.goto(url)
  if (register) await el(p, 'register').click()
  await el(p, 'user').fill(username)
  await el(p, 'pass').fill(pass)
  await el(p, 'name').fill(name)
  await el(p, mobile ? 'type-phone' : 'type-desktop').click()
  await el(p, 'submit').click()
  await ready(p)
  return p
}
try {
  const [line] = await Promise.race([
    once(createInterface({ input: server.stdout }), 'line'),
    serverExit.then(() => {
      throw new Error('hub failed to start')
    }),
  ])
  assert.match(line, /^TAPSKIP_URL=http:\/\/127\.0\.0\.1:\d+$/)
  const url = line.split('=')[1]
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
  const desk = await join(url, '书房电脑', true),
    phone = await join(url, '移动设备', false, true),
    other = await join(url, '独立设备', true, false, '另一用户')
  await el(desk, 'device').waitFor()
  assert.equal(await el(other, 'device').count(), 0)
  assert(await el(phone, 'request').isDisabled())
  // PadRelay JSON is an offline inventory only. Match to a live peer by
  // explicit selection and verify that no prior share permission is inherited.
  const inventory = {
    account: 'discard-this',
    devices: [
      {
        id: 'PHONE-01',
        name: '测试手机',
        width: 1080,
        height: 2248,
        online: true,
        lan: 'ignored-private-field',
        caps: ['touch', 'h264'],
      },
      { id: 'TABLET-01', name: 'Android 平板', online: false, caps: ['need_auth', 'h264-au'] },
    ],
  }
  const outbound = []
  desk.on('request', (request) => outbound.push(request.url()))
  await el(desk, 'legacy-open').click()
  await el(desk, 'legacy-file').setInputFiles({
    name: 'devices.json',
    mimeType: 'application/json',
    buffer: Buffer.from(JSON.stringify(inventory)),
  })
  const rows = el(desk, 'legacy-row')
  await rows.first().waitFor()
  assert.equal(await rows.count(), 2)
  assert.equal(await el(other, 'legacy-row').count(), 0)
  assert.equal(await el(desk, 'device').count(), 1)
  const detail = await el(desk, 'legacy').innerText()
  assert(detail.includes('导出时在线') && detail.includes('导出时离线') && detail.includes('需在设备确认'))
  assert(!detail.includes('discard-this') && !detail.includes('ignored-private-field'))
  await rows.first().locator('select').selectOption({ index: 1 })
  await rows.first().getByText('确认关联').click()
  await rows.first().getByText('查看在线卡片').click()
  assert(await el(desk, 'request').isDisabled())
  assert.equal(await el(desk, 'device').evaluate((e) => document.activeElement === e), true)
  assert.equal(await rows.last().locator('option').last().isDisabled(), true)
  assert.deepEqual(outbound, [])
  await screenshot(desk, 'legacy-linked')
  await el(desk, 'legacy-open').click()
  await desk.getByLabel('设备清单 JSON').fill('{"devices":[]}')
  await el(desk, 'legacy-apply').click()
  await desk.getByRole('alert').waitFor()
  assert.equal(await rows.count(), 2)
  await desk.getByLabel('取消导入').click()
  await el(phone, 'legacy-open').click()
  await phone.getByLabel('设备清单 JSON').fill(JSON.stringify({ t: 'devices', list: inventory.devices }))
  await el(phone, 'legacy-apply').click()
  await el(phone, 'legacy-row').first().waitFor()
  assert(await phone.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
  await phone.getByText('清空本页清单').click()
  assert.equal(await el(phone, 'legacy-row').count(), 0)
  console.log(
    'PASS separate legacy inventory, explicit linking, no HTTP request, no inherited permission, mobile paste/clear',
  )
  await screenshot(desk, 'devices')
  await start(phone, desk)
  await screenshot(desk, 'confirm')
  await el(desk, 'decline').click()
  await finish(desk, phone)
  console.log('PASS account isolation, opt-in, no frame before approval, decline')
  await start(phone, desk)
  await el(desk, 'board').click()
  await state(phone, 'view')
  await drawing(phone)
  const box = await el(phone, 'picture').boundingBox()
  assert(box)
  const sample = (p) =>
    el(p, 'picture').evaluate((c) => [
      c.width,
      c.height,
      ...c.getContext('2d').getImageData(c.width / 2, c.height / 2, 1, 1).data,
    ])
  const before = await sample(phone)
  assert.deepEqual(before.slice(0, 2), [1920, 1080])
  assert(before[2] > 202)
  assert.equal(await phone.getByLabel('共享画面缩略图').count(), 1)
  await el(phone, 'picture').click()
  assert.deepEqual(await sample(desk).then((a) => a.slice(2, 5)), [251, 249, 242])
  await el(phone, 'ask').click()
  await state(desk, 'requested')
  await el(desk, 'grant').click()
  await state(phone, 'control')
  await el(phone, 'picture').click()
  await phone.waitForFunction(() => {
    const c = document.querySelector('[data-testid=picture]')
    return c.getContext('2d').getImageData(960, 540, 1, 1).data[1] < 180
  })
  await el(phone, 'pad').click()
  await phone.locator('.surface .cursor').waitFor()
  await el(phone, 'picture').tap()
  await el(phone, 'pad').click()
  await phone.getByLabel('放大画面').click()
  await phone.getByLabel('还原').click()
  await phone.getByLabel('共享区文字').fill('TapSkip 跨端标注')
  await phone.getByRole('button', { name: '发送' }).click()
  await desk.getByText('当前题注 · TapSkip 跨端标注').waitFor()
  const codec = await phone.locator('.room').getAttribute('data-codec')
  assert.equal(codec, 'H.264')
  const count = await frameCount(phone)
  const t = performance.now()
  await phone.waitForFunction((n) => Number(document.querySelector('.room')?.dataset.frames) >= n + 30, count)
  console.log(
    `PASS relay desktop to phone, ${codec}, 1920x1080, ${((((await frameCount(phone)) - count) * 1000) / (performance.now() - t)).toFixed(1)} drawn fps, annotations round trip`,
  )
  await screenshot(phone, 'mobile')
  await screenshot(desk, 'sharing')
  const colors = await desk.evaluate(() =>
    ['#db1500', '#090add'].map((fill) => {
      const c = document.createElement('canvas')
      c.width = 640
      c.height = 360
      const ctx = c.getContext('2d')
      ctx.fillStyle = fill
      ctx.fillRect(0, 0, c.width, c.height)
      return c.toDataURL().split(',')[1]
    }),
  )
  await desk.locator('.room input[type=file]').setInputFiles(
    colors.map((data, n) => ({
      name: `slide-${n}.png`,
      mimeType: 'image/png',
      buffer: Buffer.from(data, 'base64'),
    })),
  )
  const colorAtCenter = async (channel) =>
    phone.waitForFunction(
      (ch) =>
        document.querySelector('[data-testid=picture]').getContext('2d').getImageData(960, 540, 1, 1).data[
          ch
        ] > 185,
      channel,
    )
  await colorAtCenter(0)
  await phone.getByLabel('下一张图片').click()
  await colorAtCenter(2)
  await phone.getByLabel('上一张图片').click()
  await colorAtCenter(0)
  console.log('PASS presenter-selected slide navigation inside TapSkip')
  await el(desk, 'revoke').click()
  await state(phone, 'view')
  assert.equal(await phone.getByLabel('共享区文字').count(), 0)
  await el(desk, 'stop').click()
  await finish(desk, phone)
  assert.equal(await phone.getByLabel('共享画面缩略图').count(), 0)
  await start(desk, phone)
  await el(phone, 'board').click()
  await drawing(desk)
  await state(desk, 'view')
  assert.equal(await el(phone, 'board-note').count(), 0)
  await phone.reload()
  await state(desk, 'ended')
  await el(desk, 'home').click()
  assert.equal(await rows.getByText('查看在线卡片').count(), 0)
  assert.equal(await rows.count(), 2)
  await el(phone, 'name').fill('移动设备')
  await el(phone, 'submit').click()
  await ready(phone)
  await el(desk, 'request').waitFor()
  assert(await el(desk, 'request').isDisabled())
  assert.equal(await rows.getByText('查看在线卡片').count(), 0)
  console.log('PASS no automatic rebinding after same-name reconnection')
  console.log('PASS revoke, stop, reverse direction, reload disconnect, no resumed permission')
  // Only this browser context uses a generated frame source. No desktop access in CI.
  await desk.evaluate(() => {
    navigator.mediaDevices.getDisplayMedia = async () => {
      const c = document.createElement('canvas')
      c.width = 640
      c.height = 360
      const ctx = c.getContext('2d')
      ctx.fillStyle = '#0955dc'
      ctx.fillRect(0, 0, c.width, c.height)
      const stream = c.captureStream(12)
      window.testTrack = stream.getVideoTracks()[0]
      window.fixture = c
      return stream
    }
  })
  await start(phone, desk)
  await el(desk, 'screen').click()
  await drawing(phone)
  const pixel = await sample(phone)
  assert.deepEqual(pixel.slice(0, 2), [640, 360])
  assert(pixel[4] > 175)
  await el(phone, 'stop').click()
  await finish(desk, phone)
  assert.equal(await desk.evaluate(() => window.testTrack.readyState), 'ended')
  console.log('PASS selected-stream pipeline (synthetic 640x360), viewer stop releases host track')
  // Android native adapter contract: only one still JPEG is delivered, before
  // the relay can acknowledge accept. It must survive that narrow window.
  await phone.evaluate(() => {
    const c = document.createElement('canvas')
    c.width = 320
    c.height = 420
    const ctx = c.getContext('2d')
    ctx.fillStyle = '#20bf24'
    ctx.fillRect(0, 0, c.width, c.height)
    window.nativeStops = 0
    window.TapSkipNative = {
      startShare() {
        window.tapSkipFrame(c.toDataURL('image/jpeg').split(',')[1], 1)
      },
      stopShare() {
        window.nativeStops++
      },
    }
  })
  await start(desk, phone)
  await el(phone, 'screen').click()
  await desk.waitForFunction(() => document.querySelector('.room')?.dataset.frames === '1')
  const jpeg = await sample(desk)
  assert.deepEqual(jpeg.slice(0, 2), [320, 420])
  assert(jpeg[3] > 150)
  await el(desk, 'stop').click()
  await finish(desk, phone)
  assert.equal(await phone.evaluate(() => window.nativeStops), 1)
  console.log('PASS simulated Android single early JPEG callback, stopShare exactly once')
  // Preserve the first Annex B key while the host waits for the relay's view event.
  await phone.evaluate(async () => {
    const c = document.createElement('canvas')
    c.width = 360
    c.height = 640
    const ctx = c.getContext('2d')
    ctx.fillStyle = '#8d1680'
    ctx.fillRect(0, 0, c.width, c.height)
    const packets = []
    const encoder = new VideoEncoder({
      output(chunk) {
        const data = new Uint8Array(chunk.byteLength)
        chunk.copyTo(data)
        packets.push([btoa(String.fromCharCode(...data)), chunk.type === 'key' ? 2 : 3])
      },
      error(e) {
        throw e
      },
    })
    encoder.configure({
      codec: 'avc1.42E028',
      width: c.width,
      height: c.height,
      latencyMode: 'realtime',
      avc: { format: 'annexb' },
    })
    for (let i = 0; i < 2; i++) {
      const f = new VideoFrame(c, { timestamp: i * 33333 })
      encoder.encode(f, { keyFrame: i === 0 })
      f.close()
    }
    await encoder.flush()
    encoder.close()
    window.TapSkipNative = {
      supportsAVC: true,
      startShare(preferAVC) {
        window.preferAVC = preferAVC
        for (const args of packets) window.tapSkipFrame(...args)
      },
      stopShare() {
        window.nativeStops++
      },
    }
  })
  await start(desk, phone)
  await el(phone, 'screen').click()
  await desk.waitForFunction(() => document.querySelector('.room')?.dataset.codec === 'H.264')
  assert(await phone.evaluate(() => window.preferAVC))
  const avc = await sample(desk)
  assert.deepEqual(avc.slice(0, 2), [360, 640])
  assert(avc[2] > 115 && avc[3] < 64)
  await phone.evaluate(() => window.tapSkipEnded('系统已停止'))
  await finish(desk, phone)
  assert.equal(await phone.evaluate(() => window.nativeStops), 2)
  console.log('PASS simulated Android Annex B key plus delta before accept, system stop')
  // Close the viewer connection repeatedly and require a new grant each time.
  for (let i = 0; i < 5; i++) {
    await start(phone, desk)
    await el(desk, 'board').click()
    await drawing(phone)
    await state(phone, 'view')
    await el(phone, 'ask').click()
    await el(desk, 'grant').click()
    await state(phone, 'control')
    await phone.context().setOffline(true)
    await state(desk, 'ended')
    await state(phone, 'ended')
    await phone.context().setOffline(false)
    await ready(phone)
    await finish(desk, phone)
    await el(phone, 'request').waitFor()
  }
  console.log('PASS 5/5 disconnects with fresh approval and capability reset')
  await el(other, 'logout').click()
  await el(other, 'user').waitFor()
  await el(desk, 'logout').click()
  await el(desk, 'user').waitFor()
  assert.equal(await rows.count(), 0)
  assert.deepEqual(faults, [])
  console.log('PASS three independent browser profiles, no page errors')
} catch (err) {
  for (const [i, p] of pages.entries())
    if (!p.isClosed()) console.error(i, (await p.locator('body').innerText()).slice(0, 400))
  throw err
} finally {
  await browser?.close()
  server.kill('SIGTERM')
  await serverExit
  await rm(data, { recursive: true, force: true })
}
