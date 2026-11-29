import { test, expect } from '../support/fixtures';
import {
  getMap,
  getScore,
  isoWeekday,
  momentumOf,
  overallScore,
  setRange,
  squareDate,
  squareFor,
  squares,
  startUser,
  takeRestDayApi,
  takeStepApi,
  tileOf,
} from '../support/momentum';

// Workflow 3: Read the Momentum Map. States that need a date (3 days off, the
// 5-week history) are in w3-map.clock.spec.ts.

const TZ = 'America/Chicago';
test.use({ timezoneId: TZ });

test.describe('Workflow 3: the Momentum Map', () => {
  test('a new rhythm: heading, zero momentum, a "+" button, 35 squares ending in today', async ({ page, user }) => {
    const { today } = await startUser(page, user, TZ);
    await expect(page.getByRole('heading', { level: 1, name: 'Momentum' })).toBeVisible();
    const tile = tileOf(page, 'Running');
    await expect(tile).toBeVisible();
    await expect(momentumOf(tile)).toHaveText('0');
    await expect(overallScore(page)).toHaveText('0');
    await expect(tile.getByRole('button', { name: 'Take a step in Running' })).toBeVisible();

    const items = squares(tile, 'Last 5 weeks');
    await expect(items).toHaveCount(35);
    await expect(items.last()).toHaveAttribute('aria-label', `${squareDate(today)}: Today, no step yet`);
    // Every other square is a day with no step. No tile is in the orange days-off state.
    await expect(tile).not.toHaveAttribute('data-state', 'off');
    for (const label of await items.evaluateAll((els) => els.slice(0, 34).map((e) => e.getAttribute('aria-label')))) {
      expect(label).toMatch(/^\w+day \w+ \d+: No step$/);
    }
  });

  test('the range switch: 5 weeks is on by default, This week shows 7 squares with days still to come', async ({
    page,
    user,
  }) => {
    const { today } = await startUser(page, user, TZ);
    const range = page.getByRole('radiogroup', { name: 'Map range' });
    await expect(range.getByRole('radio', { name: '5 weeks' })).toBeChecked();

    await setRange(page, 'This week');
    await expect(range.getByRole('radio', { name: 'This week' })).toBeChecked();
    const tile = tileOf(page, 'Running');
    const week = squares(tile, 'This week');
    await expect(week).toHaveCount(7);
    const labels = await week.evaluateAll((els) => els.map((e) => e.getAttribute('aria-label') ?? ''));
    const todayIndex = isoWeekday(today) - 1;
    expect(labels[todayIndex]).toBe(`${squareDate(today)}: Today, no step yet`);
    expect(labels.slice(todayIndex + 1).every((l) => /: Still to come$/.test(l))).toBe(true);
    expect(labels.slice(0, todayIndex).every((l) => /: (No step|Rest day|\w+ step)$/.test(l))).toBe(true);
    expect(labels[0]).toMatch(/^Monday /);
    expect(labels[6]).toMatch(/^Sunday /);

    await setRange(page, '5 weeks');
    await expect(squares(tile, 'Last 5 weeks')).toHaveCount(35);
  });

  test('stepped today: the shown momentum is the stored one, a check button, the day square, the streak', async ({
    page,
    user,
  }) => {
    const { ids, today } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY' });
    await page.reload();
    const tile = tileOf(page, 'Running');
    const score = await getScore(page, ids[0]);

    await expect(momentumOf(tile)).toHaveText(String(Math.round(score.momentum ?? 0)));
    await expect(tile.getByRole('button', { name: "See today's steps in Running" })).toBeVisible();
    await expect(tile.getByRole('button', { name: 'Take a step in Running' })).toHaveCount(0);
    await expect(squareFor(tile, 'Last 5 weeks', today)).toHaveAttribute(
      'aria-label',
      `${squareDate(today)}: Steady step`,
    );
    await expect(tile).toContainText('1-day streak');
    await expect(tile).not.toHaveAttribute('data-state', 'off');
    expect(score.streak).toBe(1);
  });

  test('several steps today: "3 steps today", and the square shows the largest size', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    await takeStepApi(page, ids[0], { localDate: today, size: 'LIGHT' });
    await takeStepApi(page, ids[0], { localDate: today, size: 'STRONG' });
    await takeStepApi(page, ids[0], { localDate: today, size: 'STEADY' });
    await page.reload();
    const tile = tileOf(page, 'Running');
    await expect(tile).toContainText('3 steps today');
    await expect(tile.getByRole('button', { name: "See today's steps in Running" })).toBeVisible();
    await expect(squareFor(tile, 'Last 5 weeks', today)).toHaveAttribute(
      'aria-label',
      `${squareDate(today)}: Strong step`,
    );
    await setRange(page, 'This week');
    await expect(squareFor(tile, 'This week', today)).toHaveAttribute(
      'aria-label',
      `${squareDate(today)}: Strong step`,
    );
  });

  test('a rest day today: the moon button, "Rest day · momentum held", a rest square', async ({ page, user }) => {
    const { ids, today } = await startUser(page, user, TZ);
    await takeRestDayApi(page, ids[0], today);
    await page.reload();
    const tile = tileOf(page, 'Running');
    await expect(tile.getByRole('button', { name: 'Rest day in Running. Take a step instead' })).toBeVisible();
    await expect(tile).toContainText('Rest day · momentum held');
    await expect(squareFor(tile, 'Last 5 weeks', today)).toHaveAttribute('aria-label', `${squareDate(today)}: Rest day`);
    expect((await getScore(page, ids[0])).restDayToday).toBe(true);
  });

  test('the overall score is the average of all the rhythms, and the New rhythm link ends the grid', async ({
    page,
    user,
  }) => {
    const { ids, today } = await startUser(page, user, TZ, [
      { name: 'Running' },
      { name: 'Reading', unit: false },
      { name: 'Prayer', unit: false },
    ]);
    // Three rhythms with different momentum: Strong in one, Steady in another, nothing in the third.
    await takeStepApi(page, ids[0], { localDate: today, size: 'STRONG' });
    await takeStepApi(page, ids[1], { localDate: today, size: 'STEADY' });
    await page.reload();

    const map = await getMap(page);
    const mean = map.scores.reduce((a, s) => a + (s.momentum ?? 0), 0) / map.scores.length;
    expect(map.scores).toHaveLength(3);
    expect(map.overall).toBeCloseTo(mean, 6);
    await expect(overallScore(page)).toHaveText(String(Math.round(map.overall)));

    for (const [i, name] of ['Running', 'Reading', 'Prayer'].entries()) {
      const s = map.scores.find((x) => x.rhythmId === ids[i])!;
      await expect(momentumOf(tileOf(page, name))).toHaveText(String(Math.round(s.momentum ?? 0)));
    }

    const link = page.getByRole('link', { name: 'New rhythm' });
    await expect(link).toBeVisible();
    // It ends the grid: it comes after every tile on the page.
    const tiles = await page.getByRole('article').all();
    const linkBox = (await link.boundingBox())!;
    for (const t of tiles) {
      const box = (await t.boundingBox())!;
      expect(box.y < linkBox.y || (box.y === linkBox.y && box.x < linkBox.x)).toBe(true);
    }
  });

  test('bottom navigation: Momentum and Me', async ({ page, user }) => {
    await startUser(page, user, TZ);
    const nav = page.getByRole('navigation', { name: 'Main' });
    await expect(nav.getByRole('link', { name: 'Momentum' })).toBeVisible();
    await expect(nav.getByRole('link', { name: 'Me', exact: true })).toBeVisible();
  });
});
