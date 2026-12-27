<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, api } from '../api/client'
import type {
  APIToken,
  APITokenSecret,
  BadgeMetric,
  BadgePeriod,
  GeoIPLocalStatus,
  GeoIPProvider,
  GeoIPSettings,
  GeoIPTestResult,
  StorageStatus,
} from '../api/types'
import DateTimePicker from '../components/DateTimePicker.vue'
import ErrorState from '../components/ErrorState.vue'
import FileDrop from '../components/FileDrop.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import SelectMenu from '../components/SelectMenu.vue'
import WebhooksSection from '../components/WebhooksSection.vue'
import { localeTag, t } from '../i18n'
import type { MessageKey } from '../i18n'
import { copyText } from '../lib/clipboard'
import { countryLabel } from '../lib/countries'
import { errorMessage } from '../lib/errors'
import { formatBytes, formatDateTime, formatDuration, formatNumber } from '../lib/format'
import { toast } from '../lib/toast'
import { buildBadgeMarkdown, buildBadgeUrl, tokenStatus } from '../lib/tokens'
import type { TokenStatus } from '../lib/tokens'
import { useRoute } from '../router'
import type { SettingsSection } from '../router'
import { websites } from '../stores/websites'

const route = useRoute()

const PROVIDERS: readonly {
  value: GeoIPProvider
  labelKey: MessageKey
  descriptionKey: MessageKey
}[] = [
  {
    value: 'local',
    labelKey: 'systemSettings.provider.localLabel',
    descriptionKey: 'systemSettings.provider.localDescription',
  },
  {
    value: 'ipinfo',
    labelKey: 'systemSettings.provider.ipinfoLabel',
    descriptionKey: 'systemSettings.provider.ipinfoDescription',
  },
  {
    value: 'ipapi',
    labelKey: 'systemSettings.provider.ipapiLabel',
    descriptionKey: 'systemSettings.provider.ipapiDescription',
  },
]

const providerOptions = computed(() =>
  PROVIDERS.map((provider) => ({
    value: provider.value,
    label: t(provider.labelKey),
    description: t(provider.descriptionKey),
  })),
)

/** The page is split into one section per address; the nav lists them. */
const SECTIONS: readonly { id: SettingsSection; labelKey: MessageKey; hintKey: MessageKey }[] = [
  {
    id: 'provider',
    labelKey: 'systemSettings.provider.title',
    hintKey: 'systemSettings.sections.providerHint',
  },
  {
    id: 'local',
    labelKey: 'systemSettings.local.title',
    hintKey: 'systemSettings.sections.localHint',
  },
  {
    id: 'test',
    labelKey: 'systemSettings.test.title',
    hintKey: 'systemSettings.sections.testHint',
  },
  {
    id: 'storage',
    labelKey: 'systemSettings.storage.title',
    hintKey: 'systemSettings.sections.storageHint',
  },
  {
    id: 'tokens',
    labelKey: 'apiTokens.title',
    hintKey: 'apiTokens.sections.hint',
  },
  {
    id: 'webhooks',
    labelKey: 'webhooks.title',
    hintKey: 'webhooks.sectionHint',
  },
]

const section = computed<SettingsSection>(
  () => (route.value.params.section as SettingsSection | undefined) ?? 'provider',
)

const loading = ref(true)
const loadError = ref<string | null>(null)
const settings = ref<GeoIPSettings | null>(null)

const form = reactive<{ provider: GeoIPProvider; token: string; allowInsecure: boolean }>({
  provider: 'local',
  token: '',
  allowInsecure: false,
})
const saving = ref(false)
const saveError = ref<string | null>(null)
const clearingToken = ref(false)

const testIp = ref('8.8.8.8')
const testing = ref(false)
const testError = ref<string | null>(null)
const testResult = ref<GeoIPTestResult | null>(null)

// -- local city database ----------------------------------------------------

const GEOIP_POLL_MS = 1500
const MONTH_PATTERN = /^\d{4}-(0[1-9]|1[0-2])$/
const UPLOAD_MAX_BYTES = 512 * 1024 * 1024

const local = ref<GeoIPLocalStatus | null>(null)
const localLoading = ref(true)
const localLoadError = ref<string | null>(null)
const localActionError = ref<string | null>(null)
const downloadStarting = ref(false)
const uploading = ref(false)
const removing = ref(false)
const savingSource = ref(false)
const checking = ref(false)
const monthInput = ref('')
const sourceInput = ref('')
const uploadFile = ref<File | null>(null)
const uploadProgress = ref<number | null>(null)
const removeOpen = ref(false)
let pollTimer: number | undefined
let wasDownloading = false
let uploadController: AbortController | null = null

// -- data retention and storage --------------------------------------------

const storage = ref<StorageStatus | null>(null)
const storageLoading = ref(true)
const storageLoadError = ref<string | null>(null)
const storageActionError = ref<string | null>(null)
const storageBusy = ref(false)

const dirty = computed(() => {
  const current = settings.value
  if (!current) return false
  return (
    form.provider !== current.provider ||
    form.token.trim() !== '' ||
    form.allowInsecure !== current.allowInsecure
  )
})

const providerLabel = computed(() => {
  const match = PROVIDERS.find((provider) => provider.value === form.provider)
  return match ? t(match.labelKey) : form.provider
})

const localSourceLabel = computed(() => {
  switch (settings.value?.localSource) {
    case 'managed':
      return t('systemSettings.localSource.managed')
    case 'embedded':
      return t('systemSettings.localSource.embedded')
    case 'file':
      return t('systemSettings.localSource.file')
    default:
      return t('systemSettings.localSource.none')
  }
})

const tokenHint = computed(() => {
  if (!settings.value?.tokenConfigured) return t('systemSettings.provider.tokenMissing')
  return settings.value.tokenHint || t('systemSettings.provider.tokenSavedHidden')
})

const providerHint = computed(() => {
  switch (form.provider) {
    case 'ipinfo':
      return t('systemSettings.provider.ipinfoHint')
    case 'ipapi':
      return t('systemSettings.provider.ipapiHint')
    default:
      return t('systemSettings.provider.localHint')
  }
})

function isDownloadActive(state: string | undefined): boolean {
  return state === 'downloading' || state === 'validating'
}

/** Label for the database actually mounted by the server (authoritative for this section). */
const localDBLabel = computed(() => {
  switch (local.value?.source) {
    case 'managed':
      return t('systemSettings.localSource.managed')
    case 'file':
      return t('systemSettings.localDB.file')
    case 'embedded':
      return t('systemSettings.localDB.embedded')
    default:
      return t('systemSettings.localDB.none')
  }
})

const downloadState = computed(() => local.value?.download ?? null)
const downloadActive = computed(() => isDownloadActive(downloadState.value?.state))
const downloadPercent = computed(() => {
  const state = downloadState.value
  if (!state || state.totalBytes <= 0) return null
  return Math.min(100, Math.max(0, Math.round((state.downloadedBytes / state.totalBytes) * 100)))
})

const installedLabel = computed(() => {
  const value = local.value
  if (!value) return '—'
  if (value.installedMonth) return value.installedMonth
  return value.managed ? t('systemSettings.local.installedUnknownUploaded') : '—'
})

const latestLabel = computed(() => {
  const value = local.value
  if (value?.latestMonth) return value.latestMonth
  if (value?.latestError) return t('systemSettings.latest.checkFailed')
  if (checking.value) return t('systemSettings.local.checking')
  return t('systemSettings.latest.unchecked')
})

const buildTimeLabel = computed(() => {
  const seconds = local.value?.buildTime ?? 0
  if (!seconds) return t('systemSettings.unknown')
  return new Date(seconds * 1000).toLocaleString(localeTag(), { hour12: false })
})

const sizeLabel = computed(() => formatBytes(local.value?.sizeBytes ?? 0))

const progressLabel = computed(() => {
  const state = downloadState.value
  if (!state) return ''
  if (state.state === 'validating') {
    return t('systemSettings.download.validating', {
      file: state.month || t('systemSettings.download.fileFallback'),
    })
  }
  if (state.state === 'failed') return state.error || t('systemSettings.download.failed')
  const done = formatBytes(state.downloadedBytes)
  if (state.totalBytes > 0) {
    return t('systemSettings.download.progress', {
      month: state.month,
      done,
      total: formatBytes(state.totalBytes),
      percent: downloadPercent.value ?? 0,
    })
  }
  return t('systemSettings.download.progressPartial', { month: state.month, done })
})

const resumeLabel = computed(() => {
  const resume = local.value?.resume
  if (!resume || resume.bytes <= 0) return ''
  const month = resume.month || t('systemSettings.download.resumeLast')
  return resume.totalBytes > 0
    ? t('systemSettings.download.resumeProgressTotal', {
        month,
        done: formatBytes(resume.bytes),
        total: formatBytes(resume.totalBytes),
      })
    : t('systemSettings.download.resumeProgress', { month, done: formatBytes(resume.bytes) })
})

/**
 * What the primary download button does. `current` means the newest release is
 * already mounted, so downloading it again would only waste bandwidth.
 */
type DownloadAction = 'busy' | 'resume' | 'update' | 'current' | 'install'

const downloadAction = computed<DownloadAction>(() => {
  if (downloadActive.value) return 'busy'
  const value = local.value
  if (value?.resume && value.resume.bytes > 0) return 'resume'
  if (value?.updateAvailable) return 'update'
  if (value?.latestMonth && value.installedMonth === value.latestMonth) return 'current'
  return 'install'
})

const primaryDownloadLabel = computed(() => {
  switch (downloadAction.value) {
    case 'busy':
      return t('systemSettings.download.busy')
    case 'resume':
      return t('systemSettings.download.resume', {
        size: formatBytes(local.value?.resume?.bytes),
      })
    case 'update':
      return t('systemSettings.download.updateTo', { month: local.value?.latestMonth ?? '' })
    case 'current':
      return t('systemSettings.download.current')
    default:
      return local.value?.latestMonth
        ? t('systemSettings.download.withMonth', { month: local.value.latestMonth })
        : t('systemSettings.download.install')
  }
})

function countryDisplay(value: string): string {
  return value ? countryLabel(value) : '—'
}

function sourceLabel(value: string): string {
  switch (value) {
    case 'ipinfo':
      return t('systemSettings.provider.ipinfoLabel')
    case 'ipapi':
      return t('systemSettings.provider.ipapiLabel')
    case 'local':
      return t('systemSettings.provider.localLabel')
    default:
      return value || '—'
  }
}

function timestampLabel(seconds: number): string {
  if (!seconds) return '—'
  return new Date(seconds * 1000).toLocaleString(localeTag(), { hour12: false })
}

const storageStatusLabel = computed(() => {
  const current = storage.value
  if (!current) return '—'
  if (!current.enabled) return t('systemSettings.storage.statusDisabled')
  if (current.paused) return t('systemSettings.storage.statusPaused')
  if (current.running) return t('systemSettings.storage.statusRunning')
  return t('systemSettings.storage.statusIdle')
})

const retentionLabel = computed(() => {
  const current = storage.value
  if (!current) return '—'
  return current.enabled
    ? t('systemSettings.storage.retentionDaysValue', { days: current.retentionDays })
    : t('systemSettings.storage.disabled')
})

const vacuumThresholdLabel = computed(() => {
  const current = storage.value
  if (!current) return '—'
  if (current.vacuumThreshold <= 0) return t('systemSettings.storage.vacuumDisabled')
  return t('systemSettings.storage.vacuumThresholdValue', {
    rows: formatNumber(current.vacuumThreshold),
  })
})

const lastCleanupLabel = computed(() => {
  const current = storage.value
  if (!current?.lastCleanupAt) return t('systemSettings.storage.never')
  return timestampLabel(current.lastCleanupAt)
})

const cleanupResultLabel = computed(() => {
  const current = storage.value
  if (!current?.lastCleanupAt) return '—'
  return t('systemSettings.storage.cleanupCounts', {
    events: formatNumber(current.lastCleanupEvents),
    sessions: formatNumber(current.lastCleanupSessions),
  })
})

const totalDeletedLabel = computed(() => {
  const current = storage.value
  if (!current) return '—'
  return t('systemSettings.storage.cleanupCounts', {
    events: formatNumber(current.totalEventsDeleted),
    sessions: formatNumber(current.totalSessionsDeleted),
  })
})

const lastVacuumLabel = computed(() => {
  const current = storage.value
  if (!current?.lastVacuumAt) return t('systemSettings.storage.vacuumNever')
  return timestampLabel(current.lastVacuumAt)
})

const walSizeLabel = computed(() => {
  const bytes = storage.value?.walBytes ?? 0
  return bytes > 0 ? formatBytes(bytes) : '0 B'
})

const pauseButtonLabel = computed(() => {
  const current = storage.value
  if (!current) return t('systemSettings.storage.pause')
  if (storageBusy.value) {
    return current.paused
      ? t('systemSettings.storage.resuming')
      : t('systemSettings.storage.pausing')
  }
  return current.paused ? t('systemSettings.storage.resume') : t('systemSettings.storage.pause')
})

async function loadStorage(): Promise<void> {
  storageLoading.value = true
  storageLoadError.value = null
  try {
    storage.value = await api.storageStatus()
  } catch (error) {
    storageLoadError.value = errorMessage(error, 'systemSettings.storage.loadFailed')
  } finally {
    storageLoading.value = false
  }
}

async function toggleRetention(): Promise<void> {
  const current = storage.value
  if (!current || storageBusy.value) return
  storageBusy.value = true
  storageActionError.value = null
  try {
    storage.value = current.paused ? await api.resumeRetention() : await api.pauseRetention()
    toast.success(
      t(
        storage.value.paused
          ? 'systemSettings.storage.toastPaused'
          : 'systemSettings.storage.toastResumed',
      ),
    )
  } catch (error) {
    storageActionError.value = errorMessage(error, 'systemSettings.storage.actionFailed')
  } finally {
    storageBusy.value = false
  }
}

async function load(): Promise<void> {
  loading.value = true
  loadError.value = null
  try {
    const loaded = await api.geoipSettings()
    applySettings(loaded)
  } catch (error) {
    loadError.value = errorMessage(error, 'systemSettings.loadFailed')
  } finally {
    loading.value = false
  }
}

function applySettings(loaded: GeoIPSettings): void {
  settings.value = loaded
  form.provider = loaded.provider
  form.token = ''
  form.allowInsecure = loaded.allowInsecure
  testResult.value = null
}

async function save(): Promise<void> {
  if (!dirty.value || saving.value) return
  saving.value = true
  saveError.value = null
  try {
    const updated = await api.updateGeoipSettings({
      provider: form.provider,
      token: form.token.trim() || undefined,
      allowInsecure: form.allowInsecure,
    })
    applySettings(updated)
    toast.success(t('systemSettings.toast.settingsSaved'))
  } catch (error) {
    saveError.value = errorMessage(error, 'systemSettings.provider.saveFailed')
  } finally {
    saving.value = false
  }
}

async function clearToken(): Promise<void> {
  if (clearingToken.value || !settings.value?.tokenConfigured) return
  clearingToken.value = true
  saveError.value = null
  try {
    const updated = await api.updateGeoipSettings({ provider: 'local', clearToken: true })
    applySettings(updated)
    toast.success(t('systemSettings.toast.tokenCleared'))
  } catch (error) {
    saveError.value = errorMessage(error, 'systemSettings.provider.clearTokenFailed')
  } finally {
    clearingToken.value = false
  }
}

async function runTest(): Promise<void> {
  if (testing.value) return
  const ip = testIp.value.trim()
  if (!ip) {
    testError.value = t('systemSettings.test.emptyIp')
    return
  }
  testing.value = true
  testError.value = null
  testResult.value = null
  try {
    testResult.value = await api.testGeoip(ip)
  } catch (error) {
    testError.value = errorMessage(error, 'systemSettings.test.failed')
  } finally {
    testing.value = false
  }
}

function stopPolling(): void {
  if (pollTimer === undefined) return
  window.clearInterval(pollTimer)
  pollTimer = undefined
}

function startPolling(): void {
  if (pollTimer !== undefined) return
  pollTimer = window.setInterval(() => {
    void refreshLocal(true)
  }, GEOIP_POLL_MS)
}

/** Loads the local database state; `quiet` only refreshes during polling. */
async function refreshLocal(quiet = false): Promise<void> {
  try {
    const status = await api.geoipLocal()
    local.value = status
    if (!quiet) {
      localLoadError.value = null
      sourceInput.value = status.urlTemplate
    }
    if (isDownloadActive(status.download.state)) {
      wasDownloading = true
      startPolling()
      return
    }
    if (wasDownloading) {
      wasDownloading = false
      stopPolling()
      if (status.download.state === 'failed') {
        toast.error(status.download.error || t('systemSettings.upload.downloadFailed'))
      } else {
        toast.success(t('systemSettings.upload.mounted'))
      }
      sourceInput.value = status.urlTemplate
    }
  } catch (error) {
    if (!quiet) {
      localLoadError.value = errorMessage(error, 'systemSettings.local.loadFailed')
    }
    stopPolling()
  } finally {
    localLoading.value = false
  }
}

async function loadLocal(): Promise<void> {
  localLoading.value = true
  localLoadError.value = null
  await refreshLocal()
}

/**
 * Checks the newest published release. The server caches the answer, so this is
 * cheap on every visit and only the "check again" button forces a probe.
 */
async function checkLatest(refresh: boolean): Promise<void> {
  if (checking.value) return
  checking.value = true
  try {
    local.value = await api.checkGeoipLatest(refresh)
  } catch (error) {
    if (refresh) {
      localActionError.value = errorMessage(error, 'systemSettings.local.checkFailed')
    }
  } finally {
    checking.value = false
  }
}

async function runDownload(month: string, force: boolean): Promise<void> {
  if (downloadStarting.value || downloadActive.value) return
  downloadStarting.value = true
  localActionError.value = null
  try {
    local.value = await api.downloadGeoipLocal(month || undefined, force)
    wasDownloading = true
    startPolling()
  } catch (error) {
    if (error instanceof ApiError && error.code === 'geo_already_current') {
      toast.info(t('systemSettings.toast.alreadyCurrent'))
      await refreshLocal()
      return
    }
    localActionError.value = errorMessage(error, 'systemSettings.download.startFailed')
  } finally {
    downloadStarting.value = false
  }
}

function startPrimaryDownload(): void {
  switch (downloadAction.value) {
    case 'resume':
      // Resuming keeps the release the partial file belongs to.
      void runDownload(local.value?.resume?.month ?? '', false)
      return
    case 'update':
      void runDownload(local.value?.latestMonth ?? '', false)
      return
    case 'install':
      void runDownload('', false)
      return
    default:
      return
  }
}

/** Re-installs the mounted release, for a repair after a suspected bad file. */
function redownload(): void {
  void runDownload(local.value?.latestMonth || local.value?.installedMonth || '', true)
}

function startMonthDownload(): void {
  const month = monthInput.value.trim()
  if (month && !MONTH_PATTERN.test(month)) {
    localActionError.value = t('systemSettings.download.monthFormat')
    return
  }
  void runDownload(month, false)
}

function onDropError(message: string): void {
  localActionError.value = message
}

async function uploadSelected(): Promise<void> {
  const file = uploadFile.value
  if (!file || uploading.value || downloadActive.value) return
  uploading.value = true
  uploadProgress.value = 0
  localActionError.value = null
  const controller = new AbortController()
  uploadController = controller
  try {
    const status = await api.uploadGeoipLocal(
      file,
      (loaded, total) => {
        uploadProgress.value = total > 0 ? Math.min(100, Math.round((loaded / total) * 100)) : null
      },
      controller.signal,
    )
    local.value = status
    wasDownloading = false
    stopPolling()
    sourceInput.value = status.urlTemplate
    uploadFile.value = null
    toast.success(t('systemSettings.upload.done'))
  } catch (error) {
    if (error instanceof ApiError && error.code === 'aborted') {
      toast.info(t('systemSettings.upload.canceled'))
    } else {
      localActionError.value = errorMessage(error, 'systemSettings.upload.failed')
    }
  } finally {
    uploading.value = false
    uploadProgress.value = null
    uploadController = null
  }
}

function cancelUpload(): void {
  uploadController?.abort()
}

async function saveSource(): Promise<void> {
  if (savingSource.value) return
  savingSource.value = true
  localActionError.value = null
  try {
    const status = await api.updateGeoipLocalSource(sourceInput.value.trim())
    local.value = status
    sourceInput.value = status.urlTemplate
    toast.success(t('systemSettings.source.saved'))
  } catch (error) {
    localActionError.value = errorMessage(error, 'systemSettings.source.saveFailed')
  } finally {
    savingSource.value = false
  }
}

async function removeLocal(): Promise<void> {
  if (removing.value) return
  removing.value = true
  localActionError.value = null
  try {
    const status = await api.removeGeoipLocal()
    local.value = status
    wasDownloading = false
    stopPolling()
    sourceInput.value = status.urlTemplate
    removeOpen.value = false
    toast.success(t('systemSettings.remove.done'))
  } catch (error) {
    localActionError.value = errorMessage(error, 'systemSettings.remove.failed')
  } finally {
    removing.value = false
  }
}

// -- API tokens --------------------------------------------------------------

const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

const tokens = ref<APIToken[]>([])
const tokensLoading = ref(true)
const tokensError = ref<string | null>(null)

const tokenForm = reactive<{ name: string; websiteId: string; expiresAt: number | null }>({
  name: '',
  websiteId: '',
  expiresAt: null,
})
const creatingToken = ref(false)
const createTokenError = ref<string | null>(null)

const reveal = ref<APITokenSecret | null>(null)
const revealSiteId = ref('')
const revealMetric = ref<BadgeMetric>('pageviews')
const revealPeriod = ref<BadgePeriod>('today')
const revealLabel = ref('')

const confirmAction = ref<{ kind: 'rotate' | 'revoke'; token: APIToken } | null>(null)
const confirmBusy = ref(false)
const confirmError = ref<string | null>(null)

const tokenScopeOptions = computed(() => [
  { value: '', label: t('apiTokens.form.scopeAll') },
  ...websites.state.items.map((site) => ({ value: site.id, label: site.name })),
])

const tokenBadgeSiteOptions = computed(() =>
  websites.state.items.map((site) => ({ value: site.id, label: site.name })),
)

const badgeMetricOptions = computed<{ value: BadgeMetric; label: string }[]>(() => [
  { value: 'pageviews', label: t('apiTokens.reveal.metricPageviews') },
  { value: 'visitors', label: t('apiTokens.reveal.metricVisitors') },
])

const badgePeriodOptions = computed<{ value: BadgePeriod; label: string }[]>(() => [
  { value: 'today', label: t('apiTokens.reveal.periodToday') },
  { value: '24h', label: t('apiTokens.reveal.period24h') },
  { value: '7d', label: t('apiTokens.reveal.period7d') },
  { value: '30d', label: t('apiTokens.reveal.period30d') },
])

const revealBadgeUrl = computed(() => {
  const current = reveal.value
  if (!current || !revealSiteId.value) return ''
  return buildBadgeUrl(window.location.origin, revealSiteId.value, current.token, {
    metric: revealMetric.value,
    period: revealPeriod.value,
    label: revealLabel.value,
  })
})

const revealBadgePlaceholder = computed(() => {
  const current = reveal.value
  if (!current) return ''
  return `${window.location.origin}/badge/{websiteId}.svg?token=${current.token}`
})

const revealBadgeMarkdown = computed(() => {
  const url = revealBadgeUrl.value
  if (!url) return ''
  const alt =
    revealLabel.value.trim() ||
    t(
      revealMetric.value === 'visitors'
        ? 'apiTokens.reveal.metricVisitors'
        : 'apiTokens.reveal.metricPageviews',
    )
  return buildBadgeMarkdown(alt, url)
})

const confirmTitle = computed(() => {
  const action = confirmAction.value
  if (!action) return ''
  return t(
    action.kind === 'rotate' ? 'apiTokens.rotate.confirmTitle' : 'apiTokens.revoke.confirmTitle',
  )
})

const confirmBody = computed(() => {
  const action = confirmAction.value
  if (!action) return ''
  return t(
    action.kind === 'rotate' ? 'apiTokens.rotate.confirmBody' : 'apiTokens.revoke.confirmBody',
    { name: action.token.name },
  )
})

const confirmHint = computed(() => {
  const action = confirmAction.value
  if (!action) return ''
  return t(
    action.kind === 'rotate' ? 'apiTokens.rotate.confirmHint' : 'apiTokens.revoke.confirmHint',
  )
})

const confirmLabel = computed(() => {
  const action = confirmAction.value
  if (!action) return ''
  return t(action.kind === 'rotate' ? 'apiTokens.rotate.confirm' : 'apiTokens.revoke.confirm')
})

const confirmWorkingLabel = computed(() => {
  const action = confirmAction.value
  if (!action) return ''
  return t(action.kind === 'rotate' ? 'apiTokens.rotate.working' : 'apiTokens.revoke.working')
})

function recordOf(secret: APITokenSecret): APIToken {
  return {
    id: secret.id,
    name: secret.name,
    prefix: secret.prefix,
    websiteId: secret.websiteId,
    createdAt: secret.createdAt,
    lastUsedAt: secret.lastUsedAt,
    expiresAt: secret.expiresAt,
    revokedAt: secret.revokedAt,
  }
}

function applyReveal(secret: APITokenSecret): void {
  reveal.value = secret
  revealSiteId.value = secret.websiteId || websites.state.items[0]?.id || ''
  revealMetric.value = 'pageviews'
  revealPeriod.value = 'today'
  revealLabel.value = ''
}

async function loadTokens(): Promise<void> {
  tokensLoading.value = true
  tokensError.value = null
  try {
    tokens.value = await api.listTokens()
  } catch (error) {
    tokensError.value = errorMessage(error, 'apiTokens.loadFailed')
  } finally {
    tokensLoading.value = false
  }
}

function scopeLabel(websiteId: string): string {
  if (!websiteId) return t('apiTokens.list.scopeAll')
  const site = websites.state.items.find((item) => item.id === websiteId)
  return site ? site.name : t('apiTokens.list.scopeWebsiteFallback', { id: websiteId })
}

function tokenStatusOf(token: APIToken): TokenStatus {
  return tokenStatus(token, Math.floor(Date.now() / 1000))
}

function tokenStatusLabel(token: APIToken): string {
  switch (tokenStatusOf(token)) {
    case 'revoked':
      return t('apiTokens.list.statusRevoked')
    case 'expired':
      return t('apiTokens.list.statusExpired')
    default:
      return t('apiTokens.list.statusActive')
  }
}

function tokenStatusBadgeClass(token: APIToken): string {
  switch (tokenStatusOf(token)) {
    case 'revoked':
      return 'badge badge-muted'
    case 'expired':
      return 'badge badge-danger'
    default:
      return 'badge'
  }
}

function formatTokenTime(seconds: number | null, fallbackKey: MessageKey): string {
  if (seconds === null) return t(fallbackKey)
  return formatDateTime(seconds * 1000, browserZone)
}

async function createToken(): Promise<void> {
  if (creatingToken.value) return
  const name = tokenForm.name.trim()
  if (!name) {
    createTokenError.value = t('apiTokens.form.nameRequired')
    return
  }
  if (name.length > 100) {
    createTokenError.value = t('apiTokens.form.nameTooLong')
    return
  }
  let expiresAt: number | undefined
  const expiresAtMs = tokenForm.expiresAt
  if (expiresAtMs !== null) {
    if (!Number.isFinite(expiresAtMs)) {
      createTokenError.value = t('apiTokens.form.expiresInvalid')
      return
    }
    expiresAt = Math.floor(expiresAtMs / 1000)
    if (expiresAt <= Math.floor(Date.now() / 1000)) {
      createTokenError.value = t('apiTokens.form.expiresFuture')
      return
    }
  }

  creatingToken.value = true
  createTokenError.value = null
  try {
    const created = await api.createToken({
      name,
      ...(tokenForm.websiteId ? { websiteId: tokenForm.websiteId } : {}),
      ...(expiresAt !== undefined ? { expiresAt } : {}),
    })
    tokens.value = [recordOf(created), ...tokens.value.filter((item) => item.id !== created.id)]
    applyReveal(created)
    tokenForm.name = ''
    tokenForm.websiteId = ''
    tokenForm.expiresAt = null
    toast.success(t('apiTokens.created'))
  } catch (error) {
    createTokenError.value = errorMessage(error, 'apiTokens.form.createFailed')
  } finally {
    creatingToken.value = false
  }
}

async function copyValue(value: string, successKey: MessageKey): Promise<void> {
  if (!value) return
  const ok = await copyText(value)
  if (ok) toast.success(t(successKey))
  else toast.error(t('apiTokens.copyFailed'))
}

function openConfirm(kind: 'rotate' | 'revoke', token: APIToken): void {
  if (confirmBusy.value) return
  confirmError.value = null
  confirmAction.value = { kind, token }
}

function closeConfirm(): void {
  if (confirmBusy.value) return
  confirmAction.value = null
  confirmError.value = null
}

async function runConfirm(): Promise<void> {
  const action = confirmAction.value
  if (!action || confirmBusy.value) return
  confirmBusy.value = true
  confirmError.value = null
  try {
    if (action.kind === 'rotate') {
      const rotated = await api.rotateToken(action.token.id)
      const record = recordOf(rotated)
      tokens.value = tokens.value.map((item) => (item.id === record.id ? record : item))
      applyReveal(rotated)
      confirmAction.value = null
      toast.success(t('apiTokens.rotated'))
    } else {
      await api.revokeToken(action.token.id)
      const revokedAt = Math.floor(Date.now() / 1000)
      tokens.value = tokens.value.map((item) =>
        item.id === action.token.id ? { ...item, revokedAt: item.revokedAt ?? revokedAt } : item,
      )
      if (reveal.value?.id === action.token.id) reveal.value = null
      confirmAction.value = null
      toast.success(t('apiTokens.revoked'))
    }
  } catch (error) {
    confirmError.value = errorMessage(
      error,
      action.kind === 'rotate' ? 'apiTokens.rotate.failed' : 'apiTokens.revoke.failed',
    )
  } finally {
    confirmBusy.value = false
  }
}

watch(
  () => websites.state.items,
  (items) => {
    if (reveal.value && !revealSiteId.value && items.length > 0) {
      revealSiteId.value = items[0].id
    }
  },
)

onMounted(() => {
  void load()
  void loadLocal()
  void checkLatest(false)
  void loadStorage()
  void loadTokens()
  if (!websites.state.loaded) void websites.load()
})

onBeforeUnmount(() => {
  stopPolling()
  uploadController?.abort()
})
</script>

<template>
  <div class="page settings-page settings-page--split">
    <header class="page-head">
      <div>
        <h1 class="page-title">{{ t('systemSettings.title') }}</h1>
        <p class="page-sub">{{ t('systemSettings.subtitle') }}</p>
      </div>
    </header>

    <ErrorState
      v-if="loadError"
      :title="t('systemSettings.loadErrorTitle')"
      :message="loadError"
      @retry="load"
    />

    <div v-else-if="loading" class="settings-loading">
      <div class="skeleton skeleton-row" />
      <div class="skeleton skeleton-row" />
    </div>

    <div v-else class="settings-layout">
      <div class="settings-main">
        <section v-show="section === 'provider'" class="settings-section">
          <header class="settings-head">
            <div>
              <h2 class="section-title">{{ t('systemSettings.provider.title') }}</h2>
              <p class="field-hint">{{ t('systemSettings.provider.description') }}</p>
            </div>
            <span class="badge">{{ providerLabel }}</span>
          </header>

          <div class="settings-body">
            <dl class="detail-grid detail-grid-compact geoip-status">
              <div>
                <dt>{{ t('systemSettings.provider.localSourceLabel') }}</dt>
                <dd>{{ localSourceLabel }}</dd>
              </div>
              <div>
                <dt>{{ t('systemSettings.citySupportLabel') }}</dt>
                <dd>
                  {{
                    settings?.localCityAvailable
                      ? t('systemSettings.provider.citySupported')
                      : t('systemSettings.provider.cityCountryOnly')
                  }}
                </dd>
              </div>
              <div>
                <dt>IPinfo token</dt>
                <dd class="mono">{{ tokenHint }}</dd>
              </div>
              <div>
                <dt>{{ t('systemSettings.provider.onlineSourceLabel') }}</dt>
                <dd>
                  {{
                    settings?.provider === 'local'
                      ? t('systemSettings.provider.onlineDisabled')
                      : providerLabel
                  }}
                </dd>
              </div>
            </dl>

            <form class="settings-form" @submit.prevent="save">
              <label class="field">
                <span class="field-label">{{ t('systemSettings.provider.querySourceLabel') }}</span>
                <SelectMenu
                  v-model="form.provider"
                  class="select-block"
                  :options="providerOptions"
                  :aria-label="t('systemSettings.provider.querySourceAria')"
                />
                <span class="field-hint">{{ providerHint }}</span>
              </label>

              <label v-if="form.provider === 'ipinfo'" class="field">
                <span class="field-label">IPinfo token</span>
                <input
                  v-model="form.token"
                  class="input"
                  type="password"
                  autocomplete="off"
                  spellcheck="false"
                  :placeholder="t('systemSettings.provider.tokenPlaceholder')"
                />
                <span class="field-hint">
                  {{ t('systemSettings.provider.tokenCurrentPrefix') }}<code>{{ tokenHint }}</code
                  >{{ t('systemSettings.provider.tokenCurrentSuffix') }}
                </span>
              </label>

              <p v-if="saveError" class="form-error" role="alert">{{ saveError }}</p>

              <template v-if="form.provider === 'ipapi'">
                <div class="notice notice-warn settings-notice">
                  <div>
                    <p class="notice-title">{{ t('systemSettings.provider.insecureTitle') }}</p>
                    <p class="notice-text">{{ t('systemSettings.provider.insecureText') }}</p>
                  </div>
                </div>
                <label class="field checkbox-field">
                  <input v-model="form.allowInsecure" type="checkbox" />
                  <span class="field-hint">{{
                    t('systemSettings.provider.allowInsecureLabel')
                  }}</span>
                </label>
              </template>

              <div class="form-actions">
                <button
                  class="btn btn-primary"
                  type="submit"
                  :disabled="saving || !dirty || (form.provider === 'ipapi' && !form.allowInsecure)"
                >
                  {{
                    saving ? t('systemSettings.provider.saving') : t('systemSettings.provider.save')
                  }}
                </button>
                <button
                  v-if="settings?.tokenConfigured"
                  class="btn btn-ghost"
                  type="button"
                  :disabled="clearingToken || saving"
                  @click="clearToken"
                >
                  {{
                    clearingToken
                      ? t('systemSettings.provider.clearingToken')
                      : t('systemSettings.provider.clearToken')
                  }}
                </button>
              </div>
            </form>

            <div class="notice notice-warn settings-notice">
              <div>
                <p class="notice-title">{{ t('systemSettings.provider.privacyTitle') }}</p>
                <p class="notice-text">{{ t('systemSettings.provider.privacyText') }}</p>
              </div>
            </div>
          </div>
        </section>

        <section v-show="section === 'local'" class="settings-section">
          <header class="settings-head">
            <div>
              <h2 class="section-title">{{ t('systemSettings.local.title') }}</h2>
              <p class="field-hint">{{ t('systemSettings.local.description') }}</p>
            </div>
            <div class="settings-head-tools">
              <span class="badge">{{ localDBLabel }}</span>
              <button
                class="btn btn-ghost btn-sm"
                type="button"
                :disabled="checking || localLoading"
                @click="checkLatest(true)"
              >
                {{
                  checking
                    ? t('systemSettings.local.checking')
                    : t('systemSettings.local.checkUpdate')
                }}
              </button>
            </div>
          </header>

          <div class="settings-body">
            <ErrorState
              v-if="localLoadError"
              :title="t('systemSettings.local.loadErrorTitle')"
              :message="localLoadError"
              @retry="loadLocal"
            />

            <div v-else-if="localLoading" class="settings-loading">
              <div class="skeleton skeleton-row" />
            </div>

            <template v-else>
              <dl class="detail-grid detail-grid-compact geoip-status">
                <div>
                  <dt>{{ t('systemSettings.local.installedVersion') }}</dt>
                  <dd class="mono">{{ installedLabel }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.local.latestVersion') }}</dt>
                  <dd class="mono">
                    {{ latestLabel }}
                    <span v-if="local?.updateAvailable" class="geoip-update-dot">
                      {{ t('systemSettings.local.updateAvailable') }}
                    </span>
                  </dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.citySupportLabel') }}</dt>
                  <dd>
                    {{
                      local?.cityAvailable
                        ? t('systemSettings.local.citySupported')
                        : t('systemSettings.local.cityCountryOnly')
                    }}
                  </dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.local.databaseType') }}</dt>
                  <dd class="mono">{{ local?.databaseType || '—' }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.local.buildTime') }}</dt>
                  <dd>{{ buildTimeLabel }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.local.fileSize') }}</dt>
                  <dd class="num">{{ sizeLabel }}</dd>
                </div>
                <div class="geoip-path">
                  <dt>{{ t('systemSettings.local.filePath') }}</dt>
                  <dd class="mono">{{ local?.path || '—' }}</dd>
                </div>
              </dl>

              <div class="geoip-download">
                <button
                  class="btn btn-primary"
                  type="button"
                  :disabled="downloadStarting || downloadActive || downloadAction === 'current'"
                  @click="startPrimaryDownload"
                >
                  {{ primaryDownloadLabel }}
                </button>
                <button
                  v-if="downloadAction === 'current'"
                  class="btn btn-ghost"
                  type="button"
                  :disabled="downloadActive"
                  @click="redownload"
                >
                  {{ t('systemSettings.download.redownload') }}
                </button>
                <span class="field-hint">{{ t('systemSettings.download.hint') }}</span>
              </div>

              <div
                v-if="downloadActive || downloadState?.state === 'failed'"
                class="geoip-progress"
              >
                <div
                  class="geoip-progress-track"
                  role="progressbar"
                  :aria-valuenow="downloadPercent ?? undefined"
                  aria-valuemin="0"
                  aria-valuemax="100"
                >
                  <i
                    class="geoip-progress-fill"
                    :class="{
                      'is-indeterminate': downloadPercent === null,
                      'is-failed': downloadState?.state === 'failed',
                    }"
                    :style="downloadPercent !== null ? { width: `${downloadPercent}%` } : undefined"
                  />
                </div>
                <p class="small muted">{{ progressLabel }}</p>
              </div>

              <p v-if="resumeLabel && !downloadActive" class="field-hint geoip-resume">
                {{ t('systemSettings.download.resumePending', { detail: resumeLabel }) }}
              </p>

              <div class="geoip-upload">
                <span class="field-label">{{ t('systemSettings.upload.title') }}</span>
                <FileDrop
                  v-model="uploadFile"
                  :accept="['.mmdb', '.gz']"
                  :max-bytes="UPLOAD_MAX_BYTES"
                  :disabled="downloadActive"
                  :busy="uploading"
                  :progress="uploadProgress"
                  :label="t('systemSettings.upload.dropLabel')"
                  :hint="t('systemSettings.upload.dropHint')"
                  @error="onDropError"
                />
                <div class="geoip-inline">
                  <button
                    class="btn"
                    type="button"
                    :disabled="!uploadFile || uploading || downloadActive"
                    @click="uploadSelected"
                  >
                    {{
                      uploading
                        ? t('systemSettings.upload.uploading')
                        : t('systemSettings.upload.submit')
                    }}
                  </button>
                  <button
                    v-if="uploading"
                    class="btn btn-ghost"
                    type="button"
                    @click="cancelUpload"
                  >
                    {{ t('systemSettings.upload.cancel') }}
                  </button>
                  <span v-else-if="uploadFile" class="field-hint">
                    {{ t('systemSettings.upload.confirmHint') }}
                  </span>
                </div>
              </div>

              <p v-if="localActionError" class="form-error" role="alert">{{ localActionError }}</p>

              <div class="form-actions">
                <button
                  class="btn btn-ghost"
                  type="button"
                  :disabled="removing || !local?.managed"
                  @click="removeOpen = true"
                >
                  {{ t('systemSettings.remove.title') }}
                </button>
              </div>

              <details class="geoip-advanced">
                <summary>{{ t('systemSettings.advanced.title') }}</summary>
                <form class="geoip-inline geoip-advanced-row" @submit.prevent="startMonthDownload">
                  <input
                    v-model="monthInput"
                    class="input"
                    type="text"
                    inputmode="numeric"
                    spellcheck="false"
                    :placeholder="t('systemSettings.download.monthPlaceholder')"
                    :aria-label="t('systemSettings.download.monthAria')"
                    :disabled="downloadActive"
                  />
                  <button class="btn" type="submit" :disabled="downloadStarting || downloadActive">
                    {{ t('systemSettings.download.version') }}
                  </button>
                </form>
                <form class="geoip-inline geoip-advanced-row" @submit.prevent="saveSource">
                  <input
                    v-model="sourceInput"
                    class="input mono"
                    type="text"
                    spellcheck="false"
                    :aria-label="t('systemSettings.source.aria')"
                  />
                  <button class="btn" type="submit" :disabled="savingSource">
                    {{
                      savingSource
                        ? t('systemSettings.source.saving')
                        : t('systemSettings.source.save')
                    }}
                  </button>
                </form>
                <p class="field-hint">
                  {{ t('systemSettings.source.hintPrefix') }}<code>{month}</code
                  >{{ t('systemSettings.source.hintMiddle')
                  }}<code>https://download.db-ip.com/free/dbip-city-lite-{month}.mmdb.gz</code
                  >{{ t('systemSettings.source.hintSuffix') }}
                </p>
              </details>
            </template>
          </div>
        </section>

        <section v-show="section === 'test'" class="settings-section">
          <header class="settings-head">
            <div>
              <h2 class="section-title">{{ t('systemSettings.test.title') }}</h2>
              <p class="field-hint">{{ t('systemSettings.test.description') }}</p>
            </div>
          </header>
          <div class="settings-body">
            <form class="geoip-test-form" @submit.prevent="runTest">
              <input
                v-model="testIp"
                class="input"
                type="text"
                inputmode="text"
                spellcheck="false"
                :aria-label="t('systemSettings.test.ipAria')"
                placeholder="8.8.8.8"
              />
              <button class="btn" type="submit" :disabled="testing">
                {{ testing ? t('systemSettings.test.testing') : t('systemSettings.test.run') }}
              </button>
            </form>

            <p v-if="testError" class="form-error" role="alert">{{ testError }}</p>

            <dl v-if="testResult" class="detail-grid detail-grid-compact geoip-test-result">
              <div>
                <dt>IP</dt>
                <dd class="mono">{{ testResult.ip }}</dd>
              </div>
              <div>
                <dt>{{ t('systemSettings.test.source') }}</dt>
                <dd>{{ sourceLabel(testResult.source) }}</dd>
              </div>
              <div>
                <dt>{{ t('systemSettings.test.country') }}</dt>
                <dd>{{ countryDisplay(testResult.country) }}</dd>
              </div>
              <div>
                <dt>{{ t('systemSettings.test.region') }}</dt>
                <dd>{{ testResult.region || '—' }}</dd>
              </div>
              <div>
                <dt>{{ t('systemSettings.test.city') }}</dt>
                <dd>{{ testResult.city || '—' }}</dd>
              </div>
              <div>
                <dt>{{ t('systemSettings.test.latency') }}</dt>
                <dd class="num">{{ testResult.latencyMs }} ms</dd>
              </div>
            </dl>
          </div>
        </section>

        <section v-show="section === 'storage'" class="settings-section">
          <header class="settings-head">
            <div>
              <h2 class="section-title">{{ t('systemSettings.storage.title') }}</h2>
              <p class="field-hint">{{ t('systemSettings.storage.description') }}</p>
            </div>
            <div class="settings-head-tools">
              <span class="badge">{{ storageStatusLabel }}</span>
              <button
                class="btn btn-ghost btn-sm"
                type="button"
                :disabled="storageLoading"
                @click="loadStorage"
              >
                {{ t('systemSettings.storage.refresh') }}
              </button>
            </div>
          </header>

          <div class="settings-body">
            <ErrorState
              v-if="storageLoadError"
              :title="t('systemSettings.storage.loadErrorTitle')"
              :message="storageLoadError"
              @retry="loadStorage"
            />

            <div v-else-if="storageLoading" class="settings-loading">
              <div class="skeleton skeleton-row" />
            </div>

            <template v-else-if="storage">
              <dl class="detail-grid detail-grid-compact geoip-status">
                <div>
                  <dt>{{ t('systemSettings.storage.databaseSize') }}</dt>
                  <dd class="num">{{ formatBytes(storage.databaseBytes) }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.walSize') }}</dt>
                  <dd class="num">{{ walSizeLabel }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.events') }}</dt>
                  <dd class="num">{{ formatNumber(storage.events) }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.sessions') }}</dt>
                  <dd class="num">{{ formatNumber(storage.sessions) }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.oldestEvent') }}</dt>
                  <dd>{{ timestampLabel(storage.oldestEventAt) }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.newestEvent') }}</dt>
                  <dd>{{ timestampLabel(storage.newestEventAt) }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.retention') }}</dt>
                  <dd>{{ retentionLabel }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.interval') }}</dt>
                  <dd>{{ formatDuration(storage.intervalSeconds) }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.batchSize') }}</dt>
                  <dd class="num">{{ formatNumber(storage.batchSize) }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.vacuumThreshold') }}</dt>
                  <dd>{{ vacuumThresholdLabel }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.lastCleanup') }}</dt>
                  <dd>{{ lastCleanupLabel }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.lastCleanupResult') }}</dt>
                  <dd>{{ cleanupResultLabel }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.totalDeleted') }}</dt>
                  <dd>{{ totalDeletedLabel }}</dd>
                </div>
                <div>
                  <dt>{{ t('systemSettings.storage.lastVacuum') }}</dt>
                  <dd>{{ lastVacuumLabel }}</dd>
                </div>
              </dl>

              <p v-if="storage.lastCleanupError" class="form-error" role="alert">
                {{ t('systemSettings.storage.errorPrefix') }}{{ storage.lastCleanupError }}
              </p>
              <p v-if="storageActionError" class="form-error" role="alert">
                {{ storageActionError }}
              </p>

              <div class="form-actions">
                <button
                  class="btn"
                  type="button"
                  :disabled="!storage.enabled || storageBusy"
                  @click="toggleRetention"
                >
                  {{ pauseButtonLabel }}
                </button>
                <span class="field-hint">{{ t('systemSettings.storage.pauseHint') }}</span>
              </div>
            </template>
          </div>
        </section>

        <section v-show="section === 'tokens'" class="settings-section">
          <header class="settings-head">
            <div>
              <h2 class="section-title">{{ t('apiTokens.title') }}</h2>
              <p class="field-hint">{{ t('apiTokens.description') }}</p>
            </div>
            <span class="badge badge-muted">{{
              t('apiTokens.list.count', { count: tokens.length })
            }}</span>
          </header>

          <div class="settings-body">
            <div class="token-list-head token-form-head">
              <div>
                <h3 class="field-label">{{ t('apiTokens.form.title') }}</h3>
                <p class="field-hint">{{ t('apiTokens.form.description') }}</p>
              </div>
            </div>

            <form class="settings-form token-form" @submit.prevent="createToken">
              <label class="field">
                <span class="field-label">{{ t('apiTokens.form.name') }}</span>
                <input
                  v-model="tokenForm.name"
                  class="input"
                  type="text"
                  maxlength="100"
                  autocomplete="off"
                  spellcheck="false"
                  :placeholder="t('apiTokens.form.namePlaceholder')"
                />
              </label>
              <div class="field">
                <span class="field-label">{{ t('apiTokens.form.scope') }}</span>
                <SelectMenu
                  v-model="tokenForm.websiteId"
                  class="select-block"
                  :options="tokenScopeOptions"
                  :aria-label="t('apiTokens.form.scope')"
                />
                <span class="field-hint">{{ t('apiTokens.form.scopeHint') }}</span>
              </div>
              <div class="field">
                <label class="field-label" for="api-token-expires-at">{{
                  t('apiTokens.form.expires')
                }}</label>
                <DateTimePicker
                  id="api-token-expires-at"
                  v-model="tokenForm.expiresAt"
                  :aria-label="t('apiTokens.form.expires')"
                />
                <span class="field-hint">{{ t('apiTokens.form.expiresHint') }}</span>
              </div>
              <p v-if="createTokenError" class="form-error" role="alert">{{ createTokenError }}</p>
              <div class="form-actions">
                <button
                  class="btn btn-primary"
                  type="submit"
                  :disabled="creatingToken || !tokenForm.name.trim()"
                >
                  {{ creatingToken ? t('apiTokens.form.creating') : t('apiTokens.form.submit') }}
                </button>
              </div>
            </form>

            <div v-if="reveal" class="token-reveal" role="status">
              <div class="token-reveal-head">
                <div>
                  <p class="notice-title">{{ t('apiTokens.reveal.title') }}</p>
                  <p class="field-hint">{{ t('apiTokens.reveal.warning') }}</p>
                </div>
                <button class="btn btn-sm btn-ghost" type="button" @click="reveal = null">
                  {{ t('apiTokens.reveal.dismiss') }}
                </button>
              </div>

              <div class="token-secret-row">
                <span class="field-label">{{ t('apiTokens.reveal.tokenLabel') }}</span>
                <code class="token-secret">{{ reveal.token }}</code>
                <button
                  class="btn btn-sm"
                  type="button"
                  @click="copyValue(reveal.token, 'apiTokens.reveal.copiedToken')"
                >
                  {{ t('apiTokens.reveal.copyToken') }}
                </button>
              </div>

              <div class="token-badge">
                <p class="field-label">{{ t('apiTokens.reveal.badgeTitle') }}</p>
                <p class="field-hint">{{ t('apiTokens.reveal.badgeHint') }}</p>
                <div class="token-badge-grid">
                  <div class="field">
                    <span class="field-label">{{ t('apiTokens.reveal.website') }}</span>
                    <SelectMenu
                      v-model="revealSiteId"
                      class="select-block"
                      :options="tokenBadgeSiteOptions"
                      :aria-label="t('apiTokens.reveal.website')"
                      :disabled="tokenBadgeSiteOptions.length === 0"
                    />
                  </div>
                  <div class="field">
                    <span class="field-label">{{ t('apiTokens.reveal.metric') }}</span>
                    <SelectMenu
                      v-model="revealMetric"
                      class="select-block"
                      :options="badgeMetricOptions"
                      :aria-label="t('apiTokens.reveal.metric')"
                    />
                  </div>
                  <div class="field">
                    <span class="field-label">{{ t('apiTokens.reveal.period') }}</span>
                    <SelectMenu
                      v-model="revealPeriod"
                      class="select-block"
                      :options="badgePeriodOptions"
                      :aria-label="t('apiTokens.reveal.period')"
                    />
                  </div>
                  <label class="field">
                    <span class="field-label">{{ t('apiTokens.reveal.label') }}</span>
                    <input
                      v-model="revealLabel"
                      class="input"
                      type="text"
                      maxlength="64"
                      spellcheck="false"
                      :placeholder="t('apiTokens.reveal.labelPlaceholder')"
                    />
                  </label>
                </div>

                <template v-if="revealBadgeUrl">
                  <div class="token-secret-row">
                    <span class="field-label">{{ t('apiTokens.reveal.badgeUrlLabel') }}</span>
                    <code class="token-secret token-url">{{ revealBadgeUrl }}</code>
                    <button
                      class="btn btn-sm"
                      type="button"
                      @click="copyValue(revealBadgeUrl, 'apiTokens.reveal.copiedUrl')"
                    >
                      {{ t('apiTokens.reveal.copyUrl') }}
                    </button>
                  </div>
                  <div class="token-secret-row">
                    <span class="field-label">{{ t('apiTokens.reveal.markdownLabel') }}</span>
                    <code class="token-secret token-url">{{ revealBadgeMarkdown }}</code>
                    <button
                      class="btn btn-sm"
                      type="button"
                      @click="copyValue(revealBadgeMarkdown, 'apiTokens.reveal.copiedMarkdown')"
                    >
                      {{ t('apiTokens.reveal.copyMarkdown') }}
                    </button>
                  </div>
                </template>
                <template v-else>
                  <p class="field-hint">{{ t('apiTokens.reveal.noWebsite') }}</p>
                  <div class="token-secret-row">
                    <span class="field-label">{{ t('apiTokens.reveal.badgeUrlLabel') }}</span>
                    <code class="token-secret token-url">{{ revealBadgePlaceholder }}</code>
                  </div>
                </template>
              </div>
            </div>

            <div class="token-list-head">
              <div>
                <h3 class="field-label">{{ t('apiTokens.list.title') }}</h3>
                <p class="field-hint">{{ t('apiTokens.list.description') }}</p>
              </div>
            </div>

            <p v-if="tokensError" class="form-error token-list-error" role="alert">
              <span>{{ tokensError }}</span>
              <button class="btn btn-sm" type="button" @click="loadTokens">
                {{ t('common.retry') }}
              </button>
            </p>

            <div v-if="tokensLoading && tokens.length === 0" class="settings-loading">
              <div class="skeleton skeleton-row" />
              <div class="skeleton skeleton-row" />
            </div>

            <div v-else-if="tokens.length === 0 && !tokensError" class="token-empty">
              <p class="token-empty-title">{{ t('apiTokens.list.emptyTitle') }}</p>
              <p class="field-hint">{{ t('apiTokens.list.emptyDescription') }}</p>
            </div>

            <div v-else-if="tokens.length > 0" class="table-scroll">
              <table class="data-table token-table">
                <thead>
                  <tr>
                    <th>{{ t('apiTokens.list.colName') }}</th>
                    <th>{{ t('apiTokens.list.colPrefix') }}</th>
                    <th>{{ t('apiTokens.list.colScope') }}</th>
                    <th>{{ t('apiTokens.list.colStatus') }}</th>
                    <th>{{ t('apiTokens.list.colCreated') }}</th>
                    <th>{{ t('apiTokens.list.colLastUsed') }}</th>
                    <th>{{ t('apiTokens.list.colExpires') }}</th>
                    <th>{{ t('apiTokens.list.colActions') }}</th>
                  </tr>
                </thead>
                <tbody>
                  <tr v-for="token in tokens" :key="token.id">
                    <td>
                      <span class="site-name">{{ token.name }}</span>
                    </td>
                    <td>
                      <code class="mono token-prefix">{{ token.prefix }}…</code>
                    </td>
                    <td>{{ scopeLabel(token.websiteId) }}</td>
                    <td>
                      <span :class="tokenStatusBadgeClass(token)">{{
                        tokenStatusLabel(token)
                      }}</span>
                    </td>
                    <td class="token-time">
                      {{ formatTokenTime(token.createdAt, 'apiTokens.list.neverUsed') }}
                    </td>
                    <td class="token-time">
                      {{ formatTokenTime(token.lastUsedAt, 'apiTokens.list.neverUsed') }}
                    </td>
                    <td class="token-time">
                      {{ formatTokenTime(token.expiresAt, 'apiTokens.list.neverExpires') }}
                    </td>
                    <td>
                      <div class="token-actions">
                        <button
                          class="btn btn-sm"
                          type="button"
                          :disabled="tokenStatusOf(token) !== 'active'"
                          :title="
                            tokenStatusOf(token) !== 'active'
                              ? t('apiTokens.list.rotateDisabled')
                              : undefined
                          "
                          @click="openConfirm('rotate', token)"
                        >
                          {{ t('apiTokens.list.rotate') }}
                        </button>
                        <button
                          class="btn btn-sm btn-danger-outline"
                          type="button"
                          :disabled="tokenStatusOf(token) === 'revoked'"
                          @click="openConfirm('revoke', token)"
                        >
                          {{ t('apiTokens.list.revoke') }}
                        </button>
                      </div>
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
        </section>

        <WebhooksSection v-show="section === 'webhooks'" />
      </div>

      <nav class="settings-toc" :aria-label="t('systemSettings.toc.aria')">
        <a
          v-for="item in SECTIONS"
          :key="item.id"
          class="settings-toc-item"
          :class="{ 'is-active': section === item.id }"
          :href="`#/settings/${item.id}`"
          :aria-current="section === item.id ? 'page' : undefined"
        >
          <span class="settings-toc-label">
            {{ t(item.labelKey) }}
            <span
              v-if="item.id === 'local' && local?.updateAvailable"
              class="settings-toc-dot"
              :aria-label="t('systemSettings.toc.updateAria')"
            />
          </span>
          <span class="settings-toc-hint">{{ t(item.hintKey) }}</span>
        </a>
      </nav>
    </div>

    <OverlayPanel
      :open="removeOpen"
      :title="t('systemSettings.remove.title')"
      @close="removeOpen = false"
    >
      <div class="confirm-body">
        <p>
          {{ t('systemSettings.remove.bodyPrefix') }}<code class="mono">{{ local?.path }}</code
          >{{ t('systemSettings.remove.bodySuffix') }}
        </p>
        <p class="field-hint">{{ t('systemSettings.remove.hint') }}</p>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="removing" @click="removeOpen = false">
          {{ t('systemSettings.cancel') }}
        </button>
        <button class="btn btn-danger" type="button" :disabled="removing" @click="removeLocal">
          {{ removing ? t('systemSettings.remove.removing') : t('systemSettings.remove.confirm') }}
        </button>
      </template>
    </OverlayPanel>

    <OverlayPanel :open="confirmAction !== null" :title="confirmTitle" @close="closeConfirm">
      <div class="confirm-body">
        <p>{{ confirmBody }}</p>
        <p class="field-hint">{{ confirmHint }}</p>
        <p v-if="confirmError" class="form-error" role="alert">{{ confirmError }}</p>
      </div>
      <template #footer>
        <button class="btn" type="button" :disabled="confirmBusy" @click="closeConfirm">
          {{ t('common.cancel') }}
        </button>
        <button
          :class="confirmAction?.kind === 'revoke' ? 'btn btn-danger' : 'btn btn-primary'"
          type="button"
          :disabled="confirmBusy"
          @click="runConfirm"
        >
          {{ confirmBusy ? confirmWorkingLabel : confirmLabel }}
        </button>
      </template>
    </OverlayPanel>
  </div>
</template>
