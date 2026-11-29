import { randomUUID } from 'node:crypto';
import { test, expect } from '../support/fixtures';
import {
  anyDialog,
  gainOnButton,
  getPreview,
  getScore,
  getTempo,
  listStepsApi,
  messages,
  momentumOf,
  openStepSheet,
  shownGain,
  sizeRadio,
  startUser,
  storedGain,
  takeStepApi,
  takeStepButton,
  tileOf,
} from '../support/momentum';

// Workflow 4: Take a step. Everything here is on real time, so "today" is the
// person's local day in TZ, read from the dev clock.

const TZ = 'America/Chicago';
test.use({ timezoneId: TZ });

test.describe('Workflow 4: take a step', () => {
  test('two taps: Take a step, then Done. The gain on the button, the bump and the message are the stored gain', async ({
    page,
    user,
  }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const sheet = await openStepSheet(page, 'Running');

    // Steady is on by default. Nothing else is needed.
    await expect(sizeRadio(sheet, 'Steady')).toBeChecked();
    await expect(sheet.getByText('Your small step: One mile')).toBeVisible();
    const onButton = await gainOnButton(sheet);
    await takeStepButton(sheet).click();

    // The momentum bump.
    const bump = anyDialog(page);
    await expect(bump.getByRole('heading', { level: 2, name: 'Day 1. Keep rolling.' })).toBeVisible();
    const [step] = await listStepsApi(page, ids[0], today);
    expect(step).toBeDefined();
    const stored = storedGain(step, ids[0]);
    expect(stored).toBeGreaterThan(0);
    expect(onButton).toBe(shownGain(stored));
    await expect(bump.getByText(`+${shownGain(stored)} momentum`)).toBeVisible();
    const score = await getScore(page, ids[0]);
    await expect(momentumOf(bump)).toHaveText(String(Math.round(score.momentum ?? 0)));

    await bump.getByRole('button', { name: 'Done' }).click();
    await expect(anyDialog(page)).toHaveCount(0);
    await expect(messages(page)).toContainText(`Step taken · Running +${shownGain(stored)} momentum`);
    await expect(messages(page).getByRole('button', { name: 'Undo' })).toBeVisible();
    await expect(messages(page).getByRole('button', { name: 'Dismiss' })).toBeVisible();

    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: "See today's steps in Running" })).toBeVisible();
    await expect(momentumOf(tile)).toHaveText(String(Math.round(score.momentum ?? 0)));
    await messages(page).getByRole('button', { name: 'Dismiss' }).click();
    await expect(messages(page).getByText('Step taken')).toHaveCount(0);
  });

  test('each size shows the gain from the preview, and the button follows the chosen size', async ({ page, user }) => {
    const { ids } = await startUser(page, user, TZ);
    const detail = await getPreview(page, ids[0]);
    const p = detail.preview!;
    const sheet = await openStepSheet(page, 'Running');

    const sizes = [
      ['Light', p.lightGain ?? 0],
      ['Steady', p.steadyGain ?? 0],
      ['Strong', p.strongGain ?? 0],
    ] as const;
    for (const [size, gain] of sizes) {
      await expect(sizeRadio(sheet, size)).toHaveAccessibleName(new RegExp(`\\+${shownGain(gain)} momentum$`));
    }
    // Bigger steps add more, and a day in a row matters more than the amount.
    expect(p.lightGain!).toBeLessThan(p.steadyGain!);
    expect(p.steadyGain!).toBeLessThan(p.strongGain!);

    for (const [size, gain] of sizes) {
      await sizeRadio(sheet, size).click();
      await expect(sizeRadio(sheet, size)).toBeChecked();
      await expect(takeStepButton(sheet)).toContainText(`+${shownGain(gain)} momentum`);
    }
  });

  test('a Strong step with an amount: the counter sets the amount, and the stored step has it', async ({
    page,
    user,
  }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const sheet = await openStepSheet(page, 'Running');
    await sizeRadio(sheet, 'Strong').click();

    const counter = sheet.getByRole('spinbutton', { name: 'Amount in miles' });
    await expect(counter).toBeVisible();
    const before = Number(await counter.inputValue());
    expect(before).toBeGreaterThanOrEqual(3); // starts at the tempo's Strong amount
    await sheet.getByRole('button', { name: 'More' }).click();
    const after = Number(await counter.inputValue());
    expect(after).toBeGreaterThan(before);
    await sheet.getByRole('button', { name: 'Less' }).click();
    await sheet.getByRole('button', { name: 'More' }).click();
    expect(Number(await counter.inputValue())).toBe(after);

    const onButton = await gainOnButton(sheet);
    await takeStepButton(sheet).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2 })).toBeVisible();

    const [step] = await listStepsApi(page, ids[0], today);
    expect(step.amount).toBe(after);
    expect(step.counts?.[0].size).toBe('STEP_SIZE_STRONG');
    // The gain on the button is the gain stored, for the amount that was entered.
    expect(onButton).toBe(shownGain(storedGain(step, ids[0])));
  });

  test('start difficulty and picks are optional, and are stored when chosen', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const sheet = await openStepSheet(page, 'Running');

    const difficulty = sheet.getByRole('radiogroup', { name: 'How hard was it to start?' });
    await expect(difficulty.getByRole('radio', { checked: true })).toHaveCount(0);
    const picks = sheet.getByRole('group', { name: 'What was it?' });
    await expect(picks.getByRole('checkbox')).toHaveCount(5);
    await expect(picks.getByRole('checkbox', { checked: true })).toHaveCount(0);

    await difficulty.getByRole('radio', { name: 'Hard' }).click();
    await picks.getByRole('checkbox', { name: 'Hills' }).check();
    await picks.getByRole('checkbox', { name: 'Trail' }).check();
    await takeStepButton(sheet).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2 })).toBeVisible();

    const [step] = await listStepsApi(page, ids[0], today);
    expect(step.start).toBe('START_DIFFICULTY_HARD');
    expect([...(step.picks ?? [])].sort()).toEqual(['Hills', 'Trail']);
  });

  test("tomorrow's small step: keeping today's step changes nothing, Easy offers a bigger one", async ({
    page,
    user,
  }) => {
    const { ids } = await startUser(page, user, TZ);
    const before = await getTempo(page, ids[0]);

    // Keep: after Easy the choices are Keep and Bigger. The default, Keep,
    // leaves the tempo as it was. (With the start question skipped, the app
    // offers no choice.)
    const sheet = await openStepSheet(page, 'Running');
    await sheet.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { name: 'Easy' }).check();
    await takeStepButton(sheet).click();
    const choices =anyDialog(page).getByRole('radiogroup', { name: "Tomorrow's small step" });
    await expect(choices.getByRole('radio')).toHaveCount(2);
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect(anyDialog(page)).toHaveCount(0);
    expect(await getTempo(page, ids[0])).toEqual(before);
  });

  test("tomorrow's small step after Easy: the bigger step raises the small step", async ({ page, user }) => {
    const { ids } = await startUser(page, user, TZ);
    const before = await getTempo(page, ids[0]);
    const sheet = await openStepSheet(page, 'Running');
    await sheet.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { name: 'Easy' }).click();
    await takeStepButton(sheet).click();

    const choices = anyDialog(page).getByRole('radiogroup', { name: "Tomorrow's small step" });
    await expect(choices.getByRole('radio')).toHaveCount(2);
    // GUESS: the choice that keeps today's step has "keep" or "same" in its name. docs/ui.md does not give the names.
    await choices.getByRole('radio', { name: /^(?!Keep)/ }).click();
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect(anyDialog(page)).toHaveCount(0);

    await expect
      .poll(async () => (await getTempo(page, ids[0])).steadyAmount ?? 0)
      .toBeGreaterThan(before.steadyAmount ?? 1);
  });

  test("tomorrow's small step after Hard: the smaller step lowers the small step", async ({ page, user }) => {
    const { ids } = await startUser(page, user, TZ, [{}]);
    const before = await getTempo(page, ids[0]);
    const sheet = await openStepSheet(page, 'Running');
    await sheet.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { name: 'Hard' }).click();
    await takeStepButton(sheet).click();
    const choices = anyDialog(page).getByRole('radiogroup', { name: "Tomorrow's small step" });
    await choices.getByRole('radio', { name: /^(?!Keep)/ }).click();
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect
      .poll(async () => (await getTempo(page, ids[0])).steadyAmount ?? 99)
      .toBeLessThan(before.steadyAmount ?? 1);
  });

  test("a rhythm without a unit has no tomorrow's small step and no amount counter", async ({ page, user }) => {
    await startUser(page, user, TZ, [{ name: 'Reading', unit: false }]);
    const sheet = await openStepSheet(page, 'Reading');
    await sizeRadio(sheet, 'Strong').click();
    await expect(sheet.getByRole('spinbutton')).toHaveCount(0);
    await takeStepButton(sheet).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2 })).toBeVisible();
    await expect(anyDialog(page).getByRole('radiogroup', { name: "Tomorrow's small step" })).toHaveCount(0);
  });

  test('Undo on the message removes the step and its momentum', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const sheet = await openStepSheet(page, 'Running');
    await takeStepButton(sheet).click();
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect(messages(page)).toContainText('Step taken · Running');
    expect((await getScore(page, ids[0])).momentum).toBeGreaterThan(0);

    await messages(page).getByRole('button', { name: 'Undo' }).click();
    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: 'Take a step in Running' })).toBeVisible();
    await expect(momentumOf(tile)).toHaveText('0');
    expect(await listStepsApi(page, ids[0], today)).toHaveLength(0);
    expect((await getScore(page, ids[0])).momentum ?? 0).toBe(0);
  });

  test('closing the sheet saves nothing, even after choices were made', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const sheet = await openStepSheet(page, 'Running');
    await sizeRadio(sheet, 'Strong').click();
    await sheet.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { name: 'Easy' }).click();
    await sheet.getByRole('group', { name: 'What was it?' }).getByRole('checkbox', { name: 'Track' }).check();
    await sheet.getByRole('button', { name: 'Close' }).click();
    await expect(anyDialog(page)).toHaveCount(0);

    expect(await listStepsApi(page, ids[0], today)).toHaveLength(0);
    await page.reload();
    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: 'Take a step in Running' })).toBeVisible();
    await expect(momentumOf(tile)).toHaveText('0');
    // The next time the sheet opens, nothing is left over.
    const again = await openStepSheet(page, 'Running');
    await expect(sizeRadio(again, 'Steady')).toBeChecked();
    await expect(again.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { checked: true })).toHaveCount(0);
  });

  test('one day with 7 times the small step reaches about 3, not more (the volume factor stops at 1.3)', async ({
    page,
    user,
  }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const step = await takeStepApi(page, ids[0], { localDate: today, amount: 7 });
    const stored = storedGain(step, ids[0]);
    expect(stored).toBeCloseTo(2.6, 1);
    await page.reload();
    await expect(momentumOf(tileOf(page, 'Running'))).toHaveText('3');
    expect((await getScore(page, ids[0])).momentum).toBeCloseTo(stored, 6);
  });

  test('a retry with the same request_id makes one step', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const requestId = randomUUID();
    const first = await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY', requestId });
    const second = await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY', requestId });
    expect(second.id).toBe(first.id);
    expect(await listStepsApi(page, ids[0], today)).toHaveLength(1);
    expect((await getScore(page, ids[0])).stepsToday).toBe(1);
    await page.reload();
    await expect(tileOf(page, 'Running')).not.toContainText('steps today');
  });
});
