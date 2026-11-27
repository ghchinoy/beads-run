import { defineConfig } from 'vite';

export default defineConfig({
  build: {
    // The graph view bundles Cytoscape + ELK (~1.9 MB); it is code-split and
    // only loaded when the Graph tab is opened.
    chunkSizeWarningLimit: 2000,
  },
  server: {
    // `npm run dev` talks to a locally running Go API (`make run`).
    proxy: {
      '/api': 'http://localhost:8080',
      '/healthz': 'http://localhost:8080',
    },
  },
});
