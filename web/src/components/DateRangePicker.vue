<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import {
  addMonths,
  addMonthsClamped,
  combineDayAndMinutes,
  dateFieldValue,
  dateKey,
  minutesOfDay,
  monthMatrix,
  monthTitle,
  parseDateKey,
  parseTimeInput,
  shiftDay,
  startOfMonth,
  timeFieldValue,
  weekdayLabels,
  zonedCalendarDate,
  zonedDateKey,
} from '../lib/date-picker'
import { formatRangeLabel } from '../lib/format'
import type { RangePreset } from '../lib/range'
import {
  currentRange,
  customRange,
  rangePreset,
  rangePresets,
  setCustomRange,
  setRangePreset,
} from '../lib/range'
import { locale, localeTag, t } from '../i18n'
import SelectMenu from './SelectMenu.vue'

const props = defineProps<{ timezone: string }>()
const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const popoverId = `range-calendar-${uid}`
const narrowQuery =
  typeof window.matchMedia === 'function' ? window.matchMedia('(max-width: 720px)') : null
const narrow = ref(narrowQuery?.matches ?? false)

const root = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const popover = ref<HTMLElement | null>(null)
const open = ref(false)
const popoverStyle = ref<Record<string, string>>({})

const draftStart = ref(customRange.value.startAt)
const draftEnd = ref(customRange.value.endAt)
const startTimeInput = ref(timeFieldValue(draftStart.value, props.timezone))
const endTimeInput = ref(timeFieldValue(draftEnd.value, props.timezone))
const activeEndpoint = ref<'start' | 'end'>('start')
const viewMonth = ref(startOfMonth(draftStart.value, props.timezone))
const focusedKey = ref(zonedDateKey(draftStart.value, props.timezone))
const error = ref<string | null>(null)

const summary = computed(() =>
  formatRangeLabel(currentRange.value.startAt, currentRange.value.endAt, props.timezone),
)

const rangeText = computed(() =>
  formatRangeLabel(customRange.value.startAt, customRange.value.endAt, props.timezone),
)

const visibleMonths = computed(() =>
  narrow.value ? [viewMonth.value] : [viewMonth.value, addMonths(viewMonth.value, 1)],
)
const monthGrids = computed(() =>
  visibleMonths.value.map((month) => monthMatrix(month, props.timezone)),
)
const startKey = computed(() => zonedDateKey(draftStart.value, props.timezone))
const endKey = computed(() => zonedDateKey(draftEnd.value, props.timezone))
const rangeTitle = computed(() => {
  const first = visibleMonths.value[0]
  if (visibleMonths.value.length === 1) return monthTitle(first)
  const second = visibleMonths.value[1]
  if (first.getUTCFullYear() === second.getUTCFullYear()) {
    const tag = localeTag()
    try {
      const firstLabel = new Intl.DateTimeFormat(tag, {
        year: 'numeric',
        month: 'long',
        timeZone: 'UTC',
      }).format(first)
      const secondLabel = new Intl.DateTimeFormat(tag, {
        month: 'long',
        timeZone: 'UTC',
      }).format(second)
      return `${firstLabel} – ${secondLabel}`
    } catch {
      return `${monthTitle(first)} – ${monthTitle(second)}`
    }
  }
  return `${monthTitle(first)} – ${monthTitle(second)}`
})

function syncTimeInputs(): void {
  startTimeInput.value = timeFieldValue(draftStart.value, props.timezone)
  endTimeInput.value = timeFieldValue(draftEnd.value, props.timezone)
}

function syncDraft(startAt: number, endAt: number): void {
  draftStart.value = startAt
  draftEnd.value = endAt
  syncTimeInputs()
}

function updatePosition(): void {
  const element = trigger.value
  if (!element) return

  const rect = element.getBoundingClientRect()
  const padding = 8
  const gap = 8
  const viewportWidth = document.documentElement.clientWidth
  const viewportHeight = document.documentElement.clientHeight
  const width = Math.min(640, viewportWidth - padding * 2)
  const height = popover.value?.offsetHeight ?? 560
  const spaceBelow = viewportHeight - rect.bottom - padding
  const spaceAbove = rect.top - padding
  const openBelow = spaceBelow >= height || spaceBelow >= spaceAbove
  const left = Math.min(Math.max(padding, rect.right - width), viewportWidth - width - padding)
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

function openPicker(): void {
  syncDraft(customRange.value.startAt, customRange.value.endAt)
  activeEndpoint.value = 'start'
  viewMonth.value = startOfMonth(draftStart.value, props.timezone)
  focusedKey.value = zonedDateKey(draftStart.value, props.timezone)
  error.value = null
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
  error.value = null
  if (focusTrigger) void nextTick(() => trigger.value?.focus())
}

function togglePicker(): void {
  if (open.value) closePicker()
  else openPicker()
}

function onPresetChange(value: RangePreset): void {
  if (value === 'custom') {
    setRangePreset(value)
    openPicker()
    return
  }
  closePicker(false)
  setRangePreset(value)
}

function setActive(endpoint: 'start' | 'end'): void {
  activeEndpoint.value = endpoint
  error.value = null
}

function commitTime(endpoint: 'start' | 'end'): boolean {
  const raw = endpoint === 'start' ? startTimeInput.value : endTimeInput.value
  const minutes = parseTimeInput(raw)
  if (minutes === null) {
    error.value =
      endpoint === 'start' ? t('dateRange.error.startTime') : t('dateRange.error.endTime')
    return false
  }

  const base = zonedCalendarDate(
    endpoint === 'start' ? draftStart.value : draftEnd.value,
    props.timezone,
  )
  const next = combineDayAndMinutes(base, minutes, props.timezone)
  if (endpoint === 'start') {
    draftStart.value = next
    startTimeInput.value = timeFieldValue(next, props.timezone)
  } else {
    draftEnd.value = next
    endTimeInput.value = timeFieldValue(next, props.timezone)
  }
  error.value = null
  return true
}

function activeMinutes(endpoint: 'start' | 'end'): number {
  const raw = endpoint === 'start' ? startTimeInput.value : endTimeInput.value
  return (
    parseTimeInput(raw) ??
    minutesOfDay(endpoint === 'start' ? draftStart.value : draftEnd.value, props.timezone)
  )
}

function selectDay(day: Date): void {
  const endpoint = activeEndpoint.value
  const value = combineDayAndMinutes(day, activeMinutes(endpoint), props.timezone)
  if (endpoint === 'start') {
    draftStart.value = value
    startTimeInput.value = timeFieldValue(value, props.timezone)
    activeEndpoint.value = 'end'
  } else {
    draftEnd.value = value
    endTimeInput.value = timeFieldValue(value, props.timezone)
    activeEndpoint.value = 'start'
  }
  focusedKey.value = dateKey(day)
  ensureVisible(day)
  error.value = null
}

function setEndNow(): void {
  const now = Date.now()
  draftEnd.value = now
  endTimeInput.value = timeFieldValue(now, props.timezone)
  activeEndpoint.value = 'end'
  focusedKey.value = zonedDateKey(now, props.timezone)
  ensureVisible(zonedCalendarDate(now, props.timezone))
  error.value = null
}

function ensureVisible(date: Date): void {
  const month = addMonths(date, 0)
  const index = month.getUTCFullYear() * 12 + month.getUTCMonth()
  const firstIndex = viewMonth.value.getUTCFullYear() * 12 + viewMonth.value.getUTCMonth()
  const lastIndex = firstIndex + visibleMonths.value.length - 1
  if (index < firstIndex) {
    viewMonth.value = month
  } else if (index > lastIndex) {
    viewMonth.value = addMonths(month, -(visibleMonths.value.length - 1))
  }
}

function onNarrowChange(event: MediaQueryListEvent): void {
  narrow.value = event.matches
  if (event.matches) {
    ensureVisible(parseDateKey(focusedKey.value))
  }
  void nextTick(() => {
    if (open.value) updatePosition()
  })
}

function shiftView(months: number): void {
  viewMonth.value = addMonths(viewMonth.value, months)
  focusedKey.value = dateKey(viewMonth.value)
}

function focusDate(date: Date): void {
  const key = dateKey(date)
  focusedKey.value = key
  ensureVisible(date)
  void nextTick(() => {
    popover.value?.querySelector<HTMLElement>(`[data-date-key="${key}"]`)?.focus()
  })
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

function inRange(cellKey: string): boolean {
  if (draftEnd.value <= draftStart.value) return false
  return cellKey > startKey.value && cellKey < endKey.value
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
    dayText = dateKey(day)
  }
  const parts = [dayText]
  if (key === startKey.value) parts.push(t('dateRange.start'))
  if (key === endKey.value) parts.push(t('dateRange.end'))
  if (key === zonedDateKey(Date.now(), props.timezone)) parts.push(t('dateRange.today'))
  return parts.join(locale.value === 'en' ? ', ' : '，')
}

function applyCustomRange(): void {
  if (!commitTime('start') || !commitTime('end')) return

  const result = setCustomRange(draftStart.value, draftEnd.value)
  if (result === 'order') {
    error.value = t('dateRange.error.order')
    return
  }
  if (result === 'span') {
    error.value = t('dateRange.error.span')
    return
  }
  closePicker(true)
}

function onPointerDown(event: PointerEvent): void {
  const target = event.target
  if (!(target instanceof Node)) return
  if (root.value?.contains(target) || popover.value?.contains(target)) return
  closePicker(false)
}

function onPopoverKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  event.preventDefault()
  event.stopPropagation()
  closePicker(true)
}

watch(customRange, (value) => {
  if (!open.value) syncDraft(value.startAt, value.endAt)
})

watch(
  () => props.timezone,
  () => {
    error.value = null
    if (!open.value) {
      syncDraft(customRange.value.startAt, customRange.value.endAt)
      return
    }
    syncTimeInputs()
    viewMonth.value = startOfMonth(draftStart.value, props.timezone)
    focusedKey.value = zonedDateKey(draftStart.value, props.timezone)
  },
)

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

onMounted(() => {
  narrowQuery?.addEventListener('change', onNarrowChange)
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointerDown, true)
  window.removeEventListener('resize', updatePosition)
  window.removeEventListener('scroll', updatePosition, true)
  narrowQuery?.removeEventListener('change', onNarrowChange)
})
</script>

<template>
  <div ref="root" class="range-picker">
    <label class="sr-only" for="range-preset">{{ t('dateRange.aria') }}</label>
    <SelectMenu
      id="range-preset"
      class="range-select"
      size="sm"
      :model-value="rangePreset"
      :options="rangePresets()"
      :menu-width="168"
      :aria-label="t('dateRange.aria')"
      @update:model-value="onPresetChange"
    />

    <button
      v-if="rangePreset === 'custom'"
      ref="trigger"
      type="button"
      class="range-trigger"
      aria-haspopup="dialog"
      :aria-expanded="open"
      :aria-controls="open ? popoverId : undefined"
      :title="t('dateRange.customTitle', { range: rangeText })"
      @click="togglePicker"
    >
      <svg
        class="range-trigger-icon"
        viewBox="0 0 24 24"
        width="14"
        height="14"
        fill="none"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linecap="round"
        aria-hidden="true"
      >
        <rect x="4" y="5.5" width="16" height="15" rx="2" />
        <path d="M8 3.5v4M16 3.5v4M4 10h16" />
      </svg>
      <span class="range-trigger-text num">{{ rangeText }}</span>
      <svg
        class="range-trigger-chevron"
        viewBox="0 0 24 24"
        width="12"
        height="12"
        fill="none"
        stroke="currentColor"
        stroke-width="2.2"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="M6 9l6 6 6-6" />
      </svg>
    </button>
    <span v-else class="range-summary num">{{ summary }}</span>

    <Teleport to="body">
      <Transition name="calendar-pop">
        <div
          v-if="open"
          :id="popoverId"
          ref="popover"
          class="calendar-popover"
          :style="popoverStyle"
          role="dialog"
          aria-modal="false"
          :aria-label="t('dateRange.customAria')"
          tabindex="-1"
          @keydown="onPopoverKeydown"
        >
          <div class="calendar-scroll">
            <div class="calendar-nav">
              <div class="calendar-nav-group">
                <button
                  class="calendar-icon-btn"
                  type="button"
                  :aria-label="t('dateRange.prevYear')"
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
                  :aria-label="t('dateRange.prevMonth')"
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
              <span class="calendar-nav-title">{{ rangeTitle }}</span>
              <div class="calendar-nav-group">
                <button
                  class="calendar-icon-btn"
                  type="button"
                  :aria-label="t('dateRange.nextMonth')"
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
                  :aria-label="t('dateRange.nextYear')"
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

            <div class="calendar-endpoints">
              <div class="calendar-endpoint" :class="{ 'is-active': activeEndpoint === 'start' }">
                <button type="button" class="calendar-endpoint-main" @click="setActive('start')">
                  <span class="calendar-endpoint-label">{{ t('dateRange.start') }}</span>
                  <span class="calendar-endpoint-date num">{{
                    dateFieldValue(draftStart, timezone)
                  }}</span>
                </button>
                <label class="calendar-time-field">
                  <span class="sr-only">{{ t('dateRange.startLabel') }}</span>
                  <input
                    v-model="startTimeInput"
                    class="calendar-time-input"
                    type="text"
                    inputmode="numeric"
                    maxlength="5"
                    :aria-label="t('dateRange.startTime')"
                    @focus="setActive('start')"
                    @blur="commitTime('start')"
                    @keydown.enter.prevent="commitTime('start')"
                  />
                </label>
              </div>

              <div class="calendar-endpoint" :class="{ 'is-active': activeEndpoint === 'end' }">
                <button type="button" class="calendar-endpoint-main" @click="setActive('end')">
                  <span class="calendar-endpoint-label">{{ t('dateRange.end') }}</span>
                  <span class="calendar-endpoint-date num">{{
                    dateFieldValue(draftEnd, timezone)
                  }}</span>
                </button>
                <label class="calendar-time-field">
                  <span class="sr-only">{{ t('dateRange.endLabel') }}</span>
                  <input
                    v-model="endTimeInput"
                    class="calendar-time-input"
                    type="text"
                    inputmode="numeric"
                    maxlength="5"
                    :aria-label="t('dateRange.endTime')"
                    @focus="setActive('end')"
                    @blur="commitTime('end')"
                    @keydown.enter.prevent="commitTime('end')"
                  />
                </label>
              </div>
            </div>

            <div class="calendar-months">
              <section
                v-for="(month, index) in visibleMonths"
                :key="month.getUTCFullYear() * 12 + month.getUTCMonth()"
                class="calendar-month"
                :class="{ 'calendar-month--secondary': index === 1 }"
              >
                <h3 class="calendar-month-title">{{ monthTitle(month) }}</h3>
                <div class="calendar-weekdays" aria-hidden="true">
                  <span v-for="label in weekdayLabels()" :key="label" class="calendar-weekday">
                    {{ label }}
                  </span>
                </div>
                <div class="calendar-grid">
                  <button
                    v-for="cell in monthGrids[index]"
                    :key="cell.key"
                    type="button"
                    class="calendar-day"
                    :class="{
                      'is-outside': !cell.inCurrentMonth,
                      'is-today': cell.isToday,
                      'is-in-range': inRange(cell.key),
                      'is-start': cell.key === startKey,
                      'is-end': cell.key === endKey,
                    }"
                    :data-date-key="cell.key"
                    :tabindex="cell.key === focusedKey ? 0 : -1"
                    :aria-label="dayLabel(cell.date)"
                    :aria-pressed="cell.key === startKey || cell.key === endKey"
                    @click="selectDay(cell.date)"
                    @keydown="onDayKeydown($event, cell.date)"
                  >
                    {{ cell.day }}
                  </button>
                </div>
              </section>
            </div>
          </div>

          <div class="calendar-footer">
            <div class="calendar-footer-info">
              <button
                class="calendar-now"
                type="button"
                :title="t('dateRange.setEndNow')"
                @click="setEndNow"
              >
                {{ t('dateRange.now') }}
              </button>
              <p v-if="error" class="calendar-error" role="alert">{{ error }}</p>
              <p v-else class="calendar-hint">
                {{ t('dateRange.timezone', { zone: timezone }) }}
              </p>
            </div>
            <div class="calendar-actions">
              <button class="btn btn-sm btn-ghost" type="button" @click="closePicker(true)">
                {{ t('dateRange.cancel') }}
              </button>
              <button
                class="btn btn-sm btn-primary calendar-apply"
                type="button"
                @click="applyCustomRange"
              >
                {{ t('dateRange.apply') }}
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
