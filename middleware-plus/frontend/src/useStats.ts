import { computed, ref } from 'vue'
import { api, TOKEN_KEY } from './api'

export type SeriesPoint = { minute: number; total: number; errors: number; latencySum: number }
export type UsageResp = {
  hours: number
  bucketMinutes: number
  total: number
  up: number
  down: number
  successRate: number
  avgMs: number
  byType: { apiType: string; total: number; up: number; down: number; avgMs: number }[]
  series: SeriesPoint[]
  statusCodes: { code: number; count: number }[]
}
export type NodeRow = {
  id: string
  label: string
  url: string
  ws: boolean
  stack: string
  location: boolean
  hasApiToken: boolean
  hasWsKey: boolean
  total: number
  up: number
  down: number
  successRate: number
  avgMs: number
  p95Ms: number
  lastMinute: number
  // 在线状态：online 已连接/近期可达，offline 确定不可达，idle HTTP 节点近期无流量无法判定
  status: 'online' | 'offline' | 'idle'
  lastSeen: number
  trend: number[]
}
export type Probe = {
  nodeId: string
  apiType: string
  raw: string
  status: number
  latencyMs: number
  source: string
  error?: string
  createdAt: string
}

// 模块级单例：仪表板 / 节点 / 拨测三个页面共用同一份实时数据，
// 登录后在 App.vue 里 start()，登出时 stop()，切换页面不会重连。
const hours = ref(1)
// 拨测明细条数：由拨测页的选择器控制，走 WS 消息让服务端下一次快照就按新条数推。
const probeLimit = ref(10)
const usage = ref<UsageResp | null>(null)
const nodes = ref<NodeRow[]>([])
const probes = ref<Probe[]>([])
const probeTotal = ref(0)
const loading = ref(false)
const error = ref('')
const realtime = ref(false)
const fallback = ref(false)
const lastUpdated = ref<Date | null>(null)

let socket: WebSocket | undefined
let retryTimer: ReturnType<typeof setTimeout> | undefined
let retryDelay = 1500
let wsFailures = 0
let fallbackTimer: ReturnType<typeof setInterval> | undefined

async function load(silent = false) {
  if (!silent) loading.value = true
  error.value = ''
  try {
    const q = `?hours=${hours.value}`
    const [u, n, p] = await Promise.all([
      api<UsageResp>(`/admin/usage${q}`),
      api<{ nodes: NodeRow[] }>(`/admin/nodes${q}`),
      api<{ total: number; items: Probe[] }>(`/admin/probes${q}&limit=${probeLimit.value}`),
    ])
    usage.value = u
    nodes.value = n.nodes
    probes.value = p.items
    probeTotal.value = p.total
    lastUpdated.value = new Date()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    loading.value = false
  }
}

function setHours(h: number) {
  hours.value = h
  if (socket && socket.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify({ type: 'hours', hours: h }))
    return
  }
  void load()
}

function setProbeLimit(n: number) {
  probeLimit.value = n
  if (socket && socket.readyState === WebSocket.OPEN) {
    socket.send(JSON.stringify({ type: 'limit', limit: n }))
    return
  }
  void load()
}

function realtimeURL() {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  const token = localStorage.getItem(TOKEN_KEY) || ''
  return `${proto}//${location.host}/admin/ws?hours=${hours.value}&limit=${probeLimit.value}&token=${encodeURIComponent(token)}`
}

function connect() {
  close(false)
  let sock: WebSocket
  try {
    sock = new WebSocket(realtimeURL())
  } catch {
    scheduleRetry()
    return
  }
  socket = sock

  sock.onopen = () => {
    realtime.value = true
    fallback.value = false
    retryDelay = 1500
    wsFailures = 0
    error.value = ''
    if (fallbackTimer) {
      clearInterval(fallbackTimer)
      fallbackTimer = undefined
    }
  }

  sock.onmessage = (ev) => {
    let msg: { type: string; limit?: number; usage: UsageResp; nodes: NodeRow[]; probes: Probe[]; probeTotal: number }
    try {
      msg = JSON.parse(ev.data)
    } catch {
      return
    }
    if (msg.type !== 'snapshot') return
    usage.value = msg.usage
    nodes.value = msg.nodes
    probes.value = msg.probes
    probeTotal.value = msg.probeTotal
    // 服务端会 clamp 条数，以它回传的为准，避免前端显示与实际行数不一致
    if (msg.limit) probeLimit.value = msg.limit
    lastUpdated.value = new Date()
    loading.value = false
  }

  sock.onclose = () => {
    realtime.value = false
    if (socket === sock) socket = undefined
    if (localStorage.getItem(TOKEN_KEY)) scheduleRetry()
  }

  sock.onerror = () => {
    // 浏览器随后会触发 close，重连统一走 onclose
  }
}

function scheduleRetry() {
  if (retryTimer) return
  wsFailures += 1
  // 连不上 4 次就退回 30 秒轮询，WS 端口关闭时页面也不会一直空着。
  if (wsFailures >= 4) {
    startFallbackPolling()
    return
  }
  retryTimer = setTimeout(() => {
    retryTimer = undefined
    retryDelay = Math.min(retryDelay * 2, 15000)
    if (localStorage.getItem(TOKEN_KEY)) connect()
  }, retryDelay)
}

function startFallbackPolling() {
  fallback.value = true
  if (fallbackTimer) return
  fallbackTimer = setInterval(() => void load(true), 30000)
}

function close(resetState = true) {
  if (retryTimer) {
    clearTimeout(retryTimer)
    retryTimer = undefined
  }
  if (fallbackTimer) {
    clearInterval(fallbackTimer)
    fallbackTimer = undefined
  }
  wsFailures = 0
  if (socket) {
    socket.onclose = null
    socket.onmessage = null
    socket.onerror = null
    socket.close()
    socket = undefined
  }
  if (resetState) {
    realtime.value = false
    fallback.value = false
  }
}

function start() {
  void load()
  connect()
}

function stop() {
  close()
  usage.value = null
  nodes.value = []
  probes.value = []
  probeTotal.value = 0
  lastUpdated.value = null
}

const series = computed(() => usage.value?.series ?? [])
const activeNodes = computed(() => nodes.value.filter((n) => n.lastMinute > 0).length)
const onlineNodes = computed(() => nodes.value.filter((n) => n.status === 'online').length)
const hasData = computed(() => (usage.value?.total ?? 0) > 0)

export function useStats() {
  return {
    hours,
    probeLimit,
    usage,
    nodes,
    probes,
    probeTotal,
    loading,
    error,
    realtime,
    fallback,
    lastUpdated,
    series,
    activeNodes,
    onlineNodes,
    hasData,
    load,
    setHours,
    setProbeLimit,
    start,
    stop,
  }
}
