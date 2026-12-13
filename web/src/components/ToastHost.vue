<script setup lang="ts">
import { t } from '../i18n'
import { toast } from '../lib/toast'
</script>

<template>
  <Teleport to="body">
    <div class="toast-stack" role="status" aria-live="polite">
      <TransitionGroup name="toast">
        <div v-for="item in toast.items" :key="item.id" class="toast" :data-kind="item.kind">
          <span class="toast-icon" aria-hidden="true">
            {{ item.kind === 'error' ? '!' : item.kind === 'success' ? '✓' : 'i' }}
          </span>
          <span class="toast-message">{{ item.message }}</span>
          <button
            class="toast-close"
            type="button"
            :aria-label="t('components.toast.closeAria')"
            @click="toast.dismiss(item.id)"
          >
            ×
          </button>
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>
