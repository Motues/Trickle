<script setup lang="ts">
import { t } from '../i18n'
</script>

<template>
  <div class="page">
    <div class="state state-empty">
      <span class="state-mark" aria-hidden="true">
        <svg
          viewBox="0 0 24 24"
          width="22"
          height="22"
          fill="none"
          stroke="currentColor"
          stroke-width="1.6"
          stroke-linecap="round"
          stroke-linejoin="round"
        >
          <path d="M4 19V9.5L12 4l8 5.5V19a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1Z" />
          <path d="M9.5 20v-6h5v6" />
        </svg>
      </span>
      <p class="state-title">{{ t('shell.notFound.title') }}</p>
      <p class="state-desc">{{ t('shell.notFound.description') }}</p>
      <div class="state-actions">
        <a class="btn btn-primary" href="#/">{{ t('shell.notFound.back') }}</a>
      </div>
    </div>
  </div>
</template>
