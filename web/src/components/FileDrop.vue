<script setup lang="ts">
import { computed, ref } from 'vue'
import { t } from '../i18n'
import { formatBytes } from '../lib/format'

/**
 * A drop target for one file. The native input is kept (and visually hidden) so
 * click, keyboard and drag all use the browser's own file picker; validation and
 * the upload itself stay with the caller.
 */
const props = withDefaults(
  defineProps<{
    /** Accepted extensions, e.g. ['.mmdb', '.gz']. Empty accepts anything. */
    accept?: readonly string[]
    /** Upper bound in bytes; 0 disables the check. */
    maxBytes?: number
    /** The chosen file (v-model). */
    modelValue?: File | null
    disabled?: boolean
    /** An upload is running: shows the progress bar and hides the clear button. */
    busy?: boolean
    /** 0-100, or null when the size is unknown. */
    progress?: number | null
    /** Text shown while no file is chosen. */
    label?: string
    /** Secondary text shown while no file is chosen. */
    hint?: string
  }>(),
  {
    accept: () => [],
    maxBytes: 0,
    modelValue: null,
    disabled: false,
    busy: false,
    progress: null,
    // Resolved in a computed so the default follows the active language.
    label: '',
    hint: '',
  },
)

const emit = defineEmits<{
  (event: 'update:modelValue', file: File | null): void
  (event: 'error', message: string): void
}>()

const input = ref<HTMLInputElement | null>(null)
// dragenter/dragleave fire for every child element, so the state is counted
// instead of set: leaving the card must not flicker the highlight.
const dragDepth = ref(0)
const dragging = computed(() => dragDepth.value > 0)
const blocked = computed(() => props.disabled || props.busy)
const acceptAttr = computed(() => props.accept.join(','))
const sizeLabel = computed(() => (props.modelValue ? formatBytes(props.modelValue.size) : ''))
const dropLabel = computed(() => props.label || t('components.fileDrop.label'))

function acceptFile(file: File): void {
  const name = file.name.toLowerCase()
  if (props.accept.length > 0 && !props.accept.some((ext) => name.endsWith(ext.toLowerCase()))) {
    emit('error', t('components.fileDrop.unsupported', { types: props.accept.join(' / ') }))
    return
  }
  if (file.size === 0) {
    emit('error', t('components.fileDrop.empty'))
    return
  }
  if (props.maxBytes > 0 && file.size > props.maxBytes) {
    emit(
      'error',
      t('components.fileDrop.tooLarge', {
        size: formatBytes(file.size),
        max: formatBytes(props.maxBytes),
      }),
    )
    return
  }
  emit('update:modelValue', file)
}

function onChange(event: Event): void {
  const target = event.target as HTMLInputElement
  const file = target.files?.[0]
  if (file) acceptFile(file)
  // Resetting lets the same file be picked again after a rejection.
  target.value = ''
}

function clear(): void {
  if (blocked.value) return
  emit('update:modelValue', null)
  if (input.value) input.value.value = ''
}

function onDragEnter(): void {
  if (blocked.value) return
  dragDepth.value += 1
}

function onDragLeave(): void {
  dragDepth.value = Math.max(0, dragDepth.value - 1)
}

function onDrop(event: DragEvent): void {
  dragDepth.value = 0
  if (blocked.value) return
  const file = event.dataTransfer?.files?.[0]
  if (file) acceptFile(file)
}
</script>

<template>
  <div
    class="file-drop"
    :class="{ 'is-dragging': dragging, 'is-disabled': blocked, 'is-ready': modelValue && !busy }"
    @dragenter.prevent="onDragEnter"
    @dragover.prevent
    @dragleave.prevent="onDragLeave"
    @drop.prevent="onDrop"
  >
    <label class="file-drop-hit">
      <input
        ref="input"
        class="sr-only"
        type="file"
        :accept="acceptAttr || undefined"
        :disabled="blocked"
        @change="onChange"
      />
      <span class="file-drop-icon" aria-hidden="true">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6">
          <path
            d="M12 16V4m0 0L7.5 8.5M12 4l4.5 4.5"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
          <path d="M4 15v3a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-3" stroke-linecap="round" />
        </svg>
      </span>
      <span class="file-drop-text">
        <span class="file-drop-title">{{ modelValue ? modelValue.name : dropLabel }}</span>
        <span class="file-drop-hint">
          <template v-if="busy">{{ t('components.fileDrop.uploading') }}</template>
          <template v-else-if="modelValue">{{
            t('components.fileDrop.reselect', { size: sizeLabel })
          }}</template>
          <template v-else>{{ hint }}</template>
        </span>
      </span>
    </label>

    <button
      v-if="modelValue && !busy"
      class="file-drop-clear"
      type="button"
      :disabled="disabled"
      :aria-label="t('components.fileDrop.clearAria')"
      @click="clear"
    >
      <svg
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        stroke-width="1.8"
        aria-hidden="true"
      >
        <path d="M6 6l12 12M18 6L6 18" stroke-linecap="round" />
      </svg>
    </button>

    <div v-if="busy" class="file-drop-progress">
      <div
        class="geoip-progress-track"
        role="progressbar"
        :aria-valuenow="progress ?? undefined"
        aria-valuemin="0"
        aria-valuemax="100"
      >
        <i
          class="geoip-progress-fill"
          :class="{ 'is-indeterminate': progress === null }"
          :style="progress !== null ? { width: `${progress}%` } : undefined"
        />
      </div>
      <span class="small muted num">{{
        progress === null ? t('components.fileDrop.uploadingShort') : `${progress}%`
      }}</span>
    </div>
  </div>
</template>
