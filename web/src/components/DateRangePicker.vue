<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, useId, watch } from 'vue'
import {
  addMonths,
  addMonthsClamped,
  combineDayAndMinutes,
  dateFieldValue,
  dateKey,
  dateTimeFieldValue,
  minutesOfDay,
  monthMatrix,
  monthTitle,
  parseTimeInput,
  shiftDay,
  startOfDay,
  startOfMonth,
  timeFieldValue,
} from '../lib/date-picker'
import { formatDateTimeMinute } from '../lib/format'
import type { RangePreset } from '../lib/range'
import {
  RANGE_PRESETS,
  currentRange,
  customRange,
  rangePreset,
  setCustomRange,
  setRangePreset,
} from '../lib/range'
import SelectMenu from './SelectMenu.vue'

const WEEKDAYS = ['一', '二', '三', '四', '五', '六', '日'] as const
const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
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
const startTimeInput = ref(timeFieldValue(draftStart.value))
const endTimeInput = ref(timeFieldValue(draftEnd.value))
const activeEndpoint = ref<'start' | 'end'>('start')
const viewMonth = ref(startOfMonth(draftStart.value))
const focusedKey = ref(dateKey(new Date(draftStart.value)))
const error = ref<string | null>(null)

const summary = computed(
  () =>
    `${formatDateTimeMinute(currentRange.value.startAt, browserZone)} – ${formatDateTimeMinute(
      currentRange.value.endAt,
      browserZone,
    )}`,
)

const rangeText = computed(
  () => `${dateTimeFieldValue(customRange.value.startAt)} – ${dateTimeFieldValue(customRange.value.endAt)}`,
)

const visibleMonths = computed(() =>
  narrow.value
    ? [viewMonth.value]
    : [viewMonth.value, addMonths(viewMonth.value, 1)],
)
const monthGrids = computed(() => visibleMonths.value.map((month) => monthMatrix(month)))
const startKey = computed(() => dateKey(new Date(draftStart.value)))
const endKey = computed(() => dateKey(new Date(draftEnd.value)))
const rangeTitle = computed(() => {
  const first = visibleMonths.value[0]
  if (visibleMonths.value.length === 1) return monthTitle(first)
  const second = visibleMonths.value[1]
  if (first.getFullYear() === second.getFullYear()) {
    return `${first.getFullYear()}年${first.getMonth() + 1}月 – ${second.getMonth() + 1}月`
  }
  return `${monthTitle(first)} – ${monthTitle(second)}`
})

function syncTimeInputs(): void {
  startTimeInput.value = timeFieldValue(draftStart.value)
  endTimeInput.value = timeFieldValue(draftEnd.value)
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
  viewMonth.value = startOfMonth(draftStart.value)
  focusedKey.value = dateKey(new Date(draftStart.value))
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
    error.value = `请输入有效的${endpoint === 'start' ? '开始' : '结束'}时间（HH:mm）`
    return false
  }

  const base = new Date(endpoint === 'start' ? draftStart.value : draftEnd.value)
  const next = combineDayAndMinutes(base, minutes)
  if (endpoint === 'start') {
    draftStart.value = next
    startTimeInput.value = timeFieldValue(next)
  } else {
    draftEnd.value = next
    endTimeInput.value = timeFieldValue(next)
  }
  error.value = null
  return true
}

function activeMinutes(endpoint: 'start' | 'end'): number {
  const raw = endpoint === 'start' ? startTimeInput.value : endTimeInput.value
  return (
    parseTimeInput(raw) ??
    minutesOfDay(endpoint === 'start' ? draftStart.value : draftEnd.value)
  )
}

function selectDay(day: Date): void {
  const endpoint = activeEndpoint.value
  const value = combineDayAndMinutes(day, activeMinutes(endpoint))
  if (endpoint === 'start') {
    draftStart.value = value
    startTimeInput.value = timeFieldValue(value)
    activeEndpoint.value = 'end'
  } else {
    draftEnd.value = value
    endTimeInput.value = timeFieldValue(value)
    activeEndpoint.value = 'start'
  }
  focusedKey.value = dateKey(day)
  ensureVisible(day)
  error.value = null
}

function setEndNow(): void {
  const now = Date.now()
  draftEnd.value = now
  endTimeInput.value = timeFieldValue(now)
  activeEndpoint.value = 'end'
  focusedKey.value = dateKey(new Date(now))
  ensureVisible(new Date(now))
  error.value = null
}

function ensureVisible(date: Date): void {
  const index = date.getFullYear() * 12 + date.getMonth()
  const firstIndex = viewMonth.value.getFullYear() * 12 + viewMonth.value.getMonth()
  const lastIndex = firstIndex + visibleMonths.value.length - 1
  if (index < firstIndex) {
    viewMonth.value = startOfMonth(date.getTime())
  } else if (index > lastIndex) {
    viewMonth.value = addMonths(
      startOfMonth(date.getTime()),
      -(visibleMonths.value.length - 1),
    )
  }
}

function onNarrowChange(event: MediaQueryListEvent): void {
  narrow.value = event.matches
  if (event.matches) {
    ensureVisible(new Date(`${focusedKey.value}T00:00:00`))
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
  const mondayOffset = (day.getDay() + 6) % 7
  let target: Date | null = null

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
  const milliseconds = new Date(`${cellKey}T00:00:00`).getTime()
  return (
    milliseconds > startOfDay(draftStart.value) && milliseconds < startOfDay(draftEnd.value)
  )
}

function dayLabel(day: Date): string {
  const key = dateKey(day)
  const parts = [`${day.getFullYear()}年${day.getMonth() + 1}月${day.getDate()}日`]
  if (key === startKey.value) parts.push('开始')
  if (key === endKey.value) parts.push('结束')
  if (key === dateKey(new Date())) parts.push('今天')
  return parts.join('，')
}

function applyCustomRange(): void {
  if (!commitTime('start') || !commitTime('end')) return

  const result = setCustomRange(draftStart.value, draftEnd.value)
  if (result === 'order') {
    error.value = '结束时间必须晚于开始时间'
    return
  }
  if (result === 'span') {
    error.value = '时间范围不能超过 5 年'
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
    <label class="sr-only" for="range-preset">时间范围</label>
    <SelectMenu
      id="range-preset"
      class="range-select"
      size="sm"
      :model-value="rangePreset"
      :options="RANGE_PRESETS"
      :menu-width="168"
      aria-label="时间范围"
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
      :title="`自定义时间范围：${rangeText}`"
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
          aria-label="自定义时间范围"
          tabindex="-1"
          @keydown="onPopoverKeydown"
        >
          <div class="calendar-scroll">
            <div class="calendar-nav">
              <div class="calendar-nav-group">
                <button
                  class="calendar-icon-btn"
                  type="button"
                  aria-label="上一年"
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
                  aria-label="上个月"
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
                  aria-label="下个月"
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
                  aria-label="下一年"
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
                <button
                  type="button"
                  class="calendar-endpoint-main"
                  @click="setActive('start')"
                >
                  <span class="calendar-endpoint-label">开始</span>
                  <span class="calendar-endpoint-date num">{{ dateFieldValue(draftStart) }}</span>
                </button>
                <label class="calendar-time-field">
                  <span class="sr-only">开始时间</span>
                  <input
                    v-model="startTimeInput"
                    class="calendar-time-input"
                    type="text"
                    inputmode="numeric"
                    maxlength="5"
                    aria-label="开始时间（HH:mm）"
                    @focus="setActive('start')"
                    @blur="commitTime('start')"
                    @keydown.enter.prevent="commitTime('start')"
                  />
                </label>
              </div>

              <div class="calendar-endpoint" :class="{ 'is-active': activeEndpoint === 'end' }">
                <button type="button" class="calendar-endpoint-main" @click="setActive('end')">
                  <span class="calendar-endpoint-label">结束</span>
                  <span class="calendar-endpoint-date num">{{ dateFieldValue(draftEnd) }}</span>
                </button>
                <label class="calendar-time-field">
                  <span class="sr-only">结束时间</span>
                  <input
                    v-model="endTimeInput"
                    class="calendar-time-input"
                    type="text"
                    inputmode="numeric"
                    maxlength="5"
                    aria-label="结束时间（HH:mm）"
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
                :key="month.getFullYear() * 12 + month.getMonth()"
                class="calendar-month"
                :class="{ 'calendar-month--secondary': index === 1 }"
              >
                <h3 class="calendar-month-title">{{ monthTitle(month) }}</h3>
                <div class="calendar-weekdays" aria-hidden="true">
                  <span v-for="label in WEEKDAYS" :key="label" class="calendar-weekday">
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
                title="将结束时间设为现在"
                @click="setEndNow"
              >
                现在
              </button>
              <p v-if="error" class="calendar-error" role="alert">{{ error }}</p>
              <p v-else class="calendar-hint">时间按浏览器时区 {{ browserZone }} 显示</p>
            </div>
            <div class="calendar-actions">
              <button class="btn btn-sm btn-ghost" type="button" @click="closePicker(true)">
                取消
              </button>
              <button
                class="btn btn-sm btn-primary calendar-apply"
                type="button"
                @click="applyCustomRange"
              >
                应用
              </button>
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>
