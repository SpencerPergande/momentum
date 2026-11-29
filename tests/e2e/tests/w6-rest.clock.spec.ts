import { resetClock } from '../support/clock';
import { test, expect } from '../support/fixtures';
import {
  addDays,
  anyDialog,
  clockTo,
  expectMomentum,
  getScore,
  messages,
  model,
  momentumOf,
  openStepSheet,
  squareDate,
  squareFor,
  startUser,
  takeRestDayRaw,
  takeStepApi,
  takeStepButton,
  tileOf,
  type Day,
} from '../support/momentum';

// Workflow 6 on fixed dates: scheduled rest days, what a rest day freezes, and
// the weekly allowance. Runs alone in the "clock" project and resets the clock
// after each test.

const TZ = 'America/New_York';
test.use({ timezoneId: TZ });
test.describe.configure({ mode: 'serial' });
test.setTimeout(300_000);

test.afterEach(async ({ request }) => {
  await resetClock(request);
});

const REST = 'Take a planned rest day instead';
const FRI: Day = { y: 2026, m: 12, d: 4 }; // Friday. Dec 6 is a Sunday.
const MON1: Day = { y: 2026, m: 12, d: 7 }; // Monday
const MON2: Day = { y: 2026, m: 12, d: 14 }; // the next Monday
const MON3: Day = { y: 2026, m: 12, d: 21 }; // and the one after

test.describe('Workflow 6 on fixed dates', () => {
  test('a scheduled Sunday rest happens with no tap, holds momentum, and the streak skips it', async ({
    page,
    request,
    user,
  }) => {
    await clockTo(request, FRI, TZ);
    const { ids } = await startUser(page, user, TZ, [{ rest: { mode: 'scheduled', weekdays: ['SUNDAY'] } }]);
    await takeStepApi(page, ids[0], { localDate: FRI, size: 'STEADY' });
    const sat = addDays(FRI, 1);
    await clockTo(request, sat, TZ);
    await takeStepApi(page, ids[0], { localDate: sat, size: 'STEADY' });

    // Sunday: no tap. The tile already shows the rest.
    const sun = addDays(FRI, 2);
    await clockTo(request, sun, TZ);
    const heldAt = model([1, 1]).momentum;
    await expectMomentum(page, ids[0], heldAt, 'rest');
    await page.reload();
    let tile = tileOf(page, 'Running');
    await expect(tile).toContainText('Rest day · momentum held');
    await expect(tile.getByRole('button', { name: 'Rest day in Running. Take a step instead' })).toBeVisible();
    await expect(squareFor(tile, 'Last 5 weeks', sun)).toHaveAttribute('aria-label', `${squareDate(sun)}: Rest day`);
    expect((await getScore(page, ids[0])).restDayToday).toBe(true);
    await expect(momentumOf(tile)).toHaveText(String(Math.round(heldAt)));

    // Monday: momentum did not fade over the rest day, and the chain did not break.
    const mon = addDays(FRI, 3);
    await clockTo(request, mon, TZ);
    await expectMomentum(page, ids[0], heldAt, 'open');
    await takeStepApi(page, ids[0], { localDate: mon, size: 'STEADY' });
    const expected = model([1, 1, 'rest', 1]);
    expect(expected.chain).toBe(3);
    await expectMomentum(page, ids[0], expected.momentum);
    const score = await getScore(page, ids[0]);
    expect(score.chain).toBe(3);
    expect(score.streak).toBe(3); // Friday, Saturday, Monday: the rest day is skipped
    await page.reload();
    tile = tileOf(page, 'Running');
    await expect(tile).toContainText('3-day streak');
    await expect(squareFor(tile, 'Last 5 weeks', sun)).toHaveAttribute('aria-label', `${squareDate(sun)}: Rest day`);
  });

  test('a tapped rest day freezes momentum and the chain, and the next step carries on', async ({
    page,
    request,
    user,
  }) => {
    await clockTo(request, MON1, TZ);
    const { ids } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: MON1, size: 'STEADY' });
    const tue = addDays(MON1, 1);
    await clockTo(request, tue, TZ);
    await takeStepApi(page, ids[0], { localDate: tue, size: 'STEADY' });

    // Wednesday: take the rest day through the screen.
    const wed = addDays(MON1, 2);
    await clockTo(request, wed, TZ);
    await page.reload();
    const sheet = await openStepSheet(page, 'Running');
    await sheet.getByRole('button', { name: REST }).click();
    await expect(messages(page)).toContainText('Rest day saved. Running momentum held.');
    const held = model([1, 1]).momentum;
    expect((await getScore(page, ids[0])).momentum).toBeCloseTo(held, 1);

    // Thursday: nothing faded.
    const thu = addDays(MON1, 3);
    await clockTo(request, thu, TZ);
    await expectMomentum(page, ids[0], held, 'open');
    await page.reload();
    const tile = tileOf(page, 'Running');
    await expect(momentumOf(tile)).toHaveText(String(Math.round(held * 0.9)));

    // The chain carries on at 3, and the bump says so.
    const next = await openStepSheet(page, 'Running');
    await takeStepButton(next).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2, name: 'Day 3. Keep rolling.' })).toBeVisible();
    const expected = model([1, 1, 'rest', 1]);
    await expectMomentum(page, ids[0], expected.momentum);
    await expect(momentumOf(anyDialog(page))).toHaveText(String(Math.round(expected.momentum)));
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect(tile).toContainText('3-day streak');
  });

  test('the weekly allowance runs out, the option is hidden until the next week, and then it is back', async ({
    page,
    request,
    user,
  }) => {
    await clockTo(request, MON2, TZ);
    const { ids } = await startUser(page, user, TZ, [{ rest: { mode: 'up_to', perWeek: 1 } }]);
    const first = await openStepSheet(page, 'Running');
    await expect(first.getByRole('button', { name: REST })).toBeVisible();
    await first.getByRole('button', { name: REST }).click();
    await expect(messages(page)).toContainText('Rest day saved. Running momentum held.');
    expect((await getScore(page, ids[0])).restDaysLeftThisWeek ?? 0).toBe(0);

    // Tuesday, the same ISO week: no rest day left.
    const tue = addDays(MON2, 1);
    await clockTo(request, tue, TZ);
    await page.reload();
    const tueSheet = await openStepSheet(page, 'Running');
    await expect(takeStepButton(tueSheet)).toBeVisible();
    await expect(tueSheet.getByRole('button', { name: REST })).toHaveCount(0);
    const refused = await takeRestDayRaw(page, ids[0], tue);
    expect(refused.ok).toBe(false);
    expect(refused.body.code).toBe('failed_precondition');
    await tueSheet.getByRole('button', { name: 'Close' }).click();

    // The Sunday of that week still has none, and the next Monday starts a new week.
    await clockTo(request, MON3, TZ);
    await page.reload();
    await expect.poll(async () => (await getScore(page, ids[0])).restDaysLeftThisWeek ?? 0).toBe(1);
    const nextWeek = await openStepSheet(page, 'Running');
    await expect(nextWeek.getByRole('button', { name: REST })).toBeVisible();
  });

  test('two rest days a week: the second shows, the third does not', async ({ page, request, user }) => {
    await clockTo(request, MON2, TZ);
    const { ids } = await startUser(page, user, TZ, [{ rest: { mode: 'up_to', perWeek: 2 } }]);
    const mon = await openStepSheet(page, 'Running');
    await mon.getByRole('button', { name: REST }).click();
    await expect(messages(page)).toContainText('Rest day saved.');
    expect((await getScore(page, ids[0])).restDaysLeftThisWeek).toBe(1);

    const tue = addDays(MON2, 1);
    await clockTo(request, tue, TZ);
    await page.reload();
    const tueSheet = await openStepSheet(page, 'Running');
    await tueSheet.getByRole('button', { name: REST }).click();
    await expect(messages(page)).toContainText('Rest day saved.');
    expect((await getScore(page, ids[0])).restDaysLeftThisWeek ?? 0).toBe(0);

    await clockTo(request, addDays(MON2, 2), TZ);
    await page.reload();
    const wed = await openStepSheet(page, 'Running');
    await expect(takeStepButton(wed)).toBeVisible();
    await expect(wed.getByRole('button', { name: REST })).toHaveCount(0);
  });
});
