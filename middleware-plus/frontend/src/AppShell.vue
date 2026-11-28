<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { LogOutIcon } from '@lucide/vue'
import { NAV, navByPath } from './nav'
import AppLogo from './components/AppLogo.vue'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'

defineProps<{ user: string }>()
const emit = defineEmits<{ (e: 'logout'): void }>()

const route = useRoute()
const current = computed(() => navByPath(route.path))
</script>

<template>
  <div class="flex min-h-screen bg-background">
    <!-- 一级导轨：只放产品域，74px，不含任何文字导航以外的内容 -->
    <aside class="sticky top-0 z-30 flex h-screen w-[74px] shrink-0 flex-col border-r bg-background">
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
    <aside v-if="current.groups" class="sticky top-0 h-screen w-[182px] shrink-0 overflow-y-auto border-r bg-background pt-[56px]">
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
