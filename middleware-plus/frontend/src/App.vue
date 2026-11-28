<script setup lang="ts">
import { onBeforeUnmount, onMounted, provide, ref } from 'vue'
import { useRouter } from 'vue-router'
import { CircleAlertIcon } from '@lucide/vue'
import { api, TOKEN_KEY } from './api'
import { CURRENT_USER } from './session'
import { useStats } from './useStats'
import AppShell from './AppShell.vue'
import AppLogo from './components/AppLogo.vue'
import Setup from './Setup.vue'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'

type SetupStatus = {
  needed: boolean
  step: string
  dbType: string
  hasAdmin: boolean
  hasNode: boolean
  hasSmtp: boolean
  hasConfig: boolean
  message: string
}

const router = useRouter()
const stats = useStats()

const loading = ref(true)
const setupStatus = ref<SetupStatus | null>(null)
const initError = ref('')

const username = ref('')
const password = ref('')
const currentUser = ref('')
const error = ref('')
const busy = ref(false)

provide(CURRENT_USER, currentUser)

onMounted(async () => {
  try {
    setupStatus.value = await api<SetupStatus>('/setup/status')
    if (!setupStatus.value.needed && localStorage.getItem(TOKEN_KEY)) {
      await loadMe()
    }
  } catch (e) {
    initError.value = (e as Error).message
  } finally {
    loading.value = false
  }
})

onBeforeUnmount(() => stats.stop())

async function refreshSetup() {
  try {
    setupStatus.value = await api<SetupStatus>('/setup/status')
  } catch (e) {
    error.value = (e as Error).message
  }
}

async function login() {
  error.value = ''
  busy.value = true
  try {
    const data = await api<{ token: string; username: string }>('/admin/login', {
      method: 'POST',
      body: JSON.stringify({ username: username.value, password: password.value }),
    })
    localStorage.setItem(TOKEN_KEY, data.token)
    password.value = ''
    await loadMe()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}

async function loadMe() {
  try {
    const me = await api<{ username: string }>('/admin/me')
    currentUser.value = me.username
    stats.start()
    if (router.currentRoute.value.path === '/') void router.replace('/dashboard')
  } catch {
    logout()
  }
}

function logout() {
  stats.stop()
  currentUser.value = ''
  localStorage.removeItem(TOKEN_KEY)
}
</script>

<template>
  <div v-if="loading" class="mx-auto flex min-h-screen w-full max-w-sm flex-col justify-center gap-3 px-4">
    <Skeleton class="h-5 w-28" />
    <Skeleton class="h-9 w-full" />
    <Skeleton class="h-9 w-full" />
    <Skeleton class="h-9 w-24" />
  </div>

  <div v-else-if="initError" class="grid min-h-screen place-items-center px-4">
    <Card class="w-full max-w-sm gap-0 py-0 shadow-none">
      <CardHeader class="space-y-1 px-6 pt-6">
        <CardTitle class="text-base">无法连接后端</CardTitle>
        <CardDescription>请确认中间件服务已启动，然后刷新页面。</CardDescription>
      </CardHeader>
      <CardContent class="px-6 pb-6 pt-4">
        <div class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-muted-foreground">
          <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
          <span class="break-all">{{ initError }}</span>
        </div>
      </CardContent>
    </Card>
  </div>

  <Setup v-else-if="setupStatus?.needed" :status="setupStatus" @done="refreshSetup" />

  <div v-else-if="!currentUser" class="grid min-h-screen place-items-center px-4 py-12">
    <div class="w-full max-w-sm">
      <div class="mb-8 flex flex-col items-center text-center">
        <div class="mb-4 text-foreground">
          <AppLogo class="size-10" />
        </div>
        <h1 class="text-xl font-semibold tracking-tight">登录 Middleware Plus</h1>
        <p class="mt-1 text-sm text-muted-foreground">使用管理员账号继续</p>
      </div>

      <Card class="gap-0 py-0 shadow-none">
        <CardContent class="p-6">
          <form class="space-y-4" @submit.prevent="login">
            <div class="space-y-2">
              <Label for="login-username">用户名</Label>
              <Input id="login-username" v-model="username" autocomplete="username" required />
            </div>
            <div class="space-y-2">
              <Label for="login-password">密码</Label>
              <Input id="login-password" v-model="password" type="password" autocomplete="current-password" required />
            </div>
            <p v-if="error" class="flex items-start gap-2 rounded-md border bg-muted/40 p-3 text-sm text-muted-foreground">
              <CircleAlertIcon class="mt-0.5 size-4 shrink-0" />
              <span>{{ error }}</span>
            </p>
            <Button type="submit" class="w-full" :disabled="busy">{{ busy ? '登录中…' : '登录' }}</Button>
          </form>
        </CardContent>
      </Card>

      <p class="mt-6 text-center text-xs text-muted-foreground">IP 查询中间件控制台</p>
    </div>
  </div>

  <AppShell v-else :user="currentUser" @logout="logout">
    <RouterView v-slot="{ Component, route }">
      <!-- 用 CSS 动画换页：不依赖 Vue Transition 的 rAF 调度，后台标签页切换也不会卡住 -->
      <div :key="route.path" class="page-in">
        <component :is="Component" />
      </div>
    </RouterView>
  </AppShell>
</template>
