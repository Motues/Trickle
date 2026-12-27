<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import SelectMenu from '../components/SelectMenu.vue'
import ShareLinksSection from '../components/ShareLinksSection.vue'
import FilterRulesSection from '../components/FilterRulesSection.vue'
import { t } from '../i18n'
import type { MessageKey } from '../i18n'
import { copyText } from '../lib/clipboard'
import { errorMessage } from '../lib/errors'
import { formatDateTime, formatRangeLabel } from '../lib/format'
import { timezones } from '../lib/nav'
import { currentRange } from '../lib/range'
import { toast } from '../lib/toast'
import { useSite } from '../lib/useSite'
import { navigate } from '../router'
import { websites } from '../stores/websites'

const { id, website, timezone, detailError } = useSite()

const form = reactive({ name: '', domain: '', timezone: 'Asia/Shanghai' })
const saving = ref(false)
const saveError = ref<string | null>(null)
const snippetMode = ref<'domain' | 'id'>('id')
let snippetModeInitialized = false

watch(
  website,
  (value) => {
    if (!value) return
    form.name = value.name
    form.domain = value.domain
    form.timezone = value.timezone
    if (!snippetModeInitialized) {
      snippetMode.value = value.domain ? 'domain' : 'id'
      snippetModeInitialized = true
    }
  },
  { immediate: true },
)

const dirty = computed(() => {
  const site = website.value
  if (!site) return false
  return form.name !== site.name || form.domain !== site.domain || form.timezone !== site.timezone
})

const timezoneOptions = computed(() => {
  const options = timezones().map((zone) => ({ ...zone }))
  const current = website.value?.timezone
  if (current && !options.some((zone) => zone.value === current)) {
    options.unshift({ value: current, label: current })
  }
  return options
})

async function save(): Promise<void> {
  const site = website.value
  if (!site || saving.value) return
  const name = form.name.trim()
  if (!name) {
    saveError.value = t('siteSettings.nameRequired')
    return
  }
  saving.value = true
  saveError.value = null
  try {
    await websites.update(site.id, {
      name,
      domain: form.domain.trim(),
      timezone: form.timezone,
    })
    toast.success(t('siteSettings.saved'))
  } catch (error) {
    saveError.value = errorMessage(error, 'siteSettings.saveFailed')
  } finally {
    saving.value = false
  }
}

function resetForm(): void {
  const site = website.value
  if (!site) return
  form.name = site.name
  form.domain = site.domain
  form.timezone = site.timezone
  saveError.value = null
}

const effectiveSnippetMode = computed<'domain' | 'id'>(() =>
  snippetMode.value === 'domain' && website.value?.domain ? 'domain' : 'id',
)

type SnippetToggleKey = 'performance' | 'errors' | 'doNotTrack' | 'excludeSearch' | 'excludeHash'

interface SnippetToggleOption {
  key: SnippetToggleKey
  attribute: string
  labelKey: MessageKey
  hintKey: MessageKey
}

/** Ordered so generated attributes always follow the same sequence. */
const SNIPPET_TOGGLE_OPTIONS: readonly SnippetToggleOption[] = [
  {
    key: 'performance',
    attribute: 'data-performance',
    labelKey: 'siteSettings.tracking.performance.label',
    hintKey: 'siteSettings.tracking.performance.hint',
  },
  {
    key: 'errors',
    attribute: 'data-errors',
    labelKey: 'siteSettings.tracking.errors.label',
    hintKey: 'siteSettings.tracking.errors.hint',
  },
  {
    key: 'doNotTrack',
    attribute: 'data-do-not-track',
    labelKey: 'siteSettings.tracking.doNotTrack.label',
    hintKey: 'siteSettings.tracking.doNotTrack.hint',
  },
  {
    key: 'excludeSearch',
    attribute: 'data-exclude-search',
    labelKey: 'siteSettings.tracking.excludeSearch.label',
    hintKey: 'siteSettings.tracking.excludeSearch.hint',
  },
  {
    key: 'excludeHash',
    attribute: 'data-exclude-hash',
    labelKey: 'siteSettings.tracking.excludeHash.label',
    hintKey: 'siteSettings.tracking.excludeHash.hint',
  },
]

const snippetOptions = reactive<Record<SnippetToggleKey, boolean>>({
  performance: false,
  errors: false,
  doNotTrack: false,
  excludeSearch: false,
  excludeHash: false,
})

// Options are not persisted: reset to off when another website is opened.
watch(
  () => website.value?.id,
  () => {
    for (const option of SNIPPET_TOGGLE_OPTIONS) snippetOptions[option.key] = false
  },
  { immediate: true },
)

const snippet = computed(() => {
  const script = `<script defer src="${window.location.origin}/script.js"`
  const attributes: string[] = []
  if (effectiveSnippetMode.value === 'id') {
    attributes.push(`data-website-id="${id.value}"`)
  }
  for (const option of SNIPPET_TOGGLE_OPTIONS) {
    if (snippetOptions[option.key]) attributes.push(`${option.attribute}="true"`)
  }
  const suffix = attributes.length > 0 ? ` ${attributes.join(' ')}` : ''
  return `${script}${suffix}>\u003c/script>`
})

async function copySnippet(): Promise<void> {
  const ok = await copyText(snippet.value)
  if (ok) toast.success(t('siteSettings.tracking.copied'))
  else toast.error(t('siteSettings.copyFailed'))
}

async function copyId(): Promise<void> {
  const ok = await copyText(id.value)
  if (ok) toast.success(t('siteSettings.idCopied'))
  else toast.error(t('siteSettings.copyFailed'))
}

const exportHref = computed(() => {
  const range = currentRange.value
  return api.exportPath(id.value, { startAt: range.startAt, endAt: range.endAt })
})

const exportRangeLabel = computed(() => {
  const range = currentRange.value
  return formatRangeLabel(range.startAt, range.endAt, timezone.value)
})

type DangerAction = 'reset' | 'delete'
const dangerAction = ref<DangerAction | null>(null)
const dangerBusy = ref(false)

const dangerTitle = computed(() =>
  dangerAction.value === 'delete'
    ? t('siteSettings.danger.delete.action')
    : t('siteSettings.danger.reset.action'),
)
const dangerConfirmLabel = computed(() =>
  dangerAction.value === 'delete'
    ? t('siteSettings.danger.delete.confirm')
    : t('siteSettings.danger.reset.confirm'),
)

function closeDanger(): void {
  if (dangerBusy.value) return
  dangerAction.value = null
}

async function runDanger(): Promise<void> {
  const site = website.value
  const action = dangerAction.value
  if (!site || !action || dangerBusy.value) return
  dangerBusy.value = true
  try {
    if (action === 'reset') {
      await websites.resetData(site.id)
      toast.success(t('siteSettings.danger.reset.success'))
      dangerAction.value = null
      return
    }
    await websites.remove(site.id)
    toast.success(t('siteSettings.danger.delete.success'))
    dangerAction.value = null
    navigate('/')
  } catch (error) {
    toast.error(
      errorMessage(
        error,
        action === 'reset'
          ? 'siteSettings.danger.reset.failed'
          : 'siteSettings.danger.delete.failed',
      ),
    )
  } finally {
    dangerBusy.value = false
  }
}
</script>

<template>
  <div class="page settings-page">
    <ErrorState
      v-if="detailError && !website"
      :title="t('sites.loadTitle')"
      :message="detailError"
      @retry="websites.ensure(id)"
    />

    <template v-else-if="website">
      <section class="settings-section">
        <header class="settings-head">
          <div>
            <h2 class="section-title">{{ t('siteSettings.info.title') }}</h2>
            <p class="field-hint">{{ t('siteSettings.info.hint') }}</p>
          </div>
        </header>
        <div class="settings-body">
          <form class="settings-form" @submit.prevent="save">
            <label class="field">
              <span class="field-label">{{ t('siteSettings.form.name') }}</span>
              <input v-model="form.name" class="input" type="text" maxlength="100" />
            </label>
            <label class="field">
              <span class="field-label">{{ t('siteSettings.form.domain') }}</span>
              <input
                v-model="form.domain"
                class="input"
                type="text"
                maxlength="500"
                placeholder="example.com"
                spellcheck="false"
              />
              <span class="field-hint">
                {{ t('siteSettings.form.domainHintPrefix') }}<code>*.example.com</code
                >{{ t('siteSettings.form.domainHintSuffix') }}
              </span>
            </label>
            <div class="field">
              <span class="field-label">{{ t('siteSettings.form.timezone') }}</span>
              <SelectMenu
                v-model="form.timezone"
                class="select-block"
                :options="timezoneOptions"
                :aria-label="t('siteSettings.form.timezone')"
              />
              <span class="field-hint">{{ t('siteSettings.form.timezoneHint') }}</span>
            </div>

            <p v-if="saveError" class="form-error" role="alert">{{ saveError }}</p>

            <div class="form-actions">
              <button class="btn btn-primary" type="submit" :disabled="saving || !dirty">
                {{ saving ? t('common.saving') : t('siteSettings.save') }}
              </button>
              <button
                v-if="dirty"
                class="btn btn-ghost"
                type="button"
                :disabled="saving"
                @click="resetForm"
              >
                {{ t('siteSettings.revert') }}
              </button>
            </div>
          </form>

          <div class="meta-footer">
            <span
              >{{ t('siteSettings.siteId') }}<code>{{ website.id }}</code></span
            >
            <button class="btn btn-sm btn-ghost" type="button" @click="copyId">
              {{ t('siteSettings.copyId') }}
            </button>
            <span class="meta-time">
              {{
                t('siteSettings.createdAt', {
                  date: formatDateTime(website.createdAt * 1000, timezone),
                })
              }}
            </span>
          </div>
        </div>
      </section>

      <section class="settings-section">
        <header class="settings-head">
          <div>
            <h2 class="section-title">{{ t('siteSettings.tracking.title') }}</h2>
            <p class="field-hint">{{ t('siteSettings.tracking.hint') }}</p>
          </div>
          <button class="btn btn-sm" type="button" @click="copySnippet">
            {{ t('siteSettings.tracking.copy') }}
          </button>
        </header>
        <div class="settings-body">
          <div class="snippet-toolbar">
            <div
              class="snippet-modes"
              role="tablist"
              :aria-label="t('siteSettings.tracking.modeAria')"
            >
              <button
                class="snippet-mode"
                type="button"
                role="tab"
                :aria-selected="effectiveSnippetMode === 'domain'"
                :disabled="!website.domain"
                :title="
                  website.domain
                    ? t('siteSettings.tracking.byDomainTitle')
                    : t('siteSettings.tracking.byDomainDisabled')
                "
                @click="snippetMode = 'domain'"
              >
                {{ t('siteSettings.tracking.byDomain') }}
              </button>
              <button
                class="snippet-mode"
                type="button"
                role="tab"
                :aria-selected="effectiveSnippetMode === 'id'"
                @click="snippetMode = 'id'"
              >
                {{ t('siteSettings.tracking.byId') }}
              </button>
            </div>
            <span class="snippet-mode-note">
              {{
                effectiveSnippetMode === 'domain'
                  ? t('siteSettings.tracking.byDomainNote')
                  : t('siteSettings.tracking.byIdNote')
              }}
            </span>
          </div>
          <div class="tracking-options">
            <p class="field-hint tracking-options-hint">
              {{ t('siteSettings.tracking.optionsHint') }}
            </p>
            <div
              class="tracking-toggles"
              role="group"
              :aria-label="t('siteSettings.tracking.optionsAria')"
            >
              <label
                v-for="option in SNIPPET_TOGGLE_OPTIONS"
                :key="option.key"
                class="tracking-toggle"
              >
                <span class="tracking-toggle-control">
                  <input
                    v-model="snippetOptions[option.key]"
                    class="tracking-toggle-input"
                    type="checkbox"
                    role="switch"
                    :aria-label="t(option.labelKey)"
                    :aria-describedby="`tracking-option-${option.key}-hint`"
                  />
                  <span class="tracking-toggle-track" aria-hidden="true" />
                </span>
                <span class="tracking-toggle-copy">
                  <span class="tracking-toggle-label">{{ t(option.labelKey) }}</span>
                  <span :id="`tracking-option-${option.key}-hint`" class="tracking-toggle-hint">
                    {{ t(option.hintKey) }}
                  </span>
                </span>
              </label>
            </div>
          </div>
          <pre class="code-block code-block-snippet">{{ snippet }}</pre>
          <p class="field-hint tracking-hint">
            <template v-if="effectiveSnippetMode === 'domain'">
              {{ t('siteSettings.tracking.domainPrefix') }}<code>data-website-id</code
              >{{ t('siteSettings.tracking.domainMiddle') }}<strong>{{ website.domain }}</strong
              >{{ t('siteSettings.tracking.domainSuffix') }}
            </template>
            <template v-else>
              {{ t('siteSettings.tracking.idPrefix') }}<code>data-website-id</code
              >{{ t('siteSettings.tracking.idSuffix') }}
            </template>
            {{ t('siteSettings.tracking.autoCollect') }}
          </p>
        </div>
      </section>

      <section class="settings-section">
        <header class="settings-head">
          <div>
            <h2 class="section-title">{{ t('siteSettings.data.title') }}</h2>
            <p class="field-hint">{{ t('siteSettings.data.hint') }}</p>
          </div>
        </header>
        <div class="settings-body data-row">
          <div class="data-info">
            <p class="data-range">
              {{ t('siteSettings.data.range') }}<span class="num">{{ exportRangeLabel }}</span>
            </p>
            <p class="field-hint">{{ t('siteSettings.data.hintDetail') }}</p>
          </div>
          <a class="btn" :href="exportHref">{{ t('siteSettings.data.export') }}</a>
        </div>
      </section>

      <ShareLinksSection :website-id="website.id" :timezone="timezone" />

      <FilterRulesSection :website-id="website.id" />

      <section class="settings-section danger-zone">
        <header class="settings-head">
          <div>
            <h2 class="section-title">{{ t('siteSettings.danger.title') }}</h2>
            <p class="field-hint">{{ t('siteSettings.danger.hint') }}</p>
          </div>
        </header>
        <div class="settings-body danger-rows">
          <div class="danger-row">
            <div>
              <p class="danger-title">{{ t('siteSettings.danger.reset.title') }}</p>
              <p class="field-hint">{{ t('siteSettings.danger.reset.hint') }}</p>
            </div>
            <button
              class="btn btn-sm btn-danger-outline"
              type="button"
              @click="dangerAction = 'reset'"
            >
              {{ t('siteSettings.danger.reset.action') }}
            </button>
          </div>
          <div class="danger-row">
            <div>
              <p class="danger-title">{{ t('siteSettings.danger.delete.title') }}</p>
              <p class="field-hint">{{ t('siteSettings.danger.delete.hint') }}</p>
            </div>
            <button class="btn btn-sm btn-danger" type="button" @click="dangerAction = 'delete'">
              {{ t('siteSettings.danger.delete.action') }}
            </button>
          </div>
        </div>
      </section>

      <OverlayPanel :open="dangerAction !== null" :title="dangerTitle" @close="closeDanger">
        <div class="confirm-body">
          <template v-if="dangerAction === 'reset'">
            <p>
              {{ t('siteSettings.danger.reset.prefix') }}<strong>{{ website.name }}</strong
              >{{ t('siteSettings.danger.reset.suffix') }}
            </p>
            <p class="field-hint">{{ t('siteSettings.danger.reset.note') }}</p>
          </template>
          <template v-else>
            <p>
              {{ t('siteSettings.danger.delete.prefix') }}<strong>{{ website.name }}</strong
              >{{ t('siteSettings.danger.delete.suffix') }}
            </p>
            <p class="field-hint">{{ t('siteSettings.danger.delete.note') }}</p>
          </template>
        </div>
        <template #footer>
          <button class="btn" type="button" :disabled="dangerBusy" @click="closeDanger">
            {{ t('common.cancel') }}
          </button>
          <button class="btn btn-danger" type="button" :disabled="dangerBusy" @click="runDanger">
            {{ dangerBusy ? t('siteSettings.working') : dangerConfirmLabel }}
          </button>
        </template>
      </OverlayPanel>
    </template>

    <EmptyState
      v-else-if="!detailError"
      :title="t('siteSettings.loading')"
      :description="t('siteSettings.loadingHint')"
    />
  </div>
</template>
