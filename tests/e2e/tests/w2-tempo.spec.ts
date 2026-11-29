import { listReminders, listRhythms, notifyDeployed } from '../support/api';
import { test, expect } from '../support/fixtures';
import { RHYTHMS, SOMETHING_ELSE } from '../support/spec';
import {
  amountOf,
  decreaseButton,
  expectMap,
  increaseButton,
  newRhythmTile,
  newUserOnTempo,
  nameField,
  nudge,
  readPicks,
  restDays,
  smallStepField,
  startButton,
  startRhythm,
  tempoHeading,
  tile,
  todaySquare,
  rhythmOption,
  buildButton,
  expectPick,
  signInViaUi,
  signInViaApi,
  chooseAndBuild,
} from '../support/ui';

// Workflow 2: Build a rhythm and set its tempo. One screen, all filled in with
// suggestions the person can accept as they are.

const running = RHYTHMS.find((r) => r.name === 'Running')!;

test.describe('Workflow 2: the Set the tempo screen', () => {
  test.beforeEach(async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
  });

  test('has every setting on one screen', async ({ page }) => {
    await expect(tempoHeading(page)).toBeVisible();
    await expect(nameField(page)).toBeVisible();
    await expect(smallStepField(page)).toBeVisible();
    for (const size of ['Light', 'Steady', 'Strong'] as const) {
      await expect(page.getByRole('group', { name: new RegExp(size, 'i') })).toBeVisible();
    }
    await expect(restDays.none(page)).toBeVisible();
    await expect(restDays.upTo1(page)).toBeVisible();
    await expect(restDays.upTo2(page)).toBeVisible();
    await expect(restDays.scheduled(page)).toBeVisible();
    await expect(nudge.time(page)).toBeVisible();
    await expect(startButton(page)).toBeVisible();
  });

  test('the name is editable and the small step is suggested', async ({ page }) => {
    await expect(nameField(page)).toHaveValue(/running/i);
    await expect(smallStepField(page)).toHaveValue('One mile');
    await nameField(page).fill('Morning runs');
    await expect(nameField(page)).toHaveValue('Morning runs');
  });

  test('suggests Light, Steady and Strong as 0.5, 1 and 3 miles, Steady equal to the small step', async ({
    page,
  }) => {
    expect(await amountOf(page, 'Light')).toBe(0.5);
    expect(await amountOf(page, 'Steady')).toBe(1);
    expect(await amountOf(page, 'Strong')).toBe(3);
  });

  test('the Light + button stops at the Steady value', async ({ page }) => {
    const steady = await amountOf(page, 'Steady');
    const plus = increaseButton(page, 'Light');
    for (let i = 0; i < 40 && (await plus.isEnabled()); i++) await plus.click();
    const light = await amountOf(page, 'Light');
    // "Each size must be larger than the one before it. The - and + buttons stop at the neighbor's value."
    expect(light).toBeLessThanOrEqual(steady!);
    await expect(plus).toBeDisabled();
  });

  test('the Strong - button stops at the Steady value', async ({ page }) => {
    const steady = await amountOf(page, 'Steady');
    const minus = decreaseButton(page, 'Strong');
    for (let i = 0; i < 40 && (await minus.isEnabled()); i++) await minus.click();
    const strong = await amountOf(page, 'Strong');
    expect(strong).toBeGreaterThanOrEqual(steady!);
    await expect(minus).toBeDisabled();
  });

  test('the Steady buttons stay between Light and Strong', async ({ page }) => {
    const light = (await amountOf(page, 'Light'))!;
    const strong = (await amountOf(page, 'Strong'))!;
    const minus = decreaseButton(page, 'Steady');
    for (let i = 0; i < 40 && (await minus.isEnabled()); i++) await minus.click();
    expect(await amountOf(page, 'Steady')).toBeGreaterThanOrEqual(light);
    const plus = increaseButton(page, 'Steady');
    for (let i = 0; i < 40 && (await plus.isEnabled()); i++) await plus.click();
    expect(await amountOf(page, 'Steady')).toBeLessThanOrEqual(strong);
  });

  test('the Strong + button keeps going (Strong is "3+")', async ({ page }) => {
    const before = (await amountOf(page, 'Strong'))!;
    await increaseButton(page, 'Strong').click();
    expect(await amountOf(page, 'Strong')).toBeGreaterThan(before);
  });

  test('rest days default to Up to 1 a week', async ({ page }) => {
    await expect(restDays.upTo1(page)).toBeChecked();
    await expect(restDays.none(page)).not.toBeChecked();
    await expect(restDays.upTo2(page)).not.toBeChecked();
    await expect(restDays.scheduled(page)).not.toBeChecked();
  });

  test('choosing Scheduled weekdays shows the weekdays, and the others hide them', async ({
    page,
  }) => {
    await expect(restDays.weekday(page, 'Sunday')).toHaveCount(0);
    await restDays.scheduled(page).check();
    await expect(restDays.weekday(page, 'Sunday')).toBeVisible();
    for (const day of ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']) {
      await expect(restDays.weekday(page, day)).toBeVisible();
    }
    await restDays.upTo2(page).check();
    await expect(restDays.weekday(page, 'Sunday')).toHaveCount(0);
  });

  test('five picks are suggested and can be edited', async ({ page }) => {
    expect((await readPicks(page)).sort()).toEqual([...running.picks].sort());
    const fields = page.getByRole('textbox', { name: /pick/i });
    await fields.first().fill('Rainy day');
    expect(await readPicks(page)).toContain('Rainy day');
  });

  test('a daily nudge time can be chosen, or none', async ({ page }) => {
    await nudge.set(page, '19:00');
    await expect(nudge.time(page)).toHaveValue('19:00');
    await nudge.none(page).check();
    await expect(nudge.time(page)).toBeDisabled();
    await expect(nudge.none(page)).toBeChecked();
  });
});

test.describe('Workflow 2: Start this rhythm', () => {
  test('accepting every suggestion starts Running, and its tile appears on the map', async ({
    page,
    user,
  }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await startRhythm(page);
    const t = tile(page, 'Running');
    await expect(t).toBeVisible();
    // "with today's square empty"
    await expect(todaySquare(t)).toBeVisible();
    await expect(newRhythmTile(page)).toBeVisible();
  });

  test('the services store the suggested tempo for Running', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await startRhythm(page);
    const rhythms = await listRhythms(page);
    expect(rhythms).toHaveLength(1);
    const r = rhythms[0];
    expect(r.name).toMatch(/running/i);
    expect(r.kind).toBe('RHYTHM_KIND_PERSONAL');
    expect(r.tempo?.unit).toBe('miles');
    expect(r.tempo?.smallStepText).toBe('One mile');
    expect([r.tempo?.lightAmount, r.tempo?.steadyAmount, r.tempo?.strongAmount]).toEqual([0.5, 1, 3]);
    // Default: Up to 1 a week.
    expect(r.tempo?.restDays?.mode).toBe('REST_DAY_MODE_UP_TO_PER_WEEK');
    expect(r.tempo?.restDays?.perWeek).toBe(1);
    expect([...(r.tempo?.picks ?? [])].sort()).toEqual([...running.picks].sort());
  });

  test('the map keeps the rhythm after a reload', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await startRhythm(page);
    await page.reload();
    await expectMap(page);
    await expect(tile(page, 'Running')).toBeVisible();
  });

  for (const r of RHYTHMS.filter((x) => x.name !== 'Running')) {
    test(`${r.name}: accepting the suggestions stores its tempo`, async ({ page, user }) => {
      await newUserOnTempo(page, user, r.name, r.buildButton);
      await startRhythm(page);
      await expect(tile(page, r.name)).toBeVisible();
      const [rhythm] = await listRhythms(page);
      expect(rhythm.tempo?.unit).toBe(r.unit);
      expect(rhythm.tempo?.smallStepText).toBe(r.smallStep);
      expect(rhythm.tempo?.steadyAmount).toBe(r.amounts[1]);
      expect(rhythm.tempo?.strongAmount).toBe(r.amounts[2]);
      expect([...(rhythm.tempo?.picks ?? [])].sort()).toEqual([...r.picks].sort());
    });
  }

  test('a renamed rhythm shows its new name on the tile', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await nameField(page).fill('Trail miles');
    await startRhythm(page);
    await expect(tile(page, 'Trail miles')).toBeVisible();
    const [r] = await listRhythms(page);
    expect(r.name).toBe('Trail miles');
  });

  test('edited amounts are stored, and Steady still equals the small step', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await increaseButton(page, 'Strong').click();
    const strong = (await amountOf(page, 'Strong'))!;
    await startRhythm(page);
    const [r] = await listRhythms(page);
    expect(r.tempo?.strongAmount).toBe(strong);
    expect(r.tempo?.lightAmount).toBeLessThan(r.tempo?.steadyAmount!);
    expect(r.tempo?.steadyAmount).toBeLessThan(r.tempo?.strongAmount!);
  });
});

test.describe('Workflow 2: after a page load on the home address', () => {
  // APP BUG: spec Workflow 2 step 8 says "The rhythm appears on the Momentum Map
  // with today's square empty" vs the app returning to Pick your first rhythm
  // (/first) when the page was loaded signed in at "/" before the rhythm was
  // built: Home caches the empty rhythm list, redirects to /first, and after
  // Start this rhythm shows that cached empty list and redirects to /first again.
  // The rhythm IS created. Reaching the app signed in by a page load (as after
  // the Google redirect) triggers it; the Dev sign-in form hides it.
  test.fixme('Start this rhythm shows the map when the app was opened signed in', async ({
    page,
    user,
  }) => {
    await signInViaApi(page, user);
    await expectPick(page);
    await chooseAndBuild(page, 'Running', 'Build my Running rhythm');
    await startRhythm(page);
    await expect(tile(page, 'Running')).toBeVisible();
  });
});

test.describe('Workflow 2: rest days', () => {
  test('None stores no rest days', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await restDays.none(page).check();
    await startRhythm(page);
    const [r] = await listRhythms(page);
    expect(r.tempo?.restDays?.mode).toBe('REST_DAY_MODE_NONE');
  });

  test('Up to 2 a week stores two', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await restDays.upTo2(page).check();
    await startRhythm(page);
    const [r] = await listRhythms(page);
    expect(r.tempo?.restDays?.mode).toBe('REST_DAY_MODE_UP_TO_PER_WEEK');
    expect(r.tempo?.restDays?.perWeek).toBe(2);
  });

  test('Scheduled weekdays stores Sundays (the spec example)', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await restDays.scheduled(page).check();
    await restDays.weekday(page, 'Sunday').check();
    await startRhythm(page);
    const [r] = await listRhythms(page);
    expect(r.tempo?.restDays?.mode).toBe('REST_DAY_MODE_SCHEDULED');
    expect(r.tempo?.restDays?.weekdays).toEqual(['SUNDAY']);
  });

  test('Scheduled with two weekdays stores both', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await restDays.scheduled(page).check();
    await restDays.weekday(page, 'Wednesday').check();
    await restDays.weekday(page, 'Sunday').check();
    await startRhythm(page);
    const [r] = await listRhythms(page);
    expect([...(r.tempo?.restDays?.weekdays ?? [])].sort()).toEqual(['SUNDAY', 'WEDNESDAY']);
  });
});

test.describe('Workflow 2: daily nudge', () => {
  test('a nudge time of 7:00 PM is saved as a reminder for the rhythm', async ({ page, request, user }) => {
    test.skip(!(await notifyDeployed(request)), 'notify service is not deployed in this cluster yet');
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await nudge.set(page, '19:00');
    await startRhythm(page);
    const [r] = await listRhythms(page);
    const reminders = await listReminders(page);
    expect(reminders).toHaveLength(1);
    expect(reminders[0].rhythmId).toBe(r.id);
    expect(reminders[0].time?.hours).toBe(19);
    expect(reminders[0].time?.minutes ?? 0).toBe(0);
  });

  test('choosing no nudge saves no reminder', async ({ page, request, user }) => {
    test.skip(!(await notifyDeployed(request)), 'notify service is not deployed in this cluster yet');
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await nudge.none(page).check();
    await expect(nudge.none(page)).toBeChecked();
    await startRhythm(page);
    expect(await listReminders(page)).toEqual([]);
  });
});

test.describe('Workflow 2: Something else', () => {
  test('the person names the rhythm and starts it', async ({ page, user }) => {
    await newUserOnTempo(page, user, SOMETHING_ELSE.name, SOMETHING_ELSE.buildButton);
    await nameField(page).fill('Stretching');
    await smallStepField(page).fill('One stretch');
    await startRhythm(page);
    await expect(tile(page, 'Stretching')).toBeVisible();
    const [r] = await listRhythms(page);
    expect(r.name).toBe('Stretching');
    expect(r.tempo?.smallStepText).toBe('One stretch');
    // "none until added"
    expect(r.tempo?.picks ?? []).toEqual([]);
  });

  test('a rhythm with no name cannot start', async ({ page, user }) => {
    await newUserOnTempo(page, user, SOMETHING_ELSE.name, SOMETHING_ELSE.buildButton);
    await smallStepField(page).fill('One stretch');
    // The button is disabled, or tapping it shows an error. Either way the
    // person stays on Set the tempo. (Spec gap: it does not say which.)
    if (await startButton(page).isEnabled()) await startButton(page).click();
    // Still on Set the tempo, and nothing was created.
    await expect(tempoHeading(page)).toBeVisible();
    expect(await listRhythms(page)).toEqual([]);
  });
});

test.describe('Workflow 2: from New rhythm on the Momentum Map', () => {
  test('a second rhythm joins the first on the map', async ({ page, user }) => {
    await newUserOnTempo(page, user, running.name, running.buildButton);
    await startRhythm(page);

    await newRhythmTile(page).click();
    // GUESS: New rhythm shows Pick your first rhythm's options (or opens Set the
    // tempo directly). Both are accepted; the person ends on Set the tempo.
    if (!(await tempoHeading(page).isVisible())) {
      await expect(rhythmOption(page, 'Reading')).toBeVisible();
      await rhythmOption(page, 'Reading').click();
      await buildButton(page, 'Build my Reading rhythm').click();
    }
    await expect(tempoHeading(page)).toBeVisible();
    if ((await nameField(page).inputValue()) === '') await nameField(page).fill('Reading');
    if ((await smallStepField(page).inputValue()) === '') await smallStepField(page).fill('One page');
    await startRhythm(page);

    await expect(tile(page, 'Running')).toBeVisible();
    await expect(tile(page, 'Reading')).toBeVisible();
    expect(await listRhythms(page)).toHaveLength(2);
  });
});
