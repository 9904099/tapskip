<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  ArrowLeftRight,
  ArrowUpRight,
  BookOpen,
  Check,
  ChevronRight,
  CircleHelp,
  Eye,
  FlaskConical,
  Grid2X2,
  History,
  Laptop,
  LockKeyhole,
  Monitor,
  MonitorUp,
  MousePointer2,
  Search,
  ShieldCheck,
  Smartphone,
  Star,
  Tablet,
  Unplug,
  X,
} from 'lucide-vue-next'
import {
  dispatch,
  type Action,
  type Command,
  type Device,
  type Direction,
  type Result,
  type Role,
} from './lab'
import Illustration from './Illustration.vue'

const { initial } = defineProps<{ initial: Result }>()
const devices = initial.devices
const s = ref(initial.state)
const error = ref('')
const draft = ref('')
const page = ref<'devices' | 'favorites' | 'history'>('devices')
const dialog = ref<HTMLDialogElement>()
const modal = ref<'share' | 'guide'>('share')
const favorites = ref<string[]>([])
const search = ref('')
const clock = ref(Date.now())
const recent = ref<{ id: number; name: string; time: string; result: string; direction: string }[]>([])
const icons = { phone: Smartphone, tablet: Tablet, desktop: Monitor }
const pages = [
  { key: 'devices', text: '我的设备', icon: Grid2X2 },
  { key: 'favorites', text: '收藏设备', icon: Star },
  { key: 'history', text: '最近协助', icon: History },
] as const
const reasons: Record<string, string> = {
  stopped: '共享已结束',
  declined: '查看申请已被拒绝',
  cancelled: '申请已取消',
  expired: '等待确认超时',
  'frame-timeout': '等待画面超时',
  disconnected: '连接已中断',
}
const phases = {
  idle: '空闲',
  pending: '等待同意',
  loading: '等待画面',
  view: '仅查看',
  requested: '申请操作中',
  control: '允许操作',
  ended: '已结束',
}
const current = computed(() => devices.find((d) => d.id === s.value.peer))
const incoming = computed(() => s.value.direction === 'in')
const host = computed(() => (incoming.value ? '此电脑' : current.value?.name))
const controller = computed(() => (incoming.value ? current.value?.name : '此电脑'))
const board = computed(() => ['view', 'control', 'requested', 'loading'].includes(s.value.phase))
const matches = computed(() =>
  devices.filter(
    (d) =>
      (page.value !== 'favorites' || favorites.value.includes(d.id)) &&
      `${d.name} ${d.os}`.toLowerCase().includes(search.value.toLowerCase().trim()),
  ),
)
const seconds = computed(() => Math.max(0, Math.ceil((s.value.expiresAt - clock.value) / 1000)))
const elapsed = computed(() => {
  const secs = Math.max(0, Math.floor((clock.value - s.value.startedAt) / 1000))
  return [Math.floor(secs / 60), secs % 60].map((n) => String(n).padStart(2, '0')).join(':')
})

function toggleFavorite(d: Device) {
  favorites.value = favorites.value.includes(d.id)
    ? favorites.value.filter((id) => id !== d.id)
    : [...favorites.value, d.id]
}
function open(kind: 'share' | 'guide') {
  modal.value = kind
  dialog.value?.showModal()
}

// Preserve dispatch order even with an asynchronous desktop bridge. A delayed
// UI callback always carries the revision it was created for.
let queue = Promise.resolve()
function send(action: Action, actor: Role, extras: Partial<Command> = {}) {
  const cmd: Command = { action, actor, revision: s.value.revision, ...extras }
  queue = queue
    .then(async () => {
      const r = await dispatch(cmd)
      error.value = r.error ?? ''
      const old = s.value
      if (r.state.phase === 'ended' && old.phase !== 'ended') {
        recent.value.unshift({
          id: old.id,
          name: current.value!.name,
          time: new Date().toLocaleTimeString('zh-CN'),
          result: reasons[r.state.reason],
          direction: incoming.value ? '共享本机' : '控制设备',
        })
        recent.value.length = Math.min(recent.value.length, 20)
      }
      s.value = r.state
      clock.value = Date.now()
      if (old.phase !== r.state.phase) draft.value = ''
    })
    .catch(() => {
      error.value = '演练引擎响应失败，请重新打开样机。'
    })
  return queue
}
function start(peer: string, direction: Direction) {
  dialog.value?.close()
  search.value = ''
  void send('start', 'controller', { peer, direction })
}
function stop() {
  void send('stop', incoming.value ? 'host' : 'controller')
}
function changePage(next: (typeof pages)[number]['key']) {
  page.value = next
  search.value = ''
}
function returnHome() {
  changePage('devices')
  void send('home', 'board')
}
function sendNote() {
  if (!draft.value.trim()) return
  void send('note', 'controller', { text: draft.value })
  draft.value = ''
}
watch(
  () => s.value.phase,
  async (phase) => {
    if (phase === 'pending' || phase === 'idle' || phase === 'ended') window.scrollTo(0, 0)
    if (phase !== 'loading') return
    const revision = s.value.revision
    await nextTick()
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        if (s.value.revision === revision) void send('frame', 'board', { revision })
      }),
    )
  },
)
const timer = window.setInterval(() => {
  clock.value = Date.now()
  if (s.value.expiresAt && !seconds.value) void send('read', 'board')
}, 500)
onBeforeUnmount(() => clearInterval(timer))
</script>

<template>
  <div class="shell" :class="{ live: s.phase !== 'idle' }" :data-phase="s.phase">
    <aside class="sidebar">
      <div class="brand">
        <svg width="35" height="35" viewBox="0 0 36 36" aria-hidden="true">
          <rect width="36" height="36" rx="11" fill="#126954" />
          <path
            d="M8 11h18l-6 6M28 25H10l6-6"
            stroke="#bfffcf"
            stroke-width="3"
            fill="none"
            stroke-linejoin="round"
            stroke-linecap="round"
          />
        </svg>
        TapSkip
      </div>
      <div class="nav" v-if="s.phase === 'idle'">
        <button
          v-for="p in pages"
          :key="p.key"
          :data-testid="p.key"
          :class="{ selected: p.key === page }"
          @click="changePage(p.key)"
        >
          <component :is="p.icon" />{{ p.text
          }}<small v-if="p.key === 'favorites' && favorites.length">{{ favorites.length }}</small>
        </button>
      </div>
      <div class="nav" v-else>
        <span class="selected"><MonitorUp /> 协助演练</span>
      </div>
      <div class="sidebar-end">
        <button class="nav-help" @click="open('guide')"><CircleHelp /> 演练指南</button>
        <div class="local">
          <span class="avatar">TS</span>
          <div><b>本地工作区</b><small>TapSkip · v0.1.0</small></div>
        </div>
      </div>
    </aside>
    <main>
      <header class="top">
        <span class="lab"><FlaskConical /> 离线演练</span><span>设备与画面均为模拟数据</span
        ><button class="help" @click="open('guide')"><BookOpen /> 使用说明</button>
      </header>
      <p v-if="error" role="alert" class="alert">
        {{ error }}<button @click="error = ''" aria-label="关闭提示"><X /></button>
      </p>
      <section v-if="s.phase === 'idle'" class="content">
        <div class="heading">
          <h1>{{ pages.find((p) => p.key === page)?.text }}</h1>
          <label v-if="page !== 'history'" class="search"
            ><Search /><input
              v-model="search"
              aria-label="搜索设备"
              placeholder="搜索设备或系统"
              type="search"
          /></label>
          <button class="link" v-else-if="recent.length" @click="recent = []">清空记录</button>
        </div>
        <div v-if="page === 'devices'" class="hero">
          <div class="hero-text">
            <div class="hero-label"><span class="dot"></span> 本机 · Windows 11</div>
            <h2>这台电脑</h2>
            <p>每次共享前，由你确认查看和操作权限。</p>
            <button class="mint" data-testid="share" @click="open('share')">
              <MonitorUp /> 允许控制本机 <ArrowUpRight />
            </button>
          </div>
          <Illustration />
        </div>
        <template v-if="page !== 'history'">
          <div class="list-title">
            <h3>
              {{ page === 'devices' ? '控制其他设备' : '已收藏' }} <small>{{ matches.length }}</small>
            </h3>
            <span v-if="matches.length"
              ><span class="dot"></span> {{ matches.filter((d) => d.online).length }} 台在线</span
            >
          </div>
          <div class="devices" v-if="matches.length">
            <article
              class="device"
              v-for="d in matches"
              :key="d.id"
              :class="[d.kind, { offline: !d.online }]"
            >
              <div class="iconbox">
                <component :is="icons[d.kind]" /><span v-if="d.online" class="dot"></span>
              </div>
              <div class="name">
                <b>{{ d.name }}</b
                ><small>{{ d.os }}</small>
              </div>
              <div class="tag">{{ !d.online ? '离线' : d.canControl ? '可申请操作' : '仅查看' }}</div>
              <button
                class="favorite"
                :class="{ marked: favorites.includes(d.id) }"
                :aria-pressed="favorites.includes(d.id)"
                :aria-label="`收藏 ${d.name}`"
                @click="toggleFavorite(d)"
              >
                <Star />
              </button>
              <button
                class="connect"
                :disabled="!d.online"
                :data-testid="`connect-${d.id}`"
                @click="start(d.id, 'out')"
              >
                {{ d.online ? '发起协助' : '暂不可用' }}<ChevronRight v-if="d.online" />
              </button>
            </article>
          </div>
          <div v-else class="empty">
            <Search />
            <h3>{{ search ? '没有匹配的设备' : '还没有收藏' }}</h3>
            <p>{{ search ? '换个设备名或系统试试。' : '在我的设备中点亮星标，常用设备就会出现在这里。' }}</p>
          </div>
        </template>
        <template v-else>
          <p class="muted">仅保存本次打开期间的最近 20 条演练记录。</p>
          <div class="devices" v-if="recent.length">
            <article class="device log" v-for="r in recent" :key="r.id">
              <div class="iconbox"><History /></div>
              <div class="name">
                <b>{{ r.name }}</b
                ><small>{{ r.direction }} · #{{ r.id }}</small>
              </div>
              <span>{{ r.result }}</span
              ><small>{{ r.time }}</small>
            </article>
          </div>
          <div class="empty" v-else>
            <History />
            <h3>还没有演练记录</h3>
            <button class="link" @click="page = 'devices'"><ArrowLeft /> 返回我的设备</button>
          </div>
        </template>
      </section>

      <section v-else-if="s.phase === 'ended'" class="content goodbye">
        <div class="empty">
          <div class="round"><Check /></div>
          <h1>{{ reasons[s.reason] }}</h1>
          <p>#{{ s.id }} · {{ controller }} → {{ host }}</p>
          <p>本场权限和练习内容已清除。换向后需要再次确认。</p>
          <div class="actions">
            <button class="secondary" @click="returnHome">返回我的设备</button>
            <button class="primary" data-testid="reverse" @click="start(s.peer, incoming ? 'out' : 'in')">
              <ArrowLeftRight /> 换向演练
            </button>
          </div>
        </div>
      </section>

      <section v-else class="content">
        <div class="heading session-heading">
          <div>
            <small>协助演练 / #{{ s.id }}</small>
            <h1>{{ controller }} <ArrowRight /> {{ host }}</h1>
          </div>
          <button class="danger" data-testid="stop" @click="stop">
            <X /> {{ s.phase === 'pending' ? '取消申请' : '结束共享' }}
          </button>
        </div>
        <div class="session">
          <div class="stage">
            <div class="stage-header">
              <span><span class="dot"></span> {{ phases[s.phase] }}</span
              ><span>{{ s.expiresAt ? `${seconds} 秒` : s.startedAt ? elapsed : '' }}</span>
            </div>
            <template v-if="board">
              <div class="panel" data-testid="board">
                <div class="panel-title">
                  <span>练习板 #{{ s.id }}</span
                  ><span>点选 {{ s.hits }} 次</span>
                </div>
                <div class="tiles">
                  <button
                    v-for="n in 9"
                    :key="n"
                    :disabled="s.phase !== 'control'"
                    :aria-label="`点亮 ${n}`"
                    :class="{ lit: n === s.tile }"
                    @click="send('tile', 'controller', { tile: n })"
                  >
                    {{ n }}
                  </button>
                </div>
                <p data-testid="screen-note">{{ s.note || '在练习板上试试点选和输入' }}</p>
              </div>
              <form v-if="s.phase === 'control'" @submit.prevent="sendNote" class="note">
                <input
                  aria-label="练习文字"
                  v-model="draft"
                  maxlength="40"
                  placeholder="输入练习文字"
                /><button type="submit" :disabled="!draft.trim()">发送 <ArrowRight /></button>
              </form>
              <div v-else class="view-text"><Eye /> 当前仅可查看练习画面</div>
            </template>
            <div v-else class="locked">
              <LockKeyhole />
              <h2>等待 {{ host }} 确认</h2>
              <p>同意前没有共享画面</p>
            </div>
          </div>
          <aside class="permit">
            <div>
              <h3><ShieldCheck /> {{ host }} · {{ incoming ? '本机' : '模拟对端' }}</h3>
              <p>
                {{ controller }}
                {{
                  s.phase === 'pending'
                    ? '申请查看练习板'
                    : s.phase === 'requested'
                      ? '申请操作练习板'
                      : s.phase === 'control'
                        ? '可以点选和输入'
                        : '只能查看画面'
                }}。双方操作在同一窗口演练。
              </p>
            </div>
            <div v-if="s.phase === 'pending'" class="controls">
              <button class="primary" data-testid="allow" @click="send('allow-view', 'host')">
                <Eye /> 同意查看</button
              ><button class="secondary" @click="send('decline', 'host')">暂不共享</button>
            </div>
            <div v-if="s.phase === 'view'" class="controls">
              <small>{{ controller }} · 控制端</small
              ><button
                v-if="incoming || current?.canControl"
                class="primary"
                data-testid="request"
                @click="send('request', 'controller')"
              >
                <MousePointer2 /> 申请操作
              </button>
              <p v-else>这台演练设备只支持查看。</p>
            </div>
            <div v-if="s.phase === 'requested'" class="controls">
              <strong>允许对方在练习板点选和输入吗？</strong
              ><button class="primary" data-testid="grant" @click="send('grant', 'host')">允许操作</button
              ><button class="secondary" @click="send('revoke', 'host')">保持仅查看</button>
            </div>
            <div v-if="s.phase === 'control'" class="controls">
              <strong>已允许操作练习板</strong
              ><button class="secondary" data-testid="revoke" @click="send('revoke', 'host')">
                撤销操作权限
              </button>
            </div>
            <div class="footer-actions">
              <button class="link" @click="send('stop', incoming ? 'controller' : 'host')">
                模拟对端退出</button
              ><button class="link" data-testid="disconnect" @click="send('disconnect', 'board')">
                <Unplug /> 模拟断线
              </button>
            </div>
          </aside>
        </div>
      </section>
    </main>
  </div>
  <dialog ref="dialog" @click.self="dialog?.close()" aria-labelledby="modal-heading">
    <div class="popup">
      <button class="close" aria-label="关闭" @click="dialog?.close()"><X /></button>
      <template v-if="modal === 'share'">
        <div class="iconbox"><Laptop /></div>
        <h2 id="modal-heading">允许控制本机</h2>
        <p>选择一台模拟设备向此电脑发起请求。你将在下一步确认是否共享练习板。</p>
        <button
          v-for="d in devices.filter((d) => d.online)"
          :key="d.id"
          :data-testid="`invite-${d.id}`"
          class="peer"
          @click="start(d.id, 'in')"
        >
          <component :is="icons[d.kind]" /> {{ d.name }} <ChevronRight />
        </button>
      </template>
      <template v-else>
        <div class="iconbox"><BookOpen /></div>
        <h2 id="modal-heading">怎样体验双向协助？</h2>
        <p><b>1. 选择方向</b><br />点击「发起协助」控制模拟设备，或点「允许控制本机」模拟手机连接电脑。</p>
        <p>
          <b>2. 分别确认</b><br />先同意查看，再申请和允许操作。点选九宫格或发送一行练习文字，试试撤销操作。
        </p>
        <p><b>3. 结束后换向</b><br />本场内容会清除。演练由本地引擎驱动，全程只使用模拟画面。</p>
        <button class="primary" @click="dialog?.close()"><Check /> 知道了</button>
      </template>
    </div>
  </dialog>
</template>
