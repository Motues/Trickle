<script setup lang="ts" generic="T extends string | number">
import { computed, nextTick, onBeforeUnmount, ref, useId, watch } from 'vue'
import { t } from '../i18n'

interface SelectOption {
  value: T
  label: string
  description?: string
  disabled?: boolean
}

const props = withDefaults(
  defineProps<{
    modelValue: T
    options: readonly SelectOption[]
    id?: string
    ariaLabel?: string
    placeholder?: string
    size?: 'sm' | 'md'
    disabled?: boolean
    /** Minimum popup width in px; the trigger width is used when larger. */
    menuWidth?: number
  }>(),
  {
    id: undefined,
    ariaLabel: undefined,
    // Resolved in a computed so the default follows the active language.
    placeholder: '',
    size: 'md',
    disabled: false,
    menuWidth: 0,
  },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: T): void
  (e: 'change', value: T): void
}>()

const uid = useId().replace(/[^a-zA-Z0-9_-]/g, '')
const menuId = `select-menu-${uid}`
const root = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)
const popover = ref<HTMLElement | null>(null)
const open = ref(false)
const activeIndex = ref(-1)
const placement = ref<'top' | 'bottom'>('bottom')
const popoverStyle = ref<Record<string, string>>({})

const selectedIndex = computed(() =>
  props.options.findIndex((option) => String(option.value) === String(props.modelValue)),
)
const selected = computed(() =>
  selectedIndex.value >= 0 ? props.options[selectedIndex.value] : undefined,
)
const placeholderText = computed(() => props.placeholder || t('components.select.placeholder'))

function optionId(index: number): string {
  return `${menuId}-option-${index}`
}

function firstEnabledIndex(): number {
  return props.options.findIndex((option) => !option.disabled)
}

function lastEnabledIndex(): number {
  for (let index = props.options.length - 1; index >= 0; index--) {
    if (!props.options[index].disabled) return index
  }
  return -1
}

function updatePosition(): void {
  const element = trigger.value
  if (!element) return

  const rect = element.getBoundingClientRect()
  const padding = 8
  const gap = 6
  const viewportWidth = document.documentElement.clientWidth
  const viewportHeight = document.documentElement.clientHeight
  const width = Math.min(Math.max(rect.width, props.menuWidth), viewportWidth - padding * 2)
  const left = Math.min(Math.max(padding, rect.left), viewportWidth - width - padding)

  // Prefer opening below, but flip above when there is clearly more room.
  const estimatedHeight = Math.min(320, props.options.length * 34 + 8)
  const spaceBelow = viewportHeight - rect.bottom - padding
  const spaceAbove = rect.top - padding
  const openBelow = spaceBelow >= estimatedHeight || spaceBelow >= spaceAbove
  const available = Math.max(96, (openBelow ? spaceBelow : spaceAbove) - gap)

  placement.value = openBelow ? 'bottom' : 'top'
  const style: Record<string, string> = {
    left: `${Math.round(left)}px`,
    width: `${Math.round(width)}px`,
    maxHeight: `${Math.min(320, available)}px`,
  }
  if (openBelow) {
    style.top = `${Math.round(rect.bottom + gap)}px`
  } else {
    style.bottom = `${Math.round(viewportHeight - rect.top + gap)}px`
  }
  popoverStyle.value = style
}

function scrollActiveIntoView(): void {
  const index = activeIndex.value
  if (index < 0) return
  document.getElementById(optionId(index))?.scrollIntoView({ block: 'nearest' })
}

function setActive(index: number): void {
  activeIndex.value = index
  void nextTick(scrollActiveIntoView)
}

function moveActive(delta: number): void {
  const count = props.options.length
  if (count === 0) return

  let index = activeIndex.value
  for (let step = 0; step < count; step++) {
    index = (index + delta + count) % count
    if (!props.options[index].disabled) {
      setActive(index)
      return
    }
  }
}

function openMenu(): void {
  if (props.disabled || open.value) return
  activeIndex.value = selectedIndex.value >= 0 ? selectedIndex.value : firstEnabledIndex()
  open.value = true
  updatePosition()
  void nextTick(scrollActiveIntoView)
}

function closeMenu(focusTrigger = false): void {
  if (!open.value) return
  open.value = false
  if (focusTrigger) void nextTick(() => trigger.value?.focus())
}

function choose(index: number): void {
  const option = props.options[index]
  if (!option || option.disabled) return
  if (String(option.value) !== String(props.modelValue)) {
    emit('update:modelValue', option.value)
    emit('change', option.value)
  }
  closeMenu(true)
}

function onTriggerClick(): void {
  if (open.value) closeMenu()
  else openMenu()
}

let typeBuffer = ''
let typeTimer: ReturnType<typeof setTimeout> | undefined

function typeAhead(character: string): void {
  typeBuffer += character.toLowerCase()
  if (typeTimer) clearTimeout(typeTimer)
  typeTimer = setTimeout(() => {
    typeBuffer = ''
  }, 600)

  const index = props.options.findIndex(
    (option) => !option.disabled && option.label.toLowerCase().startsWith(typeBuffer),
  )
  if (index >= 0) setActive(index)
}

function onTriggerKeydown(event: KeyboardEvent): void {
  if (event.isComposing) return

  switch (event.key) {
    case 'ArrowDown':
    case 'ArrowUp': {
      event.preventDefault()
      if (!open.value) {
        openMenu()
        return
      }
      moveActive(event.key === 'ArrowDown' ? 1 : -1)
      return
    }
    case 'Home':
      if (!open.value) return
      event.preventDefault()
      setActive(firstEnabledIndex())
      return
    case 'End':
      if (!open.value) return
      event.preventDefault()
      setActive(lastEnabledIndex())
      return
    case 'Enter':
    case ' ': {
      event.preventDefault()
      if (!open.value) openMenu()
      else if (activeIndex.value >= 0) choose(activeIndex.value)
      return
    }
    case 'Escape':
      if (!open.value) return
      event.preventDefault()
      // Keep a parent dialog from closing at the same time.
      event.stopPropagation()
      closeMenu(true)
      return
    case 'Tab':
      closeMenu()
      return
    default:
      if (
        !open.value ||
        event.key.length !== 1 ||
        event.metaKey ||
        event.ctrlKey ||
        event.altKey
      ) {
        return
      }
      typeAhead(event.key)
  }
}

function onPointerDown(event: PointerEvent): void {
  const target = event.target
  if (!(target instanceof Node)) return
  if (root.value?.contains(target) || popover.value?.contains(target)) return
  closeMenu()
}

function onOptionHover(index: number): void {
  if (!props.options[index]?.disabled) activeIndex.value = index
}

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

watch(
  () => props.modelValue,
  () => {
    if (open.value) activeIndex.value = selectedIndex.value
  },
)

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointerDown, true)
  window.removeEventListener('resize', updatePosition)
  window.removeEventListener('scroll', updatePosition, true)
  if (typeTimer) clearTimeout(typeTimer)
  // The popover is teleported to <body>; drop it explicitly if the page is torn
  // down while it is still open.
  popover.value?.remove()
})
</script>

<template>
  <div
    ref="root"
    class="select-menu"
    :class="[`select-menu--${size}`, { 'is-open': open, 'is-disabled': disabled }]"
  >
    <button
      :id="id"
      ref="trigger"
      type="button"
      class="select-trigger"
      role="combobox"
      aria-haspopup="listbox"
      :aria-expanded="open"
      :aria-controls="open ? menuId : undefined"
      :aria-activedescendant="open && activeIndex >= 0 ? optionId(activeIndex) : undefined"
      :aria-label="ariaLabel"
      :disabled="disabled"
      @click="onTriggerClick"
      @keydown="onTriggerKeydown"
    >
      <span class="select-value" :class="{ 'is-placeholder': !selected }">
        {{ selected?.label ?? placeholderText }}
      </span>
      <svg
        class="select-chevron"
        viewBox="0 0 24 24"
        width="14"
        height="14"
        fill="none"
        stroke="currentColor"
        stroke-width="2"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <path d="M6 9l6 6 6-6" />
      </svg>
    </button>

    <Teleport to="body">
      <div
        v-if="open"
        :id="menuId"
        ref="popover"
        class="select-popover"
        :data-placement="placement"
        :style="popoverStyle"
        role="listbox"
        :aria-label="ariaLabel"
        tabindex="-1"
      >
        <ul class="select-options" role="presentation">
          <li
            v-for="(option, index) in options"
            :id="optionId(index)"
            :key="String(option.value)"
            class="select-option"
            :class="{
              'is-active': index === activeIndex,
              'is-selected': index === selectedIndex,
              'is-disabled': option.disabled,
            }"
            role="option"
            :aria-selected="index === selectedIndex"
            :aria-disabled="option.disabled || undefined"
            @click="choose(index)"
            @pointermove="onOptionHover(index)"
          >
            <span class="select-option-text">
              <span class="select-option-label">{{ option.label }}</span>
              <span v-if="option.description" class="select-option-description">
                {{ option.description }}
              </span>
            </span>
            <svg
              v-if="index === selectedIndex"
              class="select-check"
              viewBox="0 0 24 24"
              width="15"
              height="15"
              fill="none"
              stroke="currentColor"
              stroke-width="2.2"
              stroke-linecap="round"
              stroke-linejoin="round"
              aria-hidden="true"
            >
              <path d="M20 6L9 17l-5-5" />
            </svg>
          </li>
        </ul>
      </div>
    </Teleport>
  </div>
</template>
