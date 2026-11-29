import type { Page } from '@playwright/test';
import { test, expect } from '../support/fixtures';
import { RHYTHMS, SOMETHING_ELSE } from '../support/spec';
import {
  chooseAndBuild,
  expectPick,
  nameField,
  newUserOnTempo,
  restDays,
  signInViaUi,
  smallStepField,
  startRhythm,
} from '../support/ui';

// Vocabulary: "Every screen, notification and message uses these words, and
// only these words, for these ideas." Banned in user-facing copy: log, logged,
// work, entry, task, habit tracker. The test plan adds "flow" and "stream".
// Whole words only, so "logo" and "network" pass.

const BANNED = /\b(log|logs|logged|logging|work|works|working|flow|flows|stream|streams|entry|entries|task|tasks|habit tracker)\b/i;

/** Everything a person can read or hear on the screen: text, names, alt text, title. */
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

test.describe('Vocabulary: phase 2 screens use no banned words', () => {
  test('the self-test: the pattern catches the banned words and spares look-alikes', () => {
    for (const bad of ['Log in', 'log a step', 'Work out', 'Task', 'Entries', 'The flow', 'stream']) {
      expect(BANNED.test(bad), bad).toBe(true);
    }
    for (const ok of ['Momentum logo', 'network', 'Streak', 'Take a step', 'Kitchen']) {
      expect(BANNED.test(ok), ok).toBe(false);
    }
  });

  test('landing, Pick your first rhythm, Set the tempo, and the map', async ({ page, user }) => {
    await page.goto('/');
    await expectClean(page, 'landing');

    await signInViaUi(page, user);
    await expectPick(page);
    await expectClean(page, 'Pick your first rhythm');

    await chooseAndBuild(page, 'Running', 'Build my Running rhythm');
    await expectClean(page, 'Set the tempo (Running)');

    await restDays.scheduled(page).check();
    await expectClean(page, 'Set the tempo (Scheduled weekdays)');

    await startRhythm(page);
    await expectClean(page, 'Momentum Map');
  });

  for (const r of RHYTHMS) {
    test(`Set the tempo for ${r.name}`, async ({ page, user }) => {
      await newUserOnTempo(page, user, r.name, r.buildButton);
      await expectClean(page, `Set the tempo (${r.name})`);
    });
  }

  test('Set the tempo for Something else, and the map', async ({ page, user }) => {
    await newUserOnTempo(page, user, SOMETHING_ELSE.name, SOMETHING_ELSE.buildButton);
    await expectClean(page, 'Set the tempo (Something else)');
    await nameField(page).fill('Stretching');
    await smallStepField(page).fill('One stretch');
    await startRhythm(page);
    await expectClean(page, 'Momentum Map (Something else)');
  });
});
