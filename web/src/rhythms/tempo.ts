import type { MessageInitShape } from "@bufbuild/protobuf";
import { DayOfWeek } from "../gen/google/type/dayofweek_pb";
import { RestDayMode, type Tempo, type TempoSchema } from "../gen/momentum/rhythm/v1/tempo_pb";
import type { Template } from "./templates";

export const sizeNames = ["Light", "Steady", "Strong"] as const;

/** Upper bound the server accepts for an amount. */
export const maxAmount = 100000;
/** The smallest step below 1: a quarter. */
const fine = 0.25;

/** stepUp is the next amount + gives: quarters below 1, then the increment. */
export function stepUp(v: number, increment: number): number {
  return round(v < 1 ? v + fine : v + increment);
}

/** stepDown is the next amount − gives, mirroring stepUp. */
export function stepDown(v: number, increment: number): number {
  return round(v <= 1 ? v - fine : v - increment);
}

function round(v: number) {
  return Math.round(v * 100) / 100;
}

/**
 * bounds says whether − and + may move size i. Each size must stay above 0
 * and strictly between its neighbors, so the buttons stop at the neighbor.
 */
export function bounds(sizes: readonly number[], i: number, increment: number) {
  const v = sizes[i] ?? 0;
  const below = i === 0 ? 0 : (sizes[i - 1] ?? 0);
  const above = i === sizes.length - 1 ? maxAmount + 1 : (sizes[i + 1] ?? maxAmount + 1);
  return {
    canDown: stepDown(v, increment) > below,
    canUp: stepUp(v, increment) < above,
  };
}

export function formatAmount(v: number): string {
  return Number.isInteger(v) ? String(v) : String(round(v));
}

export type RestChoice = "none" | "up1" | "up2" | "scheduled";

export const weekdays: { day: DayOfWeek; short: string; long: string }[] = [
  { day: DayOfWeek.MONDAY, short: "Mon", long: "Monday" },
  { day: DayOfWeek.TUESDAY, short: "Tue", long: "Tuesday" },
  { day: DayOfWeek.WEDNESDAY, short: "Wed", long: "Wednesday" },
  { day: DayOfWeek.THURSDAY, short: "Thu", long: "Thursday" },
  { day: DayOfWeek.FRIDAY, short: "Fri", long: "Friday" },
  { day: DayOfWeek.SATURDAY, short: "Sat", long: "Saturday" },
  { day: DayOfWeek.SUNDAY, short: "Sun", long: "Sunday" },
];

/** The editable state of Set the tempo. */
export interface TempoDraft {
  name: string;
  icon: string;
  smallStep: string;
  unit: string;
  sizes: [number, number, number];
  increment: number;
  rest: RestChoice;
  restWeekdays: DayOfWeek[];
  picks: string[];
}

export function draftFrom(t: Template): TempoDraft {
  return {
    name: t.id === "custom" ? "" : t.label,
    icon: t.icon,
    smallStep: t.smallStep,
    unit: t.unit,
    sizes: [...t.sizes],
    increment: t.increment,
    // The spec's default for a new rhythm.
    rest: "up1",
    restWeekdays: [DayOfWeek.SUNDAY],
    picks: [...t.picks],
  };
}

export type DraftErrors = Partial<Record<"name" | "smallStep" | "unit" | "sizes" | "rest" | "picks", string>>;

/** validate mirrors the server's rules so the form can say what to fix. */
export function validate(d: TempoDraft): DraftErrors {
  const errors: DraftErrors = {};
  const name = d.name.trim();
  if (!name) errors.name = "Give the rhythm a name.";
  else if (name.length > 40) errors.name = "Keep the name to 40 characters.";
  const step = d.smallStep.trim();
  if (!step) errors.smallStep = "Describe the small step, the least that still counts.";
  else if (step.length > 80) errors.smallStep = "Keep the small step to 80 characters.";
  if (d.unit.trim().length > 20) errors.unit = "Keep the unit to 20 characters.";
  if (d.unit.trim()) {
    const [l, s, g] = d.sizes;
    if (!(l > 0 && l < s && s < g && g <= maxAmount)) errors.sizes = "Each size must be larger than the one before it.";
  }
  if (d.rest === "scheduled") {
    if (d.restWeekdays.length === 0) errors.rest = "Pick at least one rest weekday.";
    else if (d.restWeekdays.length > 6) errors.rest = "Leave at least one day for steps.";
  }
  const picks = d.picks.map((p) => p.trim());
  if (picks.some((p) => p.length > 24)) errors.picks = "Keep each pick to 24 characters.";
  else if (new Set(picks.filter(Boolean).map((p) => p.toLowerCase())).size !== picks.filter(Boolean).length)
    errors.picks = "Each pick needs a different label.";
  return errors;
}

/** toTempo builds the Tempo message for CreateRhythm from a valid draft. */
export function toTempo(d: TempoDraft): MessageInitShape<typeof TempoSchema> {
  const unit = d.unit.trim();
  const [light, steady, strong] = unit ? d.sizes : [0, 0, 0];
  let restDays: MessageInitShape<typeof TempoSchema>["restDays"];
  switch (d.rest) {
    case "none":
      restDays = { mode: RestDayMode.NONE };
      break;
    case "up1":
      restDays = { mode: RestDayMode.UP_TO_PER_WEEK, perWeek: 1 };
      break;
    case "up2":
      restDays = { mode: RestDayMode.UP_TO_PER_WEEK, perWeek: 2 };
      break;
    case "scheduled":
      restDays = {
        mode: RestDayMode.SCHEDULED,
        weekdays: weekdays.map((w) => w.day).filter((day) => d.restWeekdays.includes(day)),
      };
      break;
  }
  return {
    unit,
    smallStepText: d.smallStep.trim(),
    lightAmount: light,
    steadyAmount: steady,
    strongAmount: strong,
    restDays,
    picks: d.picks.map((p) => p.trim()).filter(Boolean),
  };
}

/** describeTempo is the one-line summary under a rhythm on the map. */
export function describeTempo(t: Tempo | undefined): string {
  if (!t) return "";
  const parts = [`Small step: ${t.smallStepText}`];
  const r = t.restDays;
  if (r?.mode === RestDayMode.UP_TO_PER_WEEK) parts.push(`up to ${r.perWeek} rest day${r.perWeek === 1 ? "" : "s"} a week`);
  else if (r?.mode === RestDayMode.SCHEDULED)
    parts.push(`rests ${weekdays.filter((w) => r.weekdays.includes(w.day)).map((w) => w.short).join(", ")}`);
  return parts.join(" · ");
}
