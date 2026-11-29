import { test, expect } from '../support/fixtures';
import {
  anyDialog,
  getScore,
  listStepsApi,
  messages,
  momentumOf,
  openToday,
  shownGain,
  sizeRadio,
  startUser,
  storedGain,
  takeStepApi,
  takeStepButton,
  tileOf,
} from '../support/momentum';

// Workflow 5: tap a rhythm that is already done today.

const TZ = 'America/Chicago';
test.use({ timezoneId: TZ });

test.describe('Workflow 5: already done today', () => {
  test("Today's steps: the summary, the list, and the gain match what is stored", async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const step = await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY', start: 'EASY', picks: ['Hills'] });
    await page.reload();

    const sheet = await openToday(page, 'Running');
    const score = await getScore(page, ids[0]);
    await expect(sheet.getByText('Steady step today')).toBeVisible();
    await expect(sheet.getByText(`+${shownGain(score.todayGain ?? 0)} momentum`).first()).toBeVisible();
    expect(shownGain(score.todayGain ?? 0)).toBe(shownGain(storedGain(step, ids[0])));

    const list = sheet.getByRole('list', { name: 'Steps today' });
    await expect(list.getByRole('listitem')).toHaveCount(1);
    const item = list.getByRole('listitem').first();
    await expect(item).toContainText('Steady');
    await expect(item).toContainText('Easy');
    await expect(item).toContainText('Hills');
    await expect(item.getByRole('button', { name: 'Edit' })).toBeVisible();
    await expect(sheet.getByRole('button', { name: 'Add another step' })).toBeVisible();

    await sheet.getByRole('button', { name: 'Close' }).click();
    await expect(anyDialog(page)).toHaveCount(0);
    expect(await listStepsApi(page, ids[0], today)).toHaveLength(1);
  });

  test('the list shows the newest step first, with the summary showing the largest size', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: today, size: 'STRONG' });
    await takeStepApi(page, ids[0], { localDate: today, size: 'LIGHT' });
    await page.reload();
    const sheet = await openToday(page, 'Running');
    await expect(sheet.getByText('Strong step today')).toBeVisible();
    const items = sheet.getByRole('list', { name: 'Steps today' }).getByRole('listitem');
    await expect(items).toHaveCount(2);
    await expect(items.first()).toContainText('Light');
    await expect(items.last()).toContainText('Strong');
  });

  test('Add another step: the note, no rest day, the bump says Extra fuel, and extra steps add volume only', async ({
    page,
    user,
  }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const first = await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY' });
    await page.reload();
    const before = await getScore(page, ids[0]);

    const today1 = await openToday(page, 'Running');
    await today1.getByRole('button', { name: 'Add another step' }).click();
    const sheet = page.getByRole('dialog', { name: 'Another step', exact: true });
    await expect(sheet).toBeVisible();
    await expect(sheet.getByText('Step 2 today. Extra steps add a smaller boost.')).toBeVisible();
    await expect(sheet.getByRole('button', { name: 'Take a planned rest day instead' })).toHaveCount(0);

    await sizeRadio(sheet, 'Strong').click();
    await takeStepButton(sheet).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2, name: 'Step 2 today. Extra fuel.' })).toBeVisible();

    const steps = await listStepsApi(page, ids[0], today);
    expect(steps).toHaveLength(2);
    const second = steps.find((s) => s.id !== first.id)!;
    const after = await getScore(page, ids[0]);

    // The gain shown is the gain stored.
    await expect(anyDialog(page).getByText(`+${shownGain(storedGain(second, ids[0]))} momentum`)).toBeVisible();
    await expect(momentumOf(anyDialog(page))).toHaveText(String(Math.round(after.momentum ?? 0)));
    // Extra steps add volume only: today's gain grows, but by less than a whole second day would add.
    expect(after.todayGain!).toBeGreaterThan(before.todayGain!);
    expect(after.todayGain!).toBeLessThan(before.todayGain! * 1.5);
    // The day counts once for the streak and the chain.
    expect(after.streak).toBe(1);
    expect(after.chain).toBe(1);
    expect(after.stepsToday).toBe(2);

    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect(messages(page)).toContainText('Step taken · Running');
    await expect(tileOf(page, 'Running')).toContainText('2 steps today');
  });

  test('Edit this step opens filled with the step, saves the change, and says so', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    const step = await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY', start: 'HARD', picks: ['Hills'] });
    await page.reload();
    const todaySheet = await openToday(page, 'Running');
    await todaySheet.getByRole('listitem').first().getByRole('button', { name: 'Edit' }).click();

    const sheet = page.getByRole('dialog', { name: 'Edit this step', exact: true });
    await expect(sheet).toBeVisible();
    // Filled with that step's answers.
    await expect(sizeRadio(sheet, 'Steady')).toBeChecked();
    await expect(sheet.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { name: 'Hard' })).toBeChecked();
    await expect(sheet.getByRole('group', { name: 'What was it?' }).getByRole('checkbox', { name: 'Hills' })).toBeChecked();
    await expect(sheet.getByRole('button', { name: 'Save changes' })).toBeVisible();
    await expect(sheet.getByRole('button', { name: 'Remove this step' })).toBeVisible();
    await expect(sheet.getByRole('button', { name: 'Take a planned rest day instead' })).toHaveCount(0);

    await sizeRadio(sheet, 'Strong').click();
    await sheet.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { name: 'Easy' }).click();
    await sheet.getByRole('group', { name: 'What was it?' }).getByRole('checkbox', { name: 'Track' }).check();
    await sheet.getByRole('button', { name: 'Save changes' }).click();

    await expect(anyDialog(page)).toHaveCount(0);
    await expect(messages(page)).toContainText('Changes saved.');
    const [saved] = await listStepsApi(page, ids[0], today);
    expect(saved.id).toBe(step.id);
    expect(saved.start).toBe('START_DIFFICULTY_EASY');
    expect([...(saved.picks ?? [])].sort()).toEqual(['Hills', 'Track']);
    const size = saved.counts?.[0].size ?? saved.chosenSize;
    expect(size).toBe('STEP_SIZE_STRONG');
    // The tile still shows one step, and the momentum is the stored one.
    const score = await getScore(page, ids[0]);
    expect(score.stepsToday).toBe(1);
    await expect(momentumOf(tileOf(page, 'Running'))).toHaveText(String(Math.round(score.momentum ?? 0)));
  });

  test('removing the last step returns the tile to "+" and takes the momentum back', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY' });
    await page.reload();
    const todaySheet = await openToday(page, 'Running');
    await todaySheet.getByRole('listitem').first().getByRole('button', { name: 'Edit' }).click();
    await page.getByRole('dialog', { name: 'Edit this step', exact: true }).getByRole('button', { name: 'Remove this step' }).click();

    await expect(anyDialog(page)).toHaveCount(0);
    await expect(messages(page)).toContainText('Step removed.');
    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: 'Take a step in Running' })).toBeVisible();
    await expect(momentumOf(tile)).toHaveText('0');
    expect(await listStepsApi(page, ids[0], today)).toHaveLength(0);
    const score = await getScore(page, ids[0]);
    expect(score.momentum ?? 0).toBe(0);
    expect(score.streak ?? 0).toBe(0);
  });

  test('removing one of two steps keeps the check, and the day still counts once', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY' });
    await takeStepApi(page, ids[0], { localDate: today, size: 'LIGHT' });
    await page.reload();
    const todaySheet = await openToday(page, 'Running');
    // Newest first: the Light step.
    await todaySheet.getByRole('listitem').first().getByRole('button', { name: 'Edit' }).click();
    await page.getByRole('dialog', { name: 'Edit this step', exact: true }).getByRole('button', { name: 'Remove this step' }).click();
    await expect(messages(page)).toContainText('Step removed.');

    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: "See today's steps in Running" })).toBeVisible();
    const steps = await listStepsApi(page, ids[0], today);
    expect(steps).toHaveLength(1);
    const score = await getScore(page, ids[0]);
    expect(score.stepsToday).toBe(1);
    expect(score.streak).toBe(1);
  });

  test('three steps in a day: one streak day, one chain day', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    for (const size of ['LIGHT', 'STEADY', 'STRONG'] as const) {
      await takeStepApi(page, ids[0], { localDate: today, size });
    }
    await expect.poll(async () => (await getScore(page, ids[0])).stepsToday).toBe(3);
    const score = await getScore(page, ids[0]);
    expect(score.streak).toBe(1);
    expect(score.chain).toBe(1);
    await page.reload();
    await expect(tileOf(page, 'Running')).toContainText('3 steps today');
  });
});
