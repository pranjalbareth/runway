import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

export default defineConfig({
  plugins: [react()],
  build: {
    // The Go program embeds this folder.
    outDir: '../internal/portal/dist',
    emptyOutDir: true,
    // The Content-Security-Policy allows files, not data inside of files.
    assetsInlineLimit: 0,
  },
  // `npm run dev` with a portal running on the usual address.
  server: { proxy: { '/api': 'http://localhost:8090' } },
});
