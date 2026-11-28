<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  CheckIcon,
  CircleAlertIcon,
  DatabaseIcon,
  MailIcon,
  ServerIcon,
  UserPlusIcon,
} from '@lucide/vue'
import { api } from './api'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'

const emit = defineEmits<{ (e: 'done'): void }>()

const props = defineProps<{
  status: {
    step: string
    dbType: string
    hasAdmin: boolean
    hasNode: boolean
    hasSmtp: boolean
    hasConfig: boolean
    message: string
  }
}>()

const busy = ref(false)
const error = ref('')
const notice = ref('')

// 第一步：数据库。只选类型 + 填字段，连接串由后端拼，前端不接触 DSN。
const DB_TYPES = [
  { value: 'sqlite', label: 'SQLite', note: '单机首选，免安装' },
  { value: 'mysql', label: 'MySQL', note: '连现成的 MySQL' },
  { value: 'postgres', label: 'PostgreSQL', note: '连现成的 PG' },
]
const dbType = ref(props.status.dbType === 'mysql' || props.status.dbType === 'postgres' ? props.status.dbType : 'sqlite')
const dbHost = ref('127.0.0.1')
const dbPort = ref(0)
const dbUser = ref('')
const dbPassword = ref('')
const dbName = ref('middleware_plus')
const dbSsl = ref('disable')
const dataDir = ref('./data')
const dbDsn = ref('') // 高级选项：手填连接串时优先用它
const advanced = ref(false)
const testing = ref(false)
const testOk = ref(false)
const testMsg = ref('')

function dbPayload() {
  return {
    dbType: dbType.value,
    host: dbHost.value,
    port: Number(dbPort.value) || 0,
    user: dbUser.value,
    password: dbPassword.value,
    database: dbName.value,
    sslmode: dbSsl.value,
    dataDir: dataDir.value,
    dbDsn: advanced.value ? dbDsn.value : '',
  }
}

// 切类型时把端口和默认用户名换成该数据库的惯例值，用户基本不用改。
function pickType(t: string) {
  dbType.value = t
  if (t === 'mysql') {
    dbPort.value = 3306
    if (!dbUser.value || dbUser.value === 'postgres') dbUser.value = 'root'
  } else if (t === 'postgres') {
    dbPort.value = 5432
    if (!dbUser.value || dbUser.value === 'root') dbUser.value = 'postgres'
  }
}
if (dbType.value !== 'sqlite') pickType(dbType.value)

// 改了任何连接参数，之前的测试结果就作废，避免「测完改字段直接保存」的错觉。
watch([dbType, dbHost, dbPort, dbUser, dbPassword, dbName, dbSsl, dataDir, dbDsn, advanced], () => {
  testOk.value = false
  testMsg.value = ''
})

async function testConnection() {
  testing.value = true
  error.value = ''
  testOk.value = false
  testMsg.value = ''
  try {
    const r = await api<{ ok: boolean; version?: string; dsn?: string; created?: boolean }>('/setup/test-database', {
      method: 'POST',
      body: JSON.stringify(dbPayload()),
    })
    testOk.value = true
    testMsg.value = [
      '连接成功',
      r.version,
      r.created ? '库不存在，已自动创建' : '',
      r.dsn ? `目标 ${r.dsn}` : '',
    ].filter(Boolean).join(' · ')
  } catch (e) {
    const err = e as Error & { status?: number }
    testMsg.value = err.message
    if (err.status === 403) emit('done')
  } finally {
    testing.value = false
  }
}

// 第二步：管理员
const username = ref('')
const password = ref('')

// 第三步：节点
const nodeId = ref('')
const nodeLabel = ref('')
const nodeUrl = ref('')
const nodeStack = ref('DualStack')
const nodeLocation = ref(false)
const nodeWs = ref(false)
const apiToken = ref('')
const wsKey = ref('')

// 已连上来的 WS 节点：节点先连中间件、还没登记时会被后端记成「待接入」，
// 这里直接列出来，选中后标识与 WS Key 都取自注册报文，用户不用手抄 token。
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

const picked = computed(() => pendingNodes.value.find((p) => p.nodeId === pendingId.value) ?? null)

function ago(ms: number) {
  const s = Math.max(0, Math.round((Date.now() - ms) / 1000))
  if (s < 5) return '刚刚'
  if (s < 60) return `${s} 秒前`
  return `${Math.round(s / 60)} 分钟前`
}

async function loadPending() {
  pendingLoading.value = true
  try {
    const r = await api<{ items: PendingNode[] }>('/setup/pending-nodes')
    pendingNodes.value = r.items ?? []
    // 选中的节点如果已经接入成功，待接入列表里就没了，清掉选择避免误导
    if (pendingId.value && !pendingNodes.value.some((p) => p.nodeId === pendingId.value)) {
      pendingId.value = ''
    }
  } catch {
    pendingNodes.value = []
  } finally {
    pendingLoading.value = false
  }
}

// 选中待接入节点：标识必须与注册报文一致，WS Key 直接用报文里的 token。
watch(pendingId, (id) => {
  const p = pendingNodes.value.find((x) => x.nodeId === id)
  if (!p) return
  nodeId.value = p.nodeId
  if (!nodeLabel.value.trim()) nodeLabel.value = p.nodeId
  nodeWs.value = true
  wsKey.value = p.key
  error.value = ''
})

// 只在第三步轮询，离开这一步就停，避免向导其他步骤无谓请求。
watch(
  () => props.status.step,
  (step) => {
    if (step === 'node') {
      loadPending()
      if (!pendingTimer) pendingTimer = setInterval(loadPending, 5000)
    } else if (pendingTimer) {
      clearInterval(pendingTimer)
      pendingTimer = undefined
    }
  },
  { immediate: true },
)
onUnmounted(() => {
  if (pendingTimer) clearInterval(pendingTimer)
})

// 第四步：SMTP
const smtpEnabled = ref(false)
const smtpHost = ref('')
const smtpPort = ref(587)
const smtpUser = ref('')
const smtpPassword = ref('')
const smtpFrom = ref('')
const smtpTo = ref('')
const smtpTls = ref('none')

async function run(fn: () => Promise<void>) {
  busy.value = true
  error.value = ''
  notice.value = ''
  try {
    await fn()
  } catch (e) {
    const err = e as Error & { status?: number }
    error.value = err.message
    // 403 = 后端守卫判定这一步已经做过了（比如另一个标签页已走完向导），刷新状态让界面跟上
    if (err.status === 403) emit('done')
  } finally {
    busy.value = false
  }
}

function stepDatabase() {
  return run(async () => {
    const res = await api<{ ok: boolean; version?: string; created?: boolean }>('/setup/database', {
      method: 'POST',
      body: JSON.stringify(dbPayload()),
    })
    if (res.ok) {
      notice.value = `数据库已就绪${res.version ? ' · ' + res.version : ''}${res.created ? '（自动建库）' : ''}，连接信息已写回 setting.json`
      emit('done')
    }
  })
}

function stepAdmin() {
  return run(async () => {
    const res = await api<{ ok: boolean }>('/setup/admin', {
      method: 'POST',
      body: JSON.stringify({ username: username.value, password: password.value }),
    })
    if (res.ok) {
      notice.value = '账号创建成功，继续添加第一个节点'
      emit('done')
    }
  })
}

function stepNode() {
  return run(async () => {
    const res = await api<{ ok: boolean }>('/setup/node', {
      method: 'POST',
      body: JSON.stringify({
        id: nodeId.value, label: nodeLabel.value, url: nodeUrl.value,
        stack: nodeStack.value, location: nodeLocation.value, ws: nodeWs.value,
        apiToken: apiToken.value, wsKey: wsKey.value,
      }),
    })
    if (res.ok) {
      notice.value = '节点已保存，最后配置邮件'
      emit('done')
    }
  })
}

function stepSmtp() {
  return run(async () => {
    const res = await api<{ ok: boolean }>('/setup/smtp', {
      method: 'POST',
      body: JSON.stringify({
        enabled: smtpEnabled.value, host: smtpHost.value, port: Number(smtpPort.value),
        user: smtpUser.value, password: smtpPassword.value, from: smtpFrom.value,
        to: smtpTo.value, tls: smtpTls.value,
      }),
    })
    if (res.ok) {
      notice.value = '邮件配置已保存，全部设置完成'
      emit('done')
    }
  })
}

const steps = [
  { key: 'database', label: '数据库', icon: DatabaseIcon },
  { key: 'admin', label: '管理员', icon: UserPlusIcon },
  { key: 'node', label: '节点', icon: ServerIcon },
  { key: 'smtp', label: '邮件', icon: MailIcon },
]
const stepIndex: Record<string, number> = { database: 1, admin: 2, node: 3, smtp: 4, done: 5 }
</script>

<template>
  <div class="min-h-screen px-4 py-10 sm:py-16">
    <div class="mx-auto w-full max-w-2xl">
      <div class="mb-8 flex flex-col items-center text-center">
        <div class="mb-4 flex size-10 items-center justify-center rounded-xl bg-foreground text-background">
          <DatabaseIcon class="size-5" />
        </div>
        <h1 class="text-xl font-semibold tracking-tight">首次启动向导</h1>
        <p class="mt-1 max-w-md text-sm text-muted-foreground">{{ props.status.message }}</p>
      </div>

      <Card class="gap-0 py-0 shadow-none">
        <CardContent class="p-6 sm:p-8">
          <ol class="mb-8 grid grid-cols-2 gap-3 sm:grid-cols-4">
            <li
              v-for="(s, i) in steps"
              :key="s.key"
              class="flex items-center gap-2.5 rounded-lg border px-3 py-2.5 transition-colors"
              :class="stepIndex[props.status.step] === i + 1
                ? 'border-foreground/20 bg-muted/60'
                : 'border-transparent'"
            >
              <span
                class="flex size-6 shrink-0 items-center justify-center rounded-full text-[11px] font-medium"
                :class="stepIndex[props.status.step] > i + 1
                  ? 'bg-foreground text-background'
                  : stepIndex[props.status.step] === i + 1
                    ? 'bg-foreground text-background'
                    : 'bg-muted text-muted-foreground'"
              >
                <CheckIcon v-if="stepIndex[props.status.step] > i + 1" class="size-3.5" />
                <component :is="s.icon" v-else class="size-3.5" />
              </span>
              <div class="min-w-0">
                <div class="truncate text-xs font-medium" :class="stepIndex[props.status.step] >= i + 1 ? 'text-foreground' : 'text-muted-foreground'">{{ s.label }}</div>
              </div>
            </li>
          </ol>

          <form v-if="props.status.step === 'database'" class="space-y-5" @submit.prevent="stepDatabase">
            <div class="space-y-2">
              <Label>数据库类型</Label>
              <div class="grid grid-cols-3 gap-2">
                <button
                  v-for="t in DB_TYPES"
                  :key="t.value"
                  type="button"
                  class="rounded-lg border px-3 py-2.5 text-left transition-colors"
                  :class="dbType === t.value ? 'border-foreground/30 bg-muted/60' : 'border-input hover:bg-muted/40'"
                  @click="pickType(t.value)"
                >
                  <div class="flex items-center gap-1.5 text-sm font-medium">
                    {{ t.label }}
                    <CheckIcon v-if="dbType === t.value" class="size-3.5" />
                  </div>
                  <div class="mt-0.5 text-[11px] leading-4 text-muted-foreground">{{ t.note }}</div>
                </button>
              </div>
            </div>

            <!-- SQLite：只需要一个目录，文件自动建 -->
            <div v-if="dbType === 'sqlite'" class="space-y-2">
              <Label for="data-dir">数据目录</Label>
              <Input id="data-dir" v-model="dataDir" placeholder="./data" />
              <p class="text-xs text-muted-foreground">
                库文件会自动建在 <span class="font-mono">{{ dataDir || './data' }}/middleware-plus.db</span>，目录不存在会一并创建。
              </p>
            </div>

            <!-- MySQL / PostgreSQL：主机端口 + 账号密码 + 库名 -->
            <template v-else>
              <div class="grid grid-cols-[1fr_110px] gap-3">
                <div class="space-y-2">
                  <Label for="db-host">主机</Label>
                  <Input id="db-host" v-model="dbHost" placeholder="127.0.0.1" />
                </div>
                <div class="space-y-2">
                  <Label for="db-port">端口</Label>
                  <Input id="db-port" v-model.number="dbPort" type="number" :placeholder="dbType === 'mysql' ? '3306' : '5432'" />
                </div>
              </div>
              <div class="grid gap-3 sm:grid-cols-2">
                <div class="space-y-2">
                  <Label for="db-user">用户名</Label>
                  <Input id="db-user" v-model="dbUser" autocomplete="off" :placeholder="dbType === 'mysql' ? 'root' : 'postgres'" />
                </div>
                <div class="space-y-2">
                  <Label for="db-password">密码</Label>
                  <Input id="db-password" v-model="dbPassword" type="password" autocomplete="new-password" />
                </div>
              </div>
              <div class="grid gap-3 sm:grid-cols-2">
                <div class="space-y-2">
                  <Label for="db-name">数据库名</Label>
                  <Input id="db-name" v-model="dbName" placeholder="middleware_plus" />
                </div>
                <div v-if="dbType === 'postgres'" class="space-y-2">
                  <Label>SSL 模式</Label>
                  <Select v-model="dbSsl">
                    <SelectTrigger class="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="disable">disable（内网/本地）</SelectItem>
                      <SelectItem value="require">require（强制加密）</SelectItem>
                      <SelectItem value="verify-full">verify-full（校验证书）</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>
              <p class="text-xs text-muted-foreground">
                库不存在会自动创建（需要账号有建库权限）；已存在就直接复用，不会动已有数据。
              </p>
            </template>

            <div class="space-y-2">
              <button
                type="button"
                class="flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
                @click="advanced = !advanced"
              >
                {{ advanced ? '收起高级选项' : '高级选项：直接填连接串' }}
              </button>
              <Input
                v-if="advanced"
                v-model="dbDsn"
                class="font-mono text-xs"
                :placeholder="dbType === 'sqlite' ? '/abs/path/middleware-plus.db' : dbType === 'mysql' ? 'user:pass@tcp(host:3306)/dbname' : 'postgres://user:pass@host:5432/dbname?sslmode=disable'"
              />
            </div>

            <p
              v-if="testMsg"
              class="flex items-start gap-2 rounded-md border p-3 text-sm"
              :class="testOk ? 'border-emerald-600/30 bg-emerald-50/50 text-foreground' : 'bg-muted/40 text-muted-foreground'"
            >
              <CheckIcon v-if="testOk" class="mt-0.5 size-4 shrink-0 text-emerald-600" />
              <CircleAlertIcon v-else class="mt-0.5 size-4 shrink-0" />
              <span class="break-all">{{ testMsg }}</span>
            </p>
            <p v-if="error" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-muted-foreground">
              <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
              <span class="break-all">{{ error }}</span>
            </p>
            <p v-if="notice" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-foreground">
              <CheckIcon class="mt-0.5 size-4 shrink-0" />
              <span>{{ notice }}</span>
            </p>

            <div class="flex flex-col gap-2 sm:flex-row">
              <Button type="button" variant="outline" class="sm:w-[132px]" :disabled="testing || busy" @click="testConnection">
                {{ testing ? '测试中…' : '测试连接' }}
              </Button>
              <Button type="submit" class="flex-1" :disabled="busy || testing">
                {{ busy ? '保存中…' : '保存并继续' }}
              </Button>
            </div>
            <p class="text-center text-[11px] text-muted-foreground">
              连接信息（含密码）写回 setting.json，其余配置存在数据库里。
            </p>
          </form>

          <form v-else-if="props.status.step === 'admin'" class="space-y-5" @submit.prevent="stepAdmin">
            <div class="space-y-2">
              <Label for="admin-username">用户名</Label>
              <Input id="admin-username" v-model="username" autocomplete="username" />
            </div>
            <div class="space-y-2">
              <Label for="admin-password">密码</Label>
              <Input id="admin-password" v-model="password" type="password" autocomplete="new-password" />
            </div>

            <p v-if="error" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-muted-foreground">
              <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
              <span>{{ error }}</span>
            </p>
            <p v-if="notice" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-foreground">
              <CheckIcon class="mt-0.5 size-4 shrink-0" />
              <span>{{ notice }}</span>
            </p>
            <Button type="submit" class="w-full" :disabled="busy || !username || !password">{{ busy ? '创建中…' : '创建账号' }}</Button>
          </form>

          <form v-else-if="props.status.step === 'node'" class="space-y-5" @submit.prevent="stepNode">
            <!-- 已经连上来的 WS 节点：选中即自动填标识与 WS Key，不用手抄 token -->
            <div v-if="pendingNodes.length" class="space-y-2 rounded-lg border bg-muted/30 p-3">
              <div class="flex items-center justify-between">
                <Label class="text-[13px]">选择已连上来的 WS 节点</Label>
                <button
                  type="button"
                  class="text-xs text-muted-foreground hover:text-foreground"
                  @click="loadPending"
                >
                  {{ pendingLoading ? '刷新中…' : '刷新' }}
                </button>
              </div>
              <Select v-model="pendingId">
                <SelectTrigger class="w-full bg-background">
                  <SelectValue placeholder="选一个正在重试注册的节点" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem v-for="p in pendingNodes" :key="p.nodeId" :value="p.nodeId">
                    {{ p.nodeId }} · {{ p.version || '版本未知' }} · {{ ago(p.lastSeen) }}
                  </SelectItem>
                </SelectContent>
              </Select>
              <p class="text-xs leading-5 text-muted-foreground">
                <template v-if="picked">
                  已选中 <span class="font-mono">{{ picked.nodeId }}</span>，标识与 WS Key 都取自注册报文；保存后节点下一次重试（约 30 秒内）即可上线。
                </template>
                <template v-else>
                  这些节点已经连上中间件但还没登记，选中它就不用再手抄 token。
                </template>
              </p>
            </div>
            <p v-else class="rounded-lg border border-dashed p-3 text-xs leading-5 text-muted-foreground">
              也可以先让节点连上来：节点侧把 WS 地址指向 <span class="font-mono">ws://本机:8092/ws</span>，它会每 30 秒重试注册，
              连上后这里就会出现可选。不想等就直接在下面手填。
            </p>

            <div class="grid gap-4 sm:grid-cols-2">
              <div class="space-y-2">
                <Label for="node-id">节点 ID</Label>
                <Input
                  id="node-id"
                  v-model="nodeId"
                  placeholder="如 cn-jiangsu"
                  :readonly="!!picked"
                  :class="picked ? 'bg-muted/60 text-muted-foreground' : ''"
                />
              </div>
              <div class="space-y-2">
                <Label for="node-label">节点名称</Label>
                <Input id="node-label" v-model="nodeLabel" placeholder="如 中国 江苏 移动" />
              </div>
            </div>
            <div class="space-y-2">
              <Label for="node-url">节点地址{{ nodeWs ? '（纯 WS 可留空）' : '' }}</Label>
              <Input
                id="node-url"
                v-model="nodeUrl"
                :placeholder="nodeWs ? '纯 WS 节点可留空' : 'https://node.example.com/'"
              />
            </div>
            <div class="space-y-2">
              <Label>协议栈</Label>
              <Select v-model="nodeStack">
                <SelectTrigger class="w-full">
                  <SelectValue placeholder="选择协议栈" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="DualStack">DualStack</SelectItem>
                  <SelectItem value="IPv4">IPv4</SelectItem>
                  <SelectItem value="IPv6">IPv6</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <label class="flex items-start gap-2 text-sm text-muted-foreground">
              <input v-model="nodeLocation" type="checkbox" class="mt-0.5 size-4 rounded border-input accent-foreground" />
              <span>
                同时承接 IP 归属地查询
                <span class="mt-1 block text-xs">可选能力，和拨测并存；开启后该节点也进 location / asn 查询池。</span>
              </span>
            </label>
            <label class="flex items-start gap-2 text-sm text-muted-foreground">
              <input v-model="nodeWs" type="checkbox" class="mt-0.5 size-4 rounded border-input accent-foreground" />
              <span>
                该节点走 WebSocket 通道
                <span class="mt-1 block text-xs">勾选后节点地址可留空，转发与拨测都走 WS；WS 端口需大于 0 才生效。</span>
              </span>
            </label>
            <div class="grid gap-4 sm:grid-cols-2">
              <div class="space-y-2">
                <Label for="api-token">API Token（可选）</Label>
                <Input id="api-token" v-model="apiToken" />
              </div>
              <div class="space-y-2">
                <Label for="ws-key">WS Key{{ picked ? '（取自注册报文）' : '（可选）' }}</Label>
                <Input
                  id="ws-key"
                  v-model="wsKey"
                  :readonly="!!picked"
                  :class="picked ? 'bg-muted/60 font-mono text-xs text-muted-foreground' : ''"
                />
              </div>
            </div>

            <p v-if="error" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-muted-foreground">
              <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
              <span>{{ error }}</span>
            </p>
            <p v-if="notice" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-foreground">
              <CheckIcon class="mt-0.5 size-4 shrink-0" />
              <span>{{ notice }}</span>
            </p>
            <Button type="submit" class="w-full" :disabled="busy || !nodeId || (!nodeWs && !nodeUrl)">
              {{ busy ? '保存中…' : '保存节点' }}
            </Button>
          </form>

          <form v-else-if="props.status.step === 'smtp'" class="space-y-5" @submit.prevent="stepSmtp">
            <label class="flex items-center gap-2 text-sm text-muted-foreground">
              <input v-model="smtpEnabled" type="checkbox" class="size-4 rounded border-input accent-foreground" />
              启用邮件发送
            </label>
            <div class="grid gap-4 sm:grid-cols-2">
              <div class="space-y-2">
                <Label for="smtp-host">SMTP 服务器</Label>
                <Input id="smtp-host" v-model="smtpHost" placeholder="smtp.example.com" />
              </div>
              <div class="space-y-2">
                <Label for="smtp-port">端口</Label>
                <Input id="smtp-port" v-model.number="smtpPort" type="number" placeholder="587" />
              </div>
            </div>
            <div class="space-y-2">
              <Label>加密方式</Label>
              <Select v-model="smtpTls">
                <SelectTrigger class="w-full">
                  <SelectValue placeholder="选择加密方式" />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">none（不加密）</SelectItem>
                  <SelectItem value="starttls">STARTTLS</SelectItem>
                  <SelectItem value="ssl">SSL/TLS</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div class="grid gap-4 sm:grid-cols-2">
              <div class="space-y-2">
                <Label for="smtp-user">用户名</Label>
                <Input id="smtp-user" v-model="smtpUser" />
              </div>
              <div class="space-y-2">
                <Label for="smtp-password">密码</Label>
                <Input id="smtp-password" v-model="smtpPassword" type="password" />
              </div>
            </div>
            <div class="grid gap-4 sm:grid-cols-2">
              <div class="space-y-2">
                <Label for="smtp-from">发件人地址</Label>
                <Input id="smtp-from" v-model="smtpFrom" placeholder="noreply@example.com" />
              </div>
              <div class="space-y-2">
                <Label for="smtp-to">默认收件人</Label>
                <Input id="smtp-to" v-model="smtpTo" placeholder="admin@example.com" />
              </div>
            </div>
            <p class="text-xs text-muted-foreground">不启用邮件的话，服务器地址留空直接保存即可。</p>

            <p v-if="error" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-muted-foreground">
              <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
              <span>{{ error }}</span>
            </p>
            <p v-if="notice" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-foreground">
              <CheckIcon class="mt-0.5 size-4 shrink-0" />
              <span>{{ notice }}</span>
            </p>
            <Button type="submit" class="w-full" :disabled="busy">{{ busy ? '保存中…' : '保存并完成' }}</Button>
          </form>

          <div v-else class="space-y-5">
            <p class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-foreground">
              <CheckIcon class="mt-0.5 size-4 shrink-0" />
              <span>数据库、账号、节点、邮件配置都已就绪，可以登录管理后台了。</span>
            </p>
            <Button class="w-full" @click="emit('done')">去登录</Button>
          </div>
        </CardContent>
      </Card>
    </div>
  </div>
</template>
