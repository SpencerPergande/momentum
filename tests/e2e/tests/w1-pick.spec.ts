import { test, expect } from '../support/fixtures';
import { RHYTHMS, SOMETHING_ELSE } from '../support/spec';
import {
  amountOf,
  buildButton,
  chooseAndBuild,
  expectPick,
  nameField,
  readPicks,
  rhythmOption,
  signInViaUi,
  smallStepField,
  tempoHeading,
} from '../support/ui';

// Workflow 1, last steps: the button reads "Build my <rhythm> rhythm" (or
// "Name your rhythm" for Something else) and opens Workflow 2 with that
// rhythm's suggested tempo filled in.

test.describe('Workflow 1: pick your first rhythm', () => {
  test.beforeEach(async ({ page, user }) => {
    await signInViaUi(page, user);
    await expectPick(page);
  });

  for (const r of RHYTHMS) {
    test(`${r.name}: button reads "${r.buildButton}" and opens Set the tempo with the suggestions`, async ({
      page,
    }) => {
      await rhythmOption(page, r.name).click();
      await expect(buildButton(page, r.buildButton)).toBeVisible();
      await buildButton(page, r.buildButton).click();
      await expect(tempoHeading(page)).toBeVisible();

      // Suggested tempo from the spec table.
      await expect(nameField(page)).toHaveValue(new RegExp(r.name, 'i'));
      await expect(smallStepField(page)).toHaveValue(r.smallStep!);
      const [light, steady, strong] = r.amounts;
      // "Steady equals the small step": the unit tempos show Steady as 1 or 2 etc.
      if (light !== null) expect(await amountOf(page, 'Light')).toBe(light);
      expect(await amountOf(page, 'Steady')).toBe(steady);
      expect(await amountOf(page, 'Strong')).toBe(strong);
      expect((await readPicks(page)).sort()).toEqual([...r.picks].sort());
    });
  }

  test(`Something else: button reads "${SOMETHING_ELSE.buildButton}" and opens Set the tempo`, async ({
    page,
  }) => {
    await rhythmOption(page, SOMETHING_ELSE.name).click();
    await expect(buildButton(page, SOMETHING_ELSE.buildButton)).toBeVisible();
    await buildButton(page, SOMETHING_ELSE.buildButton).click();
    await expect(tempoHeading(page)).toBeVisible();
    // "Named by the person": nothing is filled in for the name or the small step.
    await expect(nameField(page)).toHaveValue('');
    await expect(smallStepField(page)).toHaveValue('');
    // "none until added".
    expect(await readPicks(page)).toEqual([]);
  });

  test('the build button follows the choice when the person changes their mind', async ({
    page,
  }) => {
    await rhythmOption(page, 'Prayer').click();
    await expect(buildButton(page, 'Build my Prayer rhythm')).toBeVisible();
    await rhythmOption(page, 'Reading').click();
    await expect(buildButton(page, 'Build my Reading rhythm')).toBeVisible();
    await expect(buildButton(page, 'Build my Prayer rhythm')).toHaveCount(0);
    await rhythmOption(page, SOMETHING_ELSE.name).click();
    await expect(buildButton(page, SOMETHING_ELSE.buildButton)).toBeVisible();
    await expect(buildButton(page, 'Build my Reading rhythm')).toHaveCount(0);
  });

  test('the app starts with one rhythm chosen, so the build button is always ready', async ({ page }) => {
    // Spec: "the person chooses one of six options". The app preselects one;
    // exactly one radio is checked, and its build button is enabled.
    await expect(page.getByRole('radio', { checked: true })).toHaveCount(1);
    await expect(
      page.getByRole('button', { name: /^(build my .+ rhythm|name your rhythm)$/i }),
    ).toBeEnabled();
  });

  test('Running reaches Set the tempo in one pick and one tap', async ({ page }) => {
    // "A person signs in with Google and builds a first rhythm in under a minute."
    const t0 = Date.now();
    await chooseAndBuild(page, 'Running', 'Build my Running rhythm');
    expect(Date.now() - t0).toBeLessThan(60_000);
  });
});
