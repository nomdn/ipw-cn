<script setup lang="ts">
// 数值过渡：WS 每 3 秒推一次新数字，直接替换会跳，这里用缓动把上一次显示值滚到新值。
import { computed, onBeforeUnmount, ref, watch } from 'vue'

const props = withDefaults(
  defineProps<{
    value: number | null
    decimals?: number
    suffix?: string
    prefix?: string
    group?: boolean
    duration?: number
  }>(),
  { decimals: 0, suffix: '', prefix: '', group: true, duration: 700 },
)

const display = ref(0)
let raf = 0
let from = 0
let target = 0
let startedAt = 0

const reduced = () => typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches

const easeOutCubic = (t: number) => 1 - Math.pow(1 - t, 3)

function run() {
  if (raf) cancelAnimationFrame(raf)
  raf = 0
  target = props.value ?? 0
  from = display.value
  startedAt = 0
  if (Math.abs(target - from) < 0.001) {
    display.value = target
    return
  }
  // 标签页在后台时 rAF 会被浏览器暂停，数字会卡在旧值，这种情况直接跳到结果
  if (typeof document !== 'undefined' && document.hidden) {
    display.value = target
    return
  }
  // 系统开了「减少动画」就只做一次很短的滚动，不做长时间计数
  const dur = reduced() ? 220 : props.duration
  const tick = (now: number) => {
    if (!startedAt) startedAt = now
    const t = Math.min((now - startedAt) / dur, 1)
    display.value = from + (target - from) * easeOutCubic(t)
    if (t < 1) raf = requestAnimationFrame(tick)
    else raf = 0
  }
  raf = requestAnimationFrame(tick)
}

watch(() => props.value, run, { immediate: true })
onBeforeUnmount(() => {
  if (raf) cancelAnimationFrame(raf)
})

const text = computed(() => {
  if (props.value === null) return '—'
  const [int, dec] = display.value.toFixed(props.decimals).split('.')
  const head = props.group ? int.replace(/\B(?=(\d{3})+(?!\d))/g, ',') : int
  return `${props.prefix}${head}${dec ? `.${dec}` : ''}${props.suffix}`
})
</script>

<template>
  <span class="tabular-nums">{{ text }}</span>
</template>
