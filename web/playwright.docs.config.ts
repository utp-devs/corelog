import { defineConfig, devices } from '@playwright/test';

// Documentation screenshots (npm run docs:screenshots). Separate from the regression suite on purpose:
// it needs no setup project (the spec logs in through the API itself) and writes PNG files into docs/assets/guia.
// The web app is served by the dev server (http://localhost:5173) unless E2E_BASE_URL says otherwise.
const baseURL = process.env['E2E_BASE_URL'] || 'http://localhost:5173';

export default defineConfig({
  testDir: './e2e/docs',
  testMatch: /screenshots\.spec\.ts$/,
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  outputDir: 'test-results/docs',
  timeout: 120_000,
  expect: { timeout: 20_000 },
  use: {
    baseURL,
    ...devices['Desktop Chrome'],
    viewport: { width: 1440, height: 900 },
    deviceScaleFactor: 1,
    locale: 'es-ES',
    timezoneId: 'UTC',
    colorScheme: 'light',
  },
  projects: [{ name: 'docs' }],
});
