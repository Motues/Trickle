<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, api } from '../api/client'
import type { TwoFactorProof, TwoFactorSetup, TwoFactorStatus } from '../api/types'
import OverlayPanel from '../components/OverlayPanel.vue'
import { t } from '../i18n'
import type { MessageKey } from '../i18n'
import { copyText } from '../lib/clipboard'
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

// -- two-factor authentication --------------------------------------------

type TwoFactorStage =
  'closed' | 'setup-password' | 'setup-verify' | 'regenerate-proof' | 'disable-proof' | 'recovery'

const twoFactor = ref<TwoFactorStatus | null>(null)
const twoFactorLoading = ref(false)
const twoFactorError = ref<string | null>(null)
let twoFactorLoadId = 0

const twoFactorStage = ref<TwoFactorStage>('closed')
const twoFactorProofPassword = ref('')
const twoFactorProofCode = ref('')
const twoFactorSetup = ref<TwoFactorSetup | null>(null)
const twoFactorCodes = ref<string[]>([])
const twoFactorPanelError = ref<string | null>(null)
const twoFactorPanelBusy = ref(false)
const setupCodeInput = ref<HTMLInputElement | null>(null)
const copyCodesButton = ref<HTMLButtonElement | null>(null)

const twoFactorPanelOpen = computed(() => twoFactorStage.value !== 'closed')

const twoFactorStatusLabel = computed(() => {
  const status = twoFactor.value
  if (!status) return ''
  if (status.enabled) return t('account.twoFactor.status.enabled')
  if (status.pending) return t('account.twoFactor.status.pending')
  return t('account.twoFactor.status.disabled')
})

const twoFactorBadgeClass = computed(() => {
  const status = twoFactor.value
  if (!status) return 'badge'
  if (status.enabled) return 'badge'
  if (status.pending) return 'badge twofa-badge-pending'
  return 'badge badge-muted'
})

const twoFactorPanelTitle = computed(() => {
  switch (twoFactorStage.value) {
    case 'setup-password':
    case 'setup-verify':
      return t('account.twoFactor.setupTitle')
    case 'regenerate-proof':
      return t('account.twoFactor.regenerateTitle')
    case 'disable-proof':
      return t('account.twoFactor.disableTitle')
    case 'recovery':
      return t('account.twoFactor.recoveryTitle')
    default:
      return ''
  }
})

const twoFactorProofSubmitLabel = computed(() => {
  if (twoFactorStage.value === 'disable-proof') {
    return twoFactorPanelBusy.value
      ? t('account.twoFactor.disabling')
      : t('account.twoFactor.disableSubmit')
  }
  return twoFactorPanelBusy.value
    ? t('account.twoFactor.regenerating')
    : t('account.twoFactor.regenerateSubmit')
})

function formatTwoFactorError(error: unknown, fallback: MessageKey): string {
  if (error instanceof ApiError && error.status === 429) {
    return error.retryAfter
      ? t('account.twoFactor.rateLimitRetry', { seconds: error.retryAfter })
      : t('account.twoFactor.rateLimit')
  }
  return errorMessage(error, fallback)
}

async function loadTwoFactor(): Promise<void> {
  const requestId = ++twoFactorLoadId
  twoFactorError.value = null
  twoFactorLoading.value = true
  try {
    const status = await api.twoFactorStatus()
    if (requestId !== twoFactorLoadId) return
    twoFactor.value = status
  } catch (error) {
    if (requestId !== twoFactorLoadId) return
    twoFactorError.value = formatTwoFactorError(error, 'account.twoFactor.loadFailed')
  } finally {
    if (requestId === twoFactorLoadId) twoFactorLoading.value = false
  }
}

/** Applies a known post-mutation state and invalidates any in-flight load. */
function applyTwoFactorStatus(status: TwoFactorStatus): void {
  twoFactorLoadId += 1
  twoFactor.value = status
  twoFactorLoading.value = false
  twoFactorError.value = null
}

function openTwoFactorPanel(stage: TwoFactorStage): void {
  if (twoFactorPanelBusy.value) return
  twoFactorPanelError.value = null
  twoFactorProofPassword.value = ''
  twoFactorProofCode.value = ''
  twoFactorSetup.value = null
  twoFactorCodes.value = []
  twoFactorStage.value = stage
}

function closeTwoFactorPanel(): void {
  if (twoFactorPanelBusy.value) return
  const stage = twoFactorStage.value
  twoFactorStage.value = 'closed'
  twoFactorPanelError.value = null
  twoFactorProofPassword.value = ''
  twoFactorProofCode.value = ''
  twoFactorSetup.value = null
  // The recovery codes are only held in component state while the panel is
  // open; closing it (or confirming they were saved) drops them for good.
  twoFactorCodes.value = []
  if (stage === 'recovery' || stage === 'setup-verify') void loadTwoFactor()
}

function focusCopyCodes(): void {
  void nextTick(() => copyCodesButton.value?.focus())
}

async function submitSetupPassword(): Promise<void> {
  if (twoFactorPanelBusy.value || twoFactorStage.value !== 'setup-password') return
  const currentPassword = twoFactorProofPassword.value
  if (!currentPassword) {
    twoFactorPanelError.value = t('account.twoFactor.passwordRequired')
    return
  }
  twoFactorPanelBusy.value = true
  twoFactorPanelError.value = null
  let focusCode = false
  try {
    twoFactorSetup.value = await api.setupTwoFactor(currentPassword)
    twoFactorProofPassword.value = ''
    twoFactorProofCode.value = ''
    twoFactorStage.value = 'setup-verify'
    focusCode = true
  } catch (error) {
    twoFactorPanelError.value = formatTwoFactorError(error, 'account.twoFactor.setupFailed')
  } finally {
    twoFactorPanelBusy.value = false
  }
  if (focusCode) {
    await nextTick()
    setupCodeInput.value?.focus()
  }
}

async function submitSetupCode(): Promise<void> {
  if (
    twoFactorPanelBusy.value ||
    twoFactorStage.value !== 'setup-verify' ||
    !twoFactorSetup.value
  ) {
    return
  }
  const code = twoFactorProofCode.value.trim()
  if (!code) {
    twoFactorPanelError.value = t('account.twoFactor.verifyCodeRequired')
    return
  }
  twoFactorPanelBusy.value = true
  twoFactorPanelError.value = null
  let enteredRecovery = false
  try {
    const result = await api.enableTwoFactor(code)
    twoFactorSetup.value = null
    twoFactorProofCode.value = ''
    twoFactorCodes.value = result.recoveryCodes
    applyTwoFactorStatus({
      enabled: true,
      pending: false,
      recoveryCodesRemaining: result.recoveryCodes.length,
    })
    twoFactorStage.value = 'recovery'
    toast.success(t('account.twoFactor.enabledToast'))
    enteredRecovery = true
  } catch (error) {
    twoFactorPanelError.value = formatTwoFactorError(error, 'account.twoFactor.enableFailed')
  } finally {
    twoFactorPanelBusy.value = false
  }
  if (enteredRecovery) focusCopyCodes()
}

async function submitProofAction(): Promise<void> {
  if (twoFactorPanelBusy.value) return
  const stage = twoFactorStage.value
  if (stage !== 'regenerate-proof' && stage !== 'disable-proof') return
  const currentPassword = twoFactorProofPassword.value
  const code = twoFactorProofCode.value.trim()
  if (!currentPassword && !code) {
    twoFactorPanelError.value = t('account.twoFactor.proofRequired')
    return
  }
  const proof: TwoFactorProof = {
    ...(currentPassword ? { currentPassword } : {}),
    ...(code ? { code } : {}),
  }
  twoFactorPanelBusy.value = true
  twoFactorPanelError.value = null
  let enteredRecovery = false
  try {
    if (stage === 'regenerate-proof') {
      const result = await api.regenerateRecoveryCodes(proof)
      twoFactorProofPassword.value = ''
      twoFactorProofCode.value = ''
      twoFactorCodes.value = result.recoveryCodes
      applyTwoFactorStatus({
        enabled: true,
        pending: false,
        recoveryCodesRemaining: result.recoveryCodes.length,
      })
      twoFactorStage.value = 'recovery'
      toast.success(t('account.twoFactor.regeneratedToast'))
      enteredRecovery = true
    } else {
      await api.disableTwoFactor(proof)
      twoFactorProofPassword.value = ''
      twoFactorProofCode.value = ''
      twoFactorCodes.value = []
      applyTwoFactorStatus({ enabled: false, pending: false, recoveryCodesRemaining: 0 })
      twoFactorStage.value = 'closed'
      toast.success(t('account.twoFactor.disabledToast'))
      void loadTwoFactor()
    }
  } catch (error) {
    twoFactorPanelError.value = formatTwoFactorError(
      error,
      stage === 'regenerate-proof'
        ? 'account.twoFactor.regenerateFailed'
        : 'account.twoFactor.disableFailed',
    )
  } finally {
    twoFactorPanelBusy.value = false
  }
  if (enteredRecovery) focusCopyCodes()
}

async function copySecret(): Promise<void> {
  const secret = twoFactorSetup.value?.secret
  if (!secret) return
  const ok = await copyText(secret)
  if (ok) toast.success(t('account.twoFactor.secretCopied'))
  else toast.error(t('account.twoFactor.copyFailed'))
}

async function copyRecoveryCodes(): Promise<void> {
  if (twoFactorCodes.value.length === 0) return
  const ok = await copyText(twoFactorCodes.value.join('\n'))
  if (ok) toast.success(t('account.twoFactor.codesCopied'))
  else toast.error(t('account.twoFactor.copyFailed'))
}

onMounted(() => {
  void loadTwoFactor()
})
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
          <h2 class="section-title">{{ t('account.twoFactor.title') }}</h2>
          <p class="field-hint">{{ t('account.twoFactor.hint') }}</p>
        </div>
        <span v-if="twoFactor" class="badge" :class="twoFactorBadgeClass">
          {{ twoFactorStatusLabel }}
        </span>
      </header>
      <div class="settings-body twofa-body">
        <div v-if="twoFactorLoading && !twoFactor" class="twofa-loading" role="status">
          {{ t('account.twoFactor.loading') }}
        </div>
        <div v-else-if="!twoFactor" class="twofa-error">
          <p class="form-error" role="alert">{{ twoFactorError }}</p>
          <button class="btn btn-sm" type="button" @click="loadTwoFactor">
            {{ t('common.retry') }}
          </button>
        </div>
        <template v-else>
          <div v-if="twoFactorError" class="twofa-error">
            <p class="form-error" role="alert">{{ twoFactorError }}</p>
            <button class="btn btn-sm" type="button" @click="loadTwoFactor">
              {{ t('common.retry') }}
            </button>
          </div>
          <div v-if="!twoFactor.enabled" class="danger-row">
            <div>
              <p class="danger-title">{{ twoFactorStatusLabel }}</p>
              <p class="field-hint">
                {{
                  twoFactor.pending
                    ? t('account.twoFactor.pendingHint')
                    : t('account.twoFactor.disabledHint')
                }}
              </p>
            </div>
            <button
              class="btn btn-primary btn-sm"
              type="button"
              :disabled="twoFactorLoading"
              @click="openTwoFactorPanel('setup-password')"
            >
              {{ t('account.twoFactor.enable') }}
            </button>
          </div>
          <div v-else class="twofa-enabled">
            <p class="twofa-remaining">
              {{ t('account.twoFactor.remaining', { count: twoFactor.recoveryCodesRemaining }) }}
            </p>
            <div class="danger-rows">
              <div class="danger-row">
                <div>
                  <p class="danger-title">{{ t('account.twoFactor.regenerate') }}</p>
                  <p class="field-hint">{{ t('account.twoFactor.regenerateHint') }}</p>
                </div>
                <button
                  class="btn btn-sm"
                  type="button"
                  @click="openTwoFactorPanel('regenerate-proof')"
                >
                  {{ t('account.twoFactor.regenerate') }}
                </button>
              </div>
              <div class="danger-row">
                <div>
                  <p class="danger-title">{{ t('account.twoFactor.disable') }}</p>
                  <p class="field-hint">{{ t('account.twoFactor.disableHint') }}</p>
                </div>
                <button
                  class="btn btn-sm btn-danger"
                  type="button"
                  @click="openTwoFactorPanel('disable-proof')"
                >
                  {{ t('account.twoFactor.disable') }}
                </button>
              </div>
            </div>
          </div>
        </template>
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

    <OverlayPanel
      :open="twoFactorPanelOpen"
      :title="twoFactorPanelTitle"
      @close="closeTwoFactorPanel"
    >
      <form
        v-if="twoFactorStage === 'setup-password'"
        class="twofa-form"
        @submit.prevent="submitSetupPassword"
      >
        <p class="field-hint">{{ t('account.twoFactor.passwordHint') }}</p>
        <label class="field">
          <span class="field-label">{{ t('account.twoFactor.passwordLabel') }}</span>
          <input
            v-model="twoFactorProofPassword"
            class="input"
            type="password"
            name="password"
            autocomplete="current-password"
            data-autofocus
            :disabled="twoFactorPanelBusy"
          />
        </label>
        <p v-if="twoFactorPanelError" class="form-error" role="alert">
          {{ twoFactorPanelError }}
        </p>
        <div class="form-actions">
          <button
            class="btn"
            type="button"
            :disabled="twoFactorPanelBusy"
            @click="closeTwoFactorPanel"
          >
            {{ t('common.cancel') }}
          </button>
          <button class="btn btn-primary" type="submit" :disabled="twoFactorPanelBusy">
            {{
              twoFactorPanelBusy
                ? t('account.twoFactor.setupLoading')
                : t('account.twoFactor.continue')
            }}
          </button>
        </div>
      </form>

      <form
        v-else-if="twoFactorStage === 'setup-verify' && twoFactorSetup"
        class="twofa-form"
        @submit.prevent="submitSetupCode"
      >
        <p class="field-hint">{{ t('account.twoFactor.scanHint') }}</p>
        <div class="twofa-setup">
          <img
            class="twofa-qr"
            :src="twoFactorSetup.qrCode"
            :alt="t('account.twoFactor.qrAlt')"
            width="180"
            height="180"
          />
          <div class="twofa-secret">
            <span class="field-label">{{ t('account.twoFactor.manualSecret') }}</span>
            <code class="twofa-secret-value">{{ twoFactorSetup.secret }}</code>
            <button
              class="btn btn-sm"
              type="button"
              :disabled="twoFactorPanelBusy"
              @click="copySecret"
            >
              {{ t('account.twoFactor.copySecret') }}
            </button>
          </div>
        </div>
        <p class="field-hint">{{ t('account.twoFactor.secretWarning') }}</p>
        <label class="field">
          <span class="field-label">{{ t('account.twoFactor.verifyCodeLabel') }}</span>
          <input
            ref="setupCodeInput"
            v-model="twoFactorProofCode"
            class="input"
            type="text"
            name="code"
            inputmode="numeric"
            autocomplete="one-time-code"
            maxlength="6"
            spellcheck="false"
            :placeholder="t('account.twoFactor.verifyCodePlaceholder')"
            :disabled="twoFactorPanelBusy"
          />
        </label>
        <p v-if="twoFactorPanelError" class="form-error" role="alert">
          {{ twoFactorPanelError }}
        </p>
        <div class="form-actions">
          <button
            class="btn"
            type="button"
            :disabled="twoFactorPanelBusy"
            @click="closeTwoFactorPanel"
          >
            {{ t('common.cancel') }}
          </button>
          <button class="btn btn-primary" type="submit" :disabled="twoFactorPanelBusy">
            {{
              twoFactorPanelBusy
                ? t('account.twoFactor.enabling')
                : t('account.twoFactor.enableSubmit')
            }}
          </button>
        </div>
      </form>

      <form
        v-else-if="twoFactorStage === 'regenerate-proof' || twoFactorStage === 'disable-proof'"
        class="twofa-form"
        @submit.prevent="submitProofAction"
      >
        <p class="field-hint">
          {{
            twoFactorStage === 'disable-proof'
              ? t('account.twoFactor.disableConfirmBody')
              : t('account.twoFactor.regenerateHint')
          }}
        </p>
        <p class="field-hint">{{ t('account.twoFactor.proofHint') }}</p>
        <label class="field">
          <span class="field-label">{{ t('account.twoFactor.passwordLabel') }}</span>
          <input
            v-model="twoFactorProofPassword"
            class="input"
            type="password"
            name="password"
            autocomplete="current-password"
            data-autofocus
            :disabled="twoFactorPanelBusy"
          />
        </label>
        <label class="field">
          <span class="field-label">{{ t('account.twoFactor.proofCodeLabel') }}</span>
          <input
            v-model="twoFactorProofCode"
            class="input"
            type="text"
            name="code"
            inputmode="text"
            autocomplete="one-time-code"
            autocapitalize="characters"
            spellcheck="false"
            :placeholder="t('account.twoFactor.proofCodePlaceholder')"
            :disabled="twoFactorPanelBusy"
          />
        </label>
        <p v-if="twoFactorPanelError" class="form-error" role="alert">
          {{ twoFactorPanelError }}
        </p>
        <div class="form-actions">
          <button
            class="btn"
            type="button"
            :disabled="twoFactorPanelBusy"
            @click="closeTwoFactorPanel"
          >
            {{ t('common.cancel') }}
          </button>
          <button
            class="btn"
            :class="twoFactorStage === 'disable-proof' ? 'btn-danger' : 'btn-primary'"
            type="submit"
            :disabled="twoFactorPanelBusy"
          >
            {{ twoFactorProofSubmitLabel }}
          </button>
        </div>
      </form>

      <div v-else-if="twoFactorStage === 'recovery'" class="twofa-recovery">
        <p class="field-hint">{{ t('account.twoFactor.recoveryWarning') }}</p>
        <ul class="twofa-codes">
          <li v-for="code in twoFactorCodes" :key="code">
            <code>{{ code }}</code>
          </li>
        </ul>
        <div class="form-actions">
          <button ref="copyCodesButton" class="btn" type="button" @click="copyRecoveryCodes">
            {{ t('account.twoFactor.copyAllCodes') }}
          </button>
          <button class="btn btn-primary" type="button" @click="closeTwoFactorPanel">
            {{ t('account.twoFactor.recoverySaved') }}
          </button>
        </div>
      </div>
    </OverlayPanel>
  </div>
</template>

<style scoped>
.twofa-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.twofa-loading {
  color: var(--text-muted);
  font-size: 13px;
}

.twofa-error {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.twofa-enabled {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.twofa-remaining {
  margin: 0;
  color: var(--text-muted);
  font-size: 13px;
}

.twofa-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.twofa-form .form-actions,
.twofa-recovery .form-actions {
  justify-content: flex-end;
}

.twofa-setup {
  display: flex;
  align-items: flex-start;
  gap: 18px;
  flex-wrap: wrap;
}

.twofa-qr {
  flex: 0 0 auto;
  width: 180px;
  height: 180px;
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: #fff;
  image-rendering: pixelated;
}

.twofa-secret {
  display: flex;
  flex: 1 1 200px;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
}

.twofa-secret-value {
  max-width: 100%;
  padding: 6px 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--base75);
  font-family: var(--font-mono);
  font-size: 12px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.twofa-recovery {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.twofa-codes {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.twofa-codes code {
  display: block;
  padding: 7px 8px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--base75);
  font-family: var(--font-mono);
  font-size: 13px;
  line-height: 1.4;
  text-align: center;
  overflow-wrap: anywhere;
}

.twofa-recovery .form-actions {
  margin-top: 0;
}

.twofa-badge-pending {
  background: var(--warning-soft);
  color: var(--warning);
}

@media (max-width: 560px) {
  .twofa-form .form-actions,
  .twofa-recovery .form-actions {
    flex-wrap: wrap;
  }

  .twofa-form .form-actions .btn,
  .twofa-recovery .form-actions .btn {
    flex: 1 1 auto;
  }

  .twofa-codes {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
