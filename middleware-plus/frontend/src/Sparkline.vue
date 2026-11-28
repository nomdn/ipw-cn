<script setup lang="ts">
import { computed, useId } from 'vue'

const props = withDefaults(defineProps<{
  values: number[]
  width?: number
  height?: number
  strokeWidth?: number
  grid?: boolean
  area?: boolean
}>(), {
  width: 640,
  height: 220,
  strokeWidth: 2,
  grid: false,
  area: true,
})

const gradientId = `spark-${useId().replace(/[^a-zA-Z0-9_-]/g, '')}`

const points = computed(() => {
  const values = props.values.length ? props.values : [0, 0]
  const min = Math.min(...values)
  const max = Math.max(...values)
  const span = max - min || 1
  const pad = props.strokeWidth
  return values.map((v, i) => ({
    x: pad + (i * (props.width - pad * 2)) / Math.max(values.length - 1, 1),
    y: pad + (1 - (v - min) / span) * (props.height - pad * 2),
  }))
})

const line = computed(() => points.value.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' '))
const areaPath = computed(() => {
  const p = points.value
  if (!p.length) return ''
  return `M ${p.map((v) => `${v.x.toFixed(1)},${v.y.toFixed(1)}`).join(' L ')} L ${props.width},${props.height} L 0,${props.height} Z`
})
</script>

<template>
  <svg
    :viewBox="`0 0 ${width} ${height}`"
    preserveAspectRatio="none"
    class="overflow-visible"
    role="img"
    aria-label="趋势图"
  >
    <defs>
      <linearGradient :id="gradientId" x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="currentColor" stop-opacity="0.16" />
        <stop offset="100%" stop-color="currentColor" stop-opacity="0" />
      </linearGradient>
    </defs>

    <g v-if="grid" stroke="currentColor" stroke-opacity="0.08" stroke-dasharray="3 4">
      <line v-for="i in 4" :key="i" x1="0" :x2="width" :y1="(height / 4) * i" :y2="(height / 4) * i" />
    </g>

    <path v-if="area" :d="areaPath" :fill="`url(#${gradientId})`" class="spark-fill" />
    <polyline
      :points="line"
      fill="none"
      stroke="currentColor"
      :stroke-width="strokeWidth"
      stroke-linecap="round"
      stroke-linejoin="round"
      vector-effect="non-scaling-stroke"
      pathLength="1"
      class="spark-draw"
    />
  </svg>
</template>
