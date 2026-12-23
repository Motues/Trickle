<script setup lang="ts">
import { onMounted, ref } from 'vue'
import CreateSiteDialog from '../components/CreateSiteDialog.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import { t } from '../i18n'
import { formatNumber } from '../lib/format'
import { navigate } from '../router'
import { websites } from '../stores/websites'

const modalOpen = ref(false)

onMounted(() => {
  if (!websites.state.loaded) void websites.load()
})

function openSite(id: string): void {
  navigate(`/websites/${id}`)
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1 class="page-title">{{ t('sites.title') }}</h1>
        <p class="page-sub">{{ t('sites.subtitle') }}</p>
      </div>
      <button class="btn btn-primary" type="button" @click="modalOpen = true">
        {{ t('shell.newSite') }}
      </button>
    </header>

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

    <CreateSiteDialog :open="modalOpen" @close="modalOpen = false" />
  </div>
</template>
