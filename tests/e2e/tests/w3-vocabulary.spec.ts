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

// Vocabulary on the phase 3 screens: the Momentum Map, the step sheet, the
// momentum bump, Today's steps, Another step, Edit this step, and the
// messages. Banned in user-facing copy: log, logged, work, entry, task, habit
// tracker, flow, stream. Whole words only.

const BANNED = /\b(log|logs|logged|logging|work|works|working|flow|flows|stream|streams|entry|entries|task|tasks|habit tracker)\b/i;

async function userFacingCopy(page: Page): Promise<string> {
  return page.evaluate(() => {
    const parts: string[] = [document.title, document.body.innerText];
    document.querySelectorAll('[aria-label],[title],[alt],[placeholder]').forEach((el) => {
      for (const attr of ['aria-label', 'title', 'alt', 'placeholder']) {
        const v = el.getAttribute(attr);
        if (v) parts.push(v);
      }
    });
    return parts.join('\n');
  });
}

async function expectClean(page: Page, screen: string) {
  const copy = await userFacingCopy(page);
  const hits = [...copy.matchAll(new RegExp(BANNED.source, 'gi'))].map((m) => {
    const i = m.index ?? 0;
    return `"${m[0]}" in "${copy.slice(Math.max(0, i - 30), i + 40).replace(/\s+/g, ' ')}"`;
  });
  expect(hits, `banned words on ${screen}`).toEqual([]);
}

const TZ = 'America/Chicago';
test.use({ timezoneId: TZ });

test.describe('Vocabulary: phase 3 screens use no banned words', () => {
  test('the map, the step sheet, the bump and the messages', async ({ page, user }) => {
    await startUser(page, user, TZ);
    await expectClean(page, 'Momentum Map (new rhythm)');
    await setRange(page, 'This week');
    await expectClean(page, 'Momentum Map (This week)');

    const sheet = await openStepSheet(page, 'Running');
    await expectClean(page, 'step sheet');
    await sizeRadio(sheet, 'Strong').click();
    await expectClean(page, 'step sheet (Strong, amount counter)');
    await sheet.getByRole('radiogroup', { name: 'How hard was it to start?' }).getByRole('radio', { name: 'Easy' }).click();
    await takeStepButton(sheet).click();
    await expect(anyDialog(page).getByRole('heading', { level: 2 })).toBeVisible();
    await expectClean(page, 'momentum bump');
    await anyDialog(page).getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('status')).toContainText('Step taken');
    await expectClean(page, 'Momentum Map with the message');
  });

  test("Today's steps, Another step and Edit this step", async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY', start: 'OKAY', picks: ['Hills'] });
    await page.reload();
    const sheet = await openToday(page, 'Running');
    await expectClean(page, "Today's steps");

    await sheet.getByRole('listitem').first().getByRole('button', { name: 'Edit' }).click();
    await expect(page.getByRole('dialog', { name: 'Edit this step', exact: true })).toBeVisible();
    await expectClean(page, 'Edit this step');
    await page.getByRole('dialog', { name: 'Edit this step', exact: true }).getByRole('button', { name: 'Close' }).click();

    await page.reload();
    const again = await openToday(page, 'Running');
    await again.getByRole('button', { name: 'Add another step' }).click();
    await expect(page.getByRole('dialog', { name: 'Another step', exact: true })).toBeVisible();
    await expectClean(page, 'Another step');
  });

  test('the rest day state, and a rhythm with no unit', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ, [{ name: 'Running' }, { name: 'Reading', unit: false }]);
    await takeRestDayApi(page, ids[0], today);
    await page.reload();
    await expectClean(page, 'Momentum Map (rest day)');
    const sheet = await openStepSheet(page, 'Reading');
    await expectClean(page, 'step sheet (no unit)');
    await sheet.getByRole('button', { name: 'Take a planned rest day instead' }).click();
    await expect(page.getByRole('status')).toContainText('Rest day saved');
    await expectClean(page, 'Momentum Map with the rest day message');
  });
});
