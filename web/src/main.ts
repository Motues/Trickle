import { createApp } from 'vue'

import App from './App.vue'
import { initTheme } from './lib/theme'
import { startRouter } from './router'
import './style.css'

// Theme and router are prepared before mount so the first paint already uses
// the persisted colour scheme and the correct route.
initTheme()
startRouter()

createApp(App).mount('#app')
