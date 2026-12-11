<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { ApiError } from '../api/client'
import BrandMark from '../components/BrandMark.vue'
import { navigate } from '../router'
import { auth } from '../stores/auth'

const username = ref('')
const password = ref('')
const error = ref<string | null>(null)
const loading = ref(false)
const usernameInput = ref<HTMLInputElement | null>(null)

onMounted(() => {
  usernameInput.value?.focus()
})

async function submit(): Promise<void> {
  if (loading.value) return
  error.value = null

  const name = username.value.trim()
  if (!name || !password.value) {
    error.value = '请输入用户名和密码'
    return
  }

  loading.value = true
  try {
    await auth.login(name, password.value)
    password.value = ''
    navigate('/', { replace: true })
  } catch (err) {
    if (err instanceof ApiError) {
      if (err.status === 429) {
        error.value = err.retryAfter
          ? `登录失败次数过多，请在 ${err.retryAfter} 秒后重试`
          : '登录失败次数过多，请稍后重试'
      } else if (err.status === 401) {
        error.value = '用户名或密码错误'
      } else if (err.status === 0) {
        error.value = '无法连接服务器，请确认 Trickle 服务正在运行'
      } else {
        error.value = err.message
      }
    } else {
      error.value = '登录失败，请稍后重试'
    }
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login-screen">
    <div class="login-card">
      <div class="login-brand">
        <BrandMark class="login-mark" :size="34" />
        <p class="login-brand-name">Trickle</p>
      </div>

      <h1 class="login-title">登录</h1>
      <p class="login-sub">使用管理员账号访问你的分析仪表盘。</p>

      <form class="login-form" @submit.prevent="submit">
        <label class="field">
          <span class="field-label">用户名</span>
          <input
            ref="usernameInput"
            v-model="username"
            class="input"
            type="text"
            name="username"
            autocomplete="username"
            spellcheck="false"
            :disabled="loading"
          />
        </label>

        <label class="field">
          <span class="field-label">密码</span>
          <input
            v-model="password"
            class="input"
            type="password"
            name="password"
            autocomplete="current-password"
            :disabled="loading"
          />
        </label>

        <p v-if="error" class="form-error" role="alert">{{ error }}</p>

        <button class="btn btn-primary login-submit" type="submit" :disabled="loading">
          {{ loading ? '登录中…' : '登录' }}
        </button>
      </form>

      <p class="login-hint">
        首次启动时，管理员初始密码会打印在服务端日志中。若已修改密码，请使用新密码登录。
      </p>
      <p v-if="!auth.state.hasUsers" class="login-warning" role="alert">
        尚未检测到管理员账号，请查看服务端启动日志。
      </p>
    </div>
  </div>
</template>
