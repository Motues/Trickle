<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { locale, localeTag, t } from '../i18n'
import type { MessageKey } from '../i18n'
import {
  addMonths,
  addMonthsClamped,
  combineDayAndMinutes,
  dateKey,
  dateTimeFieldValue,
  monthMatrix,
  monthTitle,
  parseTimeInput,
  shiftDay,
  startOfMonth,
  timeFieldValue,
  weekdayLabels,
  zonedCalendarDate,
  zonedDateKey,
} from '../lib/date-picker'

const props = withDefaults(
  defineProps<{
    modelValue: number | null
    id?: string
    ariaLabel?: string
    disabled?: boolean
    /** IANA time zone used to display and parse the wall time; defaults to the browser zone. */
    timezone?: string
  }>(),
  {
    id: undefined,
    ariaLabel: undefined,
    disabled: false,
    timezone: undefined,
  },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: number | null): void
}>()

const INVALID_TIME_KEY: MessageKey = 'components.dateTimePicker.invalidTime'

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const triggerId = props.id ?? `datetime-picker-${uid}`
const popoverId = `datetime-picker-popover-${uid}`
const timeInputId = `${popoverId}-time`
const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
const zone = computed(() => props.timezone?.trim() || browserZone)

const root = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const popover = ref<HTMLElement | null>(null)
const timeInputEl = ref<HTMLInputElement | null>(null)
const open = ref(false)
const popoverStyle = ref<Record<string, string>>({})

const initialNow = Date.now()
const draftDay = ref(zonedCalendarDate(initialNow, zone.value))
const timeInput = ref(timeFieldValue(initialNow, zone.value))
const viewMonth = ref(startOfMonth(initialNow, zone.value))
const focusedKey = ref(zonedDateKey(initialNow, zone.value))
const errorKey = ref<MessageKey | null>(null)

const displayText = computed(() => {
  const value = props.modelValue
  if (value === null || !Number.isFinite(value)) return ''
  return dateTimeFieldValue(value, zone.value)
})

const triggerLabel = computed(() => {
  const base = props.ariaLabel?.trim()
  if (!base) return displayText.value || t('components.dateTimePicker.aria')
  const value = displayText.value || t('components.dateTimePicker.placeholder')
  return `${base}${locale.value === 'en' ? ': ' : '：'}${value}`
})

const popoverLabel = computed(() => props.ariaLabel?.trim() || t('components.dateTimePicker.aria'))
const cells = computed(() => monthMatrix(viewMonth.value, zone.value))
const weekdays = computed(() => weekdayLabels())
const monthLabel = computed(() => monthTitle(viewMonth.value))
const draftKey = computed(() => dateKey(draftDay.value))
const errorText = computed(() => (errorKey.value ? t(errorKey.value) : ''))

function updatePosition(): void {
  const element = trigger.value
  if (!element) return

  const rect = element.getBoundingClientRect()
  const padding = 8
  const gap = 8
  const viewportWidth = document.documentElement.clientWidth
  const viewportHeight = document.documentElement.clientHeight
  const width = Math.max(0, Math.min(320, viewportWidth - padding * 2))
  const height = popover.value?.offsetHeight ?? 420
  const spaceBelow = viewportHeight - rect.bottom - padding
  const spaceAbove = rect.top - padding
  const openBelow = spaceBelow >= height || spaceBelow >= spaceAbove
  const maxLeft = Math.max(padding, viewportWidth - width - padding)
  const left = Math.min(Math.max(padding, rect.left), maxLeft)
  const style: Record<string, string> = {
    left: `${Math.round(left)}px`,
    width: `${Math.round(width)}px`,
  }

  if (openBelow) {
    const top = Math.round(rect.bottom + gap)
    style.top = `${top}px`
    style.maxHeight = `${Math.max(160, viewportHeight - top - padding)}px`
  } else {
    style.bottom = `${Math.round(viewportHeight - rect.top + gap)}px`
    style.maxHeight = `${Math.max(160, rect.top - gap - padding)}px`
  }
  popoverStyle.value = style
}

function syncDraft(instant: number): void {
  draftDay.value = zonedCalendarDate(instant, zone.value)
  timeInput.value = timeFieldValue(instant, zone.value)
  viewMonth.value = startOfMonth(instant, zone.value)
  focusedKey.value = zonedDateKey(instant, zone.value)
  errorKey.value = null
}

function openPicker(): void {
  if (props.disabled || open.value) return
  const base =
    props.modelValue !== null && Number.isFinite(props.modelValue) ? props.modelValue : Date.now()
  syncDraft(base)
  updatePosition()
  open.value = true
  void nextTick(() => {
    updatePosition()
    popover.value?.focus()
  })
}

function closePicker(focusTrigger = true): void {
  if (!open.value) return
  open.value = false
  errorKey.value = null
  if (focusTrigger) void nextTick(() => trigger.value?.focus())
}

function togglePicker(): void {
  if (open.value) closePicker(true)
  else openPicker()
}

function onTriggerKeydown(event: KeyboardEvent): void {
  if (props.disabled) return
  if (event.key === 'ArrowDown' && !open.value) {
    event.preventDefault()
    openPicker()
    return
  }
  if (event.key === 'Escape' && open.value) {
    event.preventDefault()
    event.stopPropagation()
    closePicker(true)
  }
}

function onPopoverKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  event.preventDefault()
  event.stopPropagation()
  closePicker(true)
}

function validateTimeInput(): void {
  if (parseTimeInput(timeInput.value) === null) {
    errorKey.value = INVALID_TIME_KEY
  } else if (errorKey.value === INVALID_TIME_KEY) {
    errorKey.value = null
  }
}

function setNow(): void {
  const now = Date.now()
  draftDay.value = zonedCalendarDate(now, zone.value)
  timeInput.value = timeFieldValue(now, zone.value)
  viewMonth.value = startOfMonth(now, zone.value)
  focusedKey.value = zonedDateKey(now, zone.value)
  errorKey.value = null
}

function clearValue(): void {
  emit('update:modelValue', null)
  closePicker(true)
}

function applyValue(): void {
  const minutes = parseTimeInput(timeInput.value)
  if (minutes === null) {
    errorKey.value = INVALID_TIME_KEY
    timeInputEl.value?.focus()
    return
  }
  errorKey.value = null
  emit('update:modelValue', combineDayAndMinutes(draftDay.value, minutes, zone.value))
  closePicker(true)
}

function ensureVisible(day: Date): boolean {
  const month = addMonths(day, 0)
  if (month.getTime() === viewMonth.value.getTime()) return false
  viewMonth.value = month
  return true
}

function selectDay(day: Date): void {
  draftDay.value = day
  focusedKey.value = dateKey(day)
  if (!ensureVisible(day)) return
  const key = dateKey(day)
  void nextTick(() => {
    popover.value?.querySelector<HTMLElement>(`[data-date-key="${key}"]`)?.focus()
  })
}

function focusDate(day: Date): void {
  const key = dateKey(day)
  focusedKey.value = key
  ensureVisible(day)
  void nextTick(() => {
    popover.value?.querySelector<HTMLElement>(`[data-date-key="${key}"]`)?.focus()
  })
}

function shiftView(months: number): void {
  viewMonth.value = addMonths(viewMonth.value, months)
  focusedKey.value = dateKey(viewMonth.value)
}

function dayLabel(day: Date): string {
  const key = dateKey(day)
  let dayText: string
  try {
    dayText = new Intl.DateTimeFormat(localeTag(), {
      year: 'numeric',
      month: 'long',
      day: 'numeric',
      timeZone: 'UTC',
    }).format(day)
  } catch {
    dayText = key
  }
  const parts = [dayText]
  if (key === zonedDateKey(Date.now(), zone.value)) parts.push(t('components.dateTimePicker.today'))
  return parts.join(locale.value === 'en' ? ', ' : '，')
}

function onDayKeydown(event: KeyboardEvent, day: Date): void {
  const mondayOffset = (day.getUTCDay() + 6) % 7
  let target: Date

  switch (event.key) {
    case 'ArrowLeft':
      target = shiftDay(day, -1)
      break
    case 'ArrowRight':
      target = shiftDay(day, 1)
      break
    case 'ArrowUp':
      target = shiftDay(day, -7)
      break
    case 'ArrowDown':
      target = shiftDay(day, 7)
      break
    case 'Home':
      target = shiftDay(day, -mondayOffset)
      break
    case 'End':
      target = shiftDay(day, 6 - mondayOffset)
      break
    case 'PageUp':
      target = addMonthsClamped(day, event.shiftKey ? -12 : -1)
      break
    case 'PageDown':
      target = addMonthsClamped(day, event.shiftKey ? 12 : 1)
      break
    case 'Enter':
    case ' ':
      event.preventDefault()
      selectDay(day)
      return
    default:
      return
  }

  event.preventDefault()
  focusDate(target)
}

function onPointerDown(event: PointerEvent): void {
  const target = event.target
  if (!(target instanceof Node)) return
  if (root.value?.contains(target) || popover.value?.contains(target)) return
  closePicker(false)
}

watch(timeInput, (value) => {
  if (errorKey.value === INVALID_TIME_KEY && parseTimeInput(value) !== null) {
    errorKey.value = null
  }
})

watch(
  open,
  (isOpen) => {
    if (isOpen) {
      document.addEventListener('pointerdown', onPointerDown, true)
      window.addEventListener('resize', updatePosition)
      window.addEventListener('scroll', updatePosition, true)
      return
    }
    document.removeEventListener('pointerdown', onPointerDown, true)
    window.removeEventListener('resize', updatePosition)
    window.removeEventListener('scroll', updatePosition, true)
  },
  { flush: 'post' },
)

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointerDown, true)
  window.removeEventListener('resize', updatePosition)
  window.removeEventListener('scroll', updatePosition, true)
})
</script>

<template>
  <div ref="root" class="datetime-picker">
    <button
      :id="triggerId"
      ref="trigger"
      type="button"
      class="input dtp-trigger"
      :class="{ 'dtp-trigger--empty': !displayText }"
      aria-haspopup="dialog"
      :aria-expanded="open"
      :aria-controls="open ? popoverId : undefined"
      :aria-label="triggerLabel"
      :disabled="disabled"
      @click="togglePicker"
      @keydown="onTriggerKeydown"
    >
      <span class="dtp-trigger-text num">{{
        displayText || t('components.dateTimePicker.placeholder')
      }}</span>
      <svg
        class="dtp-trigger-icon"
        viewBox="0 0 24 24"
        width="15"
        height="15"
        fill="none"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linecap="round"
        aria-hidden="true"
      >
        <rect x="4" y="5.5" width="16" height="15" rx="2" />
        <path d="M8 3.5v4M16 3.5v4M4 10h16" />
      </svg>
    </button>

    <Teleport to="body">
      <Transition name="calendar-pop">
        <div
          v-if="open"
          :id="popoverId"
          ref="popover"
          class="calendar-popover dtp-popover"
          :style="popoverStyle"
          role="dialog"
          aria-modal="false"
          :aria-label="popoverLabel"
          tabindex="-1"
          @keydown="onPopoverKeydown"
        >
          <div class="calendar-scroll">
            <div class="calendar-nav">
              <div class="calendar-nav-group">
                <button
                  class="calendar-icon-btn"
                  type="button"
                  :aria-label="t('components.dateTimePicker.prevYear')"
                  @click="shiftView(-12)"
                >
                  <svg
                    viewBox="0 0 24 24"
                    width="15"
                    height="15"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <path d="M11 17l-5-5 5-5M18 17l-5-5 5-5" />
                  </svg>
                </button>
                <button
                  class="calendar-icon-btn"
                  type="button"
                  :aria-label="t('components.dateTimePicker.prevMonth')"
                  @click="shiftView(-1)"
                >
                  <svg
                    viewBox="0 0 24 24"
                    width="15"
                    height="15"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <path d="M15 18l-6-6 6-6" />
                  </svg>
                </button>
              </div>
              <span class="calendar-nav-title">{{ monthLabel }}</span>
              <div class="calendar-nav-group">
                <button
                  class="calendar-icon-btn"
                  type="button"
                  :aria-label="t('components.dateTimePicker.nextMonth')"
                  @click="shiftView(1)"
                >
                  <svg
                    viewBox="0 0 24 24"
                    width="15"
                    height="15"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <path d="M9 6l6 6-6 6" />
                  </svg>
                </button>
                <button
                  class="calendar-icon-btn"
                  type="button"
                  :aria-label="t('components.dateTimePicker.nextYear')"
                  @click="shiftView(12)"
                >
                  <svg
                    viewBox="0 0 24 24"
                    width="15"
                    height="15"
                    fill="none"
                    stroke="currentColor"
                    stroke-width="2"
                    stroke-linecap="round"
                    stroke-linejoin="round"
                    aria-hidden="true"
                  >
                    <path d="M13 7l5 5-5 5M6 7l5 5-5 5" />
                  </svg>
                </button>
              </div>
            </div>

            <div class="calendar-endpoint dtp-time-row">
              <label class="dtp-time-label" :for="timeInputId">{{
                t('components.dateTimePicker.timeLabel')
              }}</label>
              <input
                :id="timeInputId"
                ref="timeInputEl"
                v-model="timeInput"
                class="calendar-time-input dtp-time-input"
                type="text"
                inputmode="numeric"
                maxlength="5"
                autocomplete="off"
                :aria-label="t('components.dateTimePicker.timeLabel')"
                :aria-invalid="errorKey === INVALID_TIME_KEY ? 'true' : undefined"
                @blur="validateTimeInput"
                @keydown.enter.prevent="applyValue"
              />
              <button type="button" class="calendar-now dtp-now" @click="setNow">
                {{ t('components.dateTimePicker.now') }}
              </button>
            </div>

            <section class="calendar-month">
              <div class="calendar-weekdays" aria-hidden="true">
                <span v-for="label in weekdays" :key="label" class="calendar-weekday">
                  {{ label }}
                </span>
              </div>
              <div class="calendar-grid">
                <button
                  v-for="cell in cells"
                  :key="cell.key"
                  type="button"
                  class="calendar-day"
                  :class="{
                    'is-outside': !cell.inCurrentMonth,
                    'is-today': cell.isToday,
                    'is-start': cell.key === draftKey,
                    'is-end': cell.key === draftKey,
                  }"
                  :data-date-key="cell.key"
                  :tabindex="cell.key === focusedKey ? 0 : -1"
                  :aria-label="dayLabel(cell.date)"
                  :aria-pressed="cell.key === draftKey"
                  @click="selectDay(cell.date)"
                  @keydown="onDayKeydown($event, cell.date)"
                >
                  {{ cell.day }}
                </button>
              </div>
            </section>
          </div>

          <div class="calendar-footer dtp-footer">
            <p v-if="errorText" class="calendar-error" role="alert">{{ errorText }}</p>
            <p v-else class="calendar-hint dtp-hint">
              {{ t('components.dateTimePicker.timezone', { zone }) }}
            </p>
            <div class="calendar-actions dtp-actions">
              <button type="button" class="btn btn-sm btn-ghost" @click="clearValue">
                {{ t('components.dateTimePicker.clear') }}
              </button>
              <button type="button" class="btn btn-sm btn-ghost" @click="closePicker(true)">
                {{ t('components.dateTimePicker.cancel') }}
              </button>
              <button type="button" class="btn btn-sm btn-primary" @click="applyValue">
                {{ t('components.dateTimePicker.apply') }}
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
.datetime-picker {
  min-width: 0;
}

.dtp-trigger {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 100%;
  text-align: left;
  cursor: pointer;
  appearance: none;
}

.dtp-trigger--empty .dtp-trigger-text {
  color: var(--text-subtle);
}

.dtp-trigger-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dtp-trigger-icon {
  flex: none;
  color: var(--text-muted);
}

.dtp-trigger:disabled {
  cursor: not-allowed;
}

.dtp-popover {
  width: 320px;
}

.dtp-time-row {
  margin-bottom: 12px;
}

.dtp-time-label {
  flex: 0 0 auto;
  color: var(--text-muted);
  font-size: 12px;
}

.dtp-time-input {
  width: 64px;
  height: 30px;
  font-size: 13px;
}

.dtp-now {
  margin-left: auto;
}

.dtp-footer {
  flex-direction: column;
  align-items: stretch;
  gap: 8px;
}

.dtp-hint {
  white-space: normal;
}

.dtp-actions {
  justify-content: flex-end;
}
</style>
