import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useClient } from "../api/clients";
import { MomentumService, type GetMomentumMapResponse } from "../gen/momentum/momentum/v1/momentum_service_pb";
import { StepService } from "../gen/momentum/step/v1/step_service_pb";
import { dayKey, type Day } from "./dates";

export const mapKey = ["momentumMap"] as const;

export function useMomentumMap() {
  const client = useClient(MomentumService);
  return useQuery({ queryKey: mapKey, queryFn: () => client.getMomentumMap({}), retry: false });
}

export function useRhythmDetail(rhythmId: string) {
  const client = useClient(MomentumService);
  return useQuery({
    queryKey: ["rhythmDetail", rhythmId],
    queryFn: () => client.getRhythmDetail({ rhythmId }),
    staleTime: 0,
    gcTime: 0,
  });
}

/** useTodaySteps lists the caller's steps for one local day, newest first. */
export function useTodaySteps(rhythmId: string, day: Day) {
  const client = useClient(StepService);
  return useQuery({
    queryKey: ["steps", rhythmId, dayKey(day)],
    queryFn: () => client.listSteps({ rhythmId, startDate: day, endDate: day, pageSize: 200 }),
    staleTime: 0,
    gcTime: 0,
  });
}

/**
 * useRefresh refetches everything after a change (every query, active or
 * not) except the signed-in user.
 */
export function useRefresh() {
  const queryClient = useQueryClient();
  return () =>
    queryClient.invalidateQueries({ predicate: (q) => q.queryKey[0] !== "currentUser", refetchType: "all" });
}

const settleDelayMs = 400;
const settleTries = 8;

/**
 * useSettle waits for the map to catch up with a change. The momentum
 * service learns of a step from an event, so right after a write the map
 * can still show the old score. It refetches the map until check passes,
 * for a few tries at most, and never throws.
 */
export function useSettle() {
  const client = useClient(MomentumService);
  const queryClient = useQueryClient();
  return async (check: (m: GetMomentumMapResponse) => boolean) => {
    for (let i = 0; i < settleTries; i++) {
      try {
        const m = await client.getMomentumMap({});
        queryClient.setQueryData(mapKey, m);
        if (check(m)) {
          // The detail and step queries follow the new state too.
          await queryClient.invalidateQueries({ predicate: (q) => q.queryKey[0] !== "currentUser", refetchType: "all" });
          return;
        }
      } catch {
        return;
      }
      await new Promise((r) => setTimeout(r, settleDelayMs));
    }
  };
}

/** scoreIn picks one rhythm's score out of a map response. */
export const scoreIn = (m: GetMomentumMapResponse, rhythmId: string) =>
  m.tiles.find((t) => t.score?.rhythmId === rhythmId)?.score;
