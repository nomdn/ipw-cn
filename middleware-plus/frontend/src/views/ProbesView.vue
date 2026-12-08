<script setup lang="ts">
import { computed, ref } from 'vue'
import { SearchIcon } from '@lucide/vue'
import { useStats } from '../useStats'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableEmpty } from '@/components/ui/table'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'

const props = defineProps<{ mode: 'all' | 'failed' }>()
const { probes, probeTotal, hours, probeLimit, setProbeLimit } = useStats()
const keyword = ref('')

// 一次推多少条明细：小批量看动态，大批量翻历史
const LIMITS = [10, 25, 50, 100, 200]

const scoped = computed(() => (props.mode === 'failed' ? probes.value.filter((p) => p.status >= 400 || p.error) : probes.value))

const filtered = computed(() => {
  const k = keyword.value.trim().toLowerCase()
  if (!k) return scoped.value
  return scoped.value.filter((p) => `${p.raw} ${p.apiType} ${p.nodeId} ${p.source}`.toLowerCase().includes(k))
})

// 「全部明细」用窗口内入库总数；「失败请求」后端没有单列总数，只统计已载入的这批。
const title = computed(() =>
  props.mode === 'failed' ? `${filtered.value.length} 条失败请求` : `${probeTotal.value} 条拨测明细`,
)

const windowNote = computed(() => {
  const win = hours.value === 168 ? '7 天' : `${hours.value} 小时`
  const shown = props.mode === 'failed' ? filtered.value.length : probes.value.length
  return `最近 ${win}窗口 · 已载入 ${shown} 条`
})

function statusTone(status: number) {
  if (status < 300) return 'text-foreground'
  if (status < 500) return 'text-amber-600'
  return 'text-destructive'
}
</script>

<template>
  <div class="mx-auto max-w-[1200px] px-4 py-5 pb-14 sm:px-[30px]">
    <header class="rise-in flex flex-wrap items-center justify-between gap-4">
      <h1 class="text-[24px] font-medium leading-9 tracking-tight sm:text-[32px] sm:leading-10">{{ title }}</h1>
      <span class="text-xs text-muted-foreground">{{ windowNote }}</span>
    </header>

    <div class="rise-in mt-5 flex items-center gap-3" style="animation-delay: 50ms">
      <div class="relative flex-1">
        <SearchIcon class="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
        <input
          v-model="keyword"
          class="h-[34px] w-full rounded-[6px] border bg-background pl-9 pr-3 text-sm outline-none placeholder:text-muted-foreground focus:border-foreground/30"
          placeholder="目标 / 类型 / 节点 / 来源"
        />
      </div>
      <span v-if="keyword.trim()" class="text-xs text-muted-foreground">{{ filtered.length }} 条匹配</span>
      <Select :model-value="probeLimit" @update:model-value="(v) => setProbeLimit(Number(v))">
        <SelectTrigger size="sm" class="h-[34px] w-[104px] rounded-[6px] text-xs" aria-label="每条明细数量">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem v-for="n in LIMITS" :key="n" :value="n">{{ n }} 条</SelectItem>
        </SelectContent>
      </Select>
    </div>

    <div class="rise-in mt-4 overflow-hidden rounded-[10px] border bg-card" style="animation-delay: 100ms">
      <Table>
        <TableHeader>
          <TableRow class="hover:bg-transparent">
            <TableHead class="h-[50px] bg-muted/40 px-6 text-xs font-medium text-muted-foreground">时间</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">节点</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">类型</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">目标</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">状态</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-5 text-right text-xs font-medium text-muted-foreground">延迟</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-6 text-right text-xs font-medium text-muted-foreground">来源</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="(p, i) in filtered" :key="i">
            <TableCell class="px-6 py-3 font-mono text-xs text-muted-foreground">
              {{ new Date(p.createdAt).toLocaleTimeString('zh-CN', { hour12: false }) }}
            </TableCell>
            <TableCell class="px-5 py-3 font-mono text-xs">{{ p.nodeId }}</TableCell>
            <TableCell class="px-5 py-3 text-sm">{{ p.apiType }}</TableCell>
            <TableCell class="px-5 py-3">
              <span class="font-mono text-xs">{{ p.raw }}</span>
              <span v-if="p.error" class="ml-2 text-xs text-destructive">{{ p.error }}</span>
            </TableCell>
            <TableCell class="px-5 py-3 text-right text-sm tabular-nums" :class="statusTone(p.status)">{{ p.status }}</TableCell>
            <TableCell class="px-5 py-3 text-right text-sm tabular-nums">{{ p.latencyMs }} ms</TableCell>
            <TableCell class="px-6 py-3 text-right text-xs text-muted-foreground">{{ p.source || 'http' }}</TableCell>
          </TableRow>

          <TableEmpty v-if="!filtered.length" :colspan="7">
            {{ keyword ? '没有匹配的明细' : props.mode === 'failed' ? '窗口内没有失败请求' : '还没有拨测明细，节点上报后会出现在这里' }}
          </TableEmpty>
        </TableBody>
      </Table>
    </div>
  </div>
</template>
