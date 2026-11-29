import { randomUUID } from 'node:crypto';
import type { APIRequestContext } from '@playwright/test';
import { rpc, rpcRaw } from './rpc';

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
  request: APIRequestContext,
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
  request: APIRequestContext,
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

export async function listRhythms(request: APIRequestContext): Promise<ApiRhythm[]> {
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

export async function listReminders(request: APIRequestContext): Promise<ApiReminder[]> {
  const r = await rpc<{ reminders?: ApiReminder[] }>(
    request,
    'momentum.notify.v1.NotifyService',
    'ListReminders',
    { pageSize: 100 },
  );
  return r.reminders ?? [];
}
