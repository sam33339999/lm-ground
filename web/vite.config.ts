import path from 'node:path'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// In development the Go server runs on :8600 and Vite proxies API calls to it.
// `pnpm build` writes ./dist, which the Go binary embeds.
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: { alias: { '@': path.resolve(import.meta.dirname, './src') } },
  server: { proxy: { '/api': 'http://localhost:8600' } },
  build: { outDir: 'dist', emptyOutDir: true },
})
