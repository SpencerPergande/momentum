import { randomBytes } from 'node:crypto';
import { test as base, expect } from '@playwright/test';

/** DevSignIn accepts ^[a-z0-9-]+$, 1 to 40 characters. */
export function uniqueName(prefix = 'e2e'): string {
  const p = prefix.toLowerCase().replace(/[^a-z0-9-]/g, '-').slice(0, 12);
  return `${p}-${randomBytes(4).toString('hex')}-${Date.now().toString(36)}`;
}

type Fixtures = {
  /** WebKit only: sends the real Host header while loading from 127.0.0.1. */
  hostRewrite: void;
  /** A fresh test user name no other test uses. */
  user: string;
  /** A second fresh name, for tests that sign in twice or with two people. */
  otherUser: string;
};

export const test = base.extend<Fixtures>({
  hostRewrite: [
    async ({ context }, use, testInfo) => {
      const host = (testInfo.project.metadata as { rewriteHost?: string }).rewriteHost;
      if (host) {
        await context.route('**/*', async (route) => {
          // A request that the page cancels (for example on navigation)
          // can be disposed between fetch and fulfill. Nobody waits for its
          // answer, so that is not a test failure.
          try {
            const res = await route.fetch({ headers: { ...route.request().headers(), host } });
            await route.fulfill({ response: res });
          } catch (e) {
            if (!/disposed|closed|already handled/i.test(String(e))) throw e;
          }
        });
      }
      await use();
    },
    { auto: true },
  ],
  // Node cannot resolve *.localhost on macOS, so API calls go to 127.0.0.1 and
  // carry the real Host header for the ingress to route on.
  request: async ({ playwright, baseURL }, use, testInfo) => {
    const url = new URL(baseURL ?? 'http://momentum.localhost');
    let host = (testInfo.project.metadata as { rewriteHost?: string }).rewriteHost ?? '';
    if (!host && url.hostname.endsWith('.localhost')) {
      host = url.host;
      url.hostname = '127.0.0.1';
    }
    const ctx = await playwright.request.newContext({
      baseURL: url.origin,
      extraHTTPHeaders: host ? { Host: host } : {},
    });
    await use(ctx);
    await ctx.dispose();
  },
  user: async ({}, use) => {
    await use(uniqueName('u'));
  },
  otherUser: async ({}, use) => {
    await use(uniqueName('v'));
  },
});

export { expect };
