<script setup lang="ts">
import { reactive, ref, useId, watch } from 'vue'
import { errorMessage } from '../lib/errors'
import { TIMEZONES } from '../lib/nav'
import { toast } from '../lib/toast'
import { navigate } from '../router'
import { websites } from '../stores/websites'
import OverlayPanel from './OverlayPanel.vue'
import SelectMenu from './SelectMenu.vue'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const formId = useId()
const form = reactive({ name: '', domain: '', timezone: 'Asia/Shanghai' })
const submitting = ref(false)
const formError = ref<string | null>(null)

watch(
  () => props.open,
  (open) => {
    if (!open) return
    form.name = ''
    form.domain = ''
    form.timezone = 'Asia/Shanghai'
    formError.value = null
  },
)

function close(): void {
  if (submitting.value) return
  emit('close')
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
    emit('close')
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
  <OverlayPanel :open="open" title="新建站点" @close="close">
    <form :id="formId" class="form-stack" @submit.prevent="submit">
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
      <button class="btn" type="button" :disabled="submitting" @click="close">取消</button>
      <button class="btn btn-primary" type="submit" :form="formId" :disabled="submitting">
        {{ submitting ? '创建中…' : '创建站点' }}
      </button>
    </template>
  </OverlayPanel>
</template>
