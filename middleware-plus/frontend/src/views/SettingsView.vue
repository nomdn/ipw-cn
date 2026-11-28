<script setup lang="ts">
import { computed, inject, onMounted, ref } from 'vue'
import { CircleAlertIcon, PlusIcon, Trash2Icon } from '@lucide/vue'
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
</script>

<template>
  <div class="mx-auto max-w-[1200px] px-[30px] py-5 pb-14">
    <header class="rise-in flex flex-wrap items-center justify-between gap-4">
      <h1 class="text-[32px] font-medium leading-10 tracking-tight">{{ title }}</h1>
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
        class="flex items-center justify-between gap-6 px-[30px] py-4"
        :class="i > 0 ? 'border-t' : ''"
      >
        <span class="text-sm">{{ row.label }}</span>
        <span class="text-sm text-muted-foreground">{{ row.value }}</span>
      </div>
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
