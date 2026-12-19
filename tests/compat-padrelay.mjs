import { strict as assert } from 'node:assert'
import { spawn, spawnSync } from 'node:child_process'
import { cp, mkdir, mkdtemp, rm } from 'node:fs/promises'
import { createServer } from 'node:net'
import { fileURLToPath } from 'node:url'

// Run the TapSkip PC client login/devices adapter against an isolated,
// unmodified PadRelay 1.x server. The old repo is only copied; its source and
// the live service stay untouched.
const root = fileURLToPath(new URL('../', import.meta.url))
const oldSrc = process.env.PADRELAY_SERVER || fileURLToPath(new URL('../../padrelay/server', import.meta.url))
await mkdir(root + 'build', { recursive: true })
const work = await mkdtemp(root + 'build/compat-padrelay-')
const child = []
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))
const freePort = () => new Promise((resolve, reject) => {
  const server = createServer()
  server.once('error', reject)
  server.listen(0, '127.0.0.1', () => {
    const { port } = server.address()
    server.close(() => resolve(port))
  })
})
async function waitFor(url, timeout = 8000) {
  const end = Date.now() + timeout
  for (;;) {
    try {
      const response = await fetch(url)
      if (response.ok) return response
    } catch {}
    if (Date.now() > end) throw Error(`timeout waiting for ${url}`)
    await sleep(100)
  }
}
function stop(proc) {
  if (proc && proc.exitCode === null) proc.kill('SIGTERM')
}
let device
try {
  await cp(oldSrc, work + '/old', { recursive: true })
  const build = spawnSync('go', ['build', '-o', 'server', '.'], {
    cwd: work + '/old',
    encoding: 'utf8',
    env: { ...process.env, GOTOOLCHAIN: 'local' },
  })
  assert.equal(build.status, 0, `old server build failed: ${build.stderr || build.stdout}`)

  const port = await freePort()
  const old = spawn(work + '/old/server', [], {
    cwd: work + '/old',
    env: {
      ...process.env,
      PADRELAY_ADDR: `127.0.0.1:${port}`,
      PADRELAY_ACCOUNTS: work + '/accounts.json',
      PADRELAY_WEB_DIR: work + '/old/web',
      PADRELAY_SECRET: 'compat-pc-client-test',
    },
    stdio: ['ignore', 'pipe', 'pipe'],
  })
  child.push(old)
  let oldLog = ''
  old.stdout.on('data', (chunk) => { oldLog += chunk })
  old.stderr.on('data', (chunk) => { oldLog += chunk })
  await waitFor(`http://127.0.0.1:${port}/health`)

  const acct = { username: 'pcclient', password: 'pcclient-test-only' }
  const register = await fetch(`http://127.0.0.1:${port}/api/register`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(acct),
  })
  assert.equal(register.status, 200, await register.text())

  device = new WebSocket(`ws://127.0.0.1:${port}/ws/device`)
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
    t: 'register', username: acct.username, password: acct.password,
    id: 'pc-phone-01', name: '测试手机', width: 1080, height: 2400,
    rooted: false, caps: ['h264', 'touch'],
  }))
  await registered
  const heartbeat = setInterval(() => { try { device.send('{"t":"heartbeat"}') } catch {} }, 1000)

  const test = spawnSync('go', ['test', '-count=1', '-run', '^TestLivePadRelay', '-v', './internal/padrelay'], {
    cwd: root,
    encoding: 'utf8',
    env: {
      ...process.env,
      TAPSKIP_PADRELAY_SERVER: `http://127.0.0.1:${port}`,
      TAPSKIP_PADRELAY_USER: acct.username,
      TAPSKIP_PADRELAY_PASSWORD: acct.password,
      TAPSKIP_PADRELAY_DEVICE: 'pc-phone-01',
    },
  })
  clearInterval(heartbeat)
  assert.equal(test.status, 0, `${test.stdout}\n${test.stderr}\n${oldLog.slice(-1200)}`)
  assert(!test.stdout.includes('SKIP'), test.stdout)
  assert(test.stdout.includes('PASS: TestLivePadRelay'), test.stdout)
  assert(test.stdout.includes('PASS: TestLivePadRelayHost'), test.stdout)
  assert(test.stdout.includes('PASS: TestLivePadRelayH264Host'), test.stdout)
  console.log('PASS live PadRelay client: login, session-auth host, JPEG snapshot, H.264 forwarding, attach and touch against unmodified PadRelay')
} finally {
  try { await device?.close() } catch {}
  for (const proc of child) stop(proc)
  await sleep(200)
  for (const proc of child) if (proc.exitCode === null) proc.kill('SIGKILL')
  await rm(work, { recursive: true, force: true })
}
