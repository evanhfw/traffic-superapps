import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

// Object form on purpose: the string shorthand enables changeOrigin, which breaks
// the backend WebSocket check (Origin must equal Host).
const core = { target: 'http://127.0.0.1:8090' }

export default defineConfig({
  plugins: [react(), tailwindcss()],
  server: {
    proxy: { '/api': core, '/hls': core, '/files': core, '/ws': { ...core, ws: true } },
  },
})
