import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { test, expect } from '../support/fixtures';
import { RHYTHMS } from '../support/spec';
import {
  buildButton,
  chooseAndBuild,
  expectPick,
  newUserOnTempo,
  restDays,
  rhythmOption,
  signInViaUi,
  startRhythm,
} from '../support/ui';

// Accessibility smoke: "No serious or critical violations on any screen".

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

for (const scheme of ['light', 'dark'] as const) {
  test.describe(`Accessibility (${scheme})`, () => {
    test.beforeEach(async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme });
    });

    test('landing', async ({ page }) => {
      await page.goto('/');
      await expect(page.getByRole('heading', { name: 'Momentum', level: 1 })).toBeVisible();
      await expectNoSeriousViolations(page, `landing (${scheme})`);
    });

    test('Pick your first rhythm', async ({ page, user }) => {
      await signInViaUi(page, user);
      await expectPick(page);
      await expectNoSeriousViolations(page, `Pick your first rhythm (${scheme})`);
      await rhythmOption(page, 'Running').click();
      await expect(buildButton(page, 'Build my Running rhythm')).toBeVisible();
      await expectNoSeriousViolations(page, `Pick your first rhythm, Running chosen (${scheme})`);
    });

    test('Set the tempo', async ({ page, user }) => {
      const running = RHYTHMS.find((r) => r.name === 'Running')!;
      await newUserOnTempo(page, user, running.name, running.buildButton);
      await expectNoSeriousViolations(page, `Set the tempo (${scheme})`);
      await restDays.scheduled(page).check();
      await expectNoSeriousViolations(page, `Set the tempo, Scheduled weekdays (${scheme})`);
    });

    test('Momentum Map with one rhythm', async ({ page, user }) => {
      await signInViaUi(page, user);
      await expectPick(page);
      await chooseAndBuild(page, 'Running', 'Build my Running rhythm');
      await startRhythm(page);
      await expectNoSeriousViolations(page, `Momentum Map (${scheme})`);
    });
  });
}

test.describe('Keyboard', () => {
  test('the sign-in form and the first-rhythm choice work without a pointer', async ({
    page,
    user,
  }) => {
    test.skip(test.info().project.name.startsWith('phone'), 'keyboard run is for the desktop pass');
    await page.goto('/');
    const field = page.getByLabel(/test user/i);
    await field.fill(user);
    await field.press('Enter');
    await expectPick(page);
    const radios = page.getByRole('radio');
    if ((await radios.count()) > 0) {
      await radios.first().focus();
      await page.keyboard.press('ArrowDown');
      await page.keyboard.press('Space');
      await expect(page.getByRole('radio', { checked: true })).toHaveCount(1);
    }
  });
});
