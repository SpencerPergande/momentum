import { resetClock } from '../support/clock';
import { test, expect } from '../support/fixtures';
import {
  addDays,
  anyDialog,
  clockTo,
  expectMomentum,
  getScore,
  isoWeekday,
  messages,
  model,
  momentumOf,
  openStepSheet,
  setRange,
  squareDate,
  squareFor,
  squares,
  startUser,
  takeRestDayApi,
  takeStepApi,
  takeStepButton,
  tileOf,
  type Day,
} from '../support/momentum';

// Workflow 3 on fixed dates. The dev clock is shared by the whole cluster, so
// this file runs alone (the "clock" project) and puts the clock back after
// each test. Days are noon in TZ, which is also the user's zone and the
// browser's.

const TZ = 'America/New_York';
test.use({ timezoneId: TZ });
test.describe.configure({ mode: 'serial' });
test.setTimeout(240_000);

test.afterEach(async ({ request }) => {
  await resetClock(request);
});

const TUE: Day = { y: 2026, m: 12, d: 1 };
const MON: Day = { y: 2026, m: 11, d: 30 };

test.describe('Workflow 3 on fixed dates', () => {
  test('3 days off shows in orange, and the first step back says "Back on track · day 1"', async ({ page, request, user }) => {
    await clockTo(request, TUE, TZ);
    const { ids } = await startUser(page, user, TZ);
    // Steps on three days, then three days with nothing. Today is the sixth day after the first.
    for (let i = 0; i < 3; i++) {
      await clockTo(request, addDays(TUE, i), TZ);
      await takeStepApi(page, ids[0], { localDate: addDays(TUE, i), size: 'STEADY' });
    }
    const today = addDays(TUE, 6);
    await clockTo(request, today, TZ);
    const expected = model([1, 1, 1, 'miss', 'miss', 'miss']);
    await expectMomentum(page, ids[0], expected.momentum, 'open');

    await page.reload();
    const tile = tileOf(page, 'Running');
    await expect(tile).toHaveAttribute('data-state', 'off');
    await expect(tile).toContainText('3 days off. Tiny step?');
    await expect(tile.getByRole('button', { name: 'Take a step in Running' })).toBeVisible();
    await expect(momentumOf(tile)).toHaveText(String(Math.round(expected.momentum * 0.9)));
    expect((await getScore(page, ids[0])).daysOff).toBe(3);

    // The step sheet has the orange note.
    const sheet = await openStepSheet(page, 'Running');
    await expect(sheet.getByText('3 days off. Any amount today starts your chain again.')).toBeVisible();
    await takeStepButton(sheet).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2, name: 'Running is moving again' })).toBeVisible();
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect(messages(page)).toContainText('Step taken · Running');

    await expect(tile).not.toHaveAttribute('data-state', 'off');
    await expect(tile).toContainText('Back on track · day 1');
    await expect(tile.getByRole('button', { name: "See today's steps in Running" })).toBeVisible();
    expect((await getScore(page, ids[0])).streak).toBe(1);
  });

  test('1 day off is not "days off": the tile stays normal', async ({ page, request, user }) => {
    await clockTo(request, TUE, TZ);
    const { ids } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: TUE, size: 'STEADY' });
    await clockTo(request, addDays(TUE, 2), TZ); // one day with no step in between
    await expectMomentum(page, ids[0], model([1, 'miss']).momentum, 'open');
    await page.reload();
    const tile = tileOf(page, 'Running');
    await expect(tile).not.toHaveAttribute('data-state', 'off');
    await expect(tile).not.toContainText('days off');
  });

  test('the 5-week and week views show each day: light, strong, rest, empty, today, still to come', async ({
    page,
    request,
    user,
  }) => {
    await clockTo(request, MON, TZ); // a Monday
    const { ids } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: MON, size: 'LIGHT' });
    await clockTo(request, addDays(MON, 1), TZ);
    await takeStepApi(page, ids[0], { localDate: addDays(MON, 1), size: 'STRONG' });
    await clockTo(request, addDays(MON, 2), TZ);
    await takeRestDayApi(page, ids[0], addDays(MON, 2));
    const thursday = addDays(MON, 3);
    await clockTo(request, thursday, TZ);
    expect(isoWeekday(thursday)).toBe(4);

    await page.reload();
    const tile = tileOf(page, 'Running');
    const label = (d: Day, state: string) => `${squareDate(d)}: ${state}`;
    const five = squares(tile, 'Last 5 weeks');
    await expect(five).toHaveCount(35);
    await expect(five.last()).toHaveAttribute('aria-label', label(thursday, 'Today, no step yet'));
    await expect(squareFor(tile, 'Last 5 weeks', addDays(MON, -1))).toHaveAttribute('aria-label', label(addDays(MON, -1), 'No step'));
    await expect(squareFor(tile, 'Last 5 weeks', MON)).toHaveAttribute('aria-label', label(MON, 'Light step'));
    await expect(squareFor(tile, 'Last 5 weeks', addDays(MON, 1))).toHaveAttribute('aria-label', label(addDays(MON, 1), 'Strong step'));
    await expect(squareFor(tile, 'Last 5 weeks', addDays(MON, 2))).toHaveAttribute('aria-label', label(addDays(MON, 2), 'Rest day'));

    await setRange(page, 'This week');
    const week = squares(tile, 'This week');
    await expect(week).toHaveCount(7);
    await expect(week.nth(0)).toHaveAttribute('aria-label', label(MON, 'Light step'));
    await expect(week.nth(1)).toHaveAttribute('aria-label', label(addDays(MON, 1), 'Strong step'));
    await expect(week.nth(2)).toHaveAttribute('aria-label', label(addDays(MON, 2), 'Rest day'));
    await expect(week.nth(3)).toHaveAttribute('aria-label', label(thursday, 'Today, no step yet'));
    for (const i of [4, 5, 6]) {
      await expect(week.nth(i)).toHaveAttribute('aria-label', label(addDays(MON, i), 'Still to come'));
    }

    // The next Monday starts a new week: it is today, and the other six days are still to come.
    const nextMonday = addDays(MON, 7);
    await clockTo(request, nextMonday, TZ);
    await page.reload();
    await setRange(page, 'This week');
    const nextWeek = squares(tileOf(page, 'Running'), 'This week');
    await expect(nextWeek).toHaveCount(7);
    await expect(nextWeek.first()).toHaveAttribute('aria-label', label(nextMonday, 'Today, no step yet'));
    await expect(nextWeek.last()).toHaveAttribute('aria-label', label(addDays(nextMonday, 6), 'Still to come'));
    // The week before is still in the 5-week view.
    await setRange(page, '5 weeks');
    await expect(squareFor(tileOf(page, 'Running'), 'Last 5 weeks', MON)).toHaveAttribute('aria-label', label(MON, 'Light step'));
  });
});
