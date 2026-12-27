import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// Content-Security-Policy for the built app. The webview loads everything
// from the app's own origin (wails://wails on Linux and macOS,
// http://wails.localhost on Windows), so nothing else is allowed:
//
//   - scripts: the app's own files only. No inline script and no eval, so
//     text that reached the page as markup could not run code or call the Go
//     methods bound to the window.
//   - styles: the app's own files plus inline styles, which React style
//     props and ag-grid use.
//   - images and fonts: the app's own files plus data: URLs (ag-grid icons,
//     the select arrow in style.css).
//   - no plugins, no <base>, no form posts, no framing.
//
// It is added to index.html for `vite build` only. The dev server injects an
// inline script for hot reload and talks over a websocket, which this policy
// would block.
const appOrigins = "'self' wails: http://wails.localhost"
const contentSecurityPolicy = [
  `default-src ${appOrigins}`,
  `script-src ${appOrigins}`,
  `style-src ${appOrigins} 'unsafe-inline'`,
  `img-src ${appOrigins} data:`,
  `font-src ${appOrigins} data:`,
  `connect-src ${appOrigins}`,
  "object-src 'none'",
  "base-uri 'none'",
  "form-action 'none'",
].join('; ')

function contentSecurityPolicyPlugin() {
  return {
    name: 'content-security-policy',
    apply: 'build',
    transformIndexHtml() {
      return [
        {
          tag: 'meta',
          attrs: { 'http-equiv': 'Content-Security-Policy', content: contentSecurityPolicy },
          injectTo: 'head-prepend',
        },
      ]
    },
  }
}

export default defineConfig({
  plugins: [react(), contentSecurityPolicyPlugin()],
  build: {
    outDir: 'dist',
  },
  server: {
    // Wails dev server will proxy to this
    strictPort: true,
  },
})
