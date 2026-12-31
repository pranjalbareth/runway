import { defineConfig } from '@playwright/test';

// Runs against a real cluster: `make dev-up`, then `npm run test:browser`.
export default defineConfig({
  testDir: 'tests',
  outputDir: 'test-results',
  // They share one cluster, and one of them switches its cloud off for a moment.
  workers: 1,
  timeout: 240_000,
  expect: { timeout: 20_000 },
  reporter: 'list',
  use: {
    baseURL: process.env.PORTAL_URL ?? 'http://localhost:8090',
    // "chrome" uses the installed browser, so nothing has to be downloaded.
    channel: process.env.BROWSER_CHANNEL ?? 'chrome',
    screenshot: 'only-on-failure',
  },
  projects: [
    { name: 'desktop', use: { viewport: { width: 1280, height: 900 } } },
    { name: 'phone', use: { viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true } },
  ],
});
