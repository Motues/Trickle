<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ApiError } from '../api/client'
import BrandMark from '../components/BrandMark.vue'
import LocaleToggle from '../components/LocaleToggle.vue'
import { t } from '../i18n'
import { navigate } from '../router'
import { auth } from '../stores/auth'

const username = ref('')
const password = ref('')
const error = ref<string | null>(null)
const loading = ref(false)
const usernameInput = ref<HTMLInputElement | null>(null)

onMounted(() => {
  usernameInput.value?.focus()
})

async function submit(): Promise<void> {
  if (loading.value) return
  error.value = null

  const name = username.value.trim()
  if (!name || !password.value) {
    error.value = t('auth.error.required')
    return
  }

  loading.value = true
  try {
    await auth.login(name, password.value)
    password.value = ''
    navigate('/', { replace: true })
  } catch (err) {
    if (err instanceof ApiError) {
      if (err.status === 429) {
        error.value = err.retryAfter
          ? t('auth.error.rateLimitRetry', { seconds: err.retryAfter })
          : t('auth.error.rateLimit')
      } else if (err.status === 401) {
        error.value = t('auth.error.invalid')
      } else if (err.status === 0) {
        error.value = t('auth.error.network')
      } else {
        error.value = err.message
      }
    } else {
      error.value = t('auth.error.generic')
    }
  } finally {
    loading.value = false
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

      <h1 class="login-title">{{ t('auth.title') }}</h1>
      <p class="login-sub">{{ t('auth.sub') }}</p>

      <form class="login-form" @submit.prevent="submit">
        <label class="field">
          <span class="field-label">{{ t('auth.username') }}</span>
          <input
            ref="usernameInput"
            v-model="username"
            class="input"
            type="text"
            name="username"
            autocomplete="username"
            spellcheck="false"
            :disabled="loading"
          />
        </label>

        <label class="field">
          <span class="field-label">{{ t('auth.password') }}</span>
          <input
            v-model="password"
            class="input"
            type="password"
            name="password"
            autocomplete="current-password"
            :disabled="loading"
          />
        </label>

        <p v-if="error" class="form-error" role="alert">{{ error }}</p>

        <button class="btn btn-primary login-submit" type="submit" :disabled="loading">
          {{ loading ? t('auth.loading') : t('auth.submit') }}
        </button>
      </form>

      <p class="login-hint">{{ t('auth.hint.initial') }}</p>
      <p v-if="!auth.state.hasUsers" class="login-warning" role="alert">
        {{ t('auth.hint.missing') }}
      </p>
    </div>
  </div>
</template>
