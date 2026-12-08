<script setup lang="ts">
import { computed, inject, onMounted, ref } from 'vue'
import { CircleAlertIcon, DownloadIcon, PlusIcon, RefreshCwIcon, Trash2Icon } from '@lucide/vue'
import { api } from '../api'
import { CURRENT_USER } from '../session'
import { useStats } from '../useStats'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableEmpty } from '@/components/ui/table'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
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

type SetupStatus = {
  needed: boolean
  step: string
  dbType: string
  hasAdmin: boolean
  hasNode: boolean
  hasSmtp: boolean
  hasConfig: boolean
}

const props = defineProps<{ mode: 'admins' | 'instance' }>()
const currentUser = inject(CURRENT_USER, ref(''))

const { nodes } = useStats()

const users = ref<{ username: string; createdAt: number }[]>([])
const status = ref<SetupStatus | null>(null)
const error = ref('')
const addOpen = ref(false)
const newUsername = ref('')
const newPassword = ref('')
const addError = ref('')
const addBusy = ref(false)

const title = computed(() => (props.mode === 'admins' ? `${users.value.length} 个管理员` : '实例'))

onMounted(async () => {
  try {
    const [u, s] = await Promise.all([
      api<{ users: { username: string; createdAt: number }[] }>('/admin/users'),
      api<SetupStatus>('/setup/status'),
    ])
    users.value = u.users
    status.value = s
  } catch (e) {
    error.value = (e as Error).message
  }
  if (props.mode === 'instance') void loadOTAConfig()
})

function openAdd() {
  newUsername.value = ''
  newPassword.value = ''
  addError.value = ''
  addOpen.value = true
}

async function submitAdd() {
  addError.value = ''
  addBusy.value = true
  try {
    await api('/admin/users', { method: 'POST', body: JSON.stringify({ username: newUsername.value, password: newPassword.value }) })
    addOpen.value = false
    users.value = (await api<{ users: { username: string; createdAt: number }[] }>('/admin/users')).users
  } catch (e) {
    addError.value = (e as Error).message
  } finally {
    addBusy.value = false
  }
}

async function removeUser(name: string) {
  error.value = ''
  try {
    await api(`/admin/users/${encodeURIComponent(name)}`, { method: 'DELETE' })
    users.value = (await api<{ users: { username: string; createdAt: number }[] }>('/admin/users')).users
  } catch (e) {
    error.value = (e as Error).message
  }
}

const instanceRows = computed(() => [
  { label: '数据库', value: status.value?.dbType || '—' },
  { label: '节点', value: `${nodes.value.length} 个` },
  { label: '管理员', value: `${users.value.length} 个` },
  { label: '邮件通知', value: status.value?.hasSmtp ? '已配置' : '未配置' },
  { label: '首次配置', value: status.value && !status.value.needed ? '已完成' : '未完成' },
])

/* ---------------- 控制台自更新 ---------------- */

type OTAStatus = {
  currentVersion: string
  latestVersion: string
  hasUpdate: boolean
  majorBlocked: boolean
  assetAvailable: boolean
  enabled: boolean
  updating: boolean
  lastCheckAt: number
}

const ota = ref<OTAStatus | null>(null)
const otaConfig = ref<{ enabled: boolean; currentVersion: string; ghProxyConfigured: boolean } | null>(null)
const otaBusy = ref(false)
const otaError = ref('')
const otaNotice = ref('')

// 首屏只拉本地配置（不查外网），秒开；版本对比要点「检查更新」才请求 GitHub。
async function loadOTAConfig() {
  try {
    otaConfig.value = await api('/admin/self-ota/config')
  } catch {
    // 配置读取失败不影响设置页其他内容
  }
}

async function checkOTA() {
  otaBusy.value = true
  otaError.value = ''
  try {
    ota.value = await api<OTAStatus>('/admin/self-ota/status')
  } catch (e) {
    otaError.value = (e as Error).message
  } finally {
    otaBusy.value = false
  }
}

async function triggerOTA() {
  otaBusy.value = true
  otaError.value = ''
  otaNotice.value = ''
  try {
    const r = await api<{ ok: boolean; message: string }>('/admin/self-ota/update', { method: 'POST' })
    otaNotice.value = r.message || '已开始更新，控制台将短暂重启，请稍后刷新'
    // 进程重启会打断连接；轮询等它回来后自动刷新页面，拉到新版本
    void waitForRestart()
  } catch (e) {
    otaError.value = (e as Error).message
    otaBusy.value = false
  }
}

async function waitForRestart() {
  // 最多等 3 分钟（下载+预检+交接），每 3 秒探一次不带 JWT 的公开接口。
  const deadline = Date.now() + 3 * 60 * 1000
  await new Promise((r) => setTimeout(r, 3000)) // 先给替换/重启留出时间
  while (Date.now() < deadline) {
    try {
      const resp = await fetch('/setup/status', { cache: 'no-store' })
      if (resp.ok) {
        // 回到登录页说明 JWT 失效（重启换了密钥），否则刷新拿新版本
        window.location.reload()
        return
      }
    } catch {
      // 服务还没起来，继续等
    }
    await new Promise((r) => setTimeout(r, 3000))
  }
  otaNotice.value = '更新已下发，但等待超时；请手动刷新页面确认版本'
  otaBusy.value = false
}
</script>

<template>
  <div class="mx-auto max-w-[1200px] px-4 py-5 pb-14 sm:px-[30px]">
    <header class="rise-in flex flex-wrap items-center justify-between gap-4">
      <h1 class="text-[24px] font-medium leading-9 tracking-tight sm:text-[32px] sm:leading-10">{{ title }}</h1>
      <Button v-if="props.mode === 'admins'" size="sm" class="h-8 gap-1.5" @click="openAdd">
        <PlusIcon class="size-4" />
        新增管理员
      </Button>
    </header>

    <p v-if="error" class="mt-4 flex items-start gap-2 rounded-[10px] border p-3 text-sm text-muted-foreground">
      <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
      <span>{{ error }}</span>
    </p>

    <!-- 管理员：表格 -->
    <div v-if="props.mode === 'admins'" class="rise-in mt-5 overflow-hidden rounded-[10px] border bg-card" style="animation-delay: 50ms">
      <Table>
        <TableHeader>
          <TableRow class="hover:bg-transparent">
            <TableHead class="h-[50px] bg-muted/40 px-6 text-xs font-medium text-muted-foreground">用户名</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">角色</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-5 text-xs font-medium text-muted-foreground">创建时间</TableHead>
            <TableHead class="h-[50px] bg-muted/40 px-6 text-right text-xs font-medium text-muted-foreground">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow v-for="u in users" :key="u.username">
            <TableCell class="px-6 py-3">
              <div class="flex items-center gap-3">
                <Avatar class="size-7">
                  <AvatarFallback class="text-[11px] font-medium">{{ u.username.charAt(0).toUpperCase() }}</AvatarFallback>
                </Avatar>
                <span class="text-sm font-medium">{{ u.username }}</span>
              </div>
            </TableCell>
            <TableCell class="px-5 py-3 text-xs text-muted-foreground">管理员</TableCell>
            <TableCell class="px-5 py-3 text-xs text-muted-foreground">{{ new Date(u.createdAt).toLocaleString('zh-CN') }}</TableCell>
            <TableCell class="px-6 py-3">
              <div class="flex justify-end">
                <AlertDialog>
                  <AlertDialogTrigger as-child>
                    <Button variant="ghost" size="icon-sm" :disabled="u.username === currentUser">
                      <Trash2Icon class="size-4" />
                      <span class="sr-only">删除 {{ u.username }}</span>
                    </Button>
                  </AlertDialogTrigger>
                  <AlertDialogContent>
                    <AlertDialogHeader>
                      <AlertDialogTitle>删除账号</AlertDialogTitle>
                      <AlertDialogDescription>
                        确定删除 {{ u.username }}？该账号将立即失去后台访问权限，此操作不可撤销。
                      </AlertDialogDescription>
                    </AlertDialogHeader>
                    <AlertDialogFooter>
                      <AlertDialogCancel>取消</AlertDialogCancel>
                      <AlertDialogAction @click="removeUser(u.username)">删除</AlertDialogAction>
                    </AlertDialogFooter>
                  </AlertDialogContent>
                </AlertDialog>
              </div>
            </TableCell>
          </TableRow>
          <TableEmpty v-if="!users.length" :colspan="4">暂无账号</TableEmpty>
        </TableBody>
      </Table>
    </div>

    <!-- 实例：一卡多行，左标签右值 -->
    <div v-else class="rise-in mt-5 rounded-[10px] border bg-card" style="animation-delay: 50ms">
      <div
        v-for="(row, i) in instanceRows"
        :key="row.label"
        class="flex items-center justify-between gap-6 px-4 py-4 sm:px-[30px]"
        :class="i > 0 ? 'border-t' : ''"
      >
        <span class="text-sm">{{ row.label }}</span>
        <span class="text-sm text-muted-foreground">{{ row.value }}</span>
      </div>
    </div>

    <!-- 控制台自更新：当前版本 / 最新版本 / 检查与立即更新 -->
    <div class="rise-in mt-5 rounded-[10px] border bg-card" style="animation-delay: 100ms">
      <div class="flex flex-wrap items-center justify-between gap-3 border-b px-4 py-4 sm:px-[30px]">
        <div>
          <h2 class="text-base font-medium">控制台自更新</h2>
          <p class="mt-0.5 text-xs text-muted-foreground">从 GitHub Release 下载与当前平台匹配的版本，校验后替换自身并重启。</p>
        </div>
        <div class="flex items-center gap-2">
          <Button variant="outline" size="sm" class="h-8 gap-1.5" :disabled="otaBusy" @click="checkOTA">
            <RefreshCwIcon class="size-3.5" :class="otaBusy && !otaNotice ? 'animate-spin' : ''" />
            检查更新
          </Button>
          <AlertDialog v-if="ota?.hasUpdate && !ota.majorBlocked && ota.assetAvailable && ota.enabled">
            <AlertDialogTrigger as-child>
              <Button size="sm" class="h-8 gap-1.5" :disabled="otaBusy">
                <DownloadIcon class="size-3.5" />
                立即更新
              </Button>
            </AlertDialogTrigger>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>更新控制台</AlertDialogTitle>
                <AlertDialogDescription>
                  将把控制台从 {{ ota.currentVersion || '当前版本' }} 更新到 {{ ota.latestVersion }}。下载、预检、替换后控制台会重启，页面将短暂断开并自动刷新。此过程中请勿关闭页面。
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>取消</AlertDialogCancel>
                <AlertDialogAction @click="triggerOTA">确认更新</AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </div>
      </div>

      <div class="grid gap-x-6 gap-y-3 px-4 py-4 sm:grid-cols-2 sm:px-[30px]">
        <div class="flex items-center justify-between gap-4">
          <span class="text-sm text-muted-foreground">当前版本</span>
          <span class="font-mono text-sm">{{ ota?.currentVersion || otaConfig?.currentVersion || '本地构建' }}</span>
        </div>
        <div class="flex items-center justify-between gap-4">
          <span class="text-sm text-muted-foreground">最新版本</span>
          <span class="font-mono text-sm">{{ ota?.latestVersion || '—' }}</span>
        </div>
        <div class="flex items-center justify-between gap-4">
          <span class="text-sm text-muted-foreground">自动更新开关</span>
          <span class="text-sm" :class="ota?.enabled || otaConfig?.enabled ? 'text-foreground' : 'text-muted-foreground'">
            {{ ota?.enabled || otaConfig?.enabled ? '已开启' : '未开启' }}
          </span>
        </div>
        <div class="flex items-center justify-between gap-4">
          <span class="text-sm text-muted-foreground">上次检查</span>
          <span class="text-sm text-muted-foreground">{{ ota?.lastCheckAt ? new Date(ota.lastCheckAt).toLocaleString('zh-CN') : '—' }}</span>
        </div>
      </div>

      <p v-if="!ota?.enabled && !otaConfig?.enabled" class="mx-[30px] mb-4 flex items-start gap-1.5 rounded-[8px] border border-dashed px-3 py-2 text-[11px] leading-5 text-muted-foreground">
        <CircleAlertIcon class="mt-0.5 size-3.5 shrink-0" />
        自更新未启用：在 setting.json 设置 <span class="font-mono">ota: true</span>（或环境变量 <span class="font-mono">OTA=true</span>）并重启控制台后，才能更新自身。
      </p>
      <p v-else-if="ota?.majorBlocked" class="mx-[30px] mb-4 flex items-start gap-1.5 rounded-[8px] border border-dashed px-3 py-2 text-[11px] leading-5 text-muted-foreground">
        <CircleAlertIcon class="mt-0.5 size-3.5 shrink-0" />
        最新版本跨了大版本（{{ ota.currentVersion || '当前' }} → {{ ota.latestVersion }}），可能含破坏性变更，请人工升级。
      </p>
      <p v-else-if="ota && !ota.hasUpdate" class="mx-[30px] mb-4 flex items-start gap-1.5 rounded-[8px] border border-dashed px-3 py-2 text-[11px] leading-5 text-muted-foreground">
        <CircleAlertIcon class="mt-0.5 size-3.5 shrink-0" />
        已是最新版本。
      </p>
      <p v-if="otaError" class="mx-[30px] mb-4 flex items-start gap-1.5 text-xs text-destructive">
        <CircleAlertIcon class="mt-0.5 size-3.5 shrink-0" />
        {{ otaError }}
      </p>
      <p v-if="otaNotice" class="mx-[30px] mb-4 flex items-start gap-1.5 text-xs text-muted-foreground">
        <CircleAlertIcon class="mt-0.5 size-3.5 shrink-0" />
        {{ otaNotice }}
      </p>
    </div>

    <Dialog v-model:open="addOpen">
      <DialogContent class="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>新增管理员</DialogTitle>
          <DialogDescription>新账号创建后可以立即登录后台。</DialogDescription>
        </DialogHeader>
        <form class="space-y-4" @submit.prevent="submitAdd">
          <div class="space-y-2">
            <Label for="new-username">用户名</Label>
            <Input id="new-username" v-model="newUsername" autocomplete="off" required />
          </div>
          <div class="space-y-2">
            <Label for="new-password">密码</Label>
            <Input id="new-password" v-model="newPassword" type="password" autocomplete="new-password" required />
          </div>
          <p v-if="addError" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-muted-foreground">
            <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
            <span>{{ addError }}</span>
          </p>
          <DialogFooter>
            <Button type="button" variant="outline" @click="addOpen = false">取消</Button>
            <Button type="submit" :disabled="addBusy || !newUsername || !newPassword">{{ addBusy ? '创建中…' : '创建账号' }}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  </div>
</template>
