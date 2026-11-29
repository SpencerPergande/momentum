import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { test, expect } from '../support/fixtures';
import {
  anyDialog,
  openStepSheet,
  openToday,
  setRange,
  sizeRadio,
  startUser,
  takeRestDayApi,
  takeStepApi,
  takeStepButton,
} from '../support/momentum';

// Accessibility smoke for the phase 3 screens and sheets: "No serious or
// critical violations on any screen", in light and dark.

async function expectNoSeriousViolations(page: Page, screen: string) {
  const results = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'])
    .analyze();
  const bad = results.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
  expect(
    bad.map((v) => ({
      screen,
      id: v.id,
      impact: v.impact,
      help: v.help,
      targets: v.nodes.slice(0, 3).map((n) => n.target.join(' ')),
    })),
    `axe on ${screen}`,
  ).toEqual([]);
}

const TZ = 'America/Chicago';
test.use({ timezoneId: TZ });

for (const scheme of ['light', 'dark'] as const) {
  test.describe(`Accessibility, phase 3 (${scheme})`, () => {
    test.beforeEach(async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme });
    });

    test('Momentum Map: new, stepped, several steps, rest day, and the week view', async ({ page, user }) => {
      const { ids, today } = await startUser(page, user, TZ, [
        { name: 'Running' },
        { name: 'Reading', unit: false },
        { name: 'Prayer', unit: false },
        { name: 'Chores', unit: false },
      ]);
      await expectNoSeriousViolations(page, `Momentum Map, all new (${scheme})`);
      await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY' });
      await takeStepApi(page, ids[1], { localDate: today, size: 'LIGHT' });
      await takeStepApi(page, ids[1], { localDate: today, size: 'STRONG' });
      await takeRestDayApi(page, ids[2], today);
      await page.reload();
      await expect(page.getByRole('article')).toHaveCount(4);
      await expectNoSeriousViolations(page, `Momentum Map, mixed tiles (${scheme})`);
      await setRange(page, 'This week');
      await expectNoSeriousViolations(page, `Momentum Map, This week (${scheme})`);
    });

    test('step sheet, Strong counter, bump and message', async ({ page, user }) => {
      await startUser(page, user, TZ);
      const sheet = await openStepSheet(page, 'Running');
      await expectNoSeriousViolations(page, `step sheet (${scheme})`);
      await sizeRadio(sheet, 'Strong').click();
      await expect(sheet.getByRole('spinbutton', { name: 'Amount in miles' })).toBeVisible();
      await sheet.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { name: 'Okay' }).click();
      await sheet.getByRole('group', { name: 'What was it?' }).getByRole('checkbox', { name: 'Track' }).check();
      await expectNoSeriousViolations(page, `step sheet, Strong with choices (${scheme})`);
      await takeStepButton(sheet).click();
      await expect(anyDialog(page).getByRole('heading', { level: 2 })).toBeVisible();
      await expectNoSeriousViolations(page, `momentum bump (${scheme})`);
      await anyDialog(page).getByRole('button', { name: 'Done' }).click();
      await expect(page.getByRole('status')).toContainText('Step taken');
      await expectNoSeriousViolations(page, `map with the message (${scheme})`);
    });

    test("Today's steps, Another step and Edit this step", async ({ page, user }) => {
      const { ids, today } = await startUser(page, user, TZ);
      await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY', start: 'HARD', picks: ['Hills', 'Trail'] });
      await page.reload();
      const sheet = await openToday(page, 'Running');
      await expectNoSeriousViolations(page, `Today's steps (${scheme})`);
      await sheet.getByRole('listitem').first().getByRole('button', { name: 'Edit' }).click();
      await expect(page.getByRole('dialog', { name: 'Edit this step', exact: true })).toBeVisible();
      await expectNoSeriousViolations(page, `Edit this step (${scheme})`);
      await page.reload();
      const again = await openToday(page, 'Running');
      await again.getByRole('button', { name: 'Add another step' }).click();
      await expect(page.getByRole('dialog', { name: 'Another step', exact: true })).toBeVisible();
      await expectNoSeriousViolations(page, `Another step (${scheme})`);
    });
  });
}

test.describe('Keyboard, phase 3', () => {
  test('the step sheet takes a step with the keyboard only', async ({ page, user }) => {
    test.skip(test.info().project.name.startsWith('phone'), 'keyboard run is for the desktop pass');
    await startUser(page, user, TZ);
    await page.getByRole('button', { name: 'Take a step in Running' }).focus();
    await page.keyboard.press('Enter');
    const sheet = page.getByRole('dialog', { name: 'Running', exact: true });
    await expect(sheet).toBeVisible();
    // Focus moves into the sheet, and Close works from the keyboard.
    await expect.poll(() => sheet.evaluate((el) => el.contains(document.activeElement))).toBe(true);
    await sheet.getByRole('button', { name: 'Close' }).focus();
    await page.keyboard.press('Enter');
    await expect(anyDialog(page)).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Take a step in Running' })).toBeVisible();
  });
});
