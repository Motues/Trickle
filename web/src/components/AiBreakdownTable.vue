<script setup lang="ts">
import type { AIBreakdown } from '../api/types'
import { t } from '../i18n'
import { formatNumber, formatRatio } from '../lib/format'

const props = withDefaults(
  defineProps<{
    title: string
    rows: AIBreakdown[]
    labels?: Record<string, string>
  }>(),
  { labels: () => ({}) },
)

const emit = defineEmits<{
  (e: 'select', value: string): void
}>()

function label(value: string): string {
  return props.labels[value] ?? (value || '—')
}
</script>

<template>
  <article class="ai-breakdown">
    <header class="list-header">
      <h3 class="section-title">{{ title }}</h3>
      <span class="section-meta">{{ t('ai.col.share') }}</span>
    </header>
    <p v-if="rows.length === 0" class="ai-breakdown-empty">{{ t('ai.breakdown.empty') }}</p>
    <div v-else class="table-scroll">
      <table class="data-table">
        <thead>
          <tr>
            <th>{{ t('ai.col.value') }}</th>
            <th class="num">{{ t('ai.col.visits') }}</th>
            <th class="num">{{ t('ai.col.share') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="row in rows"
            :key="row.value"
            class="clickable-row"
            tabindex="0"
            role="button"
            :title="t('ai.filterBy', { value: label(row.value) })"
            @click="emit('select', row.value)"
            @keydown.enter.prevent="emit('select', row.value)"
            @keydown.space.prevent="emit('select', row.value)"
          >
            <td class="ai-breakdown-value">{{ label(row.value) }}</td>
            <td class="num">{{ formatNumber(row.visits) }}</td>
            <td class="num">{{ formatRatio(row.share) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </article>
</template>

<style scoped>
.ai-breakdown {
  border-top: 1px solid var(--border);
  min-width: 0;
}

.ai-breakdown-empty {
  padding: 16px 0;
  color: var(--text-muted);
  font-size: 13px;
}

.ai-breakdown-value {
  max-width: 320px;
  word-break: break-word;
}
</style>
