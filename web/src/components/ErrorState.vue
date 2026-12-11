<script setup lang="ts">
withDefaults(
  defineProps<{
    message: string
    title?: string
  }>(),
  { title: '加载失败' },
)

const emit = defineEmits<{ (e: 'retry'): void }>()
</script>

<template>
  <div class="state state-error" role="alert">
    <span class="state-mark" aria-hidden="true">
      <svg
        viewBox="0 0 24 24"
        width="22"
        height="22"
        fill="none"
        stroke="currentColor"
        stroke-width="1.7"
        stroke-linecap="round"
      >
        <circle cx="12" cy="12" r="8.5" />
        <path d="M12 7.5v5M12 16.2v.3" />
      </svg>
    </span>
    <p class="state-title">{{ title }}</p>
    <p class="state-desc">{{ message }}</p>
    <div class="state-actions">
      <button class="btn btn-sm" type="button" @click="emit('retry')">重试</button>
    </div>
  </div>
</template>
