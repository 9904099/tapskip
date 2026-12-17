export type VideoSource = HTMLCanvasElement | MediaStream
export type VideoCodec = 1 | 2 | 3 // JPEG, Annex B key (SPS + PPS + IDR), Annex B delta
export type VideoReceiver = { push(codec: number, data: Uint8Array): void; stop(): void }

const AVC = 'avc1.42E028' // constrained baseline, level 4.0
const MAX_BYTES = 2 * 1024 * 1024
const FPS = 30

function annexBKey(data: Uint8Array) {
  let sps = false,
    pps = false
  for (let i = 2; i + 1 < data.length; i++) {
    if (data[i] !== 1 || data[i - 1] || data[i - 2]) continue
    switch (data[i + 1] & 31) {
      case 7:
        sps = true
        break
      case 8:
        pps = true
        break
      case 5:
        return sps && pps
    }
  }
  return false
}

/** Use only the selected board or the stream supplied by the consent UI. Owns its tracks until stop. */
export function publish(
  source: VideoSource,
  send: (codec: number, data: Uint8Array) => void,
  fail: (reason: string) => void,
  forceJPEG = false,
): () => void {
  const stream = source instanceof HTMLCanvasElement ? null : source
  const track = stream?.getVideoTracks()[0]
  const input = source instanceof HTMLCanvasElement ? source : document.createElement('video')
  const surface = document.createElement('canvas')
  let active = true,
    busy = false
  let jpeg = forceJPEG || typeof VideoEncoder === 'undefined' || typeof VideoFrame === 'undefined'
  let timer = 0,
    next = 0,
    lastKey = -Infinity,
    lastOutput = 0
  let encoder: VideoEncoder | undefined

  function closeEncoder() {
    if (encoder && encoder.state !== 'closed') encoder.close()
    encoder = undefined
  }

  function stop() {
    if (!active) return
    active = false
    clearTimeout(timer)
    closeEncoder()
    track?.removeEventListener('ended', ended)
    if (input instanceof HTMLVideoElement) {
      input.pause()
      input.srcObject = null
    }
    stream?.getTracks().forEach((t) => t.stop())
    surface.width = surface.height = 0
  }

  function abort(reason: string) {
    if (!active) return
    stop()
    fail(reason)
  }

  function ended() {
    abort('系统已结束屏幕共享')
  }

  function emit(codec: VideoCodec, data: Uint8Array) {
    if (!active) return
    if (track?.readyState === 'ended') return ended()
    if (track?.muted || track?.enabled === false) return
    try {
      send(codec, data)
    } catch {
      abort('画面发送失败')
    }
  }

  function fallback() {
    closeEncoder()
    jpeg = true
  }

  function configure(width: number, height: number, now: number) {
    closeEncoder()
    lastKey = -Infinity
    lastOutput = now
    const current = new VideoEncoder({
      output(chunk) {
        if (encoder !== current) return
        if (!chunk.byteLength || chunk.byteLength > MAX_BYTES) return fallback()
        const bytes = new Uint8Array(chunk.byteLength)
        chunk.copyTo(bytes)
        const key = chunk.type === 'key'
        if (key && !annexBKey(bytes)) return fallback()
        lastOutput = performance.now()
        emit(key ? 2 : 3, bytes)
      },
      error() {
        if (encoder === current) fallback()
      },
    })
    encoder = current
    current.configure({
      codec: AVC,
      width,
      height,
      framerate: FPS,
      bitrate: 5_000_000,
      latencyMode: 'realtime',
      avc: { format: 'annexb' },
    })
  }

  // One JPEG conversion at a time. Never accumulate old snapshots on a slow device.
  async function snapshot() {
    busy = true
    try {
      for (const quality of [0.8, 0.5]) {
        const blob = await new Promise<Blob | null>((resolve) =>
          surface.toBlob(resolve, 'image/jpeg', quality),
        )
        if (!active) return
        if (!blob || blob.type !== 'image/jpeg') break
        if (blob.size && blob.size <= MAX_BYTES) return emit(1, new Uint8Array(await blob.arrayBuffer()))
      }
      abort('JPEG 画面过大或编码失败')
    } catch {
      abort('JPEG 画面编码失败')
    } finally {
      busy = false
    }
  }

  function sample(now: number) {
    if (stream && (!track || track.readyState === 'ended')) return ended()
    if (busy || track?.muted || track?.enabled === false) return
    const video = input instanceof HTMLVideoElement ? input : null
    if (video && video.readyState < 2) return
    const w = video ? video.videoWidth : input.width
    const h = video ? video.videoHeight : input.height
    if (!w || !h) return
    const scale = Math.min(1, 1920 / Math.max(w, h), 1080 / Math.min(w, h))
    const width = Math.max(2, 2 * Math.floor((w * scale) / 2))
    const height = Math.max(2, 2 * Math.floor((h * scale) / 2))
    if (surface.width !== width || surface.height !== height) {
      closeEncoder()
      surface.width = width
      surface.height = height
    }
    if (encoder && now - lastOutput > 2500) fallback()
    if (encoder && encoder.encodeQueueSize >= 2) return
    if (jpeg || width !== w || height !== h) {
      const ctx = surface.getContext('2d', { alpha: false })!
      ctx.globalCompositeOperation = 'copy'
      ctx.drawImage(input, 0, 0, width, height)
    }
    if (jpeg) return void snapshot()
    try {
      if (!encoder) configure(width, height, now)
      const frame = new VideoFrame(width === w && height === h ? input : surface, {
        timestamp: Math.round(now * 1000),
      })
      try {
        const keyFrame = now - lastKey >= 1500
        encoder!.encode(frame, { keyFrame })
        if (keyFrame) lastKey = now
      } finally {
        frame.close()
      }
    } catch {
      fallback()
    }
  }

  // Sample even a motionless board or a low-fps stream. rAF suspends when the workbench loses visibility.
  function tick() {
    if (!active) return
    const now = performance.now()
    try {
      sample(now)
    } catch {
      abort('共享画面读取失败')
    }
    if (!active) return
    next = Math.max(next, now - 10) + 1000 / (jpeg ? 10 : FPS)
    timer = window.setTimeout(tick, Math.max(0, next - performance.now()))
  }

  if (input instanceof HTMLVideoElement && track) {
    track.addEventListener('ended', ended)
    input.muted = true
    input.playsInline = true
    input.srcObject = new MediaStream([track])
    input.play().catch(() => abort('共享视频启动失败'))
  }
  next = performance.now()
  timer = window.setTimeout(tick, 0)
  return stop
}

export function receiver(
  canvas: HTMLCanvasElement,
  onFrame: (codec: number) => void,
  fail: (reason: string) => void,
): VideoReceiver {
  const ctx = canvas.getContext('2d')
  const pending = new Map<number, VideoCodec>()
  let decoder: VideoDecoder | undefined
  let active = true,
    decodingJPEG = false
  let nextJPEG: Blob | undefined
  let timestamp = 0,
    generation = 0

  function reset() {
    generation++
    nextJPEG = undefined
    pending.clear()
    if (decoder && decoder.state !== 'closed') decoder.close()
    decoder = undefined
  }

  function stop() {
    if (!active) return
    active = false
    reset()
    ctx?.clearRect(0, 0, canvas.width, canvas.height)
  }

  function abort(reason: string) {
    if (!active) return
    stop()
    fail(reason)
  }

  function show(codec: VideoCodec, frame: VideoFrame | ImageBitmap, width: number, height: number) {
    if (!active) return
    if (!ctx || !width || !height || Math.max(width, height) > 1920 || Math.min(width, height) > 1080) {
      return abort('画面尺寸或画布不可用')
    }
    if (canvas.width !== width) canvas.width = width
    if (canvas.height !== height) canvas.height = height
    ctx.drawImage(frame, 0, 0, width, height)
    onFrame(codec)
  }

  // Keep only the newest waiting JPEG. A switch to AVC or stop invalidates any pending bitmap.
  async function drainJPEG() {
    decodingJPEG = true
    while (nextJPEG) {
      const blob = nextJPEG,
        id = generation
      nextJPEG = undefined
      try {
        const frame = await createImageBitmap(blob)
        try {
          if (id === generation) show(1, frame, frame.width, frame.height)
        } finally {
          frame.close()
        }
      } catch {
        if (id === generation) abort('JPEG 画面解码失败')
      }
    }
    decodingJPEG = false
  }

  function openDecoder() {
    reset()
    const current = new VideoDecoder({
      output(frame) {
        try {
          if (current !== decoder) return
          // Decoder output can lag the latest push by several frames.
          const codec = pending.get(frame.timestamp)
          pending.delete(frame.timestamp)
          if (codec) show(codec, frame, frame.displayWidth, frame.displayHeight)
        } catch {
          abort('视频绘制失败')
        } finally {
          frame.close()
        }
      },
      error() {
        if (current === decoder) abort('H.264 画面解码失败')
      },
    })
    decoder = current
    current.configure({ codec: AVC, optimizeForLatency: true })
    return current
  }

  function push(codec: number, data: Uint8Array) {
    if (!active || !data.length || data.length > MAX_BYTES) return
    if (codec === 1) {
      if (
        data[0] !== 255 ||
        data[1] !== 216 ||
        data[data.length - 2] !== 255 ||
        data[data.length - 1] !== 217
      )
        return
      if (decoder) reset()
      nextJPEG = new Blob([data.slice()], { type: 'image/jpeg' })
      if (!decodingJPEG) void drainJPEG()
      return
    }
    if (codec !== 2 && codec !== 3) return
    // A dropped delta breaks dependencies. Resume from the next complete key, never queue indefinitely.
    if (pending.size >= 8 || (decoder && decoder.decodeQueueSize >= 5)) reset()
    if (codec === 3 && !decoder) return
    if (codec === 2 && !annexBKey(data)) return reset()
    try {
      const current = decoder ?? openDecoder()
      timestamp += Math.round(1_000_000 / FPS)
      pending.set(timestamp, codec)
      current.decode(new EncodedVideoChunk({ type: codec === 2 ? 'key' : 'delta', timestamp, data }))
    } catch {
      abort('当前浏览器不支持 H.264 播放')
    }
  }

  return { push, stop }
}
