import { createApp } from 'vue'

import App from './App.vue'
import { initLocale } from './i18n'
import { initTheme } from './lib/theme'
import { startRouter } from './router'
import './style.css'

// Theme and router are prepared before mount so the first paint already uses
// the persisted colour scheme, the detected language, and the correct route.
initLocale()
initTheme()
startRouter()

createApp(App).mount('#app')
