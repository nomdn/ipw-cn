<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(defineProps<{
  values: number[]
  width?: number
  height?: number
}>(), {
  width: 96,
  height: 28,
})

const bars = computed(() => {
  const values = props.values.length ? props.values : [0]
  const max = Math.max(...values) || 1
  const gap = 2
  const barWidth = (props.width - gap * (values.length - 1)) / values.length
  return values.map((v, i) => ({
    x: i * (barWidth + gap),
    y: props.height - Math.max((v / max) * (props.height - 2), 2),
    width: Math.max(barWidth, 1),
    height: Math.max((v / max) * (props.height - 2), 2),
    opacity: i === values.length - 1 ? 1 : 0.35,
  }))
})
</script>

<template>
  <svg
    :viewBox="`0 0 ${width} ${height}`"
    preserveAspectRatio="none"
    class="h-7 w-24 text-chart-1"
    role="img"
    aria-label="迷你趋势图"
  >
    <rect
      v-for="(b, i) in bars"
      :key="i"
      :x="b.x"
      :y="b.y"
      :width="b.width"
      :height="b.height"
      rx="1"
      fill="currentColor"
      :opacity="b.opacity"
    />
  </svg>
</template>
