import { expect, type Locator, type Page } from '@playwright/test';
import { devSignIn } from './api';

/**
 * Screen helpers. Every locator uses role and accessible name or label, never
 * a CSS class. Each place where the spec does not give the control's name is a
 * GUESS and is marked "GUESS" so the web agent's markup can be reconciled.
 */

// ---------- Sign-in ----------

/** GUESS: the dev sign-in form has a text field labelled "Test user" and a button "Dev sign-in". */
export function devForm(page: Page) {
  return {
    user: page.getByLabel(/test user/i),
    submit: page.getByRole('button', { name: /dev sign-in/i }),
  };
}

/** Signs in through the "Dev sign-in" form on the landing page. */
export async function signInViaUi(page: Page, testUser: string): Promise<void> {
  await page.goto('/');
  const form = devForm(page);
  await form.user.fill(testUser);
  await form.submit.click();
}

/**
 * Fallback: signs in with the API. The cookies go into the browser context,
 * so the next page.goto('/') is signed in.
 */
export async function signInViaApi(page: Page, testUser: string) {
  await page.goto('/');
  const r = await devSignIn(page, testUser, { timezone: 'UTC' });
  await page.goto('/');
  return r;
}

// ---------- Landing ----------

export function googleButton(page: Page): Locator {
  // The spec calls it a button. A link styled as a button would not match.
  return page.getByRole('button', { name: 'Continue with Google' });
}

// ---------- Pick your first rhythm ----------

export function pickHeading(page: Page): Locator {
  // The spec names the screen "Pick your first rhythm" but gives no heading copy;
  // the app's heading is "What is hard to start?". Both are accepted.
  return page.getByRole('heading', { name: /pick your first rhythm|what is hard to start/i });
}

/**
 * GUESS: each of the six options is a radio (in a radio group). Buttons,
 * listbox options, tabs and links are accepted too, so card-style markup works.
 * The match is anchored at the start so "Build my Running rhythm" never matches.
 */
export function rhythmOption(page: Page, name: string): Locator {
  const re = new RegExp(`^${name}\\b`, 'i');
  return page
    .getByRole('radio', { name: re })
    .or(page.getByRole('option', { name: re }))
    .or(page.getByRole('tab', { name: re }))
    .or(page.getByRole('button', { name: re }))
    .or(page.getByRole('link', { name: re }));
}

/** Spec: 'Build my <rhythm> rhythm' or 'Name your rhythm'. Case-insensitive. */
export function buildButton(page: Page, text: string): Locator {
  const re = new RegExp(`^${text}$`, 'i');
  return page.getByRole('button', { name: re }).or(page.getByRole('link', { name: re }));
}

// ---------- Set the tempo ----------

export function tempoHeading(page: Page): Locator {
  return page.getByRole('heading', { name: /set the tempo/i });
}

/** GUESS: a text field labelled "Name" (or "Rhythm name"). */
export function nameField(page: Page): Locator {
  return page.getByLabel(/^(rhythm )?name\b/i);
}

/** GUESS: a text field labelled "Small step". */
export function smallStepField(page: Page): Locator {
  return page.getByLabel(/small step/i);
}

export type Size = 'Light' | 'Steady' | 'Strong';

/**
 * GUESS: each size is a group (fieldset or role=group) named "Light", "Steady"
 * or "Strong". Inside: a decrease button, an increase button, and the value
 * (an input or plain text).
 */
export function sizeGroup(page: Page, size: Size): Locator {
  return page.getByRole('group', { name: new RegExp(`\\b${size}\\b`, 'i') });
}

export function decreaseButton(page: Page, size: Size): Locator {
  return sizeGroup(page, size).getByRole('button', {
    name: /−|minus|decrease|less|fewer|^-$/i,
  });
}

export function increaseButton(page: Page, size: Size): Locator {
  return sizeGroup(page, size).getByRole('button', { name: /^\+$|plus|increase|more|add/i });
}

/** The first number shown in a size group, or null when it shows words. */
export async function amountOf(page: Page, size: Size): Promise<number | null> {
  const group = sizeGroup(page, size);
  const input = group.getByRole('spinbutton').or(group.getByRole('textbox'));
  if ((await input.count()) > 0) {
    const n = parseFloat(await input.first().inputValue());
    return Number.isNaN(n) ? null : n;
  }
  const m = (await group.innerText()).match(/\d+(\.\d+)?/);
  return m ? parseFloat(m[0]) : null;
}

/** GUESS: radios named None, "Up to 1 a week", "Up to 2 a week", and "Scheduled weekdays". */
export const restDays = {
  none: (page: Page) => page.getByRole('radio', { name: /^none\b/i }),
  upTo1: (page: Page) => page.getByRole('radio', { name: /up to 1\b/i }),
  upTo2: (page: Page) => page.getByRole('radio', { name: /up to 2\b/i }),
  scheduled: (page: Page) => page.getByRole('radio', { name: /scheduled/i }),
  /** GUESS: weekdays are checkboxes (or toggle buttons) named for the day. */
  weekday: (page: Page, day: string) =>
    page
      .getByRole('checkbox', { name: new RegExp(`^${day}`, 'i') })
      .or(page.getByRole('button', { name: new RegExp(`^${day}`, 'i') })),
};

/**
 * GUESS: the five picks are text fields whose labels contain "pick". When the
 * markup uses chips in a list named "Picks" instead, the list items are read.
 */
export async function readPicks(page: Page): Promise<string[]> {
  const fields = page.getByRole('textbox', { name: /pick/i });
  if ((await fields.count()) > 0) {
    const out: string[] = [];
    for (const f of await fields.all()) {
      const v = (await f.inputValue()).trim();
      if (v) out.push(v);
    }
    return out;
  }
  const items = page.getByRole('list', { name: /picks/i }).getByRole('listitem');
  return (await items.allInnerTexts()).map((t) => t.trim()).filter(Boolean);
}

/**
 * A time field labelled "Nudge time" (disabled while No nudge is on), and a
 * switch or checkbox labelled "No nudge". The spec does not give the default;
 * the app starts with No nudge on, so `set` turns it off first.
 */
export const nudge = {
  time: (page: Page) => page.getByLabel(/nudge time/i),
  none: (page: Page) => page.getByLabel(/no nudge/i),
  set: async (page: Page, time: string) => {
    const none = page.getByLabel(/no nudge/i);
    if (await none.isChecked()) await none.uncheck();
    await page.getByLabel(/nudge time/i).fill(time);
  },
};

/** Spec: 'Start this rhythm'. */
export function startButton(page: Page): Locator {
  return page.getByRole('button', { name: /^start this rhythm$/i });
}

// ---------- Momentum Map ----------

export function mapHeading(page: Page): Locator {
  return page.getByRole('heading', { name: 'Momentum' });
}

/** GUESS: the dashed tile is a button or link named "New rhythm". */
export function newRhythmTile(page: Page): Locator {
  return page
    .getByRole('button', { name: /new rhythm/i })
    .or(page.getByRole('link', { name: /new rhythm/i }));
}

/**
 * GUESS: a tile is an article, a group or a list item whose accessible name
 * (or text) contains the rhythm's name.
 */
export function tile(page: Page, rhythmName: string): Locator {
  const re = new RegExp(rhythmName.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'i');
  return page
    .getByRole('article', { name: re })
    .or(page.getByRole('group', { name: re }))
    .or(page.getByRole('listitem').filter({ hasText: re }))
    .first();
}

/** GUESS: today's empty square is an image named like "Today, no step yet". */
export function todaySquare(scope: Page | Locator): Locator {
  return scope.getByRole('listitem', { name: /Today, no step yet/i });
}

export async function expectMap(page: Page): Promise<void> {
  await expect(mapHeading(page)).toBeVisible();
  await expect(newRhythmTile(page)).toBeVisible();
  await expect(googleButton(page)).toHaveCount(0);
  await expect(pickHeading(page)).toHaveCount(0);
}

export async function expectPick(page: Page): Promise<void> {
  await expect(pickHeading(page)).toBeVisible();
}

// ---------- Flows ----------

/** Pick an option on Pick your first rhythm and press its build button. */
export async function chooseAndBuild(page: Page, option: string, button: string): Promise<void> {
  await rhythmOption(page, option).click();
  await buildButton(page, button).click();
  await expect(tempoHeading(page)).toBeVisible();
}

/** Sign in as a new user, pick a rhythm, and land on Set the tempo. */
export async function newUserOnTempo(page: Page, testUser: string, option: string, button: string) {
  await signInViaUi(page, testUser);
  await expectPick(page);
  await chooseAndBuild(page, option, button);
}

export async function startRhythm(page: Page): Promise<void> {
  await startButton(page).click();
  await expectMap(page);
}
