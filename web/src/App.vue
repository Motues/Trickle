<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch, watchEffect } from 'vue'
import { UNAUTHORIZED_EVENT } from './api/client'
import AppShell from './components/AppShell.vue'
import ToastHost from './components/ToastHost.vue'
import { navigate, startRouter, useRoute } from './router'
import { auth } from './stores/auth'
import { websites } from './stores/websites'
import { t } from './i18n'
import { startRangeAutoRefresh } from './lib/range'
import AccountView from './views/AccountView.vue'
import AiTrafficView from './views/AiTrafficView.vue'
import EventsView from './views/EventsView.vue'
import ErrorsView from './views/ErrorsView.vue'
import ForcePasswordChangeView from './views/ForcePasswordChangeView.vue'
import LoginView from './views/LoginView.vue'
import NotFoundView from './views/NotFoundView.vue'
import OverviewView from './views/OverviewView.vue'
import RealtimeView from './views/RealtimeView.vue'
import ReportsView from './views/ReportsView.vue'
import SessionsView from './views/SessionsView.vue'
import SettingsView from './views/SettingsView.vue'
import ShareView from './views/ShareView.vue'
import SystemSettingsView from './views/SystemSettingsView.vue'
import UtmView from './views/UtmView.vue'
import VitalsView from './views/VitalsView.vue'
import VisitorView from './views/VisitorView.vue'
import WebsitesView from './views/WebsitesView.vue'

const route = useRoute()

let stopRangeAutoRefresh: (() => void) | null = null

const isLogin = computed(() => route.value.name === 'login')
/** Public read-only share route: no admin session, shell or redirect. */
const isShare = computed(() => route.value.name === 'share')

const currentView = computed(() => {
  switch (route.value.name) {
    case 'websites':
      return WebsitesView
    case 'overview':
      return OverviewView
    case 'realtime':
      return RealtimeView
    case 'vitals':
      return VitalsView
    case 'errors':
      return ErrorsView
    case 'events':
      return EventsView
    case 'sessions':
      return SessionsView
    case 'utm':
      return UtmView
    case 'ai':
      return AiTrafficView
    case 'visitors':
      return VisitorView
    case 'reports':
      return ReportsView
    case 'settings':
      return SettingsView
    case 'account':
      return AccountView
    case 'system-settings':
      return SystemSettingsView
    default:
      return NotFoundView
  }
})

function onUnauthorized(): void {
  auth.reset()
  websites.clear()
  if (route.value.name !== 'login' && route.value.name !== 'share') {
    navigate('/login', { replace: true })
  }
}

watchEffect(() => {
  // Public share pages must render without a dashboard login.
  if (isShare.value) return
  if (!auth.state.ready) return
  const name = route.value.name
  if (!auth.state.authenticated && name !== 'login') {
    navigate('/login', { replace: true })
    return
  }
  if (auth.state.authenticated && name === 'login') {
    navigate('/', { replace: true })
  }
})

// Leaving a public share page for an admin route starts the session check
// that was skipped while the share page was open.
watch(isShare, (share) => {
  if (!share && !auth.state.ready) void auth.init()
})

watch(
  () => [auth.state.authenticated, auth.state.user?.mustChangePassword] as const,
  ([authenticated, mustChange]) => {
    if (authenticated && !mustChange) void websites.load()
  },
)

onMounted(() => {
  startRouter()
  stopRangeAutoRefresh = startRangeAutoRefresh()
  window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized)
  if (!isShare.value) void auth.init()
})

onBeforeUnmount(() => {
  stopRangeAutoRefresh?.()
  stopRangeAutoRefresh = null
  window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized)
})
</script>

<template>
  <ShareView v-if="isShare" :token="route.params.token ?? ''" />

  <template v-else>
    <div v-if="!auth.state.ready" class="boot-screen">
      <span class="boot-mark" aria-hidden="true" />
      <p>{{ t('app.loading') }}</p>
    </div>

    <LoginView
      v-else-if="!auth.state.authenticated || (isLogin && !auth.state.user?.mustChangePassword)"
    />

    <ForcePasswordChangeView v-else-if="auth.state.user?.mustChangePassword" />

    <AppShell v-else>
      <!-- The settings sections share one view: switching them must not reset the
           form or restart the status polling. -->
      <component
        :is="currentView"
        :key="route.name === 'system-settings' ? 'system-settings' : route.path"
      />
    </AppShell>
  </template>

  <ToastHost />
</template>
