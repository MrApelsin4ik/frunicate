import { defineConfig } from 'vite'
import { readFileSync, readdirSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { svelte } from '@sveltejs/vite-plugin-svelte'
import { VitePWA } from 'vite-plugin-pwa'

// Build output lands directly in the Go server's embedded static dir so
// `go build` picks up the latest frontend without a separate copy step.
export default defineConfig({
  plugins: [
    svelte(),
    {
      name: 'camera-background-assets',
      apply: 'build',
      generateBundle() {
        // Emscripten loads its companion WASM by filename at runtime.
        const source = new URL('./node_modules/@mediapipe/selfie_segmentation/', import.meta.url)
        for (const filename of readdirSync(fileURLToPath(source))) {
          if (!filename.startsWith('selfie_segmentation.') && !filename.startsWith('selfie_segmentation_')) continue
          if (filename === 'selfie_segmentation.js') continue
          this.emitFile({ type: 'asset', fileName: 'camera-effects/' + filename, source: readFileSync(new URL(filename, source)) })
        }
      },
    },
    VitePWA({
      registerType: 'autoUpdate',
      // Registration is done explicitly in main.ts via registerSW() from
      // the virtual module -- the auto-injected script doesn't apply
      // registerType: 'autoUpdate' at all, it's just a bare .register()
      // call with no update handling (see main.ts comment).
      injectRegister: false,
      workbox: {
        skipWaiting: true,
        clientsClaim: true,
        // Server-rendered pages that must not be answered with the SPA: the
        // navigation fallback would serve index.html for them, so the download
        // page silently turned into the app (the button looked dead).
        navigateFallbackDenylist: [/^\/android(?:\/|$)/, /^\/download(?:\/|$)/],
        // Effects are loaded on demand and should not delay chat startup.
        globIgnores: ['**/camera-effects/**'],
      },
      manifest: {
        name: 'Frunicate',
        short_name: 'Frunicate',
        description: 'Легкие звонки для друзей',
        theme_color: '#141416',
        background_color: '#141416',
        display: 'standalone',
        icons: [
          { src: 'icon-192.png', sizes: '192x192', type: 'image/png' },
          { src: 'icon-512.png', sizes: '512x512', type: 'image/png' },
        ],
      },
    }),
  ],
  build: {
    outDir: '../server/internal/httpapi/static/dist',
    emptyOutDir: true,
  },
  server: {
    proxy: {
      // AI: the string shorthand ('/api': 'http://...') does NOT proxy
      // WebSocket upgrades -- without `ws: true` here, /api/chat/ws (chat
      // presence/message push) and /api/admin/ws silently fail to connect
      // under `npm run dev` (same class of bug as the prod nginx one fixed
      // for /api/chat/ws, PHASE-I-PLAN.md -- found while Playwright-testing
      // online status, since that's the first /api/chat/ws-only feature
      // that needed live local verification).
      '/api': { target: 'http://localhost:8081', ws: true },
      '/ws': { target: 'ws://localhost:8081', ws: true },
    },
  },
})
