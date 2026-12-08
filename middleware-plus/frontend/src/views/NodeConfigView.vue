<script setup lang="ts">
// 节点配置：把节点侧的两条配置管理面（WS type=config + HTTP /v1/config）合成一页。
// 后端按「WS 连着就用 WS，否则退回 HTTP」自动选路，这里只呈现结果与「走的是哪条」。
import { computed, ref, watch } from 'vue'
import { CheckIcon, CircleAlertIcon, CopyIcon, DownloadCloudIcon, RefreshCwIcon, SaveIcon } from '@lucide/vue'
import { api } from '../api'
import { useStats } from '../useStats'
import { fetchNodeOpsOverview } from '../lib/nodeops'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import NodeConfigBatch from '@/components/NodeConfigBatch.vue'
import NodePoolExport from '@/components/NodePoolExport.vue'
import { FIELD_MAP, FIELDS, GROUPS, REMOTE_FIELDS, humanBytes } from '@/lib/nodeConfigFields'

type NodeConfig = Record<string, any>

// 托管文档：中间件替这个节点维护的那份「节点启动时会来拉」的配置。
// 凭据键（access-token / node-key / report-token）在服务端就被整键剔除，不会出现在 config 里。
type HubDoc = {
  nodeId: string
  token: string
  url: string
  rev: number
  updatedAt: number
  updatedBy?: string
  keys?: string[]
  stripped?: string[]
  config?: NodeConfig
}

type HubResp = {
  nodeId: string
  exists: boolean
  baseUrl: string // 实际生效的前缀（自动模式下是推断值）
  configured: string // 页面上该填的值，空 = 自动
  autoBase: boolean
  hub?: HubDoc
}

type ConfigResult = {
  nodeId: string
  action: string
  channel: 'ws' | 'http'
  ok: boolean
  error?: string
  config?: NodeConfig
  secretKeys?: string[]
  restartRequiredKeys?: string[]
  remoteProtectedKeys?: string[]
  applied?: string[]
  unknown?: string[]
  restartRequired?: string[]
  persisted?: boolean
  source?: string
  protectedIgnored?: string[]
  version?: string
  capabilities?: string[]
  hub?: HubDoc
  hubSkipped?: string
}

const { nodes } = useStats()
const nodeId = ref('')

// 单节点：读一个节点 → 改 → diff 下发；批量：同一份改动并发下发给多个节点。
const MODES = [
  { key: 'single', label: '单节点' },
  { key: 'batch', label: '批量' },
] as const
const mode = ref<'single' | 'batch'>('single')

// 批量页勾选的节点（NodeConfigBatch 通过 defineModel 回传），页头导出 JSON 与它共用同一批
const batchIds = ref<string[]>([])
const exportIds = computed(() => (mode.value === 'batch' ? batchIds.value : []))

const loading = ref(false)
const error = ref('')
const notice = ref('')
const busy = ref<'' | 'save' | 'apply' | 'refresh'>('')

const snap = ref<NodeConfig>({})
const form = ref<Record<string, any>>({})
const initial = ref<Record<string, any>>({})
const meta = ref({
  channel: '' as '' | 'ws' | 'http',
  version: '',
  caps: [] as string[],
  secretKeys: [] as string[],
  restartKeys: [] as string[],
  remoteProtected: [] as string[],
})

const lastApplied = ref<string[]>([])
const lastUnknown = ref<string[]>([])
const lastRestart = ref<string[]>([])
const lastPersisted = ref(false)
const lastSource = ref('')
const lastIgnored = ref<string[]>([])
const lastHubSkipped = ref('')

// 托管：默认开启——保存并写回 setting.json 时，顺手把这份配置脱敏后托到本平台，
// 并让节点把 remote-config-url 指向它，重启后就能自己把配置拉回来。
const hub = ref<HubDoc | null>(null)
const hubExists = ref(false)
const hubAutoBase = ref(true)
const hubBaseUrl = ref('') // 实际生效
const hubConfigured = ref('') // 显式配置的值（空=自动）
const baseDraft = ref('')
const hubEnabled = ref(true)
const hubBusy = ref<'' | 'base' | 'rotate'>('')
const hubOpen = ref(false)

const node = computed(() => nodes.value.find((n) => n.id === nodeId.value) ?? null)
// 节点当前真正的远端地址 vs 托管地址：不一致时说明「托管文档已更新，但节点还没指向它」
const hubInUse = computed(
  () => Boolean(hub.value?.url) && String(snap.value['remote-config-url'] ?? '') === hub.value?.url,
)
const supportsConfig = computed(() => {
  // 老节点不上报能力清单：按未知处理，仍然放行（只是可能超时）
  if (!meta.value.caps.length) return true
  return meta.value.caps.includes('config')
})

function toForm(key: string, v: any): any {
  const kind = FIELD_MAP[key]?.kind ?? 'text'
  switch (kind) {
    case 'bool':
      return Boolean(v)
    case 'list':
      return Array.isArray(v) ? v.join(', ') : String(v ?? '')
    case 'size':
      return v ? humanBytes(Number(v)) : '0'
    case 'secret':
      return '' // 凭据不回显，留空表示不修改
    default:
      return v === null || v === undefined ? '' : String(v)
  }
}

const secretSet = (key: string) => snap.value[key] === '***'
const isRestart = (key: string) => meta.value.restartKeys.includes(key)
const isRemoteProtected = (key: string) => meta.value.remoteProtected.includes(key)

function fillForm(cfg: NodeConfig) {
  const next: Record<string, any> = {}
  for (const f of [...FIELDS, ...REMOTE_FIELDS]) next[f.key] = toForm(f.key, cfg[f.key])
  form.value = { ...next }
  initial.value = { ...next }
}

function applyMeta(r: ConfigResult) {
  if (r.channel) meta.value.channel = r.channel
  if (r.version) meta.value.version = r.version
  if (r.capabilities) meta.value.caps = r.capabilities
  if (r.secretKeys) meta.value.secretKeys = r.secretKeys
  if (r.restartRequiredKeys) meta.value.restartKeys = r.restartRequiredKeys
  if (r.remoteProtectedKeys) meta.value.remoteProtected = r.remoteProtectedKeys
}

function applyResult(r: ConfigResult) {
  applyMeta(r)
  lastApplied.value = r.applied ?? []
  lastUnknown.value = r.unknown ?? []
  lastRestart.value = r.restartRequired ?? []
  lastPersisted.value = Boolean(r.persisted)
  lastSource.value = r.source ?? ''
  lastIgnored.value = r.protectedIgnored ?? []
  lastHubSkipped.value = r.hubSkipped ?? ''
  if (r.hub) {
    hub.value = r.hub
    hubExists.value = true
  }
}

function applyHubResp(r: HubResp) {
  hubExists.value = Boolean(r.exists)
  hubAutoBase.value = Boolean(r.autoBase)
  hubBaseUrl.value = r.baseUrl ?? ''
  hubConfigured.value = r.configured ?? ''
  baseDraft.value = r.configured ?? ''
  hub.value = r.hub ?? null
}

const hubBaseDirty = computed(() => baseDraft.value.trim() !== hubConfigured.value)

async function loadHub() {
  if (!nodeId.value) return
  try {
    applyHubResp(await api<HubResp>(`/admin/node-config/hosted?nodeId=${encodeURIComponent(nodeId.value)}`))
  } catch {
    // 托管信息取不到不影响节点配置本身的读写，静默即可（保存时后端会再报一次）
  }
}

async function saveHubBase() {
  if (!nodeId.value) return
  hubBusy.value = 'base'
  error.value = ''
  try {
    applyHubResp(
      await api<HubResp>('/admin/node-config/hub', {
        method: 'POST',
        body: JSON.stringify({ nodeId: nodeId.value, baseUrl: baseDraft.value.trim() }),
      }),
    )
    notice.value = baseDraft.value.trim()
      ? '已保存托管对外地址；重新保存一次节点配置，节点才会拿到新地址'
      : '已恢复自动推断（按本页面访问地址）'
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    hubBusy.value = ''
  }
}

async function rotateHub() {
  if (!nodeId.value) return
  if (!confirm('轮换后旧地址立刻失效，已经指向旧地址的节点会拉不到配置，直到重新保存一次配置。继续？')) return
  hubBusy.value = 'rotate'
  error.value = ''
  try {
    applyHubResp(
      await api<HubResp>('/admin/node-config/hub', {
        method: 'POST',
        body: JSON.stringify({ nodeId: nodeId.value, rotateToken: true }),
      }),
    )
    notice.value = '托管地址已轮换；重新保存一次节点配置，节点才会拿到新地址'
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    hubBusy.value = ''
  }
}

async function copyHubUrl() {
  const url = hub.value?.url
  if (!url) return
  try {
    await navigator.clipboard.writeText(url)
    notice.value = '托管地址已复制'
  } catch {
    // 非 HTTPS 页面拿不到 clipboard，退回手动选择
    notice.value = `复制失败，请手动选择：${url}`
  }
}

function ago(ms: number) {
  if (!ms) return ''
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 60) return `${s} 秒前`
  if (s < 3600) return `${Math.round(s / 60)} 分钟前`
  if (s < 86400) return `${Math.round(s / 3600)} 小时前`
  return `${Math.round(s / 86400)} 天前`
}

async function load() {
  if (!nodeId.value) return
  loading.value = true
  error.value = ''
  notice.value = ''
  lastApplied.value = []
  lastUnknown.value = []
  lastRestart.value = []
  lastSource.value = ''
  lastIgnored.value = []
  lastHubSkipped.value = ''
  try {
    const r = await api<ConfigResult>(`/admin/node-config?nodeId=${encodeURIComponent(nodeId.value)}`)
    snap.value = r.config ?? {}
    applyMeta(r)
    fillForm(snap.value)
    await loadHub()
  } catch (e) {
    error.value = (e as Error).message
    snap.value = {}
    form.value = {}
    initial.value = {}
    hub.value = null
    hubExists.value = false
    // 通道/版本徽标不能再留着上一次成功时的旧值——否则会出现「明明提示走 WS，
    // 徽标却写着 WS 长连接」的自相矛盾。用运维概览的实时状态校正。
    try {
      const [n] = await fetchNodeOpsOverview({ nodeIds: [nodeId.value], light: true })
      if (n) {
        meta.value.channel = n.channel
        meta.value.version = n.version
        meta.value.caps = n.capabilities ?? []
      }
    } catch {
      // 概览拉不到就保留原值，别覆盖错误提示本身
    }
  } finally {
    loading.value = false
  }
}

const dirtyKeys = computed(() =>
  [...FIELDS, ...REMOTE_FIELDS]
    .filter((f) => {
      if (FIELD_MAP[f.key]?.kind === 'secret') return String(form.value[f.key] ?? '').trim() !== ''
      return form.value[f.key] !== initial.value[f.key]
    })
    .map((f) => f.key),
)

function buildPayload(keys: string[]) {
  const out: Record<string, any> = {}
  for (const key of keys) {
    const kind = FIELD_MAP[key]?.kind ?? 'text'
    const v = form.value[key]
    if (kind === 'secret') {
      const s = String(v ?? '').trim()
      if (s) out[key] = s // 留空 = 不修改，凭据不会被空值冲掉
      continue
    }
    switch (kind) {
      case 'bool':
        out[key] = Boolean(v)
        break
      case 'list':
        out[key] = String(v ?? '').split(',').map((s) => s.trim()).filter(Boolean)
        break
      default:
        out[key] = String(v ?? '').trim()
    }
  }
  return out
}

async function save(persist: boolean) {
  const keys = dirtyKeys.value
  if (!keys.length) {
    notice.value = '没有需要保存的改动'
    return
  }
  busy.value = persist ? 'save' : 'apply'
  error.value = ''
  notice.value = ''
  try {
    const r = await api<ConfigResult>('/admin/node-config', {
      method: 'POST',
      body: JSON.stringify({ nodeId: nodeId.value, config: buildPayload(keys), persist, hub: hubEnabled.value }),
    })
    applyResult(r)
    if (r.config) {
      snap.value = r.config
      fillForm(r.config)
    }
    if (!persist) {
      notice.value = `已应用 ${keys.length} 项（仅当前进程有效，节点重启后回到 setting.json 的值）`
    } else if (r.hub) {
      notice.value = `已应用 ${keys.length} 项、写回节点 setting.json，并托管为远端配置 rev ${r.hub.rev}`
    } else {
      notice.value = `已应用 ${keys.length} 项并写回节点 setting.json`
    }
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = ''
  }
}

async function refreshRemote() {
  if (!nodeId.value) return
  busy.value = 'refresh'
  error.value = ''
  notice.value = ''
  try {
    // 地址/忽略名单改了但没保存时，节点刷新用的还是旧地址，所以先落一次
    const remoteKeys = dirtyKeys.value.filter((k) => REMOTE_FIELDS.some((f) => f.key === k))
    if (remoteKeys.length) {
      await api<ConfigResult>('/admin/node-config', {
        method: 'POST',
        body: JSON.stringify({ nodeId: nodeId.value, config: buildPayload(remoteKeys), persist: true }),
      })
    }
    const r = await api<ConfigResult>('/admin/node-config/refresh', {
      method: 'POST',
      body: JSON.stringify({ nodeId: nodeId.value }),
    })
    applyResult(r)
    if (r.config) {
      snap.value = r.config
      fillForm(r.config)
    }
    notice.value = r.source ? `已从 ${r.source} 拉取并应用远端配置` : '远端配置已刷新'
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = ''
  }
}

function resetForm() {
  form.value = { ...initial.value }
  notice.value = ''
}

watch(nodeId, () => void load())
watch(nodes, (list) => {
  // 首次进入且只有一个节点时自动选中，少一次点击
  if (!nodeId.value && list.length === 1) nodeId.value = list[0].id
})
</script>

<template>
  <div class="mx-auto max-w-[1200px] px-4 py-5 pb-24 sm:px-[30px]">
    <header class="rise-in flex flex-wrap items-start justify-between gap-4">
      <!-- 标题块吃掉剩余宽度：说明文字自己换行，右侧按钮组不会被挤到第二行 -->
      <div class="min-w-0 flex-1">
        <h1 class="text-[24px] font-medium leading-9 tracking-tight sm:text-[32px] sm:leading-10">节点配置</h1>
        <p class="mt-1 text-xs text-muted-foreground">
          {{
            mode === 'batch'
              ? '同一份改动并发下发给多个节点：留空的字段不写入，各节点已有的值不会被冲掉。'
              : '直接读写节点自己的 setting.json。节点连着 WS 就走长连接，没连上就退回 HTTP 管理面，两条通道在这里合并。'
          }}
        </p>
      </div>
      <div class="flex w-full flex-wrap items-center gap-2 sm:w-auto sm:shrink-0">
        <NodePoolExport :node-ids="exportIds" />
        <div class="flex rounded-[6px] border p-0.5">
          <button
            v-for="m in MODES"
            :key="m.key"
            class="rounded-[4px] px-2.5 py-1 text-xs transition-colors"
            :class="mode === m.key ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground hover:text-foreground'"
            @click="mode = m.key"
          >
            {{ m.label }}
          </button>
        </div>
        <template v-if="mode === 'single'">
          <div class="w-full sm:w-[220px]">
            <Select v-model="nodeId">
              <SelectTrigger size="sm" class="h-[34px] w-full rounded-[6px] text-sm">
                <SelectValue :placeholder="nodes.length ? '选择节点' : '还没有节点'" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem v-for="n in nodes" :key="n.id" :value="n.id">
                  {{ n.label }} · {{ n.id }}
                </SelectItem>
              </SelectContent>
            </Select>
          </div>
          <Button variant="ghost" size="icon-sm" title="重新读取" :disabled="!nodeId || loading" @click="load">
            <RefreshCwIcon class="size-4" :class="loading ? 'animate-spin' : ''" />
          </Button>
        </template>
      </div>
    </header>

    <NodeConfigBatch v-if="mode === 'batch'" v-model:hub-enabled="hubEnabled" v-model:node-ids="batchIds" class="mt-4 block" />

    <div v-if="mode === 'single' && !nodeId" class="mt-6 rounded-[10px] border border-dashed p-10 text-center text-sm text-muted-foreground">
      <p v-if="!nodes.length">还没有节点，先在「接入凭据」里接入第一个上游。</p>
      <p v-else>选择一个节点，读取它的运行时配置。</p>
    </div>

    <template v-else-if="mode === 'single'">
      <!-- 通道与版本：告诉运维这次改动是从哪条路下发的 -->
      <div class="rise-in mt-5 flex flex-wrap items-center gap-2 text-xs text-muted-foreground" style="animation-delay: 40ms">
        <Badge v-if="meta.channel === 'ws'" variant="outline" class="rounded-full px-2 py-0 text-[11px]">WS 长连接</Badge>
        <Badge v-else-if="meta.channel === 'http'" variant="outline" class="rounded-full px-2 py-0 text-[11px]">HTTP 管理面</Badge>
        <span v-if="node">{{ node.label }} · <span class="font-mono">{{ node.id }}</span></span>
        <span v-if="meta.version">版本 {{ meta.version }}</span>
        <span v-if="!node?.ws && !node?.url" class="text-foreground">该节点没有上游地址，只能走 WS</span>
      </div>

      <p v-if="!supportsConfig" class="mt-3 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-muted-foreground">
        <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
        <span>这个节点的能力清单里没有 config，说明版本较旧、不认配置指令。升级节点后这里才能读写配置。</span>
      </p>

      <p v-if="error" class="mt-3 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-foreground">
        <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
        <span class="break-all">{{ error }}</span>
      </p>
      <p v-if="notice" class="mt-3 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-foreground">
        <CheckIcon class="mt-0.5 size-4 shrink-0" />
        <span class="break-all">{{ notice }}</span>
      </p>

      <!-- 上一次操作的结果：哪些键生效了、哪些不认识、哪些要重启 -->
      <div v-if="lastApplied.length || lastUnknown.length || lastRestart.length || lastIgnored.length || lastHubSkipped" class="mt-3 space-y-2 rounded-[10px] border bg-muted/30 p-3 text-xs">
        <div v-if="lastApplied.length" class="flex flex-wrap items-center gap-1.5">
          <span class="text-muted-foreground">已生效</span>
          <Badge v-for="k in lastApplied" :key="k" variant="outline" class="rounded-full px-1.5 py-0 font-mono text-[10px]">{{ k }}</Badge>
          <span v-if="lastPersisted" class="text-muted-foreground">· 已写回 setting.json</span>
        </div>
        <div v-if="lastRestart.length" class="flex flex-wrap items-center gap-1.5">
          <span class="text-foreground">需重启节点才完全生效</span>
          <Badge v-for="k in lastRestart" :key="k" variant="outline" class="rounded-full border-foreground/30 px-1.5 py-0 font-mono text-[10px] text-foreground">{{ k }}</Badge>
        </div>
        <div v-if="lastUnknown.length" class="flex flex-wrap items-center gap-1.5">
          <span class="text-muted-foreground">节点不认识（已跳过）</span>
          <Badge v-for="k in lastUnknown" :key="k" variant="outline" class="rounded-full px-1.5 py-0 font-mono text-[10px]">{{ k }}</Badge>
        </div>
        <div v-if="lastIgnored.length" class="flex flex-wrap items-center gap-1.5">
          <span class="text-muted-foreground">远端配置里被忽略的凭据键</span>
          <Badge v-for="k in lastIgnored" :key="k" variant="outline" class="rounded-full px-1.5 py-0 font-mono text-[10px]">{{ k }}</Badge>
        </div>
        <div v-if="lastHubSkipped" class="text-muted-foreground">未托管：{{ lastHubSkipped }}</div>
        <div v-if="lastSource" class="text-muted-foreground">来源 {{ lastSource }}</div>
      </div>

      <!-- 远端配置：由本平台托管。单独一张卡，因为它决定「节点每次启动会拉回什么」 -->
      <section class="rise-in mt-4 rounded-[10px] border bg-card" style="animation-delay: 70ms">
        <div class="flex flex-wrap items-start justify-between gap-3 border-b px-6 py-4">
          <div class="min-w-0">
            <h2 class="flex flex-wrap items-center gap-2 text-sm font-medium">
              远端配置
              <Badge variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">由本平台托管</Badge>
              <Badge v-if="!hubEnabled" variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal text-muted-foreground">已关闭</Badge>
            </h2>
            <p class="mt-0.5 text-xs text-muted-foreground">
              「保存并写回」时把这份配置脱敏后托管在本平台，并让节点的 remote-config-url 指向它 —— 节点重启后自己回来拉。
              凭据键（access-token / node-key / report-token）不会写进托管文档。
            </p>
          </div>
          <div class="flex items-center gap-3">
            <div class="flex items-center gap-2">
              <button
                type="button"
                role="switch"
                :aria-checked="hubEnabled"
                class="relative h-5 w-9 shrink-0 rounded-full transition-colors"
                :class="hubEnabled ? 'bg-primary' : 'bg-muted'"
                @click="hubEnabled = !hubEnabled"
              >
                <span
                  class="absolute left-0.5 top-0.5 size-4 rounded-full bg-background shadow-sm transition-transform duration-150"
                  :class="hubEnabled ? 'translate-x-4' : 'translate-x-0'"
                />
              </button>
              <span class="text-xs text-muted-foreground">随保存托管</span>
            </div>
            <Button variant="outline" class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" :disabled="busy !== '' || loading" @click="refreshRemote">
              <DownloadCloudIcon class="size-4" />
              {{ busy === 'refresh' ? '拉取中…' : '立即拉取远端配置' }}
            </Button>
          </div>
        </div>

        <div class="divide-y">
          <!-- 托管地址：节点真正会去拉的那个 URL -->
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">托管地址</div>
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap gap-2">
                <input
                  :value="hub?.url ?? ''"
                  readonly
                  class="h-[34px] min-w-0 flex-1 rounded-[6px] border bg-muted/40 px-3 font-mono text-xs text-muted-foreground outline-none"
                  :placeholder="hubExists ? '托管地址未生成' : '保存一次配置后生成'"
                />
                <Button variant="outline" class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" :disabled="!hub?.url" @click="copyHubUrl">
                  <CopyIcon class="size-4" />
                  复制
                </Button>
                <Button variant="ghost" class="h-[34px] rounded-[6px] px-3 text-sm" :disabled="!hubExists || hubBusy !== ''" @click="rotateHub">
                  {{ hubBusy === 'rotate' ? '轮换中…' : '轮换' }}
                </Button>
              </div>
              <p class="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground">
                <span v-if="hub">rev {{ hub.rev }} · {{ ago(hub.updatedAt) }}<span v-if="hub.updatedBy"> · {{ hub.updatedBy }}</span> · {{ hub.keys?.length ?? 0 }} 个键</span>
                <span v-else>还没有托管文档</span>
                <span v-if="hub?.stripped?.length">已剔除凭据 {{ hub.stripped.join('、') }}</span>
                <span v-if="hub?.url && !hubInUse" class="text-foreground">
                  节点当前指向 {{ form['remote-config-url'] || '（未配置）' }}，重新保存一次才会切换过来
                </span>
              </p>
              <button
                v-if="hub?.config"
                class="mt-1 text-[11px] text-muted-foreground underline underline-offset-2 hover:text-foreground"
                @click="hubOpen = !hubOpen"
              >
                {{ hubOpen ? '收起托管 JSON' : '查看托管 JSON' }}
              </button>
              <pre
                v-if="hubOpen && hub?.config"
                class="mt-2 max-h-64 overflow-auto rounded-[6px] border bg-muted/30 p-3 font-mono text-[11px] leading-5"
              >{{ JSON.stringify(hub.config, null, 2) }}</pre>
            </div>
          </div>

          <!-- 对外地址：反向代理 / 容器端口映射时，自动推断的地址节点往往连不上 -->
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">托管对外地址</div>
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap gap-2">
                <input
                  v-model="baseDraft"
                  class="h-[34px] min-w-0 flex-1 rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                  placeholder="留空 = 按本页面访问地址自动推断"
                />
                <Button
                  variant="outline"
                  class="h-[34px] rounded-[6px] px-3 text-sm"
                  :disabled="hubBusy !== '' || !hubBaseDirty"
                  @click="saveHubBase"
                >
                  {{ hubBusy === 'base' ? '保存中…' : '保存' }}
                </Button>
              </div>
              <p class="mt-1 text-[11px] text-muted-foreground">
                节点必须能访问到这个地址，如 http://10.0.0.5:8091。
                <span v-if="hubAutoBase">当前自动推断为 {{ hubBaseUrl || '未确定' }}。</span>
              </p>
            </div>
          </div>

          <!-- 节点自己的那两个字段：托管是默认行为，但仍允许改回自定义地址 -->
          <div class="bg-muted/20 px-6 py-2 text-[11px] text-muted-foreground">
            节点实际的远端配置字段（保存「托管」后这里会变成上面的托管地址；改成别的地址即视为不使用本平台托管）
          </div>
          <div v-for="f in REMOTE_FIELDS" :key="f.key" class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">
              {{ f.label }}
              <Badge v-if="isRemoteProtected(f.key)" variant="outline" class="ml-1 rounded-full px-1.5 py-0 text-[10px] font-normal">受保护</Badge>
            </div>
            <div class="min-w-0 flex-1">
              <input
                v-model="form[f.key]"
                class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                :placeholder="f.key === 'remote-config-url' ? 'https://example.com/node.json' : '如 access-token, port'"
              />
              <p class="mt-1 text-[11px] text-muted-foreground">{{ f.hint }}</p>
            </div>
          </div>
        </div>
      </section>

      <!-- 各项配置分卡展示 -->
      <section
        v-for="(g, gi) in GROUPS"
        :key="g.key"
        class="rise-in mt-4 rounded-[10px] border bg-card"
        :style="{ animationDelay: `${100 + gi * 30}ms` }"
      >
        <div class="border-b px-6 py-4">
          <h2 class="text-sm font-medium">{{ g.title }}</h2>
          <p class="mt-0.5 text-xs text-muted-foreground">{{ g.desc }}</p>
        </div>
        <div class="divide-y">
          <div v-for="f in g.fields" :key="f.key" class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">
              {{ f.label }}
              <Badge v-if="isRestart(f.key)" variant="outline" class="ml-1 rounded-full border-foreground/30 px-1.5 py-0 text-[10px] font-normal text-foreground">需重启</Badge>
            </div>

            <div class="min-w-0 flex-1">
              <!-- 布尔：开关 -->
              <div v-if="f.kind === 'bool'" class="flex items-center gap-2.5 pt-1.5">
                <button
                  type="button"
                  role="switch"
                  :aria-checked="Boolean(form[f.key])"
                  class="relative h-5 w-9 shrink-0 rounded-full transition-colors"
                  :class="form[f.key] ? 'bg-primary' : 'bg-muted'"
                  @click="form[f.key] = !form[f.key]"
                >
                  <span
                    class="absolute left-0.5 top-0.5 size-4 rounded-full bg-background shadow-sm transition-transform duration-150"
                    :class="form[f.key] ? 'translate-x-4' : 'translate-x-0'"
                  />
                </button>
                <span class="text-xs text-muted-foreground">{{ form[f.key] ? '已启用' : '已关闭' }}</span>
              </div>

              <!-- 凭据：不回显，留空表示不修改 -->
              <input
                v-else-if="f.kind === 'secret'"
                v-model="form[f.key]"
                type="password"
                autocomplete="new-password"
                class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                :placeholder="secretSet(f.key) ? '已设置（不回显），留空表示不修改' : '未设置'"
              />

              <!-- 其余：单行输入 -->
              <input
                v-else
                v-model="form[f.key]"
                class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                :placeholder="f.kind === 'number' ? '如 60' : f.kind === 'size' ? '如 32MB' : '留空表示不设置'"
              />

              <p class="mt-1 text-[11px] text-muted-foreground">
                {{ f.hint }}
                <span v-if="secretSet(f.key)" class="ml-1">· 当前已配置，不会随页面回显</span>
              </p>
            </div>
          </div>
        </div>
      </section>

      <!-- 改动汇总 + 保存 -->
      <div class="rise-in sticky bottom-0 z-10 mt-4 flex flex-wrap items-center gap-3 rounded-[10px] border bg-card/95 px-6 py-3 backdrop-blur">
        <span class="text-xs text-muted-foreground">
          {{ dirtyKeys.length ? `${dirtyKeys.length} 项待保存` : '没有改动' }}
          <span v-if="dirtyKeys.length" class="ml-1 font-mono">{{ dirtyKeys.join(', ') }}</span>
        </span>
        <div class="ml-auto flex items-center gap-2">
          <Button variant="ghost" class="h-[34px] rounded-[6px] px-3 text-sm" :disabled="!dirtyKeys.length || busy !== ''" @click="resetForm">
            放弃改动
          </Button>
          <Button
            variant="outline"
            class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
            :disabled="!dirtyKeys.length || busy !== '' || !supportsConfig"
            @click="save(false)"
          >
            {{ busy === 'apply' ? '应用中…' : '仅本次生效' }}
          </Button>
          <Button
            class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
            :disabled="!dirtyKeys.length || busy !== '' || !supportsConfig"
            @click="save(true)"
          >
            <SaveIcon class="size-4" />
            {{ busy === 'save' ? '保存中…' : hubEnabled ? '保存并托管' : '保存并写回 setting.json' }}
          </Button>
        </div>
      </div>
    </template>
  </div>
</template>
