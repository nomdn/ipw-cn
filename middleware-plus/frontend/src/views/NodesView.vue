<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { CheckIcon, CircleAlertIcon, GripVerticalIcon, MapPinIcon, PlusIcon, RefreshCwIcon, SearchIcon, SlidersHorizontalIcon, SparklesIcon, Trash2Icon } from '@lucide/vue'
import { api } from '../api'
import { useStats, type NodeRow } from '../useStats'
import { NODE_ORDER_TIP, useNodeOrder } from '../lib/nodeOrder'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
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
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableEmpty } from '@/components/ui/table'

const props = defineProps<{ mode: 'list' | 'auth' }>()

const { nodes, loading, error, load } = useStats()
const keyword = ref('')

const numberFormat = new Intl.NumberFormat('zh-CN')
const formatNumber = (n: number) => numberFormat.format(n ?? 0)

const filtered = computed(() => {
  const k = keyword.value.trim().toLowerCase()
  if (!k) return nodes.value
  return nodes.value.filter((n) => `${n.label} ${n.id} ${n.url}`.toLowerCase().includes(k))
})

const title = computed(() =>
  props.mode === 'auth' ? `${filtered.value.length} 个节点凭据` : `${filtered.value.length} 个节点`,
)

/* ---------------- 节点池顺序（拖拽） ---------------- */

// 拖拽只在「节点列表」页启用，且搜索过滤时不启用：
// drop 按 filtered 的下标重排、提交的是完整列表的 id 顺序，过滤后下标与完整列表对不上会排错。
const order = useNodeOrder()
const { dragFrom, dragOver, saving: orderSaving, error: orderError, onDragStart, onDragOver, onDrop, reset: resetDrag } = order
const canDrag = computed(() => props.mode === 'list' && !keyword.value.trim() && !orderSaving.value)

/* ---------------- 新增节点 ---------------- */

const STACKS = [
  { value: 'DualStack', label: 'DualStack · IPv4 + IPv6' },
  { value: 'IPv4', label: 'IPv4' },
  { value: 'IPv6', label: 'IPv6' },
]

// 先连后接：节点已连上 WS、但还没在 nodes 表登记时，会出现在这份列表里。
type PendingNode = {
  nodeId: string
  key: string
  version: string
  capabilities: string[]
  remote: string
  firstSeen: number
  lastSeen: number
  attempts: number
}
const pendingNodes = ref<PendingNode[]>([])
const pendingId = ref('')
const pendingLoading = ref(false)
let pendingTimer: ReturnType<typeof setInterval> | undefined

const selectedPending = computed(() => pendingNodes.value.find((p) => p.nodeId === pendingId.value) ?? null)

async function loadPending() {
  pendingLoading.value = true
  try {
    const r = await api<{ items: PendingNode[] }>('/admin/pending-nodes')
    // 已经接入（库里有同 ID 节点）的不用再列出来，避免选了才报 409
    const known = new Set(nodes.value.map((n) => n.id))
    pendingNodes.value = (r.items ?? []).filter((p) => !known.has(p.nodeId))
  } catch {
    // 拉不到待接入列表不影响手动填写，静默处理
  } finally {
    pendingLoading.value = false
  }
}

function ago(ms: number) {
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 5) return '刚刚'
  if (s < 60) return `${s} 秒前`
  return `${Math.round(s / 60)} 分钟前`
}

// 在线状态：WS 节点看长连接，HTTP 节点看最近一次转发结果，颜色沿用状态码语义色。
const STATUS_META: Record<string, { label: string; dot: string; text: string }> = {
  online: { label: '在线', dot: 'bg-[var(--status-2xx)]', text: 'text-foreground' },
  offline: { label: '离线', dot: 'bg-[var(--status-5xx)]', text: 'text-foreground' },
  idle: { label: '无流量', dot: 'bg-muted-foreground/40', text: 'text-muted-foreground' },
}
const statusOf = (s: string) => STATUS_META[s] ?? STATUS_META.idle

// lastSeen 为 0 表示还没观测到活动，不显示时间。
function seenAgo(ms: number) {
  if (!ms) return ''
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 10) return '刚刚'
  if (s < 60) return `${s} 秒前`
  if (s < 3600) return `${Math.round(s / 60)} 分钟前`
  if (s < 86400) return `${Math.round(s / 3600)} 小时前`
  return `${Math.round(s / 86400)} 天前`
}

// 选中待接入节点后，标识与 WS Key 都必须和注册报文一致，节点才能注册成功。


const open = ref(false)
const saving = ref(false)
const formLoading = ref(false)
const formError = ref('')
// 空串 = 新增；非空 = 正在编辑该节点标识（标识本身不可改）
const editing = ref('')
const addBtn = ref<HTMLElement | null>(null)
const origin = ref<{ x: number; y: number } | null>(null)

const blankForm = () => ({
  id: '',
  label: '',
  url: '',
  ws: true,
  stack: 'DualStack',
  location: false,
  apiToken: randomKey('rt'),
  wsKey: randomKey('wk'),
})

const form = reactive(blankForm())

// 选中待接入节点后，标识与 WS Key 都必须和注册报文一致，节点才能注册成功。
watch(pendingId, (id) => {
  const p = pendingNodes.value.find((x) => x.nodeId === id)
  if (!p) return
  form.id = p.nodeId
  if (!form.label.trim()) form.label = p.nodeId
  form.ws = true
  form.wsKey = p.key
  formError.value = ''
})

function randomKey(prefix: string) {
  const bytes = new Uint8Array(12)
  crypto.getRandomValues(bytes)
  return `${prefix}-${Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')}`
}

function startDialog(trigger: HTMLElement | null) {
  formError.value = ''
  // 记下按钮中心，弹窗挂载后据此算展开起点
  const r = trigger?.getBoundingClientRect()
  origin.value = r ? { x: r.left + r.width / 2, y: r.top + r.height / 2 } : null
  open.value = true
}

function openDialog() {
  editing.value = ''
  Object.assign(form, blankForm())
  pendingId.value = ''
  pendingNodes.value = []
  void loadPending()
  // 弹窗开着时每 5 秒刷一次：节点还在按 30 秒间隔重试注册，列表要能自己更新
  if (pendingTimer) clearInterval(pendingTimer)
  pendingTimer = setInterval(() => void loadPending(), 5000)
  startDialog(addBtn.value)
}

// 编辑已有节点：先取回明文凭据填表，留空保存即清空该凭据。
async function openEdit(node: NodeRow, trigger: HTMLElement) {
  editing.value = node.id
  Object.assign(form, blankForm())
  // 编辑时标识只读，必须先填回节点 ID，否则保存会被「节点标识必填」挡住
  form.id = node.id
  formError.value = ''
  pendingId.value = ''
  pendingNodes.value = []
  if (pendingTimer) {
    clearInterval(pendingTimer)
    pendingTimer = undefined
  }
  startDialog(trigger)
  formLoading.value = true
  try {
    const d = await api<{
      id: string; label: string; url: string; ws: boolean; stack: string; location: boolean
      apiToken: string; wsKey: string
    }>(`/admin/nodes/${encodeURIComponent(node.id)}`)
    form.label = d.label
    form.url = d.url
    form.ws = d.ws
    form.stack = d.stack
    form.location = d.location
    form.apiToken = d.apiToken
    form.wsKey = d.wsKey
  } catch (e: any) {
    formError.value = e?.message || '读取节点失败'
  } finally {
    formLoading.value = false
  }
}

// 弹窗从按钮处展开：先量按钮与弹窗中心的差，写成 CSS 变量，动画由 .node-dialog 自己跑。
// 变量没赶上首帧时会退化成从中心放大，不影响弹窗出现。
watch(open, async (v) => {
  if (!v) {
    if (pendingTimer) {
      clearInterval(pendingTimer)
      pendingTimer = undefined
    }
    return
  }
  await nextTick()
  const el = document.querySelector('.node-dialog') as HTMLElement | null
  if (!el) return
  const o = origin.value
  const r = el.getBoundingClientRect()
  if (!o) return
  el.style.setProperty('--dlg-dx', `${Math.round(o.x - (r.left + r.width / 2))}px`)
  el.style.setProperty('--dlg-dy', `${Math.round(o.y - (r.top + r.height / 2))}px`)
  el.style.setProperty('--dlg-ox', `${Math.round(o.x - r.left)}px`)
  el.style.setProperty('--dlg-oy', `${Math.round(o.y - r.top)}px`)
})

// 删除节点：确认后调 DELETE，关联节点凭据/托管配置/连接统计一起清掉，历史拨测明细保留。
const deleting = ref('')
const deleteError = ref('')
async function removeNode(id: string) {
  deleting.value = id
  deleteError.value = ''
  try {
    await api(`/admin/nodes/${encodeURIComponent(id)}`, { method: 'DELETE' })
    await load()
  } catch (e: any) {
    deleteError.value = e?.message || '删除失败'
  } finally {
    deleting.value = ''
  }
}

async function submit() {
  formError.value = ''
  const id = form.id.trim()
  if (!id) {
    formError.value = '节点标识必填'
    return
  }
  if (!form.ws && !form.url.trim()) {
    formError.value = '未启用 WS 时必须填上游地址'
    return
  }
  saving.value = true
  try {
    const body = JSON.stringify({
      id,
      label: form.label.trim() || id,
      url: form.url.trim(),
      ws: form.ws,
      stack: form.stack,
      location: form.location,
      apiToken: form.apiToken.trim(),
      wsKey: form.wsKey.trim(),
    })
    if (editing.value) {
      await api(`/admin/nodes/${encodeURIComponent(editing.value)}`, { method: 'PUT', body })
    } else {
      await api('/admin/nodes', { method: 'POST', body })
      // 接入成功后从待接入列表里摘掉，不用等节点下次重连才消失
      pendingNodes.value = pendingNodes.value.filter((p) => p.nodeId !== id)
    }
    open.value = false
    await load()
  } catch (e: any) {
    formError.value = e?.message || '新增失败'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="mx-auto max-w-[1200px] px-4 py-5 pb-14 sm:px-[30px]">
    <header class="rise-in flex flex-wrap items-center justify-between gap-4">
      <h1 class="text-[24px] font-medium leading-9 tracking-tight sm:text-[32px] sm:leading-10">{{ title }}</h1>
      <span v-if="props.mode === 'auth'" ref="addBtn">
        <Button class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" @click="openDialog">
          <PlusIcon class="size-4" />
          新增节点
        </Button>
      </span>
    </header>

    <div class="rise-in mt-5 flex items-center gap-3" style="animation-delay: 50ms">
      <div class="relative flex-1">
        <SearchIcon class="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
        <input
          v-model="keyword"
          class="h-[34px] w-full rounded-[6px] border bg-background pl-9 pr-3 text-sm outline-none placeholder:text-muted-foreground focus:border-foreground/30"
          placeholder="节点 / 标识 / 地址"
        />
      </div>
      <span v-if="keyword.trim()" class="text-xs text-muted-foreground">{{ filtered.length }} 个匹配</span>
      <Button variant="ghost" size="icon-sm" title="刷新" :disabled="loading" @click="load()">
        <RefreshCwIcon class="size-4" :class="loading ? 'animate-spin' : ''" />
      </Button>
      <Button variant="ghost" size="icon-sm" title="列设置">
        <SlidersHorizontalIcon class="size-4" />
      </Button>
    </div>

    <p v-if="error" class="mt-4 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-muted-foreground">
      <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
      <span>{{ error }}</span>
    </p>

    <p v-if="deleteError" class="mt-3 flex items-center gap-1.5 text-xs text-destructive">
      <CircleAlertIcon class="size-3.5" />
      {{ deleteError }}
    </p>

    <!-- 顺序即优先级：拖动改变转发时的重试顺序，保存到 nodes.sort_order -->
    <div v-if="props.mode === 'list' && nodes.length > 1" class="mt-4 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
      <GripVerticalIcon class="size-3.5 shrink-0" />
      <span>{{ NODE_ORDER_TIP }}</span>
      <span v-if="keyword.trim()" class="text-foreground">搜索过滤时暂不可拖动</span>
      <span v-else-if="orderSaving" class="text-foreground">正在保存顺序…</span>
      <span v-else-if="orderError" class="text-destructive">{{ orderError }}</span>
    </div>

    <div class="rise-in mt-4 overflow-hidden rounded-[10px] border bg-card" style="animation-delay: 100ms">
      <Table>
        <TableHeader>
          <TableRow class="hover:bg-transparent">
            <TableHead class="h-[50px] bg-muted/40 px-6 text-xs font-medium text-muted-foreground">节点</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">状态</TableHead>
            <template v-if="props.mode === 'list'">
              <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">连接方式</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">请求数</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">成功率</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">P95 延迟</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-6 text-right text-xs font-medium text-muted-foreground">平均延迟</TableHead>
            </template>
            <template v-else>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">上报方式</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">API Token</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">WS Key</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-6 text-xs font-medium text-muted-foreground">最后活动</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-6 text-right text-xs font-medium text-muted-foreground">操作</TableHead>
            </template>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="(n, i) in filtered"
            :key="n.id"
            :draggable="canDrag"
            class="transition-colors"
            :class="[
              dragFrom === i ? 'opacity-50' : '',
              dragOver === i && dragFrom !== i ? 'bg-muted/60' : '',
            ]"
            @dragstart="onDragStart(i, $event)"
            @dragover="onDragOver(i, $event)"
            @drop.prevent="onDrop(i)"
            @dragend="resetDrag()"
          >
            <TableCell class="px-6 py-3">
              <div class="flex items-center gap-2">
                <GripVerticalIcon
                  v-if="canDrag"
                  class="size-3.5 shrink-0 cursor-grab text-muted-foreground/50"
                  aria-hidden="true"
                />
                <span class="text-sm font-medium">{{ n.label }}</span>
                <Badge variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">{{ n.stack }}</Badge>
                <Badge v-if="n.location" variant="outline" class="rounded-full border-foreground/30 px-1.5 py-0 text-[10px] font-normal text-foreground">Location</Badge>
              </div>
              <div class="mt-0.5 truncate font-mono text-xs text-muted-foreground">{{ n.id }} · {{ n.url || 'WS 长连接' }}</div>
            </TableCell>

            <TableCell class="px-5 py-3">
              <span class="inline-flex items-center gap-1.5 text-xs" :class="statusOf(n.status).text">
                <span class="relative flex size-1.5 shrink-0">
                  <span
                    v-if="n.status === 'online'"
                    class="absolute inline-flex size-full animate-ping rounded-full opacity-60"
                    :class="statusOf(n.status).dot"
                  />
                  <span class="relative inline-flex size-1.5 rounded-full" :class="statusOf(n.status).dot" />
                </span>
                {{ statusOf(n.status).label }}
              </span>
            </TableCell>

            <template v-if="props.mode === 'list'">
              <TableCell class="px-5 py-3 text-xs">
                <div class="flex items-center gap-1.5">
                  <Badge variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">HTTP</Badge>
                  <Badge v-if="n.ws" variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">WS</Badge>
                </div>
              </TableCell>
              <TableCell class="px-5 py-3 text-right text-sm tabular-nums">{{ formatNumber(n.total) }}</TableCell>
              <TableCell class="px-5 py-3 text-right text-sm tabular-nums">{{ n.total > 0 ? n.successRate.toFixed(1) + '%' : '—' }}</TableCell>
              <TableCell class="px-5 py-3 text-right text-sm tabular-nums">{{ n.p95Ms > 0 ? n.p95Ms + ' ms' : '—' }}</TableCell>
              <TableCell class="px-6 py-3 text-right text-sm tabular-nums">{{ n.avgMs > 0 ? n.avgMs + ' ms' : '—' }}</TableCell>
            </template>

            <template v-else>
              <TableCell class="px-5 py-3 text-xs text-muted-foreground">{{ n.ws ? (n.url ? 'WS 长连接 + HTTP' : '仅 WS 长连接') : 'HTTP 轮询' }}</TableCell>
              <TableCell class="px-5 py-3">
                <span class="inline-flex items-center gap-1.5 text-xs" :class="n.hasApiToken ? 'text-foreground' : 'text-muted-foreground'">
                  <span class="size-1.5 rounded-full" :class="n.hasApiToken ? 'bg-chart-1' : 'bg-muted-foreground/40'"></span>
                  {{ n.hasApiToken ? '已配置' : '未配置' }}
                </span>
              </TableCell>
              <TableCell class="px-5 py-3">
                <span class="inline-flex items-center gap-1.5 text-xs" :class="n.hasWsKey ? 'text-foreground' : 'text-muted-foreground'">
                  <span class="size-1.5 rounded-full" :class="n.hasWsKey ? 'bg-chart-1' : 'bg-muted-foreground/40'"></span>
                  {{ n.hasWsKey ? '已配置' : '未配置' }}
                </span>
              </TableCell>
              <TableCell class="px-6 py-3 text-xs text-muted-foreground">{{ seenAgo(n.lastSeen) || '—' }}</TableCell>
              <TableCell class="px-6 py-3 text-right">
                <div class="flex items-center justify-end gap-1">
                  <Button
                    variant="ghost"
                    size="sm"
                    class="h-[28px] rounded-[6px] px-2 text-xs"
                    :disabled="deleting === n.id"
                    @click="openEdit(n, $event.currentTarget as HTMLElement)"
                  >
                    编辑
                  </Button>
                  <AlertDialog>
                    <AlertDialogTrigger as-child>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        class="size-[28px] text-muted-foreground hover:text-destructive"
                        :disabled="deleting === n.id"
                        :title="`删除 ${n.label}`"
                      >
                        <Trash2Icon class="size-3.5" />
                        <span class="sr-only">删除 {{ n.label }}</span>
                      </Button>
                    </AlertDialogTrigger>
                    <AlertDialogContent>
                      <AlertDialogHeader>
                        <AlertDialogTitle>删除节点</AlertDialogTitle>
                        <AlertDialogDescription>
                          确定删除「{{ n.label }}」（{{ n.id }}）？节点凭据、托管配置与连接统计会一并清除，节点将退出转发池；历史拨测明细保留。此操作不可撤销。
                        </AlertDialogDescription>
                      </AlertDialogHeader>
                      <AlertDialogFooter>
                        <AlertDialogCancel>取消</AlertDialogCancel>
                        <AlertDialogAction variant="destructive" :disabled="deleting === n.id" @click="removeNode(n.id)">
                          {{ deleting === n.id ? '删除中…' : '删除' }}
                        </AlertDialogAction>
                      </AlertDialogFooter>
                    </AlertDialogContent>
                  </AlertDialog>
                </div>
              </TableCell>
            </template>
          </TableRow>

          <TableEmpty v-if="!filtered.length" :colspan="7">
            {{ keyword ? '没有匹配的节点' : props.mode === 'auth' ? '还没有节点，点右上角「新增节点」接入第一个上游' : '还没有节点' }}
          </TableEmpty>
        </TableBody>
      </Table>
    </div>

    <Dialog v-model:open="open">
      <DialogContent class="node-dialog grid-rows-[auto_minmax(0,1fr)_auto] max-h-[calc(100vh-2rem)] gap-0 overflow-hidden p-0 sm:max-w-[560px]">
        <DialogHeader class="shrink-0 px-6 pb-4 pt-6">
          <DialogTitle class="text-[18px] leading-6">
            {{ editing ? '编辑节点凭据' : selectedPending ? '接入 WS 节点' : '新增节点' }}
          </DialogTitle>
          <DialogDescription>
            {{ editing
              ? '凭据已回显可直接修改；留空保存即清空该凭据。节点标识不可改。'
              : selectedPending
                ? '标识与 WS Key 取自节点注册报文，确认后节点下次重连（约 30 秒内）即可上线。'
                : '保存后立即进入转发池；Token 明文存放在数据库，可随时回查。' }}
          </DialogDescription>
        </DialogHeader>

        <div class="divide-y border-y min-h-0 overflow-y-auto">
          <div v-if="!editing" class="flex items-start gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 pt-2 text-sm">待接入</label>
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2">
                <Select v-model="pendingId" :disabled="!pendingNodes.length">
                  <SelectTrigger size="sm" class="h-[34px] min-w-0 flex-1 rounded-[6px] text-sm [&_[data-slot=select-value]]:min-w-0 [&_[data-slot=select-value]]:truncate">
                    <SelectValue class="min-w-0 truncate" :placeholder="pendingNodes.length ? '选择已连上 WS 的节点' : '暂无待接入节点'" />
                  </SelectTrigger>
                  <SelectContent class="max-w-[min(520px,calc(100vw-4rem))]">
                    <SelectItem v-for="p in pendingNodes" :key="p.nodeId" :value="p.nodeId">
                      <span class="min-w-0 truncate">{{ p.nodeId }} · {{ p.version || '版本未知' }} · {{ ago(p.lastSeen) }}</span>
                    </SelectItem>
                  </SelectContent>
                </Select>
                <Button variant="ghost" size="icon-sm" title="刷新待接入列表" :disabled="pendingLoading" @click="loadPending">
                  <RefreshCwIcon class="size-4" :class="pendingLoading ? 'animate-spin' : ''" />
                </Button>
              </div>
              <p v-if="selectedPending" class="mt-1 text-[11px] break-all text-muted-foreground">
                来自 {{ selectedPending.remote }}，已尝试注册 {{ selectedPending.attempts }} 次；
                {{ selectedPending.key ? 'WS Key 已自动填入。' : '该节点注册时未带 key，将按开放节点接入。' }}
              </p>
              <p v-else class="mt-1 text-[11px] text-muted-foreground">
                节点连上 WS 但还没接入时会出现在这里；选中后自动填好标识与 WS Key，也可以不选直接手动填。
              </p>
            </div>
          </div>
          <div class="flex items-start gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 pt-2 text-sm">节点名称</label>
            <div class="min-w-0 flex-1">
              <input
                v-model="form.label"
                class="h-[34px] w-full rounded-[6px] border bg-background px-3 text-sm outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                placeholder="香港中转 01"
              />
            </div>
          </div>

          <div class="flex items-start gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 pt-2 text-sm">节点标识</label>
            <div class="min-w-0 flex-1">
              <input
                v-model="form.id"
                :readonly="!!selectedPending || !!editing"
                class="h-[34px] w-full min-w-0 rounded-[6px] border bg-background px-3 font-mono text-sm outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                :class="selectedPending || editing ? 'bg-muted/50 text-muted-foreground' : ''"
                placeholder="hk-01"
              />
              <p class="mt-1 text-[11px] break-all text-muted-foreground">
                {{ editing ? '编辑时不可改，需要换标识请新增节点' : selectedPending ? '取自节点注册报文，必须一致才能注册成功' : '唯一标识，上报归属与路由都按它匹配' }}
              </p>
            </div>
          </div>

          <div class="flex items-start gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 pt-2 text-sm">上游地址</label>
            <div class="min-w-0 flex-1">
              <input
                v-model="form.url"
                class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-sm outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                :placeholder="form.ws ? '留空则只走 WS 长连接' : 'http://10.0.0.2:9000'"
              />
            </div>
          </div>

          <div class="flex items-center gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 text-sm">协议栈</label>
            <div class="min-w-0 flex-1">
              <Select v-model="form.stack">
                <SelectTrigger size="sm" class="h-[34px] w-full rounded-[6px] text-sm">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="s in STACKS" :key="s.value" :value="s.value">{{ s.label }}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          <div class="flex items-start gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 pt-2 text-sm">归属地</label>
            <div class="min-w-0 flex-1">
              <Button
                type="button"
                :variant="form.location ? 'default' : 'outline'"
                class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
                :aria-pressed="form.location"
                @click="form.location = !form.location"
              >
                <CheckIcon v-if="form.location" class="size-3.5" />
                <MapPinIcon v-else class="size-3.5" />
                {{ form.location ? '已启用归属地查询' : '启用归属地查询' }}
              </Button>
              <p class="mt-1 text-[11px] text-muted-foreground">
                可选项，和拨测并存：开启后该节点同时承接 location / asn 查询，拨测与转发照常。
              </p>
            </div>
          </div>

          <div class="flex items-center gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 text-sm">上报方式</label>
            <div class="flex min-w-0 flex-1 items-center gap-2.5">
              <button
                type="button"
                role="switch"
                :aria-checked="form.ws"
                class="relative h-5 w-9 shrink-0 rounded-full transition-colors"
                :class="form.ws ? 'bg-primary' : 'bg-muted'"
                @click="form.ws = !form.ws"
              >
                <span
                  class="absolute left-0.5 top-0.5 size-4 rounded-full bg-background shadow-sm transition-transform duration-150"
                  :class="form.ws ? 'translate-x-4' : 'translate-x-0'"
                />
              </button>
              <span class="text-sm">WS 长连接</span>
              <span class="text-xs text-muted-foreground">{{ form.ws ? '上报与转发走长连接，地址可留空' : '纯 HTTP 上报，地址必填' }}</span>
            </div>
          </div>

          <div class="flex items-center gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 text-sm">API Token</label>
            <div class="flex min-w-0 flex-1 items-center gap-2">
              <input
                v-model="form.apiToken"
                class="h-[34px] min-w-0 flex-1 rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                placeholder="上报接口的 Bearer"
              />
              <Button variant="ghost" size="icon-sm" title="重新生成" @click.prevent="form.apiToken = randomKey('rt')">
                <SparklesIcon class="size-4" />
              </Button>
            </div>
          </div>

          <div class="flex items-center gap-5 px-6 py-3">
            <label class="w-[72px] shrink-0 text-sm">WS Key</label>
            <div class="flex min-w-0 flex-1 items-center gap-2">
              <input
                v-model="form.wsKey"
                :readonly="!!selectedPending"
                class="h-[34px] min-w-0 flex-1 rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
                :class="selectedPending ? 'bg-muted/50 text-muted-foreground' : ''"
                placeholder="WS 注册校验"
              />
              <Button
                variant="ghost"
                size="icon-sm"
                title="重新生成"
                :disabled="!!selectedPending"
                @click.prevent="form.wsKey = randomKey('wk')"
              >
                <SparklesIcon class="size-4" />
              </Button>
            </div>
          </div>
        </div>

        <DialogFooter class="shrink-0 items-center gap-3 px-6 py-4">
          <p v-if="formError" class="mr-auto flex min-w-0 items-center gap-1.5 text-xs text-destructive">
            <CircleAlertIcon class="size-3.5 shrink-0" />
            <span class="break-all">{{ formError }}</span>
          </p>
          <Button variant="outline" class="h-[34px] rounded-[6px] px-3" :disabled="saving" @click="open = false">
            取消
          </Button>
          <Button class="h-[34px] rounded-[6px] px-3" :disabled="saving || formLoading" @click="submit">
            {{ saving ? '保存中…' : formLoading ? '读取中…' : editing ? '保存修改' : selectedPending ? '确认接入' : '新增节点' }}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </div>
</template>
