// Measures the desktop host pipeline (capture → WebCodecs H.264 → base64 →
// Wails binding) with a moving 1920×1080 canvas and stubbed Go bindings.
// Not part of `make check`; run `make measure` and compare fps / bitrate.
//   node tests/measure-host.mjs [seconds] [level]
import { chromium } from 'playwright-core'

const seconds = Number(process.argv[2] || 5)
const level = process.argv[3] || 'high'
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
try {
  const page = await browser.newPage()
  await page.addInitScript(() => {
    window.__units = []
    window.__listeners = []
    window.runtime = {
      EventsOn(_name, callback) {
        window.__listeners.push(callback)
        return () => {}
      },
    }
    window.__emit = (signal) => window.__listeners.forEach((callback) => callback(signal))
    const ok = async () => {}
    window.go = {
      main: {
        Desktop: {
          PadRelayLogin: async () => ({ username: 'm', server: 'http://x', devices: [] }),
          PadRelayDevices: async () => ({ username: 'm', server: 'http://x', devices: [] }),
          PadRelayHostStart: async (width, height, h264) => ({ id: 'pc-m', name: 'm', width, height, h264 }),
          PadRelayHostVideo: async (data) => {
            window.__units.push({ at: performance.now(), bytes: Math.floor((data.length * 3) / 4) })
          },
          PadRelayHostSnapshot: ok,
          PadRelayHostMeta: ok,
          PadRelayHostStop: ok,
          PadRelayLogout: ok,
          PadRelayConsole: async () => 'about:blank',
        },
      },
    }
  })
  await page.goto(new URL('../cmd/desktop/ui/index.html', import.meta.url).href)
  await page.fill('#server', 'http://x')
  await page.fill('#username', 'm')
  await page.fill('#password', 'm')
  await page.click('#login-button')
  await page.locator('#devices-view:not([hidden])').waitFor()
  await page.evaluate(() => {
    const canvas = document.createElement('canvas')
    canvas.width = 1920
    canvas.height = 1080
    const context = canvas.getContext('2d')
    let frame = 0
    window.setInterval(() => {
      frame++
      context.fillStyle = `hsl(${frame % 360} 40% 30%)`
      context.fillRect(0, 0, 1920, 1080)
      context.fillStyle = '#fff'
      context.font = '96px sans-serif'
      context.fillText(String(frame), 100 + ((frame * 12) % 1500), 540)
    }, 16)
    const stream = canvas.captureStream(60)
    Object.defineProperty(navigator.mediaDevices, 'getDisplayMedia', { configurable: true, value: async () => stream })
  })
  await page.click('#host-toggle')
  await page.waitForFunction(() => document.querySelector('#host-toggle').dataset.mode)
  const mode = await page.evaluate(() => document.querySelector('#host-toggle').dataset.mode)
  await page.evaluate((level) => {
    window.__emit({ type: 'quality', level, max: 1920 })
    window.__emit({ type: 'start', watching: true })
  }, level)
  await page.waitForTimeout(1000) // warm-up
  const t0 = await page.evaluate(() => performance.now())
  await page.waitForTimeout(seconds * 1000)
  const result = await page.evaluate((t0) => {
    const units = window.__units.filter((u) => u.at >= t0)
    const span = (units.at(-1)?.at - units[0]?.at) / 1000 || 1
    const bytes = units.reduce((sum, u) => sum + u.bytes, 0)
    return { frames: units.length, fps: +(units.length / span).toFixed(1), mbps: +((bytes * 8) / span / 1e6).toFixed(2) }
  }, t0)
  console.log(JSON.stringify({ browser: browser.version(), mode, level, size: '1920x1080', seconds, ...result }))
} finally {
  await browser.close()
}
