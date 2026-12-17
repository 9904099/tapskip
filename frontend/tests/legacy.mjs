import { strict as assert } from 'node:assert'
import { readFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'
import ts from 'typescript'

const root = fileURLToPath(new URL('../../', import.meta.url))
const code = await readFile(root + 'frontend/src/live/padrelay.ts', 'utf8')
const { outputText } = ts.transpileModule(code, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
})
const { parsePadRelay } = await import(
  'data:text/javascript;base64,' + Buffer.from(outputText).toString('base64')
)
const phone = {
  id: 'PHONE-01',
  name: '测试手机',
  online: true,
  caps: ['touch', 'h264', 'unknown', 'touch'],
  width: 1080,
  height: 2248,
  lan: 'discard-me',
  rooted: true,
  canShare: true,
}
const pad = {
  id: 'TABLET-01',
  name: 'Android 平板',
  caps: ['h264-au', 'need_auth', 'rtc2', 'dc'],
  online: false,
  age: 80,
}
const rest = parsePadRelay(JSON.stringify({ account: 'omitted', devices: [phone, pad] }))
assert.equal(rest.length, 2)
assert.deepEqual(rest, parsePadRelay(JSON.stringify({ t: 'devices', list: [phone, pad] })))
assert.deepEqual(rest[0], {
  id: 'PHONE-01',
  name: '测试手机',
  seen: '在线',
  capabilities: ['H.264', '触控声明'],
  size: '1080 × 2248',
})
assert.equal(rest[1].seen, '离线')
assert(rest[1].capabilities.includes('需在设备确认'))
assert.deepEqual(parsePadRelay('{"devices":[{"id":"p1","caps":null}]}')[0], {
  id: 'p1',
  name: 'p1',
  seen: '未知',
  size: '尺寸未知',
  capabilities: [],
})
for (const invalid of [
  null,
  {},
  [],
  { devices: [] },
  { t: 'other', list: [phone] },
  { devices: [phone, phone] },
  { devices: [{ id: 'bad\nentry' }] },
  { devices: [{ id: 'x'.repeat(130) }] },
  { devices: Array(129).fill(phone) },
  { devices: [phone], x: 'a'.repeat(262144) },
]) {
  assert.throws(() => parsePadRelay(JSON.stringify(invalid)))
}
assert.throws(() => parsePadRelay('not a list'))
console.log(
  'PASS PadRelay inventory: REST and WS, allowlisted fields, offline, missing capabilities, duplicate and malformed records, size limits',
)

// The local client entry is tested with fake Wails bindings. The fake console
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
          PadRelayHostStart: async (width, height) => {
            window.__calls.push(['host-start', width, height])
            return { id: 'pc-test', name: '测试PC', width, height }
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
  const entry = new URL('../../cmd/desk2/launcher/index.html', import.meta.url).href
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
  await page.evaluate(() => {
    const canvas = document.createElement('canvas')
    canvas.width = 64
    canvas.height = 48
    const context = canvas.getContext('2d')
    context.fillStyle = '#0a736a'
    context.fillRect(0, 0, 64, 48)
    const stream = canvas.captureStream(5)
    if (!navigator.mediaDevices) {
      Object.defineProperty(navigator, 'mediaDevices', { configurable: true, value: {} })
    }
    Object.defineProperty(navigator.mediaDevices, 'getDisplayMedia', {
      configurable: true,
      value: async () => stream,
    })
  })
  await page.click('#host-toggle')
  await page.waitForFunction(() => (window.__hostFrames || 0) > 0)
  const hostOn = await page.evaluate(() => ({
    calls: window.__calls,
    badge: document.querySelector('#mode-badge').textContent,
    label: document.querySelector('#host-toggle').textContent,
  }))
  assert(hostOn.calls.some((call) => call[0] === 'host-start'))
  assert(hostOn.badge.includes('被控中'))
  assert.equal(hostOn.label, '停止被控')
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
    'PASS PC client entry: PadRelay login, device list, snapshot console, host setting/snapshots/stop, logout and remembered server (stubbed bindings)',
  )
} finally {
  await browser.close()
  await new Promise((resolve) => consoleServer.close(resolve))
}
