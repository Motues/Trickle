<script setup lang="ts">
import { ref } from 'vue'
import { api } from '../api/client'
import BrandMark from '../components/BrandMark.vue'
import LocaleToggle from '../components/LocaleToggle.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { navigate } from '../router'
import { auth } from '../stores/auth'

const current = ref('')
const next = ref('')
const confirm = ref('')
const saving = ref(false)
const error = ref<string | null>(null)

async function submit(): Promise<void> {
  if (saving.value) return
  error.value = null
  if (!current.value || !next.value) {
    error.value = t('auth.forcePassword.required')
    return
  }
  if (next.value.length < 8) {
    error.value = t('auth.forcePassword.tooShort')
    return
  }
  if (next.value !== confirm.value) {
    error.value = t('auth.forcePassword.mismatch')
    return
  }
  saving.value = true
  try {
    await api.changePassword(current.value, next.value)
    await auth.init(true)
    current.value = ''
    next.value = ''
    confirm.value = ''
  } catch (err) {
    error.value = errorMessage(err, 'errors.fallback')
  } finally {
    saving.value = false
  }
}

async function signOut(): Promise<void> {
  if (saving.value) return
  saving.value = true
  try {
    await auth.logout()
    navigate('/login', { replace: true })
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="login-screen">
    <div class="login-locale">
      <LocaleToggle />
    </div>
    <div class="login-card">
      <div class="login-brand">
        <BrandMark class="login-mark" :size="34" />
        <p class="login-brand-name">Trickle</p>
      </div>

      <h1 class="login-title">{{ t('auth.forcePassword.title') }}</h1>
      <p class="login-sub">{{ t('auth.forcePassword.sub') }}</p>
      <p class="login-hint" role="note">{{ t('auth.forcePassword.notice') }}</p>

      <form class="login-form" @submit.prevent="submit">
        <label class="field">
          <span class="field-label">{{ t('auth.forcePassword.current') }}</span>
          <input
            v-model="current"
            class="input"
            type="password"
            name="current-password"
            autocomplete="current-password"
            :disabled="saving"
          />
        </label>

        <label class="field">
          <span class="field-label">{{ t('auth.forcePassword.next') }}</span>
          <input
            v-model="next"
            class="input"
            type="password"
            name="new-password"
            autocomplete="new-password"
            :disabled="saving"
          />
        </label>

        <label class="field">
          <span class="field-label">{{ t('auth.forcePassword.confirm') }}</span>
          <input
            v-model="confirm"
            class="input"
            type="password"
            name="confirm-password"
            autocomplete="new-password"
            :disabled="saving"
          />
        </label>

        <p v-if="error" class="form-error" role="alert">{{ error }}</p>

        <button class="btn btn-primary login-submit" type="submit" :disabled="saving">
          {{ saving ? t('auth.forcePassword.saving') : t('auth.forcePassword.save') }}
        </button>
        <button class="btn btn-ghost" type="button" :disabled="saving" @click="signOut">
          {{ t('auth.forcePassword.logout') }}
        </button>
      </form>
    </div>
  </div>
</template>
