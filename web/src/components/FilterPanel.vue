<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '../api/client'
import type { Filter, FilterMatch, SavedSegment } from '../api/types'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { parseShareFilters, shareFilterParam } from '../lib/share'
import { toast } from '../lib/toast'
import FilterBuilder from './FilterBuilder.vue'
import FilterChips from './FilterChips.vue'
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
  (e: 'update:filters', filters: Filter[]): void
  (e: 'update:match', match: FilterMatch): void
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
const popoverOpen = ref(false)
const trigger = ref<HTMLButtonElement | null>(null)
const popover = ref<HTMLElement | null>(null)
const popoverStyle = ref<Record<string, string>>({})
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

const activeCount = computed(() => props.filters.length)
const hasActive = computed(() => activeCount.value > 0 || selectedSegment.value !== null)

const selectedSegmentLabel = computed(() => {
  const segment = selectedSegment.value
  if (!segment) return ''
  return `${segment.name}${segment.websiteId === null ? t('segments.globalSuffix') : ''}`
})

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

function updatePopoverPosition(): void {
  const element = trigger.value
  if (!element) return
  const rect = element.getBoundingClientRect()
  const padding = 8
  const gap = 6
  const viewportWidth = document.documentElement.clientWidth
  const viewportHeight = document.documentElement.clientHeight
  const width = Math.min(440, viewportWidth - padding * 2)
  const left = Math.min(Math.max(padding, rect.right - width), viewportWidth - width - padding)
  const top = Math.min(rect.bottom + gap, viewportHeight - padding)
  const maxHeight = Math.max(180, viewportHeight - top - padding)
  popoverStyle.value = {
    left: `${Math.round(left)}px`,
    top: `${Math.round(top)}px`,
    width: `${Math.round(width)}px`,
    maxHeight: `${Math.round(maxHeight)}px`,
  }
}

function closePopover(restoreFocus = false): void {
  if (!popoverOpen.value) return
  popoverOpen.value = false
  if (restoreFocus) {
    void nextTick(() => trigger.value?.focus({ preventScroll: true }))
  }
}

function togglePopover(): void {
  if (popoverOpen.value) {
    closePopover()
    return
  }
  popoverOpen.value = true
}

function onDocumentPointerDown(event: PointerEvent): void {
  if (!popoverOpen.value) return
  const target = event.target
  if (!(target instanceof Node)) return
  if (trigger.value?.contains(target) || popover.value?.contains(target)) return
  // The segment select renders its list in a body-level portal.
  if (target instanceof Element && target.closest('.select-popover')) return
  closePopover()
}

function onDocumentKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape' || !popoverOpen.value) return
  event.preventDefault()
  closePopover(true)
}

function addOpenListeners(): void {
  document.addEventListener('pointerdown', onDocumentPointerDown)
  document.addEventListener('keydown', onDocumentKeydown)
  window.addEventListener('resize', updatePopoverPosition)
  window.addEventListener('scroll', updatePopoverPosition, true)
}

function removeOpenListeners(): void {
  document.removeEventListener('pointerdown', onDocumentPointerDown)
  document.removeEventListener('keydown', onDocumentKeydown)
  window.removeEventListener('resize', updatePopoverPosition)
  window.removeEventListener('scroll', updatePopoverPosition, true)
}

function onSelect(id: string): void {
  activeId.value = id
  if (!id) return
  const segment = segments.value.find((item) => item.id === id)
  if (!segment) return
  emit('apply', parseShareFilters(segment.filters), segment.match)
  closePopover(true)
}

function onUpdateFilters(next: Filter[]): void {
  emit('update:filters', next)
}

function onUpdateMatch(next: FilterMatch): void {
  emit('update:match', next)
}

function removeFilter(index: number): void {
  emit(
    'update:filters',
    props.filters.filter((_, position) => position !== index),
  )
}

function clearAllFilters(): void {
  activeId.value = ''
  if (props.filters.length > 0) emit('update:filters', [])
}

function openSave(): void {
  if (props.filters.length === 0) return
  closePopover()
  name.value = ''
  scope.value = 'site'
  formError.value = null
  panel.value = 'save'
}

function openRename(): void {
  const segment = selectedSegment.value
  if (!segment) return
  closePopover()
  name.value = segment.name
  formError.value = null
  panel.value = 'rename'
}

function requestDelete(): void {
  const segment = selectedSegment.value
  if (!segment) return
  closePopover()
  pendingDelete.value = segment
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

watch(popoverOpen, (open) => {
  if (!open) {
    removeOpenListeners()
    return
  }
  addOpenListeners()
  void nextTick(() => {
    updatePopoverPosition()
    popover.value?.focus({ preventScroll: true })
  })
})

watch(
  () => props.websiteId,
  (value) => {
    activeId.value = ''
    pendingDelete.value = null
    panel.value = null
    closePopover()
    if (value) void load()
  },
)

watch([panel, pendingDelete], ([nextPanel, nextDelete], [prevPanel, prevDelete]) => {
  if ((prevPanel && !nextPanel) || (prevDelete && !nextDelete)) {
    void nextTick(() => trigger.value?.focus({ preventScroll: true }))
  }
})

onMounted(() => {
  if (props.websiteId) void load()
})

onBeforeUnmount(() => {
  removeOpenListeners()
})
</script>

<template>
  <Teleport to="#site-head-filter-slot">
    <button
      ref="trigger"
      class="btn btn-sm filter-trigger"
      :class="{ 'is-active': hasActive }"
      type="button"
      aria-haspopup="dialog"
      :aria-expanded="popoverOpen"
      :aria-controls="popoverOpen ? 'filter-panel-popover' : undefined"
      @click="togglePopover"
    >
      <svg
        viewBox="0 0 24 24"
        width="14"
        height="14"
        fill="none"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="M4 5h16l-6 7.4V19l-4 1.4v-8L4 5z" />
      </svg>
      <span>{{ t('components.filters.label') }}</span>
      <span v-if="activeCount > 0" class="filter-count">{{ activeCount }}</span>
    </button>
  </Teleport>

  <Teleport to="#site-filter-bar-slot">
    <FilterChips
      v-if="hasActive"
      :filters="filters"
      :segment-name="selectedSegmentLabel"
      @remove="removeFilter"
      @clear="clearAllFilters"
    />
  </Teleport>

  <Teleport to="body">
    <Transition name="filter-pop">
      <section
        v-if="popoverOpen"
        id="filter-panel-popover"
        ref="popover"
        class="filter-popover"
        role="dialog"
        :aria-label="t('components.filters.panelTitle')"
        tabindex="-1"
        :style="popoverStyle"
      >
        <header class="filter-popover-head">
          <h2 class="filter-popover-title">{{ t('components.filters.panelTitle') }}</h2>
          <button
            class="icon-btn filter-popover-close"
            type="button"
            :aria-label="t('common.close')"
            @click="closePopover(true)"
          >
            <svg
              viewBox="0 0 24 24"
              width="16"
              height="16"
              fill="none"
              stroke="currentColor"
              stroke-width="1.8"
              stroke-linecap="round"
              aria-hidden="true"
            >
              <path d="M6 6l12 12M18 6L6 18" />
            </svg>
          </button>
        </header>

        <div class="filter-popover-body">
          <section class="filter-section">
            <h3 class="filter-section-title">{{ t('segments.label') }}</h3>
            <div class="segment-row">
              <SelectMenu
                class="segment-select"
                size="sm"
                :model-value="selectedId"
                :options="segmentOptions"
                :disabled="loading && segments.length === 0"
                :aria-label="t('segments.label')"
                @update:model-value="onSelect"
              />
              <button
                class="btn btn-sm filter-btn"
                type="button"
                :disabled="filters.length === 0 || busy"
                :title="filters.length === 0 ? t('segments.saveEmptyHint') : undefined"
                @click="openSave"
              >
                {{ t('segments.save') }}
              </button>
            </div>
            <div v-if="selectedSegment" class="segment-selected-actions">
              <button
                class="btn btn-sm btn-ghost filter-btn"
                type="button"
                :disabled="busy"
                @click="openRename"
              >
                {{ t('segments.rename') }}
              </button>
              <button
                class="btn btn-sm btn-danger-outline filter-btn"
                type="button"
                :disabled="busy"
                @click="requestDelete"
              >
                {{ t('segments.delete') }}
              </button>
            </div>
            <p v-if="loadError" class="form-error" role="alert">{{ loadError }}</p>
          </section>

          <div class="filter-divider" aria-hidden="true"></div>

          <section class="filter-section">
            <FilterBuilder
              :filters="filters"
              :match="match"
              @update:filters="onUpdateFilters"
              @update:match="onUpdateMatch"
            />
          </section>
        </div>
      </section>
    </Transition>
  </Teleport>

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
</template>
