<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import SelectMenu from '../components/SelectMenu.vue'
import { errorMessage } from '../lib/errors'
import { formatNumber } from '../lib/format'
import { TIMEZONES } from '../lib/nav'
import { toast } from '../lib/toast'
import { navigate } from '../router'
import { websites } from '../stores/websites'

const form = reactive({ name: '', domain: '', timezone: 'Asia/Shanghai' })
const modalOpen = ref(false)
const submitting = ref(false)
const formError = ref<string | null>(null)

onMounted(() => {
  if (!websites.state.loaded) void websites.load()
})

function openModal(): void {
  form.name = ''
  form.domain = ''
  form.timezone = 'Asia/Shanghai'
  formError.value = null
  modalOpen.value = true
}

function closeModal(): void {
  if (submitting.value) return
  modalOpen.value = false
}

function openSite(id: string): void {
  navigate(`/websites/${id}`)
}

async function submit(): Promise<void> {
  if (submitting.value) return
  const name = form.name.trim()
  if (!name) {
    formError.value = '请填写站点名称'
    return
  }
  submitting.value = true
  formError.value = null
  try {
    const website = await websites.create({
      name,
      domain: form.domain.trim(),
      timezone: form.timezone,
    })
    modalOpen.value = false
    toast.success('站点已创建，请安装跟踪代码')
    navigate(`/websites/${website.id}`)
  } catch (error) {
    formError.value = errorMessage(error, '创建站点失败')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="page">
    <header class="page-head">
      <div>
        <h1 class="page-title">全部站点</h1>
        <p class="page-sub">为网站安装一段跟踪代码，即可开始收集访问数据。</p>
      </div>
      <button class="btn btn-primary" type="button" @click="openModal">新建站点</button>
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
      <button class="btn btn-primary" type="button" @click="openModal">新建站点</button>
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

    <OverlayPanel :open="modalOpen" title="新建站点" @close="closeModal">
      <form id="new-site-form" class="form-stack" @submit.prevent="submit">
        <label class="field">
          <span class="field-label">站点名称</span>
          <input
            v-model="form.name"
            class="input"
            type="text"
            maxlength="100"
            placeholder="例如：我的博客"
            data-autofocus
          />
        </label>
        <label class="field">
          <span class="field-label">域名</span>
          <input
            v-model="form.domain"
            class="input"
            type="text"
            maxlength="500"
            placeholder="例如：example.com"
            spellcheck="false"
          />
          <span class="field-hint">
            可选。用于展示与按域名识别站点，支持逗号分隔多个域名；<code>*.example.com</code>
            匹配子域名。
          </span>
        </label>
        <div class="field">
          <span class="field-label">时区</span>
          <SelectMenu
            v-model="form.timezone"
            class="select-block"
            :options="TIMEZONES"
            aria-label="时区"
          />
          <span class="field-hint">报表按站点时区分桶，默认 Asia/Shanghai。</span>
        </div>
        <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
      </form>

      <template #footer>
        <button class="btn" type="button" :disabled="submitting" @click="closeModal">取消</button>
        <button class="btn btn-primary" type="submit" form="new-site-form" :disabled="submitting">
          {{ submitting ? '创建中…' : '创建站点' }}
        </button>
      </template>
    </OverlayPanel>
  </div>
</template>
