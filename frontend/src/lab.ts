export type Role = 'controller' | 'host' | 'board'
export type Direction = 'in' | 'out'
export type Phase = 'idle' | 'pending' | 'loading' | 'view' | 'requested' | 'control' | 'ended'
export interface Device {
  id: string
  name: string
  kind: 'phone' | 'tablet' | 'desktop'
  os: string
  online: boolean
  canControl: boolean
}
export interface State {
  revision: number
  id: number
  phase: Phase
  peer: string
  direction: Direction | ''
  expiresAt: number
  startedAt: number
  reason: string
  tile: number
  hits: number
  note: string
}
export type Action =
  | 'read'
  | 'start'
  | 'allow-view'
  | 'decline'
  | 'frame'
  | 'request'
  | 'grant'
  | 'revoke'
  | 'tile'
  | 'note'
  | 'stop'
  | 'disconnect'
  | 'home'
export interface Command {
  action: Action
  actor: Role
  revision: number
  peer?: string
  direction?: Direction
  tile?: number
  text?: string
}
export interface Result {
  state: State
  devices: Device[]
  error?: string
}
type Dispatch = (input: string) => string | Promise<string>
declare global {
  interface Window {
    go?: { lab?: { Engine?: { Dispatch: Dispatch } } }
    tapSkipDispatch?: Dispatch
    previewReady?: Promise<void>
  }
}

export async function dispatch(cmd: Command): Promise<Result> {
  const send = window.tapSkipDispatch ?? window.go?.lab?.Engine?.Dispatch
  if (!send) throw new Error('找不到演练引擎。请打开打包后的离线网页或 Windows 桌面版。')
  return JSON.parse(await send(JSON.stringify(cmd))) as Result
}
