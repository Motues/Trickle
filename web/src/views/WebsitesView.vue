<script setup lang="ts">
import { onMounted, ref } from 'vue'
import CreateSiteDialog from '../components/CreateSiteDialog.vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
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
        <h1 class="page-title">全部站点</h1>
        <p class="page-sub">为网站安装一段跟踪代码，即可开始收集访问数据。</p>
      </div>
      <button class="btn btn-primary" type="button" @click="modalOpen = true">新建站点</button>
    </header>

    <div v-if="websites.state.loading && websites.state.items.length === 0" class="site-table-skeleton">
      <div v-for="index in 6" :key="index" class="skeleton skeleton-row" />
    </div>

    <ErrorState
      v-else-if="websites.state.error"
      :message="websites.state.error"
      @retry="websites.load()"
    />

    <EmptyState
      v-else-if="websites.state.items.length === 0"
      title="还没有站点"
      description="新建一个站点，然后把跟踪代码放到网站页面里。"
    >
      <button class="btn btn-primary" type="button" @click="modalOpen = true">新建站点</button>
    </EmptyState>

    <div v-else class="table-scroll">
      <table class="site-table">
        <thead>
          <tr>
            <th>名称</th>
            <th>域名</th>
            <th>时区</th>
            <th class="align-end">今日浏览量</th>
            <th class="align-end">今日访客</th>
            <th class="align-end">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="site in websites.state.items"
            :key="site.id"
            tabindex="0"
            role="link"
            :aria-label="`打开站点 ${site.name}`"
            @click="openSite(site.id)"
            @keydown.enter.prevent="openSite(site.id)"
            @keydown.space.prevent="openSite(site.id)"
          >
            <td>
              <span class="site-name">{{ site.name }}</span>
            </td>
            <td>
              <span class="site-domain mono">{{ site.domain || '未设置域名' }}</span>
            </td>
            <td>
              <span class="site-timezone">{{ site.timezone }}</span>
            </td>
            <td class="num align-end">{{ formatNumber(site.pageviews) }}</td>
            <td class="num align-end">{{ formatNumber(site.visitors) }}</td>
            <td class="align-end">
              <a
                class="site-action"
                :href="`#/websites/${site.id}`"
                :aria-label="`打开 ${site.name}`"
                @click.stop
              >
                打开 →
              </a>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <CreateSiteDialog :open="modalOpen" @close="modalOpen = false" />
  </div>
</template>
