<script setup lang="ts">
import { computed } from 'vue'
import { t } from '../i18n'
import { timeFormat, toggleTimeFormat } from '../lib/timeFormat'

const is12h = computed(() => timeFormat.value === '12h')
const actionLabel = computed(() =>
  is12h.value ? t('shell.timeFormat.to24h') : t('shell.timeFormat.to12h'),
)
const currentLabel = computed(() =>
  is12h.value ? t('shell.timeFormat.hour12') : t('shell.timeFormat.hour24'),
)
</script>

<template>
  <button
    class="icon-btn time-format-toggle"
    type="button"
    :aria-label="t('shell.timeFormat.aria')"
    :title="actionLabel"
    :aria-pressed="is12h"
    :data-time-format="timeFormat"
    @click="toggleTimeFormat"
  >
    <svg
      viewBox="0 0 24 24"
      width="18"
      height="18"
      fill="none"
      stroke="currentColor"
      stroke-width="1.8"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 7.5V12l3 2" />
    </svg>
    <span class="time-format-label">{{ currentLabel }}</span>
  </button>
</template>
