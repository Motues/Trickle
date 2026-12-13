<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { api } from '../api/client'
import type { GeoIPProvider, GeoIPSettings, GeoIPTestResult } from '../api/types'
import ErrorState from '../components/ErrorState.vue'
import SelectMenu from '../components/SelectMenu.vue'
import { countryLabel } from '../lib/countries'
import { errorMessage } from '../lib/errors'
import { toast } from '../lib/toast'

const PROVIDERS: readonly {
  value: GeoIPProvider
  label: string
  description: string
}[] = [
  {
    value: 'local',
    label: '本地数据库',
    description: '内置国家库；挂载城市库后可获得省市',
  },
  {
    value: 'ipinfo',
    label: 'IPinfo',
    description: '需要支持城市级查询的 token',
  },
  {
    value: 'ipapi',
    label: 'ip-api.com',
    description: '免费、中文省市，限速 45 次/分钟',
  },
]

const providerOptions = PROVIDERS.map((provider) => ({
  value: provider.value,
  label: provider.label,
  description: provider.description,
}))

const loading = ref(true)
const loadError = ref<string | null>(null)
const settings = ref<GeoIPSettings | null>(null)

const form = reactive<{ provider: GeoIPProvider; token: string }>({
  provider: 'local',
  token: '',
})
const saving = ref(false)
const saveError = ref<string | null>(null)
const clearingToken = ref(false)

const testIp = ref('8.8.8.8')
const testing = ref(false)
const testError = ref<string | null>(null)
const testResult = ref<GeoIPTestResult | null>(null)

const dirty = computed(() => {
  const current = settings.value
  if (!current) return false
  return form.provider !== current.provider || form.token.trim() !== ''
})

const providerLabel = computed(
  () => PROVIDERS.find((provider) => provider.value === form.provider)?.label ?? form.provider,
)

const localSourceLabel = computed(() => {
  switch (settings.value?.localSource) {
    case 'embedded':
      return '内置 DB-IP 国家库'
    case 'file':
      return '本地 MaxMind 数据库'
    default:
      return '未启用本地库'
  }
})

const tokenHint = computed(() => {
  if (!settings.value?.tokenConfigured) return '未配置'
  return settings.value.tokenHint || '已保存（不回显）'
})

const providerHint = computed(() => {
  switch (form.provider) {
    case 'ipinfo':
      return '通过 HTTPS 调用 IPinfo。免费 Lite 套餐只返回国家；省市需要支持地理位置的 token。'
    case 'ipapi':
      return '通过 HTTP 调用 ip-api.com，返回中文省市；免费额度约 45 次/分钟，超出时自动回退到本地库。'
    default:
      return '优先使用内置数据库；把 TRICKLE_GEOIP_DB 指向 DB-IP Lite City 或 GeoLite2 City 可获得省市。'
  }
})

function countryDisplay(value: string): string {
  return value ? countryLabel(value) : '—'
}

function sourceLabel(value: string): string {
  switch (value) {
    case 'ipinfo':
      return 'IPinfo'
    case 'ipapi':
      return 'ip-api.com'
    case 'local':
      return '本地数据库'
    default:
      return value || '—'
  }
}

async function load(): Promise<void> {
  loading.value = true
  loadError.value = null
  try {
    const loaded = await api.geoipSettings()
    applySettings(loaded)
  } catch (error) {
    loadError.value = errorMessage(error, '系统设置加载失败')
  } finally {
    loading.value = false
  }
}

function applySettings(loaded: GeoIPSettings): void {
  settings.value = loaded
  form.provider = loaded.provider
  form.token = ''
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
    })
    applySettings(updated)
    toast.success('地理定位设置已保存')
  } catch (error) {
    saveError.value = errorMessage(error, '保存失败')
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
    toast.success('已清除 IPinfo token')
  } catch (error) {
    saveError.value = errorMessage(error, '清除 token 失败')
  } finally {
    clearingToken.value = false
  }
}

async function runTest(): Promise<void> {
  if (testing.value) return
  const ip = testIp.value.trim()
  if (!ip) {
    testError.value = '请输入要查询的 IP'
    return
  }
  testing.value = true
  testError.value = null
  testResult.value = null
  try {
    testResult.value = await api.testGeoip(ip)
  } catch (error) {
    testError.value = errorMessage(error, '查询失败')
  } finally {
    testing.value = false
  }
}

onMounted(() => {
  void load()
})
</script>

<template>
  <div class="page settings-page">
    <header class="page-head">
      <div>
        <h1 class="page-title">系统设置</h1>
        <p class="page-sub">
          配置 IP 归属地来源，让地区/城市判定更准确。设置对整个实例生效，保存后立即应用。
        </p>
      </div>
    </header>

    <ErrorState v-if="loadError" title="设置加载失败" :message="loadError" @retry="load" />

    <div v-else-if="loading" class="settings-loading">
      <div class="skeleton skeleton-row" />
      <div class="skeleton skeleton-row" />
    </div>

    <template v-else>
      <section class="settings-section">
        <header class="settings-head">
          <div>
            <h2 class="section-title">IP 归属地</h2>
            <p class="field-hint">
              本地库负责国家；在线服务补齐省市。在线查询会把访客 IP 发送给对应服务商，默认不启用。
              设置只影响之后采集的会话，已有历史数据不会回填。
            </p>
          </div>
          <span class="badge">{{ providerLabel }}</span>
        </header>

        <div class="settings-body">
          <dl class="detail-grid detail-grid-compact geoip-status">
            <div>
              <dt>本地数据源</dt>
              <dd>{{ localSourceLabel }}</dd>
            </div>
            <div>
              <dt>省市支持</dt>
              <dd>{{ settings?.localCityAvailable ? '本地库支持省市' : '本地库仅国家' }}</dd>
            </div>
            <div>
              <dt>IPinfo token</dt>
              <dd class="mono">{{ tokenHint }}</dd>
            </div>
            <div>
              <dt>当前在线来源</dt>
              <dd>{{ settings?.provider === 'local' ? '未启用' : providerLabel }}</dd>
            </div>
          </dl>

          <form class="settings-form" @submit.prevent="save">
            <label class="field">
              <span class="field-label">查询来源</span>
              <SelectMenu
                v-model="form.provider"
                class="select-block"
                :options="providerOptions"
                aria-label="IP 归属地查询来源"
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
                placeholder="粘贴 token，留空则保留现有值"
              />
              <span class="field-hint">
                当前：<code>{{ tokenHint }}</code>。token 只保存在服务端数据库，接口不会回显。
              </span>
            </label>

            <p v-if="saveError" class="form-error" role="alert">{{ saveError }}</p>

            <div class="form-actions">
              <button class="btn btn-primary" type="submit" :disabled="saving || !dirty">
                {{ saving ? '保存中…' : '保存设置' }}
              </button>
              <button
                v-if="settings?.tokenConfigured"
                class="btn btn-ghost"
                type="button"
                :disabled="clearingToken || saving"
                @click="clearToken"
              >
                {{ clearingToken ? '清除中…' : '清除 token' }}
              </button>
            </div>
          </form>
        </div>
      </section>

      <section class="settings-section">
        <header class="settings-head">
          <div>
            <h2 class="section-title">测试查询</h2>
            <p class="field-hint">
              使用当前已保存的配置查询一个公网 IP，验证 token、额度与省市返回是否符合预期。
            </p>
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
              aria-label="要查询的 IP"
              placeholder="8.8.8.8"
            />
            <button class="btn" type="submit" :disabled="testing">
              {{ testing ? '查询中…' : '测试' }}
            </button>
          </form>

          <p v-if="testError" class="form-error" role="alert">{{ testError }}</p>

          <dl v-if="testResult" class="detail-grid detail-grid-compact geoip-test-result">
            <div>
              <dt>IP</dt>
              <dd class="mono">{{ testResult.ip }}</dd>
            </div>
            <div>
              <dt>数据来源</dt>
              <dd>{{ sourceLabel(testResult.source) }}</dd>
            </div>
            <div>
              <dt>国家/地区</dt>
              <dd>{{ countryDisplay(testResult.country) }}</dd>
            </div>
            <div>
              <dt>省/州</dt>
              <dd>{{ testResult.region || '—' }}</dd>
            </div>
            <div>
              <dt>城市</dt>
              <dd>{{ testResult.city || '—' }}</dd>
            </div>
            <div>
              <dt>耗时</dt>
              <dd class="num">{{ testResult.latencyMs }} ms</dd>
            </div>
          </dl>
        </div>
      </section>

      <div class="notice notice-warn">
        <div>
          <p class="notice-title">隐私提示</p>
          <p class="notice-text">
            启用 IPinfo 或 ip-api 后，访客 IP 会随查询发送给第三方服务商。查询结果按 IP 缓存在内存中，原始 IP
            不会写入数据库。对隐私敏感或面向内网的部署请保持“本地数据库”。
          </p>
        </div>
      </div>
    </template>
  </div>
</template>
