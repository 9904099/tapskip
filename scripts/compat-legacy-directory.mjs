import { strict as assert } from 'node:assert'
import { spawn, spawnSync } from 'node:child_process'
import { once } from 'node:events'
import { cp, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { createServer } from 'node:net'
import { fileURLToPath } from 'node:url'
import { createInterface } from 'node:readline'

// Isolated old PadRelay fixture: copy the old server, add the optional
// directory exporter template, connect a synthetic old device over /ws/device,
// then verify TapSkip's authenticated read-only directory feed.
const root = fileURLToPath(new URL('../', import.meta.url))
const oldSrc = process.env.PADRELAY_SERVER || ''
const hubBin = root + 'out/v2/TapSkip-Hub-linux-x64'
const work = await mkdtemp(root + 'build/compat-legacy-')
const feed = work + '/feed'
const children = []
let device
const freePort = () => new Promise((resolve, reject) => {
  const s = createServer()
  s.once('error', reject)
  s.listen(0, '127.0.0.1', () => {
    const { port } = s.address()
    s.close(() => resolve(port))
  })
})
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
async function waitFor(url, timeout = 8000) {
  const end = Date.now() + timeout
  for (;;) {
    try {
      const r = await fetch(url)
      if (r.ok) return r
    } catch {}
    if (Date.now() > end) throw Error(`timeout waiting for ${url}`)
    await sleep(100)
  }
}
async function waitLine(proc, needle, timeout = 8000) {
  const lines = createInterface({ input: proc.stdout })
  let lineTimer
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => { clearTimeout(lineTimer); reject(Error(`timeout waiting for ${needle}`)) }, timeout)
    lineTimer = lines.on('line', (line) => {
      if (line.includes(needle)) {
        clearTimeout(timer)
        resolve(line)
      }
    })
    proc.once('exit', (code) => {
      clearTimeout(timer)
      if (code !== null) reject(Error(`${needle} process exited ${code}`))
    })
  })
}
function stop(proc) {
  if (proc && proc.exitCode === null) proc.kill('SIGTERM')
}
try {
  await cp(oldSrc, work + '/old', { recursive: true })
  await cp(root + 'compat/padrelay/directory.go.in', work + '/old/directory.go')
  await cp(root + 'compat/padrelay/directory_test.go.in', work + '/old/directory_test.go')
  const mainPath = work + '/old/main.go'
  let main = await readFile(mainPath, 'utf8')
  const marker = '\th := &Hub{\n\t\tdevices:  make(map[string]*Device),\n\t\tcontrols: make(map[*WSConn]*controlState),\n\t\tcfg:      cfg,\n\t\taccounts: accounts,\n\t}\n'
  assert.equal(main.split(marker).length, 2, 'old server Hub initializer marker not found exactly once')
  assert(!main.includes('startDirectory(h)'))
  await writeFile(mainPath, main.replace(marker, marker + '\tstartDirectory(h)\n'))

  const build = spawnSync('go', ['build', '-o', 'server', '.'], {
    cwd: work + '/old',
    encoding: 'utf8',
    env: { ...process.env, GOTOOLCHAIN: 'local' },
  })
  assert.equal(build.status, 0, `old server build failed: ${build.stderr || build.stdout}`)

  await mkdir(feed)
  const oldPort = await freePort()
  const old = spawn(work + '/old/server', [], {
    cwd: work + '/old',
    env: {
      ...process.env,
      PADRELAY_ADDR: `127.0.0.1:${oldPort}`,
      PADRELAY_ACCOUNTS: work + '/old-accounts.json',
      PADRELAY_WEB_DIR: work + '/old/web',
      PADRELAY_SECRET: 'compat-directory-test',
      TAPSKIP_DIRECTORY_PATH: feed,
      TAPSKIP_DIRECTORY_OWNER: 'oldowner',
      TAPSKIP_DIRECTORY_READER: 'reader',
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  children.push(old)
  let oldLog = ''
  old.stdout.on('data', (b) => (oldLog += b.toString()))
  old.stderr.on('data', (b) => (oldLog += b.toString()))
  await waitFor(`http://127.0.0.1:${oldPort}/health`)

  const register = await fetch(`http://127.0.0.1:${oldPort}/api/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: 'oldowner', password: 'oldpass123' }),
  })
  assert.equal(register.status, 200, await register.text())

  device = new WebSocket(`ws://127.0.0.1:${oldPort}/ws/device`)
  await new Promise((resolve, reject) => {
    device.addEventListener('open', resolve, { once: true })
    device.addEventListener('error', reject, { once: true })
  })
  const registered = new Promise((resolve, reject) => {
    device.addEventListener('message', (event) => {
      if (String(event.data).includes('"t":"registered"')) resolve()
    })
    device.addEventListener('error', reject, { once: true })
  })
  device.send(JSON.stringify({
    t: 'register', username: 'oldowner', password: 'oldpass123',
    id: 'old-phone-01', name: '旧手机', width: 1080, height: 2400,
    rooted: false, caps: ['h264', 'touch'],
  }))
  await registered
  const heartbeat = setInterval(() => { try { device.send('{"t":"heartbeat"}') } catch {} }, 1000)

  let snapshot
  const feedEnd = Date.now() + 15000
  while (Date.now() < feedEnd) {
    try {
      const raw = await readFile(feed + '/padrelay-v1.json', 'utf8')
      const parsed = JSON.parse(raw)
      if (parsed.devices?.length) { snapshot = { raw, parsed }; break }
    } catch {}
    await sleep(200)
  }
  assert(snapshot, `old server did not export a device directory: ${oldLog.slice(-1000)}`)
  const row = snapshot.parsed.devices[0]
  assert.equal(snapshot.parsed.version, 1)
  assert.equal(snapshot.parsed.reader, 'reader')
  assert.equal(row.id, 'old-phone-01')
  assert.equal(row.name, '旧手机')
  assert.equal(row.online, true)
  assert.equal(row.width, 1080)
  assert.equal(row.height, 2400)
  assert.deepEqual(row.caps, ['h264', 'touch'])
  for (const secret of ['oldpass123', 'private-field', 'oldowner', 'rooted', 'lan_ip']) {
    assert(!snapshot.raw.includes(secret), `feed leaked ${secret}`)
  }

  // Create the TapSkip reader account first, then restart in directory mode.
  const hubData = work + '/hub-data'
  const hub1 = spawn(hubBin, ['-listen', '127.0.0.1:0', '-data', hubData, '-signup'], {
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  children.push(hub1)
  const url1 = (await waitLine(hub1, 'TAPSKIP_URL=')).slice('TAPSKIP_URL='.length)
  const createReader = await fetch(url1 + '/api/register', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Origin: url1 },
    body: JSON.stringify({ username: 'reader', password: 'reader-test-pass' }),
  })
  assert.equal(createReader.status, 200, await createReader.text())
  stop(hub1)
  await once(hub1, 'exit')

  const hub2 = spawn(hubBin, [
    '-listen', '127.0.0.1:0', '-data', hubData,
    '-directory-path', feed, '-directory-reader', 'reader',
  ], { stdio: ['ignore', 'pipe', 'pipe'] })
  children.push(hub2)
  const url2 = (await waitLine(hub2, 'TAPSKIP_URL=')).slice('TAPSKIP_URL='.length)
  const login = await fetch(url2 + '/api/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Origin: url2 },
    body: JSON.stringify({ username: 'reader', password: 'reader-test-pass' }),
  })
  assert.equal(login.status, 200, await login.text())
  const cookie = (login.headers.getSetCookie?.()[0] || login.headers.get('set-cookie')).split(';')[0]
  const directory = await fetch(url2 + '/api/legacy-directory', {
    headers: { Cookie: cookie, Origin: url2 },
  })
  const body = await directory.json()
  assert.equal(directory.status, 200, JSON.stringify(body))
  assert.equal(body.devices[0].id, 'old-phone-01')
  assert.equal(body.devices[0].online, true)
  assert(!JSON.stringify(body).includes('oldowner'))
  clearInterval(heartbeat)
  console.log(`PASS old PadRelay online directory: ${row.id} ${row.name} (${row.width}x${row.height}) exported and read by TapSkip reader`)
} finally {
  try { await device?.close() } catch {}
  for (const child of children) stop(child)
  await sleep(200)
  for (const child of children) if (child.exitCode === null) child.kill('SIGKILL')
  await rm(work, { recursive: true, force: true })
}
