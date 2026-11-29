import type { APIRequestContext } from '@playwright/test';
import { rpc } from './rpc';

const CLOCK = 'momentum.dev.v1.ClockService';

// The dev clock is one fake "now" for all seven services, so tests that move
// it must run alone (see *.clock.spec.ts) and must reset it afterwards.

export async function getTime(request: APIRequestContext): Promise<Date> {
  const r = await rpc<{ now: string }>(request, CLOCK, 'GetTime');
  return new Date(r.now);
}

export async function setTime(request: APIRequestContext, now: Date | string): Promise<Date> {
  const iso = typeof now === 'string' ? now : now.toISOString();
  const r = await rpc<{ now: string }>(request, CLOCK, 'SetTime', { now: iso });
  return new Date(r.now);
}

export async function advanceTime(request: APIRequestContext, seconds: number): Promise<Date> {
  const r = await rpc<{ now: string }>(request, CLOCK, 'AdvanceTime', { by: `${seconds}s` });
  return new Date(r.now);
}

/** Puts the dev clock back on the real time. SetTime cannot move backwards, so this uses ResetTime. */
export async function resetClock(request: APIRequestContext): Promise<void> {
  await rpc<{ now: string }>(request, CLOCK, 'ResetTime');
}

export const MINUTE = 60;
export const HOUR = 60 * MINUTE;
export const DAY = 24 * HOUR;
