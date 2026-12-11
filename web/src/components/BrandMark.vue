<script setup lang="ts">
import { useId } from 'vue'

withDefaults(defineProps<{ size?: number }>(), { size: 24 })

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const topClip = `brand-top-${uid}`
const bottomClip = `brand-bottom-${uid}`

const drop = 'M16 3 26 16a10 10 0 1 1-20 0Z'
</script>

<template>
  <svg
    class="brand-mark"
    :width="size"
    :height="size"
    viewBox="0 0 32 32"
    fill="none"
    aria-hidden="true"
  >
    <defs>
      <clipPath :id="topClip">
        <rect x="-4" y="-4" width="40" height="18.9" />
      </clipPath>
      <clipPath :id="bottomClip">
        <rect x="-4" y="17.1" width="40" height="18.9" />
      </clipPath>
    </defs>
    <g :clip-path="`url(#${topClip})`">
      <path :d="drop" fill="currentColor" />
    </g>
    <g :clip-path="`url(#${bottomClip})`">
      <path :d="drop" fill="currentColor" />
    </g>
  </svg>
</template>
