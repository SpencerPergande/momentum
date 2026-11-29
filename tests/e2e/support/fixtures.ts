import { randomBytes } from 'node:crypto';
import { test as base, expect } from '@playwright/test';

/** DevSignIn accepts ^[a-z0-9-]+$, 1 to 40 characters. */
export function uniqueName(prefix = 'e2e'): string {
  const p = prefix.toLowerCase().replace(/[^a-z0-9-]/g, '-').slice(0, 12);
  return `${p}-${randomBytes(4).toString('hex')}-${Date.now().toString(36)}`;
}

type Fixtures = {
  /** A fresh test user name no other test uses. */
  user: string;
  /** A second fresh name, for tests that sign in twice or with two people. */
  otherUser: string;
};

export const test = base.extend<Fixtures>({
  user: async ({}, use) => {
    await use(uniqueName('u'));
  },
  otherUser: async ({}, use) => {
    await use(uniqueName('v'));
  },
});

export { expect };
