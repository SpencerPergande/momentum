import { defineConfig, devices } from '@playwright/test';

const baseURL = process.env.E2E_BASE_URL ?? 'http://momentum.localhost';

// Playwright's WebKit does not resolve *.localhost (Chromium does) and cannot
// reach momentum.k8s.orb.local either. So for a *.localhost base URL, WebKit
// loads from 127.0.0.1 and fixtures.ts adds the real Host header to every
// request, which is all the ingress routes on. Set E2E_WEBKIT_BASE_URL to
// override (then no rewrite happens).
const base = new URL(baseURL);
const rewriteHost = !process.env.E2E_WEBKIT_BASE_URL && base.hostname.endsWith('.localhost') ? base.host : '';
const webkitBaseURL =
  process.env.E2E_WEBKIT_BASE_URL ?? (rewriteHost ? `${base.protocol}//127.0.0.1${base.port ? ':' + base.port : ''}` : baseURL);

// 390 x 844 is the phone viewport from the test plan. Every test runs at that
// size in Chromium and WebKit, and once more at desktop width in Chromium.
const phone = { width: 390, height: 844 };

// Files named *.clock.spec.ts move the one shared dev clock. The clock is
// global to the cluster, so they run alone, after everything else, in one worker.
const clockSpecs = /.*\.clock\.spec\.ts/;

export default defineConfig({
  testDir: './tests',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  reporter: [['list'], ['html', { open: 'never' }]],
  timeout: 60_000,
  expect: { timeout: 10_000 },
  use: {
    baseURL,
    // One fixed zone makes "today" the same for the browser and the dev users.
    timezoneId: 'UTC',
    locale: 'en-US',
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    {
      name: 'phone-chromium',
      testIgnore: clockSpecs,
      use: { ...devices['Pixel 7'], viewport: phone },
    },
    {
      name: 'phone-webkit',
      testIgnore: clockSpecs,
      use: { ...devices['iPhone 14'], viewport: phone, baseURL: webkitBaseURL },
      metadata: { rewriteHost },
    },
    {
      name: 'desktop-chromium',
      testIgnore: clockSpecs,
      use: { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 } },
    },
    {
      name: 'clock',
      testMatch: clockSpecs,
      dependencies: ['phone-chromium', 'phone-webkit', 'desktop-chromium'],
      fullyParallel: false,
      // One worker: parallel clock files would move the shared clock under
      // each other.
      workers: 1,
      use: { ...devices['Pixel 7'], viewport: phone },
    },
  ],
  workers: process.env.CI ? 4 : undefined,
});
