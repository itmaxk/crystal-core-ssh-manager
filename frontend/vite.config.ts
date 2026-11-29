import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig({
  plugins: [react()],
  build: {
    // Флаги загружаются по мере показа, а не встраиваются все в стартовый JS.
    assetsInlineLimit: (path) => path.includes('/flag-icons/flags/') ? false : undefined,
  },
});
