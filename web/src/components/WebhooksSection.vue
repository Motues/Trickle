<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api/client'
import type { Webhook, WebhookEvent, WebhookSecret, WebhookTestResult } from '../api/types'
import { t } from '../i18n'
import type { MessageKey } from '../i18n'
import { copyText } from '../lib/clipboard'
import { errorMessage } from '../lib/errors'
import { formatDateTime } from '../lib/format'
import { toast } from '../lib/toast'
import ErrorState from './ErrorState.vue'
import OverlayPanel from './OverlayPanel.vue'

const EVENT_OPTIONS: readonly { value: WebhookEvent; labelKey: MessageKey }[] = [
  { value: 'summary.daily', labelKey: 'webhooks.event.summary.daily' },
  { value: 'summary.weekly', labelKey: 'webhooks.event.summary.weekly' },
  { value: 'alert.write_failure', labelKey: 'webhooks.event.alert.write_failure' },
  { value: 'alert.geoip_failure', labelKey: 'webhooks.event.alert.geoip_failure' },
  { value: 'alert.disk', labelKey: 'webhooks.event.alert.disk' },
  { value: 'alert.database', labelKey: 'webhooks.event.alert.database' },
  { value: 'traffic.spike', labelKey: 'webhooks.event.traffic.spike' },
]

const browserTimezone =
  typeof Intl !== 'undefined' ? Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC' : 'UTC'

const hooks = ref<Webhook[]>([])
const loading = ref(true)
const loadError = ref<string | null>(null)

const form = reactive({
  name: '',
  url: '',
  secret: '',
  events: [] as WebhookEvent[],
  enabled: true,
  maxRetries: 3,
  timeoutSeconds: 10,
})
const creating = ref(false)
const formError = ref<string | null>(null)

const revealed = ref<{ id: string; secret: string } | null>(null)

const testingId = ref<string | null>(null)
const testResults = reactive<Record<string, WebhookTestResult>>({})

interface PendingAction {
  kind: 'rotate' | 'delete'
  hook: Webhook
}
const pendingAction = ref<PendingAction | null>(null)
const actionBusy = ref(false)

const actionTitle = computed(() => {
  const action = pendingAction.value
  if (!action) return ''
  return action.kind === 'rotate' ? t('webhooks.rotateTitle') : t('webhooks.deleteTitle')
})
const actionBody = computed(() =>
  pendingAction.value?.kind === 'rotate' ? t('webhooks.rotateBody') : t('webhooks.deleteBody'),
)
const actionConfirmLabel = computed(() => {
  const action = pendingAction.value
  if (!action) return t('webhooks.working')
  if (actionBusy.value) return t('webhooks.working')
  return action.kind === 'rotate' ? t('webhooks.rotateConfirm') : t('webhooks.deleteConfirm')
})

function eventLabel(event: WebhookEvent): string {
  const option = EVENT_OPTIONS.find((item) => item.value === event)
  return option ? t(option.labelKey) : event
}

function withoutSecret(hook: WebhookSecret): Webhook {
  const rest: Webhook & { secret?: string } = { ...hook }
  delete rest.secret
  return rest
}

async function load(): Promise<void> {
  loading.value = true
  loadError.value = null
  try {
    hooks.value = await api.listWebhooks()
  } catch (error) {
    loadError.value = errorMessage(error, 'webhooks.loadFailed')
  } finally {
    loading.value = false
  }
}

function resetForm(): void {
  form.name = ''
  form.url = ''
  form.secret = ''
  form.events = []
  form.enabled = true
  form.maxRetries = 3
  form.timeoutSeconds = 10
  formError.value = null
}

async function create(): Promise<void> {
  if (creating.value) return
  formError.value = null
  const name = form.name.trim()
  const url = form.url.trim()
  if (!name) {
    formError.value = t('webhooks.form.nameRequired')
    return
  }
  if (!url) {
    formError.value = t('webhooks.form.urlRequired')
    return
  }
  if (form.events.length === 0) {
    formError.value = t('webhooks.form.eventsRequired')
    return
  }
  if (form.secret && form.secret.length < 16) {
    formError.value = t('webhooks.form.secretTooShort')
    return
  }
  creating.value = true
  try {
    const created = await api.createWebhook({
      name,
      url,
      ...(form.secret ? { secret: form.secret } : {}),
      events: [...form.events],
      enabled: form.enabled,
      maxRetries: Number(form.maxRetries),
      timeoutSeconds: Number(form.timeoutSeconds),
    })
    hooks.value = [withoutSecret(created), ...hooks.value]
    revealed.value = { id: created.id, secret: created.secret }
    resetForm()
    toast.success(t('webhooks.created'))
  } catch (error) {
    formError.value = errorMessage(error, 'webhooks.form.createFailed')
  } finally {
    creating.value = false
  }
}

async function copyRevealed(): Promise<void> {
  if (!revealed.value) return
  const ok = await copyText(revealed.value.secret)
  if (ok) toast.success(t('webhooks.secret.copied'))
  else toast.error(t('webhooks.copyFailed'))
}

function selectRevealed(event: Event): void {
  const target = event.target as HTMLInputElement | null
  target?.select()
}

async function toggleEnabled(hook: Webhook): Promise<void> {
  try {
    const updated = await api.updateWebhook(hook.id, { enabled: !hook.enabled })
    hooks.value = hooks.value.map((item) => (item.id === updated.id ? updated : item))
  } catch (error) {
    toast.error(errorMessage(error, 'webhooks.toggleFailed'))
  }
}

async function testSend(hook: Webhook): Promise<void> {
  if (testingId.value) return
  testingId.value = hook.id
  try {
    const result = await api.testWebhook(hook.id)
    testResults[hook.id] = result
    if (result.ok) {
      toast.success(t('webhooks.testOk', { status: result.statusCode, ms: result.durationMs }))
    } else {
      toast.error(
        t('webhooks.testFailed', {
          error: result.error || t('webhooks.testUnknownError'),
        }),
      )
    }
    void load()
  } catch (error) {
    toast.error(
      t('webhooks.testFailed', { error: errorMessage(error, 'webhooks.form.createFailed') }),
    )
  } finally {
    testingId.value = null
  }
}

function openAction(kind: 'rotate' | 'delete', hook: Webhook): void {
  if (actionBusy.value) return
  pendingAction.value = { kind, hook }
}

function closeAction(): void {
  if (actionBusy.value) return
  pendingAction.value = null
}

async function confirmAction(): Promise<void> {
  const action = pendingAction.value
  if (!action || actionBusy.value) return
  actionBusy.value = true
  try {
    if (action.kind === 'rotate') {
      const rotated = await api.rotateWebhookSecret(action.hook.id)
      hooks.value = hooks.value.map((item) =>
        item.id === rotated.id ? withoutSecret(rotated) : item,
      )
      revealed.value = { id: rotated.id, secret: rotated.secret }
      toast.success(t('webhooks.rotated'))
    } else {
      await api.deleteWebhook(action.hook.id)
      hooks.value = hooks.value.filter((item) => item.id !== action.hook.id)
      if (revealed.value?.id === action.hook.id) revealed.value = null
      toast.success(t('webhooks.deleted'))
    }
    pendingAction.value = null
  } catch (error) {
    toast.error(
      errorMessage(
        error,
        action.kind === 'rotate' ? 'webhooks.rotateFailed' : 'webhooks.deleteFailed',
      ),
    )
  } finally {
    actionBusy.value = false
  }
}

function lastDeliveryLabel(hook: Webhook): string {
  if (hook.lastDeliveryAt === null) return t('webhooks.list.neverDelivered')
  return formatDateTime(hook.lastDeliveryAt, browserTimezone)
}

function deliveryOk(hook: Webhook): boolean {
  return (
    hook.lastDeliveryStatus !== null &&
    hook.lastDeliveryStatus >= 200 &&
    hook.lastDeliveryStatus < 300
  )
}

onMounted(() => {
  void load()
})
</script>

<template>
  <section class="settings-section webhooks-section">
    <header class="settings-head">
      <div>
        <h2 class="section-title">{{ t('webhooks.title') }}</h2>
        <p class="field-hint">{{ t('webhooks.description') }}</p>
      </div>
      <span class="badge badge-muted">{{ hooks.length }}</span>
    </header>

    <div class="settings-body">
      <div v-if="revealed" class="share-onetime webhook-secret" role="status">
        <div class="share-onetime-head">
          <div>
            <p class="notice-title">{{ t('webhooks.secret.title') }}</p>
            <p class="notice-text">{{ t('webhooks.secret.hint') }}</p>
          </div>
          <button class="btn btn-sm" type="button" @click="copyRevealed">
            {{ t('webhooks.secret.copy') }}
          </button>
        </div>
        <input
          class="input share-onetime-url"
          type="text"
          readonly
          spellcheck="false"
          :aria-label="t('webhooks.secret.label')"
          :value="revealed.secret"
          @focus="selectRevealed"
        />
        <div class="form-actions">
          <button class="btn btn-sm" type="button" @click="revealed = null">
            {{ t('webhooks.secret.dismiss') }}
          </button>
        </div>
      </div>

      <form class="settings-form webhook-form" @submit.prevent="create">
        <div class="webhook-form-head">
          <h3 class="field-label">{{ t('webhooks.form.title') }}</h3>
          <p class="field-hint">{{ t('webhooks.form.description') }}</p>
        </div>
        <label class="field">
          <span class="field-label">{{ t('webhooks.form.name') }}</span>
          <input
            v-model="form.name"
            class="input"
            type="text"
            maxlength="100"
            :placeholder="t('webhooks.form.namePlaceholder')"
            :disabled="creating"
          />
        </label>
        <label class="field webhook-field-wide">
          <span class="field-label">{{ t('webhooks.form.url') }}</span>
          <input
            v-model="form.url"
            class="input"
            type="url"
            maxlength="2048"
            spellcheck="false"
            :placeholder="t('webhooks.form.urlPlaceholder')"
            :disabled="creating"
          />
          <span class="field-hint">{{ t('webhooks.form.urlHint') }}</span>
        </label>
        <label class="field">
          <span class="field-label">{{ t('webhooks.form.secret') }}</span>
          <input
            v-model="form.secret"
            class="input"
            type="password"
            autocomplete="new-password"
            :placeholder="t('webhooks.form.secretPlaceholder')"
            :disabled="creating"
          />
          <span class="field-hint">{{ t('webhooks.form.secretHint') }}</span>
        </label>
        <div class="field webhook-field-wide">
          <span class="field-label">{{ t('webhooks.form.events') }}</span>
          <div class="webhook-events">
            <label v-for="option in EVENT_OPTIONS" :key="option.value" class="webhook-event">
              <input
                v-model="form.events"
                type="checkbox"
                :value="option.value"
                :disabled="creating"
              />
              <span>{{ t(option.labelKey) }}</span>
            </label>
          </div>
          <span class="field-hint">{{ t('webhooks.form.eventsHint') }}</span>
        </div>
        <label class="field">
          <span class="field-label">{{ t('webhooks.form.maxRetries') }}</span>
          <input
            v-model.number="form.maxRetries"
            class="input"
            type="number"
            min="0"
            max="5"
            :disabled="creating"
          />
        </label>
        <label class="field">
          <span class="field-label">{{ t('webhooks.form.timeoutSeconds') }}</span>
          <input
            v-model.number="form.timeoutSeconds"
            class="input"
            type="number"
            min="1"
            max="60"
            :disabled="creating"
          />
        </label>
        <label class="field checkbox-field webhook-field-wide">
          <input v-model="form.enabled" type="checkbox" :disabled="creating" />
          <span>
            <span class="field-label">{{ t('webhooks.form.enabled') }}</span>
            <span class="field-hint">{{ t('webhooks.form.enabledHint') }}</span>
          </span>
        </label>
        <p v-if="formError" class="form-error webhook-field-wide" role="alert">{{ formError }}</p>
        <div class="form-actions webhook-field-wide">
          <button class="btn btn-primary" type="submit" :disabled="creating">
            {{ creating ? t('webhooks.form.creating') : t('webhooks.form.submit') }}
          </button>
        </div>
      </form>

      <p class="field-hint">{{ t('webhooks.eventsHint') }}</p>

      <ErrorState v-if="loadError && hooks.length === 0" :message="loadError" @retry="load" />
      <div v-else-if="loading && hooks.length === 0" class="settings-loading">
        <div v-for="index in 2" :key="index" class="skeleton webhook-skeleton" />
      </div>
      <div v-else-if="hooks.length === 0" class="token-empty">
        <p class="token-empty-title">{{ t('webhooks.emptyTitle') }}</p>
        <p class="field-hint">{{ t('webhooks.emptyDescription') }}</p>
      </div>
      <template v-else>
        <div v-if="loadError" class="inline-error" role="alert">
          {{ loadError }}
          <button class="btn btn-sm" type="button" @click="load">{{ t('common.retry') }}</button>
        </div>
        <ul class="webhook-list">
          <li v-for="hook in hooks" :key="hook.id" class="webhook-item">
            <div class="webhook-item-head">
              <div class="webhook-item-title">
                <strong>{{ hook.name }}</strong>
                <span class="badge" :class="{ 'badge-muted': !hook.enabled }">
                  {{ hook.enabled ? t('webhooks.status.enabled') : t('webhooks.status.disabled') }}
                </span>
              </div>
              <div class="webhook-item-actions">
                <button class="btn btn-sm" type="button" @click="toggleEnabled(hook)">
                  {{ hook.enabled ? t('webhooks.list.disable') : t('webhooks.list.enable') }}
                </button>
                <button
                  class="btn btn-sm"
                  type="button"
                  :disabled="testingId !== null"
                  @click="testSend(hook)"
                >
                  {{ testingId === hook.id ? t('webhooks.list.testing') : t('webhooks.list.test') }}
                </button>
                <button class="btn btn-sm" type="button" @click="openAction('rotate', hook)">
                  {{ t('webhooks.list.rotate') }}
                </button>
                <button
                  class="btn btn-sm btn-danger-outline"
                  type="button"
                  @click="openAction('delete', hook)"
                >
                  {{ t('webhooks.list.delete') }}
                </button>
              </div>
            </div>
            <code class="webhook-url">{{ hook.url }}</code>
            <div class="webhook-meta">
              <span class="field-label">{{ t('webhooks.list.events') }}</span>
              <span class="chip-list">
                <span v-for="event in hook.events" :key="event" class="chip">
                  <span class="chip-value">{{ eventLabel(event) }}</span>
                </span>
              </span>
            </div>
            <div class="webhook-meta webhook-meta-muted">
              <span>{{ t('webhooks.list.retries', { count: hook.maxRetries }) }}</span>
              <span>{{ t('webhooks.list.timeout', { seconds: hook.timeoutSeconds }) }}</span>
              <span>
                {{ t('webhooks.list.lastDelivery') }}:
                {{ lastDeliveryLabel(hook) }}
                <template v-if="hook.lastDeliveryAt !== null && hook.lastDeliveryStatus !== null">
                  ·
                  {{
                    deliveryOk(hook)
                      ? t('webhooks.list.lastDeliveryOk', { status: hook.lastDeliveryStatus })
                      : t('webhooks.list.lastDeliveryFailed', { status: hook.lastDeliveryStatus })
                  }}
                </template>
              </span>
            </div>
            <p v-if="hook.lastDeliveryError" class="form-error webhook-last-error">
              {{ t('webhooks.list.lastError') }}: {{ hook.lastDeliveryError }}
            </p>
            <p v-if="testResults[hook.id]" class="field-hint webhook-test-result">
              {{
                testResults[hook.id].ok
                  ? t('webhooks.testOk', {
                      status: testResults[hook.id].statusCode,
                      ms: testResults[hook.id].durationMs,
                    })
                  : t('webhooks.testFailed', {
                      error: testResults[hook.id].error || t('webhooks.testUnknownError'),
                    })
              }}
            </p>
          </li>
        </ul>
      </template>
    </div>

    <OverlayPanel :open="pendingAction !== null" :title="actionTitle" @close="closeAction">
      <p class="confirm-body">{{ actionBody }}</p>
      <template #footer>
        <button class="btn" type="button" :disabled="actionBusy" @click="closeAction">
          {{ t('common.cancel') }}
        </button>
        <button
          class="btn"
          :class="pendingAction?.kind === 'delete' ? 'btn-danger' : 'btn-primary'"
          type="button"
          :disabled="actionBusy"
          @click="confirmAction"
        >
          {{ actionConfirmLabel }}
        </button>
      </template>
    </OverlayPanel>
  </section>
</template>
