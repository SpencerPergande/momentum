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
  overallScore,
  openStepSheet,
  startUser,
  storedGain,
  listStepsApi,
  shownGain,
  takeStepApi,
  takeStepButton,
  gainOnButton,
  tileOf,
  type Day,
} from '../support/momentum';

// "Momentum and streak rules" from the V0 spec, run against the dev clock.
// Seven Steady days in a row reach about 28 (28.3). Three missed days fade it
// by 10% each and cut the chain in half each time. Then a step starts again.
// Runs alone in the "clock" project and resets the clock after each test.

const TZ = 'America/New_York';
test.use({ timezoneId: TZ });
test.describe.configure({ mode: 'serial' });
test.setTimeout(480_000);

test.afterEach(async ({ request }) => {
  await resetClock(request);
});

const START: Day = { y: 2027, m: 1, d: 11 }; // a Monday

test.describe('Momentum rules over days', () => {
  test('the model matches the spec numbers', () => {
    // Self-check of the test's own formula against the numbers the spec prints.
    expect(model([1, 1, 1, 1, 1, 1, 1]).momentum).toBeCloseTo(28.3, 1);
    expect(model([7]).momentum).toBeCloseTo(2.6, 1); // "about 3"
    const thirty = Array.from({ length: 30 }, () => 1);
    expect(model(thirty).momentum).toBeGreaterThan(93);
    expect(model(thirty).momentum).toBeLessThan(95); // "about 94"
  });

  test('7 days in a row reach 28, 3 missed days fade it, and a step starts it again', async ({
    page,
    request,
    user,
  }) => {
    await clockTo(request, START, TZ);
    const { ids } = await startUser(page, user, TZ, [{ rest: { mode: 'none' } }]);

    // Days 1 to 6 through the API.
    for (let i = 0; i < 6; i++) {
      const day = addDays(START, i);
      await clockTo(request, day, TZ);
      await takeStepApi(page, ids[0], { localDate: day, size: 'STEADY' });
    }

    // Day 7 through the screen.
    const day7 = addDays(START, 6);
    await clockTo(request, day7, TZ);
    await page.reload();
    const sheet = await openStepSheet(page, 'Running');
    const onButton = await gainOnButton(sheet);
    await takeStepButton(sheet).click();
    const bump = anyDialog(page);
    await expect(bump.getByRole('heading', { level: 2, name: 'Day 7. Keep rolling.' })).toBeVisible();
    const [step] = await listStepsApi(page, ids[0], day7);
    const seven = model([1, 1, 1, 1, 1, 1, 1]);
    expect(seven.momentum).toBeCloseTo(28.3, 1);
    expect(onButton).toBe(shownGain(storedGain(step, ids[0])));
    await expect(momentumOf(bump)).toHaveText('28');
    await bump.getByRole('button', { name: 'Done' }).click();
    await expect(messages(page)).toContainText('Step taken · Running');
    const tile = tileOf(page, 'Running');
    await expect(tile).toContainText('7-day streak');
    await expect(momentumOf(tile)).toHaveText('28');
    await expect(overallScore(page)).toHaveText('28');

    // The day closes at 28.3. The map on the next morning shows 0.9 x that, as no step is taken yet.
    const day8 = addDays(START, 7);
    await clockTo(request, day8, TZ);
    await expectMomentum(page, ids[0], seven.momentum, 'open'); // 0.9 x 28.26 on the morning of day 8
    expect((await getScore(page, ids[0])).chain).toBe(7);

    // Days 8, 9 and 10 pass with no step. Today is day 11.
    const day11 = addDays(START, 10);
    await clockTo(request, day11, TZ);
    const faded = model([1, 1, 1, 1, 1, 1, 1, 'miss', 'miss', 'miss']);
    expect(faded.momentum).toBeCloseTo(seven.momentum * 0.729, 6);
    expect(faded.chain).toBe(0); // 7 -> 3 -> 1 -> 0
    await expectMomentum(page, ids[0], faded.momentum, 'open');
    const off = await getScore(page, ids[0]);
    expect(off.daysOff).toBe(3);
    expect(off.chain ?? 0).toBe(0);

    await page.reload();
    await expect(tile).toHaveAttribute('data-state', 'off');
    await expect(tile).toContainText('3 days off. Tiny step?');
    await expect(momentumOf(tile)).toHaveText(String(Math.round(faded.momentum * 0.9)));
    await expect(overallScore(page)).toHaveText(String(Math.round(faded.momentum * 0.9)));

    // Recovery: a step starts the chain again, and every day after it climbs.
    const back = await openStepSheet(page, 'Running');
    await expect(back.getByText('3 days off. Any amount today starts your chain again.')).toBeVisible();
    await takeStepButton(back).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2, name: 'Running is moving again' })).toBeVisible();
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect(tile).toContainText('Back on track · day 1');
    await expect(tile).not.toHaveAttribute('data-state', 'off');

    for (let i = 1; i <= 2; i++) {
      const day = addDays(day11, i);
      await clockTo(request, day, TZ);
      await takeStepApi(page, ids[0], { localDate: day, size: 'STEADY' });
    }
    const recovered = model([1, 1, 1, 1, 1, 1, 1, 'miss', 'miss', 'miss', 1, 1, 1]);
    expect(recovered.chain).toBe(3);
    await expectMomentum(page, ids[0], recovered.momentum);
    const score = await getScore(page, ids[0]);
    expect(score.chain).toBe(3);
    expect(score.streak).toBe(3); // the run before the gap does not come back
    await page.reload();
    await expect(tileOf(page, 'Running')).toContainText('3-day streak');
    await expect(momentumOf(tileOf(page, 'Running'))).toHaveText(String(Math.round(recovered.momentum)));
  });

  test('one missed day halves the chain: the next step is worth day 4, not day 8', async ({ page, request, user }) => {
    await clockTo(request, START, TZ);
    const { ids } = await startUser(page, user, TZ, [{ rest: { mode: 'none' } }]);
    for (let i = 0; i < 7; i++) {
      const day = addDays(START, i);
      await clockTo(request, day, TZ);
      await takeStepApi(page, ids[0], { localDate: day, size: 'STEADY' });
    }
    const back = addDays(START, 8); // day 8 has no step
    await clockTo(request, back, TZ);
    await takeStepApi(page, ids[0], { localDate: back, size: 'STEADY' });
    const expected = model([1, 1, 1, 1, 1, 1, 1, 'miss', 1]);
    expect(expected.chain).toBe(4); // 7 -> 3, then today makes 4
    await expectMomentum(page, ids[0], expected.momentum);
    expect((await getScore(page, ids[0])).chain).toBe(4);
  });

  test('two missed days in a row halve the chain twice', async ({ page, request, user }) => {
    await clockTo(request, START, TZ);
    const { ids } = await startUser(page, user, TZ, [{ rest: { mode: 'none' } }]);
    for (let i = 0; i < 8; i++) {
      const day = addDays(START, i);
      await clockTo(request, day, TZ);
      await takeStepApi(page, ids[0], { localDate: day, size: 'STEADY' });
    }
    const back = addDays(START, 10); // days 9 and 10 have no step
    await clockTo(request, back, TZ);
    await takeStepApi(page, ids[0], { localDate: back, size: 'STEADY' });
    const expected = model([1, 1, 1, 1, 1, 1, 1, 1, 'miss', 'miss', 1]);
    expect(expected.chain).toBe(3); // 8 -> 4 -> 2, then today makes 3
    await expectMomentum(page, ids[0], expected.momentum);
    expect((await getScore(page, ids[0])).chain).toBe(expected.chain);
  });
});
