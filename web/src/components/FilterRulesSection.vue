<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type { FilterRule, FilterRuleAction, FilterRulePreview, FilterRuleType } from '../api/types'
import { t } from '../i18n'
import type { MessageKey } from '../i18n'
import { errorMessage } from '../lib/errors'
import { currentRange } from '../lib/range'
import { toast } from '../lib/toast'
import ErrorState from './ErrorState.vue'
import OverlayPanel from './OverlayPanel.vue'
import SelectMenu from './SelectMenu.vue'

const props = defineProps<{ websiteId: string }>()

const TYPE_OPTIONS: readonly { value: FilterRuleType; labelKey: MessageKey }[] = [
  { value: 'ip', labelKey: 'filterRules.form.typeIp' },
  { value: 'path_prefix', labelKey: 'filterRules.form.typePathPrefix' },
  { value: 'country', labelKey: 'filterRules.form.typeCountry' },
  { value: 'user_agent', labelKey: 'filterRules.form.typeUserAgent' },
]
const ACTION_OPTIONS: readonly { value: FilterRuleAction; labelKey: MessageKey }[] = [
  { value: 'exclude', labelKey: 'filterRules.form.actionExclude' },
  { value: 'include', labelKey: 'filterRules.form.actionInclude' },
]

const rules = ref<FilterRule[]>([])
const loading = ref(true)
const loadError = ref<string | null>(null)
let loadSeq = 0

const formOpen = ref(false)
const editing = ref<FilterRule | null>(null)
const saving = ref(false)
const formError = ref<string | null>(null)
const form = reactive({
  name: '',
  scope: 'site' as 'site' | 'global',
  type: 'path_prefix' as FilterRuleType,
  value: '',
  action: 'exclude' as FilterRuleAction,
  priority: 0,
  enabled: true,
})
const previewing = ref(false)
const preview = ref<FilterRulePreview | null>(null)
const previewError = ref<string | null>(null)

const pendingDelete = ref<FilterRule | null>(null)
const deleting = ref(false)

const formTitle = computed(() =>
  editing.value ? t('filterRules.form.editTitle') : t('filterRules.form.title'),
)
const typeOptions = computed(() =>
  TYPE_OPTIONS.map((option) => ({ value: option.value, label: t(option.labelKey) })),
)
const actionOptions = computed(() =>
  ACTION_OPTIONS.map((option) => ({ value: option.value, label: t(option.labelKey) })),
)
const scopeOptions = computed<{ value: 'site' | 'global'; label: string }[]>(() => [
  { value: 'site', label: t('filterRules.form.scopeSite') },
  { value: 'global', label: t('filterRules.form.scopeGlobal') },
])

const valuePlaceholderKey = computed<MessageKey>(() => {
  switch (form.type) {
    case 'ip':
      return 'filterRules.form.valueIp'
    case 'path_prefix':
      return 'filterRules.form.valuePath'
    case 'country':
      return 'filterRules.form.valueCountry'
    case 'user_agent':
      return 'filterRules.form.valueUserAgent'
  }
  return 'filterRules.form.valuePath'
})

async function load(): Promise<void> {
  if (!props.websiteId) return
  const seq = ++loadSeq
  loading.value = true
  loadError.value = null
  try {
    const result = await api.listFilterRules(props.websiteId)
    if (seq !== loadSeq) return
    rules.value = result
  } catch (error) {
    if (seq !== loadSeq) return
    loadError.value = errorMessage(error, 'filterRules.loadFailed')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function typeLabel(type: FilterRuleType): string {
  return t(
    TYPE_OPTIONS.find((option) => option.value === type)?.labelKey ??
      'filterRules.form.typePathPrefix',
  )
}

function actionLabel(action: FilterRuleAction): string {
  return t(action === 'include' ? 'filterRules.action.include' : 'filterRules.action.exclude')
}

function openCreate(): void {
  editing.value = null
  form.name = ''
  form.scope = 'site'
  form.type = 'path_prefix'
  form.value = ''
  form.action = 'exclude'
  form.priority = 0
  form.enabled = true
  formError.value = null
  preview.value = null
  previewError.value = null
  formOpen.value = true
}

function openEdit(rule: FilterRule): void {
  editing.value = rule
  form.name = rule.name
  form.scope = rule.websiteId === null ? 'global' : 'site'
  form.type = rule.type
  form.value = rule.value
  form.action = rule.action
  form.priority = rule.priority
  form.enabled = rule.enabled
  formError.value = null
  preview.value = null
  previewError.value = null
  formOpen.value = true
}

function closeForm(): void {
  if (saving.value) return
  formOpen.value = false
  formError.value = null
}

function onTypeChange(): void {
  preview.value = null
  previewError.value = null
}

async function runPreview(): Promise<void> {
  if (previewing.value) return
  if (!form.value.trim()) {
    formError.value = t('filterRules.form.valueRequired')
    return
  }
  formError.value = null
  previewing.value = true
  preview.value = null
  previewError.value = null
  const range = currentRange.value
  try {
    preview.value = await api.previewFilterRule({
      websiteId: props.websiteId,
      name: form.name.trim() || undefined,
      type: form.type,
      value: form.value.trim(),
      action: form.action,
      startAt: range.startAt,
      endAt: range.endAt,
    })
  } catch (error) {
    previewError.value = errorMessage(error, 'filterRules.form.previewFailed')
  } finally {
    previewing.value = false
  }
}

async function submit(): Promise<void> {
  if (saving.value) return
  const name = form.name.trim()
  const value = form.value.trim()
  if (!name) {
    formError.value = t('filterRules.form.nameRequired')
    return
  }
  if (!value) {
    formError.value = t('filterRules.form.valueRequired')
    return
  }
  saving.value = true
  formError.value = null
  try {
    if (editing.value) {
      await api.updateFilterRule(editing.value.id, {
        name,
        type: form.type,
        value,
        action: form.action,
        priority: Number(form.priority),
        enabled: form.enabled,
      })
    } else {
      await api.createFilterRule({
        ...(form.scope === 'site' ? { websiteId: props.websiteId } : {}),
        name,
        type: form.type,
        value,
        action: form.action,
        priority: Number(form.priority),
        enabled: form.enabled,
      })
    }
    formOpen.value = false
    toast.success(t('filterRules.saved'))
    await load()
  } catch (error) {
    formError.value = errorMessage(error, 'filterRules.form.saveFailed')
  } finally {
    saving.value = false
  }
}

async function toggleEnabled(rule: FilterRule): Promise<void> {
  try {
    const updated = await api.updateFilterRule(rule.id, { enabled: !rule.enabled })
    rules.value = rules.value.map((item) => (item.id === updated.id ? updated : item))
  } catch (error) {
    toast.error(errorMessage(error, 'filterRules.toggleFailed'))
  }
}

function closeDelete(): void {
  if (deleting.value) return
  pendingDelete.value = null
}

async function confirmDelete(): Promise<void> {
  const rule = pendingDelete.value
  if (!rule || deleting.value) return
  deleting.value = true
  try {
    await api.deleteFilterRule(rule.id)
    pendingDelete.value = null
    toast.success(t('filterRules.deleted'))
    await load()
  } catch (error) {
    toast.error(errorMessage(error, 'filterRules.deleteFailed'))
  } finally {
    deleting.value = false
  }
}

watch(
  () => props.websiteId,
  (value, previous) => {
    if (!value) return
    if (previous && previous !== value) rules.value = []
    void load()
  },
)

onMounted(() => {
  if (props.websiteId) void load()
})
</script>

<template>
  <section class="settings-section filter-rules-section">
    <header class="settings-head">
      <div>
        <h2 class="section-title">{{ t('filterRules.title') }}</h2>
        <p class="field-hint">{{ t('filterRules.hint') }}</p>
      </div>
      <div class="filter-rules-head-actions">
        <span class="badge badge-muted">{{ rules.length }}</span>
        <button class="btn btn-sm btn-primary" type="button" @click="openCreate">
          {{ t('filterRules.form.title') }}
        </button>
      </div>
    </header>

    <div class="settings-body">
      <ErrorState v-if="loadError && rules.length === 0" :message="loadError" @retry="load" />
      <div v-else-if="loading && rules.length === 0" class="settings-loading">
        <div v-for="index in 2" :key="index" class="skeleton webhook-skeleton" />
      </div>
      <div v-else-if="rules.length === 0" class="token-empty">
        <p class="token-empty-title">{{ t('filterRules.emptyTitle') }}</p>
        <p class="field-hint">{{ t('filterRules.emptyDescription') }}</p>
      </div>
      <ul v-else class="filter-rule-list">
        <li v-for="rule in rules" :key="rule.id" class="filter-rule-item">
          <div class="filter-rule-main">
            <div class="filter-rule-title">
              <strong>{{ rule.name }}</strong>
              <span class="badge" :class="{ 'badge-muted': rule.websiteId === null }">
                {{
                  rule.websiteId === null
                    ? t('filterRules.list.scopeGlobal')
                    : t('filterRules.list.scopeSite')
                }}
              </span>
              <span class="badge" :class="{ 'badge-muted': !rule.enabled }">
                {{ rule.enabled ? t('filterRules.list.enabled') : t('filterRules.list.disabled') }}
              </span>
              <span class="badge badge-muted">
                {{ t('filterRules.list.priority', { priority: rule.priority }) }}
              </span>
            </div>
            <div class="filter-rule-match">
              <span class="field-label">{{ typeLabel(rule.type) }}</span>
              <code class="mono">{{ rule.value }}</code>
              <span class="filter-rule-action" :data-action="rule.action">
                {{ actionLabel(rule.action) }}
              </span>
            </div>
          </div>
          <div class="filter-rule-actions">
            <button class="btn btn-sm" type="button" @click="openEdit(rule)">
              {{ t('filterRules.list.edit') }}
            </button>
            <button class="btn btn-sm" type="button" @click="toggleEnabled(rule)">
              {{ rule.enabled ? t('filterRules.list.disable') : t('filterRules.list.enable') }}
            </button>
            <button
              class="btn btn-sm btn-danger-outline"
              type="button"
              @click="pendingDelete = rule"
            >
              {{ t('filterRules.list.delete') }}
            </button>
          </div>
        </li>
      </ul>
    </div>

    <OverlayPanel :open="formOpen" :title="formTitle" @close="closeForm">
      <div class="filter-rule-form">
        <div class="filter-rule-form-grid">
          <label class="field">
            <span class="field-label">{{ t('filterRules.form.name') }}</span>
            <input
              v-model="form.name"
              class="input"
              type="text"
              maxlength="100"
              :placeholder="t('filterRules.form.namePlaceholder')"
              :disabled="saving"
              data-autofocus
            />
          </label>
          <div class="field">
            <span class="field-label">{{ t('filterRules.form.type') }}</span>
            <SelectMenu
              v-model="form.type"
              class="select-block"
              :options="typeOptions"
              :aria-label="t('filterRules.form.type')"
              :disabled="saving"
              @change="onTypeChange"
            />
          </div>
          <div v-if="!editing" class="field">
            <span class="field-label">{{ t('filterRules.form.scope') }}</span>
            <SelectMenu
              v-model="form.scope"
              class="select-block"
              :options="scopeOptions"
              :aria-label="t('filterRules.form.scope')"
              :disabled="saving"
            />
          </div>
          <div class="field">
            <span class="field-label">{{ t('filterRules.form.action') }}</span>
            <SelectMenu
              v-model="form.action"
              class="select-block"
              :options="actionOptions"
              :aria-label="t('filterRules.form.action')"
              :disabled="saving"
              @change="onTypeChange"
            />
          </div>
          <label class="field filter-rule-wide">
            <span class="field-label">{{ t('filterRules.form.value') }}</span>
            <input
              v-model="form.value"
              class="input"
              type="text"
              spellcheck="false"
              :placeholder="t(valuePlaceholderKey)"
              :disabled="saving"
              @input="preview = null"
            />
          </label>
          <label class="field">
            <span class="field-label">{{ t('filterRules.form.priority') }}</span>
            <input
              v-model.number="form.priority"
              class="input"
              type="number"
              min="-10000"
              max="10000"
              :disabled="saving"
            />
            <span class="field-hint">{{ t('filterRules.form.priorityHint') }}</span>
          </label>
          <label class="field checkbox-field">
            <input v-model="form.enabled" type="checkbox" :disabled="saving" />
            <span class="field-label">{{ t('filterRules.form.enabled') }}</span>
          </label>
        </div>
        <div class="filter-rule-preview">
          <button
            class="btn btn-sm"
            type="button"
            :disabled="previewing || saving"
            @click="runPreview"
          >
            {{ previewing ? t('filterRules.form.previewing') : t('filterRules.form.preview') }}
          </button>
          <span class="field-hint">{{ t('filterRules.form.previewHint') }}</span>
        </div>
        <p v-if="preview" class="field-hint filter-rule-preview-result" role="status">
          {{
            preview.supported
              ? t('filterRules.form.previewMatched', { count: preview.matched })
              : t('filterRules.form.previewUnsupported', { reason: preview.reason ?? '' })
          }}
        </p>
        <p v-if="previewError" class="form-error" role="alert">{{ previewError }}</p>
        <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="saving" @click="closeForm">
          {{ t('filterRules.cancel') }}
        </button>
        <button class="btn btn-primary" type="button" :disabled="saving" @click="submit">
          {{ saving ? t('filterRules.form.saving') : t('filterRules.form.submit') }}
        </button>
      </template>
    </OverlayPanel>

    <OverlayPanel
      :open="pendingDelete !== null"
      :title="t('filterRules.deleteTitle')"
      @close="closeDelete"
    >
      <p class="confirm-body">
        {{ t('filterRules.deleteBody', { name: pendingDelete?.name ?? '' }) }}
      </p>
      <template #footer>
        <button class="btn" type="button" :disabled="deleting" @click="closeDelete">
          {{ t('filterRules.cancel') }}
        </button>
        <button class="btn btn-danger" type="button" :disabled="deleting" @click="confirmDelete">
          {{ t('filterRules.deleteConfirm') }}
        </button>
      </template>
    </OverlayPanel>
  </section>
</template>
