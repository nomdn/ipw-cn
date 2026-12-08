<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { CircleAlertIcon, ClockIcon, RefreshCwIcon } from '@lucide/vue'
import { useStats } from '../useStats'
import Sparkline from '../Sparkline.vue'
import MiniBars from '../MiniBars.vue'
import AnimatedNumber from '../components/AnimatedNumber.vue'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableEmpty } from '@/components/ui/table'

const { hours, usage, nodes, probes, probeTotal, loading, error, realtime, fallback, lastUpdated, series, onlineNodes, load, setHours } =
  useStats()

const WINDOWS = [
  { hours: 1, label: '1 小时' },
  { hours: 6, label: '6 小时' },
  { hours: 24, label: '1 天' },
  { hours: 168, label: '1 周' },
]

const numberFormat = new Intl.NumberFormat('zh-CN')
const formatNumber = (n: number) => numberFormat.format(n ?? 0)

const kpis = computed(() => {
  const u = usage.value
  const s = series.value
  const total = s.map((p) => p.total)
  const ok = s.map((p) => Math.max(p.total - p.errors, 0))
  const lat = s.map((p) => (p.total > 0 ? Math.round(p.latencySum / p.total) : 0))
  return [
    { label: '总请求数', value: u?.total ?? 0, decimals: 0, suffix: '', note: `窗口内累计 · ${u?.byType.length ?? 0} 种接口`, values: total },
    { label: '成功率', value: u && u.total > 0 ? u.successRate : null, decimals: 2, suffix: '%', note: `失败 ${formatNumber(u?.down ?? 0)} 次`, values: ok },
    { label: '平均延迟', value: u && u.up > 0 ? u.avgMs : null, decimals: 0, suffix: ' ms', note: '节点上报均值', values: lat },
    {
      label: '在线节点',
      value: onlineNodes.value,
      decimals: 0,
      suffix: ` / ${nodes.value.length}`,
      note: 'WS 已连接或 5 分钟内有请求',
      values: nodes.value.reduce<number[]>((acc, n) => {
        n.trend.forEach((v, i) => (acc[i] = (acc[i] ?? 0) + v))
        return acc
      }, []),
    },
  ]
})

const metrics = computed(() => [
  { label: '节点', value: nodes.value.length, note: `${onlineNodes.value} 个在线` },
  { label: '接口类型', value: usage.value?.byType.length ?? 0, note: '窗口内被调用' },
  { label: '拨测明细', value: probeTotal.value, note: '窗口内入库条数' },
  { label: '失败请求', value: usage.value?.down ?? 0, note: '状态码 ≥ 400' },
])

const volumeValues = computed(() => series.value.map((p) => p.total))

// 节点在线状态：颜色沿用状态码语义色（绿=在线、红=离线、灰=无观测）
const STATUS_META: Record<string, { label: string; dot: string; text: string }> = {
  online: { label: '在线', dot: 'bg-[var(--status-2xx)]', text: 'text-foreground' },
  offline: { label: '离线', dot: 'bg-[var(--status-5xx)]', text: 'text-foreground' },
  idle: { label: '无流量', dot: 'bg-muted-foreground/40', text: 'text-muted-foreground' },
}
const statusOf = (s: string) => STATUS_META[s] ?? STATUS_META.idle

const statusClasses = [
  { name: '2xx 成功', color: 'var(--status-2xx)', from: 200, to: 299 },
  { name: '3xx 重定向', color: 'var(--status-3xx)', from: 300, to: 399 },
  { name: '4xx 客户端错误', color: 'var(--status-4xx)', from: 400, to: 499 },
  { name: '5xx 服务端错误', color: 'var(--status-5xx)', from: 500, to: 599 },
]
const statusCodes = computed(() => {
  const list = usage.value?.statusCodes ?? []
  return statusClasses.map((c) => ({
    ...c,
    value: list.filter((s) => s.code >= c.from && s.code <= c.to).reduce((sum, s) => sum + s.count, 0),
  }))
})
const statusTotal = computed(() => statusCodes.value.reduce((sum, s) => sum + s.value, 0))

// 悬停某一段时，其余段淡出，环心换成该段占比
const hovered = ref<string | null>(null)
const hoveredItem = computed(() => statusCodes.value.find((s) => s.name === hovered.value) ?? null)
const hoveredPct = computed(() =>
  hoveredItem.value && statusTotal.value > 0 ? `${((hoveredItem.value.value / statusTotal.value) * 100).toFixed(1)}%` : '—',
)
const circumference = 2 * Math.PI * 54
const segments = computed(() => {
  let offset = 0
  return statusCodes.value.map((s) => {
    const length = statusTotal.value > 0 ? (s.value / statusTotal.value) * circumference : 0
    const seg = { ...s, length, offset }
    offset += length
    return seg
  })
})

// 首屏让环从 0 长出来；之后数据变化时 dasharray 过渡会自然补间。
const ringGrown = ref(false)
onMounted(() => {
  requestAnimationFrame(() => {
    ringGrown.value = true
  })
})

function segmentDash(length: number) {
  const arc = Math.max(length - 2, 0)
  return ringGrown.value ? `${arc} ${circumference - arc}` : `0 ${circumference}`
}

function formatClock(minute: number) {
  const d = new Date(minute * 60_000)
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}
</script>

<template>
  <div class="mx-auto max-w-[1200px] px-4 py-5 pb-14 sm:px-[30px]">
    <header class="flex flex-wrap items-center justify-between gap-4">
      <div class="flex items-center gap-3">
        <h1 class="text-[24px] font-medium leading-9 tracking-tight sm:text-[32px] sm:leading-10">概览</h1>
      </div>

      <div class="flex items-center gap-2">
        <div class="flex items-center gap-0.5 rounded-[6px] border p-0.5">
          <button
            v-for="w in WINDOWS"
            :key="w.hours"
            class="h-7 rounded-[4px] px-2.5 text-xs transition-colors"
            :class="hours === w.hours ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground hover:text-foreground'"
            @click="setHours(w.hours)"
          >
            {{ w.label }}
          </button>
        </div>
        <Button variant="outline" size="sm" class="h-8 gap-1.5" :disabled="loading" @click="load()">
          <RefreshCwIcon class="size-3.5" :class="loading ? 'animate-spin' : ''" />
          刷新
        </Button>
      </div>
    </header>

    <p v-if="error" class="mt-4 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-muted-foreground">
      <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
      <span>{{ error }}</span>
    </p>

    <!-- 第一排：一张卡内 4 等分 -->
    <section class="rise-in mt-5 rounded-[10px] border bg-card">
      <div class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-4 xl:divide-x xl:divide-border">
        <div v-for="k in kpis" :key="k.label" class="p-5">
          <div class="text-xs text-muted-foreground">{{ k.label }}</div>
          <div class="mt-2 text-[32px] font-medium leading-none tracking-tight">
            <AnimatedNumber :value="k.value" :decimals="k.decimals" :suffix="k.suffix" />
          </div>
          <div class="mt-2 text-xs text-muted-foreground">{{ k.note }}</div>
          <Sparkline :values="k.values.length ? k.values : [0]" :width="260" :height="48" :stroke-width="1.6" class="mt-4 h-10 w-full text-chart-1" />
        </div>
      </div>
    </section>

    <!-- 第二排：一排小指标，靠竖线分组 -->
    <section class="rise-in mt-5 rounded-[10px] border bg-card" style="animation-delay: 60ms">
      <div class="grid grid-cols-2 gap-y-5 px-7 py-5 md:grid-cols-4 md:divide-x md:divide-border">
        <div v-for="m in metrics" :key="m.label" class="md:px-6 md:first:pl-0">
          <div class="text-xs text-muted-foreground">{{ m.label }}</div>
          <div class="mt-1.5 text-xl font-medium">
            <AnimatedNumber :value="m.value" />
          </div>
          <div class="mt-0.5 text-[11px] text-muted-foreground">{{ m.note }}</div>
        </div>
      </div>
    </section>

    <!-- 第三排：趋势 + 状态码，两列等分 -->
    <section class="rise-in mt-5 grid grid-cols-1 gap-5 lg:grid-cols-2" style="animation-delay: 120ms">
      <div class="rounded-[10px] border bg-card">
        <div class="flex items-start justify-between gap-4 px-7 pt-5">
          <div>
            <div class="text-sm font-medium">请求量趋势</div>
            <div class="mt-0.5 text-xs text-muted-foreground">
              过去 {{ hours === 168 ? '7 天' : hours + ' 小时' }}，按 {{ usage?.bucketMinutes ?? 1 }} 分钟聚合
            </div>
          </div>
          <span class="text-xs text-muted-foreground">{{ formatNumber(usage?.total ?? 0) }}</span>
        </div>
        <div class="px-7 pb-5 pt-5">
          <Sparkline :values="volumeValues.length ? volumeValues : [0]" :height="180" :stroke-width="2" grid class="h-44 w-full text-chart-1" />
          <div v-if="volumeValues.length > 1" class="mt-3 flex justify-between text-[11px] text-muted-foreground">
            <span>{{ formatClock(series[0].minute) }}</span>
            <span>{{ formatClock(series[Math.floor(series.length / 2)].minute) }}</span>
            <span>{{ formatClock(series[series.length - 1].minute) }}</span>
          </div>
          <p v-else class="mt-3 text-xs text-muted-foreground">还没有收到节点上报，启动节点后这里会出现曲线。</p>
        </div>
      </div>

      <div class="rounded-[10px] border bg-card">
        <div class="px-7 pt-5">
          <div class="text-sm font-medium">状态码分布</div>
          <div class="mt-0.5 text-xs text-muted-foreground">基于 {{ formatNumber(statusTotal) }} 条拨测明细</div>
        </div>
        <div class="flex items-center gap-7 px-7 pb-5 pt-5">
          <div class="relative size-[136px] shrink-0">
            <svg viewBox="0 0 140 140" class="size-full" role="img" aria-label="状态码分布">
              <circle cx="70" cy="70" r="54" fill="none" stroke="currentColor" stroke-width="13" class="text-muted" />
              <circle
                v-for="s in segments"
                :key="s.name"
                cx="70"
                cy="70"
                r="54"
                fill="none"
                class="cursor-pointer"
                :style="{
                  stroke: s.color,
                  opacity: !hovered || hovered === s.name ? 1 : 0.22,
                  transition:
                    'stroke-dasharray 620ms cubic-bezier(.22,1,.36,1), stroke-width 180ms ease, opacity 180ms ease',
                }"
                :stroke-width="hovered === s.name ? 15 : 13"
                :stroke-dasharray="segmentDash(s.length)"
                :stroke-dashoffset="-s.offset"
                transform="rotate(-90 70 70)"
                @mouseenter="hovered = s.name"
                @mouseleave="hovered = null"
              />
            </svg>
            <div class="pointer-events-none absolute inset-0 flex flex-col items-center justify-center">
              <span class="text-xl font-medium tabular-nums">{{ hoveredItem ? hoveredPct : formatNumber(statusTotal) }}</span>
              <span class="text-[11px] text-muted-foreground">{{ hoveredItem ? hoveredItem.name.slice(0, 3) : '明细' }}</span>
            </div>
          </div>
          <div class="min-w-0 flex-1 space-y-2.5">
            <div
              v-for="s in statusCodes"
              :key="s.name"
              class="flex cursor-default items-center gap-2 text-xs transition-colors"
              :class="hovered === s.name ? 'text-foreground' : ''"
              @mouseenter="hovered = s.name"
              @mouseleave="hovered = null"
            >
              <span
                class="size-2 shrink-0 rounded-[2px] transition-transform"
                :class="hovered === s.name ? 'scale-125' : ''"
                :style="{ background: s.color }"
              ></span>
              <span class="flex-1 truncate" :class="hovered === s.name ? '' : 'text-muted-foreground'">{{ s.name }}</span>
              <span class="font-medium tabular-nums">{{ statusTotal > 0 ? ((s.value / statusTotal) * 100).toFixed(1) + '%' : '—' }}</span>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- 第四排：节点表现 -->
    <section class="rise-in mt-5 rounded-[10px] border bg-card" style="animation-delay: 180ms">
      <div class="flex items-start justify-between gap-4 px-7 pt-5">
        <div>
          <div class="text-sm font-medium">节点表现</div>
          <div class="mt-0.5 text-xs text-muted-foreground">窗口内请求量、成功率与延迟，走势为最近 12 小时</div>
        </div>
        <span class="text-xs text-muted-foreground">{{ nodes.length }} 个节点</span>
      </div>
      <div class="mt-4">
        <Table>
          <TableHeader>
            <TableRow class="hover:bg-transparent">
              <TableHead class="h-[50px] bg-muted/40 px-7 text-xs font-medium text-muted-foreground">节点</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">状态</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">请求数</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">成功率</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">P95 延迟</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-7 text-right text-xs font-medium text-muted-foreground">24 小时趋势</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="n in nodes" :key="n.id">
              <TableCell class="px-7 py-3">
                <div class="flex items-center gap-2">
                  <span class="text-sm font-medium">{{ n.label }}</span>
                  <Badge variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">{{ n.stack }}</Badge>
                  <Badge v-if="n.ws" variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">WS</Badge>
                  <Badge v-if="n.location" variant="outline" class="rounded-full border-foreground/30 px-1.5 py-0 text-[10px] font-normal text-foreground">Location</Badge>
                </div>
                <div class="mt-0.5 truncate font-mono text-xs text-muted-foreground">{{ n.id }} · {{ n.url || 'WS 长连接' }}</div>
              </TableCell>
              <TableCell class="px-5 py-3">
                <span class="inline-flex items-center gap-1.5 text-xs" :class="statusOf(n.status).text">
                  <span class="size-1.5 shrink-0 rounded-full" :class="statusOf(n.status).dot" />
                  {{ statusOf(n.status).label }}
                </span>
              </TableCell>
              <TableCell class="px-5 py-3 text-right text-sm tabular-nums">{{ formatNumber(n.total) }}</TableCell>
              <TableCell class="px-5 py-3 text-right text-sm tabular-nums">{{ n.total > 0 ? n.successRate.toFixed(1) + '%' : '—' }}</TableCell>
              <TableCell class="px-5 py-3 text-right text-sm tabular-nums">{{ n.p95Ms > 0 ? n.p95Ms + ' ms' : '—' }}</TableCell>
              <TableCell class="px-7 py-3">
                <div class="flex items-center justify-end gap-3">
                  <MiniBars :values="n.trend" />
                  <span class="w-12 text-right text-xs tabular-nums text-muted-foreground">{{ formatNumber(n.total) }}</span>
                </div>
              </TableCell>
            </TableRow>
            <TableEmpty v-if="!nodes.length" :colspan="6">还没有节点，去向导里添加第一个上游节点</TableEmpty>
          </TableBody>
        </Table>
      </div>
    </section>

    <!-- 第五排：最近拨测 -->
    <section class="rise-in mt-5 rounded-[10px] border bg-card" style="animation-delay: 240ms">
      <div class="flex items-start justify-between gap-4 px-7 pt-5">
        <div>
          <div class="text-sm font-medium">最近拨测</div>
          <div class="mt-0.5 text-xs text-muted-foreground">节点上报的最新明细，共 {{ formatNumber(probeTotal) }} 条</div>
        </div>
        <span class="flex items-center gap-1.5 text-xs text-muted-foreground">
          <span class="size-1.5 rounded-full" :class="realtime ? 'bg-chart-1' : 'bg-muted-foreground/40'" />
          {{ realtime ? '实时推送' : fallback ? '轮询模式' : '连接中断，重连中' }}
          <ClockIcon class="ml-1 size-3.5" />
          {{ lastUpdated ? lastUpdated.toLocaleTimeString('zh-CN', { hour12: false }) : '—' }}
        </span>
      </div>
      <div class="mt-4">
        <Table>
          <TableHeader>
            <TableRow class="hover:bg-transparent">
              <TableHead class="h-[50px] bg-muted/40 px-7 text-xs font-medium text-muted-foreground">时间</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">类型</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">目标</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">状态</TableHead>
              <TableHead class="h-[50px] bg-muted/40 px-7 text-right text-xs font-medium text-muted-foreground">延迟</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow v-for="(p, i) in probes.slice(0, 8)" :key="i">
              <TableCell class="px-7 py-3 font-mono text-xs text-muted-foreground">
                {{ new Date(p.createdAt).toLocaleTimeString('zh-CN', { hour12: false }) }}
              </TableCell>
              <TableCell class="px-5 py-3 text-sm">{{ p.apiType }}</TableCell>
              <TableCell class="px-5 py-3">
                <span class="font-mono text-xs">{{ p.raw }}</span>
                <span v-if="p.error" class="ml-2 text-xs text-destructive">{{ p.error }}</span>
              </TableCell>
              <TableCell class="px-5 py-3 text-right text-sm tabular-nums">{{ p.status }}</TableCell>
              <TableCell class="px-7 py-3 text-right text-sm tabular-nums">{{ p.latencyMs }} ms</TableCell>
            </TableRow>
            <TableEmpty v-if="!probes.length" :colspan="5">还没有拨测明细，节点上报后会出现在这里</TableEmpty>
          </TableBody>
        </Table>
      </div>
    </section>
  </div>
</template>
