import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// In development the SPA runs on :5173 and proxies the backend routes to the
// Go server on :3000, so cookies and relative URLs behave exactly like the
// production single-origin deployment.
export default defineConfig({
  plugins: [vue()],
  server: {
    // Bind explicitly: on Windows "localhost" resolves to ::1 first, which
    // makes http://127.0.0.1:5173 unreachable.
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': 'http://127.0.0.1:3000',
      '/healthz': 'http://127.0.0.1:3000',
      '/script.js': 'http://127.0.0.1:3000',
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
})
