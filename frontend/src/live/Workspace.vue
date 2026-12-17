<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue'
import {
  ArrowRight,
  ArrowRightLeft,
  CircleHelp,
  Globe,
  Grid2X2,
  History,
  LogOut,
  Monitor,
  MonitorUp,
  Plus,
  Search,
  ShieldCheck,
  Smartphone,
  Tablet,
  X,
} from 'lucide-vue-next'
import Illustration from '../Illustration.vue'
import Room from './Room.vue'
import LegacyDirectory from './LegacyDirectory.vue'
import { account, useHub, type Peer } from './hub'

const {
  status,
  me,
  others,
  error,
  session,
  records,
  rtt,
  port,
  available,
  join,
  leave,
  request,
  video,
  signal,
  systemSignal,
  system,
  systemRelease,
  mark,
  stop,
} = useHub()
const icons = { phone: Smartphone, tablet: Tablet, desktop: Monitor }
const register = ref(false)
const page = ref<'devices' | 'recent'>('devices')
const username = ref('')
const password = ref('')
const search = ref('')
const name = ref('')
const user = ref('')
const joining = ref(true)
const guide = ref<HTMLDialogElement>()
const kind = ref<Peer['kind']>(
  /android|iphone/i.test(navigator.userAgent)
    ? /mobile/i.test(navigator.userAgent)
      ? 'phone'
      : 'tablet'
    : 'desktop',
)
const bridgeServer = (
  window as Window & { __TAPSKIP_BRIDGE__?: { server?: string } }
).__TAPSKIP_BRIDGE__?.server
const hostName = (() => {
  if (!bridgeServer) return location.host
  try {
    return new URL(bridgeServer).origin
  } catch {
    return bridgeServer
  }
})()
const stateText = { offline: '已离线', connecting: '连接中', online: '中继已连接', retrying: '重连中' }
const entries = computed(() =>
  others.value.filter((it) => it.name.toLowerCase().includes(search.value.trim().toLowerCase())),
)

async function login() {
  if (joining.value || !name.value.trim()) return
  joining.value = true
  error.value = ''
  try {
    if (!user.value)
      user.value = await account(register.value ? 'register' : 'login', username.value.trim(), password.value)
    if (!user.value) throw new Error('登录未完成')
    password.value = ''
    join(name.value, kind.value, user.value)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    joining.value = false
  }
}
async function logout() {
  joining.value = true
  error.value = ''
  page.value = 'devices'
  search.value = ''
  leave()
  try {
    await account('logout')
    user.value = ''
    register.value = false
    username.value = ''
  } catch {
    error.value = '与服务的连接已断开，请恢复网络后重试退出。'
  } finally {
    joining.value = false
  }
}
function selectMode() {
  register.value = !register.value
  password.value = ''
  error.value = ''
}
function goHome() {
  session.value = null
  page.value = 'devices'
  search.value = ''
}
async function locate(id: string) {
  if (!others.value.some((p) => p.id === id)) return
  search.value = ''
  await nextTick()
  const target = document.getElementById('peer-' + id)
  target?.focus({ preventScroll: true })
  target?.scrollIntoView({ block: 'center' })
}
watch(status, (next) => {
  if (next === 'offline') {
    user.value = ''
    records.value = []
  }
})
watch(session, (next) => {
  if (next) guide.value?.close()
})
onMounted(async () => {
  try {
    user.value = await account('me')
  } catch {
    error.value = '站点暂时不可用，请检查网络后刷新。'
  } finally {
    joining.value = false
  }
})
</script>

<template>
  <div class="auth" v-if="status === 'offline' && !session">
    <div class="introduction">
      <div class="brand"><ArrowRightLeft /> TapSkip</div>
      <div class="art"><Illustration /></div>
      <div>
        <h1>不同的设备，<br />同一份画面。</h1>
        <p>在自己的设备间共享一个窗口、一块屏幕或一张白板。<br />查看和标注，分别由共享方确认。</p>
      </div>
      <small>跨屏协作 · 2.0 开发版</small>
    </div>
    <div class="entry">
      <form @submit.prevent="login">
        <div class="wordmark"><ArrowRightLeft /> TapSkip</div>
        <h2>{{ user ? '连接此设备' : register ? '创建账号' : '登录工作区' }}</h2>
        <p class="site"><Globe />{{ hostName }}</p>
        <template v-if="!user">
          <label
            >账号<input
              data-testid="user"
              required
              maxlength="32"
              autocomplete="username"
              v-model="username"
              placeholder="输入本站账号"
          /></label>
          <label
            >密码<input
              data-testid="pass"
              type="password"
              required
              minlength="8"
              :autocomplete="register ? 'new-password' : 'current-password'"
              v-model="password"
              placeholder="至少 8 个字符"
          /></label>
        </template>
        <p v-else>当前账号 · {{ user }}</p>
        <label
          >本机名称<input
            data-testid="name"
            required
            v-model="name"
            maxlength="48"
            placeholder="例如，书房电脑"
        /></label>
        <div class="types">
          <button
            type="button"
            v-for="(icon, id) in icons"
            :key="id"
            :class="{ chosen: id === kind }"
            :data-testid="`type-${id}`"
            @click="kind = id"
          >
            <component :is="icon" />{{ { phone: '手机', tablet: '平板', desktop: '电脑' }[id] }}
          </button>
        </div>
        <p role="alert" v-if="error">{{ error }}</p>
        <button class="primary login" data-testid="submit" :disabled="joining || !name.trim()">
          {{ joining ? '正在连接…' : user ? '进入我的设备' : register ? '注册并连接' : '登录并连接'
          }}<ArrowRight />
        </button>
        <button type="button" v-if="!user" @click="selectMode" class="link" data-testid="register">
          {{ register ? '已有账号，返回登录' : '首次使用，创建账号' }}
        </button>
        <button type="button" v-else @click="logout" class="link">切换账号</button>
      </form>
    </div>
  </div>
  <div v-else class="shell workspace" :class="{ live: !!session }" :data-status="status">
    <aside class="sidebar">
      <div class="brand"><ArrowRightLeft /> TapSkip</div>
      <nav class="nav" v-if="!session">
        <button @click="page = 'devices'" :class="{ selected: page === 'devices' }">
          <Grid2X2 />我的设备
        </button>
        <button @click="page = 'recent'" :class="{ selected: page === 'recent' }"><History />最近协助</button>
      </nav>
      <div class="sidebar-end">
        <button class="nav-help" @click="guide?.showModal()"><CircleHelp />协助指南</button>
        <div class="local">
          <span class="avatar">{{ user.slice(0, 1).toUpperCase() }}</span>
          <div>
            <b>{{ user }}</b
            ><small>2.0 开发版</small>
          </div>
        </div>
      </div>
    </aside>
    <main>
      <header class="top">
        <span class="lab" :class="{ lost: status !== 'online' }"
          ><span class="dot"></span>{{ stateText[status] }}</span
        ><span class="address">{{ hostName }}</span
        ><button class="help" v-if="!session" @click="logout" data-testid="logout"><LogOut />退出账号</button>
      </header>
      <p class="alert" role="alert" v-if="error">
        {{ error }}<button aria-label="关闭提示" @click="error = ''"><X /></button>
      </p>
      <template v-if="session">
        <div v-if="session.phase === 'ended'" class="empty" data-phase="ended">
          <div class="round"><ShieldCheck /></div>
          <h2>协助已结束</h2>
          <p>{{ session.reason }}</p>
          <p>画面与标注许可已清除。再次连接需重新确认。</p>
          <button class="primary" data-testid="home" @click="goHome">返回我的设备</button>
        </div>
        <Room
          v-else
          ref="port"
          :key="session.id"
          :session="session"
          :rtt="rtt"
          @signal="signal"
          @send="video"
          @mark="mark"
          @system-signal="systemSignal"
          @system="system"
          @system-release="systemRelease"
          @stop="stop"
        />
      </template>
      <section v-else-if="page === 'devices'">
        <div class="heading">
          <h1>我的设备</h1>
          <label class="search"
            ><Search /><input type="search" v-model="search" aria-label="搜索设备" placeholder="搜索设备"
          /></label>
        </div>
        <div class="hero">
          <div class="hero-text">
            <div class="hero-label">
              <span class="dot"></span> 本机 · {{ me?.canShare ? '允许被控' : '控制端' }}
            </div>
            <h2>{{ me?.name || name }}</h2>
            <p>{{ me?.canShare ? '其他设备可申请查看；每次共享前仍需在本机选择画面。' : '默认仅作为控制端；开启后同账号设备可申请协助。' }}</p>
            <button
              class="mint"
              data-testid="toggle"
              :disabled="!me || me.busy"
              @click="available(!me?.canShare)"
            >
              <MonitorUp />{{ me?.canShare ? '关闭被控' : '允许被控' }}
            </button>
          </div>
          <Illustration />
        </div>
        <div class="list-title">
          <h3>
            其他在线设备 <small>{{ others.length }}</small>
          </h3>
          <button class="link" @click="guide?.showModal()"><Plus />连接新设备</button>
        </div>
        <div v-if="entries.length" class="devices">
          <article
            class="device"
            v-for="peer in entries"
            :key="peer.id"
            :id="'peer-' + peer.id"
            tabindex="-1"
            :class="peer.kind"
            data-testid="device"
          >
            <div class="iconbox"><component :is="icons[peer.kind]" /><span class="dot"></span></div>
            <div class="name">
              <b>{{ peer.name }}</b
              ><small>{{ peer.id.slice(-6) }}</small>
            </div>
            <span class="tag">{{ peer.busy ? '协助中' : peer.canShare ? '可申请' : '仅发起' }}</span>
            <button
              class="connect"
              data-testid="request"
              :disabled="peer.busy || !peer.canShare || !!me?.busy"
              @click="request(peer.id)"
            >
              发起协助
            </button>
          </article>
        </div>
        <div class="empty" v-else>
          <Monitor />
          <h3>{{ search ? '未找到设备' : '等待其他设备上线' }}</h3>
          <p>
            {{
              search ? '请换个设备名搜索。' : '请在另一台设备登录相同账号，并在要共享画面的设备上允许协助。'
            }}
          </p>
        </div>
      </section>
      <section v-else>
        <div class="heading">
          <h1>最近协助</h1>
          <button class="link" @click="records = []">清空记录</button>
        </div>
        <p>仅在此页面记录最近 20 次协助。退出后清空。</p>
        <div v-if="records.length" class="devices">
          <article class="device log" v-for="r in records" :key="r.id">
            <div class="name">
              <b>{{ r.peer }}</b
              ><small>{{ r.role === 'host' ? '本机共享' : '查看对方' }} · {{ r.when }}</small>
            </div>
            <span>{{ r.reason }}</span>
          </article>
        </div>
        <div v-else class="empty">
          <History />
          <h3>还没有协助记录</h3>
        </div>
      </section>
      <LegacyDirectory
        v-if="user"
        v-show="!session && page === 'devices'"
        :active="!session && page === 'devices'"
        :peers="others"
        @locate="locate"
      />
    </main>
  </div>
  <dialog ref="guide" @click.self="guide?.close()">
    <div class="popup">
      <button class="close" @click="guide?.close()" aria-label="关闭"><X /></button>
      <h2>连接另一台设备</h2>
      <p>两端打开同一个 TapSkip 站点，用同一账号登录。选择不同名称方便区分。</p>
      <p>
        <strong>{{ hostName }}</strong>
      </p>
      <p>
        默认每台设备都是控制端；需要被查看的设备开启「允许被控」。另一端从设备卡发起申请，先由共享方选择画面，再单独确认是否允许标注。
      </p>
      <p>页面内标注只作用于 TapSkip。断线后本场权限失效。回环地址仅供同一台电脑使用。</p>
      <button class="primary" @click="guide?.close()">知道了</button>
    </div>
  </dialog>
</template>
