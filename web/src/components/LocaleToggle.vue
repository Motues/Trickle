<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { LOCALE_LABELS, LOCALES, locale, setLocale, t } from '../i18n'
import type { Locale } from '../i18n'
import { toast } from '../lib/toast'

const open = ref(false)
const root = ref<HTMLElement | null>(null)

function choose(next: Locale): void {
  setLocale(next)
  // Toasts carry already-rendered copy; drop them instead of leaving a
  // mixed-language stack on screen.
  toast.clear()
  open.value = false
}

/** Closes the menu when a pointer lands outside of it. */
function onPointerDown(event: PointerEvent): void {
  if (!open.value) return
  if (event.target instanceof Node && root.value?.contains(event.target)) return
  open.value = false
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') open.value = false
}

onMounted(() => {
  document.addEventListener('pointerdown', onPointerDown)
  document.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointerDown)
  document.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div ref="root" class="locale-menu">
    <button
      class="icon-btn locale-trigger"
      type="button"
      aria-haspopup="menu"
      :aria-expanded="open"
      :aria-label="t('shell.languageMenu')"
      :title="t('shell.language')"
      @click="open = !open"
    >
      <svg
        viewBox="0 0 24 24"
        width="18"
        height="18"
        fill="none"
        stroke="currentColor"
        stroke-width="1.8"
        stroke-linecap="round"
        stroke-linejoin="round"
        aria-hidden="true"
      >
        <circle cx="12" cy="12" r="9" />
        <path
          d="M3 12h18M12 3c2.5 2.6 3.8 5.6 3.8 9S14.5 18.4 12 21c-2.5-2.6-3.8-5.6-3.8-9S9.5 5.6 12 3Z"
        />
      </svg>
    </button>

    <Transition name="menu-pop">
      <div v-if="open" class="locale-popover" role="menu" :aria-label="t('shell.languageMenu')">
        <button
          v-for="item in LOCALES"
          :key="item"
          class="user-item locale-item"
          type="button"
          role="menuitemradio"
          :aria-checked="locale === item"
          @click="choose(item)"
        >
          <span>{{ LOCALE_LABELS[item] }}</span>
          <svg
            v-if="locale === item"
            viewBox="0 0 24 24"
            width="14"
            height="14"
            fill="none"
            stroke="currentColor"
            stroke-width="2.2"
            stroke-linecap="round"
            stroke-linejoin="round"
            aria-hidden="true"
          >
            <path d="M5 12.5l4.5 4.5L19 7.5" />
          </svg>
        </button>
      </div>
    </Transition>
  </div>
</template>
