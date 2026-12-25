import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

const dashboardDomain = (process.env.KNOCK_DASHBOARD_DOMAIN || process.env.KNOCK_DOMAINS?.split(',')[0] || 'knock.test').trim().toLowerCase().replace(/\.$/, '');

export default defineConfig({
  plugins: [svelte()],
  build: { outDir: 'dist', emptyOutDir: true },
  server: {
    allowedHosts: [dashboardDomain],
    proxy: { '/api': `http://localhost:${process.env.KNOCK_DASHBOARD_PORT || 8080}` }
  }
});
