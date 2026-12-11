<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { api } from '../api/client'
import { errorMessage } from '../lib/errors'
import { formatDateTime } from '../lib/format'
import { toast } from '../lib/toast'
import { auth } from '../stores/auth'

const username = computed(() => auth.state.user?.username ?? '')

const profileForm = reactive({ username: '' })
const profileSaving = ref(false)
const profileError = ref<string | null>(null)

const passwordForm = reactive({ current: '', next: '', confirm: '' })
const passwordSaving = ref(false)
const passwordError = ref<string | null>(null)

const profileDirty = computed(
  () => profileForm.username.trim() !== username.value && profileForm.username.trim() !== '',
)

watch(
  username,
  (value) => {
    profileForm.username = value
  },
  { immediate: true },
)

const memberSince = computed(() => {
  const createdAt = auth.state.user?.createdAt
  return createdAt ? formatDateTime(createdAt * 1000, Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC') : ''
})

const roleLabel = computed(() => {
  const role = auth.state.user?.role
  if (!role) return ''
  return role === 'admin' ? '管理员' : role
})

async function saveProfile(): Promise<void> {
  if (profileSaving.value) return
  const next = profileForm.username.trim()
  if (!next) {
    profileError.value = '用户名不能为空'
    return
  }
  if (next === username.value) {
    profileError.value = '用户名没有变化'
    return
  }
  profileSaving.value = true
  profileError.value = null
  try {
    const user = await api.updateUsername(next)
    auth.setUser(user)
    toast.success('用户名已更新，其他设备的登录已失效')
  } catch (error) {
    profileError.value = errorMessage(error, '用户名修改失败')
  } finally {
    profileSaving.value = false
  }
}

async function savePassword(): Promise<void> {
  if (passwordSaving.value) return
  if (!passwordForm.current) {
    passwordError.value = '请输入当前密码'
    return
  }
  if (passwordForm.next.length < 8) {
    passwordError.value = '新密码至少需要 8 个字符'
    return
  }
  if (passwordForm.next !== passwordForm.confirm) {
    passwordError.value = '两次输入的新密码不一致'
    return
  }
  passwordSaving.value = true
  passwordError.value = null
  try {
    await api.changePassword(passwordForm.current, passwordForm.next)
    passwordForm.current = ''
    passwordForm.next = ''
    passwordForm.confirm = ''
    toast.success('密码已更新，其他设备的登录已失效')
  } catch (error) {
    passwordError.value = errorMessage(error, '密码修改失败')
  } finally {
    passwordSaving.value = false
  }
}
</script>

<template>
  <div class="page settings-page account-page">
    <header class="page-head">
      <div>
        <h1 class="page-title">账户设置</h1>
        <p class="page-sub">管理登录用户名与密码。修改后本浏览器会保持登录，其他设备需要重新登录。</p>
      </div>
    </header>

    <section class="settings-section">
      <header class="settings-head">
        <div>
          <h2 class="section-title">用户名</h2>
          <p class="field-hint">用户名用于登录，可与显示名称不同；修改不影响已有统计数据。</p>
        </div>
      </header>
      <div class="settings-body">
        <form class="settings-form" @submit.prevent="saveProfile">
          <label class="field">
            <span class="field-label">用户名</span>
            <input
              v-model="profileForm.username"
              class="input"
              type="text"
              maxlength="64"
              autocomplete="username"
              spellcheck="false"
            />
          </label>

          <p v-if="profileError" class="form-error" role="alert">{{ profileError }}</p>

          <div class="form-actions">
            <button class="btn btn-primary" type="submit" :disabled="profileSaving || !profileDirty">
              {{ profileSaving ? '保存中…' : '保存用户名' }}
            </button>
          </div>
        </form>

        <div class="meta-footer">
          <span v-if="roleLabel">角色：{{ roleLabel }}</span>
          <span class="meta-time">{{ memberSince ? `创建于 ${memberSince}` : '' }}</span>
        </div>
      </div>
    </section>

    <section class="settings-section">
      <header class="settings-head">
        <div>
          <h2 class="section-title">修改密码</h2>
          <p class="field-hint">新密码至少 8 个字符。修改成功后，其他浏览器上的会话会立即失效。</p>
        </div>
      </header>
      <div class="settings-body">
        <form class="settings-form" @submit.prevent="savePassword">
          <label class="field">
            <span class="field-label">当前密码</span>
            <input
              v-model="passwordForm.current"
              class="input"
              type="password"
              autocomplete="current-password"
            />
          </label>
          <label class="field">
            <span class="field-label">新密码</span>
            <input
              v-model="passwordForm.next"
              class="input"
              type="password"
              autocomplete="new-password"
            />
          </label>
          <label class="field">
            <span class="field-label">确认新密码</span>
            <input
              v-model="passwordForm.confirm"
              class="input"
              type="password"
              autocomplete="new-password"
            />
          </label>

          <p v-if="passwordError" class="form-error" role="alert">{{ passwordError }}</p>

          <div class="form-actions">
            <button
              class="btn btn-primary"
              type="submit"
              :disabled="passwordSaving || !passwordForm.current || !passwordForm.next"
            >
              {{ passwordSaving ? '保存中…' : '更新密码' }}
            </button>
          </div>
        </form>
      </div>
    </section>
  </div>
</template>
