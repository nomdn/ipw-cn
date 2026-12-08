<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { LogOutIcon, MenuIcon, XIcon } from '@lucide/vue'
import { NAV, navByPath } from './nav'
import AppLogo from './components/AppLogo.vue'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'

defineProps<{ user: string }>()
const emit = defineEmits<{ (e: 'logout'): void }>()

const route = useRoute()
const current = computed(() => navByPath(route.path))

// 手机上两级侧栏合成一个抽屉：切路由自动收起，打开时锁页面滚动、Esc 可关。
const navOpen = ref(false)
watch(() => route.path, () => { navOpen.value = false })

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') navOpen.value = false
}
watch(navOpen, (open) => {
  document.body.style.overflow = open ? 'hidden' : ''
})
onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  document.body.style.overflow = ''
})
</script>

<template>
  <div class="flex min-h-screen flex-col bg-background md:flex-row">
    <!-- 手机顶栏：桌面两级侧栏折叠成一个抽屉入口 -->
    <header class="sticky top-0 z-40 flex h-14 shrink-0 items-center gap-2 border-b bg-background/95 px-3 backdrop-blur md:hidden">
      <button
        class="grid size-9 place-items-center rounded-[8px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
        aria-label="打开导航"
        @click="navOpen = true"
      >
        <MenuIcon class="size-5" />
      </button>
      <AppLogo class="size-[22px] text-foreground" />
      <span class="ml-1 truncate text-sm font-medium">{{ current.label }}</span>

      <DropdownMenu>
        <DropdownMenuTrigger as-child>
          <button
            class="ml-auto grid size-9 place-items-center rounded-full bg-muted text-xs font-medium text-foreground"
            :title="user"
          >
            {{ user.charAt(0).toUpperCase() }}
          </button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" class="w-48">
          <DropdownMenuLabel class="text-xs text-muted-foreground">{{ user }}</DropdownMenuLabel>
          <DropdownMenuSeparator />
          <DropdownMenuItem @select="emit('logout')">
            <LogOutIcon class="size-4" />
            退出登录
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </header>

    <!-- 手机抽屉 -->
    <div v-if="navOpen" class="fixed inset-0 z-50 md:hidden">
      <div class="absolute inset-0 bg-foreground/20" @click="navOpen = false" />
      <aside class="absolute inset-y-0 left-0 flex w-[264px] max-w-[86vw] flex-col border-r bg-background shadow-xl">
        <div class="flex h-14 shrink-0 items-center gap-2 border-b px-3">
          <AppLogo class="size-[22px] text-foreground" />
          <span class="text-sm font-medium">Middleware Plus</span>
          <button
            class="ml-auto grid size-9 place-items-center rounded-[8px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            aria-label="关闭导航"
            @click="navOpen = false"
          >
            <XIcon class="size-4" />
          </button>
        </div>

        <nav class="flex-1 overflow-y-auto px-2 py-3">
          <template v-for="item in NAV" :key="item.key">
            <RouterLink
              v-if="!item.groups"
              :to="item.path"
              class="mb-1 flex h-10 items-center gap-2.5 rounded-[8px] px-2.5 text-sm transition-colors"
              :class="current.key === item.key ? 'bg-muted font-medium text-foreground' : 'text-foreground/80 hover:bg-muted/60'"
            >
              <component :is="item.icon" class="size-4" />
              {{ item.label }}
            </RouterLink>

            <template v-else>
              <div class="mb-1 mt-3 flex items-center gap-2 px-2.5 text-xs text-muted-foreground">
                <component :is="item.icon" class="size-3.5" />
                {{ item.label }}
              </div>
              <template v-for="(group, gi) in item.groups" :key="gi">
                <div v-if="group.title" class="mb-1 px-2.5 text-[11px] text-muted-foreground">{{ group.title }}</div>
                <RouterLink
                  v-for="link in group.items"
                  :key="link.key"
                  :to="link.path"
                  class="mb-1 flex h-10 items-center rounded-[8px] px-2.5 text-sm transition-colors"
                  :class="route.path === link.path ? 'bg-muted font-medium text-foreground' : 'text-foreground/80 hover:bg-muted/60'"
                >
                  {{ link.label }}
                </RouterLink>
              </template>
            </template>
          </template>
        </nav>

        <div class="flex shrink-0 items-center gap-2 border-t px-3 py-3">
          <span class="grid size-8 place-items-center rounded-full bg-muted text-xs font-medium">{{ user.charAt(0).toUpperCase() }}</span>
          <span class="min-w-0 flex-1 truncate text-xs text-muted-foreground">{{ user }}</span>
          <button
            class="grid size-8 place-items-center rounded-[8px] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
            title="退出登录"
            @click="emit('logout')"
          >
            <LogOutIcon class="size-4" />
          </button>
        </div>
      </aside>
    </div>

    <!-- 一级导轨：只放产品域，74px，不含任何文字导航以外的内容 -->
    <aside class="sticky top-0 z-30 hidden h-screen w-[74px] shrink-0 flex-col border-r bg-background md:flex">
      <div class="flex h-[65px] shrink-0 items-center justify-center">
        <AppLogo class="size-[32px] text-foreground" />
      </div>

      <nav class="flex-1 space-y-[2px] overflow-y-auto">
        <RouterLink
          v-for="item in NAV"
          :key="item.key"
          :to="item.path"
          class="flex h-16 flex-col items-center justify-center gap-1.5 transition-colors"
          :class="current.key === item.key ? 'bg-muted text-foreground' : 'text-muted-foreground hover:bg-muted/50'"
        >
          <component :is="item.icon" class="size-5" />
          <span class="text-[10px] leading-none">{{ item.label }}</span>
        </RouterLink>
      </nav>

      <div class="flex shrink-0 justify-center pb-[14px]">
        <DropdownMenu>
          <DropdownMenuTrigger as-child>
            <button
              class="flex size-[50px] items-center justify-center rounded-[12px] bg-muted text-sm font-medium text-foreground transition-colors hover:bg-muted/70"
              :title="user"
            >
              {{ user.charAt(0).toUpperCase() }}
            </button>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="right" align="end" class="w-48">
            <DropdownMenuLabel class="text-xs text-muted-foreground">已登录管理员</DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuItem @select="emit('logout')">
              <LogOutIcon class="size-4" />
              退出登录
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </aside>

    <!-- 二级栏：只在当前产品域有子资源时出现，182px -->
    <aside v-if="current.groups" class="sticky top-0 hidden h-screen w-[182px] shrink-0 overflow-y-auto border-r bg-background pt-[56px] md:block">
      <div class="px-4 pb-5">
        <div class="text-[22px] font-medium leading-[35px] tracking-tight">{{ current.label }}</div>
      </div>

      <div v-for="(g, gi) in current.groups" :key="gi" class="px-[10px] pb-5">
        <div v-if="g.title" class="px-[10px] pb-1.5 text-xs text-muted-foreground">{{ g.title }}</div>
        <RouterLink
          v-for="link in g.items"
          :key="link.key"
          :to="link.path"
          class="mb-1.5 flex h-9 items-center rounded-[8px] px-[10px] text-xs transition-colors"
          :class="route.path === link.path ? 'bg-muted font-medium text-foreground' : 'text-foreground/80 hover:bg-muted/60'"
        >
          {{ link.label }}
        </RouterLink>
      </div>
    </aside>

    <main class="min-w-0 flex-1">
      <slot />
    </main>
  </div>
</template>
