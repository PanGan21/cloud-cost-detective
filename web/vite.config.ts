/// <reference types="vitest/config" />
import react from '@vitejs/plugin-react';
import { defineConfig, type Plugin } from 'vite';

// go:embed needs web/dist before the first UI build, so git tracks dist/.gitkeep and each build writes it again.
const keepDistPlaceholder: Plugin = {
  name: 'keep-dist-placeholder',
  generateBundle() {
    this.emitFile({ type: 'asset', fileName: '.gitkeep', source: '' });
  },
};

export default defineConfig({
  plugins: [react(), keepDistPlaceholder],
  server: {
    proxy: {
      '/api': 'http://127.0.0.1:8740',
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['src/test/setup.ts'],
  },
});
