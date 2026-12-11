<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import EmptyState from '../components/EmptyState.vue'
import ErrorState from '../components/ErrorState.vue'
import OverlayPanel from '../components/OverlayPanel.vue'
import SelectMenu from '../components/SelectMenu.vue'
import { copyText } from '../lib/clipboard'
import { errorMessage } from '../lib/errors'
import { formatDateTime, formatDateTimeMinute } from '../lib/format'
import { TIMEZONES } from '../lib/nav'
import { currentRange } from '../lib/range'
import { toast } from '../lib/toast'
import { useSite } from '../lib/useSite'
import { navigate } from '../router'
import { websites } from '../stores/websites'

const { id, website, timezone, detailError } = useSite()

const browserZone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'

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
  return (
    form.name !== site.name || form.domain !== site.domain || form.timezone !== site.timezone
  )
})

const timezoneOptions = computed(() => {
  const options = TIMEZONES.map((zone) => ({ ...zone }))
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
    saveError.value = '站点名称不能为空'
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
    toast.success('站点信息已保存')
  } catch (error) {
    saveError.value = errorMessage(error, '保存失败')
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

const snippet = computed(() => {
  const script = `<script defer src="${window.location.origin}/script.js"`
  if (effectiveSnippetMode.value === 'id') {
    return `${script} data-website-id="${id.value}"><\/script>`
  }
  return `${script}><\/script>`
})

async function copySnippet(): Promise<void> {
  const ok = await copyText(snippet.value)
  if (ok) toast.success('跟踪代码已复制')
  else toast.error('复制失败，请手动选择文本复制')
}

async function copyId(): Promise<void> {
  const ok = await copyText(id.value)
  if (ok) toast.success('站点 ID 已复制')
  else toast.error('复制失败，请手动选择文本复制')
}

const exportHref = computed(() => {
  const range = currentRange.value
  return api.exportPath(id.value, { startAt: range.startAt, endAt: range.endAt })
})

const exportRangeLabel = computed(() => {
  const range = currentRange.value
  return `${formatDateTimeMinute(range.startAt, browserZone)} – ${formatDateTimeMinute(
    range.endAt,
    browserZone,
  )}`
})

type DangerAction = 'reset' | 'delete'
const dangerAction = ref<DangerAction | null>(null)
const dangerBusy = ref(false)

const dangerTitle = computed(() => (dangerAction.value === 'delete' ? '删除站点' : '重置数据'))
const dangerConfirmLabel = computed(() =>
  dangerAction.value === 'delete' ? '确认删除' : '确认重置',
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
      toast.success('站点数据已重置')
      dangerAction.value = null
      return
    }
    await websites.remove(site.id)
    toast.success('站点已删除')
    dangerAction.value = null
    navigate('/')
  } catch (error) {
    toast.error(errorMessage(error, action === 'reset' ? '重置失败' : '删除失败'))
  } finally {
    dangerBusy.value = false
  }
}
</script>

<template>
  <div class="page settings-page">
    <ErrorState
      v-if="detailError && !website"
      title="站点加载失败"
      :message="detailError"
      @retry="websites.ensure(id)"
    />

    <template v-else-if="website">
      <section class="settings-section">
        <header class="settings-head">
          <div>
            <h2 class="section-title">站点信息</h2>
            <p class="field-hint">名称、域名与时区随时可以修改，不影响已有数据。</p>
          </div>
        </header>
        <div class="settings-body">
          <form class="settings-form" @submit.prevent="save">
            <label class="field">
              <span class="field-label">站点名称</span>
              <input v-model="form.name" class="input" type="text" maxlength="100" />
            </label>
            <label class="field">
              <span class="field-label">域名</span>
              <input
                v-model="form.domain"
                class="input"
                type="text"
                maxlength="500"
                placeholder="example.com"
                spellcheck="false"
              />
              <span class="field-hint">
                用于展示与按域名识别站点，可留空。支持逗号分隔多个域名，<code>*.example.com</code>
                匹配子域名。
              </span>
            </label>
            <div class="field">
              <span class="field-label">时区</span>
              <SelectMenu
                v-model="form.timezone"
                class="select-block"
                :options="timezoneOptions"
                aria-label="时区"
              />
              <span class="field-hint">报表的日/小时分桶按此时区计算。</span>
            </div>

            <p v-if="saveError" class="form-error" role="alert">{{ saveError }}</p>

            <div class="form-actions">
              <button class="btn btn-primary" type="submit" :disabled="saving || !dirty">
                {{ saving ? '保存中…' : '保存修改' }}
              </button>
              <button
                v-if="dirty"
                class="btn btn-ghost"
                type="button"
                :disabled="saving"
                @click="resetForm"
              >
                撤销修改
              </button>
            </div>
          </form>

          <div class="meta-footer">
            <span>站点 ID：<code>{{ website.id }}</code></span>
            <button class="btn btn-sm btn-ghost" type="button" @click="copyId">复制 ID</button>
            <span class="meta-time">创建于 {{ formatDateTime(website.createdAt * 1000, timezone) }}</span>
          </div>
        </div>
      </section>

      <section class="settings-section">
        <header class="settings-head">
          <div>
            <h2 class="section-title">跟踪代码</h2>
            <p class="field-hint">把这段代码放到网站每个页面的 &lt;head&gt; 中。</p>
          </div>
          <button class="btn btn-sm" type="button" @click="copySnippet">复制代码</button>
        </header>
        <div class="settings-body">
          <div class="snippet-toolbar">
            <div class="snippet-modes" role="tablist" aria-label="站点识别方式">
              <button
                class="snippet-mode"
                type="button"
                role="tab"
                :aria-selected="effectiveSnippetMode === 'domain'"
                :disabled="!website.domain"
                :title="website.domain ? '由服务端按页面域名匹配站点' : '请先在站点信息中填写域名'"
                @click="snippetMode = 'domain'"
              >
                按域名识别
              </button>
              <button
                class="snippet-mode"
                type="button"
                role="tab"
                :aria-selected="effectiveSnippetMode === 'id'"
                @click="snippetMode = 'id'"
              >
                按站点 ID
              </button>
            </div>
            <span class="snippet-mode-note">
              {{ effectiveSnippetMode === 'domain' ? '无需 data-website-id' : '精确指定站点' }}
            </span>
          </div>
          <pre class="code-block code-block-snippet">{{ snippet }}</pre>
          <p class="field-hint tracking-hint">
            <template v-if="effectiveSnippetMode === 'domain'">
              脚本不含 <code>data-website-id</code>，服务端会用页面 hostname 匹配站点域名
              <strong>{{ website.domain }}</strong
              >。域名修改后最多 60 秒生效。
            </template>
            <template v-else>
              脚本用 <code>data-website-id</code> 精确指定站点，适合同一域名下有多个站点，或页面部署在未填写的域名下。
            </template>
            脚本会自动采集页面浏览、自定义事件与性能数据。
          </p>
        </div>
      </section>

      <section class="settings-section">
        <header class="settings-head">
          <div>
            <h2 class="section-title">数据</h2>
            <p class="field-hint">按当前时间范围导出事件明细。</p>
          </div>
        </header>
        <div class="settings-body data-row">
          <div class="data-info">
            <p class="data-range">导出范围：<span class="num">{{ exportRangeLabel }}</span></p>
            <p class="field-hint">CSV 带 UTF-8 BOM，可直接用 Excel 打开；导出不受分页限制。</p>
          </div>
          <a class="btn" :href="exportHref">导出 CSV</a>
        </div>
      </section>

      <section class="settings-section danger-zone">
        <header class="settings-head">
          <div>
            <h2 class="section-title">危险操作</h2>
            <p class="field-hint">以下操作不可撤销，请谨慎执行。</p>
          </div>
        </header>
        <div class="settings-body danger-rows">
          <div class="danger-row">
            <div>
              <p class="danger-title">重置数据</p>
              <p class="field-hint">清空该站点的全部事件与会话，站点本身保留。</p>
            </div>
            <button class="btn btn-sm btn-danger-outline" type="button" @click="dangerAction = 'reset'">
              重置数据
            </button>
          </div>
          <div class="danger-row">
            <div>
              <p class="danger-title">删除站点</p>
              <p class="field-hint">站点将被软删除，数据保留 30 天后物理清除。</p>
            </div>
            <button class="btn btn-sm btn-danger" type="button" @click="dangerAction = 'delete'">
              删除站点
            </button>
          </div>
        </div>
      </section>

      <OverlayPanel :open="dangerAction !== null" :title="dangerTitle" @close="closeDanger">
        <div class="confirm-body">
          <template v-if="dangerAction === 'reset'">
            <p>将永久删除站点「<strong>{{ website.name }}</strong>」的全部事件与会话数据。</p>
            <p class="field-hint">站点配置和跟踪代码保持有效，但历史统计无法恢复。</p>
          </template>
          <template v-else>
            <p>确定要删除站点「<strong>{{ website.name }}</strong>」吗？</p>
            <p class="field-hint">删除后该站点会从列表中移除，数据保留 30 天后物理清除。</p>
          </template>
        </div>
        <template #footer>
          <button class="btn" type="button" :disabled="dangerBusy" @click="closeDanger">取消</button>
          <button class="btn btn-danger" type="button" :disabled="dangerBusy" @click="runDanger">
            {{ dangerBusy ? '处理中…' : dangerConfirmLabel }}
          </button>
        </template>
      </OverlayPanel>
    </template>

    <EmptyState
      v-else-if="!detailError"
      title="站点加载中"
      description="正在获取站点配置，请稍候。"
    />
  </div>
</template>
