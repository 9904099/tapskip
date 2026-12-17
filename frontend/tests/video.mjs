import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { chromium } from 'playwright-core'
import ts from 'typescript'

const source = await readFile(new URL('../src/live/video.ts', import.meta.url), 'utf8')
const { outputText } = ts.transpileModule(source, {
  compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext },
})
const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH || '/usr/bin/chromium' })
try {
  const context = await browser.newContext({ offline: true })
  const page = await context.newPage()
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  // A local secure context for WebCodecs. No server or test bundle on disk.
  await page.goto(new URL('../tsconfig.json', import.meta.url).href)
  await page.setContent('<!doctype html><title>TapSkip loopback</title>')
  const session = await page.context().newCDPSession(page)
  await session.send('Emulation.setFocusEmulationEnabled', { enabled: false })
  const other = await page.context().newPage()
  await other.bringToFront()
  const result = await page.evaluate(async code => {
    // Headless Chromium may keep both tabs visible. Explicitly suspend animation callbacks too.
    window.requestAnimationFrame = () => 0
    const url = URL.createObjectURL(new Blob([code], { type: 'text/javascript' }))
    const { publish, receiver } = await import(url)
    URL.revokeObjectURL(url)
    const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
    const board = document.createElement('canvas'), display = document.createElement('canvas')
    const paint = board.getContext('2d'), read = display.getContext('2d', { willReadFrequently: true })
    const pixel = () => read.getImageData(12, 12, 1, 1).data
    function draw(w, h, color) {
      board.width = w
      board.height = h
      paint.fillStyle = color
      paint.fillRect(0, 0, w, h)
    }
    const failures = []
    function check(ok, reason) { if (!ok) throw new Error(reason) }
    async function until(label, test) {
      const end = performance.now() + 4000
      while (!test()) {
        check(!failures.length && performance.now() < end, `${label}: ${failures.join(', ') || 'timeout'}`)
        await sleep(20)
      }
    }
    const records = [], burst = []
    async function run(mode) {
      const avc = mode === 'avc'
      draw(1920, 1080, 'red')
      const times = [], sent = [], received = []
      const fail = reason => failures.push(reason)
      const player = receiver(display, codec => { received.push(codec); times.push(performance.now()) }, fail)
      let largest = 0, lastPacket
      const stop = publish(board, (codec, data) => {
        if (!data.length || data.length > 2 * 1024 * 1024) fail('size')
        if (codec === 2) {
          const nal = []
          for (let i = 2; i < data.length - 1; i++) {
            if (!data[i - 2] && !data[i - 1] && data[i] === 1) nal.push(data[i + 1] & 31)
          }
          if (![7, 8, 5].every(n => nal.includes(n))) fail('key missing SPS/PPS/IDR')
        }
        largest = Math.max(largest, data.length)
        sent.push(codec)
        lastPacket = [codec, data]
        if (avc && burst.length < 12) burst.push(lastPacket)
        player.push(codec, data)
      }, fail, mode === 'forceJPEG')
      await until('first frame', () => times.length)
      check(display.width === 1920 && display.height === 1080 && pixel()[0] > 200, '1080p red')
      check(received[0] === (avc ? 2 : 1), `unexpected first codec ${received[0]}`)
      let x = 0
      const motion = setInterval(() => {
        paint.fillStyle = 'blue'
        paint.fillRect(x++ * 8, 0, 24, 120)
      }, 30)
      await sleep(avc ? 2200 : 550)
      clearInterval(motion)
      const fps = (times.length - 1) * 1000 / (times.at(-1) - times[0])
      const keys = received.filter(c => c === 2).length
      check(pixel()[2] > 200 && fps > (avc ? 15 : 2), `motion ${fps}`)
      if (avc) check(keys >= 2 && received.includes(3), 'key cadence')
      else check(received.every(c => c === 1), 'JPEG only')
      check(received.every((c, i) => c === sent[i]), 'delayed output codec')
      records.push({ mode, fps: +fps.toFixed(1), frames1080p: times.length, keys, largest })
      draw(361, 641, 'lime')
      await until('portrait resize', () => display.width === 360 && display.height === 640 && pixel()[1] > 200)
      stop()
      player.stop()
      const count = sent.length + received.length
      player.push(...lastPacket)
      await sleep(150)
      check(count === sent.length + received.length && pixel()[3] === 0, 'late callback')
    }
    await run('avc')
    const recovered = []
    const backlog = receiver(display, c => recovered.push(c), reason => failures.push(reason))
    burst.forEach(packet => backlog.push(...packet))
    await sleep(100)
    check(!recovered.length, 'overloaded queue retained stale frames')
    backlog.push(...burst[0])
    await until('single key recovery', () => recovered[0] === 2)
    backlog.stop()
    await run('forceJPEG')
    const original = window.VideoEncoder
    window.VideoEncoder = undefined
    await run('noWebCodecs')
    window.VideoEncoder = original

    // A manually delivered single static frame exercises the MediaStream path without system capture.
    draw(640, 360, 'blue')
    const stream = board.captureStream(0), [track] = stream.getVideoTracks()
    const ended = []
    let staticFrames = 0
    const player = receiver(display, () => staticFrames++, reason => failures.push(reason))
    const stop = publish(stream, player.push, reason => ended.push(reason))
    track.requestFrame()
    paint.fillRect(0, 0, 640, 360)
    await until('static video', () => staticFrames >= 5 || ended.length)
    check(!ended.length && display.width === 640 && pixel()[2] > 200, 'stream output')
    track.dispatchEvent(new Event('ended'))
    stop()
    player.stop()
    const finalCount = staticFrames
    await sleep(200)
    check(ended.length === 1 && ended[0].includes('结束') && track.readyState === 'ended', 'track release')
    check(staticFrames === finalCount && !failures.length, `unexpected callbacks ${failures}`)
    return { records, recovered, staticFrames, ended, track: track.readyState, focused: document.hasFocus() }
  }, outputText)
  assert.deepEqual(errors, [])
  console.log(browser.version(), result)
} finally { await browser.close() }
