<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { errorMessage } from '../lib/errors'
import { SITE_NAV, usesDateRange } from '../lib/nav'
import { toast } from '../lib/toast'
import { navigate, useRoute } from '../router'
import { auth } from '../stores/auth'
import { websites } from '../stores/websites'
import BrandMark from './BrandMark.vue'
import DateRangePicker from './DateRangePicker.vue'
import SelectMenu from './SelectMenu.vue'
import ThemeToggle from './ThemeToggle.vue'

const route = useRoute()
const loggingOut = ref(false)

const currentId = computed(() => route.value.params.id ?? '')
const currentSite = computed(() =>
  currentId.value ? (websites.find(currentId.value) ?? websites.get(currentId.value)) : undefined,
)
const showRange = computed(() => usesDateRange(route.value.name) && currentId.value !== '')
const username = computed(() => auth.state.user?.username ?? '管理员')
const siteInList = computed(() =>
  websites.state.items.some((site) => site.id === currentId.value),
)

const siteNav = computed(() =>
  SITE_NAV.map((item) => ({
    ...item,
    href: currentId.value ? `#/websites/${currentId.value}${item.path}` : '#/',
    active: route.value.name === item.name,
  })),
)

const siteOptions = computed(() => {
  const options = websites.state.items.map((site) => ({ value: site.id, label: site.name }))
  if (currentSite.value && !siteInList.value) {
    options.unshift({ value: currentId.value, label: currentSite.value.name })
  }
  options.push({ value: '', label: '全部网站' })
  return options
})

function switchSite(value: string): void {
  navigate(value ? `/websites/${value}` : '/')
}

onMounted(() => {
  void websites.load()
})

async function handleLogout(): Promise<void> {
  if (loggingOut.value) return
  loggingOut.value = true
  try {
    await auth.logout()
    websites.clear()
    navigate('/login', { replace: true })
    toast.info('已退出登录')
  } catch (error) {
    toast.error(errorMessage(error, '退出登录失败'))
  } finally {
    loggingOut.value = false
  }
}
</script>

<template>
  <div class="app-shell">
    <header class="topnav">
      <a class="topnav-brand" href="#/" aria-label="Trickle 站点列表">
        <BrandMark class="logo" :size="26" />
        <span class="topnav-brand-name">Trickle</span>
      </a>

      <nav class="topnav-links" aria-label="主导航">
        <a href="#/" class="selected">网站</a>
      </nav>

      <div class="topnav-actions">
        <SelectMenu
          v-if="currentId"
          class="site-select"
          :model-value="currentId"
          :options="siteOptions"
          :menu-width="220"
          aria-label="切换站点"
          @update:model-value="switchSite"
        />
        <ThemeToggle />
        <div class="user-menu">
          <span class="user-name" :title="username">{{ username }}</span>
          <button
            class="topnav-logout"
            type="button"
            :disabled="loggingOut"
            @click="handleLogout"
          >
            {{ loggingOut ? '退出中…' : '退出' }}
          </button>
        </div>
      </div>
    </header>

    <main class="app-main">
      <div class="container">
        <header v-if="currentId" class="site-head">
          <div class="site-head-main">
            <h1 class="site-title">{{ currentSite?.name ?? '站点加载中…' }}</h1>
            <span v-if="currentSite?.domain" class="site-domain">{{ currentSite.domain }}</span>
          </div>
          <div class="site-head-actions">
            <DateRangePicker v-if="showRange" />
          </div>
        </header>

        <nav v-if="currentId" class="site-tabs" aria-label="站点导航">
          <a
            v-for="item in siteNav"
            :key="item.name"
            :href="item.href"
            :class="{ active: item.active }"
            :aria-current="item.active ? 'page' : undefined"
          >
            {{ item.label }}
          </a>
        </nav>

        <slot />
      </div>
    </main>
  </div>
</template>
