// This is a local inventory reader, never a TapSkip Peer or a session grant.
export type LegacyRecord = {
  id: string
  name: string
  size: string
  seen: '在线' | '离线' | '未知'
  capabilities: string[]
}

export const limit = 256 * 1024
const labels = new Map([
  ['h264', 'H.264'],
  ['h264-au', '完整视频帧'],
  ['rtc2', 'WebRTC'],
  ['snapshot', '快照'],
  ['touch', '触控声明'],
  ['dc', '数据通道'],
  ['need_auth', '需在设备确认'],
])

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function label(value: unknown, max: number) {
  if (typeof value !== 'string') return ''
  const text = value.trim()
  return !text || text.length > max || /[\p{Cc}\p{Cf}]/u.test(text) ? '' : text
}

function dimension(value: unknown) {
  return typeof value === 'number' && Number.isInteger(value) && value > 0 && value <= 32768
}

export function parsePadRelay(text: string, allowEmpty = false): LegacyRecord[] {
  if (new TextEncoder().encode(text).length > limit) throw Error('设备清单超过 256 KiB')
  let doc: unknown
  try {
    doc = JSON.parse(text.trim())
  } catch {
    throw Error('请选择或粘贴有效的 JSON 设备清单')
  }
  if (!record(doc)) throw Error('缺少 PadRelay 设备列表')
  // Both the legacy HTTP and WS responses are supported. Drop account, LAN,
  // rooted, connection flags and any unrecognised fields before creating UI rows.
  const items = doc.t === 'devices' ? doc.list : doc.t === undefined ? doc.devices : undefined
  if (!Array.isArray(items)) throw Error('只接受 PadRelay 的 devices 或 devices/list 清单')
  if (!items.length && !allowEmpty) throw Error('清单为空，保留原先的设备')
  if (items.length > 128) throw Error('每次最多导入 128 台设备')
  const seen = new Set<string>()
  return items.map((item: unknown, index) => {
    if (!record(item)) throw Error(`第 ${index + 1} 条设备记录无效`)
    const id = label(item.id, 128)
    if (!id || !/^[\p{L}\p{N}_.:@ -]+$/u.test(id)) throw Error(`第 ${index + 1} 条设备 ID 无效`)
    if (seen.has(id)) throw Error(`第 ${index + 1} 条设备 ID 重复`)
    seen.add(id)
    const flags = Array.isArray(item.caps) ? item.caps : []
    return {
      id,
      name: label(item.name, 96) || id,
      size: dimension(item.width) && dimension(item.height) ? `${item.width} × ${item.height}` : '尺寸未知',
      seen: item.online === true ? '在线' : item.online === false ? '离线' : '未知',
      capabilities: [...labels].filter(([key]) => flags.includes(key)).map(([, name]) => name),
    }
  })
}

export async function syncPadRelay(): Promise<{ records: LegacyRecord[]; updated: number }> {
  const response = await fetch('/api/legacy-directory', {
    credentials: 'same-origin',
    cache: 'no-store',
    signal: AbortSignal.timeout(8000),
  })
  const body = await response.json().catch(() => ({}))
  if (!response.ok) throw Error(body.error || '旧设备目录暂时不可用')
  if (
    body.version !== 1 ||
    !Number.isSafeInteger(body.updated) ||
    !Array.isArray(body.devices) ||
    body.devices.length > 128
  )
    throw Error('旧设备目录格式错误')
  const records = parsePadRelay(JSON.stringify({ devices: body.devices }), true)
  return { records, updated: body.updated }
}
