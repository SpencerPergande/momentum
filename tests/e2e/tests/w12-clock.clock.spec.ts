import { listRhythms } from '../support/api';
import { advanceTime, DAY, getTime, MINUTE, resetClock, setTime } from '../support/clock';
import { test, expect } from '../support/fixtures';
import {
  chooseAndBuild,
  expectMap,
  expectPick,
  restDays,
  signInViaApi,
  startRhythm,
  tile,
  todaySquare,
} from '../support/ui';

// Tests that need the date. The dev clock is shared by the whole cluster, so
// this file runs alone (the "clock" project runs after every other project),
// one test at a time, and puts the clock back after each test.
//
// 2026-12-06 is a Sunday and 2026-12-07 a Monday. Everything is in UTC, the
// zone of the browser and of the dev users, and starts at noon.
const SUNDAY_NOON = '2026-12-06T12:00:00Z';
const WEDNESDAY_NOON = '2026-12-02T12:00:00Z';

test.describe.configure({ mode: 'serial' });

test.afterEach(async ({ request }) => {
  await resetClock(request);
});

test.describe('Workflows 1 and 2 on a fixed date', () => {
  test('the dev clock moves and resets', async ({ request }) => {
    expect((await setTime(request, WEDNESDAY_NOON)).toISOString()).toBe('2026-12-02T12:00:00.000Z');
    expect((await advanceTime(request, DAY)).toISOString()).toBe('2026-12-03T12:00:00.000Z');
    expect((await getTime(request)).toISOString()).toBe('2026-12-03T12:00:00.000Z');
    await resetClock(request);
    expect(Math.abs((await getTime(request)).getTime() - Date.now())).toBeLessThan(60_000);
  });

  test('a new rhythm shows today as an empty square', async ({ page, request, user }) => {
    await setTime(request, WEDNESDAY_NOON);
    await signInViaApi(page, user);
    await expectPick(page);
    await chooseAndBuild(page, 'Running', 'Build my Running rhythm');
    await startRhythm(page);
    const t = tile(page, 'Running');
    await expect(todaySquare(t)).toHaveCount(1);

    // The next day there is still exactly one "today" square, and the rhythm stays.
    await advanceTime(request, DAY);
    await page.reload();
    await expectMap(page);
    await expect(todaySquare(tile(page, 'Running'))).toHaveCount(1);
  });

  test('Sundays as a rest day: Sunday shows "Rest day · momentum held" with no tap, Monday does not', async ({
    page,
    request,
    user,
  }) => {
    await setTime(request, SUNDAY_NOON);
    await signInViaApi(page, user);
    await expectPick(page);
    await chooseAndBuild(page, 'Running', 'Build my Running rhythm');
    await restDays.scheduled(page).check();
    await restDays.weekday(page, 'Sunday').check();
    await startRhythm(page);

    const [r] = await listRhythms(page.context().request);
    expect(r.tempo?.restDays?.mode).toBe('REST_DAY_MODE_SCHEDULED');
    expect(r.tempo?.restDays?.weekdays).toEqual(['SUNDAY']);

    // GUESS (spec gap): a scheduled rest day shows the same moon and status as a
    // taken one. Workflow 6 says scheduled rest days "happen with no tap".
    await expect(tile(page, 'Running')).toContainText('Rest day · momentum held');

    await advanceTime(request, DAY); // Monday noon
    await page.reload();
    await expectMap(page);
    await expect(tile(page, 'Running')).not.toContainText('Rest day · momentum held');
  });

  test('the session lasts past 15 minutes', async ({ page, request, user }) => {
    await setTime(request, WEDNESDAY_NOON);
    await signInViaApi(page, user);
    await expectPick(page);
    // The access cookie lasts 15 minutes. The refresh cookie keeps the person signed in.
    await advanceTime(request, 16 * MINUTE);
    await page.reload();
    await expectPick(page);
    await advanceTime(request, 60 * MINUTE);
    await page.reload();
    await expectPick(page);
  });

  test('a rhythm started before midnight is still on the map after the day turns over', async ({
    page,
    request,
    user,
  }) => {
    await setTime(request, '2026-12-02T23:50:00Z');
    await signInViaApi(page, user);
    await chooseAndBuild(page, 'Reading', 'Build my Reading rhythm');
    await startRhythm(page);
    await advanceTime(request, 20 * MINUTE); // 00:10 the next day
    await page.reload();
    await expectMap(page);
    await expect(tile(page, 'Reading')).toBeVisible();
    await expect(todaySquare(tile(page, 'Reading'))).toHaveCount(1);
  });
});
