<script setup lang="ts">
// 批量下发节点配置。
//
// 语义与单节点页不同：各节点基线不同，做不了 diff，所以这里表达的是
// 「把这几项统一设成这个值」——留空的字段一律不下发（也就不会把节点上已有的值冲掉）。
// 布尔字段因此用三态（不修改 / 开启 / 关闭），而不是一个开关。
import { computed, onMounted, ref, watch } from 'vue'
import { CheckIcon, CircleAlertIcon, ListChecksIcon, RefreshCwIcon, SaveIcon, Trash2Icon } from '@lucide/vue'
import { api } from '../api'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import NodeTargetPicker from '@/components/NodeTargetPicker.vue'
import { FIELD_MAP, FIELDS, GROUPS, REMOTE_FIELDS } from '@/lib/nodeConfigFields'
import { fetchNodeOpsOverview, statusOf, type OpsInfo } from '@/lib/nodeops'

type BatchItem = {
  nodeId: string
  label: string
  ok: boolean
  channel?: string
  error?: string
  applied?: string[]
  unknown?: string[]
  restartRequired?: string[]
  persisted?: boolean
  hub?: { rev: number; url?: string }
  hubSkipped?: string
}

type BatchResp = {
  ok: boolean
  total: number
  succeeded: number
  failed: number
  items: BatchItem[]
}

const hubEnabled = defineModel<boolean>('hubEnabled', { default: true })
// 选中的节点上提给父级：页头的「节点池 JSON」要按同一批节点导出，避免两处各选一次
const ids = defineModel<string[]>('nodeIds', { default: () => [] })

const nodes = ref<OpsInfo[]>([])
const nodesLoading = ref(false)
const pickerOpen = ref(false)

const form = ref<Record<string, string>>(initForm())
const busy = ref<'' | 'apply' | 'save'>('')
const error = ref('')
const notice = ref('')
const result = ref<BatchResp | null>(null)

function initForm(): Record<string, string> {
  const out: Record<string, string> = {}
  for (const f of [...FIELDS, ...REMOTE_FIELDS]) out[f.key] = f.kind === 'bool' ? 'keep' : ''
  return out
}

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
        status: 'idle',
        channel: '',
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

/** 该字段是否参与本次下发：文本非空、布尔选了三态中的开/关。 */
function touched(key: string): boolean {
  const v = form.value[key]
  if (FIELD_MAP[key]?.kind === 'bool') return v === 'on' || v === 'off'
  return String(v ?? '').trim() !== ''
}

const keys = computed(() => [...FIELDS, ...REMOTE_FIELDS].filter((f) => touched(f.key)).map((f) => f.key))

// 选中的节点里谁会因为不可达/缺能力直接失败，提前在保存条上说清楚
const risky = computed(() =>
  selected.value.filter((n) => !n.channel || (n.capabilities.length > 0 && !n.supports?.config)),
)

function buildPayload() {
  const out: Record<string, any> = {}
  for (const key of keys.value) {
    const kind = FIELD_MAP[key]?.kind ?? 'text'
    const raw = form.value[key]
    if (kind === 'bool') {
      out[key] = raw === 'on'
      continue
    }
    const s = String(raw ?? '').trim()
    if (kind === 'list') out[key] = s.split(',').map((x) => x.trim()).filter(Boolean)
    else out[key] = s
  }
  return out
}

async function loadNodes(light = false) {
  nodesLoading.value = true
  try {
    nodes.value = await fetchNodeOpsOverview({ light })
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    nodesLoading.value = false
  }
}

async function submit(persist: boolean) {
  error.value = ''
  notice.value = ''
  if (!ids.value.length) {
    error.value = '先选择要下发的节点'
    return
  }
  if (!keys.value.length) {
    error.value = '没有要下发的字段：留空的字段不会写进节点'
    return
  }
  if (persist) {
    const ok = confirm(
      `将把 ${keys.value.length} 项配置写回 ${ids.value.length} 个节点的 setting.json，` +
        `这些节点的同名配置会被统一成同一份值。继续？`,
    )
    if (!ok) return
  }
  busy.value = persist ? 'save' : 'apply'
  try {
    const r = await api<BatchResp>('/admin/node-config/batch', {
      method: 'POST',
      body: JSON.stringify({
        nodeIds: ids.value,
        config: buildPayload(),
        persist,
        hub: persist && hubEnabled.value,
      }),
    })
    result.value = r
    notice.value = persist
      ? `${r.succeeded}/${r.total} 个节点已写回 setting.json`
      : `${r.succeeded}/${r.total} 个节点已应用（仅当前进程有效）`
    if (r.failed) error.value = `${r.failed} 个节点下发失败，原因见下面每一行`
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = ''
  }
}

function resetForm() {
  form.value = initForm()
  notice.value = ''
}

function removeTarget(id: string) {
  ids.value = ids.value.filter((x) => x !== id)
}

watch(ids, () => {
  result.value = null
  error.value = ''
  notice.value = ''
})

onMounted(() => loadNodes())
</script>

<template>
  <div>
    <!-- 目标节点 -->
    <section class="rise-in rounded-[10px] border bg-card">
      <div class="flex flex-wrap items-start justify-between gap-3 border-b px-6 py-4">
        <div>
          <h2 class="flex flex-wrap items-center gap-2 text-sm font-medium">
            目标节点
            <Badge variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">已选 {{ ids.length }}</Badge>
          </h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            同一份改动会并发下发到下面每个节点。离线且没有上游地址的节点无法下发。
          </p>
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
          <span v-if="n.version" class="font-mono text-[10px] text-muted-foreground">{{ n.version }}</span>
          <Badge v-if="!n.channel" variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">不可达</Badge>
          <Badge
            v-else-if="n.capabilities.length > 0 && !n.supports?.config"
            variant="destructive"
            class="rounded-full px-1.5 py-0 text-[10px] font-normal"
          >
            无 config 能力
          </Badge>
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

    <p class="mt-3 flex items-start gap-2 rounded-[10px] border bg-muted/30 p-3 text-xs text-muted-foreground">
      <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
      <span>
        批量模式只表达「统一设成这个值」：<span class="text-foreground">留空的字段一律不下发</span>，节点上已有的值不会被清空。
        布尔项默认「不修改」。凭据类字段留空同样表示不修改。
      </span>
    </p>

    <p v-if="error" class="mt-3 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-foreground">
      <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
      <span class="break-all">{{ error }}</span>
    </p>
    <p v-if="notice" class="mt-3 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-foreground">
      <CheckIcon class="mt-0.5 size-4 shrink-0" />
      <span class="break-all">{{ notice }}</span>
    </p>

    <!-- 字段 -->
    <section
      v-for="(g, gi) in GROUPS"
      :key="g.key"
      class="rise-in mt-4 rounded-[10px] border bg-card"
      :style="{ animationDelay: `${60 + gi * 30}ms` }"
    >
      <div class="border-b px-6 py-4">
        <h2 class="text-sm font-medium">{{ g.title }}</h2>
        <p class="mt-0.5 text-xs text-muted-foreground">{{ g.desc }}</p>
      </div>
      <div class="divide-y">
        <div
          v-for="f in g.fields"
          :key="f.key"
          class="flex flex-wrap items-start gap-4 px-6 py-3"
          :class="touched(f.key) ? '' : 'opacity-80'"
        >
          <div class="w-[150px] shrink-0 pt-2 text-sm">
            {{ f.label }}
            <Badge v-if="f.kind === 'secret'" variant="outline" class="ml-1 rounded-full px-1.5 py-0 text-[10px] font-normal">凭据</Badge>
          </div>
          <div class="min-w-0 flex-1">
            <Select v-if="f.kind === 'bool'" v-model="form[f.key]">
              <SelectTrigger size="sm" class="h-[34px] w-[160px] rounded-[6px] text-sm">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="keep">不修改</SelectItem>
                <SelectItem value="on">开启</SelectItem>
                <SelectItem value="off">关闭</SelectItem>
              </SelectContent>
            </Select>
            <input
              v-else
              v-model="form[f.key]"
              :type="f.kind === 'secret' ? 'password' : 'text'"
              autocomplete="new-password"
              class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
              :placeholder="`不修改${f.kind === 'number' ? '（如 60）' : f.kind === 'size' ? '（如 32MB）' : ''}`"
            />
            <p class="mt-1 text-[11px] text-muted-foreground">
              {{ f.hint }}
              <span v-if="touched(f.key)" class="ml-1 text-foreground">· 本次会下发</span>
            </p>
          </div>
        </div>
      </div>
    </section>

    <!-- 远端配置 -->
    <section class="rise-in mt-4 rounded-[10px] border bg-card" style="animation-delay: 220ms">
      <div class="flex flex-wrap items-start justify-between gap-3 border-b px-6 py-4">
        <div class="min-w-0">
          <h2 class="flex flex-wrap items-center gap-2 text-sm font-medium">
            远端配置
            <Badge variant="outline" class="rounded-full px-1.5 py-0 text-[10px] font-normal">由本平台托管</Badge>
          </h2>
          <p class="mt-0.5 text-xs text-muted-foreground">
            「保存并写回」时，每个节点各自托管一份脱敏文档，并让它的 remote-config-url 指向自己的地址。
            凭据键不会写进托管文档。
          </p>
        </div>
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
      </div>
      <div class="divide-y">
        <div v-for="f in REMOTE_FIELDS" :key="f.key" class="flex flex-wrap items-start gap-4 px-6 py-3">
          <div class="w-[150px] shrink-0 pt-2 text-sm">{{ f.label }}</div>
          <div class="min-w-0 flex-1">
            <input
              v-model="form[f.key]"
              class="h-[34px] w-full rounded-[6px] border bg-background px-3 font-mono text-xs outline-none placeholder:text-muted-foreground focus:border-foreground/30"
              :placeholder="f.key === 'remote-config-url' ? '不修改（留空 = 使用平台托管地址）' : '不修改'"
            />
            <p class="mt-1 text-[11px] text-muted-foreground">
              {{ f.hint }}
              <span v-if="touched(f.key)" class="ml-1 text-foreground">· 本次会下发</span>
            </p>
          </div>
        </div>
      </div>
    </section>

    <!-- 保存条 -->
    <div class="rise-in sticky bottom-0 z-10 mt-4 flex flex-wrap items-center gap-3 rounded-[10px] border bg-card/95 px-6 py-3 backdrop-blur">
      <span class="text-xs text-muted-foreground">
        已选 <span class="text-foreground">{{ ids.length }}</span> 个节点 ·
        <span class="text-foreground">{{ keys.length }}</span> 项待下发
        <span v-if="keys.length" class="ml-1 font-mono">{{ keys.join(', ') }}</span>
      </span>
      <span v-if="risky.length" class="text-xs text-foreground">{{ risky.length }} 个节点预计会失败（不可达或缺 config 能力）</span>
      <div class="ml-auto flex items-center gap-2">
        <Button variant="ghost" class="h-[34px] rounded-[6px] px-3 text-sm" :disabled="busy !== ''" @click="resetForm">
          清空表单
        </Button>
        <Button
          variant="outline"
          class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
          :disabled="busy !== '' || !ids.length || !keys.length"
          @click="submit(false)"
        >
          {{ busy === 'apply' ? '下发中…' : '仅本次生效' }}
        </Button>
        <Button
          class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
          :disabled="busy !== '' || !ids.length || !keys.length"
          @click="submit(true)"
        >
          <SaveIcon class="size-4" />
          {{ busy === 'save' ? '下发中…' : hubEnabled ? '保存并托管' : '保存并写回 setting.json' }}
        </Button>
      </div>
    </div>

    <!-- 逐节点结果 -->
    <section v-if="result" class="rise-in mt-4 rounded-[10px] border bg-card">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b px-6 py-4">
        <h2 class="text-sm font-medium">下发结果</h2>
        <span class="text-xs text-muted-foreground">
          成功 {{ result.succeeded }} · 失败 {{ result.failed }} · 共 {{ result.total }}
        </span>
      </div>
      <div class="divide-y">
        <div v-for="it in result.items" :key="it.nodeId" class="flex flex-wrap items-start gap-3 px-6 py-3">
          <div class="w-[180px] shrink-0 text-sm">
            {{ it.label || it.nodeId }}
            <span class="ml-1 font-mono text-[11px] text-muted-foreground">{{ it.nodeId }}</span>
          </div>
          <div class="min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-2">
              <Badge :variant="it.ok ? 'default' : 'destructive'" class="rounded-full px-2 py-0 text-[11px] font-normal">
                {{ it.ok ? '已下发' : '失败' }}
              </Badge>
              <span v-if="it.channel" class="text-[11px] text-muted-foreground">{{ it.channel === 'ws' ? 'WS' : 'HTTP' }}</span>
              <span v-if="it.applied?.length" class="text-[11px] text-muted-foreground">生效 {{ it.applied.length }} 项</span>
              <span v-if="it.restartRequired?.length" class="text-[11px] text-foreground">需重启 {{ it.restartRequired.join(', ') }}</span>
              <span v-if="it.hub" class="text-[11px] text-muted-foreground">托管 rev {{ it.hub.rev }}</span>
              <span v-if="it.persisted" class="text-[11px] text-muted-foreground">已写回 setting.json</span>
            </div>
            <p v-if="it.error" class="mt-1 break-all text-xs text-destructive">{{ it.error }}</p>
            <p v-else-if="it.hubSkipped" class="mt-1 break-all text-xs text-muted-foreground">未托管：{{ it.hubSkipped }}</p>
          </div>
        </div>
      </div>
    </section>

    <NodeTargetPicker
      v-model="ids"
      v-model:open="pickerOpen"
      :nodes="nodes"
      :loading="nodesLoading"
      capability="config"
      title="选择要下发配置的节点"
    />
  </div>
</template>
