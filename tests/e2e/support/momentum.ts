import { randomUUID } from 'node:crypto';
import { expect, type Locator, type Page } from '@playwright/test';
import { devSignIn } from './api';
import { getTime, setTime } from './clock';
import { rpc, rpcRaw, type Caller } from './rpc';

/**
 * Phase 3 helpers: the API side (rhythms, steps, rest days, the map), the
 * momentum formula from the spec, dates in a time zone, and locators from
 * docs/ui.md. Tests use these to set up and to read back stored values. The
 * UI is the thing under test.
 */

const RHYTHM = 'momentum.rhythm.v1.RhythmService';
const STEP = 'momentum.step.v1.StepService';
const MOMENTUM = 'momentum.momentum.v1.MomentumService';

// ---------- Dates in a time zone ----------

export interface Day {
  y: number;
  m: number;
  d: number;
}

export const protoDate = (day: Day) => ({ year: day.y, month: day.m, day: day.d });

export function addDays(day: Day, n: number): Day {
  const t = new Date(Date.UTC(day.y, day.m - 1, day.d + n));
  return { y: t.getUTCFullYear(), m: t.getUTCMonth() + 1, d: t.getUTCDate() };
}

/** The local day at an instant in a zone. */
export function dayIn(at: Date, tz: string): Day {
  const p = Object.fromEntries(
    new Intl.DateTimeFormat('en-US', { timeZone: tz, year: 'numeric', month: 'numeric', day: 'numeric' })
      .formatToParts(at)
      .map((x) => [x.type, x.value]),
  );
  return { y: +p.year, m: +p.month, d: +p.day };
}

/** The local day now, by the dev clock. */
export async function todayIn(request: Caller, tz: string): Promise<Day> {
  return dayIn(await getTime(request), tz);
}

/** The UTC instant of a wall-clock time in a zone. */
export function zoned(day: Day, hour: number, minute: number, tz: string): Date {
  const wall = Date.UTC(day.y, day.m - 1, day.d, hour, minute);
  let guess = wall;
  for (let i = 0; i < 3; i++) {
    const p = Object.fromEntries(
      new Intl.DateTimeFormat('en-US', {
        timeZone: tz,
        hourCycle: 'h23',
        year: 'numeric',
        month: 'numeric',
        day: 'numeric',
        hour: 'numeric',
        minute: 'numeric',
      })
        .formatToParts(new Date(guess))
        .map((x) => [x.type, x.value]),
    );
    const shown = Date.UTC(+p.year, +p.month - 1, +p.day, +p.hour, +p.minute);
    guess += wall - shown;
  }
  return new Date(guess);
}

/** 1 for Monday to 7 for Sunday. */
export function isoWeekday(day: Day): number {
  const w = new Date(Date.UTC(day.y, day.m - 1, day.d)).getUTCDay();
  return w === 0 ? 7 : w;
}

/** "Sunday November 29", the date part of a square's label (docs/ui.md). */
export function squareDate(day: Day): string {
  const parts = Object.fromEntries(
    new Intl.DateTimeFormat('en-US', { timeZone: 'UTC', weekday: 'long', month: 'long', day: 'numeric' })
      .formatToParts(new Date(Date.UTC(day.y, day.m - 1, day.d)))
      .map((x) => [x.type, x.value]),
  );
  return `${parts.weekday} ${parts.month} ${parts.day}`;
}

// ---------- The formula (V0 spec, "Momentum and streak rules") ----------

/** A day for the model: a number is the day's total amount in the unit; 'miss' and 'rest' as named. */
export type ModelDay = number | 'miss' | 'rest';

/** Momentum and chain after the days, from nothing. `s` is the small step. Same formula as day_score.proto. */
export function model(days: ModelDay[], s = 1): { momentum: number; chain: number } {
  let momentum = 0;
  let chain = 0;
  for (const d of days) {
    if (d === 'rest') continue;
    if (d === 'miss') {
      momentum *= 0.9;
      chain = Math.floor(chain / 2);
      continue;
    }
    chain += 1;
    const m = Math.min(5, 1 + 0.5 * (chain - 1));
    const v = Math.min(1.3, Math.max(0.85, 1 + 0.15 * Math.log2(d / s)));
    momentum = Math.min(100, 0.9 * momentum + 2 * m * v);
  }
  return { momentum, chain };
}

/** What the screen shows for a gain: rounded, at least +1. */
export const shownGain = (gain: number) => Math.max(1, Math.round(gain));

// ---------- Sign-in and rhythms ----------

/** Dev sign-in with a time zone, then back to the map. Cookies land in the browser. */
export async function signInWithZone(page: Page, user: string, timezone: string) {
  await page.goto('/');
  await devSignIn(page, user, { timezone });
  await page.goto('/');
}

export type RestDaySetting =
  | { mode: 'none' }
  | { mode: 'up_to'; perWeek: 1 | 2 }
  | { mode: 'scheduled'; weekdays: string[] };

export interface RhythmOpts {
  name?: string;
  /** Without a unit the size stands in for the amount. */
  unit?: boolean;
  rest?: RestDaySetting;
}

/** Creates a personal rhythm. With a unit it is Running: miles, 0.5 / 1 / 3. Returns its id. */
export async function createRhythm(request: Caller, opts: RhythmOpts = {}): Promise<string> {
  const name = opts.name ?? 'Running';
  const unit = opts.unit ?? true;
  const rest = opts.rest ?? { mode: 'up_to', perWeek: 1 };
  const restDays =
    rest.mode === 'none'
      ? { mode: 'REST_DAY_MODE_NONE' }
      : rest.mode === 'up_to'
        ? { mode: 'REST_DAY_MODE_UP_TO_PER_WEEK', perWeek: rest.perWeek }
        : { mode: 'REST_DAY_MODE_SCHEDULED', weekdays: rest.weekdays };
  const r = await rpc<{ rhythm: { id: string } }>(request, RHYTHM, 'CreateRhythm', {
    requestId: randomUUID(),
    name,
    icon: unit ? 'running' : 'sparkle',
    kind: 'RHYTHM_KIND_PERSONAL',
    tempo: {
      unit: unit ? 'miles' : '',
      smallStepText: unit ? 'One mile' : 'One small thing',
      ...(unit ? { lightAmount: 0.5, steadyAmount: 1, strongAmount: 3 } : {}),
      restDays,
      picks: ['Hills', 'Track', 'Treadmill', 'Trail', 'With friends'],
    },
  });
  return r.rhythm.id;
}

export interface ApiTempo {
  unit?: string;
  smallStepText?: string;
  lightAmount?: number;
  steadyAmount?: number;
  strongAmount?: number;
}

export async function getTempo(request: Caller, rhythmId: string): Promise<ApiTempo> {
  const r = await rpc<{ rhythms?: { id: string; tempo?: ApiTempo }[] }>(request, RHYTHM, 'ListRhythms', {
    pageSize: 100,
  });
  return r.rhythms?.find((x) => x.id === rhythmId)?.tempo ?? {};
}

// ---------- Steps and rest days ----------

export type SizeName = 'LIGHT' | 'STEADY' | 'STRONG';

export interface ApiStep {
  id: string;
  amount?: number;
  chosenSize?: string;
  start?: string;
  picks?: string[];
  counts?: { rhythmId: string; size?: string; keepsRhythm?: boolean; momentumGain?: number; dayAmount?: number }[];
}

export interface TakeStepOpts {
  localDate: Day;
  size?: SizeName;
  amount?: number;
  start?: 'EASY' | 'OKAY' | 'HARD';
  picks?: string[];
  requestId?: string;
}

/** The amount that stands for a size in a rhythm with a unit, or undefined without a unit. */
async function amountForSize(request: Caller, rhythmId: string, size: SizeName): Promise<number | undefined> {
  const t = await getTempo(request, rhythmId); // not cached: tests change the tempo
  if (!t.unit) return undefined;
  return size === 'LIGHT' ? t.lightAmount : size === 'STRONG' ? t.strongAmount : t.steadyAmount;
}

export async function takeStepApi(request: Caller, rhythmId: string, o: TakeStepOpts): Promise<ApiStep> {
  const amount = o.amount ?? (await amountForSize(request, rhythmId, o.size ?? 'STEADY'));
  const r = await rpc<{ step: ApiStep }>(request, STEP, 'TakeStep', {
    requestId: o.requestId ?? randomUUID(),
    rhythmId,
    localDate: protoDate(o.localDate),
    ...(amount !== undefined ? { amount } : { chosenSize: `STEP_SIZE_${o.size ?? 'STEADY'}` }),
    ...(o.start ? { start: `START_DIFFICULTY_${o.start}` } : {}),
    ...(o.picks ? { picks: o.picks } : {}),
  });
  await waitForMapSteps(request, rhythmId, o.localDate);
  return r.step;
}

/**
 * Waits until the map shows every step that step has for the rhythm on day.
 * momentum learns of a step from its StepTaken event, a moment after
 * TakeStep returns.
 */
export async function waitForMapSteps(request: Caller, rhythmId: string, day: Day): Promise<void> {
  const want = (await listStepsApi(request, rhythmId, day)).length;
  await expect
    .poll(
      async () => {
        const s = (await getMap(request)).scores.find((x) => x.rhythmId === rhythmId);
        return s?.stepsToday ?? 0;
      },
      { timeout: 15000, message: `map shows ${want} steps today` },
    )
    .toBeGreaterThanOrEqual(want);
}

/** The stored gain of a step for its rhythm: today's gain so far, unrounded. */
export const storedGain = (step: ApiStep, rhythmId: string) =>
  step.counts?.find((c) => c.rhythmId === rhythmId)?.momentumGain ?? 0;

export async function listStepsApi(request: Caller, rhythmId: string, day: Day): Promise<ApiStep[]> {
  const r = await rpc<{ steps?: ApiStep[] }>(request, STEP, 'ListSteps', {
    rhythmId,
    startDate: protoDate(day),
    endDate: protoDate(day),
    pageSize: 100,
  });
  return r.steps ?? [];
}

export function takeRestDayRaw(request: Caller, rhythmId: string, day: Day) {
  return rpcRaw<{ restDaysLeftThisWeek?: number; code?: string }>(request, STEP, 'TakeRestDay', {
    requestId: randomUUID(),
    rhythmId,
    localDate: protoDate(day),
  });
}

export async function takeRestDayApi(request: Caller, rhythmId: string, day: Day) {
  return rpc<{ restDaysLeftThisWeek?: number }>(request, STEP, 'TakeRestDay', {
    requestId: randomUUID(),
    rhythmId,
    localDate: protoDate(day),
  });
}

// ---------- The map, as stored ----------

export interface Score {
  rhythmId: string;
  momentum?: number;
  todayGain?: number;
  chain?: number;
  streak?: number;
  daysOff?: number;
  stepsToday?: number;
  largestSizeToday?: string;
  restDayToday?: boolean;
  restDaysLeftThisWeek?: number;
}

export async function getMap(request: Caller): Promise<{ overall: number; scores: Score[] }> {
  const r = await rpc<{ overallMomentum?: number; tiles?: { score: Score }[] }>(request, MOMENTUM, 'GetMomentumMap');
  return { overall: r.overallMomentum ?? 0, scores: (r.tiles ?? []).map((t) => t.score) };
}

export async function getScore(request: Caller, rhythmId: string): Promise<Score> {
  const s = (await getMap(request)).scores.find((x) => x.rhythmId === rhythmId);
  if (!s) throw new Error(`no tile for rhythm ${rhythmId}`);
  return s;
}

export async function getPreview(request: Caller, rhythmId: string) {
  return rpc<{
    score?: Score;
    preview?: { lightGain?: number; steadyGain?: number; strongGain?: number };
  }>(request, MOMENTUM, 'GetRhythmDetail', { rhythmId });
}

/** What today's tile shows: 'step' = the value given already includes today's step; 'open' = no step yet, so 0.9 x the closed value; 'rest' = a rest day today, the closed value. */
export type TodayKind = 'step' | 'open' | 'rest';

export const shownMomentum = (closed: number, today: TodayKind) => (today === 'open' ? closed * 0.9 : closed);

/**
 * Polls the map until the momentum it shows is near the model's value. `closed`
 * is the model over the closed days (plus today's step when today is 'step').
 * The map shows today's provisional value, see RhythmScore. Day close runs every minute.
 */
export async function expectMomentum(request: Caller, rhythmId: string, closed: number, today: TodayKind = 'step', digits = 1) {
  const expected = shownMomentum(closed, today);
  await expect
    .poll(async () => (await getScore(request, rhythmId)).momentum ?? 0, {
      message: `stored momentum, expected about ${expected.toFixed(2)}`,
      timeout: 150_000,
      intervals: [1_000, 2_000, 5_000],
    })
    .toBeCloseTo(expected, digits);
}

// ---------- Locators (docs/ui.md) ----------

export const tileOf = (page: Page, name: string): Locator => page.getByRole('article', { name, exact: true });

export const momentumOf = (scope: Locator | Page): Locator => scope.getByLabel('Momentum', { exact: true });

export const overallScore = (page: Page): Locator => page.getByLabel('Overall momentum', { exact: true });

export const stepSheet = (page: Page, name: string): Locator => page.getByRole('dialog', { name, exact: true });

export const anyDialog = (page: Page): Locator => page.getByRole('dialog');

export const takeStepButton = (dialog: Locator): Locator =>
  dialog.getByRole('button', { name: /Take a step · \+\d+ momentum/ });

export async function gainOnButton(dialog: Locator): Promise<number> {
  const name = (await takeStepButton(dialog).innerText()).replace(/\s+/g, ' ');
  return Number(/\+(\d+) momentum/.exec(name)![1]);
}

export const messages = (page: Page): Locator => page.getByRole('status');

export const sizeRadio = (dialog: Locator, size: 'Light' | 'Steady' | 'Strong'): Locator =>
  dialog.getByRole('radiogroup', { name: 'How far did you get?' }).getByRole('radio', { name: new RegExp(`^${size}`) });

export async function numberIn(locator: Locator): Promise<number> {
  const text = await locator.innerText();
  const m = /-?\d+(\.\d+)?/.exec(text);
  if (!m) throw new Error(`no number in "${text}"`);
  return Number(m[0]);
}

export type View = 'Last 5 weeks' | 'This week';

export const squares = (tile: Locator, view: View): Locator => tile.getByRole('list', { name: view }).getByRole('listitem');

/** The square for a day: its label starts with "<Weekday> <Month> <day>:". */
export const squareFor = (tile: Locator, view: View, day: Day): Locator =>
  tile.getByRole('list', { name: view }).locator(`[aria-label^="${squareDate(day)}:"]`);

export async function setRange(page: Page, view: '5 weeks' | 'This week') {
  await page.getByRole('radiogroup', { name: 'Map range' }).getByRole('radio', { name: view }).click();
}

/** Signs in with a zone, creates rhythms through the API, opens the map. Returns ids in order and today's local day. */
export async function startUser(page: Page, user: string, tz: string, rhythms: RhythmOpts[] = [{}]) {
  await signInWithZone(page, user, tz);
  const ids: string[] = [];
  for (const r of rhythms) ids.push(await createRhythm(page, r));
  const today = await todayIn(page, tz);
  await page.goto('/');
  return { ids, today };
}

/** Moves the dev clock to a wall-clock time on a local day (noon by default). It only moves forward. */
export async function clockTo(caller: Caller, day: Day, tz: string, hour = 12, minute = 0) {
  await setTime(caller, zoned(day, hour, minute, tz));
}

/** Opens the step sheet from a tile's "+" button. */
export async function openStepSheet(page: Page, name: string): Promise<Locator> {
  await page.getByRole('button', { name: `Take a step in ${name}` }).click();
  const dialog = stepSheet(page, name);
  await expect(dialog).toBeVisible();
  return dialog;
}

/** Opens Today's steps from a tile's check button. */
export async function openToday(page: Page, name: string): Promise<Locator> {
  // A step taken through the API reaches the map once momentum has consumed
  // its event. Reload until the check button shows.
  const check = page.getByRole('button', { name: `See today's steps in ${name}` });
  await expect(async () => {
    if (!(await check.isVisible())) {
      await page.reload();
      await expect(check).toBeVisible({ timeout: 2000 });
    }
  }).toPass({ timeout: 20000 });
  await check.click();
  const dialog = stepSheet(page, `${name} today`);
  await expect(dialog).toBeVisible();
  return dialog;
}
