import {defineConfig} from '@playwright/test';

export default defineConfig({
  testDir: '.',
  testMatch: 'management.spec.js',
  workers: 1,
  timeout: 45_000,
  use: {
    browserName: 'chromium',
    ignoreHTTPSErrors: Boolean(process.env.CPA_TEST_SETUP_ORIGIN),
    launchOptions: {executablePath: process.env.CPA_TEST_CHROMIUM || undefined},
  },
});
