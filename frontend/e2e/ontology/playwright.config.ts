import { defineConfig } from '@playwright/test'
export default defineConfig({
  testDir: '.', testMatch: 'browser.spec.ts', workers: 1, retries: 0,
  timeout: 90_000, expect: { timeout: 20_000 }, reporter: 'list', outputDir: '../../../test-results/ontology-browser',
  use: {
    baseURL: process.env.C3_ORIGIN, headless: true, serviceWorkers: 'block',
    viewport: { width: 1440, height: 1100 }, locale: 'en-US',
    launchOptions: { executablePath: '/usr/bin/google-chrome', args: ['--no-sandbox', '--disable-background-networking', '--disable-component-update', '--disable-sync', '--disable-default-apps', '--no-first-run'] },
    screenshot: 'only-on-failure', trace: 'retain-on-failure',
  },
})
