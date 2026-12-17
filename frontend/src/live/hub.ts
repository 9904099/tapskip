import { computed, onBeforeUnmount, ref, shallowRef } from 'vue'

export interface Peer {
  id: string
  name: string
  kind: 'phone' | 'tablet' | 'desktop'
  canShare: boolean
  canInput?: boolean
  jpegOnly: boolean
  busy: boolean
}
export interface Session {
  id: string
  peer: Peer
  role: 'host' | 'viewer'
  phase: 'pending' | 'view' | 'requested' | 'control' | 'ended'
  source?: 'board' | 'screen'
  reason?: string
  system?: 'none' | 'requested' | 'allowed'
  inputToken?: string
  inputReady?: boolean
}
export type Annotation =
  | { type: 'mark'; x: number; y: number }
  | { type: 'note'; text: string }
  | { type: 'clear' }
  | { type: 'page'; step: 1 | -1 }
export interface MediaPort {
  frame: (codec: number, data: Uint8Array) => void
  annotate: (event: Annotation) => void
  close: () => void
}

// Account cookies are owned by the browser. Do not store credentials in web storage.
export async function account(
  action: 'login' | 'register' | 'me' | 'logout',
  username?: string,
  password?: string,
) {
  const response = await fetch('/api/' + action, {
    method: action === 'me' ? 'GET' : 'POST',
    credentials: 'same-origin',
    cache: 'no-store',
    headers: { 'Content-Type': 'application/json' },
    body: action === 'me' ? undefined : JSON.stringify({ username, password }),
    signal: AbortSignal.timeout(12000),
  })
  const json = await response.json().catch(() => ({}))
  if (action === 'me' && response.status === 401) return ''
  if (!response.ok) throw new Error(json.error || '服务连接失败，请检查站点和账号。')
  return (json.username || '') as string
}

export function useHub() {
  const status = ref<'offline' | 'connecting' | 'online' | 'retrying'>('offline')
  const error = ref('')
  const peers = shallowRef<Peer[]>([])
  const self = ref('')
  const session = shallowRef<Session | null>(null)
  const port = shallowRef<MediaPort | null>(null)
  const me = computed(() => peers.value.find((p) => p.id === self.value))
  const others = computed(() => peers.value.filter((p) => p.id !== self.value))
  const active = computed(() => !!session.value && session.value.phase !== 'ended')
  const records = ref<{ id: string; when: string; peer: string; role: string; reason: string }[]>([])
  let socket: WebSocket | null = null
  let nextRetry = 0,
    retryCount = 0,
    lastPong = 0,
    pingSent = 0
  const rtt = ref<number | null>(null)
  const decoder = new TextDecoder(),
    encoder = new TextEncoder()
  let client: { name: string; kind: Peer['kind'] } | null = null
  let signedInAs = ''
  let hasInputBridge = false
  type InputJob = {
    id: string
    token: string
    event: Record<string, unknown>
    bridge: boolean
    release: boolean
  }
  let inputJobs: InputJob[] = []
  let inputRunning = false

  function bridgeSecret() {
    return (window as { __TAPSKIP_BRIDGE__?: { secret?: string } }).__TAPSKIP_BRIDGE__?.secret
  }
  function canHostInput() {
    return !!window.TapSkipNative?.input || !!bridgeSecret()
  }

  function send(message: object) {
    if (!socket || socket.readyState !== WebSocket.OPEN) return false
    socket.send(JSON.stringify(message))
    return true
  }
  function finish(reason: string) {
    const s = session.value
    if (!s || s.phase === 'ended') return
    if (s.role === 'host' && s.system === 'allowed') releaseNative(s.id)
    // Never retain system authorization or its token on an ended session.
    session.value = { ...s, phase: 'ended', reason, system: 'none', inputToken: '' }
    port.value?.close()
    records.value = [
      { id: s.id, when: new Date().toLocaleTimeString('zh-CN'), peer: s.peer.name, role: s.role, reason },
      ...records.value,
    ].slice(0, 20)
  }
  function stop(reason = '本机已结束协助') {
    const s = session.value
    if (!s || s.phase === 'ended') return
    send({ type: 'stop', id: s.id })
    finish(reason)
  }
  function systemSignal(type:'sys-request'|'sys-grant'|'sys-revoke') {
    const s = session.value
    if (!s || !active.value || s.source !== 'screen') return
    send({ type, id: s.id })
  }
  function system(m: Record<string, unknown>) {
    const s = session.value
    if (!s || !active.value || s.role !== 'viewer' || s.system !== 'allowed' || s.source !== 'screen') return
    send({ ...m, type: 'sys', id: s.id })
  }
  function queueInput(id: string, token: string, event: Record<string, unknown>, bridge: boolean) {
    const release = event.action === 'release'
    if (release) {
      // Any unsent input belongs before the release; drop it so a queued
      // down/up cannot re-press a button after cleanup.
      inputJobs = inputJobs.filter((job) => job.id !== id)
      inputJobs.push({ id, token, event, bridge, release: true })
    } else {
      const last = inputJobs[inputJobs.length - 1]
      const move = event.action === 'pointer' && event.phase === 'move'
      if (
        move &&
        last &&
        !last.release &&
        last.id === id &&
        last.event.action === 'pointer' &&
        last.event.phase === 'move'
      ) {
        last.event = event
      } else {
        inputJobs.push({ id, token, event, bridge, release: false })
      }
    }
    if (inputJobs.length > 128) {
      inputJobs = []
      error.value = '系统输入积压，已结束本场协助'
      stop('系统输入积压，已结束本场协助')
      return
    }
    void drainInput()
  }
  async function drainInput() {
    if (inputRunning) return
    inputRunning = true
    try {
      while (inputJobs.length) {
        const job = inputJobs.shift()!
        try {
          const secret = job.bridge ? bridgeSecret() : ''
          const headers: Record<string, string> = { 'Content-Type': 'application/json' }
          if (secret) headers['X-TapSkip-Bridge'] = secret
          const response = await fetch('/api/native-input', {
            method: 'POST',
            credentials: 'same-origin',
            cache: 'no-store',
            headers,
            body: JSON.stringify({ id: job.id, token: job.token, event: job.event }),
            signal: AbortSignal.timeout(3000),
          })
          if (response.ok) continue
          const body = await response.json().catch(() => ({}))
          error.value = body.error || '本机系统输入未能送达。'
          if (job.bridge || response.status === 403 || response.status === 501)
            stop('系统输入不可用，已结束本场协助')
        } catch {
          error.value = job.bridge
            ? '本机系统输入未能送达，请检查本机桥。'
            : '本机系统输入未能送达，请检查服务连接。'
        }
      }
    } finally {
      inputRunning = false
    }
  }
  function nativeInput(event: Record<string, unknown>) {
    const s = session.value
    if (!s || s.phase === 'ended' || s.role !== 'host' || s.system !== 'allowed' || !s.inputToken) return
    if (window.TapSkipNative?.input) {
      try {
        if (!window.TapSkipNative.input(s.id, s.inputToken, event)) throw Error('native bridge busy')
      } catch {
        stop('本机系统输入未能送达，已结束本场协助')
      }
      return
    }
    // The bridge and the direct Hub endpoint both serialize the same way: one
    // in-flight execution, moves coalesced only at the tail of the queue.
    queueInput(s.id, s.inputToken, event, !!bridgeSecret())
  }
  function releaseNative(id: string) {
    if (bridgeSecret()) {
      queueInput(id, '', { action: 'release' }, true)
      return
    }
    try {
      window.TapSkipNative?.input?.(id, '', { action: 'release' })
    } catch {
      /* the native bridge may already be gone */
    }
  }
  function systemRelease() {
    const s = session.value
    if (!s || s.role !== 'host') return
    releaseNative(s.id)
    send({ type: 'sys-release', id: s.id })
  }
  function signal(type: 'decline' | 'accept' | 'ask' | 'grant' | 'revoke', source?: Session['source']) {
    if (!active.value) return
    if (!send({ type, id: session.value!.id, source })) finish('连接已断开')
  }
  function mark(event: Annotation) {
    const s = session.value
    if (s?.phase === 'control' && s.role === 'viewer') send({ ...event, id: s.id })
  }
  function video(id: string, codec: number, data: Uint8Array) {
    const s = session.value
    if (
      !socket ||
      socket.readyState !== 1 ||
      !s ||
      s.id !== id ||
      s.role !== 'host' ||
      !active.value ||
      s.phase === 'pending'
    )
      return
    if (!data.length || data.length > 2 * 1024 * 1024 || socket.bufferedAmount > 2 * 1024 * 1024) return
    const frame = new Uint8Array(17 + data.length)
    frame.set(encoder.encode(id))
    frame[16] = codec
    frame.set(data, 17)
    socket.send(frame)
  }
  function incoming(data: string | ArrayBuffer) {
    const s = session.value
    if (typeof data !== 'string') {
      if (!s || !active.value || s.phase === 'pending' || s.role !== 'viewer' || data.byteLength <= 17) return
      if (decoder.decode(new Uint8Array(data, 0, 16)) === s.id)
        port.value?.frame(new Uint8Array(data)[16], new Uint8Array(data, 17))
      return
    }
    const m = JSON.parse(data)
    if (m.type === 'devices') {
      peers.value = m.devices || []
      self.value = m.self
      status.value = 'online'
      retryCount = 0
    } else if (m.type === 'error') {
      error.value = m.error || '请求失败'
      if (active.value) stop('会话状态已变化，请重新申请')
    } else if (m.type === 'pong') {
      lastPong = Date.now()
      rtt.value = pingSent ? Math.max(0, lastPong - pingSent) : null
    } else if (m.type === 'session') {
      if (m.phase === 'ended') {
        if (s?.id === m.id) finish(m.reason || '对方已结束共享')
      } else if (m.phase === 'pending' && !active.value) {
        error.value = ''
        session.value = m
      } else if (s && s.id === m.id && active.value) {
        const previous = s.inputToken
        const previousRole = s.role
        session.value = m
        if (previousRole === 'host' && previous && previous !== m.inputToken) releaseNative(m.id)
      }
    } else if (
      s?.id === m.id &&
      s?.role === 'host' &&
      s.phase === 'control' &&
      ['mark', 'note', 'clear', 'page'].includes(m.type)
    ) {
      port.value?.annotate(m)
    } else if (
      s?.id === m.id &&
      s?.phase !== 'ended' &&
      s?.role === 'host' &&
      s.system === 'allowed' &&
      m.type === 'sys'
    ) {
      void nativeInput(m)
    }
  }

  function offline() {
    finish('连接已断开，本场共享已停止')
    peers.value = []
    self.value = ''
    rtt.value = null
    const previous = socket
    socket = null
    previous?.close()
    clearTimeout(nextRetry)
    if (!client) {
      status.value = 'offline'
      return
    }
    status.value = 'retrying'
    nextRetry = window.setTimeout(
      async () => {
        const before = client
        try {
          const user = await account('me')
          if (before !== client) return
          if (!user || user !== signedInAs) {
            client = null
            status.value = 'offline'
            error.value = '登录信息已变化，请重新登录'
            return
          }
          connect()
        } catch {
          if (client && client === before) offline()
        }
      },
      Math.min(8000, 800 * 2 ** retryCount++),
    )
  }
  function connect() {
    if (!client || socket) return
    status.value = 'connecting'
    const ws = new WebSocket(
      (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/live',
    )
    socket = ws
    ws.binaryType = 'arraybuffer'
    lastPong = Date.now()
    ws.onopen = async () => {
      let jpegOnly = true
      try {
        jpegOnly = !(await VideoDecoder.isConfigSupported({ codec: 'avc1.42E028', optimizeForLatency: true }))
          .supported
      } catch {
        /* JPEG only */
      }
      if (socket !== ws || !client) return
      send({ type: 'hello', ...client, canShare: false, canInput: canHostInput(), jpegOnly })
    }
    ws.onmessage = ({ data }) => {
      if (socket === ws) {
        try {
          incoming(data)
        } catch {
          offline()
        }
      }
    }
    ws.onclose = () => {
      if (socket === ws) offline()
    }
    ws.onerror = () => {
      if (socket === ws) ws.close()
    }
  }
  function join(name: string, kind: Peer['kind'], username: string) {
    if (!name.trim()) return
    signedInAs = username
    client = { name: name.trim(), kind }
    error.value = ''
    connect()
  }
  function leave() {
    client = null
    if (session.value?.role === 'host' && session.value.system === 'allowed') systemRelease()
    stop()
    offline()
    session.value = null
    records.value = []
    retryCount = 0
    signedInAs = ''
  }
  function available(canShare: boolean) {
    if (!active.value) send({ type: 'availability', canShare })
  }
  function request(id: string) {
    if (!active.value) {
      error.value = ''
      send({ type: 'request', peer: id })
    }
  }
  const timer = window.setInterval(() => {
    if (!socket) return
    if (Date.now() - lastPong > (active.value ? 4000 : 12000)) {
      offline()
      return
    }
    if (status.value === 'online') {
      pingSent = Date.now()
      send({ type: 'ping' })
    }
  }, 1000)
  const hidden = () => {
    if (session.value?.role === 'host' && session.value.system === 'allowed') systemRelease()
    if (client) offline()
  }
  window.addEventListener('pagehide', hidden)
    window.addEventListener('offline', hidden)
  const native = () => {
    const enabled = canHostInput()
    if (client && enabled !== hasInputBridge) {
      hasInputBridge = enabled
      send({ type: 'capabilities', canInput: enabled })
    }
  }
  window.addEventListener('tapskipnative', native)
  window.addEventListener('tapskipinput', native)
  onBeforeUnmount(() => {
    clearInterval(timer)
    client = null
    offline()
    window.removeEventListener('pagehide', hidden)
    window.removeEventListener('offline', hidden)
    window.removeEventListener('tapskipnative', native)
    window.removeEventListener('tapskipinput', native)
  })
  return {
    error,
    status,
    self,
    me,
    others,
    session,
    records,
    rtt,
    port,
    join,
    leave,
    request,
    available,
    signal,
    systemSignal,
    system,
    systemRelease,
    mark,
    video,
    stop,
  }
}
