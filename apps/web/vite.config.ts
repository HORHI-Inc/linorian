import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

// API LINORIAN живёт под /api/v1 на отдельном порту. В разработке Vite
// проксирует /api на локальный API, поэтому cookie сессии остаются
// first-party и браузер не требует отдельной настройки CORS.
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    css: false,
    restoreMocks: true,
  },
});
