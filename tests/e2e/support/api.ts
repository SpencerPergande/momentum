import { randomUUID } from 'node:crypto';
import { rpc, rpcRaw, type Caller } from './rpc';

/**
 * API helpers. The UI is the thing under test, so these are for the fallback
 * sign-in and for reading back what the services stored.
 */

export interface DevSignInResult {
  user?: { id?: string; name?: string; timezone?: string };
  isNewUser?: boolean;
  inviteCode?: string;
}

/** Signs in through the dev RPC. Cookies land in the request context's jar. */
export async function devSignIn(
  request: Caller,
  testUser: string,
  opts: { timezone?: string; requestId?: string } = {},
): Promise<DevSignInResult> {
  return rpc<DevSignInResult>(request, 'momentum.dev.v1.DevAuthService', 'DevSignIn', {
    requestId: opts.requestId ?? randomUUID(),
    testUser,
    timezone: opts.timezone ?? 'UTC',
  });
}

export function devSignInRaw(
  request: Caller,
  body: Record<string, unknown>,
) {
  return rpcRaw<DevSignInResult>(request, 'momentum.dev.v1.DevAuthService', 'DevSignIn', body);
}

export interface ApiRhythm {
  id: string;
  name: string;
  icon?: string;
  kind: string;
  tempo?: {
    unit?: string;
    smallStepText?: string;
    lightAmount?: number;
    steadyAmount?: number;
    strongAmount?: number;
    restDays?: { mode: string; perWeek?: number; weekdays?: string[] };
    picks?: string[];
  };
}

export async function listRhythms(request: Caller): Promise<ApiRhythm[]> {
  const r = await rpc<{ rhythms?: ApiRhythm[] }>(
    request,
    'momentum.rhythm.v1.RhythmService',
    'ListRhythms',
    { pageSize: 100 },
  );
  return r.rhythms ?? [];
}

export interface ApiReminder {
  rhythmId: string;
  time?: { hours?: number; minutes?: number };
}

/** True when the notify service answers. In phase 2 it may not be deployed yet. */
export async function notifyDeployed(request: Caller): Promise<boolean> {
  // ListReminders is a read RPC, so Connect serves it as GET. A missing service
  // answers 404 or 405 to anything.
  const r = await rpcRaw(request, 'momentum.notify.v1.NotifyService', 'ListReminders', {});
  return r.status !== 404 && r.status !== 405;
}

export async function listReminders(request: Caller): Promise<ApiReminder[]> {
  const r = await rpc<{ reminders?: ApiReminder[] }>(
    request,
    'momentum.notify.v1.NotifyService',
    'ListReminders',
    { pageSize: 100 },
  );
  return r.reminders ?? [];
}

/** Creates a Running-style personal rhythm through the API (the UI path is tested elsewhere). */
export async function createRhythmViaApi(request: Caller, name = 'Running') {
  return rpc<{ rhythm?: ApiRhythm }>(request, 'momentum.rhythm.v1.RhythmService', 'CreateRhythm', {
    requestId: randomUUID(),
    name,
    icon: 'running',
    kind: 'RHYTHM_KIND_PERSONAL',
    tempo: {
      unit: 'miles',
      smallStepText: 'One mile',
      lightAmount: 0.5,
      steadyAmount: 1,
      strongAmount: 3,
      restDays: { mode: 'REST_DAY_MODE_UP_TO_PER_WEEK', perWeek: 1 },
      picks: ['Hills', 'Track', 'Treadmill', 'Trail', 'With friends'],
    },
  });
}
