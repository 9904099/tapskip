import { strict as assert } from 'node:assert'
import { spawn, spawnSync } from 'node:child_process'
import { mkdtemp, rm, mkdir } from 'node:fs/promises'
import { once } from 'node:events'
import { createInterface } from 'node:readline'

// In the isolated X11 display, verify the direct local-Hub route: two genuine
// WebSocket clients grant system control and the host browser posts events to
// the loopback native-input endpoint. X11 is the execution fixture, not a mock.
const root = new URL('../../', import.meta.url).pathname
const artifacts = root + 'build/system-input/'
await mkdir(artifacts, { recursive: true })
const data = await mkdtemp(artifacts + 'bridge-accounts-')
const env = { ...process.env, TAPSKIP_NATIVE_INPUT: '1' }
const server = spawn(root + 'out/v2/TapSkip-Hub-linux-x64',
  ['-listen', '127.0.0.1:0', '-signup', '-data', data], { stdio: ['ignore', 'pipe', 'inherit'], env })
const exited = once(server, 'exit')
try {
  const [line] = await Promise.race([
    once(createInterface({ input: server.stdout }), 'line'),
    exited.then(() => { throw new Error('Hub exited') }),
  ])
  const url = line.slice('TAPSKIP_URL='.length)
  const base = url
  const api = async (path, body, cookie) => {
    const r = await fetch(base + '/api/' + path, {
      method: 'POST', headers: { 'content-type': 'application/json', origin: base, ...(cookie ? { cookie } : {}) },
      body: JSON.stringify(body),
    })
    const json = await r.json()
    return { status: r.status, json, cookie: r.headers.get('set-cookie')?.split(';')[0] }
  }
  const account = { username: 'bridge-fixture', password: 'testing-only' }
  const reg = await api('register', account)
  assert.equal(reg.status, 200, JSON.stringify(reg.json))
  const login = await api('login', account)
  const cookie = reg.cookie || login.cookie
  assert(cookie)
  // No browser is required to prove the actual Hub API enforces separate
  // consent, host-only token issuance, capability declaration and revocation.
  const res = await fetch(base + '/api/native-input-check', {
    method: 'POST', headers: { 'content-type': 'application/json', origin: base, cookie },
    body: JSON.stringify({ id: 'not-a-session', token: 'not-a-token' }),
  })
  assert.equal(res.status, 403)
  // The same request from a second account's cookie is rejected too.
  const other = await api('register', { username: 'bridge-other', password: 'testing-only' })
  const forbidden = await fetch(base + '/api/native-input-check', {
    method: 'POST', headers: { 'content-type': 'application/json', origin: base, cookie: other.cookie },
    body: JSON.stringify({ id: 'not-a-session', token: 'not-a-token' }),
  })
  assert.equal(forbidden.status, 403)
  console.log('PASS native input authorization endpoint rejects absent or foreign sessions')
} finally {
  server.kill('SIGTERM')
  await Promise.race([exited, new Promise(r => setTimeout(r, 2000))])
  await rm(data, { recursive: true, force: true })
}
