<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import OverlayPanel from '../components/OverlayPanel.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { formatDateTime } from '../lib/format'
import { toast } from '../lib/toast'
import { navigate } from '../router'
import { auth } from '../stores/auth'
import { websites } from '../stores/websites'

const username = computed(() => auth.state.user?.username ?? '')

const profileForm = reactive({ username: '' })
const profileSaving = ref(false)
const profileError = ref<string | null>(null)

const passwordForm = reactive({ current: '', next: '', confirm: '' })
const passwordSaving = ref(false)
const passwordError = ref<string | null>(null)

const logoutAllOpen = ref(false)
const logoutAllBusy = ref(false)

const profileDirty = computed(
  () => profileForm.username.trim() !== username.value && profileForm.username.trim() !== '',
)

watch(
  username,
  (value) => {
    profileForm.username = value
  },
  { immediate: true },
)

const memberSince = computed(() => {
  const createdAt = auth.state.user?.createdAt
  return createdAt
    ? formatDateTime(createdAt * 1000, Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC')
    : ''
})

const roleLabel = computed(() => {
  const role = auth.state.user?.role
  if (!role) return ''
  return role === 'admin' ? t('account.role.admin') : role
})

async function saveProfile(): Promise<void> {
  if (profileSaving.value) return
  const next = profileForm.username.trim()
  if (!next) {
    profileError.value = t('account.username.empty')
    return
  }
  if (next === username.value) {
    profileError.value = t('account.username.unchanged')
    return
  }
  profileSaving.value = true
  profileError.value = null
  try {
    const user = await api.updateUsername(next)
    auth.setUser(user)
    toast.success(t('account.username.updated'))
  } catch (error) {
    profileError.value = errorMessage(error, 'account.username.saveFailed')
  } finally {
    profileSaving.value = false
  }
}

async function savePassword(): Promise<void> {
  if (passwordSaving.value) return
  if (!passwordForm.current) {
    passwordError.value = t('account.password.currentRequired')
    return
  }
  if (passwordForm.next.length < 8) {
    passwordError.value = t('account.password.tooShort')
    return
  }
  if (passwordForm.next !== passwordForm.confirm) {
    passwordError.value = t('account.password.mismatch')
    return
  }
  passwordSaving.value = true
  passwordError.value = null
  try {
    await api.changePassword(passwordForm.current, passwordForm.next)
    passwordForm.current = ''
    passwordForm.next = ''
    passwordForm.confirm = ''
    toast.success(t('account.password.updated'))
  } catch (error) {
    passwordError.value = errorMessage(error, 'account.password.saveFailed')
  } finally {
    passwordSaving.value = false
  }
}

function openLogoutAll(): void {
  if (logoutAllBusy.value) return
  logoutAllOpen.value = true
}

function closeLogoutAll(): void {
  if (logoutAllBusy.value) return
  logoutAllOpen.value = false
}

async function logoutAllDevices(): Promise<void> {
  if (logoutAllBusy.value) return
  logoutAllBusy.value = true
  try {
    await auth.logoutAll()
    websites.clear()
    logoutAllOpen.value = false
    navigate('/login', { replace: true })
    toast.success(t('account.sessions.loggedOut'))
  } catch (error) {
    toast.error(errorMessage(error, 'account.sessions.logoutFailed'))
  } finally {
    logoutAllBusy.value = false
  }
}
</script>

<template>
  <div class="page settings-page account-page">
    <header class="page-head">
      <div>
        <h1 class="page-title">{{ t('account.title') }}</h1>
        <p class="page-sub">{{ t('account.sub') }}</p>
      </div>
    </header>

    <section class="settings-section">
      <header class="settings-head">
        <div>
          <h2 class="section-title">{{ t('account.username.title') }}</h2>
          <p class="field-hint">{{ t('account.username.hint') }}</p>
        </div>
      </header>
      <div class="settings-body">
        <form class="settings-form" @submit.prevent="saveProfile">
          <label class="field">
            <span class="field-label">{{ t('account.username.label') }}</span>
            <input
              v-model="profileForm.username"
              class="input"
              type="text"
              maxlength="64"
              autocomplete="username"
              spellcheck="false"
            />
          </label>

          <p v-if="profileError" class="form-error" role="alert">{{ profileError }}</p>

          <div class="form-actions">
            <button
              class="btn btn-primary"
              type="submit"
              :disabled="profileSaving || !profileDirty"
            >
              {{ profileSaving ? t('common.saving') : t('account.username.save') }}
            </button>
          </div>
        </form>

        <div class="meta-footer">
          <span v-if="roleLabel">{{ t('account.role', { role: roleLabel }) }}</span>
          <span class="meta-time">{{
            memberSince ? t('account.memberSince', { time: memberSince }) : ''
          }}</span>
        </div>
      </div>
    </section>

    <section class="settings-section">
      <header class="settings-head">
        <div>
          <h2 class="section-title">{{ t('account.password.title') }}</h2>
          <p class="field-hint">{{ t('account.password.hint') }}</p>
        </div>
      </header>
      <div class="settings-body">
        <form class="settings-form" @submit.prevent="savePassword">
          <label class="field">
            <span class="field-label">{{ t('account.password.current') }}</span>
            <input
              v-model="passwordForm.current"
              class="input"
              type="password"
              autocomplete="current-password"
            />
          </label>
          <label class="field">
            <span class="field-label">{{ t('account.password.next') }}</span>
            <input
              v-model="passwordForm.next"
              class="input"
              type="password"
              autocomplete="new-password"
            />
          </label>
          <label class="field">
            <span class="field-label">{{ t('account.password.confirm') }}</span>
            <input
              v-model="passwordForm.confirm"
              class="input"
              type="password"
              autocomplete="new-password"
            />
          </label>

          <p v-if="passwordError" class="form-error" role="alert">{{ passwordError }}</p>

          <div class="form-actions">
            <button
              class="btn btn-primary"
              type="submit"
              :disabled="passwordSaving || !passwordForm.current || !passwordForm.next"
            >
              {{ passwordSaving ? t('common.saving') : t('account.password.save') }}
            </button>
          </div>
        </form>
      </div>
    </section>

    <section class="settings-section">
      <header class="settings-head">
        <div>
          <h2 class="section-title">{{ t('account.sessions.title') }}</h2>
          <p class="field-hint">{{ t('account.sessions.hint') }}</p>
        </div>
      </header>
      <div class="settings-body danger-rows">
        <div class="danger-row">
          <div>
            <p class="danger-title">{{ t('account.sessions.devicesTitle') }}</p>
            <p class="field-hint">{{ t('account.sessions.devicesHint') }}</p>
          </div>
          <button class="btn btn-sm btn-danger" type="button" @click="openLogoutAll">
            {{ t('account.sessions.logoutAll') }}
          </button>
        </div>
      </div>
    </section>

    <OverlayPanel
      :open="logoutAllOpen"
      :title="t('account.sessions.confirmTitle')"
      @close="closeLogoutAll"
    >
      <div class="confirm-body">
        <p>{{ t('account.sessions.confirmBody') }}</p>
        <p class="field-hint">{{ t('account.sessions.confirmHint') }}</p>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="logoutAllBusy" @click="closeLogoutAll">
          {{ t('common.cancel') }}
        </button>
        <button
          class="btn btn-danger"
          type="button"
          :disabled="logoutAllBusy"
          @click="logoutAllDevices"
        >
          {{ logoutAllBusy ? t('account.sessions.working') : t('account.sessions.confirm') }}
        </button>
      </template>
    </OverlayPanel>
  </div>
</template>
