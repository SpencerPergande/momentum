import { Code } from "@connectrpc/connect";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { errorCode, useClient } from "./api/clients";
import { DevAuthService } from "./gen/momentum/dev/v1/dev_auth_service_pb";
import { IdentityService } from "./gen/momentum/identity/v1/identity_service_pb";
import type { User } from "./gen/momentum/identity/v1/user_pb";
import { navigate } from "./router";

export const currentUserKey = ["currentUser"] as const;

/**
 * useCurrentUser returns the signed-in user, or null when nobody is signed
 * in. The transport has already tried RefreshSession once when it says
 * Unauthenticated.
 */
export function useCurrentUser() {
  const identity = useClient(IdentityService);
  return useQuery({
    queryKey: currentUserKey,
    queryFn: async (): Promise<User | null> => {
      try {
        const res = await identity.getCurrentUser({});
        return res.user ?? null;
      } catch (e) {
        if (errorCode(e) === Code.Unauthenticated) return null;
        throw e;
      }
    },
    staleTime: 5 * 60_000,
    retry: (count, e) => errorCode(e) !== Code.Unauthenticated && count < 2,
  });
}

/**
 * useSignedIn records a fresh sign-in and routes it: an invite goes back to
 * its invite screen, a new account to Pick your first rhythm, a returning
 * one to the map.
 */
export function useSignedIn() {
  const queryClient = useQueryClient();
  return (res: { user?: User; isNewUser: boolean; inviteCode: string }) => {
    queryClient.setQueryData(currentUserKey, res.user ?? null);
    void queryClient.invalidateQueries({ predicate: (q) => q.queryKey[0] !== currentUserKey[0] });
    if (res.inviteCode) navigate(`/i/${encodeURIComponent(res.inviteCode)}`);
    else if (res.isNewUser) navigate("/first");
    else navigate("/");
  };
}

export function useSignOut() {
  const identity = useClient(IdentityService);
  const queryClient = useQueryClient();
  return async () => {
    try {
      await identity.signOut({});
    } finally {
      queryClient.clear();
      queryClient.setQueryData(currentUserKey, null);
      navigate("/");
    }
  };
}

/**
 * useDevAuthAvailable says whether to show Dev sign-in: always in a Vite dev
 * build or with VITE_DEV_AUTH=1, otherwise only when the server has
 * DevAuthService (identity registers it only with MOMENTUM_DEV_AUTH=1). The
 * probe sends an empty request, which input validation refuses with
 * InvalidArgument before any work; a server without the service answers
 * Unimplemented (404), and the prod ingress does not route /momentum.dev.*.
 */
export function useDevAuthAvailable(forced?: boolean) {
  const dev = useClient(DevAuthService);
  const built = forced ?? (import.meta.env.DEV || import.meta.env.VITE_DEV_AUTH === "1");
  const probe = useQuery({
    queryKey: ["devAuthAvailable"],
    enabled: !built,
    staleTime: Infinity,
    retry: false,
    queryFn: async () => {
      try {
        await dev.devSignIn({});
        return true;
      } catch (e) {
        return errorCode(e) === Code.InvalidArgument;
      }
    },
  });
  return built || probe.data === true;
}
