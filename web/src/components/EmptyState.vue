<script setup lang="ts">
import { computed } from 'vue'
import { t } from '../i18n'

const props = withDefaults(
  defineProps<{
    title?: string
    description?: string
  }>(),
  { title: '', description: '' },
)

const titleText = computed(() => props.title || t('common.noData'))
</script>

<template>
  <div class="state state-empty">
    <span class="state-mark" aria-hidden="true">
      <svg
        viewBox="0 0 24 24"
        width="22"
        height="22"
        fill="none"
        stroke="currentColor"
        stroke-width="1.6"
        stroke-linecap="round"
        stroke-linejoin="round"
      >
        <path d="M4.5 13.5 6.8 5h10.4l2.3 8.5V18a1 1 0 0 1-1 1H5.5a1 1 0 0 1-1-1Z" />
        <path d="M4.5 13.5h4l1.5 2.5h4l1.5-2.5h4" />
      </svg>
    </span>
    <p class="state-title">{{ titleText }}</p>
    <p v-if="description" class="state-desc">{{ description }}</p>
    <div v-if="$slots.default" class="state-actions">
      <slot />
    </div>
  </div>
</template>
