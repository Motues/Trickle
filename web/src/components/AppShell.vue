<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { errorMessage } from '../lib/errors'
import { SITE_NAV, usesDateRange } from '../lib/nav'
import { toast } from '../lib/toast'
import { t } from '../i18n'
import { navigate, useRoute } from '../router'
import type { RouteName } from '../router'
import { auth } from '../stores/auth'
import { websites } from '../stores/websites'
import BrandMark from './BrandMark.vue'
import CreateSiteDialog from './CreateSiteDialog.vue'
import DateRangePicker from './DateRangePicker.vue'
import LocaleToggle from './LocaleToggle.vue'
import SelectMenu from './SelectMenu.vue'
import ThemeToggle from './ThemeToggle.vue'
import TimeFormatToggle from './TimeFormatToggle.vue'

const route = useRoute()
const loggingOut = ref(false)
const createOpen = ref(false)
const userMenuOpen = ref(false)
const userMenu = ref<HTMLElement | null>(null)

const currentId = computed(() => route.value.params.id ?? '')
const currentSite = computed(() =>
  currentId.value ? (websites.find(currentId.value) ?? websites.get(currentId.value)) : undefined,
)
const siteTimezone = computed(() => currentSite.value?.timezone || 'UTC')
const showRange = computed(() => usesDateRange(route.value.name) && currentId.value !== '')
/** Routes that belong to a website, i.e. everything the "网站" tab covers. */
const SITE_ROUTES: readonly RouteName[] = [
  'websites',
  'overview',
  'realtime',
  'vitals',
  'errors',
  'events',
  'sessions',
  'utm',
  'settings',
]
const sitesActive = computed(() => SITE_ROUTES.includes(route.value.name))
const systemActive = computed(() => route.value.name === 'system-settings')
const username = computed(() => auth.state.user?.username ?? t('shell.admin'))
const initial = computed(() => (username.value.trim().charAt(0) || 'T').toUpperCase())
const siteInList = computed(() => websites.state.items.some((site) => site.id === currentId.value))

const siteNav = computed(() =>
  SITE_NAV.map((item) => ({
    ...item,
    href: currentId.value ? `#/websites/${currentId.value}${item.path}` : '#/',
    active: route.value.name === item.name,
  })),
)

const siteOptions = computed(() => {
  const options = websites.state.items.map((site) => ({ value: site.id, label: site.name }))
  if (currentSite.value && !siteInList.value) {
    options.unshift({ value: currentId.value, label: currentSite.value.name })
  }
  options.push({ value: '', label: t('shell.allSites') })
  return options
})

function switchSite(value: string): void {
  navigate(value ? `/websites/${value}` : '/')
}

function openAccount(): void {
  userMenuOpen.value = false
  navigate('/account')
}

/** Closes the account menu when a pointer lands outside of it. */
function onPointerDown(event: PointerEvent): void {
  if (!userMenuOpen.value) return
  const target = event.target
  if (target instanceof Node && userMenu.value?.contains(target)) return
  userMenuOpen.value = false
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape') userMenuOpen.value = false
}

watch(
  () => route.value.path,
  () => {
    userMenuOpen.value = false
  },
)

onMounted(() => {
  void websites.load()
  document.addEventListener('pointerdown', onPointerDown)
  document.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointerDown)
  document.removeEventListener('keydown', onKeydown)
})

async function handleLogout(): Promise<void> {
  if (loggingOut.value) return
  userMenuOpen.value = false
  loggingOut.value = true
  try {
    await auth.logout()
    websites.clear()
    navigate('/login', { replace: true })
    toast.info(t('shell.logoutSuccess'))
  } catch (error) {
    toast.error(errorMessage(error, 'shell.logoutFailed'))
  } finally {
    loggingOut.value = false
  }
}
</script>

<template>
  <div class="app-shell">
    <header class="topnav">
      <a class="topnav-brand" href="#/" :aria-label="t('shell.siteListAria')">
        <BrandMark class="logo" :size="26" />
        <span class="topnav-brand-name">Trickle</span>
      </a>

      <nav class="topnav-links" :aria-label="t('shell.mainNav')">
        <a
          href="#/"
          :class="{ selected: sitesActive }"
          :aria-current="sitesActive ? 'page' : undefined"
        >
          {{ t('shell.sites') }}
        </a>
        <a
          href="#/settings"
          :class="{ selected: systemActive }"
          :aria-current="systemActive ? 'page' : undefined"
        >
          {{ t('shell.systemSettings') }}
        </a>
      </nav>

      <div class="topnav-actions">
        <SelectMenu
          v-if="currentId"
          class="site-select"
          :model-value="currentId"
          :options="siteOptions"
          :menu-width="220"
          :aria-label="t('shell.switchSite')"
          @update:model-value="switchSite"
        />
        <button
          class="btn btn-sm topnav-new"
          type="button"
          :title="t('shell.newSite')"
          @click="createOpen = true"
        >
          <svg
            viewBox="0 0 24 24"
            width="14"
            height="14"
            fill="none"
            stroke="currentColor"
            stroke-width="2.2"
            stroke-linecap="round"
            aria-hidden="true"
          >
            <path d="M12 5v14M5 12h14" />
          </svg>
          <span class="topnav-new-label">{{ t('shell.newSite') }}</span>
        </button>
        <LocaleToggle />
        <ThemeToggle />
        <TimeFormatToggle />
        <div ref="userMenu" class="user-menu">
          <button
            class="user-trigger"
            type="button"
            aria-haspopup="menu"
            :aria-expanded="userMenuOpen"
            @click="userMenuOpen = !userMenuOpen"
          >
            <span class="user-avatar" aria-hidden="true">{{ initial }}</span>
            <span class="user-name" :title="username">{{ username }}</span>
            <svg
              class="user-chevron"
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
          <Transition name="menu-pop">
            <div
              v-if="userMenuOpen"
              class="user-popover"
              role="menu"
              :aria-label="t('shell.accountMenuAria')"
            >
              <button class="user-item" type="button" role="menuitem" @click="openAccount">
                {{ t('shell.accountSettings') }}
              </button>
              <button
                class="user-item"
                type="button"
                role="menuitem"
                :disabled="loggingOut"
                @click="handleLogout"
              >
                {{ loggingOut ? t('shell.loggingOut') : t('shell.logout') }}
              </button>
            </div>
          </Transition>
        </div>
      </div>
    </header>

    <main class="app-main">
      <div class="container">
        <header v-if="currentId" class="site-head">
          <div class="site-head-main">
            <h1 class="site-title">{{ currentSite?.name ?? t('shell.siteLoading') }}</h1>
            <span v-if="currentSite?.domain" class="site-domain">{{ currentSite.domain }}</span>
          </div>
          <div class="site-head-actions">
            <div id="site-head-filter-slot" class="site-head-filter-slot"></div>
            <div id="site-head-export-slot" class="site-head-export-slot"></div>
            <DateRangePicker v-if="showRange" :timezone="siteTimezone" />
          </div>
        </header>

        <nav v-if="currentId" class="site-tabs" :aria-label="t('shell.siteNavAria')">
          <a
            v-for="item in siteNav"
            :key="item.name"
            :href="item.href"
            :class="{ active: item.active }"
            :aria-current="item.active ? 'page' : undefined"
          >
            {{ t(item.labelKey) }}
          </a>
        </nav>

        <div id="site-filter-bar-slot" class="site-filter-bar-slot"></div>

        <slot />
      </div>
    </main>

    <CreateSiteDialog :open="createOpen" @close="createOpen = false" />
  </div>
</template>
