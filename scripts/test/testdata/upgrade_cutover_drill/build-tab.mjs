import { build, loadConfigFromFile } from 'vite';
import { chromium } from 'playwright-core';
import { resolve } from 'node:path';

const [, output, fixture] = process.argv;
const { config } = await loadConfigFromFile({ command: 'build', mode: 'production' });
await build({
  configFile: false, publicDir: false, logLevel: 'error',
  define: { 'process.env.NODE_ENV': '"production"' },
  plugins: config.plugins.filter(plugin => ['i18n-resource-catalogs', 'page-tokens'].includes(plugin.name)),
  resolve: { alias: { 'drill-web': resolve('src') }, dedupe: ['react', 'react-dom'] },
  build: {
    outDir: resolve(output, 'tab'),
    lib: { entry: resolve(fixture, 'tab.ts'), name: 'probe', formats: ['iife'], fileName: () => 'tab.js' },
  },
});
console.log(chromium.executablePath());
