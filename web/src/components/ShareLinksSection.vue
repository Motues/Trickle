<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import type { Filter, FilterField, FilterMatch, FilterOp, ShareLink } from '../api/types'
import { t } from '../i18n'
import { copyText } from '../lib/clipboard'
import { errorMessage } from '../lib/errors'
import { formatDateTime } from '../lib/format'
import { filterFieldLabel } from '../lib/metrics'
import {
  SHARE_FILTER_FIELDS,
  SHARE_FILTER_OPS,
  parseShareFilters,
  shareFilterParam,
  shareStatus,
  utf8ByteLength,
} from '../lib/share'
import type { ShareStatus } from '../lib/share'
import { toast } from '../lib/toast'
import DateTimePicker from './DateTimePicker.vue'
import OverlayPanel from './OverlayPanel.vue'
import ErrorState from './ErrorState.vue'
import SelectMenu from './SelectMenu.vue'

const props = defineProps<{
  websiteId: string
  timezone: string
}>()

const links = ref<ShareLink[]>([])
const loading = ref(true)
const loadError = ref<string | null>(null)
let loadSeq = 0

const form = reactive<{
  name: string
  expiresAt: number | null
  password: string
  includeAnnotations: boolean
  match: FilterMatch
}>({ name: '', expiresAt: null, password: '', includeAnnotations: false, match: 'all' })
const filterDraft = reactive<{ field: FilterField; op: FilterOp; value: string }>({
  field: 'path',
  op: 'eq',
  value: '',
})
const draftFilters = ref<Filter[]>([])
const formError = ref<string | null>(null)
const creating = ref(false)

interface OneTimeLink {
  id: string
  link: string
  token: string
  prefix: string
  kind: 'created' | 'rotated'
}
const oneTime = ref<OneTimeLink | null>(null)

interface PendingAction {
  kind: 'rotate' | 'revoke'
  link: ShareLink
}
const pendingAction = ref<PendingAction | null>(null)
const actionBusy = ref(false)
let actionBusyId: string | null = null

const fieldOptions = computed(() =>
  SHARE_FILTER_FIELDS.map((field) => ({ value: field, label: filterFieldLabel(field) })),
)
const opOptions = computed(() => SHARE_FILTER_OPS.map((op) => ({ value: op, label: opLabel(op) })))
const matchOptions = computed(() => [
  { value: 'all', label: t('share.form.matchAll') },
  { value: 'any', label: t('share.form.matchAny') },
])

const actionTitle = computed(() => {
  const action = pendingAction.value
  if (!action) return ''
  return action.kind === 'rotate' ? t('share.confirm.rotateTitle') : t('share.confirm.revokeTitle')
})

const actionConfirmLabel = computed(() => {
  const action = pendingAction.value
  if (!action) return t('share.working')
  if (actionBusy.value) return t('share.working')
  return action.kind === 'rotate'
    ? t('share.confirm.rotateConfirm')
    : t('share.confirm.revokeConfirm')
})

function opLabel(op: FilterOp): string {
  switch (op) {
    case 'eq':
      return t('share.op.eq')
    case 'neq':
      return t('share.op.neq')
    case 'contains':
      return t('share.op.contains')
    case 'not_contains':
      return t('share.op.not_contains')
    case 'in':
      return t('share.op.in')
  }
}

function addDraftFilter(): void {
  if (draftFilters.value.length >= 10) {
    formError.value = t('share.form.filterLimit')
    return
  }
  const value = filterDraft.value.trim()
  const hasValue =
    filterDraft.op === 'in' ? value.split(',').some((part) => part.trim()) : value !== ''
  if (!hasValue) {
    formError.value = t('share.form.filterValueRequired')
    return
  }
  draftFilters.value = [
    ...draftFilters.value,
    { field: filterDraft.field, op: filterDraft.op, value },
  ]
  filterDraft.value = ''
  formError.value = null
}

function removeDraftFilter(index: number): void {
  draftFilters.value = draftFilters.value.filter((_, position) => position !== index)
}

function selectInput(event: Event): void {
  const target = event.target
  if (target instanceof HTMLInputElement) target.select()
}

function resetCreateForm(): void {
  form.name = ''
  form.expiresAt = null
  form.password = ''
  form.includeAnnotations = false
  form.match = 'all'
  filterDraft.field = 'path'
  filterDraft.op = 'eq'
  filterDraft.value = ''
  draftFilters.value = []
  formError.value = null
}

async function create(): Promise<void> {
  if (creating.value) return
  formError.value = null
  const name = form.name.trim()
  if (!name) {
    formError.value = t('share.form.nameRequired')
    return
  }
  const expiresAt = form.expiresAt
  if (expiresAt !== null && (!Number.isFinite(expiresAt) || expiresAt <= Date.now())) {
    formError.value = t('share.form.expiryFuture')
    return
  }
  if (form.password !== '') {
    const passwordBytes = utf8ByteLength(form.password)
    if (passwordBytes < 8) {
      formError.value = t('share.form.passwordTooShort')
      return
    }
    if (passwordBytes > 1024) {
      formError.value = t('share.form.passwordTooLong')
      return
    }
  }

  creating.value = true
  try {
    const created = await api.createShare(props.websiteId, {
      name,
      filters: draftFilters.value.map(shareFilterParam),
      match: form.match,
      includeAnnotations: form.includeAnnotations,
      ...(expiresAt !== null ? { expiresAt } : {}),
      ...(form.password ? { password: form.password } : {}),
    })
    links.value = [created, ...links.value]
    oneTime.value = {
      id: created.id,
      link: created.link,
      token: created.token,
      prefix: created.prefix,
      kind: 'created',
    }
    resetCreateForm()
    toast.success(t('share.created'))
  } catch (error) {
    formError.value = errorMessage(error, 'share.form.createFailed')
  } finally {
    creating.value = false
  }
}

async function load(showLoading = true): Promise<void> {
  const seq = ++loadSeq
  if (showLoading) loading.value = true
  loadError.value = null
  try {
    const result = await api.listShares(props.websiteId)
    if (seq !== loadSeq) return
    links.value = result
  } catch (error) {
    if (seq !== loadSeq) return
    loadError.value = errorMessage(error, 'share.loadFailed')
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function openAction(kind: 'rotate' | 'revoke', link: ShareLink): void {
  if (actionBusy.value) return
  pendingAction.value = { kind, link }
}

function closeAction(): void {
  if (actionBusy.value) return
  pendingAction.value = null
}

async function confirmAction(): Promise<void> {
  const action = pendingAction.value
  if (!action || actionBusy.value) return
  actionBusy.value = true
  actionBusyId = action.link.id
  try {
    if (action.kind === 'rotate') {
      const rotated = await api.rotateShare(props.websiteId, action.link.id)
      links.value = links.value.map((link) => (link.id === rotated.id ? rotated : link))
      oneTime.value = {
        id: rotated.id,
        link: rotated.link,
        token: rotated.token,
        prefix: rotated.prefix,
        kind: 'rotated',
      }
      toast.success(t('share.rotated'))
    } else {
      await api.revokeShare(props.websiteId, action.link.id)
      const revokedAt = Date.now()
      links.value = links.value.map((link) =>
        link.id === action.link.id ? { ...link, revokedAt, lastUsedAt: link.lastUsedAt } : link,
      )
      if (oneTime.value?.id === action.link.id) oneTime.value = null
      toast.success(t('share.revoked'))
    }
    pendingAction.value = null
  } catch (error) {
    toast.error(
      errorMessage(error, action.kind === 'rotate' ? 'share.rotateFailed' : 'share.revokeFailed'),
    )
  } finally {
    actionBusy.value = false
    actionBusyId = null
  }
}

async function toggleAnnotations(link: ShareLink): Promise<void> {
  if (actionBusy.value) return
  actionBusy.value = true
  actionBusyId = link.id
  try {
    const updated = await api.updateShare(props.websiteId, link.id, {
      includeAnnotations: !link.includeAnnotations,
    })
    links.value = links.value.map((item) => (item.id === updated.id ? updated : item))
    toast.success(t('share.annotationsUpdated'))
  } catch (error) {
    toast.error(errorMessage(error, 'share.list.annotationsToggleFailed'))
  } finally {
    actionBusy.value = false
    actionBusyId = null
  }
}

async function copyOneTime(): Promise<void> {
  const current = oneTime.value
  if (!current) return
  const ok = await copyText(current.link)
  if (ok) toast.success(t('share.linkCopied'))
  else toast.error(t('share.copyFailed'))
}

function statusOf(link: ShareLink): ShareStatus {
  return shareStatus(link)
}

function statusLabel(link: ShareLink): string {
  switch (statusOf(link)) {
    case 'revoked':
      return t('share.status.revoked')
    case 'expired':
      return t('share.status.expired')
    default:
      return t('share.status.active')
  }
}

function statusClass(link: ShareLink): string {
  const status = statusOf(link)
  return status === 'active' ? 'badge' : 'badge badge-muted'
}

function linkFilters(link: ShareLink): Filter[] {
  return parseShareFilters(link.filters)
}

function actionBusyFor(link: ShareLink): boolean {
  return actionBusy.value && actionBusyId === link.id
}

watch(
  () => props.websiteId,
  (value) => {
    if (!value) return
    links.value = []
    oneTime.value = null
    pendingAction.value = null
    resetCreateForm()
    void load()
  },
)

onMounted(() => {
  if (props.websiteId) void load()
})
</script>

<template>
  <section class="settings-section share-links-section">
    <header class="settings-head">
      <div>
        <h2 class="section-title">{{ t('share.links.title') }}</h2>
        <p class="field-hint">{{ t('share.links.hint') }}</p>
      </div>
    </header>

    <div class="settings-body">
      <div v-if="oneTime" class="share-onetime" role="status">
        <div class="share-onetime-head">
          <div>
            <p class="notice-title">{{ t('share.oneTime.title') }}</p>
            <p class="notice-text">{{ t('share.oneTime.hint') }}</p>
          </div>
          <button class="btn btn-sm" type="button" @click="copyOneTime">
            {{ t('share.copyLink') }}
          </button>
        </div>
        <input
          class="input share-onetime-url"
          type="text"
          readonly
          spellcheck="false"
          :aria-label="t('share.oneTime.linkLabel')"
          :value="oneTime.link"
          @focus="selectInput"
        />
      </div>

      <form class="share-form" @submit.prevent="create">
        <label class="field share-field-wide">
          <span class="field-label">{{ t('share.form.name') }}</span>
          <input
            v-model="form.name"
            class="input"
            type="text"
            maxlength="100"
            :placeholder="t('share.form.namePlaceholder')"
            :disabled="creating"
          />
        </label>
        <div class="field">
          <label class="field-label" for="share-expires-at">{{ t('share.form.expiresAt') }}</label>
          <DateTimePicker
            id="share-expires-at"
            v-model="form.expiresAt"
            :timezone="timezone"
            :aria-label="t('share.form.expiresAt')"
            :disabled="creating"
          />
          <span class="field-hint">{{ t('share.form.expiresAtHint') }}</span>
        </div>
        <label class="field">
          <span class="field-label">{{ t('share.form.password') }}</span>
          <input
            v-model="form.password"
            class="input"
            type="password"
            autocomplete="new-password"
            :placeholder="t('share.form.passwordPlaceholder')"
            :disabled="creating"
          />
          <span class="field-hint">{{ t('share.form.passwordHint') }}</span>
        </label>

        <label class="field share-field-wide checkbox-field">
          <input v-model="form.includeAnnotations" type="checkbox" :disabled="creating" />
          <span>
            <span class="field-label">{{ t('share.form.includeAnnotations') }}</span>
            <span class="field-hint">{{ t('share.form.includeAnnotationsHint') }}</span>
          </span>
        </label>

        <div class="field share-field-wide">
          <span class="field-label">{{ t('share.form.filters') }}</span>
          <div class="share-filter-builder">
            <SelectMenu
              v-model="filterDraft.field"
              class="select-block"
              :options="fieldOptions"
              :aria-label="t('share.form.field')"
              :disabled="creating"
            />
            <SelectMenu
              v-model="filterDraft.op"
              class="select-block"
              :options="opOptions"
              :aria-label="t('share.form.op')"
              :disabled="creating"
            />
            <input
              v-model="filterDraft.value"
              class="input"
              type="text"
              :placeholder="
                filterDraft.op === 'in'
                  ? t('share.form.inPlaceholder')
                  : t('share.form.valuePlaceholder')
              "
              :aria-label="t('share.form.value')"
              :disabled="creating"
              @keydown.enter.prevent="addDraftFilter"
            />
            <button class="btn btn-sm" type="button" :disabled="creating" @click="addDraftFilter">
              {{ t('share.form.addFilter') }}
            </button>
          </div>
          <p class="field-hint">{{ t('share.form.filtersHint') }}</p>
          <label class="field share-match-field">
            <span class="field-label">{{ t('share.form.match') }}</span>
            <SelectMenu
              v-model="form.match"
              class="select-block"
              :options="matchOptions"
              :aria-label="t('share.form.match')"
              :disabled="creating"
            />
            <span class="field-hint">{{ t('share.form.matchHint') }}</span>
          </label>
          <ul v-if="draftFilters.length" class="chip-list share-draft-filters">
            <li
              v-for="(filter, index) in draftFilters"
              :key="`${filter.field}:${filter.op}:${filter.value}:${index}`"
              class="chip"
            >
              <span class="chip-field"
                >{{ filterFieldLabel(filter.field) }} · {{ opLabel(filter.op) }}</span
              >
              <span class="chip-value">{{ filter.value || '—' }}</span>
              <button
                class="chip-remove"
                type="button"
                :aria-label="t('share.form.removeFilter')"
                :disabled="creating"
                @click="removeDraftFilter(index)"
              >
                ×
              </button>
            </li>
          </ul>
          <p v-else class="field-hint share-no-filters">{{ t('share.form.noFilters') }}</p>
        </div>

        <p v-if="formError" class="form-error share-field-wide" role="alert">{{ formError }}</p>
        <div class="form-actions share-field-wide">
          <button class="btn btn-primary" type="submit" :disabled="creating">
            {{ creating ? t('share.form.creating') : t('share.form.create') }}
          </button>
        </div>
      </form>

      <div class="share-list-wrap">
        <div v-if="loading && links.length === 0" class="share-list-skeleton">
          <p class="sr-only">{{ t('share.loading') }}</p>
          <div v-for="index in 2" :key="index" class="skeleton share-item-skeleton" />
        </div>

        <ErrorState
          v-else-if="loadError && links.length === 0"
          :message="loadError"
          @retry="load()"
        />

        <p v-else-if="links.length === 0" class="share-empty field-hint">{{ t('share.empty') }}</p>

        <template v-else>
          <div v-if="loadError" class="inline-error" role="alert">
            {{ loadError }}
            <button class="btn btn-sm" type="button" @click="load()">
              {{ t('common.retry') }}
            </button>
          </div>
          <ul class="share-list">
            <li v-for="link in links" :key="link.id" class="share-item">
              <div class="share-item-head">
                <div class="share-item-title">
                  <strong class="share-item-name">{{ link.name }}</strong>
                  <span :class="statusClass(link)">{{ statusLabel(link) }}</span>
                  <span v-if="link.hasPassword" class="badge badge-muted">
                    {{ t('share.list.password') }}
                  </span>
                </div>
                <div class="share-item-actions">
                  <button
                    class="btn btn-sm"
                    type="button"
                    :disabled="statusOf(link) !== 'active' || actionBusy"
                    @click="openAction('rotate', link)"
                  >
                    {{ actionBusyFor(link) ? t('share.working') : t('share.list.rotate') }}
                  </button>
                  <button
                    class="btn btn-sm btn-danger-outline"
                    type="button"
                    :disabled="statusOf(link) === 'revoked' || actionBusy"
                    @click="openAction('revoke', link)"
                  >
                    {{ t('share.list.revoke') }}
                  </button>
                </div>
              </div>

              <div class="share-item-row">
                <span class="field-label">{{ t('share.list.prefix') }}</span>
                <code class="share-item-prefix">{{ link.prefix }}…</code>
              </div>

              <div class="share-item-row">
                <span class="field-label">{{ t('share.list.filters') }}</span>
                <ul v-if="linkFilters(link).length" class="chip-list">
                  <li
                    v-for="(filter, index) in linkFilters(link)"
                    :key="`${filter.field}:${filter.op}:${filter.value}:${index}`"
                    class="chip"
                  >
                    <span class="chip-field">
                      {{ filterFieldLabel(filter.field) }} · {{ opLabel(filter.op) }}
                    </span>
                    <span class="chip-value">{{ filter.value || '—' }}</span>
                  </li>
                </ul>
                <span v-else class="muted small">{{ t('share.list.allTraffic') }}</span>
              </div>

              <div v-if="linkFilters(link).length > 1" class="share-item-row">
                <span class="field-label">{{ t('share.form.match') }}</span>
                <span class="muted small">
                  {{ link.match === 'any' ? t('share.list.matchAny') : t('share.list.matchAll') }}
                </span>
              </div>

              <div class="share-item-row">
                <span class="field-label">{{ t('share.list.annotations') }}</span>
                <span class="badge" :class="{ 'badge-muted': !link.includeAnnotations }">
                  {{
                    link.includeAnnotations
                      ? t('share.list.annotationsOn')
                      : t('share.list.annotationsOff')
                  }}
                </span>
                <button
                  class="btn btn-sm btn-ghost"
                  type="button"
                  :disabled="statusOf(link) === 'revoked' || actionBusy"
                  @click="toggleAnnotations(link)"
                >
                  {{
                    link.includeAnnotations
                      ? t('share.list.hideAnnotations')
                      : t('share.list.showAnnotations')
                  }}
                </button>
              </div>

              <div class="share-item-meta">
                <span>{{
                  t('share.list.created', { date: formatDateTime(link.createdAt, timezone) })
                }}</span>
                <span>
                  {{
                    link.expiresAt !== null
                      ? t('share.list.expires', { date: formatDateTime(link.expiresAt, timezone) })
                      : t('share.list.expiresNever')
                  }}
                </span>
                <span>
                  {{
                    link.lastUsedAt !== null
                      ? t('share.list.lastUsed', {
                          date: formatDateTime(link.lastUsedAt, timezone),
                        })
                      : t('share.list.neverUsed')
                  }}
                </span>
              </div>
            </li>
          </ul>
        </template>
      </div>
    </div>

    <OverlayPanel :open="pendingAction !== null" :title="actionTitle" @close="closeAction">
      <div class="confirm-body">
        <p v-if="pendingAction?.kind === 'rotate'">{{ t('share.confirm.rotateText') }}</p>
        <p v-else>{{ t('share.confirm.revokeText') }}</p>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="actionBusy" @click="closeAction">
          {{ t('common.cancel') }}
        </button>
        <button
          class="btn"
          :class="pendingAction?.kind === 'rotate' ? 'btn-primary' : 'btn-danger'"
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
