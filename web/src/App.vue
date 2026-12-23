<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, watch, watchEffect } from 'vue'
import { UNAUTHORIZED_EVENT } from './api/client'
import AppShell from './components/AppShell.vue'
import ToastHost from './components/ToastHost.vue'
import { navigate, startRouter, useRoute } from './router'
import { auth } from './stores/auth'
import { websites } from './stores/websites'
import { t } from './i18n'
import AccountView from './views/AccountView.vue'
import EventsView from './views/EventsView.vue'
import LoginView from './views/LoginView.vue'
import NotFoundView from './views/NotFoundView.vue'
import OverviewView from './views/OverviewView.vue'
import RealtimeView from './views/RealtimeView.vue'
import SessionsView from './views/SessionsView.vue'
import SettingsView from './views/SettingsView.vue'
import SystemSettingsView from './views/SystemSettingsView.vue'
import VitalsView from './views/VitalsView.vue'
import WebsitesView from './views/WebsitesView.vue'

const route = useRoute()

const isLogin = computed(() => route.value.name === 'login')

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
    case 'events':
      return EventsView
    case 'sessions':
      return SessionsView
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
  if (route.value.name !== 'login') navigate('/login', { replace: true })
}

watchEffect(() => {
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

watch(
  () => auth.state.authenticated,
  (authenticated) => {
    if (authenticated) void websites.load()
  },
)

onMounted(() => {
  startRouter()
  window.addEventListener(UNAUTHORIZED_EVENT, onUnauthorized)
  void auth.init()
})

onBeforeUnmount(() => {
  window.removeEventListener(UNAUTHORIZED_EVENT, onUnauthorized)
})
</script>

<template>
  <div v-if="!auth.state.ready" class="boot-screen">
    <span class="boot-mark" aria-hidden="true" />
    <p>{{ t('app.loading') }}</p>
  </div>

  <LoginView v-else-if="isLogin || !auth.state.authenticated" />

  <AppShell v-else>
    <!-- The settings sections share one view: switching them must not reset the
         form or restart the status polling. -->
    <component
      :is="currentView"
      :key="route.name === 'system-settings' ? 'system-settings' : route.path"
    />
  </AppShell>

  <ToastHost />
</template>
