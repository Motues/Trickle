<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { t } from '../i18n'
import { errorMessage } from '../lib/errors'
import { timezones } from '../lib/nav'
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

const timezoneOptions = computed(() => timezones())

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
    formError.value = t('sites.nameRequired')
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
    toast.success(t('sites.created'))
    navigate(`/websites/${website.id}`)
  } catch (error) {
    formError.value = errorMessage(error, 'sites.createFailed')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <OverlayPanel :open="open" :title="t('shell.newSite')" @close="close">
    <form :id="formId" class="form-stack" @submit.prevent="submit">
      <label class="field">
        <span class="field-label">{{ t('sites.form.name') }}</span>
        <input
          v-model="form.name"
          class="input"
          type="text"
          maxlength="100"
          :placeholder="t('sites.form.namePlaceholder')"
          data-autofocus
        />
      </label>
      <label class="field">
        <span class="field-label">{{ t('sites.form.domain') }}</span>
        <input
          v-model="form.domain"
          class="input"
          type="text"
          maxlength="500"
          :placeholder="t('sites.form.domainPlaceholder')"
          spellcheck="false"
        />
        <span class="field-hint">
          {{ t('sites.form.domainHintPrefix') }}<code>*.example.com</code>{{
            t('sites.form.domainHintSuffix')
          }}
        </span>
      </label>
      <div class="field">
        <span class="field-label">{{ t('sites.form.timezone') }}</span>
        <SelectMenu
          v-model="form.timezone"
          class="select-block"
          :options="timezoneOptions"
          :aria-label="t('sites.form.timezone')"
        />
        <span class="field-hint">{{ t('sites.form.timezoneHint') }}</span>
      </div>
      <p v-if="formError" class="form-error" role="alert">{{ formError }}</p>
    </form>

    <template #footer>
      <button class="btn" type="button" :disabled="submitting" @click="close">
        {{ t('common.cancel') }}
      </button>
      <button class="btn btn-primary" type="submit" :form="formId" :disabled="submitting">
        {{ submitting ? t('sites.creating') : t('sites.create') }}
      </button>
    </template>
  </OverlayPanel>
</template>
