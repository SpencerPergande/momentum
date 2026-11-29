import type { Tempo } from "../gen/momentum/rhythm/v1/tempo_pb";
import { SquareKind, type RhythmScore, type StepPreview } from "../gen/momentum/momentum/v1/day_score_pb";
import { StepSize } from "../gen/momentum/step/v1/step_pb";
import { addDays, compareDays, dayInZone, dayKey, longLabel, toDay, weekdayIndex, type Day } from "./dates";
import { formatAmount, stepDown, stepUp } from "../rhythms/tempo";

/** shownGain rounds a gain for display and never shows less than +1. */
export const shownGain = (gain: number) => Math.max(1, Math.round(gain));

/** todayOf is the server's today: the newest square, else the phone's day. */
export function todayOf(score: RhythmScore | undefined, timeZone: string): Day {
  const last = score?.squares[score.squares.length - 1];
  return last?.localDate ? toDay(last.localDate) : dayInZone(timeZone);
}

export type Range = "5 weeks" | "This week";
export type CellState = "none" | "light" | "steady" | "strong" | "rest" | "today" | "future";

export const cellText: Record<CellState, string> = {
  none: "No step",
  light: "Light step",
  steady: "Steady step",
  strong: "Strong step",
  rest: "Rest day",
  today: "Today, no step yet",
  future: "Still to come",
};

export interface Cell {
  day: Day;
  state: CellState;
  label: string;
}

const kindState: Partial<Record<SquareKind, CellState>> = {
  [SquareKind.LIGHT]: "light",
  [SquareKind.STEADY]: "steady",
  [SquareKind.STRONG]: "strong",
  [SquareKind.REST]: "rest",
};

/**
 * cells lays out the squares: the last 35 days ending today (oldest first),
 * or this ISO week from Monday, with the days after today still to come.
 */
export function cells(score: RhythmScore | undefined, today: Day, range: Range): Cell[] {
  const known = new Map<string, CellState>();
  for (const s of score?.squares ?? []) {
    if (s.localDate) known.set(dayKey(toDay(s.localDate)), kindState[s.kind] ?? "none");
  }
  const days =
    range === "5 weeks"
      ? Array.from({ length: 35 }, (_, i) => addDays(today, i - 34))
      : Array.from({ length: 7 }, (_, i) => addDays(today, i - weekdayIndex(today)));
  return days.map((day) => {
    const isToday = compareDays(day, today) === 0;
    let state: CellState;
    if (compareDays(day, today) > 0) state = "future";
    else {
      state = known.get(dayKey(day)) ?? "none";
      if (isToday && score?.restDayToday && state === "none") state = "rest";
      if (isToday && state === "none") state = "today";
    }
    return { day, state, label: `${longLabel(day)}: ${cellText[state]}` };
  });
}

export interface Status {
  text: string;
  /** Two or more days off and no step today: the orange state. */
  off: boolean;
  button: "take" | "see" | "rest";
}

/** statusOf is the tile's status line and which button it gets. */
export function statusOf(score: RhythmScore): Status {
  if (score.stepsToday > 1) return { text: `${score.stepsToday} steps today`, off: false, button: "see" };
  if (score.stepsToday === 1) {
    const back = score.daysOff >= 2;
    return { text: back ? "Back on track · day 1" : `${score.streak}-day streak`, off: false, button: "see" };
  }
  if (score.restDayToday) return { text: "Rest day · momentum held", off: false, button: "rest" };
  if (score.daysOff >= 2) return { text: `${score.daysOff} days off. Tiny step?`, off: true, button: "take" };
  if (score.streak > 0) return { text: `${score.streak}-day streak`, off: false, button: "take" };
  return { text: "Start your chain today", off: false, button: "take" };
}

export const sizeName = (s: StepSize) =>
  s === StepSize.LIGHT ? "Light" : s === StepSize.STRONG ? "Strong" : "Steady";

/** sizeOfAmount grades an amount under a tempo, as the step service does. */
export function sizeOfAmount(amount: number, t: Tempo): StepSize {
  if (amount >= t.strongAmount) return StepSize.STRONG;
  if (amount >= t.steadyAmount) return StepSize.STEADY;
  return StepSize.LIGHT;
}

/**
 * estimateGain is today's gain if a step of this amount were added: the
 * formula in day_score.proto, 2 * m(c) * v(a). The three preview gains are
 * used as given when the amount is one of the tempo's amounts.
 */
export function estimateGain(p: StepPreview, t: Tempo, amount: number): number {
  if (amount === t.lightAmount) return p.lightGain;
  if (amount === t.steadyAmount) return p.steadyGain;
  if (amount === t.strongAmount) return p.strongGain;
  const m = Math.min(5, 1 + 0.5 * (p.chainWithToday - 1));
  const v = Math.min(1.3, Math.max(0.85, 1 + 0.15 * Math.log2((p.dayAmountSoFar + amount) / t.steadyAmount)));
  return 2 * m * v;
}

export interface Shift {
  light: number;
  steady: number;
  strong: number;
  text: string;
}

/**
 * shiftTempo moves the small step one notch up or down and keeps the sizes
 * in order (light < steady < strong). It returns null when it cannot.
 */
export function shiftTempo(t: Tempo, dir: "bigger" | "smaller"): Shift | null {
  let { lightAmount: light, steadyAmount: steady, strongAmount: strong } = t;
  if (dir === "bigger") {
    steady = stepUp(steady, 1);
    while (strong <= steady) strong = stepUp(strong, 1);
  } else {
    steady = stepDown(steady, 1);
    if (steady <= 0) return null;
    if (light >= steady) light = stepDown(steady, 1);
    if (light <= 0) return null;
  }
  return { light, steady, strong, text: `${formatAmount(steady)} ${t.unit}` };
}
