<script setup lang="ts">
// 批量升级：一次把 OTA / 重启下发到多个节点，并在一张表里跟进度。
//
// 与单节点页的分工：这里只做「批量下发 + 批量查看」（版本、运行时长、掉线次数），
// 单个节点的细节（能力清单、任务历史、托管配置）仍在单节点视图里看。
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  CheckIcon,
  CircleAlertIcon,
  ListChecksIcon,
  PowerIcon,
  RefreshCwIcon,
  RocketIcon,
} from '@lucide/vue'
import { api } from '../api'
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
import NodeTargetPicker from '@/components/NodeTargetPicker.vue'
import { ago, fetchNodeOpsOverview, fmtDuration, stageLabel, statusOf, type OpsInfo, type OpsTask } from '@/lib/nodeops'

type BatchItem = { nodeId: string; label: string; ok: boolean; error?: string; task?: OpsTask }
type BatchResp = { ok: boolean; total: number; accepted: number; failed: number; items: BatchItem[] }

const nodes = ref<OpsInfo[]>([])
const nodesLoading = ref(false)
const pickerOpen = ref(false)
const ids = ref<string[]>([])

const version = ref('')
const assetBase = ref('')
const directUrl = ref('')
const sha256 = ref('')
const advanced = ref(false)

const confirmOpen = ref(false)
const confirmKind = ref<'ota' | 'restart'>('ota')
const reason = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')

// nodeId → 该节点最新一条任务（提交时的受理帧 + 之后的轮询结果）
const tasks = ref<Record<string, OpsTask>>({})

let pollTimer: ReturnType<typeof setTimeout> | undefined
// 轮询上限：节点彻底消失时任务永远不会 done，不设上限就会一直打接口
const POLL_MAX = 300
let pollCount = 0

const selected = computed<OpsInfo[]>(() => {
  const map = new Map(nodes.value.map((n) => [n.nodeId, n]))
  return ids.value.map((id) => map.get(id)).filter((n): n is OpsInfo => Boolean(n))
})

const stats = computed(() => {
  const list = selected.value
  const versions = new Map<string, number>()
  for (const n of list) {
    const v = n.version || '版本未上报'
    versions.set(v, (versions.get(v) ?? 0) + 1)
  }
  return {
    total: list.length,
    online: list.filter((n) => n.status === 'online').length,
    offline: list.filter((n) => n.status === 'offline').length,
    disconnects: list.reduce((a, n) => a + n.disconnects, 0),
    versions: [...versions.entries()].sort((a, b) => b[1] - a[1]),
    noOTA: list.filter((n) => n.capabilities.length > 0 && !n.supports?.ota).length,
    noRestart: list.filter((n) => n.capabilities.length > 0 && !n.supports?.restart).length,
    unreachable: list.filter((n) => !n.channel).length,
  }
})

const otaReady = computed(() => version.value.trim() !== '' || directUrl.value.trim() !== '')
const pending = computed(() =>
  ids.value.some((id) => {
    const t = tasks.value[id]
    return Boolean(t && !t.done)
  }),
)

function taskOf(id: string): OpsTask | undefined {
  return tasks.value[id]
}

/** 把一轮 overview 里的最新任务合并进 tasks（比已有任务新才覆盖）。 */
function mergeTasks(list: OpsInfo[]) {
  const next = { ...tasks.value }
  for (const n of list) {
    const t = n.tasks?.[0]
    if (!t) continue
    const cur = next[n.nodeId]
    if (!cur || t.startedAt >= cur.startedAt) next[n.nodeId] = t
  }
  tasks.value = next
}

async function loadNodes(light = false) {
  nodesLoading.value = true
  try {
    nodes.value = await fetchNodeOpsOverview({ light })
    mergeTasks(nodes.value)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    nodesLoading.value = false
  }
}

/** 轮询只取选中节点，合并进现有列表（不动别人的状态，也不重排列表）。 */
async function refreshSelected() {
  if (!ids.value.length) return
  try {
    const list = await fetchNodeOpsOverview({ nodeIds: ids.value, light: true })
    const byId = new Map(list.map((n) => [n.nodeId, n]))
    nodes.value = nodes.value.map((n) => byId.get(n.nodeId) ?? n)
    mergeTasks(list)
  } catch {
    // 轮询失败不打断页面，下一轮再试
  }
}

function schedulePoll() {
  if (pollTimer) clearTimeout(pollTimer)
  if (!pending.value) {
    pollCount = 0
    return
  }
  if (pollCount >= POLL_MAX) {
    notice.value = '任务长时间未结束，已停止自动刷新；点右上角刷新按钮可继续查看。'
    return
  }
  pollTimer = setTimeout(async () => {
    pollTimer = undefined
    pollCount += 1
    await refreshSelected()
    schedulePoll()
  }, 2000)
}

function toggle(id: string) {
  ids.value = ids.value.includes(id) ? ids.value.filter((x) => x !== id) : [...ids.value, id]
}

function openConfirm(kind: 'ota' | 'restart') {
  error.value = ''
  notice.value = ''
  if (!ids.value.length) {
    error.value = '先选择要下发的节点'
    return
  }
  if (kind === 'ota' && !otaReady.value) {
    error.value = '目标版本与直发地址至少填一项'
    return
  }
  confirmKind.value = kind
  reason.value = ''
  confirmOpen.value = true
}

async function submit() {
  const kind = confirmKind.value
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    const r = await api<BatchResp>('/admin/node-ops/batch', {
      method: 'POST',
      body: JSON.stringify({
        nodeIds: ids.value,
        kind,
        version: version.value.trim(),
        assetBase: assetBase.value.trim(),
        url: directUrl.value.trim(),
        sha256: sha256.value.trim(),
        reason: reason.value.trim(),
      }),
    })
    const next = { ...tasks.value }
    for (const it of r.items) {
      if (it.task) next[it.nodeId] = it.task
    }
    tasks.value = next
    notice.value =
      kind === 'ota'
        ? `${r.accepted}/${r.total} 个节点已受理 OTA；下载安装完成后它们会重启并重新连上`
        : `${r.accepted}/${r.total} 个节点已受理重启；重新连上后这里会显示结果`
    if (r.failed) error.value = `${r.failed} 个节点没有被受理，原因见表格每行`
    confirmOpen.value = false
    pollCount = 0
    await refreshSelected()
    schedulePoll()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}

watch(ids, () => {
  notice.value = ''
  error.value = ''
  schedulePoll()
})

onMounted(async () => {
  await loadNodes()
  // 默认全不选：批量操作是破坏性的，不能让页面一打开就处于「选中全部」的状态
})

onBeforeUnmount(() => {
  if (pollTimer) clearTimeout(pollTimer)
})
</script>

<template>
  <div>
    <!-- 概览 -->
    <section class="rise-in grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <div class="rounded-[10px] border bg-card px-5 py-4">
        <div class="text-xs text-muted-foreground">已选节点</div>
        <div class="mt-2 text-[22px] leading-7">{{ stats.total }}</div>
        <div class="mt-1 text-[11px] text-muted-foreground">在线 {{ stats.online }} · 离线 {{ stats.offline }} · 不可达 {{ stats.unreachable }}</div>
      </div>
      <div class="rounded-[10px] border bg-card px-5 py-4">
        <div class="text-xs text-muted-foreground">版本分布</div>
        <div class="mt-2 flex flex-wrap items-center gap-1.5">
          <Badge v-for="[v, n] in stats.versions" :key="v" variant="outline" class="rounded-full px-2 py-0 font-mono text-[11px] font-normal">
            {{ v }} × {{ n }}
          </Badge>
          <span v-if="!stats.versions.length" class="text-[22px] leading-7 text-muted-foreground">—</span>
        </div>
        <div class="mt-1 text-[11px] text-muted-foreground">同一版本才能一起升级，跨版本先分批</div>
      </div>
      <div class="rounded-[10px] border bg-card px-5 py-4">
        <div class="text-xs text-muted-foreground">累计掉线</div>
        <div class="mt-2 text-[22px] leading-7">{{ stats.disconnects }}<span class="ml-1 text-xs text-muted-foreground">次</span></div>
        <div class="mt-1 text-[11px] text-muted-foreground">本服务记录的连接断开次数之和</div>
      </div>
      <div class="rounded-[10px] border bg-card px-5 py-4">
        <div class="text-xs text-muted-foreground">能力缺口</div>
        <div class="mt-2 text-[22px] leading-7">{{ stats.noOTA + stats.noRestart }}<span class="ml-1 text-xs text-muted-foreground">个节点</span></div>
        <div class="mt-1 text-[11px] text-muted-foreground">不支持 OTA {{ stats.noOTA }} · 不支持重启 {{ stats.noRestart }}</div>
      </div>
    </section>

    <p v-if="error" class="mt-3 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-foreground">
      <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
      <span class="break-all">{{ error }}</span>
    </p>
    <p v-if="notice" class="mt-3 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-foreground">
      <CheckIcon class="mt-0.5 size-4 shrink-0" />
      <span class="break-all">{{ notice }}</span>
    </p>

    <!-- 节点表：勾选即加入本次批量 -->
    <section class="rise-in mt-4 rounded-[10px] border bg-card">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b px-6 py-4">
        <div>
          <h2 class="text-sm font-medium">节点</h2>
          <p class="mt-0.5 text-xs text-muted-foreground">勾选参与本次批量下发的节点；勾选后每 2 秒刷新任务进度。</p>
        </div>
        <div class="flex items-center gap-2">
          <Button variant="ghost" size="icon-sm" title="刷新节点状态" :disabled="nodesLoading" @click="loadNodes()">
            <RefreshCwIcon class="size-4" :class="nodesLoading ? 'animate-spin' : ''" />
          </Button>
          <Button variant="outline" class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" @click="pickerOpen = true">
            <ListChecksIcon class="size-4" />
            选择节点
          </Button>
        </div>
      </div>

      <div class="overflow-x-auto">
        <div class="min-w-[860px]">
          <div class="flex items-center gap-3 border-b bg-muted/30 px-6 py-2 text-[11px] text-muted-foreground">
            <span class="w-4" />
            <span class="min-w-0 flex-1">节点</span>
            <span class="w-[72px] shrink-0">状态</span>
            <span class="w-[96px] shrink-0">版本</span>
            <span class="w-[104px] shrink-0">运行时长</span>
            <span class="w-[84px] shrink-0">掉线/连接</span>
            <span class="w-[52px] shrink-0">通道</span>
            <span class="w-[190px] shrink-0">最新任务</span>
          </div>

          <div v-if="!nodes.length" class="px-6 py-8 text-center text-xs text-muted-foreground">
            {{ nodesLoading ? '正在读取节点状态…' : '还没有节点。' }}
          </div>

          <label
            v-for="n in nodes"
            :key="n.nodeId"
            class="flex cursor-pointer items-center gap-3 border-b px-6 py-2.5 last:border-b-0 hover:bg-muted/40"
            :class="ids.includes(n.nodeId) ? 'bg-muted/20' : ''"
          >
            <input
              type="checkbox"
              class="size-4 shrink-0 accent-foreground"
              :checked="ids.includes(n.nodeId)"
              @change="toggle(n.nodeId)"
            />
            <div class="min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-sm">
                <span class="truncate">{{ n.label || n.nodeId }}</span>
                <span class="font-mono text-[11px] text-muted-foreground">{{ n.nodeId }}</span>
              </div>
              <p class="text-[11px] text-muted-foreground">
                最后活动 {{ ago(n.lastSeen) }}
                <span v-if="n.capabilities.length === 0">· 能力未上报</span>
              </p>
            </div>
            <div class="flex w-[72px] shrink-0 items-center gap-1.5 text-xs">
              <span class="size-1.5 rounded-full" :class="statusOf(n.status).dot" />
              {{ statusOf(n.status).label }}
            </div>
            <div class="w-[96px] shrink-0 truncate font-mono text-xs text-muted-foreground">{{ n.version || '未上报' }}</div>
            <div class="w-[104px] shrink-0 text-xs text-muted-foreground">
              {{ n.processUptimeSeconds > 0 ? fmtDuration(n.processUptimeSeconds) : '—' }}
            </div>
            <div class="w-[84px] shrink-0 text-xs text-muted-foreground">{{ n.disconnects }} / {{ n.connects }}</div>
            <div class="w-[52px] shrink-0 text-[11px] text-muted-foreground">
              {{ n.channel === 'ws' ? 'WS' : n.channel === 'http' ? 'HTTP' : '—' }}
            </div>
            <div class="w-[190px] shrink-0">
              <template v-if="taskOf(n.nodeId)">
                <div class="flex flex-wrap items-center gap-1.5">
                  <Badge
                    :variant="taskOf(n.nodeId)!.stage === 'failed' || (taskOf(n.nodeId)!.done && !taskOf(n.nodeId)!.ok) ? 'destructive' : taskOf(n.nodeId)!.done ? 'default' : 'secondary'"
                    class="whitespace-nowrap rounded-full px-1.5 py-0 text-[10px] font-normal"
                  >
                    {{ taskOf(n.nodeId)!.kind === 'ota' ? 'OTA' : '重启' }} · {{ stageLabel(taskOf(n.nodeId)) }}
                  </Badge>
                  <span v-if="taskOf(n.nodeId)!.toVersion" class="font-mono text-[10px] text-muted-foreground">
                    {{ taskOf(n.nodeId)!.fromVersion || '?' }} → {{ taskOf(n.nodeId)!.toVersion }}
                  </span>
                </div>
                <p v-if="taskOf(n.nodeId)!.error" class="mt-0.5 truncate text-[10px] text-destructive" :title="taskOf(n.nodeId)!.error">
                  {{ taskOf(n.nodeId)!.error }}
                </p>
                <p v-else-if="taskOf(n.nodeId)!.note" class="mt-0.5 truncate text-[10px] text-muted-foreground" :title="taskOf(n.nodeId)!.note">
                  {{ taskOf(n.nodeId)!.note }}
                </p>
              </template>
              <span v-else class="text-[11px] text-muted-foreground">—</span>
            </div>
          </label>
        </div>
      </div>
    </section>

    <!-- OTA -->
    <section class="rise-in mt-4 rounded-[10px] border bg-card" style="animation-delay: 60ms">
      <div class="flex flex-wrap items-start justify-between gap-3 border-b px-6 py-4">
        <div>
          <h2 class="text-sm font-medium">批量下发 OTA</h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            同一版本下发给全部选中节点；每个节点按自己的平台（os/arch）计算资产名，所以混合平台也能一起发。
          </p>
        </div>
        <Badge v-if="stats.noOTA" variant="destructive" class="rounded-full px-2 py-0 text-[11px] font-normal">
          {{ stats.noOTA }} 个节点不支持 OTA
        </Badge>
      </div>

      <div class="divide-y">
        <div class="flex flex-wrap items-start gap-4 px-6 py-3">
          <div class="w-[150px] shrink-0 pt-2 text-sm">目标版本</div>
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
          <div class="w-[150px] shrink-0 pt-2 text-sm">资产基址</div>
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
            <div class="w-[150px] shrink-0 pt-2 text-sm">直发地址</div>
            <div class="min-w-0 flex-1">
              <input
                v-model="directUrl"
                class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                placeholder="https://example.com/lemonipw-windows-amd64.exe"
              />
              <p class="mt-1 text-[11px] text-muted-foreground">批量时慎用：一个地址只对应一个平台，异构节点会装错包</p>
            </div>
          </div>
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-[150px] shrink-0 pt-2 text-sm">sha256</div>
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
          <Button class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" :disabled="busy || !ids.length || !otaReady" @click="openConfirm('ota')">
            <RocketIcon class="size-4" />
            向 {{ ids.length || 0 }} 个节点下发 OTA
          </Button>
          <span class="text-[11px] text-muted-foreground">升级期间这些节点会依次不可用，拨测会短暂失败。</span>
        </div>
      </div>
    </section>

    <!-- 重启 -->
    <section class="rise-in mt-4 rounded-[10px] border bg-card" style="animation-delay: 120ms">
      <div class="flex flex-wrap items-start justify-between gap-3 px-6 py-4">
        <div>
          <h2 class="text-sm font-medium">批量重启</h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            只重启进程、不换二进制，适合让「需重启才生效」的配置落地。
          </p>
        </div>
        <div class="flex items-center gap-2">
          <Badge v-if="stats.noRestart" variant="destructive" class="rounded-full px-2 py-0 text-[11px] font-normal">
            {{ stats.noRestart }} 个节点不支持重启
          </Badge>
          <Button variant="outline" class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" :disabled="busy || !ids.length" @click="openConfirm('restart')">
            <PowerIcon class="size-4" />
            重启 {{ ids.length || 0 }} 个节点
          </Button>
        </div>
      </div>
    </section>

    <NodeTargetPicker
      v-model="ids"
      v-model:open="pickerOpen"
      :nodes="nodes"
      :loading="nodesLoading"
      capability="ota"
      title="选择要升级/重启的节点"
    />

    <Dialog v-model:open="confirmOpen">
      <DialogContent class="gap-0 p-0 sm:max-w-[520px]">
        <DialogHeader class="px-6 pb-4 pt-6">
          <DialogTitle class="text-[18px] leading-6">
            {{ confirmKind === 'ota' ? `向 ${ids.length} 个节点下发 OTA？` : `重启 ${ids.length} 个节点？` }}
          </DialogTitle>
          <DialogDescription>
            <template v-if="confirmKind === 'ota'">
              节点会下载{{ version.trim() ? ` ${version.trim()} ` : '指定地址的' }}新二进制、校验并原子替换后重启。
              各节点依次断连，期间拨测失败属正常。
            </template>
            <template v-else>这些节点会立即停机并重新拉起，期间拨测会失败、控制台短暂显示离线。</template>
          </DialogDescription>
        </DialogHeader>

        <div class="border-y px-6 py-4">
          <p class="text-xs text-muted-foreground">将下发到：{{ selected.map((n) => n.label || n.nodeId).join('、') || '（未选择）' }}</p>
          <label v-if="confirmKind === 'restart'" class="mt-3 block text-xs text-muted-foreground">
            原因（可选，写进节点日志便于回溯）
            <input
              v-model="reason"
              class="mt-1.5 h-[34px] w-full rounded-[6px] border bg-background px-3 text-sm outline-none placeholder:text-muted-foreground focus:border-foreground/30"
              placeholder="如：应用端口修改"
            />
          </label>
        </div>

        <DialogFooter class="items-center gap-3 px-6 py-4">
          <Button variant="outline" class="h-[34px] rounded-[6px] px-3 text-sm" @click="confirmOpen = false">取消</Button>
          <Button class="h-[34px] rounded-[6px] px-3 text-sm" :disabled="busy" @click="submit">
            {{ busy ? '下发中…' : confirmKind === 'ota' ? '确认下发' : '确认重启' }}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
