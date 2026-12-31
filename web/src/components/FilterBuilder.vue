<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Filter, FilterField, FilterMatch, FilterOp } from '../api/types'
import { t } from '../i18n'
import type { MessageKey } from '../i18n'
import { FILTER_FIELDS, filterFieldLabel } from '../lib/metrics'
import { SHARE_FILTER_OPS, isFilterField } from '../lib/share'
import FilterChips from './FilterChips.vue'

const props = withDefaults(
  defineProps<{
    filters: Filter[]
    match?: FilterMatch
  }>(),
  { match: 'all' },
)

const emit = defineEmits<{
  (e: 'update:filters', filters: Filter[]): void
  (e: 'update:match', match: FilterMatch): void
}>()

const PROPERTY_FIELD = '__prop__'
const SESSION_PROPERTY_FIELD = '__sprop__'
const MAX_FILTERS = 10

/** Explicit key map so the i18n checker sees every operator translation. */
const OP_LABEL_KEYS: Record<FilterOp, MessageKey> = {
  eq: 'components.filters.op.eq',
  neq: 'components.filters.op.neq',
  contains: 'components.filters.op.contains',
  not_contains: 'components.filters.op.not_contains',
  in: 'components.filters.op.in',
}

const selectedField = ref<string>('path')
const propertyKey = ref('')
const selectedOp = ref<FilterOp>('eq')
const value = ref('')
const error = ref<string | null>(null)

const fieldOptions = computed(() => [
  ...FILTER_FIELDS.map((field) => ({ value: field as string, label: filterFieldLabel(field) })),
  { value: PROPERTY_FIELD, label: t('components.filterBuilder.customProperty') },
  { value: SESSION_PROPERTY_FIELD, label: t('components.filterBuilder.sessionProperty') },
])

const needsKey = computed(
  () => selectedField.value === PROPERTY_FIELD || selectedField.value === SESSION_PROPERTY_FIELD,
)

const opOptions = computed(() =>
  SHARE_FILTER_OPS.map((op) => ({ value: op, label: t(OP_LABEL_KEYS[op]) })),
)

function resolvedField(): FilterField | null {
  if (selectedField.value === PROPERTY_FIELD)
    return `prop.${propertyKey.value.trim()}` as FilterField
  if (selectedField.value === SESSION_PROPERTY_FIELD) {
    return `sprop.${propertyKey.value.trim()}` as FilterField
  }
  return isFilterField(selectedField.value) ? selectedField.value : null
}

function add(): void {
  error.value = null
  if (props.filters.length >= MAX_FILTERS) {
    error.value = t('components.filterBuilder.limit')
    return
  }
  const field = resolvedField()
  if (!field || !isFilterField(field)) {
    error.value = t('components.filterBuilder.invalidField')
    return
  }
  const trimmed = value.value.trim()
  if (!trimmed) {
    error.value = t('components.filterBuilder.valueRequired')
    return
  }
  emit('update:filters', [...props.filters, { field, op: selectedOp.value, value: trimmed }])
  value.value = ''
}

function removeFilter(index: number): void {
  emit(
    'update:filters',
    props.filters.filter((_, position) => position !== index),
  )
}

function clearFilters(): void {
  emit('update:filters', [])
}
</script>

<template>
  <div class="filter-builder">
    <FilterChips :filters="filters" @remove="removeFilter" @clear="clearFilters" />

    <fieldset v-if="filters.length > 1" class="filter-match">
      <legend class="filter-label">{{ t('components.filters.matchLabel') }}</legend>
      <div
        class="filter-match-options"
        role="group"
        :aria-label="t('components.filters.matchLabel')"
      >
        <button
          class="btn btn-sm"
          :class="{ 'btn-primary': match === 'all' }"
          type="button"
          :aria-pressed="match === 'all'"
          @click="emit('update:match', 'all')"
        >
          {{ t('components.filters.matchAll') }}
        </button>
        <button
          class="btn btn-sm"
          :class="{ 'btn-primary': match === 'any' }"
          type="button"
          :aria-pressed="match === 'any'"
          @click="emit('update:match', 'any')"
        >
          {{ t('components.filters.matchAny') }}
        </button>
      </div>
    </fieldset>

    <form class="filter-add" @submit.prevent="add">
      <span class="filter-label">{{ t('components.filterBuilder.addTitle') }}</span>
      <div class="filter-add-row">
        <label class="sr-only" for="filter-builder-field">{{
          t('components.filterBuilder.field')
        }}</label>
        <select id="filter-builder-field" v-model="selectedField" class="input filter-select">
          <option v-for="option in fieldOptions" :key="option.value" :value="option.value">
            {{ option.label }}
          </option>
        </select>
        <label v-if="needsKey" class="sr-only" for="filter-builder-key">
          {{ t('components.filterBuilder.key') }}
        </label>
        <input
          v-if="needsKey"
          id="filter-builder-key"
          v-model="propertyKey"
          class="input filter-key"
          type="text"
          maxlength="124"
          spellcheck="false"
          :placeholder="t('components.filterBuilder.keyPlaceholder')"
        />
        <label class="sr-only" for="filter-builder-op">{{
          t('components.filterBuilder.op')
        }}</label>
        <select id="filter-builder-op" v-model="selectedOp" class="input filter-op">
          <option v-for="option in opOptions" :key="option.value" :value="option.value">
            {{ option.label }}
          </option>
        </select>
        <label class="sr-only" for="filter-builder-value">{{
          t('components.filterBuilder.value')
        }}</label>
        <input
          id="filter-builder-value"
          v-model="value"
          class="input filter-value"
          type="text"
          :placeholder="t('components.filterBuilder.valuePlaceholder')"
        />
        <button class="btn btn-sm" type="submit">{{ t('components.filterBuilder.add') }}</button>
      </div>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    </form>
  </div>
</template>

<style scoped>
.filter-builder {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 0 0 12px;
}

.filter-match {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0;
  padding: 0;
  border: 0;
}

.filter-match legend {
  float: left;
  margin-right: 4px;
}

.filter-match-options {
  display: flex;
  gap: 4px;
}

.filter-add {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.filter-add-row {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.filter-select {
  width: auto;
  min-width: 130px;
}

.filter-op {
  width: auto;
  min-width: 110px;
}

.filter-key,
.filter-value {
  width: 150px;
}

.chip-op {
  color: var(--text-muted);
  font-size: 11px;
}

@media (max-width: 640px) {
  .filter-key,
  .filter-value {
    width: 100%;
  }
}
</style>
