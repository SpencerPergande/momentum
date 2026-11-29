import type { MessageInitShape } from "@bufbuild/protobuf";
import { IdentityService } from "../gen/momentum/identity/v1/identity_service_pb";
import { RhythmScoreSchema, SquareKind, StepPreviewSchema } from "../gen/momentum/momentum/v1/day_score_pb";
import { MomentumService } from "../gen/momentum/momentum/v1/momentum_service_pb";
import { RhythmKind, RhythmState, type RhythmSchema } from "../gen/momentum/rhythm/v1/rhythm_pb";
import { RhythmService, type UpdateTempoRequest } from "../gen/momentum/rhythm/v1/rhythm_service_pb";
import { RestDayMode } from "../gen/momentum/rhythm/v1/tempo_pb";
import { StepSize, type StepSchema } from "../gen/momentum/step/v1/step_pb";
import {
  StepService,
  type CancelRestDayRequest,
  type RemoveStepRequest,
  type TakeRestDayRequest,
  type TakeStepRequest,
  type UpdateStepRequest,
} from "../gen/momentum/step/v1/step_service_pb";
import { addDays, type Day } from "../map/dates";
import { priya, renderApp } from "./render";

/** A Sunday. Every fixture ends on it unless a test says otherwise. */
export const SUNDAY: Day = { year: 2026, month: 11, day: 29 };
export const WEDNESDAY: Day = { year: 2026, month: 11, day: 25 };

export const PRAYER_ID = "11111111-1111-4111-8111-111111111111";
export const CHORES_ID = "22222222-2222-4222-8222-222222222222";

type RhythmInit = MessageInitShape<typeof RhythmSchema>;
type ScoreInit = MessageInitShape<typeof RhythmScoreSchema>;
type PreviewInit = MessageInitShape<typeof StepPreviewSchema>;
type StepInit = MessageInitShape<typeof StepSchema>;

export const prayer: RhythmInit = {
  id: PRAYER_ID,
  name: "Prayer",
  icon: "prayer",
  kind: RhythmKind.PERSONAL,
  state: RhythmState.ACTIVE,
  tempo: {
    unit: "minutes",
    smallStepText: "2 minutes of quiet",
    lightAmount: 1,
    steadyAmount: 2,
    strongAmount: 5,
    restDays: { mode: RestDayMode.UP_TO_PER_WEEK, perWeek: 1 },
    picks: ["Gratitude", "Scripture", "For others"],
  },
};

/** Chores has no unit, so the person picks the size. */
export const chores: RhythmInit = {
  id: CHORES_ID,
  name: "Chores",
  icon: "chores",
  kind: RhythmKind.PERSONAL,
  state: RhythmState.ACTIVE,
  tempo: {
    unit: "",
    smallStepText: "Clear one surface",
    restDays: { mode: RestDayMode.UP_TO_PER_WEEK, perWeek: 1 },
    picks: ["Kitchen", "Laundry"],
  },
};

/** squares makes 35 squares ending on today. kinds maps days back from today to a kind. */
export function squares(today: Day, kinds: Record<number, SquareKind> = {}) {
  return Array.from({ length: 35 }, (_, i) => {
    const back = 34 - i;
    return { localDate: addDays(today, -back), kind: kinds[back] ?? SquareKind.EMPTY };
  });
}

export function score(rhythmId: string, over: Partial<ScoreInit> = {}, today: Day = SUNDAY): ScoreInit {
  return {
    rhythmId,
    momentum: 47.4,
    streak: 12,
    chain: 12,
    restDaysLeftThisWeek: 1,
    squares: squares(today),
    ...over,
  } as ScoreInit;
}

export const preview: PreviewInit = {
  momentumBase: 40,
  chainWithToday: 13,
  lightGain: 5.2,
  steadyGain: 8.4,
  strongGain: 10.6,
};

export interface World {
  rhythms: RhythmInit[];
  scores: Record<string, ScoreInit>;
  previews: Record<string, PreviewInit>;
  steps: StepInit[];
  overall: number;
}

export interface Calls {
  takeStep: TakeStepRequest[];
  updateStep: UpdateStepRequest[];
  removeStep: RemoveStepRequest[];
  takeRestDay: TakeRestDayRequest[];
  cancelRestDay: CancelRestDayRequest[];
  updateTempo: UpdateTempoRequest[];
}

interface Opts {
  world?: Partial<World>;
  /** Fails the first n TakeStep calls with this error. */
  takeStepFails?: { times: number; error: Error };
  /** The step TakeStep returns. */
  takeStepGain?: number;
  noMomentumService?: boolean;
  /** After TakeStep the scores show the new step, as a refetch does. */
  scoreFollowsStep?: boolean;
}

/** setup renders the app at path on a mocked transport and records writes. */
export function setup(path: string, opts: Opts) {
  const world: World = {
    rhythms: [prayer],
    scores: { [PRAYER_ID]: score(PRAYER_ID) },
    previews: {},
    steps: [],
    overall: 47,
    ...(opts.world ?? {}),
  };
  const calls: Calls = { takeStep: [], updateStep: [], removeStep: [], takeRestDay: [], cancelRestDay: [], updateTempo: [] };
  let failures = opts.takeStepFails?.times ?? 0;
  const utils = renderApp(path, (r) => {
    r.service(IdentityService, { getCurrentUser: () => ({ user: priya }) });
    r.service(RhythmService, {
      listRhythms: () => ({ rhythms: world.rhythms }),
      updateTempo: (req) => {
        calls.updateTempo.push(req);
        return { rhythm: world.rhythms.find((x) => x.id === req.rhythmId) };
      },
    });
    if (!opts.noMomentumService)
      r.service(MomentumService, {
        getMomentumMap: () => ({
          overallMomentum: world.overall,
          tiles: Object.values(world.scores).map((s) => ({ score: s })),
        }),
        getRhythmDetail: (req) => ({
          score: world.scores[req.rhythmId],
          preview: world.previews[req.rhythmId] ?? preview,
        }),
      });
    r.service(StepService, {
      takeStep: (req) => {
        calls.takeStep.push(req);
        if (opts.scoreFollowsStep) {
          const cur = world.scores[req.rhythmId]!;
          world.scores[req.rhythmId] = { ...cur, stepsToday: (cur.stepsToday ?? 0) + 1 } as typeof cur;
        }
        if (failures > 0) {
          failures--;
          throw opts.takeStepFails!.error;
        }
        return {
          step: {
            id: "99999999-9999-4999-8999-999999999999",
            rhythmId: req.rhythmId,
            counts: [
              {
                rhythmId: req.rhythmId,
                size: req.size.case === "chosenSize" ? req.size.value : StepSize.STEADY,
                momentumGain: opts.takeStepGain ?? 8.4,
              },
            ],
          },
        };
      },
      updateStep: (req) => {
        calls.updateStep.push(req);
        return { step: world.steps.find((s) => s.id === req.stepId) };
      },
      removeStep: (req) => {
        calls.removeStep.push(req);
        return {};
      },
      listSteps: () => ({ steps: world.steps }),
      takeRestDay: (req) => {
        calls.takeRestDay.push(req);
        return { restDaysLeftThisWeek: 0 };
      },
      cancelRestDay: (req) => {
        calls.cancelRestDay.push(req);
        return {};
      },
    });
  });
  return { ...utils, calls, world };
}
