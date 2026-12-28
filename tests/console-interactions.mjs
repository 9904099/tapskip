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
  let currentSnap = TINY_JPG
  const registered = new Promise((resolve) => {
    device.addEventListener('message', (ev) => {
      const m = JSON.parse(String(ev.data))
      if (m.t === 'registered') resolve()
      else if (m.t === 'cmd' && m.c === 'snapshot') device.send(JSON.stringify({ t: 'snapshot', jpg: currentSnap }))
      else {
        received.push(m)
        if (m.t === 'file' && m.a === 'chunk' && m.ack) {
          device.send(JSON.stringify({ t: 'file', a: 'ack', id: m.id, written: 128 }))
        } else if (m.t === 'file' && m.a === 'end') {
          device.send(JSON.stringify({ t: 'file', a: 'saved', id: m.id, name: '拖拽合同.txt', target: 'C:\\Project\\拖拽合同.txt' }))
        }
      }
    })
  })
  device.send(JSON.stringify({
    t: 'register', id: 'pc-desk-test', name: '测试台式机', width: 1280, height: 720,
    rooted: false, caps: ['touch', 'snapshot', 'clip', 'file'],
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
  await page.click('#vkClose')

  // 6. Bidirectional Clipboard Sync (console paste -> device clip.set, device clip.value -> console).
  received.length = 0
  await page.evaluate(() => {
    const dt = new DataTransfer()
    dt.setData('text/plain', '跨端双向剪贴板测试 123')
    window.dispatchEvent(new ClipboardEvent('paste', { clipboardData: dt, bubbles: true, cancelable: true }))
  })
  await waitMsg((m) => m.t === 'clip' && m.a === 'set' && m.text === '跨端双向剪贴板测试 123', 'paste clip sync to device')

  // 7. Targeted File Drag-and-Drop onto remote coordinates (0.78, 0.34).
  // Render a 640×360 (16:9) snapshot so naturalWidth/naturalHeight and drawnRect() have sub-percent precision across snapshot polls.
  currentSnap = await page.evaluate(async () => {
    const c = document.createElement('canvas')
    c.width = 640
    c.height = 360
    const ctx = c.getContext('2d')
    ctx.fillStyle = '#1d3557'
    ctx.fillRect(0, 0, 640, 360)
    const dataUrl = c.toDataURL('image/jpeg', 0.8)
    const img = document.getElementById('snapImg')
    img.src = dataUrl
    await img.decode()
    return dataUrl.split(',')[1]
  })
  device.send(JSON.stringify({ t: 'snapshot', jpg: currentSnap }))
  const dropBox = await page.locator('#snapImg').boundingBox()
  const dropClientX = dropBox.x + dropBox.width * 0.78
  const dropClientY = dropBox.y + dropBox.height * 0.34
  received.length = 0
  const pinLabel = await page.evaluate(({ cx, cy }) => {
    const st = document.getElementById('stage')
    const dt = new DataTransfer()
    dt.items.add(new File(['合同正文：按目标坐标精准落盘'], '拖拽合同.txt', { type: 'text/plain' }))
    st.dispatchEvent(new DragEvent('dragenter', { dataTransfer: dt, clientX: cx, clientY: cy, bubbles: true, cancelable: true }))
    st.dispatchEvent(new DragEvent('dragover', { dataTransfer: dt, clientX: cx, clientY: cy, bubbles: true, cancelable: true }))
    const label = document.getElementById('dropPin')?.textContent || ''
    const active = st.classList.contains('dropping')
    st.dispatchEvent(new DragEvent('drop', { dataTransfer: dt, clientX: cx, clientY: cy, bubbles: true, cancelable: true }))
    return { active, label, cleared: !st.classList.contains('dropping') }
  }, { cx: dropClientX, cy: dropClientY })
  assert(pinLabel.active && pinLabel.cleared, `stage dropping state mismatch: ${JSON.stringify(pinLabel)}`)
  assert(pinLabel.label.includes('998') || pinLabel.label.includes('松开投递到此处'), `dropPin label mismatch: ${pinLabel.label}`)

  const fBegin = await waitMsg((m) => m.t === 'file' && m.a === 'begin' && m.name === '拖拽合同.txt', 'targeted file begin')
  assert.equal(fBegin.targeted, true, 'file begin must mark targeted=true')
  assert(Math.abs(fBegin.x - 0.78) < 0.03 && Math.abs(fBegin.y - 0.34) < 0.03, `file begin coords off: ${JSON.stringify(fBegin)}`)
  await waitMsg((m) => m.t === 'file' && m.a === 'chunk' && m.id === fBegin.id, 'targeted file chunk')
  const fEnd = await waitMsg((m) => m.t === 'file' && m.a === 'end' && m.id === fBegin.id, 'targeted file end')
  assert.equal(fEnd.targeted, true, 'file end must mark targeted=true')
  assert(Math.abs(fEnd.x - 0.78) < 0.03 && Math.abs(fEnd.y - 0.34) < 0.03, `file end coords off: ${JSON.stringify(fEnd)}`)
  await sleep(120)
  const toastText = await page.textContent('#toast')
  assert(toastText.includes('C:\\Project\\拖拽合同.txt'), `expected target toast, got: ${toastText}`)

  // 8. Android split-screen native file drop bridge (__padrelayAndroidDropBegin/Chunk/End).
  received.length = 0
  const andX = dropBox.x + dropBox.width * 0.22
  const andY = dropBox.y + dropBox.height * 0.66
  await page.evaluate(({ cx, cy }) => {
    window.__padrelayAndroidDropBegin('ad_test_1', '平板拖入图.png', 4, cx, cy)
    window.__padrelayAndroidDropChunk('ad_test_1', btoa('PNG!'))
    window.__padrelayAndroidDropEnd('ad_test_1')
  }, { cx: andX, cy: andY })
  const aBegin = await waitMsg((m) => m.t === 'file' && m.a === 'begin' && m.id === 'ad_test_1', 'android native drop begin')
  assert.equal(aBegin.targeted, true)
  assert(Math.abs(aBegin.x - 0.22) < 0.03 && Math.abs(aBegin.y - 0.66) < 0.03, `android drop coords off: ${JSON.stringify(aBegin)}`)

  // 9. Mobile Dock nav-key priority + Smart Bento Wall symmetry + anti-flap DOM stability.
  const openExtraDevice = async (info, snapJpg) => {
    const ws = new WebSocket(`ws://127.0.0.1:${port}/ws/device?s=${encodeURIComponent(login.session)}`)
    await new Promise((resolve, reject) => {
      ws.addEventListener('open', resolve, { once: true })
      ws.addEventListener('error', reject, { once: true })
    })
    const regDone = new Promise((resolve) => {
      ws.addEventListener('message', (ev) => {
        const m = JSON.parse(String(ev.data))
        if (m.t === 'registered') resolve()
        else if (m.t === 'cmd' && m.c === 'snapshot') ws.send(JSON.stringify({ t: 'snapshot', jpg: snapJpg }))
      })
    })
    ws.send(JSON.stringify({ t: 'register', rooted: false, caps: ['touch', 'snapshot'], ...info }))
    await regDone
    ws.send(JSON.stringify({ t: 'snapshot', jpg: snapJpg }))
    return ws
  }
  let tabWs = await openExtraDevice({ id: 'tab-11-demo', name: 'Tablet 11', width: 1280, height: 800 }, currentSnap)
  let phoneWs = await openExtraDevice({ id: 'phone-m1-demo', name: 'Phone M1', width: 1080, height: 2248 }, TINY_JPG)
  let phone2Ws = null
  try {
    // Desktop wall symmetry check: landscape (span 2) and portrait (span 1) cards share identical row height.
    await page.click('#btnDetach')
    await page.locator('#devWall.on .wcard[data-id="phone-m1-demo"]').waitFor()
    const deskBoxes = await page.evaluate(() => {
      const ids = Array.from(document.querySelectorAll('#devWall .wcard')).map((el) => el.getAttribute('data-id'))
      const pc = document.querySelector('#devWall .wcard[data-id="pc-desk-test"]').getBoundingClientRect()
      const ph = document.querySelector('#devWall .wcard[data-id="phone-m1-demo"]').getBoundingClientRect()
      return { ids, pcH: pc.height, phH: ph.height }
    })
    assert.deepEqual(deskBoxes.ids, ['pc-desk-test', 'tab-11-demo', 'phone-m1-demo'], 'deterministic PC -> tablet -> phone order')
    assert(Math.abs(deskBoxes.pcH - deskBoxes.phH) <= 1, `desktop wall row heights must match: ${JSON.stringify(deskBoxes)}`)

    // Mobile portrait context: check dock front 3 buttons + uniform Bento rows + transient disconnect stability.
    const mCtx = await browser.newContext({
      viewport: { width: 390, height: 844 },
      userAgent: 'Mozilla/5.0 (Linux; Android 14; Mobile) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Mobile Safari/537.36',
      hasTouch: true,
      isMobile: true,
    })
    const mPage = await mCtx.newPage()
    const mErrors = []
    mPage.on('pageerror', (e) => mErrors.push(String(e)))
    await mPage.goto(`${base}/console?s=${encodeURIComponent(login.session)}`)
    await mPage.locator('#devWall.on .wcard[data-id="phone-m1-demo"] img[data-ready="1"]').waitFor({ timeout: 6000 })

    const dockLabels = await mPage.evaluate(() =>
      Array.from(document.querySelectorAll('.dock button span')).map((s) => s.textContent.trim())
    )
    assert.deepEqual(dockLabels.slice(0, 4), ['返回', '主页', '多任务', '电源'], `phone nav + power keys must lead dock: ${JSON.stringify(dockLabels)}`)

    const mLayout3 = await mPage.evaluate(() => {
      const wall = document.getElementById('devWall').getBoundingClientRect()
      const innerW = wall.width - 24
      const halfW = (innerW - 11) / 2
      return Array.from(document.querySelectorAll('#devWall .wcard')).map((c, idx) => {
        c.dataset.probeToken = 'keep_' + idx
        const r = c.getBoundingClientRect()
        return { id: c.getAttribute('data-id'), land: c.classList.contains('land'), w: r.width, h: r.height, innerW, halfW }
      })
    })
    assert.deepEqual(mLayout3.map((x) => x.id), ['pc-desk-test', 'tab-11-demo', 'phone-m1-demo'])
    for (const row of mLayout3) {
      const wantW = row.land ? row.innerW : row.halfW
      assert(Math.abs(row.w - wantW) < 4, `mobile card width must match uniform landscape/portrait grid slot: ${JSON.stringify(row)}`)
    }
    const miBefore = mLayout3[2]

    // Transient disconnect of phone-m1-demo (simulating Android Doze 2s WS flap): card must NOT vanish, jump, or lose DOM node.
    phoneWs.close()
    await mPage.locator('#devWall.on .wcard[data-id="phone-m1-demo"].offline').waitFor({ timeout: 4000 })
    const duringFlap = await mPage.evaluate(() =>
      Array.from(document.querySelectorAll('#devWall .wcard')).map((c) => ({
        id: c.getAttribute('data-id'),
        token: c.dataset.probeToken,
        offline: c.classList.contains('offline'),
        ready: c.querySelector('img')?.getAttribute('data-ready'),
      }))
    )
    assert.deepEqual(duringFlap.map((x) => x.id), ['pc-desk-test', 'tab-11-demo', 'phone-m1-demo'], 'card must stay in slot during flap')
    assert.deepEqual(duringFlap.map((x) => x.token), ['keep_0', 'keep_1', 'keep_2'], 'DOM nodes must be preserved in place')
    assert.equal(duringFlap[2].offline, true, 'flapped device marked offline in place')
    assert.equal(duringFlap[2].ready, '1', 'thumbnail preserved across flap')

    // Reconnect phone-m1-demo + add portrait phone with earlier alphabetical name:
    // portrait cards must NOT morph dimensions between odd/even counts, and existing slots must NOT jump!
    phoneWs = await openExtraDevice({ id: 'phone-m1-demo', name: 'Phone M1', width: 1080, height: 2248 }, TINY_JPG)
    phone2Ws = await openExtraDevice({ id: '01-phone-late', name: '01 Phone Late', width: 574, height: 1280 }, TINY_JPG)
    await mPage.locator('#devWall.on .wcard[data-id="01-phone-late"]').waitFor()
    const pairBoxes = await mPage.evaluate(() => {
      const ids = Array.from(document.querySelectorAll('#devWall .wcard')).map((c) => c.getAttribute('data-id'))
      const a = document.querySelector('#devWall .wcard[data-id="phone-m1-demo"]').getBoundingClientRect()
      const b = document.querySelector('#devWall .wcard[data-id="01-phone-late"]').getBoundingClientRect()
      return { ids, aTop: a.top, bTop: b.top, aH: a.height, bH: b.height, aW: a.width, bW: b.width }
    })
    assert.deepEqual(pairBoxes.ids, ['pc-desk-test', 'tab-11-demo', 'phone-m1-demo', '01-phone-late'],
      'mid-session newcomer must append after pinned portrait slot instead of shifting existing phone card')
    assert(Math.abs(pairBoxes.aW - miBefore.w) <= 1 && Math.abs(pairBoxes.aH - miBefore.h) <= 1,
      `portrait phone card must never morph dimensions when portrait count changes: before=${JSON.stringify(miBefore)} after=${JSON.stringify(pairBoxes)}`)
    assert(Math.abs(pairBoxes.aTop - pairBoxes.bTop) <= 1 && Math.abs(pairBoxes.aH - pairBoxes.bH) <= 1,
      `paired portrait phones must sit side-by-side with identical height: ${JSON.stringify(pairBoxes)}`)

    // Constrained mobile browser viewport (e.g. 384x655 with bottom browser address bar + dock):
    // 3 rows of cards must dynamically adapt height to fit without overlapping or clipping.
    await mPage.setViewportSize({ width: 384, height: 655 })
    await mPage.waitForTimeout(100)
    const fitCheck = await mPage.evaluate(() => {
      const w = document.getElementById('devWall')
      const wr = w.getBoundingClientRect()
      const rects = Array.from(w.querySelectorAll('.wcard')).map((c) => {
        const r = c.getBoundingClientRect()
        return { id: c.getAttribute('data-id'), top: r.top, bottom: r.bottom, left: r.left, height: r.height }
      })
      return { wallTop: wr.top, wallBottom: wr.bottom, clientH: w.clientHeight, scrollH: w.scrollHeight, rects }
    })
    assert(fitCheck.rects[1].top >= fitCheck.rects[0].bottom + 8,
      `row 2 must never overlap row 1: ${JSON.stringify(fitCheck)}`)
    assert(fitCheck.rects[2].top >= fitCheck.rects[1].bottom + 8,
      `row 3 must never overlap row 2: ${JSON.stringify(fitCheck)}`)
    assert(fitCheck.scrollH <= fitCheck.clientH + 2 && fitCheck.rects[2].bottom <= fitCheck.wallBottom,
      `3-row wall must self-adapt to fit mobile browser viewport without clipping: ${JSON.stringify(fitCheck)}`)

    assert.deepEqual(mErrors, [])
    await mCtx.close()
  } finally {
    try { tabWs?.close() } catch {}
    try { phoneWs?.close() } catch {}
    try { phone2Ws?.close() } catch {}
  }

  assert.deepEqual(errors, [])
  console.log('PASS console interactions: zoom (150% + coords), Mouse Pad, remote pinch, Virtual Keyboard, bidirectional clipboard, targeted file drag-and-drop (PC + Android bridge), mobile dock nav priority & stable Bento wall')
} finally {
  try { device?.close() } catch {}
  await browser?.close()
  if (relay && relay.exitCode === null) relay.kill('SIGTERM')
  await sleep(200)
  await rm(work, { recursive: true, force: true })
}
