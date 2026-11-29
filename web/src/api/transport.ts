import {
  Code,
  ConnectError,
  createClient,
  type Interceptor,
  type Transport,
} from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { IdentityService } from "../gen/momentum/identity/v1/identity_service_pb";

// RPCs that must never trigger a refresh-and-retry: the refresh itself, and
// the calls that set or clear the session cookies.
const noRefresh = new Set([
  "momentum.identity.v1.IdentityService/RefreshSession",
  "momentum.identity.v1.IdentityService/SignInWithGoogle",
  "momentum.identity.v1.IdentityService/SignOut",
  "momentum.dev.v1.DevAuthService/DevSignIn",
]);

/**
 * refreshInterceptor answers an Unauthenticated error by calling
 * RefreshSession once and retrying the call once. The access cookie lasts 15
 * minutes and the refresh cookie 30 days, so this keeps a session going.
 * Calls that fail together share one refresh.
 */
export function refreshInterceptor(refresh: () => Promise<boolean>): Interceptor {
  let inFlight: Promise<boolean> | undefined;
  const refreshOnce = () => {
    inFlight ??= refresh().finally(() => {
      inFlight = undefined;
    });
    return inFlight;
  };
  return (next) => async (req) => {
    try {
      return await next(req);
    } catch (e) {
      const err = ConnectError.from(e);
      const path = `${req.service.typeName}/${req.method.name}`;
      if (err.code !== Code.Unauthenticated || noRefresh.has(path)) throw err;
      if (!(await refreshOnce())) throw err;
      return await next(req);
    }
  };
}

/** refreshWith returns a refresh function that calls RefreshSession on base. */
export function refreshWith(base: Transport): () => Promise<boolean> {
  const identity = createClient(IdentityService, base);
  return async () => {
    try {
      await identity.refreshSession({});
      return true;
    } catch {
      return false;
    }
  };
}

/** browserTransport talks to the same origin and sends the session cookies. */
export function browserTransport(): Transport {
  const base = (interceptors: Interceptor[]) =>
    createConnectTransport({
      baseUrl: window.location.origin,
      interceptors,
      fetch: (input, init) => fetch(input, { ...init, credentials: "include" }),
    });
  const plain = base([]);
  return base([refreshInterceptor(refreshWith(plain))]);
}
