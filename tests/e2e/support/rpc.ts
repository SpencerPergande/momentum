import type { APIRequestContext, Page } from '@playwright/test';

/**
 * Who makes the call. A Page calls from inside the browser, so it shares the
 * browser's cookies and its *.localhost name resolution (Node cannot resolve
 * *.localhost on macOS). An APIRequestContext is the `request` fixture, which
 * fixtures.ts points at 127.0.0.1 with the right Host header.
 */
export type Caller = APIRequestContext | Page;

const isPage = (c: Caller): c is Page => 'evaluate' in c;

// Connect protocol, JSON encoding: POST /<package.Service>/<Method> with a JSON
// body. JSON field names are lowerCamelCase, enums are their proto names,
// Timestamps are RFC 3339 strings and Durations are "960s".

export class RpcError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    readonly body: unknown,
  ) {
    super(`rpc failed: HTTP ${status} ${code} ${JSON.stringify(body)}`);
  }
}

export interface RpcResult<T> {
  status: number;
  ok: boolean;
  body: T;
}

/** Calls an RPC and returns the status and body without throwing on errors. */
export async function rpcRaw<T = any>(
  request: Caller,
  service: string,
  method: string,
  body: Record<string, unknown> = {},
): Promise<RpcResult<T>> {
  const headers = { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' };
  let status: number;
  let text: string;
  if (isPage(request)) {
    ({ status, text } = await request.evaluate(
      async ([url, hdrs, payload]) => {
        const r = await fetch(url, { method: 'POST', headers: hdrs, body: payload });
        return { status: r.status, text: await r.text() };
      },
      [`/${service}/${method}`, headers, JSON.stringify(body)] as const,
    ));
  } else {
    const res = await request.post(`/${service}/${method}`, { headers, data: JSON.stringify(body) });
    status = res.status();
    text = await res.text();
  }
  let parsed: unknown = {};
  try {
    parsed = text ? JSON.parse(text) : {};
  } catch {
    parsed = { raw: text };
  }
  return { status, ok: status >= 200 && status < 300, body: parsed as T };
}

/** Calls an RPC and throws RpcError when it fails. */
export async function rpc<T = any>(
  request: Caller,
  service: string,
  method: string,
  body: Record<string, unknown> = {},
): Promise<T> {
  let r = await rpcRaw<T>(request, service, method, body);
  if (r.status === 401 && method !== 'RefreshSession') {
    // The 15-minute access token expires when a test moves the dev clock.
    // The app refreshes the session itself, so the helper does the same once.
    const ref = await rpcRaw(request, 'momentum.identity.v1.IdentityService', 'RefreshSession', {});
    if (ref.ok) r = await rpcRaw<T>(request, service, method, body);
  }
  if (!r.ok) {
    const code = (r.body as { code?: string } | undefined)?.code ?? 'unknown';
    throw new RpcError(r.status, code, r.body);
  }
  return r.body;
}
