// Local days. The server decides what "today" is (strict midnight, in the
// account's time zone), so the app reads today from the newest square and
// uses the phone's clock in that zone only as a fallback.

/** Day is a calendar day, the shape of google.type.Date. */
export interface Day {
  year: number;
  month: number;
  day: number;
}

const msPerDay = 86_400_000;
const utc = (d: Day) => Date.UTC(d.year, d.month - 1, d.day);

export const dayKey = (d: Day) => `${d.year}-${d.month}-${d.day}`;

export function addDays(d: Day, n: number): Day {
  const t = new Date(utc(d) + n * msPerDay);
  return { year: t.getUTCFullYear(), month: t.getUTCMonth() + 1, day: t.getUTCDate() };
}

export const compareDays = (a: Day, b: Day) => utc(a) - utc(b);

/** weekdayIndex is 0 for Monday up to 6 for Sunday. */
export const weekdayIndex = (d: Day) => (new Date(utc(d)).getUTCDay() + 6) % 7;

export function toDay(d: { year: number; month: number; day: number }): Day {
  return { year: d.year, month: d.month, day: d.day };
}

/** dayInZone is the calendar day now in an IANA time zone. */
export function dayInZone(timeZone: string, now: Date = new Date()): Day {
  let parts: Intl.DateTimeFormatPart[];
  try {
    parts = new Intl.DateTimeFormat("en-US", { timeZone, year: "numeric", month: "numeric", day: "numeric" }).formatToParts(now);
  } catch {
    return { year: now.getFullYear(), month: now.getMonth() + 1, day: now.getDate() };
  }
  const pick = (type: string) => Number(parts.find((p) => p.type === type)?.value);
  return { year: pick("year"), month: pick("month"), day: pick("day") };
}

const english = (d: Day, opts: Intl.DateTimeFormatOptions) =>
  new Date(utc(d)).toLocaleDateString("en-US", { ...opts, timeZone: "UTC" });

/** longLabel is "Sunday November 29", the start of each square's name. */
export const longLabel = (d: Day) =>
  `${english(d, { weekday: "long" })} ${english(d, { month: "long" })} ${d.day}`;

/** shortLabel is "Sun, Nov 29". */
export const shortLabel = (d: Day) => english(d, { weekday: "short", month: "short", day: "numeric" });
