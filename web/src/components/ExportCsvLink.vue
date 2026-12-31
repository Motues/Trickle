<script setup lang="ts">
import { t } from '../i18n'

defineProps<{ href: string }>()
</script>

<template>
  <a
    v-if="href"
    class="btn btn-sm export-csv-link"
    :href="href"
    download
    :title="t('common.exportCsvHint')"
    :aria-label="t('common.exportCsvHint')"
  >
    <svg
      viewBox="0 0 24 24"
      width="14"
      height="14"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      stroke-linecap="round"
      stroke-linejoin="round"
      aria-hidden="true"
    >
      <path d="M12 4v11" />
      <path d="M7.5 11.5L12 16l4.5-4.5" />
      <path d="M5 19h14" />
    </svg>
    <span>{{ t('common.exportCsv') }}</span>
  </a>
</template>
