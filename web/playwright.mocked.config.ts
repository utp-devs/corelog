import { defineConfig, devices } from '@playwright/test';

// Browser tests with mocked API routes (npm run e2e:mocked). They need no API and no seeded accounts:
// the spec answers every /api/v1 and /oidc call itself. The portal is served by the dev server
// unless E2E_BASE_URL says otherwise. Kept apart from the regression suite, which needs the full stack.
const baseURL = process.env['E2E_BASE_URL'] || 'http://localhost:4300';

export default defineConfig({
  testDir: './e2e/mocked',
  testMatch: /\.spec\.ts$/,
  fullyParallel: true,
  forbidOnly: !!process.env['CI'],
  retries: 0,
  reporter: [['list']],
  outputDir: 'test-results/mocked',
  timeout: 90_000,
  expect: { timeout: 20_000 },
  use: {
    baseURL,
    ...devices['Desktop Chrome'],
    viewport: { width: 1440, height: 900 },
    locale: 'es-ES',
    timezoneId: 'UTC',
    headless: true,
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'mocked' }],
  webServer: {
    command: 'npx ng serve portal --configuration local --port 4300',
    url: baseURL,
    reuseExistingServer: !process.env['CI'],
    timeout: 180_000,
  },
});
