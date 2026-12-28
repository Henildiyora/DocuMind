import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// Builds static assets into web/dist, which web/embed.go embeds into the Go binary.
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
});
