<script setup lang="ts">
// 批量下发拨测任务：一次把同一份拨测推给多个节点。
// 有 HTTP 上游地址的节点先 HEAD 探活（2s 超时），活了才发拨测；纯 WS 节点没有地址可探，直接经 WS 下发。
// 结果逐节点摊开，不把个别失败混成整体报错。
import { computed, onMounted, ref, watch } from 'vue'
import { ChevronDownIcon, CircleAlertIcon, ListChecksIcon, PlayIcon, RefreshCwIcon, Trash2Icon } from '@lucide/vue'
import { api } from '../api'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import NodeTargetPicker from '@/components/NodeTargetPicker.vue'
import ProbeResultView from '@/components/ProbeResultView.vue'
import { fetchNodeOpsOverview, statusOf, type OpsInfo } from '@/lib/nodeops'

type DispatchItem = {
  nodeId: string
  label: string
  ok: boolean
  channel?: string
  liveness?: 'ok' | 'skipped' | 'failed'
  livenessCode?: number
  livenessMs?: number
  status?: number
  latencyMs?: number
  body?: string
  result?: any
  error?: string
}

type DispatchResp = {
  ok: boolean
  total: number
  succeeded: number
  failed: number
  skipped: number
  failover?: boolean
  attempted?: number
  message?: string
  items: DispatchItem[]
}

// 与 /v1/* 转发口支持的拨测类型保持一致。
const API_TYPES = [
  { value: 'tcping', label: 'TCPing' },
  { value: 'speed', label: 'SpeedTest' },
  { value: 'dns', label: 'DNS 查询' },
  { value: 'dnssec', label: 'DNSSEC' },
  { value: 'whois', label: 'WHOIS' },
  { value: 'detail', label: 'HTTP 拨测' },
  { value: 'ssl', label: 'SSL 证书' },
  { value: 'location', label: 'IP 归属地' },
  { value: 'asn', label: 'ASN 查询' },
]

// DNS 记录类型，与 frontend-ssr 的 dns.vue 及节点 wsProbe 白名单一致。
const RECORD_TYPES = [
  { value: 'a', label: 'A 记录' },
  { value: 'aaaa', label: 'AAAA 记录' },
  { value: 'cname', label: 'CNAME 记录' },
  { value: 'mx', label: 'MX 记录' },
  { value: 'ns', label: 'NS 记录' },
  { value: 'txt', label: 'TXT 记录' },
  { value: 'srv', label: 'SRV 记录' },
  { value: 'caa', label: 'CAA 记录' },
  { value: 'ptr', label: 'PTR 记录' },
]

const apiType = ref('tcping')

// 各类型的专属字段，口径与 frontend-ssr 各工具页一致：只填业务值，不手写路由参数。
const target = ref('www.zakoflare.com') // tcping 域名 / IP
const port = ref('80')
const count = ref('4')
const tcpingVersion = ref('') // 空 = 双栈
const stack = ref('v4') // speed 协议栈
const url = ref('https://www.zakoflare.com') // detail / ssl / speed
const domain = ref('www.zakoflare.com') // dns / dnssec / whois
const recordType = ref('a')
const ip = ref('1.1.1.1') // location / asn

// 高级选项：解析服务器 / 强制解析，折叠起来，结构与 frontend-ssr 的 AdvancedOptions 同源。
const advOpen = ref(false)
const dns = ref('')
const dns4 = ref('')
const dns6 = ref('')
const resolve = ref('')
const resolve4 = ref('')
const resolve6 = ref('')
const noRedirect = ref(false)

// 只有 HTTP 类支持 noredirect；DNS/WHOIS 的拨测问的是真实解析结果，不接受强制解析。
const showResolve = computed(() => !['dns', 'whois'].includes(apiType.value))
const showNoRedirect = computed(() => ['detail', 'ssl', 'speed'].includes(apiType.value))

const ids = ref<string[]>([])
const nodes = ref<OpsInfo[]>([])
const nodesLoading = ref(false)
const pickerOpen = ref(false)
const busy = ref(false)
const error = ref('')
const result = ref<DispatchResp | null>(null)

// 探活失败的节点根本没跑拨测，不占结果卡片；汇总数字仍照常统计。
const resultItems = computed(() => (result.value?.items ?? []).filter((it) => it.liveness !== 'failed'))
const livenessFailed = computed(() => (result.value?.items ?? []).filter((it) => it.liveness === 'failed').length)

const selected = computed<OpsInfo[]>(() => {
  const map = new Map(nodes.value.map((n) => [n.nodeId, n]))
  return ids.value.map(
    (id) =>
      map.get(id) ?? {
        nodeId: id,
        label: id,
        url: '',
        ws: false,
        online: false,
        status: 'idle' as const,
        channel: '' as const,
        version: '',
        capabilities: [],
        supports: {},
        processUptimeSeconds: 0,
        connectionUptimeSeconds: 0,
        connects: 0,
        disconnects: 0,
        tasks: [],
      },
  )
})

// TCPing 的目标只能是 host（可带端口），与 frontend-ssr 的 extractHost 同口径：
// 用户顺手贴了 https://example.com/path 时只取主机名，路径对 TCP 探测没有语义。
function extractHost(input: string): string {
  const value = input.trim()
  const match = value.match(/^(?:[a-zA-Z][a-zA-Z\d+.-]*:\/\/)?(?:[^\s@/]+@)?(?<host>(?:\[[0-9a-fA-F:]+\]|\d{1,3}(?:\.\d{1,3}){3}|[\w.-]+)(?::\d{1,5})?)(?:[/?#][^\s]*)?$/u)
  return match?.groups?.host ?? value
}

// 把表单值拼成节点侧 /v1/* 的 raw + query。用户只填业务值，路由格式在这里收口。
// 返回 null 表示当前字段没填全，不能下发。
function buildTask(): { raw: string; query: Record<string, string> } | null {
  const query: Record<string, string> = {}
  // 高级选项：空值不下发，防止把空串拼进请求。
  for (const [key, value] of [
    ['dns', dns.value], ['dns4', dns4.value], ['dns6', dns6.value],
    ['resolve', resolve.value], ['resolve4', resolve4.value], ['resolve6', resolve6.value],
  ] as const) {
    if (value.trim()) query[key] = value.trim()
  }
  if (showNoRedirect.value && noRedirect.value) query.noredirect = '1'

  let raw = ''
  switch (apiType.value) {
    case 'tcping':
      raw = extractHost(target.value)
      if (!raw) return null
      query.port = port.value.trim() || '80'
      query.count = count.value.trim() || '4'
      if (tcpingVersion.value) query.version = tcpingVersion.value
      break
    case 'speed':
      raw = `${stack.value}/${url.value.trim()}`
      if (!url.value.trim()) return null
      break
    case 'dns':
      raw = `${recordType.value}/${domain.value.trim()}`
      if (!domain.value.trim()) return null
      break
    case 'dnssec':
    case 'whois':
      // 域名清洗（去协议/路径/www./子域 → 可注册域名）由节点在拨号前统一做，
      // 这里原样下发，保证预览与线上行为一致，也避免前后端两套规则打架。
      raw = domain.value.trim()
      if (!raw) return null
      break
    case 'detail':
    case 'ssl':
      raw = url.value.trim()
      if (!raw) return null
      break
    case 'location':
    case 'asn':
      raw = ip.value.trim()
      if (!raw) return null
      break
  }
  return { raw, query }
}

// 预览与下发共用同一份拼装结果，避免「看到的」和「发出去的」不一致。
const task = computed(buildTask)
const preview = computed(() => {
  if (!task.value) return ''
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(task.value.query)) search.set(key, value)
  const qs = search.toString()
  return `/v1/${apiType.value}/${task.value.raw}${qs ? '?' + qs : ''}`
})

async function loadNodes() {
  nodesLoading.value = true
  try {
    nodes.value = await fetchNodeOpsOverview()
    // 首次进入默认全选：这个页面的语义就是「向所有节点下发」。
    if (!ids.value.length) ids.value = nodes.value.map((n) => n.nodeId)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    nodesLoading.value = false
  }
}

async function submit() {
  error.value = ''
  result.value = null
  if (!ids.value.length) {
    error.value = '先选择要下发拨测的节点'
    return
  }
  if (!task.value) {
    error.value = '拨测目标不能为空'
    return
  }
  busy.value = true
  try {
    result.value = await api<DispatchResp>('/admin/probes/dispatch', {
      method: 'POST',
      body: JSON.stringify({
        nodeIds: ids.value,
        apiType: apiType.value,
        raw: task.value.raw,
        query: task.value.query,
      }),
    })
    if (result.value.message) error.value = result.value.message
    else if (result.value.skipped) error.value = `${result.value.skipped} 个节点未执行（探活失败或通道不可用），不计入结果卡片`
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}

function removeTarget(id: string) {
  ids.value = ids.value.filter((x) => x !== id)
}

function livenessLabel(it: DispatchItem): string {
  if (it.liveness === 'ok') return `探活 ${it.livenessCode || ''}${it.livenessMs != null ? ` · ${it.livenessMs}ms` : ''}`
  if (it.liveness === 'failed') return `探活失败${it.livenessCode ? ` · ${it.livenessCode}` : ''}`
  return '无 HTTP 地址，跳过探活'
}

function statusTone(status?: number) {
  if (!status) return 'text-muted-foreground'
  if (status < 300) return 'text-foreground'
  if (status < 500) return 'text-amber-600'
  return 'text-destructive'
}

// 结果对应的是「上一次下发的那份任务」：节点或任务参数（含拨测类型）一变就清掉，
// 否则切换拨测类型后会拿新类型去解析旧 result，渲染出空卡片。
watch([ids, apiType, task], () => {
  result.value = null
  error.value = ''
})

onMounted(() => void loadNodes())
</script>

<template>
  <div class="mx-auto max-w-[1200px] px-4 py-5 pb-14 sm:px-[30px]">
    <header class="rise-in flex flex-wrap items-start justify-between gap-4">
      <div class="min-w-0 flex-1">
        <h1 class="text-[24px] font-medium leading-9 tracking-tight sm:text-[32px] sm:leading-10">下发拨测</h1>
        <p class="mt-1 text-xs text-muted-foreground">
          向选中的节点下发同一个拨测任务。有 HTTP 地址的节点先 HEAD 探活，通过才发拨测请求。
        </p>
      </div>
      <div class="flex shrink-0 items-center gap-2">
        <Button variant="ghost" size="icon-sm" title="刷新节点状态" :disabled="nodesLoading" @click="loadNodes()">
          <RefreshCwIcon class="size-4" :class="nodesLoading ? 'animate-spin' : ''" />
        </Button>
        <Button variant="outline" class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" @click="pickerOpen = true">
          <ListChecksIcon class="size-4" />
          选择节点
        </Button>
      </div>
    </header>

    <!-- 目标节点 -->
    <section class="rise-in mt-5 rounded-[10px] border bg-card" style="animation-delay: 50ms">
      <div class="flex flex-wrap items-start justify-between gap-3 border-b px-6 py-4">
        <div>
          <h2 class="flex flex-wrap items-center gap-2 text-sm font-medium">
            目标节点
            <Badge variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">已选 {{ ids.length }}</Badge>
          </h2>
          <p class="mt-0.5 text-xs text-muted-foreground">WS 在线的节点走长连接，其余走 HTTP；离线且没有上游地址的节点会被跳过。</p>
        </div>
        <Button variant="ghost" class="h-[30px] rounded-[6px] px-2 text-xs" :disabled="!ids.length" @click="ids = []">
          清空选择
        </Button>
      </div>
      <div v-if="!selected.length" class="px-6 py-6 text-xs text-muted-foreground">
        还没有选择节点。点右上角「选择节点」，可多选、可只选可下发的那些。
      </div>
      <div v-else class="flex flex-wrap gap-2 px-6 py-3">
        <span
          v-for="n in selected"
          :key="n.nodeId"
          class="group inline-flex items-center gap-1.5 rounded-full border py-1 pl-2.5 pr-1.5 text-xs"
        >
          <span class="size-1.5 rounded-full" :class="statusOf(n.status).dot" />
          <span>{{ n.label || n.nodeId }}</span>
          <span class="font-mono text-[10px] text-muted-foreground">{{ n.nodeId }}</span>
          <Badge v-if="!n.channel" variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">不可达</Badge>
          <button
            class="rounded-full p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
            title="移出本次下发"
            @click="removeTarget(n.nodeId)"
          >
            <Trash2Icon class="size-3" />
          </button>
        </span>
      </div>
    </section>

    <!-- 拨测任务 -->
    <section class="rise-in mt-4 rounded-[10px] border bg-card" style="animation-delay: 100ms">
      <div class="border-b px-6 py-4">
        <h2 class="text-sm font-medium">拨测任务</h2>
      </div>
      <div class="divide-y">
        <div class="flex flex-wrap items-start gap-4 px-6 py-3">
          <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">拨测类型</div>
          <div class="min-w-0 flex-1">
            <Select v-model="apiType">
              <SelectTrigger size="sm" class="h-[34px] w-[200px] rounded-[6px] text-sm">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem v-for="t in API_TYPES" :key="t.value" :value="t.value">{{ t.label }}</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>
        <!-- TCPing：目标 + 端口 + 次数 + 发起栈 -->
        <template v-if="apiType === 'tcping'">
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">目标</div>
            <div class="min-w-0 flex-1">
              <Input v-model="target" class="h-[34px] font-mono text-xs" placeholder="域名 / IP，如 qq.com" />
              <p class="mt-1 text-[11px] text-muted-foreground">填域名或 IP；填了 URL 也只取主机名。</p>
            </div>
          </div>
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">端口</div>
            <div class="min-w-0 flex-1">
              <Input v-model="port" class="h-[34px] font-mono text-xs" placeholder="默认 80，范围 1–65535" />
            </div>
          </div>
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">次数</div>
            <div class="min-w-0 flex-1">
              <Input v-model="count" class="h-[34px] font-mono text-xs" placeholder="默认 4，范围 1–20" />
              <p v-if="preview" class="mt-1 break-all font-mono text-[11px] text-muted-foreground">等价请求 {{ preview }}</p>
            </div>
          </div>
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">发起栈</div>
            <div class="min-w-0 flex-1">
              <Select v-model="tcpingVersion">
                <SelectTrigger size="sm" class="h-[34px] w-[200px] rounded-[6px] text-sm">
                  <SelectValue placeholder="双栈（默认）" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="">双栈（默认）</SelectItem>
                  <SelectItem value="ipv4">仅 IPv4</SelectItem>
                  <SelectItem value="ipv6">仅 IPv6</SelectItem>
                </SelectContent>
              </Select>
              <p class="mt-1 text-[11px] text-muted-foreground">节点配置了单栈时以节点配置为准；这里只覆盖未配置单栈的节点。</p>
            </div>
          </div>
        </template>

        <!-- DNS 系列：域名 + 记录类型（仅 dns） -->
        <template v-else-if="apiType === 'dns' || apiType === 'dnssec' || apiType === 'whois'">
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">域名</div>
            <div class="min-w-0 flex-1">
              <Input v-model="domain" class="h-[34px] font-mono text-xs" placeholder="如 example.com" />
              <p v-if="preview" class="mt-1 break-all font-mono text-[11px] text-muted-foreground">等价请求 {{ preview }}</p>
            </div>
          </div>
          <div v-if="apiType === 'dns'" class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">记录类型</div>
            <div class="min-w-0 flex-1">
              <Select v-model="recordType">
                <SelectTrigger size="sm" class="h-[34px] w-[200px] rounded-[6px] text-sm">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="t in RECORD_TYPES" :key="t.value" :value="t.value">{{ t.label }}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
        </template>

        <!-- HTTP 类 / SpeedTest：URL + 协议栈（仅 speed） -->
        <template v-else-if="apiType === 'detail' || apiType === 'ssl' || apiType === 'speed'">
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">目标 URL</div>
            <div class="min-w-0 flex-1">
              <Input v-model="url" class="h-[34px] font-mono text-xs" placeholder="如 https://example.com/" />
              <p class="mt-1 text-[11px] text-muted-foreground">没写协议会自动补 https://；速度测试需要完整的 URL。</p>
              <p v-if="preview" class="mt-1 break-all font-mono text-[11px] text-muted-foreground">等价请求 {{ preview }}</p>
            </div>
          </div>
          <div v-if="apiType === 'speed'" class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">协议栈</div>
            <div class="min-w-0 flex-1">
              <Select v-model="stack">
                <SelectTrigger size="sm" class="h-[34px] w-[200px] rounded-[6px] text-sm">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="v4">IPv4</SelectItem>
                  <SelectItem value="v6">IPv6</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
        </template>

        <!-- IP 归属 / ASN：IP -->
        <template v-else>
          <div class="flex flex-wrap items-start gap-4 px-6 py-3">
            <div class="w-full shrink-0 text-sm sm:w-[150px] sm:pt-2">IP 地址</div>
            <div class="min-w-0 flex-1">
              <Input v-model="ip" class="h-[34px] font-mono text-xs" placeholder="如 1.1.1.1" />
              <p v-if="preview" class="mt-1 break-all font-mono text-[11px] text-muted-foreground">等价请求 {{ preview }}</p>
            </div>
          </div>
        </template>

        <!-- 高级选项：解析参数折叠，结构与 frontend-ssr 的 AdvancedOptions 同源 -->
        <div class="px-6 py-3">
          <button
            type="button"
            class="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
            :aria-expanded="advOpen"
            @click="advOpen = !advOpen"
          >
            <ChevronDownIcon class="size-3.5 transition-transform" :class="advOpen ? 'rotate-180' : ''" />
            高级选项（解析参数）
          </button>
          <div v-if="advOpen" class="mt-3 grid gap-3 rounded-md border bg-muted/20 p-4 sm:grid-cols-2 lg:grid-cols-3">
            <label class="block">
              <span class="mb-1 block text-xs text-muted-foreground">DNS 服务器（两栈通用）</span>
              <Input v-model="dns" class="h-[34px] text-xs" placeholder="1.1.1.1:53 / doh.pub" />
            </label>
            <label class="block">
              <span class="mb-1 block text-xs text-muted-foreground">DNS 服务器 IPv4</span>
              <Input v-model="dns4" class="h-[34px] text-xs" placeholder="1.1.1.1:53" />
            </label>
            <label class="block">
              <span class="mb-1 block text-xs text-muted-foreground">DNS 服务器 IPv6</span>
              <Input v-model="dns6" class="h-[34px] text-xs" placeholder="[2400:3200::1]:53" />
            </label>
            <label v-if="showResolve" class="block">
              <span class="mb-1 block text-xs text-muted-foreground">强制解析（两栈通用）</span>
              <Input v-model="resolve" class="h-[34px] font-mono text-xs" placeholder="example.com:1.2.3.4" />
            </label>
            <label v-if="showResolve" class="block">
              <span class="mb-1 block text-xs text-muted-foreground">强制解析 IPv4</span>
              <Input v-model="resolve4" class="h-[34px] font-mono text-xs" placeholder="example.com:1.2.3.4" />
            </label>
            <label v-if="showResolve" class="block">
              <span class="mb-1 block text-xs text-muted-foreground">强制解析 IPv6</span>
              <Input v-model="resolve6" class="h-[34px] font-mono text-xs" placeholder="example.com:[::1]" />
            </label>
          </div>
          <p v-if="advOpen" class="mt-2 text-[11px] leading-relaxed text-muted-foreground">
            DNS 服务器写 <span class="font-mono">ip:port</span> 或 DoH 地址；强制解析写 <span class="font-mono">域名:IP</span>，逗号分隔多个。
            dns4 / dns6、resolve4 / resolve6 非空时分别覆盖两栈通用值。
          </p>
          <label v-if="showNoRedirect" class="mt-3 flex items-center gap-2 text-xs text-muted-foreground">
            <input v-model="noRedirect" type="checkbox" class="size-3.5 accent-foreground" />
            跳过重定向（返回原始 3xx，不跟随跳转）
          </label>
        </div>
      </div>
    </section>

    <p v-if="error" class="mt-3 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-foreground">
      <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
      <span class="break-all">{{ error }}</span>
    </p>
    <p v-if="result" class="mt-3 flex items-start gap-2 rounded-[10px] border bg-muted/30 p-3 text-xs text-muted-foreground">
      <template v-if="result.failover">
        <span>故障转移：尝试 {{ result.attempted }} 个节点 · 成功 {{ result.succeeded }} · 失败 {{ result.failed }}</span>
      </template>
      <template v-else>
        <span>成功 {{ result.succeeded }} · 失败 {{ result.failed }} · 未执行 {{ result.skipped }} · 共 {{ result.total }}</span>
        <span v-if="livenessFailed">· 其中 {{ livenessFailed }} 个探活未过，不展示结果卡</span>
      </template>
    </p>

    <!-- 下发条 -->
    <div class="rise-in sticky bottom-0 z-10 mt-4 flex flex-wrap items-center gap-3 rounded-[10px] border bg-card/95 px-6 py-3 backdrop-blur">
      <span class="text-xs text-muted-foreground">
        已选 <span class="text-foreground">{{ ids.length }}</span> 个节点 ·
        任务 <span class="font-mono">{{ apiType }}</span>
      </span>
      <div class="ml-auto">
        <Button class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm" :disabled="busy || !ids.length || !task" @click="submit">
          <PlayIcon class="size-4" />
          {{ busy ? '下发中…' : '开始下发' }}
        </Button>
      </div>
    </div>

    <!-- 逐节点结果：一节点一卡，按类型渲染结构化结果，避免把 JSON 原文塞给用户 -->
    <section v-if="result" class="rise-in mt-4">
      <div class="mb-2 flex flex-wrap items-center justify-between gap-2 px-1">
        <h2 class="text-sm font-medium">执行结果</h2>
      </div>
      <div v-if="!resultItems.length" class="rounded-[10px] border bg-card px-6 py-8 text-center text-xs text-muted-foreground">
        {{ result.failover ? '所有节点均未应答，本次没有可展示的拨测结果' : result.items.length ? `${livenessFailed} 个节点探活未过，本次没有可展示的拨测结果` : '没有可下发的节点' }}
      </div>
      <div v-if="resultItems.length" class="grid grid-cols-1 gap-3 xl:grid-cols-2">
        <article v-for="it in resultItems" :key="it.nodeId" class="rounded-[10px] border bg-card">
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1 border-b px-4 py-3">
            <Badge :variant="it.ok ? 'default' : 'destructive'" class="rounded-full px-2 py-0 text-[11px] font-normal">
              {{ it.ok ? '成功' : '失败' }}
            </Badge>
            <span class="text-sm">{{ it.label }}</span>
            <span class="font-mono text-[11px] text-muted-foreground">{{ it.nodeId }}</span>
            <span class="ml-auto flex items-center gap-3 text-[11px] text-muted-foreground">
              <span>{{ livenessLabel(it) }}</span>
              <span>{{ it.channel === 'ws' ? 'WS' : it.channel === 'http' ? 'HTTP' : '—' }}</span>
              <span :class="statusTone(it.status)" class="tabular-nums">{{ it.status || '—' }}</span>
              <span class="tabular-nums">{{ it.latencyMs != null ? `${it.latencyMs} ms` : '—' }}</span>
            </span>
          </div>
          <div class="px-4 py-3">
            <p v-if="it.error" class="mb-2 break-all text-[11px] text-destructive">{{ it.error }}</p>
            <ProbeResultView v-if="it.result" :api-type="apiType" :result="it.result" />
            <p v-else-if="it.body" class="max-w-full break-all font-mono text-[11px] text-muted-foreground">{{ it.body }}</p>
            <p v-else class="text-[11px] text-muted-foreground">无结果</p>
          </div>
        </article>
      </div>
    </section>

    <NodeTargetPicker
      v-model="ids"
      v-model:open="pickerOpen"
      :nodes="nodes"
      :loading="nodesLoading"
      title="选择要下发拨测的节点"
    />
  </div>
</template>
