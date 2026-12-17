<script setup lang="ts">
import { ref, shallowRef, watch } from 'vue'
import { Archive, FolderOpen, X } from 'lucide-vue-next'
import type { Peer } from './hub'
import { limit, parsePadRelay, syncPadRelay, type LegacyRecord } from './padrelay'

const props = defineProps<{ peers: Peer[]; active: boolean }>()
const emit = defineEmits<{ locate: [id: string] }>()
const rows = shallowRef<LegacyRecord[]>([])
const draft = ref('')
const error = ref('')
const dialog = ref<HTMLDialogElement>()
const links = ref(new Map<string, string>())
const candidates = ref(new Map<string, string>())
const syncing = ref(false)
const updated = ref<number | null>(null)
let attempt = 0

// A match has to be confirmed manually. Drop it as soon as the particular
// live connection vanishes, even when another device reuses its name.
watch(
  () => props.peers,
  (peers) => {
    const online = new Set(peers.map((p) => p.id))
    for (const map of [links.value, candidates.value]) {
      for (const [legacy, current] of map) if (!online.has(current)) map.delete(legacy)
    }
  },
)
watch(
  () => props.active,
  (active) => {
    if (!active) dialog.value?.close()
  },
)

function clear() {
  rows.value = []
  links.value.clear()
  candidates.value.clear()
  updated.value = null
}
function dismiss() {
  ++attempt
  draft.value = ''
  error.value = ''
}
function apply(text: string) {
  try {
    const parsed = parsePadRelay(text)
    clear()
    rows.value = parsed
    updated.value = null
    dialog.value?.close()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    draft.value = ''
  }
}
async function sync() {
  if (syncing.value) return
  syncing.value = true
  error.value = ''
  try {
    const feed = await syncPadRelay()
    clear()
    rows.value = feed.records
    updated.value = feed.updated
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    syncing.value = false
  }
}
async function choose(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (file.size > limit) {
    error.value = '设备清单超过 256 KiB'
    return
  }
  const version = ++attempt
  try {
    const contents = await file.text()
    if (version === attempt && dialog.value?.open) apply(contents)
  } catch {
    if (version === attempt) error.value = '读取文件失败，请重新选择'
  }
}
function pick(id: string, event: Event) {
  candidates.value.set(id, (event.target as HTMLSelectElement).value)
}
function associate(id: string) {
  const target = candidates.value.get(id)
  if (!target || ![...props.peers].some((p) => p.id === target) || [...links.value.values()].includes(target))
    return
  links.value.set(id, target)
  candidates.value.delete(id)
}
function linkedName(id: string) {
  const peer = props.peers.find((p) => p.id === links.value.get(id))
  return peer ? `${peer.name} · ${peer.id.slice(-6)}` : ''
}
</script>

<template>
  <section class="legacy" data-testid="legacy">
    <div class="list-title">
      <h3>
        <Archive /> PadRelay 设备 <small>{{ rows.length }}</small>
      </h3>
      <button class="link" data-testid="legacy-sync" :disabled="syncing" @click="sync">
        {{ syncing ? '同步中…' : '同步旧站' }}
      </button>
      <button class="link" data-testid="legacy-open" @click="dialog?.showModal()">
        <FolderOpen /> {{ rows.length ? '替换清单' : '导入清单' }}
      </button>
    </div>
    <p v-if="!rows.length">可导入旧版设备清单，或从已配置的旧站同步状态。数据仅留在当前页面。</p>
    <template v-else>
      <p v-if="updated">
        最近同步于 {{ new Date(updated).toLocaleTimeString('zh-CN') }}。这里只显示设备状态，不包含远程操作权限。
      </p>
      <p v-else>这里显示导出时的资料。请核对设备和编号，再关联已登录 TapSkip 的在线设备。</p>
      <article v-for="row in rows" :key="row.id" class="legacy-card" data-testid="legacy-row">
        <div>
          <b>{{ row.name }}</b
          ><small>{{ row.id }} · {{ row.size }} · {{ updated ? '同步时' : '导出时' }}{{ row.seen }}</small>
          <span>{{ row.capabilities.join(' · ') || '未声明能力' }}</span>
        </div>
        <div v-if="links.has(row.id)" class="legacy-actions">
          <small>{{ linkedName(row.id) }}</small>
          <button class="link" @click="emit('locate', links.get(row.id)!)">查看在线卡片</button>
          <button class="link" @click="links.delete(row.id)">解除关联</button>
        </div>
        <div v-else-if="peers.length" class="legacy-actions">
          <select
            :aria-label="`为 ${row.name} 选择在线设备`"
            :value="candidates.get(row.id) || ''"
            @change="pick(row.id, $event)"
          >
            <option value="">手动选择对应设备</option>
            <option
              v-for="p in peers"
              :key="p.id"
              :value="p.id"
              :disabled="[...links.values()].includes(p.id)"
            >
              {{ p.name }} · {{ p.id.slice(-6) }}
            </option>
          </select>
          <button
            class="secondary"
            :disabled="!candidates.get(row.id) || [...links.values()].includes(candidates.get(row.id)!)"
            @click="associate(row.id)"
          >
            确认关联
          </button>
        </div>
        <small v-else>等待对应设备登录 TapSkip</small>
      </article>
      <button class="link" @click="clear">清空本页清单</button>
    </template>
    <dialog ref="dialog" aria-labelledby="legacy-heading" @close="dismiss">
      <div class="popup">
        <button class="close" aria-label="取消导入" @click="dialog?.close()"><X /></button>
        <h2 id="legacy-heading">导入 PadRelay 清单</h2>
        <p>
          请选择旧站点的设备列表 JSON 文件，或粘贴仅含设备资料的列表。最多 128 台、256
          KiB。请勿提供登录信息或配置文件。
        </p>
        <input type="file" data-testid="legacy-file" accept="application/json,.json" @change="choose" />
        <textarea
          v-model="draft"
          aria-label="设备清单 JSON"
          placeholder='{"devices":[{"id":"phone","name":"我的手机"}]}'
          rows="5"
          maxlength="262144"
          autocomplete="off"
          spellcheck="false"
        ></textarea>
        <p v-if="error" role="alert">{{ error }}</p>
        <button class="primary" data-testid="legacy-apply" :disabled="!draft.trim()" @click="apply(draft)">
          读取本页清单
        </button>
      </div>
    </dialog>
  </section>
</template>

<style scoped>
.legacy h3 {
  display: flex;
  align-items: center;
  gap: 6px;
}
.legacy-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  background: white;
  border: 1px solid var(--line);
  border-radius: 13px;
  padding: 16px;
  margin-top: 12px;
  overflow-wrap: anywhere;
}
.legacy-card small {
  display: block;
  margin: 5px 0;
}
.legacy-card span {
  color: var(--green);
  font-size: 12px;
}
.legacy-actions {
  display: flex;
  gap: 10px;
  align-items: center;
  flex-wrap: wrap;
  min-width: 0;
}
select,
textarea {
  color: inherit;
  font: inherit;
  border: 1px solid var(--line);
  background: white;
  border-radius: 10px;
  padding: 10px;
  max-width: 100%;
}
select {
  min-width: 0;
  max-width: min(240px, 100%);
}
textarea {
  width: 100%;
  margin: 16px 0;
  resize: vertical;
  font-family: monospace;
}
input {
  max-width: 100%;
}
button:disabled {
  opacity: 0.45;
}
[role='alert'] {
  color: #a33327;
}
@media (max-width: 860px) {
  .legacy-card {
    align-items: stretch;
    flex-direction: column;
  }
  .legacy-actions {
    flex-wrap: wrap;
  }
}
</style>
