import { test, expect } from '../support/fixtures';
import {
  anyDialog,
  getScore,
  listStepsApi,
  messages,
  momentumOf,
  openStepSheet,
  openToday,
  squareDate,
  squareFor,
  startUser,
  takeRestDayRaw,
  takeStepApi,
  takeStepButton,
  tileOf,
} from '../support/momentum';

// Workflow 6: take a planned rest day. Weekly allowance and scheduled rest
// days need the dev clock and are in w6-rest.clock.spec.ts.

const TZ = 'America/Chicago';
test.use({ timezoneId: TZ });

const REST = 'Take a planned rest day instead';

test.describe('Workflow 6: a planned rest day', () => {
  test('take a rest day: the sheet closes, the moon, a rest square, the message, momentum held', async ({
    page,
    user,
  }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const sheet = await openStepSheet(page, 'Running');
    await sheet.getByRole('button', { name: REST }).click();
    await expect(anyDialog(page)).toHaveCount(0);

    await expect(messages(page)).toContainText('Rest day saved. Running momentum held.');
    await expect(messages(page).getByRole('button', { name: 'Undo' })).toBeVisible();
    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: 'Rest day in Running. Take a step instead' })).toBeVisible();
    await expect(tile).toContainText('Rest day · momentum held');
    await expect(squareFor(tile, 'Last 5 weeks', today)).toHaveAttribute('aria-label', `${squareDate(today)}: Rest day`);

    const score = await getScore(page, ids[0]);
    expect(score.restDayToday).toBe(true);
    await expect(momentumOf(tile)).toHaveText(String(Math.round(score.momentum ?? 0)));
  });

  test('Undo on the message cancels the rest day', async ({ page, user }) => {
    const { ids } = await startUser(page, user, TZ);
    const sheet = await openStepSheet(page, 'Running');
    await sheet.getByRole('button', { name: REST }).click();
    await messages(page).getByRole('button', { name: 'Undo' }).click();

    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: 'Take a step in Running' })).toBeVisible();
    await expect(tile).not.toContainText('Rest day · momentum held');
    // momentum learns of the cancel from its RestDayCancelled event.
    await expect
      .poll(async () => (await getScore(page, ids[0])).restDayToday ?? false, { timeout: 15000 })
      .toBe(false);
  });

  test('tap the moon to take a step instead: the rest day goes and the step stays', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const first = await openStepSheet(page, 'Running');
    await first.getByRole('button', { name: REST }).click();
    await expect(anyDialog(page)).toHaveCount(0);

    await page.getByRole('button', { name: 'Rest day in Running. Take a step instead' }).click();
    const sheet = page.getByRole('dialog', { name: 'Running', exact: true });
    await expect(sheet).toBeVisible();
    await takeStepButton(sheet).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2 })).toBeVisible();
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();

    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: "See today's steps in Running" })).toBeVisible();
    await expect(tile).not.toContainText('Rest day · momentum held');
    const score = await getScore(page, ids[0]);
    expect(score.restDayToday ?? false).toBe(false);
    expect(score.stepsToday).toBe(1);
    expect(await listStepsApi(page, ids[0], today)).toHaveLength(1);
  });

  test('no rest day on a day with steps: the API refuses, and Another step and Edit do not offer it', async ({
    page,
    user,
  }) => {
    const { ids, today } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY' });
    const refused = await takeRestDayRaw(page, ids[0], today);
    expect(refused.ok).toBe(false);
    expect(refused.body.code).toBe('failed_precondition');
    expect((await getScore(page, ids[0])).restDayToday ?? false).toBe(false);

    await page.reload();
    // The tile's button is the check, so the first-step sheet is not reachable from it.
    await expect(tileOf(page, 'Running').getByRole('button', { name: 'Take a step in Running' })).toHaveCount(0);
    const todaySheet = await openToday(page, 'Running');
    await todaySheet.getByRole('button', { name: 'Add another step' }).click();
    await expect(page.getByRole('dialog', { name: 'Another step', exact: true })).toBeVisible();
    await expect(anyDialog(page).getByRole('button', { name: REST })).toHaveCount(0);
    await anyDialog(page).last().getByRole('button', { name: 'Close' }).click();
  });

  test('a rhythm with no rest days does not offer one', async ({ page, user }) => {
    await startUser(page, user, TZ, [{ rest: { mode: 'none' } }]);
    const sheet = await openStepSheet(page, 'Running');
    await expect(takeStepButton(sheet)).toBeVisible();
    await expect(sheet.getByRole('button', { name: REST })).toHaveCount(0);
  });

  test('the API refuses a rest day when the rhythm has none', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ, [{ rest: { mode: 'none' } }]);
    const r = await takeRestDayRaw(page, ids[0], today);
    expect(r.ok).toBe(false); // the contract says "refused"; the code is not given for this case
  });
});
