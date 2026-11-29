import { randomUUID } from 'node:crypto';
import { createRhythmViaApi, devSignIn, devSignInRaw } from '../support/api';
import { test, expect, uniqueName } from '../support/fixtures';
import { OPTION_NAMES } from '../support/spec';
import {
  expectMap,
  expectPick,
  googleButton,
  pickHeading,
  rhythmOption,
  signInViaApi,
  signInViaUi,
} from '../support/ui';

// Workflow 1: sign in, then Pick your first rhythm (new account) or the
// Momentum Map (existing account). Google itself is not available yet, so the
// dev sign-in stands in for "Continue with Google".

test.describe('Workflow 1: sign in', () => {
  test('a new account opens Pick your first rhythm', async ({ page, user }) => {
    await signInViaUi(page, user);
    await expectPick(page);
    await expect(googleButton(page)).toHaveCount(0);
  });

  test('Pick your first rhythm offers exactly six options', async ({ page, user }) => {
    await signInViaUi(page, user);
    await expectPick(page);
    for (const name of OPTION_NAMES) {
      await expect(rhythmOption(page, name), name).toBeVisible();
    }
    expect(OPTION_NAMES).toEqual(['Prayer', 'Running', 'Chores', 'Reading', 'Journal', 'Something else']);
    // "one of six": nothing beyond the six. Radios are counted when the options are radios.
    const radios = page.getByRole('radio');
    if ((await radios.count()) > 0) await expect(radios).toHaveCount(6);
  });

  test('an existing account opens the Momentum Map, not Pick your first rhythm', async ({
    page,
    user,
  }) => {
    // First visit creates the account, and the person builds a rhythm.
    await signInViaUi(page, user);
    await expectPick(page);
    await createRhythmViaApi(page);

    // Dropping the cookies makes the visitor logged out again. Signing in as
    // the same Google account is then "an existing account".
    await page.context().clearCookies();
    await signInViaUi(page, user);
    await expectMap(page);
    await expect(pickHeading(page)).toHaveCount(0);
  });

  test('the session survives a reload', async ({ page, user }) => {
    await signInViaUi(page, user);
    await expectPick(page);
    await page.reload();
    await expectPick(page);
    await expect(googleButton(page)).toHaveCount(0);
  });

  test('API fallback: signing in through the RPC opens the same first screen', async ({
    page,
    user,
  }) => {
    const r = await signInViaApi(page, user);
    expect(r.isNewUser).toBe(true);
    await expectPick(page);
  });
});

test.describe('Workflow 1: dev sign-in RPC', () => {
  test('a new user is flagged new once, then is an existing user with the same id', async ({
    request,
    user,
  }) => {
    const first = await devSignIn(request, user);
    expect(first.isNewUser).toBe(true);
    expect(first.user?.id).toBeTruthy();
    const second = await devSignIn(request, user);
    expect(second.isNewUser ?? false).toBe(false);
    expect(second.user?.id).toBe(first.user?.id);
  });

  test('a retry with the same request_id creates the account once', async ({ request, user }) => {
    const requestId = randomUUID();
    const [a, b] = await Promise.all([
      devSignIn(request, user, { requestId }),
      devSignIn(request, user, { requestId }),
    ]);
    expect(a.user?.id).toBeTruthy();
    expect(b.user?.id).toBe(a.user?.id);
  });

  test('rejects a test user name outside a-z, 0-9 and hyphen', async ({ request }) => {
    for (const bad of ['Has Capitals', 'under_score', '', 'x'.repeat(41)]) {
      const r = await devSignInRaw(request, { requestId: randomUUID(), testUser: bad, timezone: 'UTC' });
      expect(r.ok, `test_user ${JSON.stringify(bad)}`).toBe(false);
      expect(r.status).toBe(400);
    }
  });

  test('rejects a missing request_id', async ({ request }) => {
    const r = await devSignInRaw(request, { testUser: uniqueName('x'), timezone: 'UTC' });
    expect(r.ok).toBe(false);
    expect(r.status).toBe(400);
  });

  test('two different users get two different ids', async ({ request, user, otherUser }) => {
    const a = await devSignIn(request, user);
    const b = await devSignIn(request, otherUser);
    expect(a.user?.id).not.toBe(b.user?.id);
  });
});
