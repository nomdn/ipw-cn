<script setup lang="ts">
// 节点池配置导出：把控制台登记的节点转成 middleware-go setting.json 可直接粘贴的片段。
//
// 与页面上其它复制按钮的区别：这份 JSON 带明文 api-keys / ws-keys，所以是「点开弹窗、
// 看清楚要粘贴到哪、再确认复制」，而不是一点就静默写进剪贴板。
import { computed, ref, watch } from 'vue'
import { CheckIcon, CopyIcon, FileJsonIcon, TriangleAlertIcon } from '@lucide/vue'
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

type ExportNode = {
  id: string
  label: string
  stack: string
  ws: boolean
  location: boolean
  hasApiKey: boolean
  hasWsKey: boolean
}

type ExportResp = {
  json: string
  nodeCount: number
  apiKeyCount: number
  wsKeyCount: number
  nodes: ExportNode[]
  scope: 'all' | 'selected'
}

const props = defineProps<{
  /** 只导出这些节点；为空表示导出全部 */
  nodeIds?: string[]
}>()

const open = ref(false)
const loading = ref(false)
const error = ref('')
const data = ref<ExportResp | null>(null)
const copied = ref(false)

const ids = computed(() => (props.nodeIds ?? []).filter(Boolean))
const scopeText = computed(() => (ids.value.length ? `已选 ${ids.value.length} 个节点` : '全部节点'))

async function load() {
  loading.value = true
  error.value = ''
  copied.value = false
  try {
    const query = ids.value.length ? `?nodeIds=${encodeURIComponent(ids.value.join(','))}` : ''
    data.value = await api<ExportResp>(`/admin/node-pool/export${query}`)
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    loading.value = false
  }
}

// 每次打开都重新拉：节点可能在弹窗关闭期间被增删过
watch(open, (v) => {
  if (v) load()
})

async function copy() {
  const text = data.value?.json
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copied.value = true
  } catch {
    // 非安全上下文（局域网 http）拿不到 clipboard：选中 JSON，让用户自己按 Ctrl+C
    const el = document.getElementById('node-pool-json')
    if (el) {
      const range = document.createRange()
      range.selectNodeContents(el)
      const sel = window.getSelection()
      sel?.removeAllRanges()
      sel?.addRange(range)
    }
    error.value = '浏览器不允许直接写剪贴板，已为你选中内容，按 Ctrl+C 复制'
  }
}
</script>

<template>
  <Button
    variant="outline"
    class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
    title="生成 middleware-go 的节点池配置（含 key）"
    @click="open = true"
  >
    <FileJsonIcon class="size-4" />
    节点池 JSON
  </Button>

  <Dialog v-model:open="open">
    <DialogContent class="gap-0 p-0 sm:max-w-[720px]">
      <DialogHeader class="px-6 pb-4 pt-6">
        <DialogTitle class="text-[18px] leading-6">middleware-go 节点池配置</DialogTitle>
        <DialogDescription>
          粘贴进 middleware-go 的 <span class="font-mono">setting.json</span>，覆盖
          <span class="font-mono">api-base-url</span> / <span class="font-mono">ip-location-api</span> /
          <span class="font-mono">api-keys</span> / <span class="font-mono">ws-keys</span> 四个字段。
        </DialogDescription>
      </DialogHeader>

      <div class="flex flex-wrap items-center gap-2 border-y px-6 py-3 text-xs text-muted-foreground">
        <Badge variant="outline" class="rounded-full px-2 py-0 text-[11px] font-normal">{{ scopeText }}</Badge>
        <span v-if="data">节点 {{ data.nodeCount }} · api-key {{ data.apiKeyCount }} · ws-key {{ data.wsKeyCount }}</span>
        <span v-else-if="loading">读取中…</span>
      </div>

      <div class="px-6 py-4">
        <p class="flex items-start gap-1.5 rounded-[8px] border border-dashed px-3 py-2 text-[11px] leading-5 text-muted-foreground">
          <TriangleAlertIcon class="mt-0.5 size-3.5 shrink-0" />
          这份 JSON 含明文凭据（api-keys / ws-keys）。只往目标机器的 setting.json 里贴，不要发群、不要提交进仓库。
        </p>

        <p v-if="error" class="mt-3 text-xs text-muted-foreground">{{ error }}</p>

        <div v-if="data && !data.nodeCount" class="mt-4 rounded-[8px] border border-dashed px-4 py-8 text-center text-sm text-muted-foreground">
          没有可导出的节点。先在「接入凭据」里登记节点，或在批量模式里选中几个。
        </div>

        <pre
          v-else-if="data"
          id="node-pool-json"
          class="mt-3 max-h-[320px] overflow-auto rounded-[8px] border bg-muted/40 p-3 font-mono text-[11px] leading-5"
        >{{ data.json }}</pre>

        <div v-if="data?.nodeCount" class="mt-3 flex flex-wrap gap-1.5">
          <Badge
            v-for="n in data.nodes"
            :key="n.id"
            variant="outline"
            class="rounded-full px-2 py-0 text-[10px] font-normal"
            :title="`${n.stack}${n.ws ? ' · WS' : ''}${n.location ? ' · 归属地' : ''}`"
          >
            {{ n.label }} · {{ n.id }}
            <span v-if="!n.hasApiKey && !n.hasWsKey" class="ml-1 text-muted-foreground">无 key</span>
            <span v-else-if="!n.hasWsKey" class="ml-1 text-muted-foreground">仅 api-key</span>
            <span v-else-if="!n.hasApiKey" class="ml-1 text-muted-foreground">仅 ws-key</span>
          </Badge>
        </div>
      </div>

      <DialogFooter class="items-center gap-3 border-t px-6 py-4">
        <Button variant="outline" class="h-[34px] rounded-[6px] px-3 text-sm" @click="open = false">关闭</Button>
        <Button
          class="h-[34px] gap-1.5 rounded-[6px] px-3 text-sm"
          :disabled="loading || !data?.nodeCount"
          @click="copy"
        >
          <component :is="copied ? CheckIcon : CopyIcon" class="size-4" />
          {{ copied ? '已复制' : '复制 JSON' }}
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
