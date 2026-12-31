<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { api } from '../api/client'
import type { Filter, FilterMatch, SavedSegment } from '../api/types'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { parseShareFilters, shareFilterParam } from '../lib/share'
import { toast } from '../lib/toast'
import OverlayPanel from './OverlayPanel.vue'
import SelectMenu from './SelectMenu.vue'

const props = withDefaults(
  defineProps<{
    websiteId: string
    filters: Filter[]
    match?: FilterMatch
  }>(),
  { match: 'all' },
)

const emit = defineEmits<{
  (e: 'apply', filters: Filter[], match: FilterMatch): void
}>()

const segments = ref<SavedSegment[]>([])
const loading = ref(false)
const loadError = ref<string | null>(null)
const activeId = ref('')
const panel = ref<'save' | 'rename' | null>(null)
const pendingDelete = ref<SavedSegment | null>(null)
const name = ref('')
const scope = ref<'site' | 'global'>('site')
const formError = ref<string | null>(null)
const busy = ref(false)
let loadSeq = 0

function canonical(filters: readonly Filter[]): string[] {
  return filters.map(shareFilterParam)
}

function sameFilters(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((value, index) => value === b[index])
}

const selectedId = computed(() => {
  const segment = segments.value.find((item) => item.id === activeId.value)
  if (!segment) return ''
  return sameFilters(segment.filters, canonical(props.filters)) && segment.match === props.match
    ? segment.id
    : ''
})

const selectedSegment = computed(
  () => segments.value.find((item) => item.id === selectedId.value) ?? null,
)

const panelTitle = computed(() =>
  panel.value === 'rename' ? t('segments.renameTitle') : t('segments.saveTitle'),
)
const segmentOptions = computed(() => [
  { value: '', label: t('segments.none') },
  ...segments.value.map((segment) => ({
    value: segment.id,
    label: `${segment.name}${segment.websiteId === null ? t('segments.globalSuffix') : ''}`,
  })),
])

function sortSegments(items: SavedSegment[]): SavedSegment[] {
  return [...items].sort((a, b) => {
    if ((a.websiteId === null) !== (b.websiteId === null)) return a.websiteId === null ? 1 : -1
    return a.name.localeCompare(b.name)
  })
}

async function load(): Promise<void> {
  if (!props.websiteId) return
  const seq = ++loadSeq
  loading.value = true
  loadError.value = null
  try {
    const result = await api.listSegments(props.websiteId)
    if (seq !== loadSeq) return
    segments.value = sortSegments(result)
  } catch (error) {
    if (seq !== loadSeq) return
    loadError.value = errorMessage(error, 'segments.loadFailed')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function onSelect(id: string): void {
  activeId.value = id
  if (!id) return
  const segment = segments.value.find((item) => item.id === id)
  if (!segment) return
  emit('apply', parseShareFilters(segment.filters), segment.match)
}

function openSave(): void {
  name.value = ''
  scope.value = 'site'
  formError.value = null
  panel.value = 'save'
}

function openRename(): void {
  const segment = selectedSegment.value
  if (!segment) return
  name.value = segment.name
  formError.value = null
  panel.value = 'rename'
}

function closePanel(): void {
  if (busy.value) return
  panel.value = null
  formError.value = null
}

async function submit(): Promise<void> {
  if (busy.value) return
  const trimmed = name.value.trim()
  if (!trimmed) {
    formError.value = t('segments.nameRequired')
    return
  }
  busy.value = true
  formError.value = null
  try {
    if (panel.value === 'rename') {
      const segment = selectedSegment.value
      if (!segment) return
      const updated = await api.updateSegment(segment.id, { name: trimmed })
      segments.value = sortSegments(
        segments.value.map((item) => (item.id === updated.id ? updated : item)),
      )
      activeId.value = updated.id
      toast.success(t('segments.renamed'))
    } else {
      const created = await api.createSegment({
        name: trimmed,
        ...(scope.value === 'site' ? { websiteId: props.websiteId } : {}),
        filters: canonical(props.filters),
        match: props.match,
      })
      segments.value = sortSegments([...segments.value, created])
      activeId.value = created.id
      toast.success(t('segments.saved'))
    }
    panel.value = null
  } catch (error) {
    formError.value = errorMessage(
      error,
      panel.value === 'rename' ? 'segments.renameFailed' : 'segments.saveFailed',
    )
  } finally {
    busy.value = false
  }
}

async function confirmDelete(): Promise<void> {
  const segment = pendingDelete.value
  if (!segment || busy.value) return
  busy.value = true
  try {
    await api.deleteSegment(segment.id)
    segments.value = segments.value.filter((item) => item.id !== segment.id)
    if (activeId.value === segment.id) activeId.value = ''
    pendingDelete.value = null
    toast.success(t('segments.deleted'))
  } catch (error) {
    toast.error(errorMessage(error, 'segments.deleteFailed'))
  } finally {
    busy.value = false
  }
}

function closeDelete(): void {
  if (busy.value) return
  pendingDelete.value = null
}

watch(
  () => props.websiteId,
  (value) => {
    activeId.value = ''
    pendingDelete.value = null
    panel.value = null
    if (value) void load()
  },
)

onMounted(() => {
  if (props.websiteId) void load()
})
</script>

<template>
  <div class="segment-bar">
    <div class="segment-controls">
      <span class="filter-label">{{ t('segments.label') }}</span>
      <SelectMenu
        class="segment-select"
        size="sm"
        :model-value="selectedId"
        :options="segmentOptions"
        :disabled="loading && segments.length === 0"
        :aria-label="t('segments.label')"
        @update:model-value="onSelect"
      />
      <button class="btn btn-sm" type="button" @click="openSave">
        {{ t('segments.save') }}
      </button>
      <button v-if="selectedId" class="btn btn-sm btn-ghost" type="button" @click="openRename">
        {{ t('segments.rename') }}
      </button>
      <button
        v-if="selectedId"
        class="btn btn-sm btn-danger-outline"
        type="button"
        @click="pendingDelete = selectedSegment"
      >
        {{ t('segments.delete') }}
      </button>
      <span v-if="loadError" class="form-error" role="alert">{{ loadError }}</span>
    </div>

    <OverlayPanel :open="panel !== null" :title="panelTitle" @close="closePanel">
      <div class="segment-form">
        <label class="field">
          <span class="field-label">{{ t('segments.nameLabel') }}</span>
          <input
            v-model="name"
            class="input"
            type="text"
            maxlength="100"
            :placeholder="t('segments.namePlaceholder')"
            :disabled="busy"
            data-autofocus
            @keydown.enter.prevent="submit"
          />
        </label>
        <fieldset v-if="panel === 'save'" class="segment-scope">
          <legend class="field-label">{{ t('segments.scopeLabel') }}</legend>
          <label class="segment-radio">
            <input v-model="scope" type="radio" value="site" :disabled="busy" />
            <span>{{ t('segments.scopeSite') }}</span>
          </label>
          <label class="segment-radio">
            <input v-model="scope" type="radio" value="global" :disabled="busy" />
            <span>{{ t('segments.scopeGlobal') }}</span>
          </label>
          <p class="field-hint">{{ t('segments.savedFiltersHint') }}</p>
        </fieldset>
        <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="busy" @click="closePanel">
          {{ t('segments.cancel') }}
        </button>
        <button class="btn btn-primary" type="button" :disabled="busy" @click="submit">
          {{ t('segments.saveAction') }}
        </button>
      </template>
    </OverlayPanel>

    <OverlayPanel :open="pendingDelete !== null" :title="t('segments.delete')" @close="closeDelete">
      <p class="confirm-body">
        {{ t('segments.deleteConfirm', { name: pendingDelete?.name ?? '' }) }}
      </p>
      <template #footer>
        <button class="btn" type="button" :disabled="busy" @click="closeDelete">
          {{ t('segments.cancel') }}
        </button>
        <button class="btn btn-danger" type="button" :disabled="busy" @click="confirmDelete">
          {{ t('segments.deleteConfirmAction') }}
        </button>
      </template>
    </OverlayPanel>
  </div>
</template>
