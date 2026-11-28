<script setup lang="ts">
// 节点多选器：配置与升级两个批量页共用。
// 列表里直接给出「能不能下发」所需的全部判断依据（状态、通道、版本、能力），
// 选之前就能看出谁会失败，不用先提交再看报错。
import { computed, ref, watch } from 'vue'
import { SearchIcon } from '@lucide/vue'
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
import { ago, fmtDuration, statusOf, type OpsInfo } from '@/lib/nodeops'

const props = defineProps<{
  open: boolean
  modelValue: string[]
  nodes: OpsInfo[]
  loading?: boolean
  /** 该页要用的能力位：能力清单里没有它时标出来（老节点不上报能力清单则不标） */
  capability?: 'config' | 'ota' | 'restart'
  title?: string
}>()

const emit = defineEmits<{
  (e: 'update:open', v: boolean): void
  (e: 'update:modelValue', v: string[]): void
}>()

const draft = ref<string[]>([])
const keyword = ref('')

watch(
  () => props.open,
  (open) => {
    if (!open) return
    draft.value = [...props.modelValue]
    keyword.value = ''
  },
)

const CAP_LABEL: Record<string, string> = { config: '配置', ota: 'OTA', restart: '重启' }

const filtered = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return props.nodes
  return props.nodes.filter(
    (n) => n.label.toLowerCase().includes(kw) || n.nodeId.toLowerCase().includes(kw),
  )
})

// 可下发 = 有 WS 连接或有上游地址（后端据此选通道）。
const reachableIds = computed(() => props.nodes.filter((n) => n.channel).map((n) => n.nodeId))
const unsupported = (n: OpsInfo) =>
  Boolean(props.capability) && n.capabilities.length > 0 && !n.supports?.[props.capability!]

const has = (id: string) => draft.value.includes(id)
function toggle(id: string) {
  draft.value = has(id) ? draft.value.filter((x) => x !== id) : [...draft.value, id]
}
function selectAll() {
  const merged = new Set([...draft.value, ...filtered.value.map((n) => n.nodeId)])
  draft.value = [...merged]
}
function selectReachable() {
  draft.value = [...reachableIds.value]
}

function confirm() {
  emit('update:modelValue', draft.value)
  emit('update:open', false)
}
</script>

<template>
  <Dialog :open="open" @update:open="emit('update:open', $event)">
    <DialogContent class="gap-0 p-0 sm:max-w-[620px]">
      <DialogHeader class="px-6 pb-3 pt-6">
        <DialogTitle class="text-[18px] leading-6">{{ title || '选择节点' }}</DialogTitle>
        <DialogDescription>
          可多选；离线且没有上游地址的节点下发一定会失败，已经用「不可达」标出来。
        </DialogDescription>
      </DialogHeader>

      <div class="flex flex-wrap items-center gap-2 border-y px-6 py-3">
        <div class="relative min-w-0 flex-1">
          <SearchIcon class="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <input
            v-model="keyword"
            class="h-[32px] w-full rounded-[6px] border bg-background pl-8 pr-3 text-sm outline-none placeholder:text-muted-foreground focus:border-foreground/30"
            placeholder="按名称或标识过滤"
          />
        </div>
        <Button variant="outline" class="h-[32px] rounded-[6px] px-2.5 text-xs" @click="selectAll">全选</Button>
        <Button variant="outline" class="h-[32px] rounded-[6px] px-2.5 text-xs" @click="selectReachable">只选可下发</Button>
        <Button variant="ghost" class="h-[32px] rounded-[6px] px-2.5 text-xs" @click="draft = []">清空</Button>
      </div>

      <div class="max-h-[46vh] overflow-y-auto">
        <p v-if="loading && !nodes.length" class="px-6 py-8 text-center text-xs text-muted-foreground">正在读取节点状态…</p>
        <p v-else-if="!nodes.length" class="px-6 py-8 text-center text-xs text-muted-foreground">还没有节点。</p>
        <p v-else-if="!filtered.length" class="px-6 py-8 text-center text-xs text-muted-foreground">没有匹配的节点。</p>

        <label
          v-for="n in filtered"
          :key="n.nodeId"
          class="flex cursor-pointer items-start gap-3 border-b px-6 py-2.5 last:border-b-0 hover:bg-muted/40"
        >
          <input
            type="checkbox"
            class="mt-1 size-4 shrink-0 accent-foreground"
            :checked="has(n.nodeId)"
            @change="toggle(n.nodeId)"
          />
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
              <span class="truncate">{{ n.label || n.nodeId }}</span>
              <span class="font-mono text-[11px] text-muted-foreground">{{ n.nodeId }}</span>
              <span class="size-1.5 shrink-0 rounded-full" :class="statusOf(n.status).dot" />
              <span class="text-[11px] text-muted-foreground">{{ statusOf(n.status).label }}</span>
              <Badge v-if="n.version" variant="outline" class="rounded-full px-1.5 py-0 font-mono text-[10px] font-normal">{{ n.version }}</Badge>
              <Badge v-else variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal text-muted-foreground">版本未上报</Badge>
              <Badge v-if="!n.channel" variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal text-muted-foreground">不可达</Badge>
              <Badge v-if="unsupported(n)" variant="destructive" class="rounded-full px-1.5 py-0 text-[10px] font-normal">
                不支持{{ CAP_LABEL[capability ?? ''] ?? '' }}
              </Badge>
            </div>
            <p class="mt-0.5 text-[11px] text-muted-foreground">
              运行 {{ n.processUptimeSeconds > 0 ? fmtDuration(n.processUptimeSeconds) : '—' }} · 掉线 {{ n.disconnects }} 次 / 连接
              {{ n.connects }} 次 · 最后活动 {{ ago(n.lastSeen) }}
            </p>
          </div>
        </label>
      </div>

      <DialogFooter class="items-center gap-3 border-t px-6 py-4">
        <span class="mr-auto text-xs text-muted-foreground">已选 {{ draft.length }} 个</span>
        <Button variant="outline" class="h-[34px] rounded-[6px] px-3 text-sm" @click="emit('update:open', false)">取消</Button>
        <Button class="h-[34px] rounded-[6px] px-3 text-sm" @click="confirm">确定</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
