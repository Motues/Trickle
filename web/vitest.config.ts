import { defineConfig } from 'vitest/config'

export default defineConfig({
  test: {
    // The helpers under test are framework-free TypeScript. The API client
    // tests stub `fetch`, `window`, and `XMLHttpRequest` themselves, so a DOM
    // emulator is not needed.
    environment: 'node',
    include: ['src/**/*.test.ts'],
  },
})
