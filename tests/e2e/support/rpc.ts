import type { APIRequestContext } from '@playwright/test';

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
  request: APIRequestContext,
  service: string,
  method: string,
  body: Record<string, unknown> = {},
): Promise<RpcResult<T>> {
  const res = await request.post(`/${service}/${method}`, {
    headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' },
    data: JSON.stringify(body),
  });
  const text = await res.text();
  let parsed: unknown = {};
  try {
    parsed = text ? JSON.parse(text) : {};
  } catch {
    parsed = { raw: text };
  }
  return { status: res.status(), ok: res.ok(), body: parsed as T };
}

/** Calls an RPC and throws RpcError when it fails. */
export async function rpc<T = any>(
  request: APIRequestContext,
  service: string,
  method: string,
  body: Record<string, unknown> = {},
): Promise<T> {
  const r = await rpcRaw<T>(request, service, method, body);
  if (!r.ok) {
    const code = (r.body as { code?: string } | undefined)?.code ?? 'unknown';
    throw new RpcError(r.status, code, r.body);
  }
  return r.body;
}
