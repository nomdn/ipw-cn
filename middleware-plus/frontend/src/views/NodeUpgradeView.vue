<script setup lang="ts">
// 节点升级：OTA 下发、重启、版本/在线时长/掉线次数的统一入口。
//
// 后端按「WS 连着走 WS，否则走 HTTP /v1/ota、/v1/restart」自动选路；
// OTA 与重启都是异步的：受理后节点会下载/重启并断连，最终结果以节点重连上报的版本为准，
// 所以这里在任务未结束期间轮询 /admin/node-ops，直到任务 done 或超时。
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  CheckIcon,
  CircleAlertIcon,
  HistoryIcon,
  PowerIcon,
  RefreshCwIcon,
  RocketIcon,
  ServerIcon,
  TriangleAlertIcon,
} from '@lucide/vue'
import { api } from '../api'
import { useStats } from '../useStats'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import NodeUpgradeBatch from '@/components/NodeUpgradeBatch.vue'
import { ago, fmtDuration, fmtTime, stageLabel, statusOf, type OpsInfo, type OpsTask } from '@/lib/nodeops'

const { nodes, load: loadNodes } = useStats()

// 单节点：看细节、发单个指令；批量：一次下发到多个节点，并在一张表里跟进度。
const MODES = [
  { key: 'single', label: '单节点' },
  { key: 'batch', label: '批量' },
] as const
const mode = ref<'single' | 'batch'>('single')

const nodeId = ref('')
const info = ref<OpsInfo | null>(null)
const loading = ref(false)
const error = ref('')

const version = ref('')
const assetBase = ref('')
const directUrl = ref('')
const sha256 = ref('')
const advanced = ref(false)
const otaBusy = ref(false)
const otaError = ref('')
const otaNotice = ref('')

const restartOpen = ref(false)
const restartReason = ref('')
const restartBusy = ref(false)
const restartError = ref('')

let pollTimer: ReturnType<typeof setTimeout> | undefined

const status = computed(() => statusOf(info.value?.status))
const caps = computed(() => info.value?.capabilities ?? [])
// 能力清单为空 = 老节点没上报，不能据此拦（允许试一次）；非空但没有 ota/restart 才是明确不支持。
const supportsOTA = computed(() => !caps.value.length || Boolean(info.value?.supports?.ota))
const supportsRestart = computed(() => !caps.value.length || Boolean(info.value?.supports?.restart))
const channelLabel = computed(() => (info.value?.channel === 'http' ? 'HTTP 管理面' : info.value?.channel === 'ws' ? 'WS 长连接' : '不可达'))

// 老节点/本地构建的 VERSION 是空的，直接显示「最后上报 X 前」会让人以为有版本但没显示。
const versionHint = computed(() => {
  const s = info.value
  if (!s) return ''
  if (s.version) return s.versionAt ? `最后上报 ${ago(s.versionAt)}` : ''
  return '节点注册时没带版本号（本地构建常为空），升级到正式版本后会显示'
})

const uptimeText = computed(() => {  const s = info.value
  if (!s) return '—'
  if (s.processUptimeSeconds > 0) return fmtDuration(s.processUptimeSeconds)
  if (s.connectionUptimeSeconds > 0) return fmtDuration(s.connectionUptimeSeconds)
  return '—'
})
const uptimeHint = computed(() => {
  const s = info.value
  if (!s) return ''
  if (s.processUptimeSeconds > 0) return s.processStartedAt ? `进程启动于 ${fmtTime(s.processStartedAt)}` : '节点自己上报的进程运行时长'
  if (s.connectionUptimeSeconds > 0) return `只是本次连接时长，连接建立于 ${fmtTime(s.connectedAt ?? 0)}`
  return '节点离线，无法得知运行时长'
})

const otaReady = computed(() => version.value.trim() !== '' || directUrl.value.trim() !== '')
const runningTasks = computed(() => (info.value?.tasks ?? []).filter((t) => !t.done))

function taskBadgeVariant(t: OpsTask): 'default' | 'secondary' | 'destructive' | 'outline' {
  if (t.stage === 'failed' || (t.done && !t.ok)) return 'destructive'
  if (t.done) return 'default'
  return 'secondary'
}

async function load(silent = false) {
  if (!nodeId.value) return
  if (!silent) loading.value = true
  error.value = ''
  try {
    info.value = await api<OpsInfo>(`/admin/node-ops?nodeId=${encodeURIComponent(nodeId.value)}`)
  } catch (e) {
    error.value = (e as Error).message
    info.value = null
  } finally {
    loading.value = false
    schedulePoll()
  }
}

// 任务没结束就继续轮询：OTA 的下载+替换可能几分钟，重启一般十几秒。
function schedulePoll() {
  if (pollTimer) clearTimeout(pollTimer)
  if (runningTasks.value.length) {
    pollTimer = setTimeout(() => load(true), 2000)
  }
}

async function submitOTA() {
  if (!otaReady.value || !nodeId.value) return
  otaBusy.value = true
  otaError.value = ''
  otaNotice.value = ''
  try {
    const r = await api<{ ok: boolean; task: OpsTask }>('/admin/node-ops/ota', {
      method: 'POST',
      body: JSON.stringify({
        nodeId: nodeId.value,
        version: version.value.trim(),
        assetBase: assetBase.value.trim(),
        url: directUrl.value.trim(),
        sha256: sha256.value.trim(),
      }),
    })
    if (r.task?.stage === 'failed') {
      otaError.value = r.task.error || '节点拒绝了 OTA 指令'
    } else {
      otaNotice.value = r.task?.channel === 'http'
        ? '已通过 HTTP 下发，节点没有 WS 连接，进度只能靠轮询版本变化'
        : '节点已受理，正在下载并安装；完成后它会重启并重新连上，这里会自动刷新结果'
    }
    await load(true)
  } catch (e) {
    otaError.value = (e as Error).message
    await load(true)
  } finally {
    otaBusy.value = false
  }
}

async function submitRestart() {
  if (!nodeId.value) return
  restartBusy.value = true
  restartError.value = ''
  try {
    const r = await api<{ ok: boolean; task: OpsTask }>('/admin/node-ops/restart', {
      method: 'POST',
      body: JSON.stringify({ nodeId: nodeId.value, reason: restartReason.value.trim() }),
    })
    if (r.task?.stage === 'failed') {
      restartError.value = r.task.error || '节点拒绝了重启指令'
      await load(true)
      return
    }
    restartOpen.value = false
    restartReason.value = ''
    await load(true)
  } catch (e) {
    restartError.value = (e as Error).message
    await load(true)
  } finally {
    restartBusy.value = false
  }
}

watch(nodeId, () => {
  info.value = null
  otaError.value = ''
  otaNotice.value = ''
  load()
})

onBeforeUnmount(() => {
  if (pollTimer) clearTimeout(pollTimer)
})

async function init() {
  if (!nodes.value.length) await loadNodes(true)
  if (!nodeId.value && nodes.value.length) nodeId.value = nodes.value[0].id
  if (nodeId.value) await load()
}
init()
</script>

<template>
  <div class="mx-auto max-w-[1200px] px-4 py-5 pb-16 sm:px-[30px]">
    <header class="flex flex-wrap items-start justify-between gap-3">
      <!-- 标题块吃掉剩余宽度：说明文字自己换行，右侧按钮组不会被挤到第二行 -->
      <div class="min-w-0 flex-1">
        <h1 class="text-[22px] font-medium leading-8 tracking-tight">节点升级</h1>
        <p class="mt-1 text-sm text-muted-foreground">
          {{
            mode === 'batch'
              ? '把 OTA 或重启一次下发给多个节点，并在同一张表里看版本、运行时长、掉线次数与任务进度。'
              : '下发 OTA、重启节点，并查看版本、在线时长与掉线次数。OTA/重启会让节点断连重启，结果以它重新连上后上报的版本为准。'
          }}
        </p>
      </div>
      <div class="flex w-full flex-wrap items-center gap-2 sm:w-auto sm:shrink-0">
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
          <div class="w-full sm:w-[210px]">
            <Select v-model="nodeId">
              <SelectTrigger size="sm" class="h-[34px] w-full rounded-[6px] text-sm">
                <SelectValue placeholder="选择节点" />
              </SelectTrigger>
              <SelectContent class="max-w-[min(92vw,320px)]">
                <SelectItem v-for="n in nodes" :key="n.id" :value="n.id">{{ n.label }} · {{ n.id }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <Button variant="outline" class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" :disabled="loading || !nodeId" @click="load()">
            <RefreshCwIcon class="size-4" :class="loading ? 'animate-spin' : ''" />
            刷新
          </Button>
        </template>
      </div>
    </header>

    <NodeUpgradeBatch v-if="mode === 'batch'" class="mt-4 block" />

    <p v-if="mode === 'single' && error" class="mt-4 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-muted-foreground">
      <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
      {{ error }}
    </p>

    <template v-if="mode === 'single' && info">
      <!-- 概览：版本 / 状态 / 运行时长 / 掉线次数 -->
      <section class="rise-in mt-4 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <div class="rounded-[10px] border bg-card px-5 py-4">
          <div class="flex items-center gap-1.5 text-xs text-muted-foreground"><RocketIcon class="size-3.5" />当前版本</div>
          <div class="mt-2 font-mono text-[22px] leading-7">{{ info.version || '未上报' }}</div>
          <div class="mt-1 text-[11px] text-muted-foreground">
            {{ versionHint }}
          </div>
        </div>

        <div class="rounded-[10px] border bg-card px-5 py-4">
          <div class="flex items-center gap-1.5 text-xs text-muted-foreground"><ServerIcon class="size-3.5" />连接状态</div>
          <div class="mt-2 flex items-center gap-2 text-[22px] leading-7">
            <span class="size-2 rounded-full" :class="status.dot" />
            {{ status.label }}
          </div>
          <div class="mt-1 text-[11px] text-muted-foreground">{{ channelLabel }} · 最后活动 {{ ago(info.lastSeen) }}</div>
        </div>

        <div class="rounded-[10px] border bg-card px-5 py-4">
          <div class="flex items-center gap-1.5 text-xs text-muted-foreground"><HistoryIcon class="size-3.5" />在线时长</div>
          <div class="mt-2 text-[22px] leading-7">{{ uptimeText }}</div>
          <div class="mt-1 text-[11px] text-muted-foreground">{{ uptimeHint }}</div>
        </div>

        <div class="rounded-[10px] border bg-card px-5 py-4">
          <div class="flex items-center gap-1.5 text-xs text-muted-foreground"><TriangleAlertIcon class="size-3.5" />掉线次数</div>
          <div class="mt-2 text-[22px] leading-7">{{ info.disconnects }}<span class="ml-1 text-xs text-muted-foreground">次 / 共连接 {{ info.connects }} 次</span></div>
          <div class="mt-1 text-[11px] text-muted-foreground">
            {{ info.lastDisconnectedAt ? `最后一次 ${ago(info.lastDisconnectedAt)}` : '还没记录到掉线' }}
          </div>
        </div>
      </section>

      <!-- 能力清单：说明这个节点能接哪些指令 -->
      <div class="mt-3 flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
        <span>节点能力</span>
        <Badge v-if="!caps.length" variant="outline" class="rounded-full px-2 py-0 text-[11px] font-normal">未上报（老版本）</Badge>
        <Badge v-for="c in caps" :key="c" variant="outline" class="rounded-full px-2 py-0 text-[11px] font-normal">{{ c }}</Badge>
        <span class="ml-1">· 本次下发走 {{ info.channel === 'http' ? 'HTTP 管理面' : info.channel === 'ws' ? 'WS 长连接' : '不可达通道' }}</span>
      </div>

      <!-- OTA -->
      <section class="rise-in mt-4 rounded-[10px] border bg-card" style="animation-delay: 60ms">
        <div class="flex flex-wrap items-start justify-between gap-3 border-b px-6 py-4">
          <div>
            <h2 class="text-sm font-medium">下发 OTA</h2>
            <p class="mt-0.5 text-xs text-muted-foreground">
              节点下载新二进制、校验、原子替换后重启。按版本下发时，节点会按自己的平台计算资产名。
            </p>
          </div>
          <Badge v-if="!supportsOTA" variant="destructive" class="rounded-full px-2 py-0 text-[11px] font-normal">该节点不支持 OTA</Badge>
        </div>

        <div class="divide-y">
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">目标版本</div>
            <div class="min-w-0 flex-1">
              <input
                v-model="version"
                class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                placeholder="如 v1.2.3（留空则用下方直发地址）"
              />
              <p class="mt-1 text-[11px] text-muted-foreground">release tag，带不带 v 都行；与直发地址二选一</p>
            </div>
          </div>

          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">资产基址</div>
            <div class="min-w-0 flex-1">
              <input
                v-model="assetBase"
                class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                placeholder="留空用节点默认 GitHub Releases"
              />
              <p class="mt-1 text-[11px] text-muted-foreground">私有镜像或自建发布站时填：{基址}/{版本}/lemonipw-{os}-{arch}</p>
            </div>
          </div>

          <div class="px-6 py-2">
            <button class="text-xs text-muted-foreground hover:text-foreground" @click="advanced = !advanced">
              {{ advanced ? '收起高级选项' : '高级选项：直发下载地址 / sha256 校验' }}
            </button>
          </div>

          <template v-if="advanced">
            <div class="flex flex-wrap items-start gap-4 px-6 py-3">
              <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">直发地址</div>
              <div class="min-w-0 flex-1">
                <input
                  v-model="directUrl"
                  class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                  placeholder="https://example.com/lemonipw-windows-amd64.exe"
                />
                <p class="mt-1 text-[11px] text-muted-foreground">填了它就走直连下载，忽略目标版本与资产基址</p>
              </div>
            </div>
            <div class="flex flex-wrap items-start gap-4 px-6 py-3">
              <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">sha256</div>
              <div class="min-w-0 flex-1">
                <input
                  v-model="sha256"
                  class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                  placeholder="可选，64 位 hex，填了就强校验"
                />
              </div>
            </div>
          </template>

          <div class="flex flex-wrap items-center gap-3 px-6 py-4">
            <Button
              class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
              :disabled="otaBusy || loading || !otaReady || !supportsOTA"
              @click="submitOTA"
            >
              <RocketIcon class="size-4" />
              {{ otaBusy ? '下发中…' : '下发 OTA' }}
            </Button>
            <span class="text-[11px] text-muted-foreground">
              升级期间节点会短暂不可用；同一时刻只允许一个 OTA 任务。
            </span>
          </div>

          <p v-if="otaError" class="flex items-start gap-1.5 px-6 py-3 text-xs text-destructive">
            <CircleAlertIcon class="mt-0.5 size-3.5 shrink-0" />{{ otaError }}
          </p>
          <p v-else-if="otaNotice" class="flex items-start gap-1.5 px-6 py-3 text-xs text-muted-foreground">
            <CheckIcon class="mt-0.5 size-3.5 shrink-0" />{{ otaNotice }}
          </p>
        </div>
      </section>

      <!-- 重启 -->
      <section class="rise-in mt-4 rounded-[10px] border bg-card" style="animation-delay: 120ms">
        <div class="flex flex-wrap items-start justify-between gap-3 px-6 py-4">
          <div>
            <h2 class="text-sm font-medium">重启节点</h2>
            <p class="mt-0.5 text-xs text-muted-foreground">
              只重启进程，不换二进制。适合让「需重启才生效」的配置落地，比走一次 OTA 轻。
            </p>
          </div>
          <Button
            variant="outline"
            class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
            :disabled="loading || !supportsRestart"
            @click="restartOpen = true"
          >
            <PowerIcon class="size-4" />
            重启节点
          </Button>
        </div>
        <p v-if="!supportsRestart" class="border-t px-6 py-3 text-xs text-muted-foreground">
          该节点版本不支持远程重启（能力清单里没有 restart）。可以先用上面的 OTA 升级到新版节点，之后这里就能用了。
        </p>
      </section>

      <!-- 任务历史 -->
      <section class="rise-in mt-4 rounded-[10px] border bg-card" style="animation-delay: 180ms">
        <div class="flex items-center justify-between border-b px-6 py-4">
          <h2 class="text-sm font-medium">最近任务</h2>
          <span class="text-xs text-muted-foreground">{{ info.tasks.length ? `共 ${info.tasks.length} 条` : '' }}</span>
        </div>
        <div v-if="!info.tasks.length" class="px-6 py-6 text-xs text-muted-foreground">
          还没有 OTA 或重启记录。下发后会在这里看到进度与结果。
        </div>
        <div v-else class="divide-y">
          <div v-for="t in info.tasks" :key="t.id" class="flex flex-wrap items-start gap-3 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[92px]">{{ t.kind === 'ota' ? 'OTA 升级' : '重启节点' }}</div>
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2">
                <Badge :variant="taskBadgeVariant(t)" class="rounded-full px-2 py-0 text-[11px] font-normal">{{ stageLabel(t) }}</Badge>
                <span class="text-xs text-muted-foreground">{{ t.channel === 'http' ? 'HTTP' : 'WS' }}</span>
                <span v-if="t.kind === 'ota' && t.toVersion" class="font-mono text-xs text-muted-foreground">
                  {{ t.fromVersion || '?' }} → {{ t.toVersion }}
                </span>
                <span v-else-if="t.fromVersion" class="font-mono text-xs text-muted-foreground">当前 {{ t.fromVersion }}</span>
                <span class="text-xs text-muted-foreground">{{ ago(t.startedAt) }}</span>
              </div>
              <p v-if="t.error" class="mt-1 text-xs text-destructive">{{ t.error }}</p>
              <p v-else-if="t.note" class="mt-1 text-xs text-muted-foreground">{{ t.note }}</p>
            </div>
          </div>
        </div>
      </section>
    </template>

    <!-- 重启确认 -->
    <Dialog v-model:open="restartOpen">
      <DialogContent class="gap-0 p-0 sm:max-w-[480px]">
        <DialogHeader class="px-6 pb-4 pt-6">
          <DialogTitle class="text-[18px] leading-6">重启节点 {{ info?.label || info?.nodeId }}？</DialogTitle>
          <DialogDescription>
            节点会立即停机并重新拉起，期间拨测会失败、控制台短暂显示离线。重启后配置里「需重启」的项才会完全生效。
          </DialogDescription>
        </DialogHeader>
        <div class="border-y px-6 py-4">
          <label class="text-xs text-muted-foreground">原因（可选，写进节点日志便于回溯）</label>
          <input
            v-model="restartReason"
            class="mt-1.5 h-[34px] w-full rounded-[6px] border bg-background px-3 text-sm outline-none placeholder:text-muted-foreground focus:border-foreground/30"
            placeholder="如：应用端口修改"
          />
          <p v-if="restartError" class="mt-2 flex items-start gap-1.5 text-xs text-destructive">
            <CircleAlertIcon class="mt-0.5 size-3.5 shrink-0" />{{ restartError }}
          </p>
        </div>
        <DialogFooter class="items-center gap-3 px-6 py-4">
          <Button variant="outline" class="h-[34px] rounded-[6px] px-3 text-sm" @click="restartOpen = false">取消</Button>
          <Button class="h-[34px] rounded-[6px] px-3 text-sm" :disabled="restartBusy" @click="submitRestart">
            {{ restartBusy ? '下发中…' : '确认重启' }}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
