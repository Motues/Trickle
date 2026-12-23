<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api } from '../api/client'
import type { Website } from '../api/types'
import CreateSiteDialog from '../components/CreateSiteDialog.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { formatDateTime, formatNumber } from '../lib/format'
import { toast } from '../lib/toast'
import { navigate } from '../router'
import { websites } from '../stores/websites'

const modalOpen = ref(false)
const trashOpen = ref(false)
const deleted = ref<Website[]>([])
const trashLoading = ref(false)
const trashError = ref<string | null>(null)
const actionBusy = ref<string | null>(null)
const purgeTarget = ref<Website | null>(null)
const browserTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

onMounted(() => {
  if (!websites.state.loaded) void websites.load()
})

function openSite(id: string): void {
  navigate(`/websites/${id}`)
}

async function loadDeleted(): Promise<void> {
  trashLoading.value = true
  trashError.value = null
  try {
    deleted.value = await api.listDeletedWebsites()
  } catch (error) {
    trashError.value = errorMessage(error, 'sites.trash.loadFailed')
  } finally {
    trashLoading.value = false
  }
}

function showTrash(): void {
  trashOpen.value = true
  void loadDeleted()
}

function leaveTrash(): void {
  trashOpen.value = false
  purgeTarget.value = null
}

async function restoreSite(site: Website): Promise<void> {
  if (actionBusy.value) return
  actionBusy.value = site.id
  try {
    await api.restoreWebsite(site.id)
    toast.success(t('sites.trash.restored'))
    await websites.load(true)
    await loadDeleted()
  } catch (error) {
    toast.error(errorMessage(error, 'sites.trash.restoreFailed'))
  } finally {
    actionBusy.value = null
  }
}

function askPurge(site: Website): void {
  purgeTarget.value = site
}

async function confirmPurge(): Promise<void> {
  const site = purgeTarget.value
  if (!site || actionBusy.value) return
  actionBusy.value = site.id
  try {
    const result = await api.purgeWebsite(site.id)
    toast.success(
      t('sites.trash.purged', {
        events: formatNumber(result.eventsDeleted),
        sessions: formatNumber(result.sessionsDeleted),
      }),
    )
    purgeTarget.value = null
    await loadDeleted()
  } catch (error) {
    toast.error(errorMessage(error, 'sites.trash.purgeFailed'))
  } finally {
    actionBusy.value = null
  }
}

function deletedAtLabel(site: Website): string {
  return site.deletedAt ? formatDateTime(site.deletedAt * 1000, browserTimezone) : '—'
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1 class="page-title">{{ trashOpen ? t('sites.trash.title') : t('sites.title') }}</h1>
        <p class="page-sub">
          {{ trashOpen ? t('sites.trash.subtitle') : t('sites.subtitle') }}
        </p>
      </div>
      <div class="page-head-actions">
        <button class="btn" type="button" @click="trashOpen ? leaveTrash() : showTrash()">
          {{ trashOpen ? t('sites.trash.back') : t('sites.trash.open') }}
        </button>
        <button v-if="!trashOpen" class="btn btn-primary" type="button" @click="modalOpen = true">
          {{ t('shell.newSite') }}
        </button>
      </div>
    </header>

    <template v-if="!trashOpen">
      <div
        v-if="websites.state.loading && websites.state.items.length === 0"
        class="site-table-skeleton"
      >
        <div v-for="index in 6" :key="index" class="skeleton skeleton-row" />
      </div>

      <ErrorState
        v-else-if="websites.state.error"
        :message="websites.state.error"
        @retry="websites.load()"
      />

      <EmptyState
        v-else-if="websites.state.items.length === 0"
        :title="t('sites.emptyTitle')"
        :description="t('sites.emptyDescription')"
      >
        <button class="btn btn-primary" type="button" @click="modalOpen = true">
          {{ t('shell.newSite') }}
        </button>
      </EmptyState>

      <div v-else class="table-scroll">
        <table class="data-table site-table">
          <thead>
            <tr>
              <th>{{ t('sites.col.name') }}</th>
              <th>{{ t('sites.col.domain') }}</th>
              <th>{{ t('sites.col.timezone') }}</th>
              <th>{{ t('sites.col.pageviewsToday') }}</th>
              <th>{{ t('sites.col.visitorsToday') }}</th>
              <th>{{ t('sites.col.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="site in websites.state.items"
              :key="site.id"
              class="clickable-row"
              tabindex="0"
              role="link"
              :aria-label="t('sites.openSiteAria', { name: site.name })"
              @click="openSite(site.id)"
              @keydown.enter.prevent="openSite(site.id)"
              @keydown.space.prevent="openSite(site.id)"
            >
              <td>
                <span class="site-name">{{ site.name }}</span>
              </td>
              <td>
                <span class="site-domain mono">{{ site.domain || t('sites.noDomain') }}</span>
              </td>
              <td>
                <span class="site-timezone">{{ site.timezone }}</span>
              </td>
              <td class="num">{{ formatNumber(site.pageviews) }}</td>
              <td class="num">{{ formatNumber(site.visitors) }}</td>
              <td>
                <a
                  class="site-action"
                  :href="`#/websites/${site.id}`"
                  :aria-label="t('sites.openAria', { name: site.name })"
                  @click.stop
                >
                  {{ t('sites.open') }}
                </a>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>

    <template v-else>
      <div v-if="trashLoading && deleted.length === 0" class="site-table-skeleton">
        <div v-for="index in 3" :key="index" class="skeleton skeleton-row" />
      </div>

      <ErrorState v-else-if="trashError" :message="trashError" @retry="loadDeleted" />

      <EmptyState
        v-else-if="deleted.length === 0"
        :title="t('sites.trash.emptyTitle')"
        :description="t('sites.trash.emptyDescription')"
      />

      <div v-else class="table-scroll">
        <table class="data-table site-table">
          <thead>
            <tr>
              <th>{{ t('sites.col.name') }}</th>
              <th>{{ t('sites.col.domain') }}</th>
              <th>{{ t('sites.trash.deletedAt') }}</th>
              <th>{{ t('sites.col.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="site in deleted" :key="site.id">
              <td>
                <span class="site-name">{{ site.name }}</span>
              </td>
              <td>
                <span class="site-domain mono">{{ site.domain || t('sites.noDomain') }}</span>
              </td>
              <td>
                <span class="num">{{ deletedAtLabel(site) }}</span>
              </td>
              <td>
                <span class="row-actions">
                  <button
                    class="btn btn-sm"
                    type="button"
                    :disabled="actionBusy === site.id"
                    @click="restoreSite(site)"
                  >
                    {{
                      actionBusy === site.id ? t('sites.trash.restoring') : t('sites.trash.restore')
                    }}
                  </button>
                  <button
                    class="btn btn-sm btn-danger-outline"
                    type="button"
                    :disabled="actionBusy === site.id"
                    @click="askPurge(site)"
                  >
                    {{ t('sites.trash.purge') }}
                  </button>
                </span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>

    <CreateSiteDialog :open="modalOpen" @close="modalOpen = false" />

    <OverlayPanel
      :open="purgeTarget !== null"
      :title="t('sites.trash.purgeConfirmTitle')"
      @close="actionBusy === null && (purgeTarget = null)"
    >
      <div v-if="purgeTarget" class="confirm-body">
        <p>
          {{ t('sites.trash.purgeConfirmPrefix') }}<strong>{{ purgeTarget.name }}</strong
          >{{ t('sites.trash.purgeConfirmSuffix') }}
        </p>
        <p class="field-hint">{{ t('sites.trash.purgeConfirmNote') }}</p>
      </div>
      <template #footer>
        <button
          class="btn"
          type="button"
          :disabled="actionBusy !== null"
          @click="purgeTarget = null"
        >
          {{ t('common.cancel') }}
        </button>
        <button
          class="btn btn-danger"
          type="button"
          :disabled="actionBusy !== null"
          @click="confirmPurge"
        >
          {{
            actionBusy === purgeTarget?.id
              ? t('sites.trash.purging')
              : t('sites.trash.purgeConfirm')
          }}
        </button>
      </template>
    </OverlayPanel>
  </div>
</template>
