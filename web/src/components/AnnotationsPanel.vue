<script setup lang="ts">
import { computed, onMounted, reactive, ref, useId, watch } from 'vue'
import { api } from '../api/client'
import type { Annotation, AnnotationCategory } from '../api/types'
import { t } from '../i18n'
import { ANNOTATION_CATEGORIES, annotationCategoryLabel } from '../lib/annotations'
import { errorMessage } from '../lib/errors'
import { formatDateTime } from '../lib/format'
import { toast } from '../lib/toast'
import DateTimePicker from './DateTimePicker.vue'
import OverlayPanel from './OverlayPanel.vue'
import SelectMenu from './SelectMenu.vue'

const props = defineProps<{
  websiteId: string
  timezone: string
  startAt: number
  endAt: number
}>()

const emit = defineEmits<{
  (e: 'change', annotations: Annotation[]): void
}>()

const annotations = ref<Annotation[]>([])
const loading = ref(false)
const loadError = ref<string | null>(null)
let loadSeq = 0

const formOpen = ref(false)
const editing = ref<Annotation | null>(null)
const saving = ref(false)
const formError = ref<string | null>(null)
const form = reactive<{
  title: string
  description: string
  category: AnnotationCategory
  at: number | null
}>({
  title: '',
  description: '',
  category: 'other',
  at: null,
})
const atInputId = `annotation-at-${useId().replace(/[^a-zA-Z0-9_-]/g, '')}`

const pendingDelete = ref<Annotation | null>(null)
const deleting = ref(false)

const formTitle = computed(() =>
  editing.value ? t('annotations.form.editTitle') : t('annotations.form.addTitle'),
)
const categoryOptions = computed(() =>
  ANNOTATION_CATEGORIES.map((category) => ({
    value: category,
    label: annotationCategoryLabel(category),
  })),
)

function defaultTime(): number {
  const now = Date.now()
  return Math.min(Math.max(now, props.startAt), props.endAt)
}

async function load(): Promise<void> {
  if (!props.websiteId) return
  const seq = ++loadSeq
  loading.value = true
  loadError.value = null
  try {
    const result = await api.listAnnotations(props.websiteId, {
      startAt: props.startAt,
      endAt: props.endAt,
    })
    if (seq !== loadSeq) return
    annotations.value = result
    emit('change', result)
  } catch (error) {
    if (seq !== loadSeq) return
    loadError.value = errorMessage(error, 'annotations.loadFailed')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function openCreate(): void {
  editing.value = null
  form.title = ''
  form.description = ''
  form.category = 'other'
  form.at = defaultTime()
  formError.value = null
  formOpen.value = true
}

function openEdit(annotation: Annotation): void {
  editing.value = annotation
  form.title = annotation.title
  form.description = annotation.description
  form.category = annotation.category
  form.at = annotation.at
  formError.value = null
  formOpen.value = true
}

function closeForm(): void {
  if (saving.value) return
  formOpen.value = false
  formError.value = null
}

async function save(): Promise<void> {
  if (saving.value) return
  const title = form.title.trim()
  if (!title) {
    formError.value = t('annotations.form.titleRequired')
    return
  }
  const at = form.at
  if (at === null || !Number.isFinite(at)) {
    formError.value = t('annotations.form.timeRequired')
    return
  }
  saving.value = true
  formError.value = null
  try {
    if (editing.value) {
      await api.updateAnnotation(props.websiteId, editing.value.id, {
        title,
        description: form.description.trim(),
        category: form.category,
        at,
      })
    } else {
      await api.createAnnotation(props.websiteId, {
        title,
        description: form.description.trim(),
        category: form.category,
        at,
      })
    }
    formOpen.value = false
    toast.success(t('annotations.saved'))
    await load()
  } catch (error) {
    formError.value = errorMessage(error, 'annotations.saveFailed')
  } finally {
    saving.value = false
  }
}

function closeDelete(): void {
  if (deleting.value) return
  pendingDelete.value = null
}

async function confirmDelete(): Promise<void> {
  const annotation = pendingDelete.value
  if (!annotation || deleting.value) return
  deleting.value = true
  try {
    await api.deleteAnnotation(props.websiteId, annotation.id)
    pendingDelete.value = null
    toast.success(t('annotations.deleted'))
    await load()
  } catch (error) {
    toast.error(errorMessage(error, 'annotations.deleteFailed'))
  } finally {
    deleting.value = false
  }
}

watch(
  () => [props.websiteId, props.startAt, props.endAt] as const,
  ([websiteId], previous) => {
    if (!websiteId) return
    if (previous && previous[0] !== websiteId) {
      annotations.value = []
      emit('change', [])
    }
    void load()
  },
)

onMounted(() => {
  void load()
})
</script>

<template>
  <section class="annotations-section">
    <header class="section-head annotations-head">
      <div>
        <h2 class="section-title">{{ t('annotations.title') }}</h2>
        <p class="field-hint">{{ t('annotations.hint') }}</p>
      </div>
      <button class="btn btn-sm" type="button" @click="openCreate">
        {{ t('annotations.add') }}
      </button>
    </header>

    <p v-if="loadError" class="form-error" role="alert">{{ loadError }}</p>
    <ul v-if="annotations.length" class="annotation-list">
      <li v-for="annotation in annotations" :key="annotation.id" class="annotation-item">
        <div class="annotation-main">
          <span class="annotation-category" :data-category="annotation.category">
            {{ annotationCategoryLabel(annotation.category) }}
          </span>
          <strong class="annotation-title">{{ annotation.title }}</strong>
          <span class="annotation-time num">
            {{ formatDateTime(annotation.at, timezone) }}
          </span>
        </div>
        <p v-if="annotation.description" class="annotation-desc">
          {{ annotation.description }}
        </p>
        <div class="annotation-actions">
          <button class="btn btn-sm btn-ghost" type="button" @click="openEdit(annotation)">
            {{ t('annotations.edit') }}
          </button>
          <button
            class="btn btn-sm btn-danger-outline"
            type="button"
            @click="pendingDelete = annotation"
          >
            {{ t('annotations.delete') }}
          </button>
        </div>
      </li>
    </ul>
    <p v-else-if="!loading" class="field-hint">{{ t('annotations.empty') }}</p>

    <OverlayPanel :open="formOpen" :title="formTitle" @close="closeForm">
      <div class="annotation-form">
        <label class="field">
          <span class="field-label">{{ t('annotations.titleLabel') }}</span>
          <input
            v-model="form.title"
            class="input"
            type="text"
            maxlength="200"
            :placeholder="t('annotations.titlePlaceholder')"
            :disabled="saving"
            data-autofocus
          />
        </label>
        <div class="field">
          <span class="field-label">{{ t('annotations.category') }}</span>
          <SelectMenu
            v-model="form.category"
            class="select-block"
            :options="categoryOptions"
            :aria-label="t('annotations.category')"
            :disabled="saving"
          />
        </div>
        <div class="field">
          <label class="field-label" :for="atInputId">{{ t('annotations.at') }}</label>
          <DateTimePicker
            :id="atInputId"
            v-model="form.at"
            :timezone="timezone"
            :aria-label="t('annotations.at')"
            :disabled="saving"
          />
          <span class="field-hint">{{ t('annotations.atHint') }}</span>
        </div>
        <label class="field">
          <span class="field-label">{{ t('annotations.description') }}</span>
          <textarea
            v-model="form.description"
            class="input annotation-textarea"
            rows="3"
            maxlength="2000"
            :disabled="saving"
          />
        </label>
        <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="saving" @click="closeForm">
          {{ t('common.cancel') }}
        </button>
        <button class="btn btn-primary" type="button" :disabled="saving" @click="save">
          {{ t('annotations.form.submit') }}
        </button>
      </template>
    </OverlayPanel>

    <OverlayPanel
      :open="pendingDelete !== null"
      :title="t('annotations.delete')"
      @close="closeDelete"
    >
      <p class="confirm-body">{{ pendingDelete?.title }}</p>
      <template #footer>
        <button class="btn" type="button" :disabled="deleting" @click="closeDelete">
          {{ t('common.cancel') }}
        </button>
        <button class="btn btn-danger" type="button" :disabled="deleting" @click="confirmDelete">
          {{ t('annotations.delete') }}
        </button>
      </template>
    </OverlayPanel>
  </section>
</template>
