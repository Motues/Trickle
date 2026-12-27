import { defineConfig } from 'vitest/config';

export default defineConfig({
  define: {
    __COLLECT_API_HOST__: JSON.stringify(''),
    __COLLECT_API_ENDPOINT__: JSON.stringify('/api/send'),
  },
  test: {
    environment: 'node',
    include: ['test/**/*.test.ts'],
  },
});
