<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { ApiError } from '../api/client'
import BrandMark from '../components/BrandMark.vue'
import LocaleToggle from '../components/LocaleToggle.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { navigate } from '../router'
import { auth } from '../stores/auth'

const username = ref('')
const password = ref('')
const code = ref('')
const accountName = ref('')
/** Non-null while the password step has passed and the 2FA step is active. */
const challenge = ref<string | null>(null)
const error = ref<string | null>(null)
const loading = ref(false)
const usernameInput = ref<HTMLInputElement | null>(null)
const passwordInput = ref<HTMLInputElement | null>(null)
const codeInput = ref<HTMLInputElement | null>(null)

const twoFactorStep = computed(() => challenge.value !== null)

onMounted(() => {
  usernameInput.value?.focus()
})

async function submitCredentials(): Promise<void> {
  if (loading.value || twoFactorStep.value) return
  error.value = null

  const name = username.value.trim()
  if (!name || !password.value) {
    error.value = t('auth.error.required')
    return
  }

  loading.value = true
  try {
    const result = await auth.login(name, password.value)
    password.value = ''
    if (result.twoFactorRequired) {
      if (!result.challenge) {
        error.value = t('auth.error.generic')
        return
      }
      accountName.value = name
      code.value = ''
      challenge.value = result.challenge
      await nextTick()
      codeInput.value?.focus()
      return
    }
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

async function submitCode(): Promise<void> {
  if (loading.value || !challenge.value) return
  error.value = null

  const value = code.value.trim()
  if (!value) {
    error.value = t('auth.twoFactor.codeRequired')
    return
  }

  loading.value = true
  try {
    await auth.loginTwoFactor(challenge.value, value)
    code.value = ''
    challenge.value = null
    password.value = ''
    navigate('/', { replace: true })
  } catch (err) {
    if (err instanceof ApiError && err.status === 429) {
      error.value = err.retryAfter
        ? t('auth.twoFactor.error.rateLimitRetry', { seconds: err.retryAfter })
        : t('auth.twoFactor.error.rateLimit')
    } else {
      error.value = errorMessage(err, 'auth.error.generic')
    }
  } finally {
    loading.value = false
  }
}

function backToCredentials(): void {
  if (loading.value) return
  challenge.value = null
  code.value = ''
  password.value = ''
  error.value = null
  void nextTick(() => {
    const target = passwordInput.value ?? usernameInput.value
    target?.focus()
  })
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

      <h1 class="login-title">
        {{ twoFactorStep ? t('auth.twoFactor.title') : t('auth.title') }}
      </h1>
      <p class="login-sub">
        {{ twoFactorStep ? t('auth.twoFactor.sub') : t('auth.sub') }}
      </p>

      <form v-if="!twoFactorStep" class="login-form" @submit.prevent="submitCredentials">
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
            ref="passwordInput"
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

      <form v-else class="login-form" @submit.prevent="submitCode">
        <p class="login-twofa-account">
          {{ t('auth.twoFactor.account', { username: accountName }) }}
        </p>

        <label class="field">
          <span class="field-label">{{ t('auth.twoFactor.label') }}</span>
          <input
            ref="codeInput"
            v-model="code"
            class="input"
            type="text"
            name="code"
            autocomplete="one-time-code"
            autocapitalize="characters"
            spellcheck="false"
            :placeholder="t('auth.twoFactor.placeholder')"
            :disabled="loading"
          />
        </label>

        <p class="field-hint">{{ t('auth.twoFactor.hint') }}</p>

        <p v-if="error" class="form-error" role="alert">{{ error }}</p>

        <button class="btn btn-primary login-submit" type="submit" :disabled="loading">
          {{ loading ? t('auth.twoFactor.loading') : t('auth.twoFactor.submit') }}
        </button>
        <button
          class="btn btn-ghost login-back"
          type="button"
          :disabled="loading"
          @click="backToCredentials"
        >
          {{ t('auth.twoFactor.back') }}
        </button>
      </form>

      <template v-if="!twoFactorStep">
        <p class="login-hint">{{ t('auth.hint.initial') }}</p>
        <p v-if="!auth.state.hasUsers" class="login-warning" role="alert">
          {{ t('auth.hint.missing') }}
        </p>
      </template>
    </div>
  </div>
</template>

<style scoped>
.login-twofa-account {
  margin: -8px 0 2px;
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--base75);
  color: var(--text-muted);
  font-size: 12px;
  text-align: center;
  overflow-wrap: anywhere;
}

.login-back {
  width: 100%;
}
</style>
