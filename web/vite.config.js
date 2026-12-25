import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

// During `npm run dev` API calls go to a running MacHarbor (self-signed TLS).
const target = process.env.MACHARBOR_URL || 'https://127.0.0.1:8443';

export default defineConfig({
  plugins: [svelte()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    assetsDir: 'assets',
    target: 'es2022',
    // Inline nothing: the CSP forbids data: scripts and we want hashed files.
    assetsInlineLimit: 0,
  },
  server: {
    proxy: {
      '/api': {
        target,
        changeOrigin: true,
        secure: false,
        ws: true,
        // MacHarbor accepts logins only from its own origin; present the
        // proxied requests as coming from it.
        configure: (proxy) => {
          // Only the dev server's own pages are rewritten; any other origin
          // reaches MacHarbor unchanged and is refused there.
          const rewriteOrigin = (proxyReq, req) => {
            if (req.headers.origin === `http://${req.headers.host}`) {
              proxyReq.setHeader('origin', new URL(target).origin);
            }
          };
          proxy.on('proxyReq', rewriteOrigin);
          proxy.on('proxyReqWs', rewriteOrigin);
        },
      },
    },
  },
  test: {
    environment: 'node',
    include: ['src/**/*.test.js'],
  },
});
